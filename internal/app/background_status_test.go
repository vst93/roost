package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// A conversation whose turn ended while a background process or delegated
// subagent keeps running must not read as stopped. Hermes reports the turn as
// idle at once and only its live-work roster knows the work is alive, so the
// status that reaches the window is `background`: it sits in the running
// section, paints the running mark, and keeps an activity line in the
// transcript naming how much is still alive.
func TestBackgroundWorkShowsAsRunning(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)

	var key core.SessionKey
	for _, s := range a.client.Sessions() {
		if s.Status != core.StatusWorking && s.Pending == 0 {
			key = s.Key()
			break
		}
	}
	if key.ID == "" {
		t.Fatal("no quiet session in the fixture")
	}
	a.open(key)
	waitLoad(t, a)

	// The roster's answer: one background process, no subagent.
	a.client.Apply(core.Notice{
		Source: key.Source, Session: key.ID, Status: core.StatusBackground,
		Background: &core.BackgroundWork{Processes: 1},
	})

	s, ok := a.client.Session(key)
	if !ok || s.Status != core.StatusBackground {
		t.Fatalf("session status = %q, want %q", s.Status, core.StatusBackground)
	}
	if core.BucketOf(s.Status) != core.BucketWorking {
		t.Errorf("a background conversation landed in bucket %v, want the running section", core.BucketOf(s.Status))
	}
	if s.Background == nil || s.Background.Processes != 1 {
		t.Fatalf("background work = %+v, want one process", s.Background)
	}

	// The composer stays a Send: session.interrupt stops a turn, and there is
	// no turn to stop here.
	a.refresh()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.send")); !ok {
		t.Fatalf("a background conversation lost its send action: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); ok {
		t.Fatal("a background conversation offered Stop, which cannot stop a background process")
	}
	if !tt.HasText("background processes running: 1") && !tt.HasText(S("event.background")) {
		t.Errorf("the transcript has no background activity line: %v", tt.Texts())
	}

	// The sidebar row announces the state in words, not only in paint.
	row, ok := a.rowFor(key)
	if !ok {
		t.Fatal("the conversation is not in the sidebar")
	}
	if label := sidebarRowLabel(row, a.sourceName(row.Session.Source)); !strings.Contains(label, S("status.background")) {
		t.Errorf("sidebar row label = %q, want it to name the background state", label)
	}

	// The process exits. The roster's next read says so with an empty count,
	// and the row returns to quiet.
	a.client.Apply(core.Notice{
		Source: key.Source, Session: key.ID, Status: core.StatusIdle,
		Background: &core.BackgroundWork{},
	})
	s, _ = a.client.Session(key)
	if s.Status == core.StatusBackground || s.Background != nil {
		t.Fatalf("after the process exited: status = %q work = %+v, want quiet", s.Status, s.Background)
	}
}

// The phone's session list is the same row contract: a conversation with
// background work must show the running mark and announce the state there too,
// not only on the desktop sidebar.
func TestBackgroundWorkShowsOnPhoneSessionList(t *testing.T) {
	a := phoneApp(t, "ios")
	t.Cleanup(a.client.Close)
	key := a.selected.Peek()
	a.client.Apply(core.Notice{
		Source: key.Source, Session: key.ID, Status: core.StatusBackground,
		Background: &core.BackgroundWork{Processes: 2},
	})
	a.refresh()

	row, ok := a.rowFor(key)
	if !ok {
		t.Fatal("the conversation is not in the phone list")
	}
	if !strings.Contains(sidebarRowLabel(row, a.sourceName(row.Session.Source)), S("status.background")) {
		t.Errorf("phone row label missed the background state: %q", sidebarRowLabel(row, a.sourceName(row.Session.Source)))
	}
	if !strings.Contains(row.Meta, "2") {
		t.Errorf("phone row meta = %q, want it to say how much is running", row.Meta)
	}
	// The transcript keeps an activity line while the work is alive, and the
	// composer names it in the placeholder instead of claiming a turn runs.
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); ok {
		t.Fatal("the phone offered Stop for work that is not a turn")
	}
	texts := tt.Texts()
	if !tt.HasText("background processes running: 2") && !tt.HasText(S("event.background")) {
		t.Errorf("the phone transcript has no background activity line: %v", texts)
	}
}
