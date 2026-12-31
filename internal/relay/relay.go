// Package relay implements Roost's authenticated remote relay server and
// client transport over HTTP/HTTPS (and Unix socket) for proxying Hermes and
// herdr runtimes cleanly across machines.
package relay

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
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
	"strconv"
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
	// Token authenticates the relay to its backend (Hermes). It is deliberately
	// omitted from /v1/targets and never returned to remote clients.
	Token string `json:"-"`
}

// Config configures a Relay Server.
type Config struct {
	ListenAddr     string   // TCP/HTTP listen address (e.g. "127.0.0.1:9443")
	SocketPath     string   // Optional Unix domain socket path for local IPC
	Token          string   // Required bearer token (auto-generated if empty when GenerateToken=true)
	Targets        []Target // Configured backend targets
	TLSCertFile    string   // Optional PEM certificate; requires TLSKeyFile
	TLSKeyFile     string   // Optional PEM private key; requires TLSCertFile
	AllowedOrigins []string // Optional browser origins (scheme://host[:port], or "*")
	Version        string   // Optional reported by /health
	// StartedAt is when the server started; Zero uses the moment NewServer is
	// called. It is what /health and /v1/server/status report as the process
	// uptime, so a person can tell a restarted server from the one they meant.
	StartedAt time.Time
	// TargetSource, when set, reports how many targets the server serves right
	// now. The built-in relay changes its targets at runtime (SetTargets), so a
	// static count from Config would be wrong; nil reads len(Config.Targets).
	TargetSource func() int
	// UploadDir is where uploaded attachments are staged for runtimes on this
	// host. Empty uses the user's cache directory (falling back to a per-uid
	// temporary directory).
	UploadDir string
	// UploadTTL is how long an uploaded attachment is kept before the relay
	// prunes it. Zero uses 24 hours.
	UploadTTL time.Duration
	// UploadMaxBytes bounds one upload. Zero uses 20 MiB.
	UploadMaxBytes int64
	// ServerStatus reports the standalone server's own state for
	// GET /v1/server/status. Nil in the desktop app's built-in relay, which
	// has no separate server binary.
	ServerStatus func() any
	// ServerUpdate performs a server upgrade for POST /v1/server/update and
	// returns the new version plus whether a restart was scheduled (false when
	// the server was already current). The handler answers before the restart
	// happens; the hook itself schedules it. Nil on the built-in relay.
	ServerUpdate func(ctx context.Context, version string) (newVersion string, restarting bool, err error)
	// Tasks is the optional Tasks API handler mounted under /v1 behind the
	// same bearer auth. Nil means the Tasks module is absent (the built-in
	// relay never sets it).
	Tasks http.Handler
	// History is the optional read-only host-history handler mounted at
	// /v1/history/ behind the same bearer auth. Nil means the relay host does
	// not expose its local agent history.
	History http.Handler
}

// Server exposes authenticated HTTP/HTTPS and Unix-socket endpoints that proxy
// Hermes REST/WS requests and herdr JSON-RPC calls.
type Server struct {
	cfg       Config
	startedAt time.Time
	token     string
	mu        sync.RWMutex
	targets   map[string]Target
	tickets   map[string]time.Time
	uploadsMu sync.Mutex
	uploads   map[string]*stagedUpload

	allowedOrigins []string
	allowAnyOrigin bool
	originErr      error

	http           *http.Server
	httpLn         net.Listener
	unix           *http.Server
	unixLn         net.Listener
	unixPath       string
	proxyTransport *http.Transport
	cancel         context.CancelFunc
	closeOnce      sync.Once
	closeErr       error
}

// GenerateToken creates a random 256-bit hex bearer token.
func GenerateToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("roost-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// ValidateTarget checks that a configured target has a supported kind and a
// usable address. It does not perform network I/O.
func ValidateTarget(t Target) error {
	if strings.TrimSpace(t.ID) == "" {
		return errors.New("empty target id")
	}
	if strings.TrimSpace(t.Addr) == "" {
		return errors.New("empty target address")
	}
	switch t.Kind {
	case "hermes":
		u, err := url.Parse(strings.TrimSpace(t.Addr))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("hermes target must be an http(s) URL, got %q", t.Addr)
		}
		if u.User != nil {
			return errors.New("hermes target URL must not contain credentials; use Target.Token")
		}
	case "herdr-tui", "herdr-core":
		if !filepath.IsAbs(t.Addr) {
			return fmt.Errorf("herdr target must be an absolute socket path, got %q", t.Addr)
		}
		if t.ClientAddr != "" && !filepath.IsAbs(t.ClientAddr) {
			return fmt.Errorf("herdr client socket must be an absolute path, got %q", t.ClientAddr)
		}
	default:
		return fmt.Errorf("unsupported target kind %q", t.Kind)
	}
	return nil
}

func canonicalOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "*" {
		return "*", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("invalid allowed origin %q (want scheme://host[:port])", raw)
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}

func normalizeOrigins(raw []string) (origins []string, allowAny bool, err error) {
	seen := map[string]bool{}
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			o, e := canonicalOrigin(part)
			if e != nil {
				return nil, false, e
			}
			if o == "*" {
				allowAny = true
				continue
			}
			if !seen[o] {
				seen[o] = true
				origins = append(origins, o)
			}
		}
	}
	if allowAny && len(origins) > 0 {
		return nil, false, errors.New("allowed origins cannot mix * with explicit origins")
	}
	return origins, allowAny, nil
}

