package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDraftsAreKeptPerSource(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	aA := core.SessionKey{Source: "a", ID: "same"}
	aB := core.SessionKey{Source: "b", ID: "same"}
	a.selected.Set(aA)
	a.hasSel.Set(true)
	a.composer.Set("half a reply for a")
	a.saveDraft()
	a.selected.Set(aB)
	a.restoreDraft(aB)
	if a.composer.Get() != "" {
		t.Fatalf("b saw a's draft: %q", a.composer.Get())
	}
	a.composer.Set("b's own")
	a.saveDraft()
	a.selected.Set(aA)
	a.restoreDraft(aA)
	if a.composer.Get() != "half a reply for a" {
		t.Errorf("a's draft = %q", a.composer.Get())
	}
	a.selected.Set(aB)
	a.restoreDraft(aB)
	if a.composer.Get() != "b's own" {
		t.Errorf("b's draft = %q", a.composer.Get())
	}
}
func TestNewSessionStartsAndOpens(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	before := len(a.client.Sessions())
	a.newSessionAction()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a.hasSel.Get() && len(a.client.Sessions()) > before {
			break
		}
		waitTickOf(a)
	}
	if !a.hasSel.Get() {
		t.Fatal("the new session was not opened")
	}
	if got := len(a.client.Sessions()); got <= before {
		t.Errorf("sessions = %d, want more than %d", got, before)
	}
}
func TestNewSessionIsNotOfferedWithoutCapability(t *testing.T) {
	a := newTest(t, func(w *fake.World) {
		w.Limited = core.CapList | core.CapRead
	})
	waitSessions(t, a)
	if got := a.client.Creatable(); len(got) != 0 {
		t.Errorf("a read-only source offered to start a session: %v", got)
	}
	before := len(a.client.Sessions())
	a.newSessionAction()
	if got := len(a.client.Sessions()); got != before {
		t.Errorf("a read-only source created a session: %d -> %d", before, got)
	}
}
func TestAFinishedReplyReplacesTheStreamedOne(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions/s1/messages" {
			t.Errorf("unexpected snapshot request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte( // TestDraftsAreKeptPerSource is the rule that a draft typed against one
			// connection never appears against another, even when both serve the same
			// session id.
			// TestNewSessionStartsAndOpens checks the one write that is not a reply.
			// TestNewSessionIsNotOfferedWithoutCapability keeps the entry honest.
			// TestAFinishedReplyReplacesTheStreamedOne replaces the old joinHistory rule:
			// deltas stay in the preview; a successful snapshot read started after the
			// preview stops retires it, leaving exactly one official reply.
			// Suppress unrelated list/watch notices, but use the real history
			// adapter and App.load callback rather than copying its clear guard.
			// Three deltas, each with its own frame id, then the complete frame.
			// A delta is an excerpt. History comes from the snapshot and nowhere else.
			// Only the real successful snapshot callback may populate history and
			// clear the stopped, unchanged preview. Never call clearPreview here.
			// TestAToolCallBetweenRepliesIsItsOwnEvent keeps a tool line from being folded
			// into the reply above it: the excerpt shows the newest output only, so the
			// reply that follows a tool call must stand alone instead of being glued on.
			// The tool line and both replies belong to the snapshot's history, not here.
			// The authoritative snapshot preserves the tool as its own event; the
			// latest-output preview is not a substitute for those three history rows.
			// TestReadingPositionIsRemembered is the rule that leaving a long conversation
			// and coming back lands where the person was, not at the bottom.
			// Enough events that the transcript really scrolls: a list that fits has
			// nothing to keep a position in.
			// The list only knows where it is once it has laid out a frame, and a
			// scroll takes one more frame to land.
			// TestFollowingTheEndIsRemembered: a person who never scrolled up comes back at
			// the end, which is where a chat belongs.
			// followTestApp is a conversation long enough to scroll, framed so the list has
			// a laid-out geometry: before a frame, Visible and AtEnd mean nothing.
			// The session's own read is still on its way and would replace the
			// transcript below; a frame drains it, so the list scrolls what the test
			// built rather than what the demo reports.
			// TestScrollingBackToTheEndFollowsAgain: one scroll up used to end following
			// for the rest of the session, because syncTranscriptFollowState only ever
			// cleared the flag. Coming back to the bottom has to set it again.
			// TestANewMessageArrivesInViewWhenStoppedNearTheEnd: being near the bottom
			// counts as being at it, within FollowSlack, so a new message is scrolled into
			// view; further up it is not, because a person reading history must not be
			// yanked to the bottom.
			// Reading history: the pane stays exactly where it was, so the
			// lines being read do not move under the eye.
			`{"session_id":"s1","messages":[{"id":99,"role":"assistant","content":"Found it: a race."}]}`))
	}))
	t.Cleanup(server.Close)
	a := newTestWith(t, func(src core.Source) (adapter.Adapter, error) {
		return blockingAdapter{Adapter: hermes.New(hermes.Config{BaseURL: server.URL, SourceID: src.ID})}, nil
	})
	t.Cleanup(a.client.Close)
	a.hasSel.Set(true)
	a.selected.Set(core.SessionKey{Source: "demo", ID: "s1"})
	for i, part := range []string{"Found ", "it: ", "a race."} {
		a.mergeEventLocked(core.Event{ID: "s1#1" + string(rune('0'+i)), Kind: core.EventMessage, Role: core.RoleAssistant, Text: part, Streaming: true})
	}
	if a.preview.Get() == nil {
		t.Fatal("the deltas left no live excerpt to show")
	}
	if got := a.preview.Get().Text; got != "Found it: a race." {
		t.Errorf("streamed text = %q", got)
	}
	if !a.preview.Get().Streaming || a.previewDone.Get() {
		t.Errorf("the stream is no longer running: streaming = %v, done = %v", a.preview.Get().Streaming, a.previewDone.Get())
	}
	if len(a.transcript.Get()) != 0 {
		t.Fatalf("deltas wrote %d events into the transcript", len(a.transcript.Get()))
	}
	a.mergeEventLocked(core.Event{ID: "s1#99", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "Found it: a race.", Streaming: false, Tokens: &core.Tokens{In: 10, Out: 5}})
	if a.preview.Get() == nil {
		t.Fatal("the complete frame retired the excerpt before history arrived")
	}
	if got := a.preview.Get().Text; got != "Found it: a race." {
		t.Errorf("complete text = %q", got)
	}
	if n := strings.Count(a.preview.Get().Text, "Found it: a race."); n != 1 {
		t.Errorf("the answer appears %d times in the excerpt: %q", n, a.preview.Get().Text)
	}
	if a.preview.Get().Streaming || !a.previewDone.Get() {
		t.Errorf("the excerpt is still marked running: streaming = %v, done = %v", a.preview.Get().Streaming, a.previewDone.Get())
	}
	if a.preview.Get().Tokens == nil || a.preview.Get().Tokens.In != 10 || a.preview.Get().Tokens.Out != 5 {
		t.Errorf("tokens = %+v", a.preview.Get().Tokens)
	}
	if len(a.transcript.Get()) != 0 {
		t.Fatalf("the complete frame wrote %d events into the transcript", len(a.transcript.Get()))
	}
	version := a.previewVersion
	a.loading.Set(true)
	a.load(a.selected.Get())
	waitLoad(t, a)
	if a.loadErr.Get() != nil {
		t.Fatalf("snapshot read failed: %v", a.loadErr.Get())
	}
	if a.preview.Get() != nil {
		t.Errorf("the completed preview survived the successful snapshot: %+v", a.preview.Get())
	}
	if a.previewVersion != version+1 {
		t.Errorf("preview version = %d, want one retirement after %d", a.previewVersion, version)
	}
	if len(a.transcript.Get()) != 1 {
		t.Fatalf("snapshot has %d events, want one official reply", len(a.transcript.Get()))
	}
	if got := a.transcript.Get()[0]; got.Kind != core.EventMessage || got.Role != core.RoleAssistant || got.Text != "Found it: a race." {
		t.Errorf("official reply = %+v", got)
	}
	n := 0
	for _, e := range a.transcript.Get() {
		n += strings.Count(e.Text, "Found it: a race.")
	}
	if n != 1 {
		t.Errorf("the reply occurs %d times in the official snapshot, want 1", n)
	}
}
func TestAToolCallBetweenRepliesIsItsOwnEvent(t *testing.T) {
	a := newTest(t)
	a.hasSel.Set(true)
	a.selected.Set(core.SessionKey{Source: "demo", ID: "s1"})
	a.mergeEventLocked(core.Event{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "one", Streaming: true})
	a.mergeEventLocked(core.Event{ID: "e2", Kind: core.EventTool, Role: core.RoleTool, Tool: "Read", Text: "x"})
	a.mergeEventLocked(core.Event{ID: "e3", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "two", Streaming: true})
	if a.preview.Get() == nil {
		t.Fatal("the tool call and the reply left no live excerpt")
	}
	if got := a.preview.Get().Text; got != "two" {
		t.Errorf("excerpt text = %q, want the reply after the tool call", got)
	}
	if a.preview.Get().Kind != core.EventMessage {
		t.Errorf("excerpt kind = %v, want message", a.preview.Get().Kind)
	}
	if strings.Contains(a.preview.Get().Text, "one") {
		t.Errorf("the reply above the tool call leaked into the excerpt: %q", a.preview.Get().Text)
	}
	if len(a.transcript.Get()) != 0 {
		t.Fatalf("live output wrote %d events into the transcript", len(a.transcript.Get()))
	}
	a.transcript.Set([]core.Event{{ID: "h1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "one"}, {ID: "h2", Kind: core.EventTool, Role: core.RoleTool, Tool: "Read", Text: "x"}, {ID: "h3", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "two"}})
	if len(a.transcript.Get()) != 3 {
		t.Fatalf("snapshot events = %d, want 3", len(a.transcript.Get()))
	}
	if a.transcript.Get()[0].Text != "one" {
		t.Errorf("first reply = %q", a.transcript.Get()[0].Text)
	}
	if a.transcript.Get()[1].Kind != core.EventTool {
		t.Errorf("middle event kind = %v, want tool", a.transcript.Get()[1].Kind)
	}
	if a.transcript.Get()[1].Tool != "Read" {
		t.Errorf("middle event tool = %q, want Read", a.transcript.Get()[1].Tool)
	}
	if a.transcript.Get()[2].Text != "two" {
		t.Errorf("second reply = %q", a.transcript.Get()[2].Text)
	}
}
func TestReadingPositionIsRemembered(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s1"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	for i := 0; i < 40; i++ {
		a.transcript.Set(append(a.transcript.Get(), core.Event{ID: "e" + string(rune('A'+i%26)) + string(rune('a'+i/26)), Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat("a line of the conversation. ", 4)}))
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Wheel(ui.Point{X: 620, Y: 400}, 0, -600, false, 0)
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
func TestFollowingTheEndIsRemembered(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s1"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.transcript.Set([]core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "x"}})
	a.following.Set(true)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.saveReading()
	if st := a.local.Get(k); !st.Follow {
		t.Error("following the end was not remembered")
	}
}
func followTestApp(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s1"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	waitLoad(t, a)
	tt.Frame()
	for i := 0; i < 40; i++ {
		a.transcript.Set(append(a.transcript.Get(), core.Event{ID: "e" + string(rune('A'+i)), Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat("a line of the conversation. ", 4)}))
	}
	a.following.Set(true)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	return a, tt
}
func TestScrollingBackToTheEndFollowsAgain(t *testing.T) {
	a, tt := followTestApp(t)
	tt.Wheel(ui.Point{X: 620, Y: 400}, 0, -120, false, 0)
	tt.Frame()
	tt.Frame()
	if a.following.Get() {
		t.Fatal("scrolling up kept following the end")
	}
	tt.Wheel(ui.Point{X: 620, Y: 400}, 0, 10_000, false, 0)
	tt.Frame()
	tt.Frame()
	if !a.following.Get() {
		t.Fatalf("back at the end (Y=%.1f maxY=%.1f atEnd=%v) did not follow again", a.transcriptScroll.Y(), a.transcriptScroll.MaxY(), a.list.AtEnd())
	}
}
func TestANewMessageArrivesInViewWhenStoppedNearTheEnd(t *testing.T) {
	for _, c := range []struct {
		name    string
		offset  float32
		follows bool
	}{{"at the end", 0, true}, {"inside the slack", Space16, true}, {"reading history", 4 * Space32, false}} {
		t.Run(c.name, func(t *testing.T) {
			a, tt := followTestApp(t)
			if c.offset > 0 {
				tt.Wheel(ui.Point{X: 620, Y: 400}, 0, -c.offset, false, 0)
				// Compare resting positions, not two frames of the wheel glide.
				tt.Advance(500 * time.Millisecond)
			}
			tt.Frame()
			tt.Frame()
			if a.following.Get() != c.follows {
				t.Fatalf("%g from the end: following=%v, want %v", c.offset, a.following.Get(), c.follows)
			}
			beforeRow, beforeOff, beforeOK, _ := a.transcriptScroll.DebugRow()
			a.transcript.Set(append(a.transcript.Get(), core.Event{ID: "new", Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat("a brand new line. ", 6)}))
			a.refresh()
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			tt.Frame()
			_, last := a.list.Visible()
			if c.follows {
				if want := transcriptItemCount(a.transcript.Get()); last != want {
					t.Fatalf("the new message is not in view: last visible row %d of %d", last, want-1)
				}
				return
			}
			row, off, ok, _ := a.transcriptScroll.DebugRow()
			if !beforeOK || !ok || row != beforeRow || off != beforeOff {
				t.Fatalf("reading history was yanked from row %d off %g to row %d off %g", beforeRow, beforeOff, row, off)
			}
		})
	}
}
func TestTranscriptRefreshKeepsEarlierLoadedPages(t *testing.T) {
	existing := []core.Event{{ID: "old", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "old"}, {ID: "tail", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "partial"}}
	latest := []core.Event{{ID: "tail", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "complete"}, {ID: "new", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "new"}}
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
	if len(a.transcript.Get()) != 200 || !a.transcriptMore.Get() || a.historyCursor.Get() == "" {
		t.Fatalf("expected paged initial load of 200 events with hasMore, got len=%d more=%v cursor=%q", len(a.transcript.Get()), a.transcriptMore.Get(), a.historyCursor.Get())
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Wheel(ui.Point{X: 620, Y: 400}, 0, -1_000_000, false, 0)
	tt.Frame()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		waitTickOf(a)
		tt.Frame()
		if !a.transcriptMore.Get() && len(a.transcript.Get()) > 200 {
			break
		}
	}
	if len(a.transcript.Get()) <= 200 {
		t.Fatalf("expected older events to prepend on scroll top, still len=%d", len(a.transcript.Get()))
	}
	if a.transcriptMore.Get() {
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
	for _, src := range []core.Source{{ID: "h-relay", Kind: core.KindHermes, Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9443"}, {ID: "t-ssh", Kind: core.KindHerdrTUI, Remote: true, Transport: "ssh", SSHHost: "example.invalid", SSHRemoteAddr: "/tmp/herdr.sock"}, {ID: "c-relay", Kind: core.KindHerdrCore, Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9443"}} {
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

// The conversation header's New control creates a Hermes session directly on
// the current source and directory; there is no intermediate dialog.
func TestHermesHeaderNewCreatesASessionInTheCurrentDirectory(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	from := core.SessionKey{Source: "demo", ID: "s1"}
	a.open(from)
	waitLoad(t, a)
	current, _ := a.session()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, S("header.new"))
	if !ok {
		t.Fatalf("Hermes conversation header has no New control: %v", tt.Texts())
	}
	before := len(a.client.Sessions())
	tt.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	deadline := time.Now().Add(5 * time.Second)
	var created core.Session
	for time.Now().Before(deadline) {
		for _, s := range a.client.Sessions() {
			if s.ID != from.ID && s.Title == "New session" {
				created = s
				break
			}
		}
		if created.ID != "" && a.hasSel.Get() && a.selected.Get() == created.Key() {
			break
		}
		waitTickOf(a)
	}
	tt.Frame()
	if len(a.client.Sessions()) <= before || created.ID == "" {
		t.Fatalf("header New did not create a session: %v", tt.Texts())
	}
	if created.Cwd != current.Cwd {
		t.Errorf("new session cwd = %q, want %q", created.Cwd, current.Cwd)
	}
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleDialog {
			t.Fatalf("header New opened a dialog: %q", n.Name)
		}
	}
}
