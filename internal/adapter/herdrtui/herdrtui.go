// Package herdrtui connects roost to an already-running herdr TUI, over its own
// socket.
//
// It reads panes and sends input to the selected terminal. Continuing saved
// history asks the running local herdr to focus or open that session.
package herdrtui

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
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
)

// The wire protocol, measured on herdr 0.9.5:
//
//	request   {"id":"r0","method":"agent.list","params":{}}\n
//	response  {"id":"r0","result":{…}}\n
//	error     {"id":"r0","error":{"code":"…","message":"…"}}\n
//
// One JSON object per line, no envelope, and the id must be a string. The
// server closes the socket after answering a request/response method, so the
// client keeps a small pool and replaces what the server closed.

// DefaultTimeout bounds one request end to end, including reading a large answer.
const DefaultTimeout = 30 * time.Second

// firstByteTimeout bounds the wait for the start of an answer. A runtime that is
// there answers promptly even when the answer itself is long, so silence this
// long means the peer is gone — and reporting that at 30s, the size of the
// request budget, made a dead link look like a slow one.
var firstByteTimeout = 10 * time.Second

// maxFrame bounds one response line: an `agent.read` of 200 lines is tens of
// KB, so 16 MB is "never, unless something is wrong".
const maxFrame = 16 << 20

// Config is one herdr TUI connection.
type Config struct {
	// Socket is the path to herdr's JSON-RPC socket. Empty discovers it.
	Socket string
	// Dial optionally overrides JSON-RPC socket dialing (used for SSH / relay tunnels).
	Dial func(context.Context) (net.Conn, error)
	// TerminalDial opens Herdr's versioned terminal control stream. It is
	// separate from the JSON-RPC socket and may be nil on unsupported transports.
	TerminalDial func(context.Context) (net.Conn, error)
	// SourceID is the roost source this connection belongs to.
	SourceID core.SourceID
	// Local marks a connection on this machine. A remote Pi pane reads its
	// catalog from the host that runs it through FetchFileTail/FetchFile, so
	// model and reasoning switching stay in the window over SSH and relay too.
	Local bool
	// FetchFile streams a session file that lives on the remote host. offset is
	// the number of bytes already mirrored locally and prefixHash is the SHA-256
	// of those bytes (empty for offset 0); the callback writes the remaining
	// bytes to dst and returns the remote file's size, mtime and the SHA-256 it
	// saw for the first offset bytes ("-" when the host cannot hash). It is what
	// lets a pane over SSH read its conversation instead of its terminal screen.
	// Nil means remote session files cannot be read.
	FetchFile func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (size, mod int64, remotePrefix string, err error)
	// FetchFileMeta is FetchFile with the mtime the mirror last saw for path.
	// The far side can then skip hashing a large unchanged prefix: a switch
	// between agents checks metadata instead of re-reading the whole file. When
	// nil, FetchFile is used the old way.
	FetchFileMeta func(ctx context.Context, path string, offset int64, prefixHash string, knownMod int64, dst io.Writer) (size, mod int64, remotePrefix string, err error)
	// FetchFileTail reads the last maxBytes of a session file on the remote
	// host and returns the file's full size and mtime. It lets a remote pane
	// read model, reasoning and context from its agent's session file without
	// copying the whole transcript.
	FetchFileTail func(ctx context.Context, path string, maxBytes int64, dst io.Writer) (size, mod int64, err error)
	// Branch reads the branch checked out at dir on the host that runs the
	// runtime. herdr's pane listing does not report a branch, so a remote
	// connection sets this to read the far-side repository; a local connection
	// leaves it nil and reads its own filesystem.
	Branch func(ctx context.Context, dir string) (branch string, ok bool, err error)
	// Upload stages an attachment on the host that runs the runtime and returns
	// a path that host can read. It is set for remote connections (SSH or a
	// relay): a terminal-backed agent only receives paths in its prompt, and a
	// local path does not exist on the far side. Nil means the runtime runs on
	// this machine and reads local paths directly.
	Upload adapter.AttachmentUploader
	// ResolveSession finds the session file of an agent on the host that runs
	// the runtime from the id or working directory the pane reports. herdr
	// names either a path or the agent's own session id; a remote pane whose
	// runtime only sends an id has no way to know the file without asking the
	// far side. Nil means id-only references cannot be resolved.
	ResolveSession func(ctx context.Context, agent, id, cwd string) (path string, ok bool, err error)
}

