package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// This file is the JSON-RPC 2.0 half of the service API: one JSON object per
// WebSocket frame on `/api/ws?token=…` (Hermes 0.23.1, `tui_gateway/ws.py`).
//
// Protocol facts this client is built on, all verified against a real service
// (raw frames in docs/M7-H1.md §2):
//
//   - the server speaks first: `event gateway.ready` carries
//     `{heartbeat, replay_epoch, skin}`; the client must then answer with
//     `client.capabilities {server_requests:true}` or the agent cannot ask the
//     user anything (no approval, no clarify);
//   - ids are strings. roost mints `roost-<n>`; the server mints `srq-<hex>` for
//     the requests it sends us, and echoes our id back verbatim;
//   - a response is `{jsonrpc,id,result|error}`; an event is
//     `{jsonrpc,method:"event",params:{type,session_id,payload,seq,replay_epoch}}`
//     with no id; a server request is `{jsonrpc,id,method:"approval",params:…}`
//     and is answered with `{jsonrpc,id,result:{choice}}`;
//   - the heartbeat is client-driven: `gateway.ping` (a request) every 15 s,
//     answered with `{result:{ok:true}}`. The server sends no pings of its own;
//   - frames can be large: `session.resume` on a 600-message session answers
//     with the whole transcript (over 1 MiB), so the default 32 KiB read limit
//     of coder/websocket has to be raised or the socket dies mid-handshake.

// Defaults. Every value is a decision, not a guess:
const (
	// DefaultPingEvery is the heartbeat the dashboard contract uses.
	DefaultPingEvery = 15 * time.Second
	// DefaultReadLimit bounds one inbound frame. A resume of a long session is
	// megabytes; 64 MiB is "the transcript of a session nobody would scroll".
	DefaultReadLimit = 64 << 20
	// DefaultCallTimeout bounds one request/response pair.
	DefaultCallTimeout = 60 * time.Second
	// DefaultBackoff is the first reconnect delay; it doubles to MaxBackoff.
	DefaultBackoff = 250 * time.Millisecond
	// MaxBackoff caps the reconnect delay.
	MaxBackoff = 5 * time.Second
	// declineCode is what the gateway expects from a client that cannot show a
	// request (Hermes `server_requests.NOT_SHOWN_CODE`). Answering this instead
	// of hanging leaves the agent free to ask another client, or to refuse.
	declineCode = 4404
)

// ErrDisconnected is returned by a call made while the socket is down. The
// supervisor reconnects; the caller retries or reports it.
var ErrDisconnected = errors.New("hermes: websocket is not connected")

// Event is one pushed event, normalized from the wire envelope.
type Event struct {
	Type        string          `json:"type"`         // message.delta, tool.start, session.usage, …
	SessionID   string          `json:"session_id"`   // runtime id (8 hex) the gateway assigned
	Seq         int64           `json:"seq"`          // monotonic per session
	Payload     json.RawMessage `json:"payload"`      // the type's own object
	ReplayEpoch string          `json:"replay_epoch"` // set on replayed events
}

// Request is one server→client request (approval, clarify, sudo, secret, …).
// It must be answered: the agent is blocked until it is.
type Request struct {
	ID        string
	Method    string
	SessionID string
	Params    json.RawMessage
}

// Handlers is what a caller must supply. OnEvent and OnRequest run on the read
// loop's goroutine (OnRequest on its own goroutine, because answering may take a
// human's worth of time); both must be fast and must not call back into the
// connection synchronously in a way that blocks.
type Handlers struct {
	// OnEvent receives every pushed event. Returning an error is logged and the
	// event dropped: a renderer hiccup must not tear down the socket.
	OnEvent func(Event) error
	// OnRequest answers a server request. Returning an error replies with the
	// gateway's "no window shows this" decline code, so the agent is not stuck.
	OnRequest func(ctx context.Context, req Request) (any, error)
	// OnConnect runs after every successful handshake, before any event is
	// delivered. reconnected is false on the first connect and true after a
	// drop, which is when the caller re-resumes its sessions and asks for the
	// events it missed (Replay).
	OnConnect func(ctx context.Context, c *Conn, reconnected bool) error
}

