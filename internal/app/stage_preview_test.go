package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func stagePreviewPane(id string) *termPane {
	return &termPane{
		key:    core.SessionKey{Source: "herdr", ID: id},
		pane:   core.Session{ID: id, Source: "herdr", Title: id, TerminalOnly: true},
		screen: adapter.Screen{Text: "text " + id},
	}
}

// The stage preview rebuilds at most once per stagePreviewTTL, then refreshes
// once the window has passed.
func TestStagePreviewCachesWithinTheWindow(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	p := stagePreviewPane("w1:p1")
	calls := 0
	old := stagePreviewTextFn
	stagePreviewTextFn = func(tp *termPane) string {
		calls++
		return strings.Repeat("x", calls)
	}
	t.Cleanup(func() { stagePreviewTextFn = old })
	start := time.Now()
	first := a.stagePreviewText(p, start)
	if calls != 1 {
		t.Fatalf("first call rebuilt %d times, want 1", calls)
	}
	if got := a.stagePreviewText(p, start.Add(stagePreviewTTL-time.Millisecond)); got != first {
		t.Fatalf("cached text = %q, want %q", got, first)
	}
	if calls != 1 {
		t.Fatalf("repeat inside the window rebuilt %d times, want 1", calls)
	}
	next := a.stagePreviewText(p, start.Add(stagePreviewTTL))
	if calls != 2 {
		t.Fatalf("expired call rebuilt %d times, want 2", calls)
	}
	if next == first {
		t.Fatalf("expired preview kept stale text %q", next)
	}
}

// The preview clock only advances while the switcher is open.
func TestStagePreviewTickRunsOnlyWithTheStageOpen(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	a.ensureMobileDeckStage().Set(true)
	base := stageTick.Peek()
	if got := a.stagePreviewTick(); got < base {
		t.Fatalf("tick went backwards: %d < %d", got, base)
	}
	waitForApp(t, a, func() bool { return stageTick.Peek() > base })
	a.mobileDeckStage.Set(false)
	a.drainPending()
	stopped := stageTick.Peek()
	time.Sleep(stagePreviewTTL + 120*time.Millisecond)
	a.drainPending()
	if got := stageTick.Peek(); got != stopped {
		t.Fatalf("tick advanced after the stage closed: %d -> %d", stopped, got)
	}
}

// longStageDeckFixture is a herdr source whose tab grows one pane per split,
// so the switcher can be rendered with eight cards.
type longStageDeckFixture struct {
	*splitScreenFixture
	count int
}

func stageDeckID(i int) string { return "w1:p" + string(rune('0'+i)) }

func (f *longStageDeckFixture) List(context.Context) ([]core.Session, error) {
	f.mu.Lock()
	n := f.count
	f.mu.Unlock()
	if n < 1 {
		n = 1
	}
	out := make([]core.Session, 0, n)
	for i := 1; i <= n; i++ {
		id := stageDeckID(i)
		out = append(out, core.Session{
			ID: id, Title: "pane " + id, Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w1", WorkspaceLabel: "Roost", WorkspaceOrder: 1,
			Tab: "w1:t1", TabLabel: "Screen", TabOrder: 1, TerminalID: "term" + id,
			TerminalOnly: true,
		})
	}
	return out, nil
}

func (f *longStageDeckFixture) SplitPane(_ context.Context, s core.Session, _ adapter.SplitDirection) (string, error) {
	f.mu.Lock()
	if f.count < 1 {
		f.count = 1
	}
	if f.count < 8 {
		f.count++
	}
	n := f.count
	f.mu.Unlock()
	return stageDeckID(n), nil
}

func (f *longStageDeckFixture) Layout(_ context.Context, s core.Session) (adapter.Layout, error) {
	f.mu.Lock()
	n := f.count
	f.mu.Unlock()
	if n < 1 {
		n = 1
	}
	const pw, total = 100, 1000
	layout := adapter.Layout{
		Workspace: "w1", Tab: "w1:t1", Area: adapter.LayoutRect{X: 0, Y: 0, W: total, H: 40},
		FocusedPaneID: s.ID,
	}
	for i := 1; i <= n; i++ {
		layout.Panes = append(layout.Panes, adapter.LayoutPane{
			ID: stageDeckID(i), Rect: adapter.LayoutRect{X: pw * (i - 1), Y: 0, W: pw, H: 40},
		})
	}
	for i := 1; i < n; i++ {
		layout.Splits = append(layout.Splits, adapter.LayoutSplit{
			ID: "s" + string(rune('0'+i)), Direction: "right", Ratio: 0.5,
			Rect: adapter.LayoutRect{X: pw * (i - 1), Y: 0, W: total - pw*(i-1), H: 40},
		})
	}
	return layout, nil
}

func attachLongStageDeck(t *testing.T, a *App) *longStageDeckFixture {
	t.Helper()
	base := &splitScreenFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}
	f := &longStageDeckFixture{splitScreenFixture: base, count: 8}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	return f
}

// An eight pane deck renders every card and its preview without panicking.
func TestStageRendersEightPaneDeck(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachLongStageDeck(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	waitForApp(t, a, func() bool {
		panes := a.mobileDeckPanes()
		if len(panes) < 8 || !a.deckActive() {
			return false
		}
		for _, p := range panes {
			if p.readAt.IsZero() {
				return false
			}
		}
		return true
	})
	a.openMobileDeckStage()
	if !a.mobileDeckStageOpen() {
		t.Fatal("switcher did not open")
	}
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	panes := a.mobileDeckPanes()
	cards := 0
	for _, p := range panes {
		if tt.HasText("pane " + p.key.ID) {
			cards++
		}
	}
	if cards != 8 {
		t.Fatalf("stage drew %d card labels, want 8: %v", cards, tt.Texts())
	}
}