// Adapter is a herdr TUI connection.
type Adapter struct {
	cfg            Config
	socket         string
	pool           *pool
	mu             sync.Mutex
	closed         bool
	terminalCtx    context.Context
	terminalCancel context.CancelFunc
	// resizeMu guards the control streams, their per-pane generations and held
	// input. It is never held across network I/O: a slow or half-open dial for
	// one pane must not freeze the other panes or the main thread. The map only
	// answers which control belongs to a pane. A split tab shows several panes
	// at once, and each needs its own control stream: one stream controls one
	// terminal and carries its frames and input.
	resizeMu   sync.Mutex
	controls   map[string]*terminalControl
	controlGen map[string]uint64
	paneOps    map[string]chan struct{}
	// closeTrack waits for control streams closed on their own goroutine, so
	// releasing a pane never waits on the window thread and Close still joins
	// every stream before returning.
	closeTrackMu sync.Mutex
	closeTracked bool
	closeWG      sync.WaitGroup
	// heldInput is terminal input that arrived before the control stream for
	// that pane was writable, so the first keystrokes are not lost.
	heldInput map[string][]byte
	// frameMu guards the per-pane output sinks the control streams feed.
	frameMu     sync.RWMutex
	sinks       map[string]terminalSinks
	watchMu     sync.RWMutex
	watchEmit   func(core.Notice)
	watchActive bool
	agentPanes  map[string]bool
	// files maps a pane to the session file its runtime reported, so a
	// transcript reads the conversation rather than the screen.
	files map[string]string
	// sources maps a pane to the agent's own name ("pi", "codex"), which says
	// how to read that file.
	sources map[string]string
	// sessionRefs remembers the session reference last reported for a pane so a
	// /new or /clear that changes it can be noticed even when herdr emits no
	// pane.updated event for a pure session replacement.
	sessionRefs map[string]core.SessionRef
	history     [history.Pi + 1]*history.Adapter
	// listedAt records the last successful List, so Watch can avoid an
	// immediate duplicate list right after the client already listed.
	listedAt time.Time
	listedOK bool
	// labels cache workspace and tab labels: they change on topology events,
	// not on every status poll, and fetching them is two extra round trips per
	// list over SSH or a relay.
	labelsMu    sync.Mutex
	labelsAt    time.Time
	labelsValid bool
	workspaces  map[string]inventoryLabel
	tabs        map[string]inventoryLabel
	// fileChecked remembers when a pane's session file was looked up, so a
	// screen-only pane does not trigger a full pane list on every transcript
	// read.
	fileCheckMu sync.Mutex
	fileChecked map[string]time.Time
	// mirrorMu guards the scratch copies of remote session files. They let a
	// remote pane reuse the local history parser and its append cache.
	mirrorMu  sync.Mutex
	mirrorDir string
	mirrors   map[string]*mirrorState
	// metaMu guards cached remote session metadata, keyed by agent kind and
	// remote path, so a list or watch burst does not re-read the same tail.
	metaMu    sync.Mutex
	metaCache map[string]*remoteMetaEntry
	// modelCatMu guards the remote Pi model catalog cache, keyed by the
	// catalog path on the remote host.
	modelCatMu    sync.Mutex
	modelCatCache map[string]remotePiCatalogEntry
	// defaultsMu guards the short-lived per-agent defaults cache (catalog and
	// config defaults) used to fill a fresh pane before it has any session file.
	defaultsMu    sync.Mutex
	defaultsCache map[string]cachedAgentDefaults
	// Switching between a few agents must not pay for a new SSH round trip for
	// the same unchanged screen or layout. Both caches are short-lived: they
	// bridge a revisit, while the live terminal stream and the regular list
	// cycle keep the data fresh.
	screenMu sync.Mutex
	screens  map[string]cachedScreen
	layoutMu sync.Mutex
	layouts  map[string]cachedLayout
	// branchMu guards cached remote branch readings, so a listing with several
	// panes in one directory and the composer's place tick share one read.
	branchMu sync.Mutex
	branches map[string]branchCacheEntry
}

type branchCacheEntry struct {
	branch string
	ok     bool
	at     time.Time
}

type cachedScreen struct {
	screen adapter.Screen
	at     time.Time
}

type cachedLayout struct {
	layout adapter.Layout
	at     time.Time
}

// These are variables so a test can shorten them or show an expired cache.
var (
	screenCacheTTL = 2 * time.Second
	layoutCacheTTL = 5 * time.Second
	branchCacheTTL = 4 * time.Second
)

// New builds the connection. It does not dial.
func New(cfg Config) *Adapter {
	terminalCtx, terminalCancel := context.WithCancel(context.Background())
	a := &Adapter{cfg: cfg, socket: cfg.Socket, terminalCtx: terminalCtx, terminalCancel: terminalCancel, files: map[string]string{}, sources: map[string]string{}, agentPanes: map[string]bool{}, fileChecked: map[string]time.Time{}}
	if a.socket == "" && cfg.Dial == nil {
		a.socket = Discover()
	}
	return a
}

// Caps is what a herdr TUI can do: read a pane, type into it, and interrupt by
// sending the key the program itself listens for. There is no approval: a pane
// is a screen, not a protocol.
func (a *Adapter) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapWatch | core.CapSend | core.CapInterrupt | core.CapKeys | core.CapTerminal | core.CapAttachments
}

// Close releases the connections.
func (a *Adapter) Close() error {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	a.terminalCancel()
	a.resizeMu.Lock()
	controls := a.controls
	a.controls, a.heldInput = nil, nil
	a.resizeMu.Unlock()
	a.closeTrackMu.Lock()
	a.closeTracked = true
	a.closeTrackMu.Unlock()
	for _, control := range controls {
		control.close()
	}
	if a.pool != nil {
		a.pool.close()
	}
	a.closeWG.Wait()
	a.mirrorMu.Lock()
	dir := a.mirrorDir
	a.mirrorDir, a.mirrors = "", nil
	a.mirrorMu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	return nil
}

// closeControlAsync closes a control stream without making the caller wait on
// its transport. Adapter.Close waits for every such close to finish.
func (a *Adapter) closeControlAsync(control *terminalControl) {
	if control == nil {
		return
	}
	a.closeTrackMu.Lock()
	if a.closeTracked {
		a.closeTrackMu.Unlock()
		control.close()
		return
	}
	a.closeWG.Add(1)
	a.closeTrackMu.Unlock()
	go func() {
		defer a.closeWG.Done()
		control.close()
	}()
}

