// Package herdrcore connects roost to an `hc serve` runtime: herdr's headless
// core, which is a separate program from the TUI with its own socket, its own
// method names and its own status protocol.
//
// The two runtimes do not see each other's agents, so this is a second adapter
// rather than a mode of the first: a person who runs both gets both lists, and
// the window says which runtime a session belongs to.
package herdrcore

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// The wire protocol, measured on hc 0.1.21:
//
//	request   {"jsonrpc":"2.0","id":1,"method":"terminal.list","params":{"all":false}}\n
//	response  {"jsonrpc":"2.0","id":1,"result":{…}}\n
//	error     {"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"…","data":{…}}}\n
//
// Newline-delimited JSON, one frame per line. The `jsonrpc` field is optional
// on the way in; it is always sent.

// DefaultTimeout bounds one request.
const DefaultTimeout = 30 * time.Second

// Config is one herdr-core connection.
type Config struct {
	// Socket is the path to the core's socket. Empty discovers it.
	Socket string
	// Dial optionally overrides Unix socket dialing (used for SSH / relay tunnels).
	Dial func(context.Context) (net.Conn, error)
	// SourceID is the roost source this connection belongs to.
	SourceID core.SourceID
	// Upload stages an attachment on the host that runs the runtime and returns
	// a path that host can read. Remote connections set it; nil means local.
	Upload adapter.AttachmentUploader
	// FetchFile streams a file that lives on the host that runs the runtime,
	// matching herdrtui's callback. Remote connections set it so an attachment
	// path recorded in a prompt can be read back for preview.
	FetchFile func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (size, mod int64, remotePrefix string, err error)
}

// Adapter is a herdr-core connection.
type Adapter struct {
	cfg    Config
	socket string
	mu     sync.Mutex
	pool   *pool
	closed bool
}

// New builds the connection. It does not dial.
func New(cfg Config) *Adapter {
	a := &Adapter{cfg: cfg, socket: cfg.Socket}
	if a.socket == "" && cfg.Dial == nil {
		a.socket = Discover()
	}
	return a
}

// Caps is what the core can do. It has no approval protocol: a terminal is a
// program, and what it asks is on its screen.
func (a *Adapter) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapInterrupt | core.CapTerminal | core.CapKeys | core.CapAttachments
}

// Close releases the connections.
func (a *Adapter) Close() error {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	if a.pool != nil {
		a.pool.close()
	}
	return nil
}

// Discover finds the core's socket, first match wins:
//
//  1. $HC_SOCKET
//  2. $XDG_RUNTIME_DIR/herdr-core/<session>.sock
//  3. /run/user/<uid>/herdr-core/<session>.sock
//
// <session> is $HC_SESSION, else "default".
func Discover() string {
	if v := strings.TrimSpace(os.Getenv("HC_SOCKET")); v != "" {
		return v
	}
	session := strings.TrimSpace(os.Getenv("HC_SESSION"))
	if session == "" {
		session = "default"
	}
	name := session + ".sock"
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "herdr-core", name)
	}
	if runtime.GOOS == "windows" {
		if v := os.Getenv("LOCALAPPDATA"); v != "" {
			return filepath.Join(v, "herdr-core", name)
		}
	}
	return filepath.Join("/run/user", fmt.Sprint(os.Getuid()), "herdr-core", name)
}

// pool keeps a few connections; unlike the TUI socket, the core keeps a
// connection open for many requests.
type pool struct {
	path   string
	dialFn func(context.Context) (net.Conn, error)
	mu     sync.Mutex
	conn   *conn
	next   int64
	busy   chan struct{}
}

func newPool(path string, dialFn func(context.Context) (net.Conn, error)) *pool {
	return &pool{path: path, dialFn: dialFn, busy: make(chan struct{}, 1)}
}

func (p *pool) close() {
	p.mu.Lock()
	c := p.conn
	p.conn = nil
	p.mu.Unlock()
	if c != nil {
		c.close()
	}
}

type conn struct {
	net.Conn
	rd *bufio.Reader
}

func (c *conn) close() { _ = c.Conn.Close() }

func (p *pool) get(ctx context.Context) (*conn, error) {
	p.mu.Lock()
	if p.conn != nil {
		c := p.conn
		p.mu.Unlock()
		return c, nil
	}
	p.mu.Unlock()
	var nc net.Conn
	var err error
	if p.dialFn != nil {
		nc, err = p.dialFn(ctx)
	} else {
		d := net.Dialer{Timeout: 10 * time.Second}
		nc, err = d.DialContext(ctx, "unix", p.path)
	}
	if err != nil {
		return nil, &adapter.Unavailable{Addr: p.path, Err: err}
	}
	c := &conn{Conn: nc, rd: bufio.NewReaderSize(nc, 64<<10)}
	p.mu.Lock()
	p.conn = c
	p.mu.Unlock()
	return c, nil
}

