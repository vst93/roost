// Package relay implements Roost's authenticated remote relay server and
// client transport over HTTP/HTTPS (and Unix socket) for proxying Hermes and
// herdr runtimes cleanly across machines.
package relay

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Target describes a backend runtime exposed by the relay server.
type Target struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // "hermes", "herdr-tui", "herdr-core"
	Addr       string `json:"addr"`
	ClientAddr string `json:"client_addr,omitempty"` // optional Herdr terminal control socket
}

// Config configures a Relay Server.
type Config struct {
	ListenAddr string   // TCP/HTTP listen address (e.g. "127.0.0.1:9443")
	SocketPath string   // Optional Unix domain socket path for local IPC
	Token      string   // Required bearer token (auto-generated if empty when GenerateToken=true)
	Targets    []Target // Configured backend targets
}

// Server exposes authenticated HTTP/HTTPS and Unix-socket endpoints that proxy
// Hermes REST/WS requests and herdr JSON-RPC calls.
type Server struct {
	cfg     Config
	token   string
	mu      sync.RWMutex
	targets map[string]Target
	http    *http.Server
	unixLn  net.Listener
}

// GenerateToken creates a random 256-bit hex bearer token.
func GenerateToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("roost-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// NewServer creates a new Relay Server. An empty Token rejects all requests
// unless explicitly generated via GenerateToken().
func NewServer(cfg Config) *Server {
	targets := make(map[string]Target, len(cfg.Targets))
	for _, t := range cfg.Targets {
		if t.ID != "" && t.Addr != "" {
			targets[t.ID] = t
		}
	}
	return &Server{
		cfg:     cfg,
		token:   cfg.Token,
		targets: targets,
	}
}

// Token returns the active bearer token.
func (s *Server) Token() string { return s.token }

// SetTargets replaces the sources the relay exposes without restarting its
// listener, so saving or enabling a source does not interrupt other clients.
func (s *Server) SetTargets(targets []Target) {
	next := make(map[string]Target, len(targets))
	for _, t := range targets {
		if t.ID != "" && t.Addr != "" {
			next[t.ID] = t
		}
	}
	s.mu.Lock()
	s.targets = next
	s.mu.Unlock()
}

// Handler returns the authenticated HTTP handler for the relay.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/v1/targets", s.withAuth(s.handleTargets))
	mux.HandleFunc("/v1/rpc", s.withAuth(s.handleRPC))
	mux.HandleFunc("/v1/stream", s.withAuth(s.handleBinaryStream))
	mux.HandleFunc("/v1/hermes/", s.withAuth(s.handleHermesProxy))
	mux.HandleFunc("/v1/hermes-target/", s.withAuth(s.handleHermesTargetProxy))
	return mux
}

func (s *Server) Start(ctx context.Context) error {
	if s.token == "" {
		return errors.New("relay: refusing to start without an authentication token")
	}
	handler := s.Handler()
	if s.cfg.ListenAddr != "" {
		ln, err := net.Listen("tcp", s.cfg.ListenAddr)
		if err != nil {
			return err
		}
		s.http = &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() {
			<-ctx.Done()
			shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = s.http.Shutdown(shutCtx)
		}()
		go func() {
			_ = s.http.Serve(ln)
		}()
	}
	if s.cfg.SocketPath != "" {
		_ = os.MkdirAll(filepath.Dir(s.cfg.SocketPath), 0o700)
		_ = os.Remove(s.cfg.SocketPath)
		ln, err := net.Listen("unix", s.cfg.SocketPath)
		if err != nil {
			return err
		}
		_ = os.Chmod(s.cfg.SocketPath, 0o600)
		s.unixLn = ln
		srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
		go func() {
			<-ctx.Done()
			_ = ln.Close()
		}()
		go func() {
			_ = srv.Serve(ln)
		}()
	}
	return nil
}

func (s *Server) Close() error {
	var err error
	if s.http != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err = s.http.Shutdown(ctx)
	}
	if s.unixLn != nil {
		if uerr := s.unixLn.Close(); uerr != nil && err == nil {
			err = uerr
		}
	}
	return err
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.token == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		auth := r.Header.Get("Authorization")
		token := strings.TrimPrefix(auth, "Bearer ")
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "service": "roost-relay"})
}