// rpcError is the JSON-RPC error object.
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// RPCError is a failed call: the gateway said no.
type RPCError struct {
	Method  string
	Code    int
	Message string
	Data    string
}

func (e *RPCError) Error() string {
	msg := fmt.Sprintf("hermes: %s: rpc error %d: %s", e.Method, e.Code, e.Message)
	if e.Data != "" {
		msg += " (" + e.Data + ")"
	}
	return msg
}

// IsUnknownSession reports the gateway's "session not found" refusal
// (code 4007 on 0.23.1), which means "resume/create instead of prompting".
func IsUnknownSession(err error) bool {
	var re *RPCError
	return errors.As(err, &re) && (re.Code == 4007 || strings.Contains(re.Message, "session not found"))
}

// frame is one inbound JSON object, decoded leniently: a response, an event and
// a server request share the envelope, so all three shapes live in one struct.
type frame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      string          `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

// eventParams is the `params` object of a pushed event.
type eventParams struct {
	Type        string          `json:"type"`
	SessionID   string          `json:"session_id"`
	Seq         int64           `json:"seq"`
	Payload     json.RawMessage `json:"payload"`
	ReplayEpoch string          `json:"replay_epoch"`
}

// Conn is one live connection. It is safe for concurrent Call.
type Conn struct {
	cfg       Config
	handlers  Handlers
	ws        *websocket.Conn
	pingEvery time.Duration

	writeMu sync.Mutex

	mu       sync.Mutex
	nextID   int
	pending  map[string]chan frame
	backlog  []frame
	started  bool
	epoch    string
	closed   bool
	closedCh chan struct{}
	waitErr  error
}

// Dial connects, performs the handshake (gateway.ready → client.capabilities)
// and starts the read and heartbeat loops. Events that arrive before Begin are
// held in a backlog so a caller can resume its sessions first.
//
// Two credential mechanisms, one upgrade path:
//
//	session token (§3.1): `?token=<token>`, and a 401 is retried once with a
//	                       one-shot ticket
//	account + password    (§3.2): always a ticket — an access token is a
//	                       person's login and must never appear in a URL that
//	                       ends up in an access log
func Dial(ctx context.Context, cfg Config, h Handlers) (*Conn, error) {
	if cfg.Session != nil {
		// The ticket route wants Bearer, and the session mints the Bearer.
		ticket, err := NewREST(cfg).Ticket(ctx)
		if err != nil {
			return nil, err
		}
		return dialWith(ctx, cfg, h, "ticket", ticket.Ticket)
	}
	conn, resp, err := dialWS(ctx, cfg, "token", cfg.Token)
	if err != nil && needsTicket(resp, err) {
		// The gated dashboard refuses `?token=` on some deployments and hands
		// out one-shot tickets instead (docs/HERMES-API.md §3). Asking for one
		// is the documented path, so a 401 here is not a dead end.
		ticket, tErr := NewREST(cfg).Ticket(ctx)
		if tErr != nil {
			// The ticket endpoint's own refusal is the more useful error: it
			// says whether the token was wrong (401) or the route is missing
			// (404, an instance without the gate).
			return nil, tErr
		}
		conn, resp, err = dialWS(ctx, cfg, "ticket", ticket.Ticket)
	}
	if err != nil {
		if resp != nil {
			return nil, &UnreachableError{URL: cfg.URL, Err: fmt.Errorf("%v (HTTP %d)", err, resp.StatusCode)}
		}
		return nil, &UnreachableError{URL: cfg.URL, Err: err}
	}
	return begin(ctx, cfg, h, conn)
}

// dialWith performs one handshake attempt and wraps the failure.
func dialWith(ctx context.Context, cfg Config, h Handlers, param, value string) (*Conn, error) {
	conn, resp, err := dialWS(ctx, cfg, param, value)
	if err != nil {
		if resp != nil {
			return nil, &UnreachableError{URL: cfg.URL, Err: fmt.Errorf("%v (HTTP %d)", err, resp.StatusCode)}
		}
		return nil, &UnreachableError{URL: cfg.URL, Err: err}
	}
	return begin(ctx, cfg, h, conn)
}

// begin finishes the handshake on an upgraded socket and starts its loops.
func begin(ctx context.Context, cfg Config, h Handlers, conn *websocket.Conn) (*Conn, error) {
	conn.SetReadLimit(DefaultReadLimit)

	c := &Conn{
		cfg:       cfg,
		handlers:  h,
		ws:        conn,
		pingEvery: DefaultPingEvery,
		pending:   make(map[string]chan frame),
		closedCh:  make(chan struct{}),
	}
	if err := c.handshake(ctx); err != nil {
		_ = conn.Close(websocket.StatusInternalError, "handshake")
		return nil, err
	}
	go c.readLoop()
	go c.pingLoop()
	return c, nil
}

// needsTicket reports whether a failed handshake is the gate refusing a query
// token, which is the one case a ticket can fix. 401 is the HTTP answer (and
// the only one websocket.Dial reports, as "got 401"); 4401 is the WebSocket
// close code the gateway uses for the same refusal.
func needsTicket(resp *http.Response, err error) bool {
	if resp != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
		return true
	}
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "401") || strings.Contains(msg, "403")
}

// dialWS performs one handshake attempt with the credential in the query under
// param (`token` or `ticket`). The token also rides in a header, which is what a
// loopback instance reads; a browser cannot set headers, but roost is never a
// browser here (wsopts_js.go refuses that case outright).
//
// A ticket is already a one-shot credential: it gets no header (the header would
// be the access token again, in the one place the ticket exists to avoid).
func dialWS(ctx context.Context, cfg Config, param, value string) (*websocket.Conn, *http.Response, error) {
	wsURL, err := wsURL(cfg, param, value)
	if err != nil {
		return nil, nil, err
	}
	header := http.Header{}
	if param == "token" {
		if cfg.Session != nil {
			tok, tErr := cfg.Session.Token(ctx)
			if tErr != nil {
				cfg.Session.setLastErr(tErr)
			} else {
				header.Set("Authorization", "Bearer "+tok)
			}
		} else if cfg.Token != "" {
			if cfg.IsLoopback() {
				header.Set("X-Hermes-Session-Token", cfg.Token)
			} else {
				header.Set("Authorization", "Bearer "+cfg.Token)
			}
		}
	}
	opts, err := dialOptions(header)
	if err != nil {
		return nil, nil, err
	}
	return websocket.Dial(ctx, wsURL, opts)
}

// wsURL turns the http(s) base into the ws(s) endpoint. The credential is in the
// query string under the name the gateway documents: `?token=` for the session
// token, `?ticket=` for the one-shot ticket from /api/auth/ws-ticket.
func wsURL(cfg Config, param, value string) (string, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return "", fmt.Errorf("hermes: parse %q: %w", cfg.URL, err)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("hermes: unsupported scheme %q", u.Scheme)
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/api/ws"
	if param != "" && value != "" {
		q := u.Query()
		q.Set(param, value)
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

// handshake reads `event gateway.ready`, remembers its replay_epoch, and
// announces `client.capabilities {server_requests:true}` — without that
// announcement the agent silently loses the ability to ask for approval.
func (c *Conn) handshake(ctx context.Context) error {
	deadline := time.Now().Add(DefaultCallTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	for {
		readCtx, cancel := context.WithDeadline(ctx, deadline)
		_, data, err := c.ws.Read(readCtx)
		cancel()
		if err != nil {
			return &UnreachableError{URL: c.cfg.URL, Err: fmt.Errorf("no gateway.ready frame: %w", err)}
		}
		var f frame
		if err := json.Unmarshal(data, &f); err != nil {
			continue // a frame we cannot parse is not the handshake
		}
		if f.Method != "event" {
			continue
		}
		var p eventParams
		if err := json.Unmarshal(f.Params, &p); err != nil || p.Type != "gateway.ready" {
			continue
		}
		var ready struct {
			ReplayEpoch string `json:"replay_epoch"`
			Heartbeat   bool   `json:"heartbeat"`
		}
		_ = json.Unmarshal(p.Payload, &ready)
		c.epoch = ready.ReplayEpoch
		break
	}

	// Capabilities: a response we must consume before events start flowing.
	id := c.mintID()
	if err := c.writeFrame(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "client.capabilities",
		"params":  map[string]any{"server_requests": true},
	}); err != nil {
		return err
	}
	for {
		readCtx, cancel := context.WithDeadline(ctx, deadline)
		_, data, err := c.ws.Read(readCtx)
		cancel()
		if err != nil {
			return &UnreachableError{URL: c.cfg.URL, Err: fmt.Errorf("no client.capabilities answer: %w", err)}
		}
		var f frame
		if err := json.Unmarshal(data, &f); err != nil {
			continue
		}
		if f.ID == id && f.Method == "" {
			if f.Error != nil {
				return &RPCError{Method: "client.capabilities", Code: f.Error.Code, Message: f.Error.Message}
			}
			return nil
		}
		// Anything else (an early event) waits for Begin.
		c.mu.Lock()
		c.backlog = append(c.backlog, f)
		c.mu.Unlock()
	}
}

// Begin releases the backlog and lets events reach the handlers. The caller
// runs it after OnConnect has re-resumed whatever it needs.
func (c *Conn) Begin() {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	backlog := c.backlog
	c.backlog = nil
	c.mu.Unlock()
	for _, f := range backlog {
		c.dispatch(f)
	}
}

// Epoch is the replay_epoch the service reported in gateway.ready. A change
// means the service restarted (or its event journal was rotated): replayed
// events are no longer trustworthy and sessions must be rebuilt.
func (c *Conn) Epoch() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.epoch
}

// Call sends one request and waits for its response. The id is a string, as the
// protocol requires.
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultCallTimeout)
		defer cancel()
	}
	id, ch := c.register(method)
	defer c.unregister(id)
	req := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	traceOut("call", method, id)
	if err := c.writeFrame(req); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("hermes: %s: %w", method, ctx.Err())
	case <-c.closedCh:
		return nil, fmt.Errorf("hermes: %s: %w", method, ErrDisconnected)
	case resp, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("hermes: %s: %w", method, ErrDisconnected)
		}
		if resp.Error != nil {
			return nil, &RPCError{Method: method, Code: resp.Error.Code, Message: resp.Error.Message, Data: truncateBody(resp.Error.Data, 300)}
		}
		return resp.Result, nil
	}
}

// CallInto is Call with the result decoded into out.
func (c *Conn) CallInto(ctx context.Context, method string, params, out any) error {
	raw, err := c.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("hermes: %s: decode result: %w", method, err)
	}
	return nil
}

// Wait blocks until the connection ends and reports why.
func (c *Conn) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closedCh:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.waitErr
	}
}

// Close ends the connection politely. Safe to call twice.
func (c *Conn) Close() error {
	c.mu.Lock()
	already := c.closed
	c.closed = true
	c.mu.Unlock()
	if already {
		return nil
	}
	close(c.closedCh)
	return c.ws.Close(websocket.StatusNormalClosure, "roost closing")
}

// register allocates a string id and the channel its response will arrive on.
func (c *Conn) register(method string) (string, chan frame) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	id := fmt.Sprintf("roost-%d", c.nextID)
	ch := make(chan frame, 1)
	c.pending[id] = ch
	return id, ch
}

// mintID allocates a string id for a call whose response is read inline (the
// handshake, which runs before the read loop exists).
func (c *Conn) mintID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	return fmt.Sprintf("roost-%d", c.nextID)
}

func (c *Conn) unregister(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Conn) writeFrame(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("hermes: encode frame: %w", err)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return ErrDisconnected
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, raw); err != nil {
		return fmt.Errorf("hermes: write frame: %w", err)
	}
	return nil
}

// readLoop is the only reader. Everything else is a dispatch on what it read.
func (c *Conn) readLoop() {
	for {
		_, data, err := c.ws.Read(context.Background())
		if err != nil {
			c.fail(err)
			return
		}
		var f frame
		if err := json.Unmarshal(data, &f); err != nil {
			continue // not JSON: nothing to dispatch, and never fatal
		}
		traceIn(f, len(data))
		c.dispatch(f)
	}
}

// dispatch routes one frame: response → pending caller, server request →
// OnRequest, event → OnEvent (buffered until Begin).
func (c *Conn) dispatch(f frame) {
	switch {
	case f.Method == "" && f.ID != "":
		c.mu.Lock()
		ch, ok := c.pending[f.ID]
		c.mu.Unlock()
		if ok {
			select {
			case ch <- f:
			default: // a duplicate response: the first one won
			}
		}
	case f.Method == "event":
		var p eventParams
		if err := json.Unmarshal(f.Params, &p); err != nil {
			return
		}
		ev := Event{Type: p.Type, SessionID: p.SessionID, Seq: p.Seq, Payload: p.Payload, ReplayEpoch: p.ReplayEpoch}
		c.mu.Lock()
		started := c.started
		if !started {
			c.backlog = append(c.backlog, f)
		}
		c.mu.Unlock()
		if !started {
			return
		}
		c.deliver(ev)
	case f.ID != "":
		// A server→client request. It is answered on its own goroutine: a human
		// deciding on an approval must not block the heartbeat or the events.
		var p struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(f.Params, &p)
		go c.answer(Request{ID: f.ID, Method: f.Method, SessionID: p.SessionID, Params: f.Params})
	default:
		// A notification with no id: `request.cancel` (the service withdrew a
		// pending request) is the one seen in practice. Nothing to answer.
	}
}

func (c *Conn) deliver(ev Event) {
	if c.handlers.OnEvent == nil {
		return
	}
	// A renderer error must not kill the socket: the event is dropped and the
	// turn continues (the terminal message.complete still arrives).
	_ = c.handlers.OnEvent(ev)
}

func (c *Conn) answer(req Request) {
	var (
		result any
		err    error
	)
	if c.handlers.OnRequest != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		result, err = c.handlers.OnRequest(ctx, req)
	} else {
		err = errors.New("roost has no handler for this request")
	}
	resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if err != nil {
		traceOut("decline", req.Method, req.ID)
		resp["error"] = map[string]any{
			"code":    declineCode,
			"message": "roost: " + err.Error(),
		}
	} else {
		traceOut("answer", req.Method, req.ID)
		if result == nil {
			result = map[string]any{}
		}
		resp["result"] = result
	}
	_ = c.writeFrame(resp)
}

// pingLoop is the client-driven heartbeat: `gateway.ping` every 15 s. A missed
// answer is not fatal by itself (the read loop notices a dead socket), so the
// result is dropped on purpose.
func (c *Conn) pingLoop() {
	t := time.NewTicker(c.pingEvery)
	defer t.Stop()
	for {
		select {
		case <-c.closedCh:
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, _ = c.Call(ctx, "gateway.ping", nil)
			cancel()
		}
	}
}

// fail records why the socket ended and wakes every waiter.
func (c *Conn) fail(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.waitErr = err
	pending := c.pending
	c.pending = make(map[string]chan frame)
	c.mu.Unlock()
	for _, ch := range pending {
		close(ch)
	}
	close(c.closedCh)
	_ = c.ws.Close(websocket.StatusAbnormalClosure, "")
}

// --- replay ---------------------------------------------------------------

// Replay is the answer to `session.events.since`: the events this connection
// missed, plus what the service knows about the journal.
type Replay struct {
	Events           []Event `json:"events"`
	LatestSeq        int64   `json:"latest_seq"`
	LastSequence     int64   `json:"last_sequence"`
	Epoch            string  `json:"epoch"`
	ReplayEpoch      string  `json:"replay_epoch"`
	Truncated        bool    `json:"truncated"`
	SnapshotRequired bool    `json:"snapshot_required"`
	Count            int     `json:"count"`
	OpenRequests     []struct {
		ID     string          `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	} `json:"open_requests"`
}

