package main

import (
	"context"

	"github.com/vst93/roost/internal/proto"
)

// SendRequest is one user turn as the UI asks for it: resume SessionID, or
// start a new session (New) in Cwd. It mirrors the adapter's own request
// (internal/agent.SendRequest) without making the view layer depend on the
// adapter package, so the web build and the tests can implement it too.
type SendRequest struct {
	// SessionID resumes an existing session. Empty with New false is invalid.
	SessionID string
	// New starts a new session instead of resuming one.
	New bool
	// Cwd is where a new session is created (New only).
	Cwd string
	// Text is the user turn.
	Text string
	// OnEvent, when set, receives each event as the turn produces it. It runs on
	// the sending goroutine, so it must hand its work to ui.Post instead of
	// touching a signal.
	OnEvent func(proto.SendEvent) error
}

// SendResult is what one turn ended with.
type SendResult struct {
	// SessionID is the session the turn ran in. For New it is the id the backend
	// created; "" when the adapter could not recover one.
	SessionID string
	// Text is the turn's whole reply as its terminal frame reported it.
	Text string
}

// Source is the data the UI needs: the read surface (Sessions / Transcript) and,
// from M3-H2 on, the write surface (Send). The Asuka view layer talks to this
// and nothing else, so the app can be mounted in a test with a fake (see
// app_test.go), and the desktop build talks to the local service while the web
// build goes through a hub (source_web.go).
//
// Every method blocks (it hits the disk or spawns a process), so callers must
// run them off the main thread and ui.Post the result back (docs/data.md).
type Source interface {
	Sessions(ctx context.Context) ([]proto.Session, error)
	Transcript(ctx context.Context, id string) ([]proto.Event, error)
	Send(ctx context.Context, req SendRequest) (SendResult, error)
}

// Searcher is the optional half of a Source that has a full-text index to ask
// — the client's side of docs/M22-S1.md, where the hub grew /api/v1/search.
//
// It is a separate interface, not a method on Source, for the same reason as
// Approver: an adapter without an index (Codex, Claude) has no search to offer,
// and a hub over one answers 501. A window that drew a search field over those
// would be drawing a control that can only fail, so the field asks whether the
// source implements this before it exists at all.
//
// Search blocks on the network, so the app calls it off the main thread and
// posts the result back (docs/data.md).
type Searcher interface {
	// Search asks the backend's own index for query. limit <= 0 means "the
	// backend's default". An empty result list is a fact (nothing matched); a
	// backend that cannot search returns errUnsupported instead.
	Search(ctx context.Context, query string, limit int) ([]proto.SearchHit, error)
}

// Approver is the optional half of a Source that can show what the agent is
// blocked on and answer it — the client's side of docs/M7-H2.md, where the hub
// grew /api/v1/approvals.
//
// It is a separate interface, not a method on Source, because not every backend
// can do it: the Codex, Claude and herdr adapters have no server→client request
// at all, and a hub over them answers 501. A window that shows the panel for
// those adapters would be showing a control that cannot work, so the panel asks
// whether the source implements this before it draws anything.
//
// Both methods block on the network, so the app calls them off the main thread
// and posts the result back (docs/data.md).
type Approver interface {
	// Approvals lists the requests waiting for a human right now. An empty list
	// is "nothing is blocked", which is a fact; a backend that cannot answer the
	// question returns errUnsupported instead of an empty list.
	Approvals(ctx context.Context) ([]proto.Approval, error)
	// Approve answers one request with one of the choices Approvals listed.
	// Nothing else is ever sent: roost does not pick a choice for the user.
	Approve(ctx context.Context, requestID, choice string) error
}

// Answerer is the half of the approvals panel that types rather than chooses:
// a clarify carries questions with service ids, and the answer is
// {question id: text} (docs/M7-H2.md §3). It is a separate interface, not a
// third method on Approver, for the same reason Searcher is separate from
// Source: a backend can list and choose without being able to carry free text
// to the agent, and the panel asks before it draws a field.
type Answerer interface {
	// Answer answers a pending clarify request. Every question id in
	// Approval.Questions must be present: the service waits for all of them.
	Answer(ctx context.Context, requestID string, answers map[string]string) error
}

// Replier is the third half of the approvals panel (M58-H30): a request whose
// answer is one string rather than a choice or a question map — Hermes' `sudo`
// and `secret` prompts (Approval.WantsValue). It is a separate interface, not a
// fourth method on Approver, for the same reason Answerer is separate: a source
// can list and choose without being able to carry a value back.
//
// The panel gates the field on Approval.WantsValue, not on this interface:
// only a request the adapter marked as value-shaped ever shows one, so a hub
// over an adapter that has no such request never draws a field that would 501.
type Replier interface {
	// Reply answers a pending sudo/secret request with the one string it asked
	// for. An empty value is refused by the hub (it means "skip" on the wire), so
	// the panel never sends blank.
	Reply(ctx context.Context, requestID, value string) error
}

// Interrupter is the optional half of a Source that can stop the turn a session
// is running right now — the client's side of the hub's
// POST /api/v1/sessions/{id}/interrupt (docs/M7-H2.md), which `roostd
// interrupt` has had since then.
//
// It is the one write that makes a running turn stop without saying anything.
// roost needs it because the interesting case is the turn it did not start: the
// user's own terminal or Feishu has the agent busy, and the composer's Cancel
// has no local turn to cancel. The session's process is the agent's, so this
// only ever asks the service to interrupt it — it never signals a pid
// (docs/PRINCIPLES.md rule 6).
//
// A separate interface, like Searcher and Approver: Codex, Claude and herdr
// have no turn to interrupt, and the hub over them answers 501 instead of
// pretending. The window asks whether the source implements this before it
// draws the button.
type Interrupter interface {
	// Interrupt stops the turn sessionID is running. A backend that cannot
	// interrupt returns errUnsupported; roost does not fall back to killing
	// anything.
	Interrupt(ctx context.Context, sessionID string) error
}

// Expander is the optional half of a Source that can re-read one transcript
// with the tool bodies the plain read cut — the hub's `expand=1`, which
// `roostd transcript --expand` has had since M11-C3.
//
// The plain read is bounded on purpose (the Codex, Claude and herdr adapters cut
// a tool result at 4000 runes): a build log can be megabytes, and a sidebar
// reader does not want it. But the window already draws a fold for every tool
// line, and a fold that opens onto a prefix ending in "…" is a lie — this is the
// read that makes the opened body the whole body.
//
// A separate interface, like Searcher and Interrupter: a source whose adapter
// never truncates (the direct Hermes channel) leaves it out, and the window
// shows no switch over it.
type Expander interface {
	// TranscriptExpanded is Transcript with the adapter's own truncation lifted.
	// It is the same read otherwise: same ids, same order, same cursor.
	TranscriptExpanded(ctx context.Context, id string) ([]proto.Event, error)
}
