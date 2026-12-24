package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// The relay's original /v1/rpc endpoint carries one JSON-RPC request per HTTP
// POST. That reuses the pooled TCP/TLS connection, but every call still pays a
// fresh HTTP request/response and a new client-side pipe. When a person
// switches agents or terminal panes, several short RPCs run back to back and a
// remote link makes that overhead visible.
//
// DialRPCStreamMux keeps one authenticated WebSocket per source and sends
// many JSON-RPC lines over it. Herdr still answers one connection per request
// on the relay host (its API socket closes after each answer), but the client
// talks to the relay over a single persistent link. Requests are matched by
// their JSON-RPC id so concurrent reads can overlap. Methods that stream more
// than one response line (events.subscribe) get a dedicated raw tunnel so their
// unsolicited events never interleave with multiplexed answers.

const (
	rpcMuxIdleTTL          = 30 * time.Second
	rpcMuxFallbackCooldown = 30 * time.Second
	rpcMuxOpenTimeout      = 10 * time.Second
	rpcMuxWriteTimeout     = 30 * time.Second
	rpcMuxMaxLine          = 16 << 20
)

// rpcMuxProbeTimeout bounds the liveness ping sent when one request's read
// deadline expires. A variable only so a test can shorten it.
var rpcMuxProbeTimeout = 2 * time.Second

// streamRPCMethods lists methods whose response can continue past the first
// line, so they cannot share a multiplexed request/response stream.
var streamRPCMethods = map[string]bool{
	"events.subscribe": true,
}

// DialRPCStreamMux returns a Dial-compatible function that carries herdr's
// JSON-RPC over one persistent relay WebSocket. A relay too old to expose
// /v1/rpc-stream falls back to the per-request HTTP path and retries the
// persistent path after a short cooldown.
func DialRPCStreamMux(endpoint, token, targetID string) func(context.Context) (net.Conn, error) {
	d := &rpcMuxDialer{endpoint: endpoint, token: token, targetID: targetID}
	rpcMuxDialers.mu.Lock()
	rpcMuxDialers.set[d] = struct{}{}
	rpcMuxDialers.mu.Unlock()
	return d.dial
}

// rpcMuxDialers tracks every source's multiplexed link so a resume can probe
// them before the window refreshes. The set is small (one per remote source)
// and lives for the window's life; dialers whose settings were replaced simply
// have no live mux left to probe.
var rpcMuxDialers = struct {
	mu  sync.Mutex
	set map[*rpcMuxDialer]struct{}
}{set: map[*rpcMuxDialer]struct{}{}}

type rpcMuxDialer struct {
	endpoint string
	token    string
	targetID string

	dialMu sync.Mutex
	mu     sync.Mutex
	mux    *rpcMux
	until  time.Time
}

func (d *rpcMuxDialer) dial(ctx context.Context) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	m := d.mux
	if m != nil && !m.alive() {
		m = nil
		d.mux = nil
	}
	fallback := time.Now().Before(d.until)
	d.mu.Unlock()
	if fallback && m == nil {
		return DialRPCStream(ctx, d.endpoint, d.token, d.targetID, "")
	}
	if m == nil {
		d.dialMu.Lock()
		d.mu.Lock()
		m = d.mux
		if m != nil && !m.alive() {
			m = nil
			d.mux = nil
		}
		fallback = time.Now().Before(d.until)
		d.mu.Unlock()
		if m == nil {
			if fallback {
				d.dialMu.Unlock()
				return DialRPCStream(ctx, d.endpoint, d.token, d.targetID, "")
			}
			opened, err := openRPCMux(ctx, d.endpoint, d.token, d.targetID)
			if err != nil {
				if ctx.Err() != nil {
					d.dialMu.Unlock()
					return nil, ctx.Err()
				}
				if !canFallBackToHTTPRPC(err) {
					d.dialMu.Unlock()
					return nil, err
				}
				d.mu.Lock()
				d.until = time.Now().Add(rpcMuxFallbackCooldown)
				d.mu.Unlock()
				d.dialMu.Unlock()
				return DialRPCStream(ctx, d.endpoint, d.token, d.targetID, "")
			}
			d.mu.Lock()
			if d.mux == nil || !d.mux.alive() {
				d.mux = opened
				m = opened
			} else {
				m = d.mux
				d.mu.Unlock()
				opened.close()
				d.dialMu.Unlock()
				return m.newConn(), nil
			}
			d.mu.Unlock()
		}
		d.dialMu.Unlock()
	}
	return m.newConn(), nil
}

