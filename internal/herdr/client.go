package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Wire protocol (measured on herdr 0.9.5, docs/M6-H2.md §2):
//
//	request   {"id":"r0","method":"agent.list","params":{}}\n
//	response  {"id":"r0","result":{"type":"agent_list","agents":[…]}}\n
//	error     {"id":"r0","error":{"code":"invalid_request","message":"…"}}\n
//
// Newline-delimited JSON, one frame per line, no outer envelope, and `id` MUST
// be a JSON string: an integer id is rejected with
//
//	{"id":"","error":{"code":"invalid_request","message":"invalid request:
//	 invalid type: integer `1`, expected a string at line 1 column 8"}}
//
// Note the empty id on that error frame — a request herdr cannot parse gets an
// error it cannot attribute, which is why the id is a string we always send.
//
// herdr serves one request per connection for request/response methods
// (measured: a second write on the same socket fails with EPIPE — the server
// closed it after answering). The client therefore keeps a pool of
// connections, each with one reader goroutine dispatching by id, and silently
// replaces a connection the server closed. Against a server that does keep the
// socket open, the same pool is simply reused.
const (
	// DefaultTimeout bounds one request when the caller's context has no
	// deadline. herdr answers from memory; a hung server is a broken server.
	DefaultTimeout = 30 * time.Second

	// maxIdle bounds the pool. The measured server closes after every response,
	// so this only matters for a server that multiplexes.
	maxIdle = 4

	// maxFrame bounds one response line. `agent.read` of 200 lines is tens of
	// KB; 16 MB is "never, unless something is wrong".
	maxFrame = 16 << 20
)

// RPCError is a JSON-RPC error frame: the server answered, and the answer was
// "no". It is distinct from a transport failure (ErrUnavailable), because the
// caller must not retry it and must not fall back to the CLI: the CLI talks to
// the same server.
type RPCError struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return "herdr: rpc error"
	}
	return fmt.Sprintf("herdr: rpc error %s: %s", e.Code, e.Message)
}

// Code is herdr's error code. 0.9.5 sends a string ("invalid_request",
// "agent_blocked", …); a numeric code from another build is tolerated rather
// than turning into a decode failure that hides the real error.
type Code string

func (c *Code) UnmarshalJSON(b []byte) error {
	trimmed := strings.TrimSpace(string(b))
	if trimmed == "null" || trimmed == `""` {
		*c = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*c = Code(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err == nil {
		*c = Code(n.String())
		return nil
	}
	return fmt.Errorf("herdr: rpc error code: unexpected %s", truncate(trimmed, 40))
}

func (c Code) String() string {
	if c == "" {
		return "(none)"
	}
	return string(c)
}

// request is one outgoing frame.
type request struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

// response is one incoming frame. Result stays raw so the caller decodes into
// the shape it asked for, and transport is internal: it carries a connection
// failure to the goroutine waiting for this id.
type response struct {
	ID        string          `json:"id"`
	Result    json.RawMessage `json:"result"`
	Error     *RPCError       `json:"error"`
	transport error           `json:"-"`
}

// Client is a herdr socket client. It is safe for concurrent use: ids are
// unique, each connection has one reader goroutine, and responses are routed by
// id, so two calls in flight never read each other's result.
type Client struct {
	// Path is the socket (or Windows pipe name) to dial.
	Path string
	// Timeout bounds one request when the context has no deadline.
	Timeout time.Duration
	// Dial is a test hook: nil means a real net.Dialer.
	Dial func(ctx context.Context, path string) (net.Conn, error)

	mu     sync.Mutex
	idle   []*conn
	nextID uint64
	closed bool
}

// NewClient returns a client for one endpoint.
func NewClient(path string) *Client { return &Client{Path: path} }

func (c *Client) timeout() time.Duration {
	if c != nil && c.Timeout > 0 {
		return c.Timeout
	}
	return DefaultTimeout
}

// Close drops every idle connection. In-flight calls are not interrupted: their
// context owns them.
func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	idle := c.idle
	c.idle = nil
	c.closed = true
	c.mu.Unlock()
	for _, cn := range idle {
		cn.markDead(errors.New("herdr: client closed"))
	}
	return nil
}

// Call performs one request. If the connection turns out to be dead before the
// request is written, it redials once: a read that was never sent cannot be
// duplicated.
func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	return c.call(ctx, method, params, out, true)
}