func (p *pool) drop(c *conn) {
	p.mu.Lock()
	if p.conn == c {
		p.conn = nil
	}
	p.mu.Unlock()
	c.close()
}

// rpcError is a JSON-RPC error frame: the core answered, and the answer was no.
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (e *rpcError) Error() string {
	var d struct {
		Kind string `json:"kind"`
		Hint string `json:"hint"`
	}
	_ = json.Unmarshal(e.Data, &d)
	msg := fmt.Sprintf("herdr-core: %s", e.Message)
	if d.Kind != "" {
		msg += " (" + d.Kind + ")"
	}
	if d.Hint != "" {
		msg += ": " + d.Hint
	}
	return msg
}

// call sends one request and reads its answer.
func (p *pool) call(ctx context.Context, method string, params any, out any) (retErr error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	// Acquire before get/dial: waiting for the shared connection is bounded,
	// and concurrent callers cannot create orphaned connections.
	select {
	case p.busy <- struct{}{}:
		defer func() { <-p.busy }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The core keeps one persistent connection. If the server (or an SSH/relay
	// hop) closed it while it sat idle, the first read or write fails; retrying
	// once on a fresh connection keeps a healthy runtime from looking unreachable.
	reused := false
	p.mu.Lock()
	reused = p.conn != nil
	p.mu.Unlock()
	for attempt := 0; ; attempt++ {
		c, err := p.get(ctx)
		if err != nil {
			return err
		}
		finished := make(chan struct{})
		stop := context.AfterFunc(ctx, func() { c.close(); close(finished) })
		deadlineCleanup := func() {
			if !stop() {
				<-finished
			}
			if err := ctx.Err(); err != nil {
				p.drop(c)
				retErr = err
			}
		}
		if err := ctx.Err(); err != nil {
			deadlineCleanup()
			return err
		}

		p.mu.Lock()
		p.next++
		id := p.next
		p.mu.Unlock()

		frame, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if err != nil {
			deadlineCleanup()
			return err
		}
		if dl, ok := ctx.Deadline(); ok {
			_ = c.SetDeadline(dl)
		} else {
			_ = c.SetDeadline(time.Now().Add(DefaultTimeout))
		}
		var opErr error
		if _, err := c.Write(append(frame, '\n')); err != nil {
			p.drop(c)
			opErr = &adapter.Unavailable{Addr: p.path, Err: err}
		} else {
			line, rerr := readLine(c.rd)
			if rerr != nil {
				p.drop(c)
				opErr = &adapter.Unavailable{Addr: p.path, Err: rerr}
			} else {
				var resp struct {
					Result json.RawMessage `json:"result"`
					Error  *rpcError       `json:"error"`
				}
				if uerr := json.Unmarshal(line, &resp); uerr != nil {
					p.drop(c)
					deadlineCleanup()
					return fmt.Errorf("herdr-core: unreadable answer to %s: %w", method, uerr)
				}
				if resp.Error != nil {
					deadlineCleanup()
					return resp.Error
				}
				if out != nil && len(resp.Result) > 0 {
					if uerr := json.Unmarshal(resp.Result, out); uerr != nil {
						deadlineCleanup()
						return fmt.Errorf("herdr-core: %s answer: %w", method, uerr)
					}
				}
				deadlineCleanup()
				return nil
			}
		}
		deadlineCleanup()
		if opErr != nil {
			if reused && attempt == 0 && isCoreTransportBreak(opErr) {
				reused = false
				continue
			}
			return opErr
		}
	}
}

// isCoreTransportBreak reports a connection that died between calls, which is
// safe to retry once on a fresh dial for the same reason as herdrtui's pool.
func isCoreTransportBreak(err error) bool {
	var u *adapter.Unavailable
	if !errors.As(err, &u) {
		return false
	}
	return errors.Is(u.Err, io.EOF) || errors.Is(u.Err, io.ErrUnexpectedEOF) ||
		errors.Is(u.Err, io.ErrClosedPipe) || errors.Is(u.Err, syscall.EPIPE) ||
		errors.Is(u.Err, syscall.ECONNRESET)
}

func readLine(rd *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := rd.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > 16<<20 {
			return nil, fmt.Errorf("herdr-core: answer too long")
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

func (a *Adapter) rpc() (*pool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil, &adapter.Unavailable{Err: errors.New("connection closed")}
	}
	if a.socket == "" && a.cfg.Dial == nil {
		return nil, &adapter.Unavailable{Err: fmt.Errorf("no herdr-core socket: set HC_SOCKET, or start `hc serve`")}
	}
	if a.pool == nil {
		a.pool = newPool(a.socket, a.cfg.Dial)
	}
	return a.pool, nil
}

// statusRecord is one OSC 7501 record: what the program says it is doing. The
// core draws nothing and guesses nothing, so this is the only status source.
type statusRecord struct {
	State    string `json:"state"`
	App      string `json:"app"`
	Title    string `json:"title"`
	Msg      string `json:"msg"`
	Progress *int   `json:"progress"`
}

type terminal struct {
	Address  string            `json:"address"`
	Cwd      string            `json:"cwd"`
	CreatedM int64             `json:"created_ms"`
	Labels   map[string]string `json:"labels"`
	Name     *string           `json:"name"`
	Screen   string            `json:"screen"`
	State    string            `json:"state"`
	Status   *statusRecord     `json:"status"`
	Argv     []string          `json:"argv"`
}

// List implements adapter.Adapter: one session per terminal that runs something.
func (a *Adapter) List(ctx context.Context) ([]core.Session, error) {
	p, err := a.rpc()
	if err != nil {
		return nil, err
	}
	var res struct {
		Terminals []terminal `json:"terminals"`
	}
	if err := p.call(ctx, "terminal.list", map[string]any{"all": false}, &res); err != nil {
		return nil, err
	}
	out := make([]core.Session, 0, len(res.Terminals))
	for _, t := range res.Terminals {
		if t.Address == "" {
			continue
		}
		s := core.Session{
			ID:           t.Address,
			Source:       a.cfg.SourceID,
			Title:        t.title(),
			Status:       statusOf(t),
			Cwd:          t.Cwd,
			Runtime:      "core",
			TerminalOnly: true,
			Updated:      time.UnixMilli(t.CreatedM),
		}
		if s.Title == "" {
			s.Title = firstLine(strings.Join(t.Argv, " "), 60)
		}
		out = append(out, s)
	}
	return out, nil
}

func (t terminal) title() string {
	if t.Status != nil && t.Status.Title != "" {
		return t.Status.Title
	}
	if t.Name != nil && *t.Name != "" {
		return *t.Name
	}
	if t.Status != nil && t.Status.App != "" {
		return t.Status.App
	}
	return ""
}

// statusOf reads the program's own report, and never a guess from the screen.
func statusOf(t terminal) core.Status {
	if t.Status != nil {
		switch t.Status.State {
		case "working", "running", "busy":
			return core.StatusWorking
		case "blocked", "waiting", "needs_input":
			return core.StatusBlocked
		case "idle", "done":
			return core.StatusIdle
		}
	}
	switch t.State {
	case "running":
		return core.StatusWorking
	case "exited":
		return core.StatusDone
	}
	return core.StatusUnknown
}

// Transcript implements adapter.Adapter: the terminal's screen, said plainly.
func (a *Adapter) Transcript(ctx context.Context, address string, limit int) ([]core.Event, error) {
	p, err := a.rpc()
	if err != nil {
		return nil, err
	}
	var res struct {
		Terminal terminal `json:"terminal"`
		Screen   string   `json:"screen"`
	}
	if err := p.call(ctx, "terminal.get", map[string]any{"terminal": address}, &res); err != nil {
		if isNotFound(err) {
			return nil, &adapter.NoSession{ID: address, Err: err}
		}
		return nil, err
	}
	text := res.Screen
	if text == "" {
		text = res.Terminal.Screen
	}
	text = strings.TrimRight(text, "\n")
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	return []core.Event{{
		ID:   "screen-" + address,
		Kind: core.EventNotice,
		Role: core.RoleSystem,
		Text: text,
		At:   time.Now(),
	}}, nil
}

func isNotFound(err error) bool {
	var r *rpcError
	if !errors.As(err, &r) {
		return false
	}
	var d struct {
		Kind string `json:"kind"`
	}
	_ = json.Unmarshal(r.Data, &d)
	return d.Kind == "not_found" || strings.Contains(r.Message, "not found")
}

// Send implements adapter.Sender: type the text and let the program take it,
// without waiting for a turn roost cannot observe.
func (a *Adapter) Send(ctx context.Context, req core.SendRequest) error {
	p, err := a.rpc()
	if err != nil {
		return err
	}
	atts, err := adapter.StageAttachments(ctx, req.Attachments, a.cfg.Upload)
	if err != nil {
		return err
	}
	return p.call(ctx, "terminal.send", map[string]any{
		"terminal": req.Session, "text": adapter.AttachmentText(req.Text, atts), "wait": false,
	}, nil)
}

// FetchAttachment implements adapter.AttachmentFetcher: read a file staged on
// the host that runs the core, through the same file channel session files use.
func (a *Adapter) FetchAttachment(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	if a.cfg.FetchFile == nil {
		return nil, &adapter.Unsupported{What: "attachment fetch"}
	}
	return adapter.FetchAttachmentBytes(maxBytes, func(dst io.Writer) error {
		_, _, _, err := a.cfg.FetchFile(ctx, path, 0, "", dst)
		return err
	})
}

// Interrupt implements adapter.Interrupter: the core's own interrupt.
func (a *Adapter) Interrupt(ctx context.Context, address string) error {
	p, err := a.rpc()
	if err != nil {
		return err
	}
	return p.call(ctx, "terminal.interrupt", map[string]any{"terminal": address}, nil)
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	r := []rune(strings.TrimSpace(s))
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return string(r)
}
