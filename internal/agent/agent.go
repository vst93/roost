// Package agent defines the adapter contract: capabilities plus the read
// surface (List / Transcript / Search) and the write surface (Send).
//
// Interrupt and Approve are optional interfaces (Interrupter, Approver) rather
// than methods on Adapter: a read-only adapter must not be forced to grow a
// method that can only return "unsupported", and a hub can answer 501 for the
// one capability its backend lacks. Kill/Rename have no adapter yet.
package agent

import (
	"context"
	"time"

	"errors"

	"github.com/vst93/roost/internal/proto"
)

// Cap is a bit set of adapter capabilities. The zero value means "can do
// nothing". CapWatch means subscribe (event stream), not poll.
type Cap uint32

const (
	CapList Cap = 1 << iota
	CapRead
	CapWatch
	CapSend
	CapInterrupt
	CapKill
	CapApprove
	CapResume
	CapNew
	CapTerminal
	CapModel
	CapPermission
	CapAttach
	CapUsage
	CapRename
	CapArchive
	CapSearch
	// CapExpand says the adapter's own read cuts long tool bodies and returns
	// them whole when Cursor.Expand is set (M11-C3). It is a fact about
	// truncation, not about the wire: the hub always forwards expand=1, but a
	// client over an adapter without this bit would be offering a switch that
	// can only re-read the same trimmed text (M60-B9).
	CapExpand
	// CapKeys says this adapter's terminal takes keystrokes (the write half
	// of "the terminal is still there", docs/POSITIONING.md §1 option A).
	// It is its own bit rather than part of CapTerminal: reading a screen and
	// typing into one are different questions, and an adapter that can do the
	// first cannot be assumed to do the second.
	CapKeys
)

// String renders a capability set as a compact list, for diagnostics.
func (c Cap) String() string {
	names := []struct {
		bit  Cap
		name string
	}{
		{CapList, "list"}, {CapRead, "read"}, {CapWatch, "watch"},
		{CapSend, "send"}, {CapInterrupt, "interrupt"}, {CapKill, "kill"},
		{CapApprove, "approve"}, {CapResume, "resume"}, {CapNew, "new"},
		{CapTerminal, "terminal"}, {CapModel, "model"}, {CapPermission, "permission"},
		{CapAttach, "attach"}, {CapUsage, "usage"}, {CapRename, "rename"},
		{CapArchive, "archive"}, {CapSearch, "search"}, {CapExpand, "expand"},
		{CapKeys, "keys"},
	}
	out := ""
	for _, n := range names {
		if c&n.bit == 0 {
			continue
		}
		if out != "" {
			out += ","
		}
		out += n.name
	}
	if out == "" {
		return "none"
	}
	return out
}

// ErrNoRequest marks an approval/clarify id that is not pending: answered
// already, timed out, or never existed. The hub maps it to 404 so a client can
// tell "you typed the wrong id" from "the agent failed".
var ErrNoRequest = errors.New("no pending request")

// NoBody is "this session is listed, but there is nothing to read": the record
// that named it exists, the conversation body it should point at does not. It
// is a fact about the agent's files, not a failure of the thing behind the hub,
// so the hub answers 404 not_found rather than 502 upstream_error (M92-S9).
//
// It is a type rather than a sentinel because the sentence is the value: only
// the adapter knows which files it checked (Claude Code's history.jsonl vs
// transcripts/), and that sentence is what a person needs to see verbatim. The
// hub therefore forwards Msg unchanged, with no status prefix added.
type NoBody struct {
	// Msg is what the person reads: it names the session and the files, and it
	// says why the listing and the body can disagree.
	Msg string
}

func (e *NoBody) Error() string { return e.Msg }

// NoSession is "there is no session with that id": a pane that is gone from the
// agent list, a rollout file that never existed, a gateway 404. The hub answers
// 404, not 502 — nothing is broken, the id is just not there (M93-S10).
//
// It is a type rather than a phrase because only the adapter knows what it
// searched (a pane list, a glob, a session table) and the sentence has to name
// it. Before M93 the hub recognised this case by looking for the substring
// "unknown session", so an adapter that reworded its message silently turned a
// 404 into a 502; a type cannot drift.
type NoSession struct {
	// Msg is what the person reads, verbatim: it names the id and what was
	// searched for it.
	Msg string
	// Err is the cause the adapter was answering, when there was one (an
	// upstream HTTP 404, an RPC error). It stays reachable through errors.Is
	// and errors.As.
	Err error
}

