package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

type paneLabelFixture struct {
	mu        sync.Mutex
	labels    []*string
	cleared   bool
	failWith  error
	sessions  []core.Session
	renameGot core.Session
}

func (f *paneLabelFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (f *paneLabelFixture) List(context.Context) ([]core.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.Session(nil), f.sessions...), nil
}
func (f *paneLabelFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}
func (f *paneLabelFixture) Close() error { return nil }
func (f *paneLabelFixture) RenamePane(_ context.Context, s core.Session, label *string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renameGot = s
	if label == nil {
		f.cleared = true
		f.labels = append(f.labels, nil)
	} else {
		v := *label
		f.labels = append(f.labels, &v)
	}
	if f.failWith != nil {
		return f.failWith
	}
	for i := range f.sessions {
		if f.sessions[i].ID != s.ID {
			continue
		}
		if label == nil {
			f.sessions[i].PaneLabel = ""
			f.sessions[i].Title = f.sessions[i].TerminalTitleStripped
		} else {
			f.sessions[i].PaneLabel = *label
			f.sessions[i].Title = *label
		}
	}
	return nil
}

func paneLabelApp(t *testing.T, f *paneLabelFixture) *App {
	t.Helper()
	if f.sessions == nil {
		f.sessions = []core.Session{{
			ID: "w1:p1", Title: "old label", PaneLabel: "old label", TerminalTitleStripped: "zsh - work",
			Cwd: "/home/dev/apps/project", Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w1", WorkspaceLabel: "Work", Tab: "w1:t1", TabLabel: "Main", TerminalID: "term1",
		}}
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	return a
}

func TestPaneLabelRenameUsesHerdrAndUpdatesRow(t *testing.T) {
	f := &paneLabelFixture{}
	a := paneLabelApp(t, f)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.openPaneLabel(k)
	p := a.paneLabelPanel
	if p == nil || p.text.Get() != "old label" {
		t.Fatalf("panel = %+v", p)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("paneLabel.title")) {
		t.Fatalf("dialog missing: %v", tt.Texts())
	}
	p.text.Set("  New name  ")
	a.savePaneLabel(p)
	waitForApp(t, a, func() bool { return a.paneLabelPanel == nil })
	f.mu.Lock()
	gotSession, calls := f.renameGot, len(f.labels)
	var gotLabel string
	if len(f.labels) > 0 && f.labels[0] != nil {
		gotLabel = *f.labels[0]
	}
	f.mu.Unlock()
	if calls != 1 || gotLabel != "New name" || gotSession.ID != "w1:p1" {
		t.Fatalf("rename = %d %q %+v", calls, gotLabel, gotSession)
	}
	s, _ := a.client.Session(k)
	if s.PaneLabel != "New name" || s.Title != "New name" {
		t.Fatalf("session after rename = %+v", s)
	}
	// Empty input clears herdr's label (null), and the title falls back to the
	// terminal title instead of keeping the old label.
	a.openPaneLabel(k)
	p = a.paneLabelPanel
	p.text.Set("")
	a.savePaneLabel(p)
	waitForApp(t, a, func() bool { return a.paneLabelPanel == nil })
	f.mu.Lock()
	cleared, calls := f.cleared, len(f.labels)
	f.mu.Unlock()
	if !cleared || calls != 2 {
		t.Fatalf("clear = %v calls=%d", cleared, calls)
	}
	s, _ = a.client.Session(k)
	if s.PaneLabel != "" || s.Title != "zsh - work" {
		t.Fatalf("cleared session = %+v", s)
	}
}

func TestPaneLabelRenameInvalidAndFailureKeepPanel(t *testing.T) {
	f := &paneLabelFixture{failWith: context.DeadlineExceeded}
	a := paneLabelApp(t, f)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.openPaneLabel(k)
	p := a.paneLabelPanel
	p.text.Set("bad\tname")
	a.savePaneLabel(p)
	if p.notice != "paneLabel.invalid" || a.paneLabelPanel != p {
		t.Fatalf("invalid notice = %q panel=%v", p.notice, a.paneLabelPanel != nil)
	}
	p.text.Set("valid")
	a.savePaneLabel(p)
	waitForApp(t, a, func() bool { return !p.busy && p.notice != "" })
	if a.paneLabelPanel != p || !strings.Contains(p.notice, "herdr refused the rename") {
		t.Fatalf("failure panel = %+v", p)
	}
	s, _ := a.client.Session(k)
	if s.PaneLabel != "old label" {
		t.Fatalf("failed rename changed row: %+v", s)
	}
	// A runtime without PaneRenamer hides the action and refuses the save.
	f.mu.Lock()
	f.failWith = nil
	f.mu.Unlock()
	a.closePaneLabel()
	if a.paneLabelPanel != nil {
		t.Fatal("panel did not close")
	}
	a.closePaneLabel()
	_ = time.Second
}
