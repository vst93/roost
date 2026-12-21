package app

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type splitLimitFixture struct {
	workspaceFixture
	panes int
	mu    sync.Mutex
	cuts  []adapter.SplitDirection
}

func (f *splitLimitFixture) List(context.Context) ([]core.Session, error) {
	out := make([]core.Session, 0, f.panes)
	for i := 1; i <= f.panes; i++ {
		out = append(out, core.Session{
			ID: fmt.Sprintf("w1:p%d", i), Title: fmt.Sprintf("shell %d", i),
			Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w1", WorkspaceLabel: "Roost", WorkspaceOrder: 1,
			Tab: "w1:t1", TabLabel: "Screen", TabOrder: 1,
			TerminalID: fmt.Sprintf("term%d", i), TerminalOnly: true,
		})
	}
	return out, nil
}

func (f *splitLimitFixture) SplitPane(_ context.Context, _ core.Session, dir adapter.SplitDirection) (string, error) {
	f.mu.Lock()
	f.cuts = append(f.cuts, dir)
	f.mu.Unlock()
	return "w1:p99", nil
}

func (f *splitLimitFixture) cutsMade() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.cuts)
}

// A screen holds at most maxScreenPanes panes across both directions: before
// the limit both split buttons work, and at it both are disabled and no cut is
// sent to the runtime.
func TestSplitLimitDisablesTheSplitButtons(t *testing.T) {
	for _, tc := range []struct {
		panes  int
		locked bool
	}{
		{panes: maxScreenPanes - 1, locked: false},
		{panes: maxScreenPanes, locked: true},
	} {
		t.Run(fmt.Sprintf("%d panes", tc.panes), func(t *testing.T) {
			a := newTestNoSource(t)
			t.Cleanup(a.client.Close)
			t.Cleanup(a.closeTerminal)
			f := &splitLimitFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}, panes: tc.panes}
			a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
				return f, nil
			})
			waitSessions(t, a)
			k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
			a.open(k)
			waitLoad(t, a)
			a.openTerminal()
			waitTerminal(t, a)
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			tt.Frame()
			for _, label := range []string{S("pane.splitRight"), S("pane.splitDown")} {
				btn, ok := tt.AccessByRole(ui.RoleButton, label)
				if !ok {
					t.Fatalf("no %q button: %v", label, tt.Texts())
				}
				if btn.Disabled != tc.locked {
					t.Errorf("%q disabled=%v, want %v", label, btn.Disabled, tc.locked)
				}
			}
			if !tc.locked {
				return
			}
			s, ok := a.client.Session(k)
			if !ok {
				t.Fatal("no session")
			}
			a.splitPane(s, adapter.SplitRight)
			waitTickOf(a)
			time.Sleep(10 * time.Millisecond)
			if n := f.cutsMade(); n != 0 {
				t.Errorf("a split past the limit asked the runtime for %d cuts", n)
			}
			if a.splittingPane {
				t.Error("a refused split stayed in flight")
			}
		})
	}
}