func (e *NoSession) Error() string { return e.Msg }

func (e *NoSession) Unwrap() error { return e.Err }

// Interrupter stops the turn a session is running. CapInterrupt advertises it;
// it is a separate interface so read-only adapters are not forced to grow a
// method that can only return "unsupported".
type Interrupter interface {
	Interrupt(ctx context.Context, sessionID string) error
}

// InterruptReport is the adapter's own account of a stop it just performed: the
// key it pressed and what it saw happen. It is not a summary roost invents —
// herdr-core's `terminal.interrupt` answers exactly these two words, and a client
// that drops them leaves a person with "ok" and no idea which key was sent or
// whether the program actually went away (docs/M188-C7.md §2.5).
type InterruptReport struct {
	Key     string `json:"key,omitempty"`
	Outcome string `json:"outcome,omitempty"`
}

// InterruptReporter is the optional half: an adapter whose stop verb reports what
// it observed. Hermes' interrupt is a plain request with no observation, so it
// keeps implementing only Interrupter; a caller that wants the detail asks for
// this interface and falls back when it is not there.
type InterruptReporter interface {
	InterruptWithReport(ctx context.Context, sessionID string) (InterruptReport, error)
}

// Approver is the human-in-the-loop surface: list what the agent is blocked on,
// then answer it. Approve and Answer are deliberately *not* merged: an approval
// takes one of the service choices, a clarify takes {question id: text}.
//
// Nothing here answers on the user behalf — an adapter declines when no answer
// arrives (docs/PRINCIPLES.md rule 4).
type Approver interface {
	// Pending returns the unanswered requests, oldest first. Ids are the ones
	// Approve/Answer accept.
	Pending() []proto.Approval
	// Approve answers an approval request with one of its choices
	// (once / session / always / deny).
	Approve(requestID, choice string) error
	// Answer answers a clarify request with {question id: answer}.
	Answer(requestID string, answers map[string]string) error
}

// Replier is the third human-in-the-loop answer, next to Approver's choice and
// question map: a request whose answer is one string. Hermes' `sudo` and
// `secret` prompts are the ones that exist (`tui_gateway/server.py` `_ask`
// reads {"value": …}); they are not approvals (there is nothing to choose) and
// not clarifies (there is no per-question id).
//
// It is a separate interface, not a fourth method on Approver, for the same
// reason Interrupter is: an adapter that only knows choices must not grow a
// method it cannot honour. The hub lists it as an optional backend capability.
type Replier interface {
	// Reply answers a pending request with the one string it asked for. An empty
	// value means "skip" on the wire, so callers must send real text.
	Reply(requestID, value string) error
}

// RuntimeNamer is an optional interface: an adapter that belongs to a family
// served by more than one runtime says which runtime it is (M152-C4).
//
// herdr is the family: `herdr` is the TUI's newline-delimited JSON-RPC socket,
// `herdr-core` is the `hc` OpenRPC core, and the two are separate programs with
// separate state. A hub can serve both at once, so a client that lists its
// agents has to be able to say which one a session goes through — the names
// differ by a suffix, the channels do not.
//
// An adapter that is the only runtime of its family (hermes, codex, claude)
// leaves this unimplemented; a client then shows no runtime word rather than an
// invented one (docs/PRINCIPLES.md rule 9).
//
// The word is a protocol-level fact, not a label: "tui" and "core" are how the
// two runtimes are named everywhere in roost's docs, so a client can print it
// and a person can match it against what they started.
type RuntimeNamer interface {
	// Runtime is "tui" or "core" today: lower case, one word, no address
	// (documents/state belong in the channel, not here).
	Runtime() string
}

// Screen is the pane as a terminal, which is a different question from "what
// did this agent say" (Transcript). The experience axis' fourth item — "the
// terminal is still there" — is answered by this read and nothing else.
//
// It exists because a transcript is not the terminal. Transcript is roost's
// rendering of a conversation: folded tool rows, a role per line, a message
// boundary that a log file records. The terminal is what the program painted,
// borders and colours and a full-screen TUI included. A person who wants to
// look at what the agent's own interface is showing — a picker, a diff view, a
// prompt waiting for a keystroke — cannot get it from a transcript, and asking
// for it with the transcript's read would return a differently-shaped answer.
//
// What it does *not* do is type: this is a read, the same `agent.read` /
// `terminal.read` the fallback scrape already uses (docs/POSITIONING.md §1,
// the terminal switch is option A). roost adds no keystroke path here — D0
// rule 6 keeps the user's live pane theirs, and Send's workspace gate stays the
// only way text reaches a pane.
//
// An adapter whose runtime has no terminal to read leaves this unimplemented
// and omits CapTerminal; the hub then answers 501 rather than an empty screen
// that would read as "the program printed nothing".
type Screen interface {
	// Screen returns the pane's recent text as the terminal drew it. `lines`
	// bounds how far back the read goes; 0 means the adapter's own default.
	Screen(ctx context.Context, sessionID string, lines int) (ScreenText, error)
}