// Replay asks for the events missed since lastSeq. When the service restarted,
// its replay_epoch differs from the one the caller remembers: the journal is
// gone, so the caller must rebuild the session (resume again) instead of
// trusting a partial replay. The answer says which case it is.
func (c *Conn) Replay(ctx context.Context, runtimeID string, lastSeq int64, epoch string) (Replay, error) {
	params := map[string]any{
		"session_id": runtimeID,
		"last_seen":  lastSeq,
	}
	if epoch != "" {
		params["replay_epoch"] = epoch
	}
	var out Replay
	if err := c.CallInto(ctx, "session.events.since", params, &out); err != nil {
		return Replay{}, err
	}
	if out.Events == nil {
		out.Events = []Event{}
	}
	return out, nil
}

// --- supervisor -----------------------------------------------------------

// Client owns one logical connection and keeps it up: dial → handshake →
// OnConnect → read until the socket dies → backoff → dial again. It is the only
// thing the adapter talks to, so "the service restarted" is one code path
// instead of a case per method.
type Client struct {
	cfg      Config
	handlers Handlers
	backoff  time.Duration
	maxWait  time.Duration

	mu   sync.Mutex
	conn *Conn
	// reconnected is true once the first connection has been established, so
	// OnConnect can tell "first dial" from "we lost it".
	reconnected bool
	closed      bool
}