// ValidateConfig checks a relay configuration without touching the network.
func ValidateConfig(cfg Config) error {
	if strings.TrimSpace(cfg.Token) == "" {
		return errors.New("relay: refusing to start without an authentication token")
	}
	if strings.TrimSpace(cfg.ListenAddr) == "" && strings.TrimSpace(cfg.SocketPath) == "" {
		return errors.New("relay: no listen address or Unix socket configured")
	}
	if (cfg.TLSCertFile == "") != (cfg.TLSKeyFile == "") {
		return errors.New("relay: TLS requires both a certificate file and a key file")
	}
	if _, _, err := normalizeOrigins(cfg.AllowedOrigins); err != nil {
		return err
	}
	for _, t := range cfg.Targets {
		if err := ValidateTarget(t); err != nil {
			return fmt.Errorf("relay target %q: %w", t.ID, err)
		}
	}
	return nil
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
	origins, allowAny, originErr := normalizeOrigins(cfg.AllowedOrigins)
	startedAt := cfg.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now()
	}
	return &Server{
		cfg:            cfg,
		startedAt:      startedAt,
		token:          cfg.Token,
		targets:        targets,
		tickets:        make(map[string]time.Time),
		allowedOrigins: origins,
		allowAnyOrigin: allowAny,
		originErr:      originErr,
		proxyTransport: &http.Transport{
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     false,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			ExpectContinueTimeout: time.Second,
		},
	}
}

// Token returns the active bearer token.
func (s *Server) Token() string { return s.token }

// SetTargets replaces the sources the relay exposes without restarting its
// listener, so saving or enabling a source does not interrupt other clients.
// Invalid targets are ignored.
func (s *Server) SetTargets(targets []Target) {
	next := make(map[string]Target, len(targets))
	for _, t := range targets {
		if ValidateTarget(t) == nil {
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
	mux.HandleFunc("/v1/ticket", s.withAuth(s.handleTicket))
	mux.HandleFunc("/v1/targets", s.withAuth(s.handleTargets))
	mux.HandleFunc("/v1/rpc", s.withAuth(s.handleRPC))
	mux.HandleFunc("/v1/rpc-stream", s.withStreamAuth(s.handleRPCStream))
	mux.HandleFunc("/v1/stream", s.withStreamAuth(s.handleBinaryStream))
	mux.HandleFunc("/v1/file", s.withAuth(s.handleFile))
	mux.HandleFunc("/v1/file-tail", s.withAuth(s.handleFileTail))
	mux.HandleFunc("/v1/worktree/changes", s.withAuth(s.handleWorktreeChanges))
	mux.HandleFunc("/v1/worktree/patch", s.withAuth(s.handleWorktreePatch))
	mux.HandleFunc("/v1/uploads", s.withAuth(s.handleUpload))
	mux.HandleFunc("/v1/uploads/init", s.withAuth(s.handleUploadInit))
	mux.HandleFunc("/v1/uploads/", s.withAuth(s.handleUploadSession))
	mux.HandleFunc("/v1/hermes/", s.withProxyAuth(s.handleHermesProxy))
	mux.HandleFunc("/v1/hermes-target/", s.withProxyAuth(s.handleHermesTargetProxy))
	mux.HandleFunc("/v1/server/status", s.withAuth(s.handleServerStatus))
	mux.HandleFunc("/v1/server/update", s.withAuth(s.handleServerUpdate))
	if s.cfg.History != nil {
		mux.HandleFunc("/v1/history/", s.withAuth(s.cfg.History.ServeHTTP))
	}
	if s.cfg.Tasks != nil {
		// The Tasks handler owns paths below /v1 (see internal/tasks/api.go);
		// strip the prefix so it sees the same routes the client library calls.
		tasks := http.StripPrefix("/v1", s.cfg.Tasks)
		for _, path := range []string{
			"/v1/capabilities", "/v1/task-spaces", "/v1/task-spaces/",
			"/v1/task-agents", "/v1/task-agents/",
			"/v1/task-host", "/v1/task-runtime", "/v1/tasks", "/v1/tasks/", "/v1/task-events", "/v1/git/",
			"/v1/task-uploads", "/v1/task-uploads/",
			"/v1/inbox", "/v1/inbox/ack", "/v1/inbox/ack-all",
		} {
			mux.HandleFunc(path, s.withAuth(tasks.ServeHTTP))
		}
	}
	return s.withCORS(withGzip(mux))
}

func (s *Server) originAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(r.Host, u.Host) {
		return true
	}
	if s.allowAnyOrigin {
		return true
	}
	candidate := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
	for _, allowed := range s.allowedOrigins {
		if strings.EqualFold(candidate, allowed) {
			return true
		}
	}
	return false
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			if !s.originAllowed(r) {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Max-Age", "600")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) Start(ctx context.Context) error {
	if s.originErr != nil {
		return fmt.Errorf("relay: %w", s.originErr)
	}
	if err := ValidateConfig(s.cfg); err != nil {
		return err
	}
	if s.cfg.ListenAddr == "" && s.cfg.SocketPath == "" {
		return errors.New("relay: no listen address or Unix socket configured")
	}
	var tlsCfg *tls.Config
	if s.cfg.TLSCertFile != "" {
		cert, err := tls.LoadX509KeyPair(s.cfg.TLSCertFile, s.cfg.TLSKeyFile)
		if err != nil {
			return fmt.Errorf("relay: load TLS certificate: %w", err)
		}
		tlsCfg = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	}
	handler := s.Handler()
	newHTTPServer := func() *http.Server {
		return &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    1 << 20,
		}
	}
	var tcpLn, unixLn net.Listener
	var err error
	if s.cfg.ListenAddr != "" {
		tcpLn, err = net.Listen("tcp", s.cfg.ListenAddr)
		if err != nil {
			return err
		}
		if tlsCfg != nil {
			tcpLn = tls.NewListener(tcpLn, tlsCfg)
		}
	}
	if s.cfg.SocketPath != "" {
		sock := s.cfg.SocketPath
		if mkErr := os.MkdirAll(filepath.Dir(sock), 0o700); mkErr != nil {
			if tcpLn != nil {
				_ = tcpLn.Close()
			}
			return fmt.Errorf("relay: create socket dir: %w", mkErr)
		}
		_ = os.Remove(sock)
		unixLn, err = net.Listen("unix", sock)
		if err != nil {
			if tcpLn != nil {
				_ = tcpLn.Close()
			}
			return err
		}
		_ = os.Chmod(sock, 0o600)
	}
	if tcpLn != nil {
		s.httpLn = tcpLn
		s.http = newHTTPServer()
	}
	if unixLn != nil {
		s.unixLn = unixLn
		s.unix = newHTTPServer()
		s.unixPath = s.cfg.SocketPath
	}
	// Both listeners are bound; only now start serving so a partial failure
	// never leaves one endpoint behind.
	if s.http != nil {
		go func() { _ = s.http.Serve(tcpLn) }()
	}
	if s.unix != nil {
		go func() { _ = s.unix.Serve(unixLn) }()
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	go s.uploadCleanupLoop(runCtx)
	go func() {
		<-runCtx.Done()
		_ = s.Close()
	}()
	return nil
}

func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		var first error
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if s.http != nil {
			if err := s.http.Shutdown(shutCtx); err != nil {
				first = err
			}
		}
		if s.unix != nil {
			if err := s.unix.Shutdown(shutCtx); err != nil && first == nil {
				first = err
			}
		}
		if s.unixLn != nil {
			if err := s.unixLn.Close(); err != nil && !errors.Is(err, net.ErrClosed) && first == nil {
				first = err
			}
		}
		if s.unixPath != "" {
			_ = os.Remove(s.unixPath)
		}
		if s.proxyTransport != nil {
			s.proxyTransport.CloseIdleConnections()
		}
		s.closeErr = first
	})
	return s.closeErr
}

func bearerToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	scheme, token, ok := strings.Cut(auth, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

func (s *Server) authorizedHeader(r *http.Request) bool {
	if s.token == "" {
		return false
	}
	token := bearerToken(r)
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) == 1
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorizedHeader(r) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="roost-relay"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// withProxyAuth accepts the normal bearer header or a single-use relay ticket
// in relay_ticket, so a browser WebSocket (which cannot set Authorization) can
// still authenticate to the Hermes proxy. The backend's own ticket parameter
// keeps its own name and is forwarded untouched.
func (s *Server) withProxyAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.authorizedHeader(r) || s.consumeTicket(r.URL.Query().Get("relay_ticket")) {
			next(w, r)
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="roost-relay"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}
}

func (s *Server) withStreamAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.authorizedHeader(r) {
			next(w, r)
			return
		}
		if s.consumeTicket(r.URL.Query().Get("ticket")) {
			next(w, r)
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="roost-relay"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}
}

func (s *Server) handleTicket(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		http.Error(w, "could not create ticket", http.StatusInternalServerError)
		return
	}
	ticket := hex.EncodeToString(b[:])
	expires := time.Now().Add(30 * time.Second)
	s.mu.Lock()
	now := time.Now()
	for k, exp := range s.tickets {
		if now.After(exp) {
			delete(s.tickets, k)
		}
	}
	if len(s.tickets) >= 4096 {
		s.mu.Unlock()
		http.Error(w, "too many active tickets", http.StatusServiceUnavailable)
		return
	}
	s.tickets[ticket] = expires
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ticket": ticket, "expires_in": 30})
}

func (s *Server) consumeTicket(ticket string) bool {
	if ticket == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.tickets[ticket]
	if !ok {
		return false
	}
	delete(s.tickets, ticket)
	return time.Now().Before(exp)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	body := map[string]any{"ok": true, "service": "roost-relay"}
	if s.cfg.Version != "" {
		body["version"] = s.cfg.Version
	}
	if !s.startedAt.IsZero() {
		body["started_at"] = s.startedAt.UTC().Format(time.RFC3339)
		body["uptime_s"] = int64(time.Since(s.startedAt).Seconds())
	}
	body["targets"] = s.targetCount()
	_ = json.NewEncoder(w).Encode(body)
}

// targetCount is how many targets the server serves now.
func (s *Server) targetCount() int {
	if s.cfg.TargetSource != nil {
		return s.cfg.TargetSource()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.targets)
}

// handleServerStatus answers GET /v1/server/status when the server exposes a
// status hook (the standalone roostd does; the app's built-in relay does not).
func (s *Server) handleServerStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.cfg.ServerStatus == nil {
		http.Error(w, "this relay does not manage a server", http.StatusNotImplemented)
		return
	}
	payload := s.cfg.ServerStatus()
	// Give every caller the same uptime facts the health probe reports, so a
	// remote client can tell a restarted server from the one it was talking to.
	if m, ok := payload.(map[string]any); ok {
		if _, set := m["started_at"]; !set && !s.startedAt.IsZero() {
			m["started_at"] = s.startedAt.UTC().Format(time.RFC3339)
			m["uptime_s"] = int64(time.Since(s.startedAt).Seconds())
		}
		if _, set := m["targets"]; !set {
			m["targets"] = s.targetCount()
		}
		payload = m
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

// handleServerUpdate answers POST /v1/server/update: a remote client asks the
// standalone server to upgrade itself (optionally to a pinned version) and
// restart. roostd runs no periodic update check; this endpoint is the trigger.
func (s *Server) handleServerUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.cfg.ServerUpdate == nil {
		http.Error(w, "this relay cannot update itself", http.StatusNotImplemented)
		return
	}
	var req struct {
		Version string `json:"version"`
	}
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		if err != nil {
			http.Error(w, "cannot read request body", http.StatusBadRequest)
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				http.Error(w, "body must be a JSON object", http.StatusBadRequest)
				return
			}
		}
	}
	newVersion, restarting, err := s.cfg.ServerUpdate(r.Context(), strings.TrimSpace(req.Version))
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": newVersion, "restarting": restarting})
}