func (s *Server) handleTargets(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	out := make([]Target, 0, len(s.targets))
	for _, t := range s.targets {
		out = append(out, t)
	}
	s.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"targets": out})
}

func (s *Server) handleRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		TargetID string          `json:"target_id"`
		Socket   string          `json:"socket,omitempty"`
		Payload  json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	sock := req.Socket
	if req.TargetID != "" {
		s.mu.RLock()
		t, ok := s.targets[req.TargetID]
		s.mu.RUnlock()
		if !ok {
			http.Error(w, "unknown target", http.StatusNotFound)
			return
		}
		sock = t.Addr
	}
	if sock == "" {
		http.Error(w, "missing target socket", http.StatusBadRequest)
		return
	}
	nc, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(r.Context(), "unix", sock)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer nc.Close()
	_ = nc.SetDeadline(time.Now().Add(25 * time.Second))
	line := append(bytes.TrimSpace(req.Payload), '\n')
	if _, err := nc.Write(line); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	resp, err := bufio.NewReader(nc).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(bytes.TrimSpace(resp))
}

// handleBinaryStream tunnels an authenticated Herdr terminal-control stream
// over WebSocket. The relay carries binary payloads unchanged; it does not
// interpret Herdr's versioned framing.
func (s *Server) handleBinaryStream(w http.ResponseWriter, r *http.Request) {
	targetID := r.URL.Query().Get("target_id")
	socket := r.URL.Query().Get("socket")
	if targetID != "" {
		s.mu.RLock()
		target, ok := s.targets[targetID]
		s.mu.RUnlock()
		if !ok {
			http.Error(w, "unknown target", http.StatusNotFound)
			return
		}
		if target.Kind != "herdr-tui" && target.Kind != "herdr-core" {
			http.Error(w, "target does not expose a Herdr control stream", http.StatusBadRequest)
			return
		}
		if socket == "" {
			socket = target.ClientAddr
			if socket == "" {
				socket = herdrClientSocketPath(target.Addr)
			}
		}
	}
	if socket == "" || !filepath.IsAbs(socket) {
		http.Error(w, "missing Herdr client socket", http.StatusBadRequest)
		return
	}
	backend, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(r.Context(), "unix", socket)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer backend.Close()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	stream := websocket.NetConn(r.Context(), ws, websocket.MessageBinary)
	// A tunnel with no traffic must still prove it is alive. A half-open
	// connection — the usual outcome of a suspended laptop or a dropped NAT
	// entry — otherwise sits here forever while both ends believe it works.
	pingStream(r.Context(), ws, streamPingInterval, streamPingTimeout, func() { _ = stream.Close() })
	finished := make(chan error, 2)
	go func() {
		_, err := io.Copy(backend, stream)
		finished <- err
	}()
	go func() {
		_, err := io.Copy(stream, backend)
		finished <- err
	}()
	select {
	case <-r.Context().Done():
	case <-finished:
	}
	_ = stream.Close()
}

// Stream liveness. A tunnel is only useful while both ends answer, and neither
// io.Copy below can tell a quiet tunnel from a dead one, so the WebSocket's own
// ping carries that judgement: a pong that does not arrive closes the stream and
// lets the two copies finish.
// They are variables so a test can shorten them; nothing in production writes
// to them.
var (
	streamPingInterval = 15 * time.Second
	streamPingTimeout  = 5 * time.Second
)

// pingStream pings ws every interval until ctx ends or the peer stops answering
// within timeout, then calls onDead once. It returns immediately; the pings run
// in the background. The durations are passed in rather than read from the
// package variables, so the goroutine owns everything it touches.
func pingStream(ctx context.Context, ws *websocket.Conn, interval, timeout time.Duration, onDead func()) {
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				pctx, cancel := context.WithTimeout(ctx, timeout)
				err := ws.Ping(pctx)
				cancel()
				if err != nil {
					onDead()
					return
				}
			}
		}
	}()
}

func herdrClientSocketPath(apiSocket string) string {
	if !filepath.IsAbs(apiSocket) {
		return ""
	}
	return strings.TrimSuffix(apiSocket, filepath.Ext(apiSocket)) + "-client.sock"
}

