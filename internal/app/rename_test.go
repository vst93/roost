package app

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

type renameFixture struct {
	mu        sync.Mutex
	titles    []string
	hermes    bool
	failWith  error
	sessions  []core.Session
	renameGot core.Session
}

func (f *renameFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (f *renameFixture) List(context.Context) ([]core.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.Session(nil), f.sessions...), nil
}
func (f *renameFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}
func (f *renameFixture) Close() error { return nil }

// RenameSession is the service-side rename: a herdr label (empty clears it) or
// a Hermes title.
func (f *renameFixture) RenameSession(_ context.Context, s core.Session, title string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renameGot = s
	f.titles = append(f.titles, title)
	if f.failWith != nil {
		return f.failWith
	}
	for i := range f.sessions {
		if f.sessions[i].ID != s.ID {
			continue
		}
		if f.hermes {
			f.sessions[i].Title = title
		} else if title == "" {
			f.sessions[i].PaneLabel = ""
			f.sessions[i].Title = f.sessions[i].TerminalTitleStripped
		} else {
			f.sessions[i].PaneLabel = title
			f.sessions[i].Title = title
		}
	}
	return nil
}

func renameApp(t *testing.T, f *renameFixture) *App {
	t.Helper()
	kind := core.KindHerdrTUI
	if f.hermes {
		kind = core.KindHermes
	}
	if f.sessions == nil {
		if f.hermes {
			f.sessions = []core.Session{{ID: "conv-1", Title: "Old title", Status: core.StatusIdle}}
		} else {
			f.sessions = []core.Session{{
				ID: "w1:p1", Title: "old label", PaneLabel: "old label", TerminalTitleStripped: "zsh - work",
				Cwd: "/home/dev/apps/project", Status: core.StatusIdle, Runtime: "tui",
				Workspace: "w1", WorkspaceLabel: "Work", Tab: "w1:t1", TabLabel: "Main", TerminalID: "term1",
			}}
		}
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	src := core.Source{ID: "src1", Kind: kind, Name: "Local source"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	return a
}

func TestRenameUsesHerdrLabelAndUpdatesRow(t *testing.T) {
	f := &renameFixture{}
	a := renameApp(t, f)
	k := core.SessionKey{Source: "src1", ID: "w1:p1"}
	a.openRename(k)
	p := a.renamePanel
	if p == nil || p.text.Get() != "old label" {
		t.Fatalf("panel = %+v", p)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("rename.title")) {
		t.Fatalf("dialog missing: %v", tt.Texts())
	}
	p.text.Set("  New name  ")
	a.saveRename(p)
	waitForApp(t, a, func() bool { return a.renamePanel == nil })
	f.mu.Lock()
	gotSession, calls := f.renameGot, len(f.titles)
	gotTitle := ""
	if calls > 0 {
		gotTitle = f.titles[0]
	}
	f.mu.Unlock()
	if calls != 1 || gotTitle != "New name" || gotSession.ID != "w1:p1" {
		t.Fatalf("rename = %d %q %+v", calls, gotTitle, gotSession)
	}
	s, _ := a.client.Session(k)
	if s.PaneLabel != "New name" || s.Title != "New name" {
		t.Fatalf("session after rename = %+v", s)
	}
	// Empty input clears herdr's label, and the title falls back to the
	// terminal title instead of keeping the old label.
	a.openRename(k)
	p = a.renamePanel
	p.text.Set("")
	a.saveRename(p)
	waitForApp(t, a, func() bool { return a.renamePanel == nil })
	f.mu.Lock()
	calls = len(f.titles)
	cleared := calls > 0 && f.titles[calls-1] == ""
	f.mu.Unlock()
	if !cleared || calls != 2 {
		t.Fatalf("clear = %v calls=%d", cleared, calls)
	}
	s, _ = a.client.Session(k)
	if s.PaneLabel != "" || s.Title != "zsh - work" {
		t.Fatalf("cleared session = %+v", s)
	}
}

func TestRenameHermesSetsServiceTitle(t *testing.T) {
	f := &renameFixture{hermes: true}
	a := renameApp(t, f)
	k := core.SessionKey{Source: "src1", ID: "conv-1"}
	a.openRename(k)
	p := a.renamePanel
	if p == nil || p.text.Get() != "Old title" {
		t.Fatalf("panel = %+v", p)
	}
	// Hermes titles cannot be cleared: an empty name is refused before the
	// service is asked.
	p.text.Set("   ")
	a.saveRename(p)
	if p.notice != "rename.emptyTitle" || a.renamePanel != p {
		t.Fatalf("empty title notice = %q", p.notice)
	}
	f.mu.Lock()
	calls := len(f.titles)
	f.mu.Unlock()
	if calls != 0 {
		t.Fatalf("empty title reached the service: %d calls", calls)
	}
	p.text.Set("Renamed by roost")
	a.saveRename(p)
	waitForApp(t, a, func() bool { return a.renamePanel == nil })
	f.mu.Lock()
	calls, got := len(f.titles), f.titles[len(f.titles)-1]
	f.mu.Unlock()
	if calls != 1 || got != "Renamed by roost" {
		t.Fatalf("rename = %d %q", calls, got)
	}
	s, _ := a.client.Session(k)
	if s.Title != "Renamed by roost" {
		t.Fatalf("session after rename = %+v", s)
	}
}

func TestRenameInvalidAndFailureKeepPanel(t *testing.T) {
	f := &renameFixture{failWith: context.DeadlineExceeded}
	a := renameApp(t, f)
	k := core.SessionKey{Source: "src1", ID: "w1:p1"}
	a.openRename(k)
	p := a.renamePanel
	p.text.Set("bad\tname")
	a.saveRename(p)
	if p.notice != "rename.invalid" || a.renamePanel != p {
		t.Fatalf("invalid notice = %q panel=%v", p.notice, a.renamePanel != nil)
	}
	p.text.Set("valid")
	a.saveRename(p)
	waitForApp(t, a, func() bool { return !p.busy && p.notice != "" })
	if a.renamePanel != p || !strings.Contains(p.notice, "refused") {
		t.Fatalf("failure panel = %+v", p)
	}
	s, _ := a.client.Session(k)
	if s.PaneLabel != "old label" {
		t.Fatalf("failed rename changed row: %+v", s)
	}
	f.mu.Lock()
	f.failWith = nil
	f.mu.Unlock()
	a.closeRename()
	if a.renamePanel != nil {
		t.Fatal("panel did not close")
	}
	a.closeRename()
}

// A source whose runtime has no rename protocol — the saved history readers,
// for instance — offers no rename at all.
func TestRenameHiddenForSourceWithoutProtocol(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	for _, s := range a.client.Sessions() {
		if a.sessionRenamer(s.Source) != nil {
			continue
		}
		return
	}
	t.Fatal("every fixture source supports renaming; the test cannot see a hidden action")
}