// ValidateRPCStreams pings every live multiplexed relay link and fails the
// ones that do not answer within timeout. A non-positive timeout asks each link
// to size its probe from its recent RTT (clamped to 1.5s..8s, 1.5s without a
// measurement). Like ValidateSSHConnections this is for waking from sleep or a
// network change: a dead WebSocket that has not yet noticed can make the first
// refresh wait out a request deadline, while a failed ping clears it so the
// next request opens a fresh link.
func ValidateRPCStreams(ctx context.Context, timeout time.Duration) {
	adaptive := timeout <= 0
	rpcMuxDialers.mu.Lock()
	dialers := make([]*rpcMuxDialer, 0, len(rpcMuxDialers.set))
	for d := range rpcMuxDialers.set {
		dialers = append(dialers, d)
	}
	rpcMuxDialers.mu.Unlock()
	var wg sync.WaitGroup
	for _, d := range dialers {
		wg.Add(1)
		go func(d *rpcMuxDialer) {
			defer wg.Done()
			d.mu.Lock()
			m := d.mux
			d.mu.Unlock()
			if m == nil || !m.alive() {
				return
			}
			probeTimeout := timeout
			if adaptive {
				rtt, ok := m.recentRTTSample()
				probeTimeout = resumeProbeTimeoutFor(rtt, ok)
			}
			pctx, cancel := context.WithTimeout(ctx, probeTimeout)
			start := time.Now()
			err := m.ws.Ping(pctx)
			elapsed := time.Since(start)
			cancel()
			if err == nil {
				m.recordRTT(elapsed)
				return
			}
			d.mu.Lock()
			if d.mux == m {
				d.mux = nil
			}
			d.mu.Unlock()
			m.fail(err)
		}(d)
	}
	wg.Wait()
}

type rpcMux struct {
	endpoint string
	token    string
	targetID string
	ws       *websocket.Conn
	stream   net.Conn
	cancel   context.CancelFunc

	writeMu sync.Mutex

	mu        sync.Mutex
	closed    bool
	err       error
	pending   map[string]chan muxResult
	refs      int
	idle      *time.Timer
	recentRTT time.Duration
	hasRTT    bool
}

type muxResult struct {
	line []byte
	err  error
}

func openRPCMux(parent context.Context, endpoint, token, targetID string) (*rpcMux, error) {
	streamCtx, cancel := context.WithCancel(context.Background())
	dialCtx, dialCancel := context.WithTimeout(parent, rpcMuxOpenTimeout)
	ws, err := dialRelayWebSocket(dialCtx, endpoint, token, targetID, "/v1/rpc-stream", nil)
	dialCancel()
	if err != nil {
		cancel()
		return nil, err
	}
	stream := websocket.NetConn(streamCtx, ws, websocket.MessageBinary)
	key := relayRTTKey(endpoint, token, targetID)
	seed, hasSeed := recentRTT(key)
	m := &rpcMux{
		endpoint: endpoint,
		token:    token,
		targetID: targetID,
		ws:       ws,
		stream:   stream,
		cancel:   cancel,
		pending:  map[string]chan muxResult{},
	}
	if hasSeed {
		m.recentRTT, m.hasRTT = seed, true
	}
	startPingStream(streamCtx, ws, key, m.setRecentRTT, func() { m.fail(io.ErrUnexpectedEOF) })
	go m.readLoop(stream)
	return m, nil
}

func (m *rpcMux) alive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.closed
}

func (m *rpcMux) setRecentRTT(rtt time.Duration) {
	if rtt < 0 {
		rtt = 0
	}
	m.mu.Lock()
	m.recentRTT = rtt
	m.hasRTT = true
	m.mu.Unlock()
}