// Discover finds herdr's socket the way herdr's own tools do, first match wins:
//
//  1. $HERDR_SOCKET_PATH
//  2. $HERDR_SOCKET
//  3. $HERDR_SESSION=<name> → <config>/herdr/sessions/<name>/herdr.sock
//  4. <config>/herdr/herdr.sock
//
// <config> follows the platform's config directory: $XDG_CONFIG_HOME on Linux,
// ~/Library/Application Support on macOS, %APPDATA%/LOCALAPPDATA on Windows,
// with ~/.config as the shared fallback. Existing sockets win over the first
// candidate so a host that keeps its socket in the legacy ~/.config location
// still finds it.
func Discover() string {
	for _, k := range []string{"HERDR_SOCKET_PATH", "HERDR_SOCKET"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	name := strings.TrimSpace(os.Getenv("HERDR_SESSION"))
	var fallback string
	for _, dir := range configDirs() {
		var candidate string
		if name != "" {
			candidate = filepath.Join(dir, "herdr", "sessions", name, "herdr.sock")
		} else {
			candidate = filepath.Join(dir, "herdr", "herdr.sock")
		}
		if fallback == "" {
			fallback = candidate
		}
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	if fallback != "" {
		return fallback
	}
	if name != "" {
		return filepath.Join(configDir(), "herdr", "sessions", name, "herdr.sock")
	}
	return filepath.Join(configDir(), "herdr", "herdr.sock")
}

func configDirs() []string {
	var dirs []string
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		dir = filepath.Clean(dir)
		for _, seen := range dirs {
			if seen == dir {
				return
			}
		}
		dirs = append(dirs, dir)
	}
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		add(v)
	}
	if dir, err := os.UserConfigDir(); err == nil {
		add(dir)
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Join(home, ".config"))
	}
	if runtime.GOOS == "windows" {
		add(os.Getenv("LOCALAPPDATA"))
	}
	return dirs
}

func configDir() string {
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return v
	}
	if runtime.GOOS == "windows" {
		if v := os.Getenv("APPDATA"); v != "" {
			return v
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return filepath.Join(home, ".config")
}

// rpcError is a JSON-RPC error frame: the server answered, and the answer was
// "no". It is distinct from a transport failure, because the caller must not
// retry it.
type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return "herdr: rpc error"
	}
	return fmt.Sprintf("herdr: %s: %s", e.Code, e.Message)
}

// errUnavailable is "the socket is not there, or it closed".
var errUnavailable = errors.New("herdr: the runtime is not reachable")

// pool keeps a few connections, each with one reader, since the server closes a
// connection after answering a request.
type pool struct {
	path   string
	dialFn func(context.Context) (net.Conn, error)
	mu     sync.Mutex
	idle   []*conn
	next   int64
	// closesAfterAnswer is learned when a reused connection turns out to be
	// closed by the server after answering (herdr's normal request/response
	// behaviour over SSH and a relay). Once known, connections are closed
	// instead of pooled, so the next request does not spend a round trip
	// writing to a dead socket and retrying.
	closesAfterAnswer bool
}

func newPool(path string, dialFn func(context.Context) (net.Conn, error)) *pool {
	return &pool{path: path, dialFn: dialFn}
}

func (p *pool) close() {
	p.mu.Lock()
	idle := p.idle
	p.idle = nil
	p.mu.Unlock()
	for _, c := range idle {
		c.close()
	}
}

type conn struct {
	net.Conn
	rd  *bufio.Reader
	id  int64
	mu  sync.Mutex
	bad bool
	// idleSince is when this connection went back into the pool. A connection
	// that has been sitting there longer than poolIdleTTL is closed instead of
	// handed out: over SSH or a relay the far end may have dropped it long ago,
	// and a write to it fails only after the caller has already waited.
	idleSince time.Time
}

// poolIdleTTL bounds how long a pooled connection may sit unused. Herdr closes
// a connection after answering, so a connection idle this long is more likely
// dead than not, and dialing is cheaper than discovering that mid-request.
//
// It is a variable so a test can shorten it.
var poolIdleTTL = 30 * time.Second

func (p *pool) get(ctx context.Context) (*conn, bool, error) {
	p.mu.Lock()
	for len(p.idle) > 0 {
		c := p.idle[len(p.idle)-1]
		p.idle = p.idle[:len(p.idle)-1]
		if !c.idleSince.IsZero() && time.Since(c.idleSince) > poolIdleTTL {
			p.mu.Unlock()
			c.close()
			p.mu.Lock()
			continue
		}
		p.mu.Unlock()
		return c, true, nil
	}
	p.mu.Unlock()
	c, err := p.dial(ctx)
	return c, false, err
}

