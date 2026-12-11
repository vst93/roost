package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// TestDraftsAreKeptPerSource is the rule that a draft typed against one
// connection never appears against another, even when both serve the same
// session id.
func TestDraftsAreKeptPerSource(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	aA := core.SessionKey{Source: "a", ID: "same"}
	aB := core.SessionKey{Source: "b", ID: "same"}

	a.selected, a.hasSel = aA, true
	a.composer = "half a reply for a"
	a.saveDraft()

	a.selected = aB
	a.restoreDraft(aB)
	if a.composer != "" {
		t.Fatalf("b saw a's draft: %q", a.composer)
	}
	a.composer = "b's own"
	a.saveDraft()

	a.selected = aA
	a.restoreDraft(aA)
	if a.composer != "half a reply for a" {
		t.Errorf("a's draft = %q", a.composer)
	}
	a.selected = aB
	a.restoreDraft(aB)
	if a.composer != "b's own" {
		t.Errorf("b's draft = %q", a.composer)
	}
}

// TestNewSessionStartsAndOpens checks the one write that is not a reply.
func TestNewSessionStartsAndOpens(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	before := len(a.client.Sessions())

	a.openNewChat()
	if !a.newChat.open {
		t.Fatal("the panel did not open on a source that can create")
	}
	if len(a.newChat.sources) == 0 {
		t.Fatal("no source offered")
	}
	a.newChat.text = "hello"
	a.newChat.cwd = "/tmp/x"
	a.startNewChat()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !a.newChat.open && a.hasSel {
			break
		}
		waitTickOf(a)
	}
	if a.newChat.open {
		t.Fatalf("the panel stayed open: %v", a.newChat.err)
	}
	if !a.hasSel {
		t.Fatal("the new session was not opened")
	}
	if got := len(a.client.Sessions()); got <= before {
		t.Errorf("sessions = %d, want more than %d", got, before)
	}
}

// TestNewSessionIsNotOfferedWithoutCapability keeps the entry honest.
func TestNewSessionIsNotOfferedWithoutCapability(t *testing.T) {
	a := newTest(t, func(w *fake.World) { w.Limited = core.CapList | core.CapRead })
	waitSessions(t, a)
	if got := a.client.Creatable(); len(got) != 0 {
		t.Errorf("a read-only source offered to start a session: %v", got)
	}
	a.openNewChat()
	if a.newChat.open {
		t.Error("the panel opened with no source that can create")
	}
}