// CallOnce performs one request on a freshly dialled connection and never
// retries. It is for methods where a duplicate is a side effect — `agent.prompt`
// types text into a live pane, and retrying could type it twice.
func (c *Client) CallOnce(ctx context.Context, method string, params, out any) error {
	return c.call(ctx, method, params, out, false)
}

func (c *Client) call(ctx context.Context, method string, params, out any, retry bool) error {
	if c == nil {
		return fmt.Errorf("%w: nil client", ErrUnavailable)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout())
		defer cancel()
	}

	id := c.newID()
	frame, err := json.Marshal(request{ID: id, Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("herdr: encode %s: %w", method, err)
	}

	attempts := 1
	if retry {
		attempts = 2
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		cn, err := c.acquire(ctx, !retry)
		if err != nil {
			return err
		}
		resp, err := cn.roundTrip(ctx, id, frame)
		if err != nil {
			lastErr = err
			// Only a connection that died before answering is worth a second
			// attempt; a cancelled context or a server timeout is final.
			if retry && errors.Is(err, ErrUnavailable) && ctx.Err() == nil {
				continue
			}
			return fmt.Errorf("herdr: %s: %w", method, err)
		}
		c.release(cn)
		if resp.Error != nil {
			return resp.Error
		}
		if out == nil || len(resp.Result) == 0 {
			return nil
		}
		if err := json.Unmarshal(resp.Result, out); err != nil {
			return fmt.Errorf("herdr: %s: unparseable result: %w (got %s)", method, err, truncate(string(resp.Result), 200))
		}
		return nil
	}
	return fmt.Errorf("herdr: %s: %w", method, lastErr)
}

func (c *Client) newID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	return fmt.Sprintf("r%d", c.nextID)
}

// acquire takes a live idle connection, or dials. fresh=true skips the pool: the
// write path (agent.prompt) must not inherit a connection that may already have
// been closed by the server.
func (c *Client) acquire(ctx context.Context, fresh bool) (*conn, error) {
	if !fresh {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return nil, fmt.Errorf("%w: client closed", ErrUnavailable)
		}
		for len(c.idle) > 0 {
			cn := c.idle[len(c.idle)-1]
			c.idle = c.idle[:len(c.idle)-1]
			if cn.isDead() {
				continue
			}
			c.mu.Unlock()
			return cn, nil
		}
		c.mu.Unlock()
	}
	return c.dial(ctx)
}

func (c *Client) release(cn *conn) {
	if cn == nil || cn.isDead() {
		if cn != nil {
			cn.markDead(errors.New("herdr: connection closed"))
		}
		return
	}
	c.mu.Lock()
	if c.closed || len(c.idle) >= maxIdle {
		c.mu.Unlock()
		cn.markDead(errors.New("herdr: connection closed"))
		return
	}
	c.idle = append(c.idle, cn)
	c.mu.Unlock()
}

// dialRaw opens one socket without starting a reader goroutine. It is what
// both the pooled request path and the streaming subscriber (subscribe.go) use:
// a subscription must read every frame itself, so it cannot share the id-routed
// reader of a pooled conn.
func (c *Client) dialRaw(ctx context.Context) (net.Conn, error) {
	if runtime.GOOS == "windows" {
		// Named pipes need golang.org/x/sys, and this package is stdlib-only on
		// purpose (D0: no new dependency for a transport that has a CLI
		// fallback). Windows therefore uses the CLI path.
		return nil, fmt.Errorf("%w: named pipes are not supported by this build", ErrUnavailable)
	}
	path := strings.TrimSpace(c.Path)
	if path == "" {
		return nil, fmt.Errorf("%w: no socket path", ErrUnavailable)
	}
	var nc net.Conn
	var err error
	if c.Dial != nil {
		nc, err = c.Dial(ctx, path)
	} else {
		var d net.Dialer
		nc, err = d.DialContext(ctx, "unix", path)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: dial %s: %v", ErrUnavailable, path, err)
	}
	return nc, nil
}

func (c *Client) dial(ctx context.Context) (*conn, error) {
	nc, err := c.dialRaw(ctx)
	if err != nil {
		return nil, err
	}
	cn := &conn{
		nc:      nc,
		br:      bufio.NewReaderSize(nc, 256<<10),
		pending: make(map[string]chan *response, 1),
	}
	go cn.readLoop()
	return cn, nil
}