// NewClient builds a supervisor. handlers.OnConnect is called on every
// successful handshake, including the first one.
func NewClient(cfg Config, handlers Handlers) *Client {
	return &Client{cfg: cfg, handlers: handlers, backoff: DefaultBackoff, maxWait: MaxBackoff}
}

// Run keeps the connection up until ctx ends. It returns ctx.Err() on shutdown
// and never returns on a service that is merely down: it keeps retrying, since
// a hub must survive `hermes serve` being restarted.
func (c *Client) Run(ctx context.Context) error {
	wait := c.backoff
	for {
		if ctx.Err() != nil {
			c.Close()
			return ctx.Err()
		}
		conn, err := Dial(ctx, c.cfg, c.handlers)
		if err != nil {
			if ctx.Err() != nil {
				c.Close()
				return ctx.Err()
			}
			if !sleepCtx(ctx, wait) {
				c.Close()
				return ctx.Err()
			}
			wait = nextBackoff(wait, c.maxWait)
			continue
		}
		wait = c.backoff

		c.mu.Lock()
		reconnected := c.reconnected
		c.reconnected = true
		c.conn = conn
		c.mu.Unlock()

		if h := c.handlers.OnConnect; h != nil {
			if err := h(ctx, conn, reconnected); err != nil {
				_ = conn.Close()
				c.mu.Lock()
				c.conn = nil
				c.mu.Unlock()
				if ctx.Err() != nil {
					c.Close()
					return ctx.Err()
				}
				if !sleepCtx(ctx, wait) {
					c.Close()
					return ctx.Err()
				}
				wait = nextBackoff(wait, c.maxWait)
				continue
			}
		}
		conn.Begin()

		_ = conn.Wait(ctx)
		c.mu.Lock()
		c.conn = nil
		c.mu.Unlock()
		if ctx.Err() != nil {
			c.Close()
			return ctx.Err()
		}
		if !sleepCtx(ctx, wait) {
			c.Close()
			return ctx.Err()
		}
		wait = nextBackoff(wait, c.maxWait)
	}
}