// ScreenText is one terminal read: the text, and the facts about how it was
// produced that a terminal read has and a transcript does not.
//
// Every field is the runtime's own answer, forwarded rather than inferred
// (docs/PRINCIPLES.md rule 9). A zero value is honest: Text empty means the
// program has painted nothing, not that the read failed.
type ScreenText struct {
	// Text is the terminal's text. Lines are separated by "\n"; trailing
	// blank lines are trimmed by the adapter, not by a client (a client that
	// trimmed would be editing what the program drew).
	Text string `json:"text"`
	// Lines is how far back the adapter actually read, for the caption above
	// the view. 0 when the adapter has no such answer to give.
	Lines int `json:"lines,omitempty"`
	// How is the runtime's word for how the text was produced — herdr-core
	// answers "screen", "history" or "stitched" (docs/M150-C2.md §2.1).
	// Empty for a runtime with no such distinction; a client then shows no
	// provenance line rather than inventing one.
	How string `json:"how,omitempty"`
	// Complete is the runtime's own "nothing was cut off". It is a pointer so
	// "the runtime did not say" is distinguishable from "the runtime said
	// this is partial" — a caption claiming completeness the core never
	// promised is worse than no caption.
	Complete *bool `json:"complete,omitempty"`
	// Why is the runtime's reason a full-screen program could not be scrolled
	// (herdr-core answers "working" / "blocked" / "error").
	Why string `json:"why,omitempty"`
}

// KeySender types into a session's terminal as keystrokes — the write half of
// the experience axis' fourth item ("the terminal is still there",
// docs/POSITIONING.md §1, option A: pane screen read + `send-keys`).
//
// It is separate from Sender on purpose. Send submits a prompt to an agent: one
// turn, and a reply to read back. Keys types into a terminal: a shell prompt, a
// TUI's menu, a y/n question — the cases where the thing on screen is the
// program's own interface and not a conversation. The two carry different
// promises, so they are different capabilities (CapSend / CapKeys) and a client
// offers one or the other by bit, not by guessing from a channel's name.
//
// Every gate that makes Send safe applies here unchanged (docs/PRINCIPLES.md
// rule 6). The pane is the user's live terminal: a mistyped keystroke lands in
// whatever is focused. So the caller must name the one workspace roost may type
// into, the runtime's own answer decides whether the target is inside it, and
// the call is neither retried nor routed through a CLI that would type first
// and check later.
//
// An adapter whose runtime has no terminal accepts no keys and omits CapKeys;
// the hub then answers 501 instead of pretending an empty screen meant the keys
// landed.
type KeySender interface {
	Keys(ctx context.Context, req KeysRequest) (*KeysResult, error)
}

// KeysRequest is one keystroke call: literal text, named key presses, or both.
//
// Text alone types without submitting (the person may still be editing); Keys
// alone presses keys ("enter", "esc", "ctrl+c"); both together is how "type
// this line and press Enter" arrives as a single action — two calls would leave
// a line typed and unsubmitted whenever the second one failed.
type KeysRequest struct {
	SessionID string   `json:"session_id"`
	Text      string   `json:"text,omitempty"`
	Keys      []string `json:"keys,omitempty"`
	// Timeout bounds the call. Zero means the adapter's own default. It is a
	// keystroke deadline, not a model's: typing returns when the runtime has
	// taken the input, there is no turn to wait for.
	Timeout time.Duration `json:"-"`
}

// KeysResult is what the runtime accepted and what the terminal looked like
// afterwards. A keystroke's only observable effect is the next screen, so the
// read-back travels with the answer: a client left to ask again would render
// the frame in between, and the two calls could land either side of a redraw.
type KeysResult struct {
	SessionID string `json:"session_id"`
	// Text and Keys are echoed because the runtime is not required to answer
	// with what it took: an empty echo means roost sent it, not that it landed.
	Text string   `json:"text,omitempty"`
	Keys []string `json:"keys,omitempty"`
	// Screen is the terminal read back after the keys landed. Empty Text with a
	// nil error means the program has painted nothing yet — a fact, not a
	// failed read (ScreenText's own rule).
	Screen ScreenText `json:"screen"`
}