// conn is one socket and its reader goroutine.
type conn struct {
	nc net.Conn
	br *bufio.Reader

	wmu sync.Mutex // serializes writes; a frame must not interleave
	mu  sync.Mutex
	// pending maps an id to the goroutine waiting for it. A nil map means the
	// connection is dead and every waiter has already been failed.
	pending map[string]chan *response
	dead    error
}

func (cn *conn) isDead() bool {
	cn.mu.Lock()
	defer cn.mu.Unlock()
	return cn.dead != nil
}

// roundTrip writes one frame and waits for the response with its id.
func (cn *conn) roundTrip(ctx context.Context, id string, frame []byte) (*response, error) {
	ch := make(chan *response, 1)
	cn.mu.Lock()
	if cn.dead != nil {
		err := cn.dead
		cn.mu.Unlock()
		return nil, err
	}
	cn.pending[id] = ch
	cn.mu.Unlock()
	defer cn.forget(id)

	if dl, ok := ctx.Deadline(); ok {
		_ = cn.nc.SetWriteDeadline(dl)
	}
	cn.wmu.Lock()
	_, err := cn.nc.Write(append(frame, '\n'))
	cn.wmu.Unlock()
	if err != nil {
		cn.markDead(fmt.Errorf("%w: write %s: %v", ErrUnavailable, cn.nc.RemoteAddr(), err))
		return nil, fmt.Errorf("%w: write: %v", ErrUnavailable, err)
	}

	select {
	case resp := <-ch:
		if resp == nil || resp.transport != nil {
			var cause error = errors.New("herdr: connection closed")
			if resp != nil && resp.transport != nil {
				cause = resp.transport
			}
			return nil, cause
		}
		return resp, nil
	case <-ctx.Done():
		// A late response on a connection we are about to reuse would be
		// dropped by id anyway, but a half-consumed stream is not worth
		// debugging: drop the connection.
		cn.markDead(ctx.Err())
		return nil, ctx.Err()
	}
}

func (cn *conn) forget(id string) {
	cn.mu.Lock()
	delete(cn.pending, id)
	cn.mu.Unlock()
}

func (cn *conn) readLoop() {
	for {
		line, err := cn.br.ReadBytes('\n')
		if len(line) > 0 {
			if len(line) > maxFrame {
				cn.markDead(fmt.Errorf("%w: frame of %d bytes exceeds %d", ErrUnavailable, len(line), maxFrame))
				return
			}
			cn.dispatch(line)
		}
		if err != nil {
			cn.markDead(fmt.Errorf("%w: read: %v", ErrUnavailable, err))
			return
		}
	}
}

// dispatch routes one response frame to the goroutine waiting for its id.
func (cn *conn) dispatch(line []byte) {
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" {
		return
	}
	var resp response
	if err := json.Unmarshal([]byte(trimmed), &resp); err != nil {
		// Not a frame we understand. It cannot be attributed to a caller, so it
		// is dropped rather than failing every in-flight request.
		return
	}
	cn.mu.Lock()
	ch, ok := cn.pending[resp.ID]
	if !ok && resp.ID == "" && len(cn.pending) == 1 {
		// herdr answers an unparseable request with an empty id (measured). With
		// exactly one request in flight that frame can only belong to it, and
		// delivering it turns a silent 30 s timeout into the server's own
		// explanation.
		for _, only := range cn.pending {
			ch, ok = only, true
		}
	}
	cn.mu.Unlock()
	if !ok {
		return
	}
	select {
	case ch <- &resp:
	default: // a second frame for one id: keep the first, drop the rest
	}
}

// markDead closes the socket and fails every waiter exactly once.
func (cn *conn) markDead(cause error) {
	cn.mu.Lock()
	if cn.dead != nil {
		cn.mu.Unlock()
		return
	}
	cn.dead = cause
	pending := cn.pending
	cn.pending = nil
	cn.mu.Unlock()

	_ = cn.nc.Close()
	for _, ch := range pending {
		select {
		case ch <- &response{transport: cause}:
		default:
		}
	}
}

// truncate cuts s to n runes and marks the cut.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
