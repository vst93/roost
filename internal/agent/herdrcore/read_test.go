package herdrcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/herdrcore/hctest"
	"github.com/vst93/roost/internal/proto"
)

// readParams is what the adapter asked `terminal.read` for.
type readParams struct {
	Terminal string `json:"terminal"`
	Lines    *int   `json:"lines"`
}

// newReadCore is a fake core that answers `terminal.read` with result, and
// remembers every frame it was sent.
func newReadCore(t *testing.T, result map[string]any, rerr *hctest.Error) (*Adapter, *hctest.Core, *[]readParams) {
	t.Helper()
	calls := &[]readParams{}
	c := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		if method != "terminal.read" {
			return nil, &hctest.Error{Code: -32601, Message: "unknown method", Kind: "unknown_method"}
		}
		var p readParams
		_ = json.Unmarshal(params, &p)
		*calls = append(*calls, p)
		if rerr != nil {
			return nil, rerr
		}
		return result, nil
	})
	a, err := Open(c.Path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a, c, calls
}

// C2 declares read: a client must be offered the transcript button. Send was
// undeclared here until C3 implemented it (send_test.go covers the gate), and
// watch was undeclared until C5 wired `events.subscribe` (watch_test.go).
func TestCapabilitiesDeclareReadAndWatch(t *testing.T) {
	a, err := Open("/nonexistent")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	caps := a.Capabilities()
	if caps&agent.CapRead == 0 {
		t.Fatalf("caps = %v, want read declared", caps)
	}
	if caps&agent.CapWatch == 0 {
		t.Fatalf("caps = %v, want watch declared (events.subscribe is wired)", caps)
	}
}

// The screen comes back as one event that says where it came from: a terminal
// has no message boundaries, so a second event would be invented.
func TestTranscriptReadsScreenAndSaysWhatItIs(t *testing.T) {
	a, c, calls := newReadCore(t, map[string]any{
		"text":     "reviewer ready\nno findings yet\n",
		"complete": true,
		"how":      "history",
		"why":      nil,
	}, nil)

	events, next, err := a.Transcript(context.Background(), "t2", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if events[0].Type != proto.EventAssistantText || events[0].Role != "assistant" {
		t.Fatalf("event = %+v, want one assistant_text line", events[0])
	}
	lines := strings.Split(events[0].Text, "\n")
	if lines[0] != "[terminal t2 · screen + 200 lines of history · a snapshot, not a log]" {
		t.Fatalf("header = %q", lines[0])
	}
	if !strings.Contains(events[0].Text, "no findings yet") {
		t.Fatalf("text = %q, want the screen", events[0].Text)
	}
	// The trailing newline of the payload is not part of the event: a client
	// that joins events would otherwise leave a blank line behind.
	if strings.HasSuffix(events[0].Text, "\n") {
		t.Fatalf("text ends with a newline: %q", events[0].Text)
	}
	if next.SinceID == 0 {
		t.Fatalf("cursor = %v, want a saturated snapshot cursor", next)
	}

	// The request is the core's own shape: the terminal, and how much history.
	if len(*calls) != 1 || (*calls)[0].Terminal != "t2" {
		t.Fatalf("calls = %+v, want one read of t2", *calls)
	}
	if p := (*calls)[0].Lines; p == nil || *p != historyLines {
		t.Fatalf("lines = %v, want %d", p, historyLines)
	}
	// One frame, one connection, on the wire as the core's method.
	frames := c.Frames()
	if len(frames) != 1 || !strings.Contains(frames[0], `"terminal.read"`) {
		t.Fatalf("frames = %q", frames)
	}
}

// A screen is not an append-only log: asking again with the saturated cursor
// returns nothing and does not touch the core (a duplicate would grow the
// transcript on every poll).
func TestTranscriptSnapshotSaturates(t *testing.T) {
	a, c, calls := newReadCore(t, map[string]any{
		"text": "one screen", "complete": true, "how": "screen",
	}, nil)

	if _, next, err := a.Transcript(context.Background(), "t1", agent.Cursor{}, 0); err != nil || next.SinceID != snapshotID {
		t.Fatalf("first read: next=%v err=%v", next, err)
	}
	events, next, err := a.Transcript(context.Background(), "t1", agent.Cursor{SinceID: snapshotID}, 0)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("second read = %d events, want none", len(events))
	}
	if next.SinceID != snapshotID {
		t.Fatalf("cursor moved to %d", next.SinceID)
	}
	if len(*calls) != 1 {
		t.Fatalf("calls = %d, want the second read to stay off the wire", len(*calls))
	}
	if len(c.Frames()) != 1 {
		t.Fatalf("frames = %q", c.Frames())
	}
}

