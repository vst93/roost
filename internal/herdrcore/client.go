package herdrcore

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Wire protocol (measured on hc 0.1.21, docs/M149-C1.md §2):
//
//	request   {"jsonrpc":"2.0","id":1,"method":"terminal.list","params":{"all":false}}\n
//	response  {"jsonrpc":"2.0","id":1,"result":{…}}\n
//	error     {"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"unknown method \"x\"",
//	                        "data":{"kind":"unknown_method","hint":"see `hc schema`"}}}\n
//
// Newline-delimited JSON, one frame per line. Unlike the Herdr TUI socket, the
// core multiplexes: several requests may be in flight on one connection and the
// answers come back in whatever order they finish, which is what the id is for.
// The `jsonrpc` field is optional on the way in (measured: a frame without it is
// accepted) and always present on the way out.
//
// `hc connect` speaks exactly this over stdin/stdout, which is why the same
// frames travel through an SSH pipe unchanged — roost dials the unix socket
// directly and spawns nothing.
const (
	// DefaultTimeout bounds one call when the caller's context has no deadline.
	// The core answers from memory; a hung core is a broken core.
	DefaultTimeout = 30 * time.Second

	// maxFrame bounds one response line. `terminal.read` of a few hundred lines
	// is tens of KB; 16 MB is "never, unless something is wrong".
	maxFrame = 16 << 20
)

// RPCError is a JSON-RPC error frame: the core answered, and the answer was
// "no". It is distinct from a transport failure (ErrUnavailable), because the
// caller must not retry it.
//
// Kind and Hint are herdr-core's own words for *why* (data.kind, data.hint).
// They are carried rather than dropped because they are the actionable half:
// `terminal.get nope` answers "no terminal \"nope\"" with the hint "see `hc ls
// --all`", and a client that shows only the message loses the fix.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Kind    string `json:"-"`
	Hint    string `json:"-"`
}

// rpcErrorWire is the on-wire shape, including the data object.
type rpcErrorWire struct {
	Code    json.RawMessage `json:"code"`
	Message string          `json:"message"`
	Data    struct {
		Kind string `json:"kind"`
		Hint string `json:"hint"`
	} `json:"data"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return "herdr-core: rpc error"
	}
	if e.Kind != "" {
		return fmt.Sprintf("herdr-core: %s: %s", e.Kind, e.Message)
	}
	return fmt.Sprintf("herdr-core: rpc error %d: %s", e.Code, e.Message)
}

// KindOf reports the core's own error kind ("not_found", "unknown_method",
// "unavailable", …), or "" when the error was not an RPC error. It lets a
// caller map "that terminal is gone" onto 404 without matching prose.
func KindOf(err error) string {
	var rpc *RPCError
	if errors.As(err, &rpc) {
		return rpc.Kind
	}
	return ""
}

// HintOf reports the core's own one-line fix, or "".
func HintOf(err error) string {
	var rpc *RPCError
	if errors.As(err, &rpc) {
		return rpc.Hint
	}
	return ""
}

// request is one outgoing frame.
type request struct {
	JSONRPC string `json:"jsonrpc"`
	ID      string `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// response is one incoming frame.
type response struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcErrorWire   `json:"error"`
	// transport carries a connection failure to the goroutine waiting for
	// this id.
	transport error
}

// Client is a herdr-core socket client. It is safe for concurrent use: ids are
// unique, one reader goroutine per connection dispatches by id, and the
// connection is reopened on demand when the core goes away.
//
// One connection is enough: the core multiplexes (measured). The connection is
// dialled on the first call, so constructing a Client touches nothing.
type Client struct {
	// Path is the unix socket to dial.
	Path string

	mu      sync.Mutex
	conn    net.Conn
	pending map[string]chan response
	nextID  atomic.Uint64
	closed  bool
}

// NewClient returns a client for one socket. Nothing is dialled yet.
func NewClient(path string) *Client {
	return &Client{Path: path, pending: make(map[string]chan response)}
}

// Call performs one request and decodes its result into out (nil to discard).
// A result the core refused comes back as *RPCError; a core that is not there
// comes back wrapped in ErrUnavailable.
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	raw, err := c.call(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("herdr-core: %s: unparseable result: %w (got %q)", method, err, truncate(string(raw), 200))
	}
	return nil
}