func (p *pool) dial(ctx context.Context) (*conn, error) {
	if p.dialFn != nil {
		nc, err := p.dialFn(ctx)
		if err != nil {
			return nil, &adapter.Unavailable{Addr: p.path, Err: err}
		}
		return &conn{Conn: nc, rd: bufio.NewReaderSize(nc, 64<<10)}, nil
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	nc, err := d.DialContext(ctx, "unix", p.path)
	if err != nil {
		return nil, &adapter.Unavailable{Addr: p.path, Err: err}
	}
	return &conn{Conn: nc, rd: bufio.NewReaderSize(nc, 64<<10)}, nil
}

func (p *pool) put(c *conn) {
	if c.bad {
		c.close()
		return
	}
	p.mu.Lock()
	if p.closesAfterAnswer {
		p.mu.Unlock()
		c.close()
		return
	}
	if len(p.idle) < 4 {
		c.idleSince = time.Now()
		p.idle = append(p.idle, c)
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	c.close()
}

func (c *conn) close() { _ = c.Conn.Close() }

// Only known read-only methods may retry a stale pooled connection. Mutating
// requests use a fresh socket and one attempt: a lost response is not proof
// that the runtime did not apply the request.
func (p *pool) call(ctx context.Context, method string, params any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	readOnly := method == "agent.list" || method == "agent.read" || method == "pane.list" ||
		method == "pane.read" || method == "workspace.list" || method == "tab.list" ||
		method == "pane.get" || method == "pane.layout" || method == "pane.process_info" || method == "pane.selection.read"
	if !readOnly {
		c, err := p.dial(ctx)
		if err != nil {
			return err
		}
		return p.callOn(ctx, c, method, params, out)
	}
	c, reused, err := p.get(ctx)
	if err != nil {
		return err
	}
	err = p.callOn(ctx, c, method, params, out)
	if err != nil && isTransportBreak(err) && ctx.Err() == nil {
		if reused {
			p.mu.Lock()
			p.closesAfterAnswer = true
			p.mu.Unlock()
		}
		// A fresh dial can also be dead: an SSH prewarmed channel or a relay
		// stream may have been closed by the far side while it waited. The
		// method is read-only, so retrying once on a fresh connection is safe.
		c2, err2 := p.dial(ctx)
		if err2 != nil {
			return err2
		}
		return p.callOn(ctx, c2, method, params, out)
	}
	return err
}

// Transport errors can occur after delivery; only reads may retry them.
//
// A reused connection the server has already closed is the normal case, not an
// exception: herdr closes a socket after answering a request. Locally the next
// write fails with EPIPE, but over SSH or a relay the close arrives as a clean
// EOF on read, which used to surface as "the runtime is not reachable" on an
// otherwise healthy connection.
func isTransportBreak(err error) bool {
	var u *adapter.Unavailable
	if !errors.As(err, &u) {
		return false
	}
	return errors.Is(u.Err, errUnavailable) || errors.Is(u.Err, io.EOF) ||
		errors.Is(u.Err, io.ErrUnexpectedEOF) || errors.Is(u.Err, io.ErrClosedPipe) ||
		errors.Is(u.Err, syscall.EPIPE) || errors.Is(u.Err, syscall.ECONNRESET)
}

func (p *pool) callOn(ctx context.Context, c *conn, method string, params any, out any) (retErr error) {
	// Stop and join the cancellation callback before returning this socket to
	// the pool, so an old request cannot close the next request's connection.
	finished := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { c.close(); close(finished) })
	defer func() {
		if !stop() {
			<-finished
		}
		if err := ctx.Err(); err != nil {
			c.bad = true
			retErr = err
		}
		p.put(c)
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	p.next++
	id := fmt.Sprintf("r%d", p.next)
	p.mu.Unlock()

	body, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	dl, ok := ctx.Deadline()
	if !ok {
		dl = time.Now().Add(DefaultTimeout)
	}
	_ = c.SetDeadline(dl)
	if _, err := c.Write(append(body, '\n')); err != nil {
		c.bad = true
		return &adapter.Unavailable{Addr: p.path, Err: err}
	}
	// The answer must at least start within firstByteTimeout; the rest of it may
	// take as long as the request budget allows. Without this split, a runtime
	// that accepted the connection and then went quiet was only reported when
	// the whole 30s request budget ran out.
	if first := time.Now().Add(firstByteTimeout); first.Before(dl) {
		_ = c.SetReadDeadline(first)
	}
	// readLine reads one line, so the read deadline it runs under is the whole
	// read. A line longer than firstByteTimeout is rare and the deadline is
	// restored on the next call, which is why the split is safe here.
	line, err := readLine(c.rd)
	if err != nil {
		c.bad = true
		if errors.Is(err, io.EOF) {
			return &adapter.Unavailable{Addr: p.path, Err: errUnavailable}
		}
		return &adapter.Unavailable{Addr: p.path, Err: err}
	}
	var frame struct {
		ID     string          `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(line, &frame); err != nil {
		c.bad = true
		return fmt.Errorf("herdr: unreadable answer to %s: %w", method, err)
	}
	if frame.Error != nil {
		// The server answered, so the connection is fine.
		return frame.Error
	}
	if out != nil && len(frame.Result) > 0 {
		if err := json.Unmarshal(frame.Result, out); err != nil {
			return fmt.Errorf("herdr: %s answer: %w", method, err)
		}
	}
	return nil
}

func readLine(rd *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := rd.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > maxFrame {
			return nil, fmt.Errorf("herdr: answer longer than %d bytes", maxFrame)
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
		return nil, &adapter.Unavailable{Err: fmt.Errorf("no herdr socket: set HERDR_SOCKET_PATH, or start herdr")}
	}
	if a.pool == nil {
		a.pool = newPool(a.socket, a.cfg.Dial)
	}
	return a.pool, nil
}

// agentEntry describes a pane from pane.list or the legacy agent.list. The live
// runtime sends.
//
// The title is `terminal_title`, not `title`: herdr names it after the
// terminal's own title bar, which is what the person sees in their TUI. Reading
// a `title` field that does not exist left every row named after its directory,
// which the live acceptance caught.
type agentEntry struct {
	Agent         string            `json:"agent"`
	AgentSession  sessionRef        `json:"agent_session"`
	AgentStatus   string            `json:"agent_status"`
	Cwd           string            `json:"cwd"`
	Foreground    string            `json:"foreground_cwd"`
	PaneID        string            `json:"pane_id"`
	WorkspaceID   string            `json:"workspace_id"`
	TabID         string            `json:"tab_id"`
	TerminalID    string            `json:"terminal_id"`
	Focused       bool              `json:"focused"`
	Title         string            `json:"terminal_title"`
	TitleStripped string            `json:"terminal_title_stripped"`
	Label         string            `json:"label"`
	Tokens        map[string]string `json:"tokens"`
}

type sessionRef struct {
	Agent  string `json:"agent"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	Value  string `json:"value"`
}

// localFilesystem reports whether the paths a pane reports exist on this
// machine. Over SSH or a relay the pane's cwd and session files live on the
// other host, so reading the local paths would either fail or, worse, read an
// unrelated file that happens to share the path.
func (a *Adapter) localFilesystem() bool {
	return a.cfg.Dial == nil || a.cfg.Local
}

// List includes each pane in the connected workspace inventory.
func (a *Adapter) List(ctx context.Context) ([]core.Session, error) {
	p, err := a.rpc()
	if err != nil {
		return nil, err
	}
	panes, err := listPanes(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]core.Session, 0, len(panes))
	var workspaces, tabs map[string]inventoryLabel
	if len(panes) > 0 {
		workspaces, tabs, err = a.cachedPaneLabels(ctx, p)
		if err != nil {
			return nil, err
		}
	}
	local := a.localFilesystem()
	branches := map[string]string{}
	if !local {
		if a.cfg.Branch != nil {
			branches = a.remoteBranches(ctx, panes)
		}
		a.prefetchRemoteMetadata(ctx, panes)
	}
	files, sources := map[string]string{}, map[string]string{}
	refs := map[string]core.SessionRef{}
	agentPanes := map[string]bool{}
	// Two panes of the same agent in one folder cannot be told apart by the
	// folder alone, so a pane without a session reference only falls back to
	// the folder's newest session when it is the only one there.
	agentCwds := map[string]int{}
	for _, e := range panes {
		if e.AgentSession.Value == "" {
			if agent := firstNonEmpty(e.AgentSession.Agent, e.Agent); agent != "" {
				agentCwds[strings.ToLower(agent)+"|"+firstNonEmpty(e.Foreground, e.Cwd)]++
			}
		}
	}
	for i, e := range panes {
		if e.PaneID == "" {
			continue
		}
		s := core.Session{
			ID: e.PaneID, Source: a.cfg.SourceID,
			Title:  firstNonEmpty(e.Label, e.TitleStripped, e.Title),
			Status: statusOf(e.AgentStatus), Cwd: firstNonEmpty(e.Foreground, e.Cwd),
			Agent: e.Agent, Runtime: "tui", Writable: e.Agent != "",
			AgentSession: sessionReference(e.AgentSession),
			Workspace:    e.WorkspaceID, WorkspaceLabel: workspaces[e.WorkspaceID].Label,
			WorkspaceTokens: workspaces[e.WorkspaceID].Tokens, WorkspaceOrder: workspaces[e.WorkspaceID].Order,
			Tab: e.TabID, TabLabel: tabs[e.TabID].Label, TabOrder: tabs[e.TabID].Order, PaneOrder: i, TerminalID: e.TerminalID,
			PaneLabel: e.Label, TerminalTitle: e.Title, TerminalTitleStripped: e.TitleStripped, Tokens: e.Tokens,
			// Agent identity comes from herdr's Agent field. The session file is
			// optional: a fresh Agent may not have written it yet, but it must
			// still appear in the Agent conversation inventory. Only a pane with
			// no Agent identity is a terminal-only pane.
			TerminalOnly: e.Agent == "",
		}
		if ref := sessionReference(e.AgentSession); ref != nil {
			refs[e.PaneID] = *ref
		}
		resolved := ""
		if local {
			resolved = applyAgentContextWith(&s, e, agentCwds[strings.ToLower(firstNonEmpty(e.AgentSession.Agent, e.Agent))+"|"+firstNonEmpty(e.Foreground, e.Cwd)] <= 1)
			s.GitBranch = cachedGitBranch(s.Cwd)
		} else {
			a.applyRemoteAgentContext(ctx, &s, e, false)
			s.GitBranch = branches[s.Cwd]
		}
		if strings.TrimSpace(s.Agent) == "" {
			s.Agent = firstNonEmpty(e.AgentSession.Agent, e.Agent)
		}
		a.fillAgentDefaults(ctx, &s)
		// A pane with no title at all falls back to the directory it runs in,
		// shortened: that is what tells two panes of the same agent apart.
		if strings.TrimSpace(s.Title) == "" {
			s.Title = lastPathPart(firstNonEmpty(e.Foreground, e.Cwd))
		}
		if e.Agent != "" {
			agentPanes[e.PaneID] = true
		}
		if local {
			if e.AgentSession.Kind == "path" && e.AgentSession.Value != "" {
				files[e.PaneID] = e.AgentSession.Value
				sources[e.PaneID] = firstNonEmpty(e.AgentSession.Source, e.AgentSession.Agent, e.Agent)
			} else if resolved != "" {
				files[e.PaneID] = resolved
				sources[e.PaneID] = firstNonEmpty(e.AgentSession.Source, e.AgentSession.Agent, e.Agent)
			}
		} else if (a.cfg.FetchFile != nil || a.cfg.FetchFileMeta != nil || a.cfg.FetchFileTail != nil) &&
			e.AgentSession.Kind == "path" && e.AgentSession.Value != "" {
			files[e.PaneID] = e.AgentSession.Value
			sources[e.PaneID] = firstNonEmpty(e.AgentSession.Source, e.AgentSession.Agent, e.Agent)
		}
		out = append(out, s)
	}
	a.mu.Lock()
	a.files, a.sources, a.agentPanes, a.sessionRefs = files, sources, agentPanes, refs
	a.listedAt = time.Now()
	a.listedOK = true
	a.mu.Unlock()
	a.fileCheckMu.Lock()
	a.fileChecked = map[string]time.Time{}
	a.fileCheckMu.Unlock()
	return out, nil
}

// freshList reports whether List ran recently enough that Watch can subscribe
// to the known pane set without immediately listing again.
func (a *Adapter) freshList() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.listedOK && time.Since(a.listedAt) < 2*time.Second
}

// Branch reads the checked-out branch for a session's working directory and
// implements adapter.BranchReader. A remote read can block on a round trip;
// callers ask it off the UI thread.
func (a *Adapter) Branch(ctx context.Context, s core.Session) (string, bool) {
	return a.branchAt(ctx, s.Cwd)
}

// branchAt reads a directory's branch, caching remote readings briefly so a
// multi-pane listing and the composer's place tick do not each pay a round
// trip. Local connections read HEAD directly (the path cache in gitbranch.go
// already handles the walk).
func (a *Adapter) branchAt(ctx context.Context, dir string) (string, bool) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", false
	}
	if a.localFilesystem() {
		return LocalBranch(dir)
	}
	if a.cfg.Branch == nil {
		return "", false
	}
	now := time.Now()
	a.branchMu.Lock()
	if entry, ok := a.branches[dir]; ok && now.Sub(entry.at) < branchCacheTTL {
		a.branchMu.Unlock()
		return entry.branch, entry.ok
	}
	a.branchMu.Unlock()
	branch, ok, err := a.cfg.Branch(ctx, dir)
	if err != nil {
		return "", false
	}
	a.branchMu.Lock()
	if a.branches == nil {
		a.branches = map[string]branchCacheEntry{}
	}
	a.branches[dir] = branchCacheEntry{branch: branch, ok: ok, at: time.Now()}
	a.branchMu.Unlock()
	return branch, ok
}

