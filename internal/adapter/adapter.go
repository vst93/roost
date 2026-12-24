// Package adapter defines the contract every connection implements, and the
// errors that tell a caller what went wrong.
//
// An adapter is one configured source talking to one runtime. It is the only
// layer that knows a runtime's protocol: the app and the hub above it see
// sessions, events and asks, never HTTP paths or JSON-RPC method names.
//
// The write surface is split into optional interfaces, so a read-only adapter
// is not forced to grow methods that can only return "unsupported", and a
// caller asks for what it needs instead of guessing from a capability set.
package adapter

import (
	"context"
	"errors"
	"fmt"

	"github.com/vst93/roost/internal/core"
)

// Adapter is the read surface every connection has.
type Adapter interface {
	// Caps reports what this connection can do, after it has connected.
	Caps() core.Cap
	// List returns the sessions the source knows about.
	List(ctx context.Context) ([]core.Session, error)
	// Transcript returns a session's events. limit <= 0 means "as many as the
	// source will give in one page".
	Transcript(ctx context.Context, sessionID string, limit int) ([]core.Event, error)
	// Close releases the connection. It is safe to call twice.
	Close() error
}

// TranscriptPage holds one page of transcript events ordered oldest-first.
// HasMore is true when older events exist before Cursor.
type TranscriptPage struct {
	Events  []core.Event
	HasMore bool
	Cursor  string
	// TokenUsage is the whole transcript's cumulative accounting when the
	// source can sum it beyond the returned page.
	TokenUsage *core.TokenUsage
}

// TranscriptPager is an optional interface for adapters that support loading
// older transcript pages before a cursor (used when scrolling to the top).
type TranscriptPager interface {
	TranscriptPage(ctx context.Context, sessionID, before string, limit int) (TranscriptPage, error)
}

// Sender can take a reply.
type Sender interface {
	Send(ctx context.Context, req core.SendRequest) error
}

// Watcher pushes changes instead of being polled.
type Watcher interface {
	// Watch calls emit for every notice until ctx is done or the connection
	// fails. It returns the failure, which the caller shows verbatim.
	Watch(ctx context.Context, emit func(core.Notice)) error
}

// Interrupter stops the turn a session is running.
type Interrupter interface {
	Interrupt(ctx context.Context, sessionID string) error
}

// Approver answers what an agent is blocked on.
type Approver interface {
	// Pending lists the unanswered requests, oldest first.
	Pending() []core.Ask
	// Answer answers one: a choice's value for an approval, a question id to
	// text map for a clarify, or the single value for a secret.
	Answer(ctx context.Context, key core.AskKey, choice string, answers map[string]string, secret string) error
}

// Searcher finds text in a source's transcripts.
type Searcher interface {
	Search(ctx context.Context, query string, limit int) ([]core.SearchHit, error)
}

// Expander fetches the whole body of a truncated tool result.
type Expander interface {
	Expand(ctx context.Context, sessionID, eventID string) (string, error)
}

// CommandLister returns the slash commands a session's runtime advertises.
// It is optional: an adapter without it still gets the curated catalog the
// app knows for its agent.
type CommandLister interface {
	Commands(ctx context.Context, session core.Session) ([]core.Command, error)
}

// ModelManager lists the models a runtime offers for a session and switches
// the session to another one without starting a new conversation. A runtime
// that only changes models through a slash command implements neither and the
// app offers the command instead.
type ModelManager interface {
	Models(ctx context.Context, session core.Session) ([]core.ModelOption, error)
	SetModel(ctx context.Context, session core.Session, modelID string) error
}

// ModelSessionSupport narrows ModelManager to the sessions an adapter can
// manage: a herdr connection can manage the agent families whose catalog and
// mid-session command it knows, while another pane on the same connection may
// have no switchable catalog.
type ModelSessionSupport interface {
	SupportsModels(session core.Session) bool
}

// EffortManager lists the reasoning depths a runtime accepts for a session and
// switches the session to one without starting a new conversation. A runtime
// that only changes depth through a slash command implements neither and the
// app offers that command instead.
type EffortManager interface {
	Efforts(ctx context.Context, session core.Session) ([]core.EffortOption, error)
	SetEffort(ctx context.Context, session core.Session, effortID string) error
}

// EffortSessionSupport narrows EffortManager to the sessions an adapter can
// manage, for the same reason ModelSessionSupport narrows ModelManager.
type EffortSessionSupport interface {
	SupportsEfforts(session core.Session) bool
}

// NoSession means the id is not there: a pane that closed, a rollout that
// never existed, an upstream 404. Callers answer 404, not 502, because
// nothing is broken.
type NoSession struct {
	ID  string
	Err error
}

