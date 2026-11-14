package main

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
	rui "github.com/vst93/roost/internal/ui"
)

// fakeSource is the Source the tests mount the app with: no database, no
// goroutines of its own, deterministic data.
type fakeSource struct {
	sessions   []proto.Session
	transcript map[string][]proto.Event
	listErr    error
	trErr      error
}

func (f fakeSource) Sessions(context.Context) ([]proto.Session, error) {
	return f.sessions, f.listErr
}

func (f fakeSource) Transcript(_ context.Context, id string) ([]proto.Event, error) {
	if f.trErr != nil {
		return nil, f.trErr
	}
	return f.transcript[id], nil
}

func fixture() fakeSource {
	at := time.Now().Add(-4 * time.Minute)
	return fakeSource{
		sessions: []proto.Session{
			{ID: "s1", Agent: "hermes", Title: "Fix the build", Source: "gui", UpdatedAt: &at, Status: proto.StatusDone},
			{ID: "s2", Agent: "hermes", Title: "", Source: "feishu", UpdatedAt: &at, Status: proto.StatusUnknown},
		},
		transcript: map[string][]proto.Event{
			"s1": {
				{ID: 1, Type: proto.EventSessionMeta},
				{ID: 2, Type: proto.EventUserMessage, Text: "why is it red", Timestamp: at},
				{ID: 3, Type: proto.EventThinking, Text: "look at the log", Timestamp: at},
				{ID: 4, Type: proto.EventToolCall, ToolName: "web_search", Text: `{"q":"herdr"}`, Timestamp: at},
				{ID: 5, Type: proto.EventAssistantText, Text: "fixed it", Timestamp: at},
			},
		},
	}
}

// TestAppListAndTranscript is the M3-H1 UI contract: the count, a title with an
// "(untitled)" fallback, the empty state, and a tool line that folds and opens.
func TestAppListAndTranscript(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(fixture()) }, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("2 sessions")
	a.Expect("Fix the build", "(untitled)")
	a.Expect("Pick a session")
	a.ExpectNo("▸ web_search")

	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.Expect("You", "Assistant", "thinking", "▸ web_search")
	a.ExpectNo("session_meta")  // the boundary marker is not rendered
	a.ExpectNo(`{"q":"herdr"}`) // a folded tool line hides its text

	a.Tap("▸ web_search")
	a.Expect("▾ web_search", `{"q":"herdr"}`)

	a.Tap("▾ web_search")
	a.Expect("▸ web_search")
	a.ExpectNo(`{"q":"herdr"}`)
}

// TestRealHermesStartup mounts the real App (the real hermesSource) in the fake
// host: no window, no display, no screenshot, but the exact startup path, so the
// "roost: loaded N sessions" log is the app's own. Opt-in, because it reads
// ~/.hermes/state.db; `go test ./...` stays hermetic without ROOST_REAL_DB=1.
func TestRealHermesStartup(t *testing.T) {
	if os.Getenv("ROOST_REAL_DB") == "" {
		t.Skip("set ROOST_REAL_DB=1 to read ~/.hermes/state.db")
	}
	// Read the same list the app will read, to know what it must show.
	src := newSource()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sessions, err := src.Sessions(ctx)
	if err != nil {
		t.Fatalf("Sessions: %v", err)
	}
	if len(sessions) == 0 {
		t.Fatal("no sessions in ~/.hermes/state.db")
	}

	a := uitest.Mount(t, App, uitest.Platform(ui.PlatformMacOS))
	a.WaitGone("Loading…")

	count := rui.CountLabel(len(sessions))
	a.Expect(count) // "194 sessions"
	t.Logf("count text on screen: %s", count)

	// Open the first session: the transcript path against the real database.
	title := rui.SessionTitle(sessions[0])
	a.Tap(title)
	a.WaitGone("Loading…")
	a.Expect(title) // the transcript's header
	t.Logf("first session %s (%q); rows on screen: %d", sessions[0].ID, title, len(a.Texts()))
}

// TestLayoutTwoPanes checks the two-pane geometry: the transcript pane starts to
// the right of the fixed-width session pane, and the empty state is in it.
func TestLayoutTwoPanes(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(fixture()) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")

	refresh := a.Get("Refresh").Frame      // in the session pane
	empty := a.Get("Pick a session").Frame // centred in the transcript pane
	if empty[0] < refresh[0]+300 {
		t.Errorf("transcript pane at x=%v, want it right of the session pane (Refresh at x=%v)", empty[0], refresh[0])
	}

	// Selecting swaps the empty state for the transcript, in that same pane.
	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.ExpectNo("Pick a session")
}

// TestAppErrorsDoNotCrash: a failing source shows the error text, and the app
// keeps its empty state instead of panicking.
func TestAppErrorsDoNotCrash(t *testing.T) {
	src := fakeSource{listErr: errors.New("hermes: open: no such file")}
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("hermes: open: no such file")
	a.Expect("0 sessions", "Pick a session")

	// A transcript error shows in the right pane.
	src = fixture()
	src.trErr = errors.New("hermes: unknown session \"s1\"")
	a = uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor(`hermes: unknown session "s1"`)
}