func (s *Server) handleHermesProxy(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	var ids []string
	for id, t := range s.targets {
		if t.Kind == "hermes" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var target Target
	if len(ids) > 0 {
		target = s.targets[ids[0]]
	}
	s.mu.RUnlock()
	if len(ids) == 0 {
		http.Error(w, "no hermes target configured", http.StatusNotFound)
		return
	}
	if len(ids) > 1 {
		http.Error(w, "several hermes targets configured; use /v1/hermes-target/<target_id>", http.StatusConflict)
		return
	}
	s.proxyHermes(w, r, target, "/v1/hermes")
}

func (s *Server) handleHermesTargetProxy(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v1/hermes-target/")
	id, _, _ := strings.Cut(rest, "/")
	if id == "" {
		http.Error(w, "missing target id", http.StatusBadRequest)
		return
	}
	s.mu.RLock()
	target, ok := s.targets[id]
	s.mu.RUnlock()
	if !ok || target.Kind != "hermes" {
		http.Error(w, "unknown hermes target", http.StatusNotFound)
		return
	}
	s.proxyHermes(w, r, target, "/v1/hermes-target/"+id)
}

func (s *Server) proxyHermes(w http.ResponseWriter, r *http.Request, target Target, prefix string) {
	u, err := url.Parse(target.Addr)
	if err != nil {
		http.Error(w, "invalid hermes target", http.StatusBadGateway)
		return
	}
	r.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
	if r.URL.Path == "" {
		r.URL.Path = "/"
	}
	httputil.NewSingleHostReverseProxy(u).ServeHTTP(w, r)
}

// RelayDialer returns a DialContext function that tunnels a virtual stream over
// an authenticated HTTP/HTTPS or Unix-socket Roost Relay endpoint for herdr RPC.
func RelayHTTPClient(endpoint, token string) (*http.Client, string, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return nil, "", err
	}
	if u.Scheme == "unix" || strings.HasPrefix(endpoint, "/") {
		sockPath := u.Path
		if sockPath == "" {
			sockPath = endpoint
		}
		tr := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", sockPath)
			},
		}
		return &http.Client{Transport: tr, Timeout: 30 * time.Second}, "http://relay.local", nil
	}
	return &http.Client{Timeout: 30 * time.Second}, strings.TrimRight(endpoint, "/"), nil
}