// Conn is the current connection, or ErrDisconnected.
func (c *Client) Conn() (*Conn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return nil, ErrDisconnected
	}
	return c.conn, nil
}

// Call runs one request on the current connection.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	conn, err := c.Conn()
	if err != nil {
		return nil, err
	}
	return conn.Call(ctx, method, params)
}

// CallInto is Call with a typed result.
func (c *Client) CallInto(ctx context.Context, method string, params, out any) error {
	conn, err := c.Conn()
	if err != nil {
		return err
	}
	return conn.CallInto(ctx, method, params, out)
}

// WaitConnected blocks until a connection exists (or ctx ends). Send uses it so
// a turn submitted right after a hub start waits for the handshake instead of
// failing with "not connected".
func (c *Client) WaitConnected(ctx context.Context) error {
	for {
		if _, err := c.Conn(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Close ends the connection and stops the supervisor.
func (c *Client) Close() {
	c.mu.Lock()
	conn := c.conn
	c.conn = nil
	closed := c.closed
	c.closed = true
	c.mu.Unlock()
	if closed {
		return
	}
	if conn != nil {
		_ = conn.Close()
	}
}

func nextBackoff(cur, max time.Duration) time.Duration {
	next := cur * 2
	if next > max {
		return max
	}
	return next
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