// WatchStarter is an adapter whose push subscription must be started *before* a
// client attaches, so the process can report what the runtime actually accepted
// rather than what roost intended.
//
// It is a separate interface (M186-C5) because the two herdr runtimes need
// exactly this: their subscriptions answer with a count only once the runtime has
// acknowledged, and that count belongs in the `serve` banner. An adapter with a
// lazy feed (Hermes opens its stream on the first SSE client) simply does not
// implement it, and the hub wires its Watcher without starting anything.
type WatchStarter interface {
	StartWatch(ctx context.Context) (int, error)
}

// Cursor is an incremental read position. Zero value means "from the start".
type Cursor struct {
	SinceID int64
	// Expand asks for untruncated tool bodies (M11-C3). Adapters that bound
	// tool text for display return the whole native payload when it is set;
	// it is a read option that rides on the cursor because it shares the call.
	// It never moves the cursor: asking for more text cannot change what the
	// next read has to resume after.
	Expand bool
}

// ListOptions controls session listing.
type ListOptions struct {
	// Limit caps the number of returned sessions; <= 0 means adapter default.
	Limit int
	// IncludeBackground includes sources the adapter considers background
	// noise (for Hermes: cron/subagent). Default listing excludes them.
	IncludeBackground bool
}

// SearchOptions controls full-text search.
type SearchOptions struct {
	Limit int
	// Source keeps only hits whose session source label matches
	// (case-insensitive, e.g. "feishu" or "cli"). Empty means no filtering.
	//
	// The filter is applied by the adapter, not by the backend: the service's
	// search endpoint has no source parameter we can rely on, so an adapter
	// asks for a wider window and cuts it down here. That keeps the contract
	// honest — a filtered call may return fewer than Limit hits — instead of
	// pretending the backend already filtered. An adapter that cannot tell a
	// hit's source must report that rather than silently ignore the field.
	Source string
}

// SendRequest is one headless turn: to an existing session (SessionID set) or
// to a new one (New true). The two are mutually exclusive; adapters must reject
// a request that sets both or neither, and must reject Cwd unless New is set.
type SendRequest struct {
	// SessionID resumes an existing session.
	SessionID string
	// New starts a new session instead of resuming one.
	New bool
	// Cwd is the working directory a new session is created in (New only).
	Cwd string
	// Text is the user turn. Required.
	Text string
	// Source is the session-source label for a new session. Adapters whose
	// backend rejects the label may fall back; they report what they used in
	// SendResult.SessionFrom / the returned events.
	Source string
	// Timeout bounds the remote turn. Zero means adapter default.
	Timeout time.Duration
	// OnEvent, when set, receives each event as it arrives (live streaming).
	// An error from it aborts the turn.
	OnEvent func(proto.SendEvent) error
}

// SendResult is the outcome of one headless turn.
//
// SessionFrom says where SessionID came from ("ws" for a service session, and
// "frame"/"stderr"/"request" for the adapters that drive a child process) — the
// M1-H spec requires the recovery path to be explicit rather than silently
// guessed.
type SendResult struct {
	SessionID   string
	SessionFrom string
	Events      []proto.SendEvent
	Text        string
	ExitCode    int
	Duration    time.Duration
}

// Sender is an optional connection to an existing writable runtime.
// CapSend gates its use; read-only adapters need not expose a Send method.
type Sender interface {
	Send(ctx context.Context, req SendRequest) (*SendResult, error)
}

// Adapter is the read surface. Capabilities() gates optional runtime interfaces.
type Adapter interface {
	// Name is the stable adapter id used on the CLI (--agent <name>).
	Name() string
	// Capabilities reports what the adapter can do right now.
	Capabilities() Cap
	// List returns sessions, newest activity first.
	List(ctx context.Context, opt ListOptions) ([]proto.Session, error)
	// Transcript returns events after cur, plus the cursor to resume from.
	Transcript(ctx context.Context, id string, cur Cursor, limit int) ([]proto.Event, Cursor, error)
	// Search performs full-text search and returns hits, newest first.
	Search(ctx context.Context, query string, opt SearchOptions) ([]proto.SearchHit, error)
}