func (e *NoSession) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("no session %q: %v", e.ID, e.Err)
	}
	return fmt.Sprintf("no session %q", e.ID)
}

func (e *NoSession) Unwrap() error { return e.Err }

// NoAsk means the request id is not pending: answered already, timed out, or
// never existed.
var NoAsk = errors.New("no pending request")

// Unavailable means the runtime is not reachable, or refused us. The message is
// what the person reads, so it names the address and says how to start the
// service rather than "connection failed".
type Unavailable struct {
	Addr string
	Err  error
}

func (e *Unavailable) Error() string {
	if e.Addr == "" {
		return e.Err.Error()
	}
	return fmt.Sprintf("%s: %v", e.Addr, e.Err)
}

func (e *Unavailable) Unwrap() error { return e.Err }

// Unsupported means the adapter cannot do what was asked. It is a fact about
// the connection, not a failure of the runtime.
type Unsupported struct{ What string }

func (e *Unsupported) Error() string { return "unsupported: " + e.What }

// IsUnsupported reports whether err is an Unsupported.
func IsUnsupported(err error) bool {
	var u *Unsupported
	return errors.As(err, &u)
}

// IsNoSession reports whether err is a NoSession.
func IsNoSession(err error) bool {
	var n *NoSession
	return errors.As(err, &n)
}

// Screen is a read-only terminal snapshot, never conversation history. Target
// is the exact pane ID / terminal address echoed by the runtime. Workspace is
// populated only when the runtime exposes one; it must not be guessed from text.
type Screen struct {
	Target    string
	Workspace string
	Tab       string
	Text      string
	ANSI      string // Styled rows, when the runtime provides them.
	Truncated bool
}

// ScreenReader is optional even when CapTerminal is present. It must neither
// focus the target nor create a terminal, and must not fall back to history.
type ScreenReader interface {
	ReadScreen(ctx context.Context, sessionID string) (Screen, error)
}

// SessionFileRefresher is optionally implemented by a runtime-backed
// transcript source. Dropping a pane's cached session-file resolution makes
// the next transcript read discover a conversation replaced by /new or /clear
// inside the runtime's own terminal.
type SessionFileRefresher interface {
	ForgetSessionFile(sessionID string)
}

// ScreenFreshReader is optionally implemented by a screen reader that keeps a
// brief revisit cache. The terminal view asks for a fresh read so a snapshot
// fallback sees the echo of just-typed input; a revisit cache must not hide it.
type ScreenFreshReader interface {
	ReadScreenFresh(ctx context.Context, sessionID string) (Screen, error)
}

// SessionRenamer sets the runtime's own name for one session — a herdr pane
// label or a Hermes conversation title. An empty title clears the manual name
// and lets the runtime fall back to its own. The name lives in the service, so
// every client sees it; roost keeps no local override. History sources do not
// implement it: a saved conversation cannot be renamed.
type SessionRenamer interface {
	RenameSession(ctx context.Context, session core.Session, title string) error
}

// TerminalInput submits one explicit line to the addressed terminal.
type TerminalInput interface {
	SendTerminalInput(ctx context.Context, session core.Session, text string) error
}

// TerminalKeys addresses a pane using the runtime's own keyboard API.
type TerminalKeys interface {
	SendTerminalKeys(ctx context.Context, session core.Session, text string, keys ...string) error
}

// TerminalByteSender forwards the terminal emulator's encoded input bytes.
// This preserves mouse, touch, modifier and application-key sequences that
// cannot be represented by the line-oriented key API.
type TerminalByteSender interface {
	SendTerminalBytes(ctx context.Context, session core.Session, data []byte) error
}

// PointerKind is what a pointer did in a terminal grid.
type PointerKind int

// Pointer kinds.
const (
	PointerDown PointerKind = iota
	PointerUp
	PointerDrag
	PointerMove
	PointerScrollUp
	PointerScrollDown
	PointerScrollLeft
	PointerScrollRight
)

// PointerButton is the button a pointer event is about.
type PointerButton int

// Pointer buttons.
const (
	PointerLeft PointerButton = iota
	PointerRight
	PointerMiddle
)

// PointerEvent is one pointer report for a terminal grid, in cells.
//
// It is structured rather than encoded because the pane's terminal lives on the
// runtime, not here: only the runtime knows whether the program asked for the
// mouse. A client that encoded the report itself would either paste escape
// bytes into a shell prompt or swallow a click a full-screen program needed.
// The runtime encodes it for the mode the program asked for and drops it when
// the program asked for none.
type PointerEvent struct {
	Kind   PointerKind
	Button PointerButton
	Column int
	Row    int
	// Modifiers is the runtime's own modifier bits.
	Modifiers int
	// Lines is how many rows a wheel notch scrolls; 1 when unknown.
	Lines int
}