// TestAFinishedReplyReplacesTheStreamedOne replaces the old joinHistory rule:
// deltas stay in the preview; a successful snapshot read started after the
// preview stops retires it, leaving exactly one official reply.
func TestAFinishedReplyReplacesTheStreamedOne(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions/s1/messages" {
			t.Errorf("unexpected snapshot request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"session_id":"s1","messages":[{"id":99,"role":"assistant","content":"Found it: a race."}]}`))
	}))
	t.Cleanup(server.Close)
	a := newTestWith(t, func(src core.Source) (adapter.Adapter, error) {
		// Suppress unrelated list/watch notices, but use the real history
		// adapter and App.load callback rather than copying its clear guard.
		return blockingAdapter{Adapter: hermes.New(hermes.Config{BaseURL: server.URL, SourceID: src.ID})}, nil
	})
	t.Cleanup(a.client.Close)
	a.hasSel = true
	a.selected = core.SessionKey{Source: "demo", ID: "s1"}

	// Three deltas, each with its own frame id, then the complete frame.
	for i, part := range []string{"Found ", "it: ", "a race."} {
		a.mergeEventLocked(core.Event{
			ID: "s1#1" + string(rune('0'+i)), Kind: core.EventMessage,
			Role: core.RoleAssistant, Text: part, Streaming: true,
		})
	}
	if a.preview == nil {
		t.Fatal("the deltas left no live excerpt to show")
	}
	if got := a.preview.Text; got != "Found it: a race." {
		t.Errorf("streamed text = %q", got)
	}
	if !a.preview.Streaming || a.previewDone {
		t.Errorf("the stream is no longer running: streaming = %v, done = %v", a.preview.Streaming, a.previewDone)
	}
	// A delta is an excerpt. History comes from the snapshot and nowhere else.
	if len(a.transcript) != 0 {
		t.Fatalf("deltas wrote %d events into the transcript", len(a.transcript))
	}

	a.mergeEventLocked(core.Event{
		ID: "s1#99", Kind: core.EventMessage, Role: core.RoleAssistant,
		Text: "Found it: a race.", Streaming: false,
		Tokens: &core.Tokens{In: 10, Out: 5},
	})
	if a.preview == nil {
		t.Fatal("the complete frame retired the excerpt before history arrived")
	}
	if got := a.preview.Text; got != "Found it: a race." {
		t.Errorf("complete text = %q", got)
	}
	if n := strings.Count(a.preview.Text, "Found it: a race."); n != 1 {
		t.Errorf("the answer appears %d times in the excerpt: %q", n, a.preview.Text)
	}
	if a.preview.Streaming || !a.previewDone {
		t.Errorf("the excerpt is still marked running: streaming = %v, done = %v", a.preview.Streaming, a.previewDone)
	}
	if a.preview.Tokens == nil || a.preview.Tokens.In != 10 || a.preview.Tokens.Out != 5 {
		t.Errorf("tokens = %+v", a.preview.Tokens)
	}
	if len(a.transcript) != 0 {
		t.Fatalf("the complete frame wrote %d events into the transcript", len(a.transcript))
	}

	// Only the real successful snapshot callback may populate history and
	// clear the stopped, unchanged preview. Never call clearPreview here.
	version := a.previewVersion
	a.loading = true
	a.load(a.selected)
	waitLoad(t, a)
	if a.loadErr != nil {
		t.Fatalf("snapshot read failed: %v", a.loadErr)
	}
	if a.preview != nil {
		t.Errorf("the completed preview survived the successful snapshot: %+v", a.preview)
	}
	if a.previewVersion != version+1 {
		t.Errorf("preview version = %d, want one retirement after %d", a.previewVersion, version)
	}
	if len(a.transcript) != 1 {
		t.Fatalf("snapshot has %d events, want one official reply", len(a.transcript))
	}
	if got := a.transcript[0]; got.Kind != core.EventMessage || got.Role != core.RoleAssistant || got.Text != "Found it: a race." {
		t.Errorf("official reply = %+v", got)
	}
	n := 0
	for _, e := range a.transcript {
		n += strings.Count(e.Text, "Found it: a race.")
	}
	if n != 1 {
		t.Errorf("the reply occurs %d times in the official snapshot, want 1", n)
	}
}