func (m *rpcMux) recordRTT(rtt time.Duration) {
	m.setRecentRTT(rtt)
	recordRecentRTT(relayRTTKey(m.endpoint, m.token, m.targetID), rtt)
}

func (m *rpcMux) recentRTTSample() (time.Duration, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.recentRTT, m.hasRTT
}

// probeAlive pings the shared WebSocket with a short timeout so a single slow
// request can be told apart from a dead link before the link is failed. A
// missing pong fails the whole multiplexer; the caller only reports its own
// timeout when the link answers.
func (m *rpcMux) probeAlive() bool {
	m.mu.Lock()
	closed := m.closed
	ws := m.ws
	m.mu.Unlock()
	if closed || ws == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), rpcMuxProbeTimeout)
	defer cancel()
	start := time.Now()
	if err := ws.Ping(ctx); err != nil {
		m.fail(err)
		return false
	}
	m.recordRTT(time.Since(start))
	return true
}

func (m *rpcMux) close() { m.fail(net.ErrClosed) }

func (m *rpcMux) fail(err error) {
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.err = err
	if m.idle != nil {
		m.idle.Stop()
		m.idle = nil
	}
	pending := m.pending
	m.pending = nil
	cancel := m.cancel
	stream := m.stream
	ws := m.ws
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if stream != nil {
		_ = stream.Close()
	}
	if ws != nil {
		_ = ws.CloseNow()
	}
	deliver := err
	if !errors.Is(err, net.ErrClosed) && !errors.Is(err, io.ErrUnexpectedEOF) {
		deliver = io.ErrUnexpectedEOF
	}
	for _, ch := range pending {
		select {
		case ch <- muxResult{err: deliver}:
		default:
		}
	}
}

func (m *rpcMux) newConn() *muxConn {
	m.mu.Lock()
	if !m.closed {
		m.refs++
		if m.idle != nil {
			m.idle.Stop()
			m.idle = nil
		}
	}
	m.mu.Unlock()
	return &muxConn{mux: m, closedCh: make(chan struct{})}
}

func (m *rpcMux) detach() {
	m.mu.Lock()
	if m.refs > 0 {
		m.refs--
	}
	if m.refs == 0 && !m.closed && m.idle == nil {
		m.idle = time.AfterFunc(rpcMuxIdleTTL, func() {
			m.mu.Lock()
			if m.refs == 0 && !m.closed {
				m.idle = nil
				m.mu.Unlock()
				m.fail(net.ErrClosed)
				return
			}
			m.mu.Unlock()
		})
	}
	m.mu.Unlock()
}

func (m *rpcMux) send(line []byte, dl time.Time, closed <-chan struct{}) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	m.mu.Lock()
	if m.closed {
		err := m.err
		if err == nil {
			err = net.ErrClosed
		}
		m.mu.Unlock()
		return err
	}
	stream := m.stream
	m.mu.Unlock()
	if dl.IsZero() {
		dl = time.Now().Add(rpcMuxWriteTimeout)
	}
	_ = stream.SetWriteDeadline(dl)
	done := make(chan error, 1)
	go func() {
		_, err := stream.Write(line)
		done <- err
	}()
	select {
	case err := <-done:
		_ = stream.SetWriteDeadline(time.Time{})
		if err != nil {
			m.fail(err)
		}
		return err
	case <-closed:
		_ = stream.SetWriteDeadline(time.Unix(1, 0))
		err := <-done
		_ = stream.SetWriteDeadline(time.Time{})
		if err != nil {
			m.fail(err)
		}
		return net.ErrClosed
	}
}