// TerminalPointer takes pointer reports for an existing terminal. A connection
// that implements it lets the native terminal forward clicks, drags and wheel
// notches the way a runtime's own client does, rather than depending on a
// screen snapshot that never carries the program's mouse modes.
type TerminalPointer interface {
	SendTerminalPointer(ctx context.Context, session core.Session, ev PointerEvent) error
}

// TerminalOutputSink receives ANSI frames from a native terminal control
// stream. The callback is invoked from the transport goroutine and must be
// safe to call without the UI thread.
type TerminalOutputSink interface {
	SetTerminalOutput(session core.Session, onFrame func([]byte), onClose func(error))
}

// TerminalMouseReporter receives whether the pane's program takes the mouse.
//
// It is separate from TerminalOutputSink because the answer comes from the
// runtime, which owns the pane's terminal: a client that reads only rendered
// rows never sees the program's mouse modes in its output. A native terminal
// that knows the answer encodes clicks as reports instead of selections, which
// is what makes a full-screen program's mouse usable.
type TerminalMouseReporter interface {
	SetTerminalMouse(session core.Session, onMouse func(bool))
}

// TerminalClipboardReporter receives OSC 52 clipboard writes the runtime
// forwarded from the controlled pane's program. It is separate from the frame
// sink because a copy is a side effect of the pane's PTY, not a rendered row:
// herdr sends it as its own server message on the control stream.
type TerminalClipboardReporter interface {
	SetTerminalClipboard(session core.Session, onCopy func(string))
}

// TerminalForeground names the program a pane's foreground process group runs.
//
// A pane that is itself a terminal multiplexer (a nested herdr) selects text in
// its own emulator and copies it through OSC 52. The runtime routes that write
// to its foreground client only, and a terminal client attached through the
// control stream is never that client, so the copy never reaches it. Knowing
// the program lets such a client read the same range back for itself.
type TerminalForeground interface {
	ForegroundProgram(ctx context.Context, session core.Session) (string, error)
}

// TerminalSelectionReader reads the text of a range of a pane's terminal. Rows
// and columns are viewport cells, which is what a client drawing the pane knows;
// the adapter maps them onto whatever its runtime counts from.
type TerminalSelectionReader interface {
	ReadTerminalSelection(ctx context.Context, session core.Session, anchorRow, anchorCol, cursorRow, cursorCol int) (string, error)
}

// TerminalResizer updates the size of an existing remote terminal. Release is
// called when the native view closes so the runtime can release its control stream.
type TerminalResizer interface {
	ResizeTerminal(ctx context.Context, session core.Session, cols, rows, cellWidth, cellHeight int) error
	ReleaseTerminal(session core.Session)
}

// ReorderRequest is one drag the runtime should carry out.
type ReorderRequest struct {
	// Session is the row being moved.
	Session core.Session
	// Before is the session the moved one should come before, or "" to put it
	// last within the scope.
	Before string
	// WithinWorkspace keeps the move to the tabs of Session's own workspace,
	// which is the only order a list grouped by workspace can change.
	WithinWorkspace bool
}

// Reorderer moves a session to another place in the order its runtime keeps.
//
// The order is the runtime's, not this window's: a pane's position in herdr is a
// property of herdr's workspace, and a client that kept its own copy would show
// one arrangement while the terminal showed another. So the window asks the runtime
// to move the thing, and re-reads.
type Reorderer interface {
	Reorder(ctx context.Context, req ReorderRequest) error
}

// SavedSession identifies an installed agent's on-disk conversation.
type SavedSession struct {
	Kind core.SourceKind
	ID   string
	Path string
	Cwd  string
}

// SavedSessionReader resolves native resume metadata for a listed history row.
type SavedSessionReader interface {
	SavedSession(context.Context, string) (SavedSession, error)
}

// ResumedPane is where a resumed conversation now lives: the pane the runtime
// opened or focused for it. The window selects this pane, so "continue this
// conversation" ends on the conversation rather than on the history row it
// started from.
type ResumedPane struct {
	PaneID     string
	Workspace  string
	Tab        string
	TerminalID string
}

// Empty reports whether the runtime did not say where the conversation went.
func (p ResumedPane) Empty() bool { return p.PaneID == "" }

// SavedSessionOpener focuses an existing local session, or asks the runtime to
// launch the agent's native resume command, and reports the pane it ended on.
type SavedSessionOpener interface {
	OpenSavedSession(context.Context, SavedSession) (ResumedPane, error)
}