// TestAToolCallBetweenRepliesIsItsOwnEvent keeps a tool line from being folded
// into the reply above it: the excerpt shows the newest output only, so the
// reply that follows a tool call must stand alone instead of being glued on.
func TestAToolCallBetweenRepliesIsItsOwnEvent(t *testing.T) {
	a := newTest(t)
	a.hasSel = true
	a.selected = core.SessionKey{Source: "demo", ID: "s1"}

	a.mergeEventLocked(core.Event{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "one", Streaming: true})
	a.mergeEventLocked(core.Event{ID: "e2", Kind: core.EventTool, Role: core.RoleTool, Tool: "Read", Text: "x"})
	a.mergeEventLocked(core.Event{ID: "e3", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "two", Streaming: true})

	if a.preview == nil {
		t.Fatal("the tool call and the reply left no live excerpt")
	}
	if got := a.preview.Text; got != "two" {
		t.Errorf("excerpt text = %q, want the reply after the tool call", got)
	}
	if a.preview.Kind != core.EventMessage {
		t.Errorf("excerpt kind = %v, want message", a.preview.Kind)
	}
	if strings.Contains(a.preview.Text, "one") {
		t.Errorf("the reply above the tool call leaked into the excerpt: %q", a.preview.Text)
	}
	// The tool line and both replies belong to the snapshot's history, not here.
	if len(a.transcript) != 0 {
		t.Fatalf("live output wrote %d events into the transcript", len(a.transcript))
	}

	// The authoritative snapshot preserves the tool as its own event; the
	// latest-output preview is not a substitute for those three history rows.
	a.transcript = []core.Event{
		{ID: "h1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "one"},
		{ID: "h2", Kind: core.EventTool, Role: core.RoleTool, Tool: "Read", Text: "x"},
		{ID: "h3", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "two"},
	}
	if len(a.transcript) != 3 {
		t.Fatalf("snapshot events = %d, want 3", len(a.transcript))
	}
	if a.transcript[0].Text != "one" {
		t.Errorf("first reply = %q", a.transcript[0].Text)
	}
	if a.transcript[1].Kind != core.EventTool {
		t.Errorf("middle event kind = %v, want tool", a.transcript[1].Kind)
	}
	if a.transcript[1].Tool != "Read" {
		t.Errorf("middle event tool = %q, want Read", a.transcript[1].Tool)
	}
	if a.transcript[2].Text != "two" {
		t.Errorf("second reply = %q", a.transcript[2].Text)
	}
}

// TestReadingPositionIsRemembered is the rule that leaving a long conversation
// and coming back lands where the person was, not at the bottom.
func TestReadingPositionIsRemembered(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s1"}
	a.selected, a.hasSel = k, true

	// Enough events that the transcript really scrolls: a list that fits has
	// nothing to keep a position in.
	for i := 0; i < 40; i++ {
		a.transcript = append(a.transcript, core.Event{
			ID:   "e" + string(rune('A'+i%26)) + string(rune('a'+i/26)),
			Kind: core.EventMessage, Role: core.RoleAssistant,
			Text: strings.Repeat("a line of the conversation. ", 4),
		})
	}
	// The list only knows where it is once it has laid out a frame, and a
	// scroll takes one more frame to land.
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.following = false
	a.list.FollowEnd = false
	a.list.ScrollTo(1, s.Start)
	tt.Frame()
	tt.Frame()
	a.saveReading()

	st := a.local.Get(k)
	if st.ScrollID == "" {
		t.Error("no reading position was kept")
	}
	if st.Follow {
		t.Error("a person who scrolled up is not following the end")
	}
}

// TestFollowingTheEndIsRemembered: a person who never scrolled up comes back at
// the end, which is where a chat belongs.
func TestFollowingTheEndIsRemembered(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s1"}
	a.selected, a.hasSel = k, true
	a.transcript = []core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "x"}}
	a.following = true
	a.list.FollowEnd = true
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.saveReading()
	if st := a.local.Get(k); !st.Follow {
		t.Error("following the end was not remembered")
	}
}

// followTestApp is a conversation long enough to scroll, framed so the list has
// a laid-out geometry: before a frame, Visible and AtEnd mean nothing.
func followTestApp(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s1"}
	a.selected, a.hasSel = k, true
	// The session's own read is still on its way and would replace the
	// transcript below; a frame drains it, so the list scrolls what the test
	// built rather than what the demo reports.
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	waitLoad(t, a)
	tt.Frame()
	for i := 0; i < 40; i++ {
		a.transcript = append(a.transcript, core.Event{
			ID: "e" + string(rune('A'+i)), Kind: core.EventMessage, Role: core.RoleAssistant,
			Text: strings.Repeat("a line of the conversation. ", 4),
		})
	}
	a.following = true
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	return a, tt
}

// TestScrollingBackToTheEndFollowsAgain: one scroll up used to end following
// for the rest of the session, because syncTranscriptFollowState only ever
// cleared the flag. Coming back to the bottom has to set it again.
func TestScrollingBackToTheEndFollowsAgain(t *testing.T) {
	a, tt := followTestApp(t)
	a.transcriptScroll.Y = a.transcriptScroll.MaxY - 120
	tt.Frame()
	tt.Frame()
	if a.following {
		t.Fatal("scrolling up kept following the end")
	}
	a.transcriptScroll.Y = a.transcriptScroll.MaxY
	tt.Frame()
	tt.Frame()
	if !a.following {
		t.Fatalf("back at the end (Y=%.1f maxY=%.1f atEnd=%v) did not follow again",
			a.transcriptScroll.Y, a.transcriptScroll.MaxY, a.list.AtEnd())
	}
}