func (m *rpcMux) readLoop(stream net.Conn) {
	rd := bufio.NewReaderSize(stream, 64<<10)
	for {
		line, err := readRelayStreamLine(rd, rpcMuxMaxLine)
		if err != nil {
			m.fail(io.ErrUnexpectedEOF)
			return
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		m.dispatch(line)
	}
}

func (m *rpcMux) dispatch(line []byte) {
	var head struct {
		ID    json.RawMessage `json:"id"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(line, &head) != nil {
		return
	}
	key := rpcIDKey(head.ID)
	if key == "" {
		return
	}
	m.mu.Lock()
	ch := m.pending[key]
	if ch != nil {
		delete(m.pending, key)
	}
	m.mu.Unlock()
	if ch == nil {
		return
	}
	if head.Error != nil && (head.Error.Code == "relay_unavailable" || head.Error.Code == "relay_invalid") {
		// Report a backend/stream failure as a transport break so the herdr
		// pool wraps it as Unavailable and retries a read-only call once.
		ch <- muxResult{err: io.ErrUnexpectedEOF}
		return
	}
	ch <- muxResult{line: append([]byte(nil), line...)}
}

func rpcIDKey(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	return string(trimmed)
}

// muxConn is one logical herdr connection multiplexed over the shared relay
// WebSocket. It keeps net.Conn semantics so the existing herdr pool needs no
// special case: it writes one JSON-RPC line and reads the matching answer.
type muxConn struct {
	mux *rpcMux
	dl  deadlineSet

	writeMu sync.Mutex
	out     bytes.Buffer

	mu        sync.Mutex
	wait      chan muxResult
	curID     string
	resp      []byte
	raw       net.Conn
	closed    bool
	closeOnce sync.Once
	closedCh  chan struct{}
}

func (c *muxConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, net.ErrClosed
	}
	if c.raw != nil {
		raw := c.raw
		c.mu.Unlock()
		return raw.Write(p)
	}
	c.mu.Unlock()
	c.out.Write(p)
	var lines [][]byte
	for {
		b := c.out.Bytes()
		idx := bytes.IndexByte(b, '\n')
		if idx < 0 {
			break
		}
		lines = append(lines, append([]byte(nil), b[:idx]...))
		c.out.Next(idx + 1)
	}
	for _, line := range lines {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var head struct {
			Method string          `json:"method"`
			ID     json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(line, &head)
		if streamRPCMethods[head.Method] {
			if err := c.switchToRaw(append(line, '\n')); err != nil {
				return 0, err
			}
			continue
		}
		key := rpcIDKey(head.ID)
		if key == "" {
			return 0, errors.New("relay: RPC request has no id")
		}
		ch := make(chan muxResult, 1)
		m := c.mux
		m.mu.Lock()
		if m.closed {
			err := m.err
			if err == nil {
				err = net.ErrClosed
			}
			m.mu.Unlock()
			return 0, err
		}
		if _, exists := m.pending[key]; exists {
			m.mu.Unlock()
			return 0, fmt.Errorf("relay: duplicate RPC id %s", key)
		}
		m.pending[key] = ch
		m.mu.Unlock()
		c.mu.Lock()
		c.curID = key
		c.wait = ch
		c.mu.Unlock()
		if err := m.send(append(line, '\n'), c.dl.writeAt(), c.closedCh); err != nil {
			c.dropWait(ch, key)
			return 0, err
		}
	}
	return len(p), nil
}

func (c *muxConn) switchToRaw(firstLine []byte) error {
	streamCtx, cancel := context.WithCancel(context.Background())
	dialCtx, dialCancel := context.WithTimeout(streamCtx, rpcMuxOpenTimeout)
	ws, err := dialRelayWebSocket(dialCtx, c.mux.endpoint, c.mux.token, c.mux.targetID, "/v1/rpc-stream", url.Values{"mode": {"raw"}})
	dialCancel()
	if err != nil {
		cancel()
		return err
	}
	stream := websocket.NetConn(streamCtx, ws, websocket.MessageBinary)
	raw := &streamConn{Conn: stream, ws: ws, cancel: cancel}
	key := relayRTTKey(c.mux.endpoint, c.mux.token, c.mux.targetID)
	startPingStream(streamCtx, ws, key, c.mux.setRecentRTT, func() { _ = raw.Close() })
	if dl := c.dl.writeAt(); !dl.IsZero() {
		_ = raw.SetWriteDeadline(dl)
	}
	if _, err := raw.Write(firstLine); err != nil {
		_ = raw.Close()
		return err
	}
	if dl := c.dl.readAt(); !dl.IsZero() {
		_ = raw.SetReadDeadline(dl)
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = raw.Close()
		return net.ErrClosed
	}
	c.raw = raw
	c.wait = nil
	c.curID = ""
	c.mu.Unlock()
	return nil
}

func (c *muxConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, net.ErrClosed
	}
	if c.raw != nil {
		raw := c.raw
		c.mu.Unlock()
		return raw.Read(p)
	}
	if len(c.resp) > 0 {
		n := copy(p, c.resp)
		c.resp = c.resp[n:]
		c.mu.Unlock()
		return n, nil
	}
	ch := c.wait
	c.mu.Unlock()
	if ch == nil {
		return 0, io.EOF
	}
	var timer *time.Timer
	var timerC <-chan time.Time
	if dl := c.dl.readAt(); !dl.IsZero() {
		wait := time.Until(dl)
		if wait <= 0 {
			c.dropWait(ch, c.currentID())
			return 0, os.ErrDeadlineExceeded
		}
		timer = time.NewTimer(wait)
		defer timer.Stop()
		timerC = timer.C
	}
	select {
	case res := <-ch:
		c.mu.Lock()
		if c.wait == ch {
			c.wait = nil
			c.curID = ""
		}
		c.mu.Unlock()
		if res.err != nil {
			return 0, res.err
		}
		line := append(append([]byte(nil), res.line...), '\n')
		n := copy(p, line)
		if n < len(line) {
			c.mu.Lock()
			c.resp = append(c.resp[:0], line[n:]...)
			c.mu.Unlock()
		}
		return n, nil
	case <-timerC:
		c.dropWait(ch, c.currentID())
		// A slow answer alone is not a dead link. Probe before deciding: a
		// live pong keeps the shared WebSocket and its other pending requests
		// running, while an unanswered ping fails the link so the pool's retry
		// dials a fresh one instead of queueing behind a half-open socket.
		c.mux.probeAlive()
		return 0, os.ErrDeadlineExceeded
	case <-c.closedCh:
		c.dropWait(ch, c.currentID())
		return 0, net.ErrClosed
	}
}

func (c *muxConn) currentID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.curID
}

func (c *muxConn) dropWait(ch chan muxResult, id string) {
	c.mu.Lock()
	if c.wait == ch {
		c.wait = nil
		c.curID = ""
	}
	c.mu.Unlock()
	if id == "" {
		return
	}
	c.mux.mu.Lock()
	if cur, ok := c.mux.pending[id]; ok && cur == ch {
		delete(c.mux.pending, id)
	}
	c.mux.mu.Unlock()
}

func (c *muxConn) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		ch := c.wait
		id := c.curID
		c.wait = nil
		c.curID = ""
		raw := c.raw
		c.raw = nil
		c.mu.Unlock()
		close(c.closedCh)
		if ch != nil && id != "" {
			c.dropWait(ch, id)
		}
		if raw != nil {
			_ = raw.Close()
		}
		c.mux.detach()
	})
	return nil
}

func (c *muxConn) LocalAddr() net.Addr {
	return &net.UnixAddr{Name: "relay-local", Net: "unix"}
}
func (c *muxConn) RemoteAddr() net.Addr {
	return &net.UnixAddr{Name: "relay-remote", Net: "unix"}
}
func (c *muxConn) SetDeadline(t time.Time) error {
	c.dl.setDeadline(t)
	c.mu.Lock()
	raw := c.raw
	c.mu.Unlock()
	if raw != nil {
		return raw.SetDeadline(t)
	}
	return nil
}
func (c *muxConn) SetReadDeadline(t time.Time) error {
	c.dl.setReadDeadline(t)
	c.mu.Lock()
	raw := c.raw
	c.mu.Unlock()
	if raw != nil {
		return raw.SetReadDeadline(t)
	}
	return nil
}
func (c *muxConn) SetWriteDeadline(t time.Time) error {
	c.dl.setWriteDeadline(t)
	c.mu.Lock()
	raw := c.raw
	c.mu.Unlock()
	if raw != nil {
		return raw.SetWriteDeadline(t)
	}
	return nil
}