func (c *Client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}

	id := "r" + strconv.FormatUint(c.nextID.Add(1), 10)
	ch := make(chan response, 1)

	conn, err := c.register(id, ch)
	if err != nil {
		return nil, err
	}

	frame, err := json.Marshal(request{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		c.forget(id)
		return nil, fmt.Errorf("herdr-core: %s: encode request: %w", method, err)
	}
	if _, err := conn.Write(append(frame, '\n')); err != nil {
		c.drop(id, conn)
		return nil, fmt.Errorf("%w: writing %s to %s: %v", ErrUnavailable, method, c.Path, err)
	}

	select {
	case <-ctx.Done():
		c.forget(id)
		return nil, fmt.Errorf("herdr-core: %s: %w", method, ctx.Err())
	case res := <-ch:
		if res.transport != nil {
			return nil, res.transport
		}
		if res.Error != nil {
			return nil, decodeRPCError(res.Error)
		}
		return res.Result, nil
	}
}

// register returns a live connection with id registered on it, dialling (or
// redialling) if needed.
func (c *Client) register(id string, ch chan response) (net.Conn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, fmt.Errorf("%w: client closed", ErrUnavailable)
	}
	if c.conn == nil {
		conn, err := net.Dial("unix", c.Path)
		if err != nil {
			return nil, fmt.Errorf("%w: dial %s: %v (start it with `hc server start`)", ErrUnavailable, c.Path, err)
		}
		c.conn = conn
		go c.read(conn)
	}
	c.pending[id] = ch
	return c.conn, nil
}

// forget removes a pending id (timeout, encode failure). It does not touch the
// connection: the request may still be answered, and that answer is dropped.
func (c *Client) forget(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// drop removes a pending id and closes conn, but only if conn is still the
// current one: a redial raced by another goroutine must not be torn down.
func (c *Client) drop(id string, conn net.Conn) {
	c.mu.Lock()
	delete(c.pending, id)
	if c.conn == conn {
		c.conn = nil
		_ = conn.Close()
	}
	c.mu.Unlock()
}

// read dispatches frames to their waiting callers until the connection dies.
func (c *Client) read(conn net.Conn) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64<<10), maxFrame)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var res response
		if err := json.Unmarshal(line, &res); err != nil {
			// A frame we cannot read is a broken peer, not a broken request:
			// fail everyone rather than hanging on a reply that never comes.
			c.fail(conn, fmt.Errorf("%w: unparseable frame: %v", ErrUnavailable, err))
			return
		}
		c.mu.Lock()
		ch, ok := c.pending[res.ID]
		delete(c.pending, res.ID)
		c.mu.Unlock()
		if ok {
			ch <- res
		}
	}
	reason := sc.Err()
	if reason == nil {
		reason = errors.New("connection closed")
	}
	c.fail(conn, fmt.Errorf("%w: reading %s: %v", ErrUnavailable, c.Path, reason))
}

// fail answers every caller waiting on conn with the same transport error.
func (c *Client) fail(conn net.Conn, err error) {
	c.mu.Lock()
	if c.conn == conn {
		c.conn = nil
	}
	waiting := c.pending
	c.pending = make(map[string]chan response)
	c.mu.Unlock()
	_ = conn.Close()
	for _, ch := range waiting {
		ch <- response{transport: err}
	}
}

// Close ends the connection. Pending calls fail with ErrUnavailable.
func (c *Client) Close() error {
	c.mu.Lock()
	conn := c.conn
	c.conn = nil
	c.closed = true
	c.mu.Unlock()
	if conn == nil {
		return nil
	}
	c.fail(conn, fmt.Errorf("%w: client closed", ErrUnavailable))
	return nil
}

// decodeRPCError turns the wire error into RPCError, tolerating a numeric code
// sent as a string (a future build) and a code that is not a number at all.
func decodeRPCError(w *rpcErrorWire) *RPCError {
	e := &RPCError{Message: w.Message, Kind: w.Data.Kind, Hint: w.Data.Hint}
	trimmed := string(w.Code)
	if n, err := strconv.Atoi(strings.Trim(trimmed, `"`)); err == nil {
		e.Code = n
	}
	return e
}

// truncate shortens a byte slice for an error message.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