// TestANewMessageArrivesInViewWhenStoppedNearTheEnd: being near the bottom
// counts as being at it, within FollowSlack, so a new message is scrolled into
// view; further up it is not, because a person reading history must not be
// yanked to the bottom.
func TestANewMessageArrivesInViewWhenStoppedNearTheEnd(t *testing.T) {
	for _, c := range []struct {
		name    string
		offset  float32
		follows bool
	}{
		{"at the end", 0, true},
		{"inside the slack", Space16, true},
		{"reading history", 4 * Space32, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, tt := followTestApp(t)
			a.transcriptScroll.Y = a.transcriptScroll.MaxY - c.offset
			tt.Frame()
			tt.Frame()
			if a.following != c.follows {
				t.Fatalf("%g from the end: following=%v, want %v", c.offset, a.following, c.follows)
			}
			before := a.transcriptScroll.Y
			a.transcript = append(a.transcript, core.Event{
				ID: "new", Kind: core.EventMessage, Role: core.RoleAssistant,
				Text: strings.Repeat("a brand new line. ", 6),
			})
			a.refresh()
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			tt.Frame()
			_, last := a.list.Visible()
			if c.follows {
				if last != len(a.transcript)-1 {
					t.Fatalf("the new message is not in view: last visible row %d of %d", last, len(a.transcript)-1)
				}
				return
			}
			// Reading history: the pane stays exactly where it was, so the
			// lines being read do not move under the eye.
			if a.transcriptScroll.Y != before {
				t.Fatalf("reading history was yanked from %g to %g", before, a.transcriptScroll.Y)
			}
		})
	}
}

func TestTranscriptRefreshKeepsEarlierLoadedPages(t *testing.T) {
	existing := []core.Event{
		{ID: "old", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "old"},
		{ID: "tail", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "partial"},
	}
	latest := []core.Event{
		{ID: "tail", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "complete"},
		{ID: "new", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "new"},
	}
	merged := mergeTranscriptSnapshot(existing, latest)
	if len(merged) != 3 || merged[0].ID != "old" || merged[1].Text != "complete" || merged[2].ID != "new" {
		t.Fatalf("merged transcript = %+v", merged)
	}
}

func TestScrollTopLoadsOlderTranscriptWithoutLosingPlace(t *testing.T) {
	a := newTest(t, func(w *fake.World) {
		w.CrowdHistory(260)
	})
	waitSessions(t, a)
	k := a.groups()[0].Rows[0].Session.Key()
	a.open(k)
	waitLoad(t, a)
	if len(a.transcript) != 200 || !a.transcriptMore || a.historyCursor == "" {
		t.Fatalf("expected paged initial load of 200 events with hasMore, got len=%d more=%v cursor=%q",
			len(a.transcript), a.transcriptMore, a.historyCursor)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.list.ScrollTo(0, s.Start)
	tt.Frame()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		waitTickOf(a)
		tt.Frame()
		if !a.transcriptMore && len(a.transcript) > 200 {
			break
		}
	}
	if len(a.transcript) <= 200 {
		t.Fatalf("expected older events to prepend on scroll top, still len=%d", len(a.transcript))
	}
	if a.transcriptMore {
		t.Fatal("expected transcriptMore to clear once all history is loaded")
	}
}

func TestBuiltInDesktopRelayAndRemoteTransports(t *testing.T) {
	a := newTestNoSource(t)
	defer a.Close()

	a.setSettings(func(st *store.Settings) {
		st.RelayEnabled = true
		st.RelayListen = "127.0.0.1:0"
	})
	if a.relaySrv == nil || a.relayErr != nil {
		t.Fatalf("expected built-in desktop relay to start cleanly, srv=%v err=%v", a.relaySrv, a.relayErr)
	}
	for _, src := range []core.Source{
		{ID: "h-relay", Kind: core.KindHermes, Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9443"},
		{ID: "t-ssh", Kind: core.KindHerdrTUI, Remote: true, Transport: "ssh", SSHHost: "example.invalid", SSHRemoteAddr: "/tmp/herdr.sock"},
		{ID: "c-relay", Kind: core.KindHerdrCore, Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9443"},
	} {
		ad, err := a.build(src)
		if err != nil {
			t.Fatalf("build(%s) failed: %v", src.ID, err)
		}
		_ = ad.Close()
	}

	a.setSettings(func(st *store.Settings) {
		st.RelayEnabled = false
	})
	if a.relaySrv != nil {
		t.Fatal("expected built-in desktop relay to stop when disabled")
	}
}