// remoteBranches resolves the unique working directories of a pane listing in
// parallel, bounded so one huge workspace cannot flood the far side.
func (a *Adapter) remoteBranches(ctx context.Context, panes []agentEntry) map[string]string {
	dirs := map[string]bool{}
	for _, e := range panes {
		if dir := firstNonEmpty(e.Foreground, e.Cwd); dir != "" {
			dirs[dir] = true
		}
	}
	out := make(map[string]string, len(dirs))
	if len(dirs) == 0 {
		return out
	}
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		sem = make(chan struct{}, 4)
	)
	for dir := range dirs {
		wg.Add(1)
		go func(dir string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			select {
			case <-ctx.Done():
				return
			default:
			}
			if branch, ok := a.branchAt(ctx, dir); ok {
				mu.Lock()
				out[dir] = branch
				mu.Unlock()
			}
		}(dir)
	}
	wg.Wait()
	return out
}

// cachedPaneLabels fetches workspace and tab labels at most once per label TTL.
// A topology change invalidates the cache, and a label rename is picked up when
// the TTL expires.
func (a *Adapter) cachedPaneLabels(ctx context.Context, p *pool) (map[string]inventoryLabel, map[string]inventoryLabel, error) {
	const labelsTTL = 30 * time.Second
	a.labelsMu.Lock()
	if a.labelsValid && time.Since(a.labelsAt) < labelsTTL {
		ws, tabs := a.workspaces, a.tabs
		a.labelsMu.Unlock()
		return ws, tabs, nil
	}
	a.labelsMu.Unlock()
	ws, tabs, err := paneLabels(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	a.labelsMu.Lock()
	a.workspaces, a.tabs, a.labelsAt, a.labelsValid = ws, tabs, time.Now(), true
	a.labelsMu.Unlock()
	return ws, tabs, nil
}

func (a *Adapter) invalidateLabels() {
	a.labelsMu.Lock()
	a.labelsValid = false
	a.labelsMu.Unlock()
	// Topology or lost-stream recovery can reshape a tab; the next layout or
	// screen read must ask the runtime again.
	a.invalidateLayoutCache()
	a.invalidateScreenCache()
}

// resetStreamCaches drops everything derived from the dead events.subscribe
// stream before the next List rebuilds it: pane screens and layouts, session
// file resolutions and parsed conversation caches, remote mirrors and metadata.
// Otherwise a re-subscribed stream could keep painting the old screen or
// conversation until its TTL ran out.
func (a *Adapter) resetStreamCaches() {
	a.invalidateLabels()
	a.mu.Lock()
	a.files = map[string]string{}
	a.sources = map[string]string{}
	a.sessionRefs = map[string]core.SessionRef{}
	a.history = [history.Pi + 1]*history.Adapter{}
	a.mu.Unlock()
	a.fileCheckMu.Lock()
	a.fileChecked = map[string]time.Time{}
	a.fileCheckMu.Unlock()
	a.metaMu.Lock()
	a.metaCache = nil
	a.metaMu.Unlock()
	a.mirrorMu.Lock()
	a.mirrors = nil
	a.mirrorMu.Unlock()
	history.ForgetSessionFileResolution()
}

// statusOf maps Herdr's strict AgentStatus vocabulary. `clear` is the OSC
// 7501 removal signal and therefore returns the pane to idle; `error` has no
// matching core bucket and remains unknown rather than being called done.
func statusOf(s string) core.Status {
	switch s {
	case "working":
		return core.StatusWorking
	case "blocked":
		return core.StatusBlocked
	case "done":
		return core.StatusDone
	case "idle", "clear":
		return core.StatusIdle
	}
	return core.StatusUnknown
}

func sessionReference(ref sessionRef) *core.SessionRef {
	if ref.Value == "" {
		return nil
	}
	return &core.SessionRef{Source: ref.Source, Agent: ref.Agent, Kind: ref.Kind, Value: ref.Value}
}

func (a *Adapter) emitNotice(n core.Notice) {
	a.watchMu.RLock()
	emit := a.watchEmit
	a.watchMu.RUnlock()
	if emit != nil {
		n.Source = a.cfg.SourceID
		emit(n)
	}
}

func (a *Adapter) handleOSC7501(paneID string, report OSC7501Report) {
	a.mu.Lock()
	supported := a.agentPanes[paneID]
	a.mu.Unlock()
	a.watchMu.RLock()
	authoritative := a.watchActive
	a.watchMu.RUnlock()
	if !supported || report.ID != "" || authoritative {
		return
	}
	status := statusOf(report.State)
	if report.State == "error" {
		status = core.StatusUnknown
	}
	a.emitNotice(core.Notice{Session: paneID, Status: status, Message: report.Msg})
}

// Transcript implements adapter.Adapter: the pane's screen, as one event that
// says it is the screen rather than the conversation.
//
// A pane is a screen, not a log: there is no message history to read from it.
// The agent's own session file, when herdr names one, is where a real
// transcript would come from, and that is what a later adapter reads; until
// then the honest answer is "this is what the terminal shows".
func (a *Adapter) Transcript(ctx context.Context, paneID string, limit int) ([]core.Event, error) {
	if reader, path := a.historyReader(ctx, paneID); reader != nil {
		if events, err := reader.Transcript(ctx, path, 0); err == nil && len(events) > 0 {
			return events, nil
		}
	}
	return a.screenTranscript(ctx, paneID)
}

func (a *Adapter) screenTranscript(ctx context.Context, paneID string) ([]core.Event, error) {
	return a.screenTranscriptWith(ctx, paneID, false)
}

func (a *Adapter) screenTranscriptWith(ctx context.Context, paneID string, fresh bool) ([]core.Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var text string
	var truncated bool
	var err error
	if fresh {
		text, truncated, err = a.readPaneFresh(ctx, paneID)
	} else {
		text, truncated, err = a.readPane(ctx, paneID)
	}
	if err != nil {
		return nil, err
	}
	text = conversationRegion(text)
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	return []core.Event{{
		ID:   "pane-" + paneID,
		Kind: core.EventScreen,
		Role: core.RoleSystem,
		Text: text,
		At:   time.Now(),
		// The runtime says whether it cut the scrollback; the window says so
		// rather than pretending the screen is the whole conversation.
		Truncated: truncated,
	}}, nil
}

func (a *Adapter) historyReader(ctx context.Context, paneID string) (*history.Adapter, string) {
	if !a.localFilesystem() && a.cfg.FetchFile == nil && a.cfg.FetchFileMeta == nil {
		return nil, ""
	}
	a.mu.Lock()
	path, source := a.files[paneID], a.sources[paneID]
	a.mu.Unlock()
	// The first transcript request can precede the session list.
	if path == "" || source == "" {
		a.refreshTranscriptFile(ctx, paneID)
		a.mu.Lock()
		path, source = a.files[paneID], a.sources[paneID]
		a.mu.Unlock()
	}
	kind, ok := history.AgentKind(source)
	if path == "" || !ok {
		return nil, ""
	}
	if !a.localFilesystem() {
		local, err := a.mirrorSessionFile(ctx, path)
		if err != nil {
			return nil, ""
		}
		path = local
	}
	a.mu.Lock()
	reader := a.history[kind]
	if reader == nil {
		reader = history.New(history.Config{Kind: kind, SourceID: a.cfg.SourceID})
		a.history[kind] = reader
	}
	a.mu.Unlock()
	return reader, path
}

// refreshTranscriptFile looks one pane up and records the session file its
// runtime names, if any.
func (a *Adapter) refreshTranscriptFile(ctx context.Context, paneID string) {
	local := a.localFilesystem()
	if !local && a.cfg.FetchFile == nil && a.cfg.FetchFileMeta == nil {
		return
	}
	const fileCheckTTL = 30 * time.Second
	a.fileCheckMu.Lock()
	if at := a.fileChecked[paneID]; !at.IsZero() && time.Since(at) < fileCheckTTL {
		a.fileCheckMu.Unlock()
		return
	}
	if a.fileChecked == nil {
		a.fileChecked = map[string]time.Time{}
	}
	a.fileChecked[paneID] = time.Now()
	a.fileCheckMu.Unlock()
	p, err := a.rpc()
	if err != nil {
		return
	}
	panes, err := listPanes(ctx, p)
	if err != nil {
		return
	}
	files, sources := map[string]string{}, map[string]string{}
	refs := map[string]core.SessionRef{}
	agentCwds := map[string]int{}
	if local {
		for _, e := range panes {
			if e.PaneID == "" || e.AgentSession.Value != "" {
				continue
			}
			if agent := firstNonEmpty(e.AgentSession.Agent, e.Agent); agent != "" {
				agentCwds[strings.ToLower(agent)+"|"+firstNonEmpty(e.Foreground, e.Cwd)]++
			}
		}
	}
	for _, e := range panes {
		if e.PaneID == "" {
			continue
		}
		if ref := sessionReference(e.AgentSession); ref != nil {
			refs[e.PaneID] = *ref
		}
		path := ""
		if e.AgentSession.Kind == "path" && e.AgentSession.Value != "" {
			path = e.AgentSession.Value
		} else if local {
			if kind, ok := history.AgentKind(firstNonEmpty(e.AgentSession.Agent, e.Agent)); ok {
				agent := firstNonEmpty(e.AgentSession.Agent, e.Agent)
				key := strings.ToLower(agent) + "|" + firstNonEmpty(e.Foreground, e.Cwd)
				if e.AgentSession.Value != "" || agentCwds[key] <= 1 {
					path = history.ResolveSessionFile(kind, sessionReference(e.AgentSession), firstNonEmpty(e.Foreground, e.Cwd))
				}
			}
		}
		if path == "" {
			continue
		}
		files[e.PaneID] = path
		sources[e.PaneID] = firstNonEmpty(e.AgentSession.Source, e.AgentSession.Agent, e.Agent)
	}
	a.mu.Lock()
	oldRefs := a.sessionRefs
	a.files, a.sources, a.sessionRefs = files, sources, refs
	a.mu.Unlock()
	for id, ref := range refs {
		if old, ok := oldRefs[id]; !ok || old != ref {
			changed := ref
			a.emitNotice(core.Notice{Session: id, AgentSession: &changed})
		}
	}
	for id, old := range oldRefs {
		if _, ok := refs[id]; !ok && old.Value != "" {
			cleared := core.SessionRef{}
			a.emitNotice(core.Notice{Session: id, AgentSession: &cleared})
		}
	}
}

// ForgetSessionFile implements adapter.SessionFileRefresher.
func (a *Adapter) ForgetSessionFile(paneID string) { a.forgetSessionFile(paneID) }

// forgetSessionFile makes the next transcript read resolve a pane's session
// file again. It runs when a status or session event may have replaced the
// conversation (/new, /clear, /resume) and when the terminal hands control back
// to the conversation view.
func (a *Adapter) forgetSessionFile(paneID string) {
	if paneID == "" {
		return
	}
	a.mu.Lock()
	delete(a.files, paneID)
	delete(a.sources, paneID)
	a.mu.Unlock()
	a.fileCheckMu.Lock()
	delete(a.fileChecked, paneID)
	a.fileCheckMu.Unlock()
	history.ForgetSessionFileResolution()
	a.forgetScreen(paneID)
}

// TranscriptPage gives panes with a runtime-reported Agent session the same
// cursor-based history path as a standalone history source. A terminal screen
// has no earlier messages, so it deliberately returns one non-paginated page.
func (a *Adapter) TranscriptPage(ctx context.Context, paneID, before string, limit int) (adapter.TranscriptPage, error) {
	if reader, path := a.historyReader(ctx, paneID); reader != nil {
		page, err := reader.TranscriptPage(ctx, path, before, limit)
		var missing *adapter.NoSession
		if !errors.As(err, &missing) {
			return page, err
		}
	}
	// The window's explicit loads (send completion, turn end, periodic
	// reconcile) ask for a fresh screen; its own revisit cache decides when a
	// switch can skip the read altogether.
	events, err := a.screenTranscriptWith(ctx, paneID, true)
	return adapter.TranscriptPage{Events: events}, err
}

func (a *Adapter) readPane(ctx context.Context, paneID string) (string, bool, error) {
	if screen, ok := a.cachedScreenFor(paneID, false); ok {
		return screen.Text, screen.Truncated, nil
	}
	return a.readPaneFresh(ctx, paneID)
}

func (a *Adapter) readPaneFresh(ctx context.Context, paneID string) (string, bool, error) {
	screen, err := a.readSnapshot(ctx, paneID, false)
	if err == nil {
		a.rememberScreen(paneID, false, screen)
	}
	return screen.Text, screen.Truncated, err
}

// Send implements adapter.Sender: type the text into the pane, then press
// Enter, through the runtime's own prompt call so a half-typed line is never
// left behind.
func (a *Adapter) Send(ctx context.Context, req core.SendRequest) error {
	p, err := a.rpc()
	if err != nil {
		return err
	}
	// `agent.prompt` is addressed at `target` and carries `text`: the live
	// runtime refuses `pane_id` here with "missing field `target`".
	atts, err := adapter.StageAttachments(ctx, req.Attachments, a.cfg.Upload)
	if err != nil {
		return err
	}
	params := map[string]any{"target": req.Session, "text": adapter.AttachmentText(req.Text, atts)}
	// Never turn a prompt failure (including a lost reply) into key injection.
	return p.call(ctx, "agent.prompt", params, nil)
}

// sendKeys types text and named keys into a pane, in one call.
//
// `pane.send_input` takes both: `text` is the line, `keys` are the named keys to
// press after it. That matters because the alternative — `agent.send_keys` —
// addresses an *agent*, and a pane running a plain shell has none: the live
// runtime answers `agent_not_found` for it. Typing a line and its Enter is
// exactly what a shell pane needs, so one call covers both kinds of pane.
func (a *Adapter) sendKeys(ctx context.Context, paneID, text string, keys ...string) error {
	p, err := a.rpc()
	if err != nil {
		return err
	}
	params := map[string]any{"pane_id": paneID}
	if text != "" {
		params["text"] = text
	}
	if len(keys) > 0 {
		params["keys"] = keys
	}
	if len(params) == 1 {
		return nil // nothing to send
	}
	return p.call(ctx, "pane.send_input", params, nil)
}

// Interrupt implements adapter.Interrupter: the key the agent itself listens
// for, sent to the pane that runs it.
//
// Escape is the interrupt key of the agents herdr runs (pi, Claude Code,
// Codex): Ctrl+C clears the input or exits in some of them instead of
// aborting the turn, so the button looked dead while the agent kept working.
func (a *Adapter) Interrupt(ctx context.Context, paneID string) error {
	return a.sendKeys(ctx, paneID, "", "esc")
}

// lastPathPart is the last element of a path, for naming a pane by where it is.
func lastPathPart(p string) string {
	p = strings.TrimRight(strings.TrimSpace(p), "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 && i+1 < len(p) {
		return p[i+1:]
	}
	return p
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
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

// socketExists reports whether the socket is there, for the settings screen's
// hint when it is not.
func socketExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