func callRPC(ctx context.Context, hc *http.Client, base, token, targetID, socket string, payload []byte) ([]byte, error) {
	body, err := json.Marshal(struct {
		TargetID string          `json:"target_id,omitempty"`
		Socket   string          `json:"socket,omitempty"`
		Payload  json.RawMessage `json:"payload"`
	}{
		TargetID: targetID,
		Socket:   socket,
		Payload:  json.RawMessage(bytes.TrimSpace(payload)),
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/rpc", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("relay %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}

// DialRPCStream adapts Roost Relay's /v1/rpc HTTP endpoint into a net.Conn
// that speaks line-delimited JSON-RPC, matching herdr's one-request-per-conn model.
func DialRPCStream(ctx context.Context, endpoint, token, targetID, socket string) (net.Conn, error) {
	hc, base, err := RelayHTTPClient(endpoint, token)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	pr, pw := io.Pipe()
	return &rpcStreamConn{
		ctx:      ctx,
		cancel:   cancel,
		http:     hc,
		base:     base,
		token:    token,
		targetID: targetID,
		socket:   socket,
		pr:       pr,
		pw:       pw,
	}, nil
}

// DialBinaryStream opens a persistent authenticated byte stream to a Herdr
// client socket through the relay's WebSocket endpoint.
func DialBinaryStream(ctx context.Context, endpoint, token, targetID, socket string) (net.Conn, error) {
	trimmed := strings.TrimSpace(endpoint)
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{}
	if u.Scheme == "unix" || strings.HasPrefix(trimmed, "/") {
		sockPath := u.Path
		if sockPath == "" {
			sockPath = trimmed
		}
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", sockPath)
		}
		u, _ = url.Parse("ws://relay.local")
	} else {
		switch u.Scheme {
		case "http":
			u.Scheme = "ws"
		case "https":
			u.Scheme = "wss"
		case "ws", "wss":
		default:
			return nil, fmt.Errorf("unsupported relay stream scheme %q", u.Scheme)
		}
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/stream"
	q := u.Query()
	if targetID != "" {
		q.Set("target_id", targetID)
	}
	if socket != "" {
		q.Set("socket", socket)
	}
	u.RawQuery = q.Encode()
	headers := make(http.Header)
	if token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}
	ws, err := dialStream(ctx, u.String(), tr, headers)
	if err != nil {
		tr.CloseIdleConnections()
		return nil, err
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream := websocket.NetConn(streamCtx, ws, websocket.MessageBinary)
	c := &streamConn{Conn: stream, ws: ws, cancel: cancel}
	// The relay's tunnel is judged by the same rule as the server's: a peer that
	// stops answering pings closes the stream instead of blocking the caller.
	pingStream(streamCtx, ws, streamPingInterval, streamPingTimeout, func() { _ = c.Close() })
	return c, nil
}

// streamConn owns the WebSocket behind a NetConn so closing the stream also
// stops the pings and releases the HTTP transport.
type streamConn struct {
	net.Conn
	ws     *websocket.Conn
	cancel context.CancelFunc
	once   sync.Once
}

func (c *streamConn) Close() error {
	c.once.Do(func() {
		c.cancel()
		_ = c.Conn.Close()
		_ = c.ws.CloseNow()
	})
	return nil
}

type rpcStreamConn struct {
	ctx      context.Context
	cancel   context.CancelFunc
	http     *http.Client
	base     string
	token    string
	targetID string
	socket   string
	pr       *io.PipeReader
	pw       *io.PipeWriter
	buf      bytes.Buffer
	once     sync.Mutex
	closed   bool
	dl       deadlineSet
}

// A pipe cannot interrupt a blocked read, so a deadline is enforced by closing
// it: the reader unblocks and reports the timeout the caller set.
func (c *rpcStreamConn) Read(p []byte) (int, error) {
	var n int
	err := runWithDeadline(c.dl.readAt(), c.interrupt, func() error {
		var readErr error
		n, readErr = c.pr.Read(p)
		return readErr
	})
	return n, err
}

func (c *rpcStreamConn) Write(p []byte) (int, error) {
	c.buf.Write(p)
	for {
		b := c.buf.Bytes()
		idx := bytes.IndexByte(b, '\n')
		if idx < 0 {
			break
		}
		line := append([]byte(nil), b[:idx]...)
		c.buf.Next(idx + 1)
		go func(payload []byte) {
			ctx := c.ctx
			if dl := c.dl.writeAt(); !dl.IsZero() {
				// The request inherits the connection's write deadline, so a
				// relay that stops answering fails the call instead of parking
				// the pooled connection forever.
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, dl)
				defer cancel()
			}
			resp, err := callRPC(ctx, c.http, c.base, c.token, c.targetID, c.socket, payload)
			if err != nil {
				_ = c.pw.CloseWithError(err)
				return
			}
			_, _ = c.pw.Write(append(bytes.TrimSpace(resp), '\n'))
		}(line)
	}
	return len(p), nil
}

func (c *rpcStreamConn) interrupt() { _ = c.Close() }

func (c *rpcStreamConn) Close() error {
	c.once.Lock()
	defer c.once.Unlock()
	if !c.closed {
		c.closed = true
		if c.cancel != nil {
			c.cancel()
		}
		if c.http != nil && c.http.Transport != nil {
			c.http.CloseIdleConnections()
		}
		_ = c.pw.Close()
		_ = c.pr.Close()
	}
	return nil
}

func (c *rpcStreamConn) LocalAddr() net.Addr { return &net.UnixAddr{Name: "relay-local", Net: "unix"} }
func (c *rpcStreamConn) RemoteAddr() net.Addr {
	return &net.UnixAddr{Name: "relay-remote", Net: "unix"}
}
func (c *rpcStreamConn) SetDeadline(t time.Time) error {
	c.dl.setDeadline(t)
	return nil
}

func (c *rpcStreamConn) SetReadDeadline(t time.Time) error {
	c.dl.setReadDeadline(t)
	return nil
}

func (c *rpcStreamConn) SetWriteDeadline(t time.Time) error {
	c.dl.setWriteDeadline(t)
	return nil
}