// An empty screen is not an empty conversation: the cursor stays where it was,
// so a client polling again after the program paints gets the text instead of a
// permanently blank pane.
func TestTranscriptEmptyScreenKeepsCursor(t *testing.T) {
	a, _, _ := newReadCore(t, map[string]any{
		"text": "  \n\n", "complete": true, "how": "screen",
	}, nil)

	events, next, err := a.Transcript(context.Background(), "t9", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("events = %d, want none", len(events))
	}
	if next.SinceID != 0 {
		t.Fatalf("cursor = %d, want it left at 0 so a later read retries", next.SinceID)
	}
}

// The three facts the core reports about the text are passed through instead of
// being dropped: an incomplete, screen-only read of a blocked app says so.
func TestTranscriptKeepsIncompleteAndWhy(t *testing.T) {
	why := "blocked"
	a, _, _ := newReadCore(t, map[string]any{
		"text": "no room in the overlay", "complete": false, "how": "screen", "why": why,
	}, nil)

	events, _, err := a.Transcript(context.Background(), "t4", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	header := strings.Split(events[0].Text, "\n")[0]
	for _, want := range []string{"screen only", "not scrolled while blocked", "part may be missing"} {
		if !strings.Contains(header, want) {
			t.Fatalf("header %q does not say %q", header, want)
		}
	}
}

// A stitched read is a full-screen app that the core scrolled for us; the header
// must not call that "screen only".
func TestTranscriptStitchedIsNamed(t *testing.T) {
	a, _, _ := newReadCore(t, map[string]any{
		"text": "full screen app", "complete": true, "how": "stitched",
	}, nil)

	events, _, err := a.Transcript(context.Background(), "t5", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if header := strings.Split(events[0].Text, "\n")[0]; !strings.Contains(header, "stitched") {
		t.Fatalf("header = %q", header)
	}
}

// A terminal the core does not know is a missing session, not a broken service:
// the type is what makes the hub answer 404 instead of 502, and the sentence says
// what was searched. The core's own frame stays reachable underneath.
func TestTranscriptUnknownTerminalIsNoSession(t *testing.T) {
	a, _, _ := newReadCore(t, nil, &hctest.Error{
		Code: -32000, Message: `no terminal "t99"`, Kind: "not_found", Hint: "see `hc ls --all`",
	})

	events, _, err := a.Transcript(context.Background(), "t99", agent.Cursor{}, 0)
	if err == nil {
		t.Fatalf("want the core's refusal, got %d events", len(events))
	}
	var missing *agent.NoSession
	if !errors.As(err, &missing) {
		t.Fatalf("error = %T %v, want *agent.NoSession so the hub answers 404", err, err)
	}
	if !strings.Contains(err.Error(), "t99") || !strings.Contains(err.Error(), "hc ls") {
		t.Fatalf("error = %v, want the id and what was searched", err)
	}
	if KindOf(err) != "not_found" {
		t.Fatalf("kind = %q, want the core's data.kind kept", KindOf(err))
	}
	if HintOf(err) == "" {
		t.Fatal("the core's own hint was dropped")
	}
	// A core that answered is running: the start hint must not be offered.
	if a.HintApplies(err) {
		t.Fatal("HintApplies says the start hint fits an error from a live core")
	}
}

// An empty id is refused before any I/O: there is nothing to read and the frame
// would be noise on the core's log.
func TestTranscriptRequiresID(t *testing.T) {
	a, c, _ := newReadCore(t, map[string]any{"text": "x", "complete": true, "how": "screen"}, nil)
	if _, _, err := a.Transcript(context.Background(), "   ", agent.Cursor{}, 0); err == nil {
		t.Fatal("want an error for an empty terminal id")
	}
	if len(c.Frames()) != 0 {
		t.Fatalf("frames = %q, want none", c.Frames())
	}
}

// --- the terminal as a terminal (agent.Screen) ---------------------------

// Screen hands back the core's own three facts alongside the text. A Screen
// that returned only Text would be dropping the only party that knows how the
// text was produced — and a terminal view that prints "complete" when the core
// said otherwise is exactly the kind of invented claim D0 rule 8 forbids.
func TestScreenForwardsTheCoresProvenance(t *testing.T) {
	why := "working"
	a, _, calls := newReadCore(t, map[string]any{
		"text":     "│ $ cargo test │\n│ ok           │\n",
		"complete": false,
		"how":      "screen",
		"why":      why,
	}, nil)

	screen, err := a.Screen(context.Background(), "t1", 0)
	if err != nil {
		t.Fatalf("Screen: %v", err)
	}
	if !strings.Contains(screen.Text, "cargo test") {
		t.Fatalf("screen lost the terminal text: %q", screen.Text)
	}
	if strings.HasSuffix(screen.Text, "\n") {
		t.Fatalf("trailing newline must be trimmed once, by the adapter: %q", screen.Text)
	}
	if screen.How != "screen" {
		t.Fatalf("how = %q, want the core's own %q", screen.How, "screen")
	}
	if screen.Complete == nil {
		t.Fatal("complete = nil, want the core's answer forwarded")
	}
	if *screen.Complete {
		t.Fatal("complete = true, want the core's false (the screen was not scrolled)")
	}
	if screen.Why != "working" {
		t.Fatalf("why = %q, want %q", screen.Why, "working")
	}
	if screen.Lines != historyLines {
		t.Fatalf("lines = %d, want the adapter default %d", screen.Lines, historyLines)
	}
	// 0 lines means the default, and the request says so.
	if len(*calls) != 1 || (*calls)[0].Lines == nil || *(*calls)[0].Lines != historyLines {
		t.Fatalf("terminal.read lines = %v, want %d", (*calls)[0].Lines, historyLines)
	}
}

// A null `why` is "the core did not say", not the string "null": the wire type
// is *string, and a Screen that printed it would put a JSON word in a caption.
func TestScreenNullWhyIsEmpty(t *testing.T) {
	a, _, _ := newReadCore(t, map[string]any{
		"text": "│ x │", "complete": true, "how": "history", "why": nil,
	}, nil)
	screen, err := a.Screen(context.Background(), "t1", 20)
	if err != nil {
		t.Fatalf("Screen: %v", err)
	}
	if screen.Why != "" {
		t.Fatalf("why = %q, want empty for a null answer", screen.Why)
	}
	if screen.How != "history" {
		t.Fatalf("how = %q, want %q", screen.How, "history")
	}
	if screen.Complete == nil || !*screen.Complete {
		t.Fatalf("complete = %v, want true", screen.Complete)
	}
}

// A terminal the core does not know is a missing session (404), not a broken
// one — the same contract Transcript keeps, with the same sentence.
func TestScreenUnknownTerminalIsNoSession(t *testing.T) {
	a, _, _ := newReadCore(t, nil, &hctest.Error{Code: -32000, Message: "no such terminal", Kind: "not_found"})
	_, err := a.Screen(context.Background(), "gone", 0)
	if err == nil {
		t.Fatal("want an error for an unknown terminal")
	}
	var noSess *agent.NoSession
	if !errors.As(err, &noSess) {
		t.Fatalf("Screen returned %T %v, want *agent.NoSession", err, err)
	}
}

// Screen is a read: no key is ever pressed. The core's `terminal.keys` must not
// appear on the wire for a screen read (D0 rule 6).
func TestScreenNeverPressesKeys(t *testing.T) {
	a, c, _ := newReadCore(t, map[string]any{"text": "│ x │", "complete": true, "how": "screen"}, nil)
	if _, err := a.Screen(context.Background(), "t1", 0); err != nil {
		t.Fatalf("Screen: %v", err)
	}
	frames := c.Frames()
	if len(frames) == 0 {
		t.Fatal("no frames recorded: the fake core never saw a request")
	}
	for _, frame := range frames {
		if !strings.Contains(frame, `"method":"terminal.read"`) {
			t.Fatalf("Screen sent %q; a screen read must only read", frame)
		}
	}
}