func (s *Server) handleTargets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	out := make([]Target, 0, len(s.targets))
	for _, t := range s.targets {
		out = append(out, t)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"targets": out})
}

// maxRelayFileTail bounds the tail bytes one file-tail request may return. A
// session metadata reader needs at most 512 KiB; the ceiling keeps the relay
// from becoming a general-purpose file download endpoint.
const maxRelayFileTail = 1 << 20

// handleFileTail returns the last bytes of a session file on the relay host.
// It exists so a remote herdr pane can read its agent's model and context from
// the same session file a local pane reads, instead of only the Pi extension's
// tokens. Paths must be absolute and targets must be herdr runtimes.
func (s *Server) handleFileTail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	if q.Get("socket") != "" {
		http.Error(w, "socket override is not allowed; use target_id", http.StatusBadRequest)
		return
	}
	targetID, path := q.Get("target_id"), q.Get("path")
	if targetID == "" || path == "" || !filepath.IsAbs(path) {
		http.Error(w, "missing target_id or absolute path", http.StatusBadRequest)
		return
	}
	s.mu.RLock()
	target, ok := s.targets[targetID]
	s.mu.RUnlock()
	if !ok {
		http.Error(w, "unknown target", http.StatusNotFound)
		return
	}
	if target.Kind != "herdr-tui" && target.Kind != "herdr-core" {
		http.Error(w, "target does not expose session files", http.StatusBadRequest)
		return
	}
	max := int64(512 << 10)
	if raw := q.Get("max"); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			max = v
		}
	}
	if max > maxRelayFileTail {
		max = maxRelayFileTail
	}
	st, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "file not found", http.StatusNotFound)
			return
		}
		http.Error(w, "cannot read file", http.StatusInternalServerError)
		return
	}
	if !st.Mode().IsRegular() {
		http.Error(w, "file not found", http.StatusNotFound)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "cannot read file", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	start := st.Size() - max
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		http.Error(w, "cannot read file", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Roost-File-Size", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("X-Roost-File-Mod", strconv.FormatInt(st.ModTime().Unix(), 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(f, max))
}

// handleFile streams a session file from a herdr host, starting at offset.
// It is the relay counterpart of FetchSSHFile: a remote pane mirrors the
// agent's own transcript instead of reading only the terminal's recent screen,
// and resumes from the bytes it already copied when the agent appends.
func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	if q.Get("socket") != "" {
		http.Error(w, "socket override is not allowed; use target_id", http.StatusBadRequest)
		return
	}
	targetID, path := q.Get("target_id"), q.Get("path")
	if targetID == "" || path == "" || !filepath.IsAbs(path) {
		http.Error(w, "missing target_id or absolute path", http.StatusBadRequest)
		return
	}
	s.mu.RLock()
	target, ok := s.targets[targetID]
	s.mu.RUnlock()
	if !ok {
		http.Error(w, "unknown target", http.StatusNotFound)
		return
	}
	if target.Kind != "herdr-tui" && target.Kind != "herdr-core" {
		http.Error(w, "target does not expose session files", http.StatusBadRequest)
		return
	}
	offset := int64(0)
	if raw := q.Get("offset"); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			offset = v
		}
	}
	prefixHash := strings.TrimSpace(q.Get("prefix_hash"))
	if offset == 0 {
		prefixHash = ""
	}
	knownMod := int64(-1)
	if raw := q.Get("known_mod"); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			knownMod = v
		}
	}
	st, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "file not found", http.StatusNotFound)
			return
		}
		http.Error(w, "cannot read file", http.StatusInternalServerError)
		return
	}
	if !st.Mode().IsRegular() {
		http.Error(w, "file not found", http.StatusNotFound)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "file not found", http.StatusNotFound)
		} else if errors.Is(err, os.ErrPermission) {
			http.Error(w, "permission denied", http.StatusForbidden)
		} else {
			http.Error(w, "cannot read file", http.StatusInternalServerError)
		}
		return
	}
	defer f.Close()
	mod := st.ModTime().Unix()
	remotePrefix := "-"
	if offset > 0 && st.Size() >= offset {
		// An unchanged file with the caller's mtime answers from the prefix it
		// already has, avoiding a full-file hash on every metadata check.
		if st.Size() == offset && knownMod >= 0 && mod == knownMod && prefixHash != "" {
			remotePrefix = prefixHash
		} else {
			h := sha256.New()
			if _, err := io.CopyN(h, f, offset); err == nil {
				remotePrefix = hex.EncodeToString(h.Sum(nil))
			}
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Roost-File-Size", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("X-Roost-File-Mod", strconv.FormatInt(mod, 10))
	w.Header().Set("X-Roost-File-Prefix", remotePrefix)
	w.WriteHeader(http.StatusOK)
	if st.Size() > offset {
		if _, err := f.Seek(offset, io.SeekStart); err == nil {
			_, _ = io.Copy(w, f)
		}
	}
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
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// A relay only reaches targets its operator configured; an arbitrary
	// socket path from a client would turn it into a local Unix-socket proxy.
	if req.Socket != "" {
		http.Error(w, "socket override is not allowed; use target_id", http.StatusBadRequest)
		return
	}
	if req.TargetID == "" {
		http.Error(w, "missing target_id", http.StatusBadRequest)
		return
	}
	s.mu.RLock()
	t, ok := s.targets[req.TargetID]
	s.mu.RUnlock()
	if !ok {
		http.Error(w, "unknown target", http.StatusNotFound)
		return
	}
	if t.Kind != "herdr-tui" && t.Kind != "herdr-core" {
		http.Error(w, "target does not expose JSON-RPC", http.StatusBadRequest)
		return
	}
	payload := bytes.TrimSpace(req.Payload)
	if len(payload) == 0 || !json.Valid(payload) || bytes.ContainsAny(payload, "\r\n") {
		http.Error(w, "payload must be one JSON line", http.StatusBadRequest)
		return
	}
	nc, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(r.Context(), "unix", t.Addr)
	if err != nil {
		http.Error(w, "backend unavailable", http.StatusBadGateway)
		return
	}
	defer nc.Close()
	stop := context.AfterFunc(r.Context(), func() { _ = nc.Close() })
	defer stop()
	deadline := time.Now().Add(25 * time.Second)
	if d, ok := r.Context().Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = nc.SetDeadline(deadline)
	if _, err := nc.Write(append(payload, '\n')); err != nil {
		http.Error(w, "backend write failed", http.StatusBadGateway)
		return
	}
	const maxResponse = 16 << 20
	resp, readErr := bufio.NewReader(io.LimitReader(nc, maxResponse)).ReadBytes('\n')
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		http.Error(w, "backend read failed", http.StatusBadGateway)
		return
	}
	if len(resp) == maxResponse && resp[len(resp)-1] != '\n' {
		http.Error(w, "backend response too large", http.StatusBadGateway)
		return
	}
	resp = bytes.TrimSpace(resp)
	if len(resp) == 0 {
		http.Error(w, "empty backend response", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(resp)
}

// forwardRPCOnce sends one JSON-RPC line to a Herdr point-to-point socket and
// returns its single answer line. Herdr closes the connection after answering,
// so each request gets its own backend connection while the client-side stream
// stays shared.
func forwardRPCOnce(ctx context.Context, addr string, payload []byte) ([]byte, error) {
	nc, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", addr)
	if err != nil {
		return nil, err
	}
	defer nc.Close()
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer stop()
	deadline := time.Now().Add(25 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = nc.SetDeadline(deadline)
	if _, err := nc.Write(append(payload, '\n')); err != nil {
		return nil, err
	}
	const maxResponse = 16 << 20
	resp, readErr := bufio.NewReader(io.LimitReader(nc, maxResponse)).ReadBytes('\n')
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, readErr
	}
	if len(resp) == maxResponse && resp[len(resp)-1] != '\n' {
		return nil, errors.New("backend response too large")
	}
	resp = bytes.TrimSpace(resp)
	if len(resp) == 0 {
		return nil, errors.New("empty backend response")
	}
	return resp, nil
}

func readRelayStreamLine(rd *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := rd.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > max {
			return nil, fmt.Errorf("line longer than %d bytes", max)
		}
		if err == nil {
			return buf, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(buf) > 0 {
			return buf, nil
		}
		return nil, err
	}
}

func rpcStreamErrorLine(id json.RawMessage, code, message string) []byte {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	line, _ := json.Marshal(struct {
		ID    json.RawMessage `json:"id"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{ID: id, Error: struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{Code: code, Message: message}})
	return line
}

// handleRPCStream carries many JSON-RPC requests over one authenticated
// WebSocket. Requests are still one-shot to Herdr (its API accepts one request
// per connection), but the client keeps a single link to the relay instead of
// opening a new HTTP request for every read or switch. Streaming methods such
// as events.subscribe ask for mode=raw, which tunnels the API socket directly so
// their unsolicited event lines are never mixed into the multiplexed answers.
func (s *Server) handleRPCStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	if q.Get("socket") != "" {
		http.Error(w, "socket override is not allowed; use target_id", http.StatusBadRequest)
		return
	}
	targetID := q.Get("target_id")
	if targetID == "" {
		http.Error(w, "missing target_id", http.StatusBadRequest)
		return
	}
	s.mu.RLock()
	target, ok := s.targets[targetID]
	s.mu.RUnlock()
	if !ok {
		http.Error(w, "unknown target", http.StatusNotFound)
		return
	}
	if target.Kind != "herdr-tui" && target.Kind != "herdr-core" {
		http.Error(w, "target does not expose JSON-RPC", http.StatusBadRequest)
		return
	}
	if q.Get("mode") == "raw" {
		backend, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(r.Context(), "unix", target.Addr)
		if err != nil {
			http.Error(w, "backend unavailable", http.StatusBadGateway)
			return
		}
		s.proxyWebSocket(w, r, backend)
		return
	}
	ws, err := s.acceptWebSocket(w, r)
	if err != nil {
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	stream := websocket.NetConn(r.Context(), ws, websocket.MessageBinary)
	startPingStream(r.Context(), ws, "", nil, func() { _ = stream.Close() })

	rd := bufio.NewReaderSize(stream, 64<<10)
	var writeMu sync.Mutex
	// Bound concurrent backend connections per stream so one client cannot
	// turn a multiplexed link into an unbounded fan-out.
	inflight := make(chan struct{}, 32)
	for {
		line, err := readRelayStreamLine(rd, 4<<20)
		if err != nil {
			return
		}
		payload := bytes.TrimSpace(line)
		if len(payload) == 0 {
			continue
		}
		var id json.RawMessage
		if json.Valid(payload) {
			var head struct {
				ID json.RawMessage `json:"id"`
			}
			_ = json.Unmarshal(payload, &head)
			id = head.ID
		}
		select {
		case inflight <- struct{}{}:
		case <-r.Context().Done():
			return
		}
		go func(payload []byte, id json.RawMessage) {
			defer func() { <-inflight }()
			var answer []byte
			if !json.Valid(payload) {
				answer = rpcStreamErrorLine(id, "invalid_request", "payload must be one JSON line")
			} else if resp, err := forwardRPCOnce(r.Context(), target.Addr, payload); err != nil {
				if r.Context().Err() != nil {
					return
				}
				answer = rpcStreamErrorLine(id, "relay_unavailable", err.Error())
			} else {
				answer = resp
			}
			writeMu.Lock()
			_, _ = stream.Write(append(answer, '\n'))
			writeMu.Unlock()
		}(append([]byte(nil), payload...), append(json.RawMessage(nil), id...))
	}
}

func (s *Server) acceptWebSocket(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	acceptOpts := &websocket.AcceptOptions{
		OriginPatterns:  append([]string(nil), s.allowedOrigins...),
		CompressionMode: websocket.CompressionContextTakeover,
	}
	if s.allowAnyOrigin {
		acceptOpts.InsecureSkipVerify = true
	}
	return websocket.Accept(w, r, acceptOpts)
}

// proxyWebSocket tunnels raw bytes between an accepted WebSocket and one
// backend socket. The relay does not interpret the payload.
func (s *Server) proxyWebSocket(w http.ResponseWriter, r *http.Request, backend net.Conn) {
	defer backend.Close()
	ws, err := s.acceptWebSocket(w, r)
	if err != nil {
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	stream := websocket.NetConn(r.Context(), ws, websocket.MessageBinary)
	// A tunnel with no traffic must still prove it is alive. A half-open
	// connection — the usual outcome of a suspended laptop or a dropped NAT
	// entry — otherwise sits here forever while both ends believe it works.
	startPingStream(r.Context(), ws, "", nil, func() { _ = stream.Close() })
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

// handleBinaryStream tunnels an authenticated Herdr terminal-control stream
// over WebSocket. The relay carries binary payloads unchanged; it does not
// interpret Herdr's versioned framing.
func (s *Server) handleBinaryStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	if q.Get("socket") != "" {
		http.Error(w, "socket override is not allowed; use target_id", http.StatusBadRequest)
		return
	}
	targetID := q.Get("target_id")
	if targetID == "" {
		http.Error(w, "missing target_id", http.StatusBadRequest)
		return
	}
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
	socket := target.ClientAddr
	if socket == "" {
		socket = herdrClientSocketPath(target.Addr)
	}
	if socket == "" || !filepath.IsAbs(socket) {
		http.Error(w, "missing Herdr client socket", http.StatusBadRequest)
		return
	}
	backend, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(r.Context(), "unix", socket)
	if err != nil {
		http.Error(w, "backend unavailable", http.StatusBadGateway)
		return
	}
	s.proxyWebSocket(w, r, backend)
}

func herdrClientSocketPath(apiSocket string) string {
	if apiSocket == "" || strings.Contains(apiSocket, "://") || !absoluteSocketPath(apiSocket) {
		return ""
	}
	return strings.TrimSuffix(apiSocket, socketPathExt(apiSocket)) + "-client.sock"
}

// absoluteSocketPath recognizes both POSIX paths and Windows drive/UNC paths
// on every host. The remote herdr runs on Linux, so its socket path starts
// with a slash even when the client runs on Windows, where filepath.IsAbs
// would reject it.
func absoluteSocketPath(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) {
		return true
	}
	if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		c := p[0]
		return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
	}
	return false
}

// socketPathExt returns the extension of the final path component, whichever
// separator style the path uses.
func socketPathExt(p string) string {
	sep := strings.LastIndexAny(p, `\/`)
	dot := strings.LastIndexByte(p, '.')
	if dot <= sep {
		return ""
	}
	return p[dot:]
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
	escaped := strings.TrimPrefix(r.URL.EscapedPath(), "/v1/hermes-target/")
	escapedID, _, _ := strings.Cut(escaped, "/")
	id, err := url.PathUnescape(escapedID)
	if err != nil || id == "" {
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

func hermesLoopback(u *url.URL) bool {
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) proxyHermes(w http.ResponseWriter, r *http.Request, target Target, prefix string) {
	u, err := url.Parse(strings.TrimSpace(target.Addr))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		http.Error(w, "invalid hermes target", http.StatusBadGateway)
		return
	}
	r.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
	if r.URL.Path == "" {
		r.URL.Path = "/"
	}
	r.URL.RawPath = ""
	if q := r.URL.Query(); q.Has("relay_ticket") {
		q.Del("relay_ticket")
		r.URL.RawQuery = q.Encode()
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	director := proxy.Director
	proxy.Director = func(req *http.Request) {
		director(req)
		// Never forward the relay credential to a backend, and do not let a
		// caller substitute their own backend credential.
		req.Header.Del("Authorization")
		req.Header.Del("X-Hermes-Session-Token")
		if target.Token != "" {
			if hermesLoopback(u) {
				req.Header.Set("X-Hermes-Session-Token", target.Token)
			} else {
				req.Header.Set("Authorization", "Bearer "+target.Token)
			}
		}
		if req.Header.Get("Origin") != "" {
			req.Header.Set("Origin", u.Scheme+"://"+u.Host)
		}
		req.Host = u.Host
	}
	proxy.Transport = s.proxyTransport
	proxy.FlushInterval = -1
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "hermes target unavailable", http.StatusBadGateway)
	}
	proxy.ServeHTTP(w, r)
}

// sharedRelayTransport returns one HTTP transport per relay endpoint. Each
// herdr RPC or terminal stream used to create its own client and transport, so
// every request paid a fresh TCP/TLS handshake to the relay even though relays
// keep HTTP connections alive. Sharing the transport lets request/response
// traffic reuse one connection; closing a stream no longer tears down the
// pool. A short idleness timeout closes unused connections on its own.
func sharedRelayTransport(endpoint string) (*http.Transport, error) {
	trimmed := strings.TrimSpace(endpoint)
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "unix" || strings.HasPrefix(trimmed, "/") {
		sockPath := u.Path
		if sockPath == "" {
			sockPath = trimmed
		}
		key := "unix:" + sockPath
		if v, ok := relayTransports.Load(key); ok {
			return v.(*http.Transport), nil
		}
		tr := &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", sockPath)
			},
			MaxIdleConns:        8,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     90 * time.Second,
		}
		actual, _ := relayTransports.LoadOrStore(key, tr)
		if prev, ok := actual.(*http.Transport); ok {
			return prev, nil
		}
		return tr, nil
	}
	key := "tcp:" + strings.TrimRight(trimmed, "/")
	if v, ok := relayTransports.Load(key); ok {
		return v.(*http.Transport), nil
	}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	actual, _ := relayTransports.LoadOrStore(key, tr)
	if prev, ok := actual.(*http.Transport); ok {
		return prev, nil
	}
	return tr, nil
}

// relayDialStatusError marks a WebSocket handshake that reached an HTTP server
// but was not upgraded, which is how an older relay without a newer endpoint
// answers. A transport failure has no response and must stay an error.
type relayDialStatusError struct {
	status int
	err    error
}

func (e *relayDialStatusError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return fmt.Sprintf("relay: websocket handshake failed (status %d)", e.status)
}

func (e *relayDialStatusError) Unwrap() error { return e.err }

// canFallBackToHTTPRPC reports whether a failed stream handshake means "this
// relay does not serve the upgraded endpoint" rather than "the relay is
// unreachable". The JS websocket API does not expose the HTTP status, so there
// any handshake failure is treated as fallbackable and the HTTP call reports
// the real transport error.
func canFallBackToHTTPRPC(err error) bool {
	var status *relayDialStatusError
	return errors.As(err, &status)
}

var relayTransports sync.Map // endpoint key -> *http.Transport

// RelayHTTPClient returns an HTTP client for the relay endpoint. The
// transport is shared across connections to the same endpoint so repeated RPC
// calls reuse an established connection instead of handshaking again.
func RelayHTTPClient(endpoint, token string) (*http.Client, string, error) {
	trimmed := strings.TrimSpace(endpoint)
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, "", err
	}
	tr, err := sharedRelayTransport(trimmed)
	if err != nil {
		return nil, "", err
	}
	if u.Scheme == "unix" || strings.HasPrefix(trimmed, "/") {
		return &http.Client{Transport: tr, Timeout: 30 * time.Second}, "http://relay.local", nil
	}
	return &http.Client{Transport: tr, Timeout: 30 * time.Second}, strings.TrimRight(trimmed, "/"), nil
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

// FetchRelayFile streams a session file from the relay host, matching
// FetchSSHFile: offset bytes are already mirrored locally, only the remainder
// is written to dst, and prefixHash/knownMod let the far side answer whether
// the copied prefix is still valid.
func FetchRelayFile(ctx context.Context, endpoint, token, targetID, path string, offset int64, prefixHash string, dst io.Writer) (size, mod int64, remotePrefix string, err error) {
	return FetchRelayFileKnown(ctx, endpoint, token, targetID, path, offset, prefixHash, -1, dst)
}

// FetchRelayFileKnown is FetchRelayFile with the mtime the mirror last saw.
func FetchRelayFileKnown(ctx context.Context, endpoint, token, targetID, path string, offset int64, prefixHash string, knownMod int64, dst io.Writer) (size, mod int64, remotePrefix string, err error) {
	if offset < 0 {
		offset = 0
	}
	if offset == 0 {
		prefixHash = ""
	}
	hc, base, err := RelayHTTPClient(endpoint, token)
	if err != nil {
		return 0, 0, "", err
	}
	stream := *hc
	stream.Timeout = 2 * time.Minute
	u, err := url.Parse(base + "/v1/file")
	if err != nil {
		return 0, 0, "", err
	}
	q := u.Query()
	q.Set("target_id", targetID)
	q.Set("path", path)
	q.Set("offset", strconv.FormatInt(offset, 10))
	if prefixHash != "" {
		q.Set("prefix_hash", prefixHash)
	}
	if knownMod >= 0 {
		q.Set("known_mod", strconv.FormatInt(knownMod, 10))
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, 0, "", err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := stream.Do(req)
	if err != nil {
		return 0, 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		if resp.StatusCode == http.StatusNotFound {
			return 0, 0, "", fmt.Errorf("%w: %s", os.ErrNotExist, path)
		}
		if resp.StatusCode == http.StatusForbidden {
			return 0, 0, "", fmt.Errorf("%w: %s", os.ErrPermission, path)
		}
		return 0, 0, "", fmt.Errorf("relay %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	size, _ = strconv.ParseInt(resp.Header.Get("X-Roost-File-Size"), 10, 64)
	mod, _ = strconv.ParseInt(resp.Header.Get("X-Roost-File-Mod"), 10, 64)
	remotePrefix = resp.Header.Get("X-Roost-File-Prefix")
	if remotePrefix == "" {
		remotePrefix = "-"
	}
	if _, err := io.Copy(dst, resp.Body); err != nil {
		return 0, 0, remotePrefix, err
	}
	return size, mod, remotePrefix, nil
}

// FetchRelayFileTail reads the last maxBytes of a session file on the relay
// host. It mirrors FetchSSHFileTail for relay-http sources so remote panes get
// the same model, reasoning and context readings as local ones.
func FetchRelayFileTail(ctx context.Context, endpoint, token, targetID, path string, maxBytes int64, dst io.Writer) (size, mod int64, err error) {
	hc, base, err := RelayHTTPClient(endpoint, token)
	if err != nil {
		return 0, 0, err
	}
	u, err := url.Parse(base + "/v1/file-tail")
	if err != nil {
		return 0, 0, err
	}
	q := u.Query()
	q.Set("target_id", targetID)
	q.Set("path", path)
	if maxBytes > 0 {
		q.Set("max", strconv.FormatInt(maxBytes, 10))
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		if resp.StatusCode == http.StatusNotFound {
			return 0, 0, fmt.Errorf("%w: %s", os.ErrNotExist, path)
		}
		return 0, 0, fmt.Errorf("relay %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	size, _ = strconv.ParseInt(resp.Header.Get("X-Roost-File-Size"), 10, 64)
	mod, _ = strconv.ParseInt(resp.Header.Get("X-Roost-File-Mod"), 10, 64)
	if _, err := io.Copy(dst, io.LimitReader(resp.Body, maxRelayFileTail+1)); err != nil {
		return 0, 0, err
	}
	return size, mod, nil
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

// dialRelayWebSocket opens an authenticated relay WebSocket at path with the
// caller's extra query parameters. Both the terminal tunnel and the RPC stream
// share the same endpoint parsing so unix sockets and Bearer/ticket auth behave
// identically everywhere.
func dialRelayWebSocket(ctx context.Context, endpoint, token, targetID, path string, extra url.Values) (*websocket.Conn, error) {
	trimmed := strings.TrimSpace(endpoint)
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, err
	}
	tr, terr := sharedRelayTransport(trimmed)
	if terr != nil {
		return nil, terr
	}
	var ticketBase string
	if u.Scheme == "unix" || strings.HasPrefix(trimmed, "/") {
		sockPath := u.Path
		if sockPath == "" {
			sockPath = trimmed
		}
		_ = sockPath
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
		bu := *u
		switch bu.Scheme {
		case "ws":
			bu.Scheme = "http"
		case "wss":
			bu.Scheme = "https"
		}
		bu.RawQuery = ""
		bu.Fragment = ""
		ticketBase = strings.TrimRight(bu.String(), "/")
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	q := u.Query()
	for key, values := range extra {
		for _, value := range values {
			q.Set(key, value)
		}
	}
	if targetID != "" {
		q.Set("target_id", targetID)
	}
	u.RawQuery = q.Encode()
	headers := make(http.Header)
	if token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}
	return dialStream(ctx, u.String(), tr, headers, ticketBase, token)
}

// DialBinaryStream opens a persistent authenticated byte stream to a Herdr
// client socket through the relay's WebSocket endpoint.
func DialBinaryStream(ctx context.Context, endpoint, token, targetID, socket string) (net.Conn, error) {
	extra := url.Values{}
	if socket != "" {
		extra.Set("socket", socket)
	}
	ws, err := dialRelayWebSocket(ctx, endpoint, token, targetID, "/v1/stream", extra)
	if err != nil {
		return nil, err
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream := websocket.NetConn(streamCtx, ws, websocket.MessageBinary)
	c := &streamConn{Conn: stream, ws: ws, cancel: cancel}
	// The relay's tunnel is judged by the same rule as the server's: a peer that
	// stops answering pings closes the stream instead of blocking the caller.
	startPingStream(streamCtx, ws, relayRTTKey(endpoint, token, targetID), nil, func() { _ = c.Close() })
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

	writeMu   sync.Mutex
	reqs      chan []byte
	startOnce sync.Once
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

func (c *rpcStreamConn) isClosed() bool {
	c.once.Lock()
	defer c.once.Unlock()
	return c.closed
}

func (c *rpcStreamConn) start() {
	c.startOnce.Do(func() {
		c.reqs = make(chan []byte, 16)
		go c.serve()
	})
}

// serve sends queued JSON-RPC requests in the order they were written and
// writes each response back in that same order. Serialising here keeps the
// line-delimited stream consistent even when callers pipeline requests.
func (c *rpcStreamConn) serve() {
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case payload := <-c.reqs:
			callCtx := ctx
			var cancel context.CancelFunc
			if dl := c.dl.writeAt(); !dl.IsZero() {
				callCtx, cancel = context.WithDeadline(ctx, dl)
			}
			resp, err := callRPC(callCtx, c.http, c.base, c.token, c.targetID, c.socket, payload)
			if cancel != nil {
				cancel()
			}
			if err != nil {
				_ = c.pw.CloseWithError(err)
				return
			}
			if _, err := c.pw.Write(append(bytes.TrimSpace(resp), '\n')); err != nil {
				return
			}
		}
	}
}

func (c *rpcStreamConn) Write(p []byte) (int, error) {
	if c.isClosed() {
		return 0, net.ErrClosed
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.buf.Write(p)
	var lines [][]byte
	for {
		b := c.buf.Bytes()
		idx := bytes.IndexByte(b, '\n')
		if idx < 0 {
			break
		}
		lines = append(lines, append([]byte(nil), b[:idx]...))
		c.buf.Next(idx + 1)
	}
	if len(lines) == 0 {
		return len(p), nil
	}
	c.start()
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	for _, line := range lines {
		select {
		case c.reqs <- line:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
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
