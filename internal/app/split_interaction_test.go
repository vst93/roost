package app

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// splitRightFixture is a herdr runtime with a two-pane left/right screen and a
// keyboard path, so the split deck is exercised with real native terminal views.
type splitResizeCall struct {
	pane      string
	direction adapter.SplitResizeDirection
	amount    float64
}

type splitRightFixture struct {
	workspaceFixture
	mu      sync.Mutex
	split   bool
	down    bool
	closed  string
	ratio   float64
	resizes []splitResizeCall
	sent    chan string
}

func (f *splitRightFixture) List(context.Context) ([]core.Session, error) {
	f.mu.Lock()
	split, closed := f.split, f.closed
	f.mu.Unlock()
	out := []core.Session{{
		ID: "w1:p1", Title: "first shell", Status: core.StatusIdle, Runtime: "tui",
		Workspace: "w1", WorkspaceLabel: "Roost", WorkspaceOrder: 1,
		Tab: "w1:t1", TabLabel: "Screen", TabOrder: 1, TerminalID: "term1", TerminalOnly: true,
	}}
	if split {
		out = append(out, core.Session{
			ID: "w1:p2", Title: "second shell", Status: core.StatusIdle, Runtime: "tui",
			Workspace: "w1", WorkspaceLabel: "Roost", WorkspaceOrder: 1,
			Tab: "w1:t1", TabLabel: "Screen", TabOrder: 1, TerminalID: "term2", TerminalOnly: true,
		})
	}
	if closed != "" {
		out = slices.DeleteFunc(out, func(s core.Session) bool { return s.ID == closed })
	}
	return out, nil
}

func (f *splitRightFixture) CloseSession(_ context.Context, s core.Session) error {
	f.mu.Lock()
	f.closed = s.ID
	f.mu.Unlock()
	return nil
}

func (f *splitRightFixture) ReadScreen(_ context.Context, pane string) (adapter.Screen, error) {
	text := "prompt " + pane
	return adapter.Screen{Target: pane, Workspace: "w1", Tab: "w1:t1", Text: text, ANSI: "\x1b[36m" + text + "\x1b[0m"}, nil
}

func (f *splitRightFixture) SplitPane(_ context.Context, s core.Session, _ adapter.SplitDirection) (string, error) {
	f.mu.Lock()
	f.split = true
	f.mu.Unlock()
	return "w1:p2", nil
}

func (f *splitRightFixture) layoutLocked(s core.Session) adapter.Layout {
	layout := adapter.Layout{
		Workspace: "w1", Tab: "w1:t1", Area: adapter.LayoutRect{X: 0, Y: 0, W: 100, H: 40},
		FocusedPaneID: s.ID,
	}
	if !f.split || f.closed != "" {
		remaining := s.ID
		if remaining == f.closed || remaining == "" {
			if f.closed == "w1:p2" {
				remaining = "w1:p1"
			} else {
				remaining = "w1:p2"
			}
		}
		layout.FocusedPaneID = remaining
		layout.Panes = []adapter.LayoutPane{{ID: remaining, Rect: adapter.LayoutRect{W: 100, H: 40}, Focused: true}}
		return layout
	}
	ratio := f.ratio
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.5
	}
	if f.down {
		first := int(ratio*40 + 0.5)
		layout.Panes = []adapter.LayoutPane{
			{ID: "w1:p1", Rect: adapter.LayoutRect{X: 0, Y: 0, W: 100, H: first}},
			{ID: "w1:p2", Rect: adapter.LayoutRect{X: 0, Y: first, W: 100, H: 40 - first}, Focused: true},
		}
		layout.Splits = []adapter.LayoutSplit{{ID: "s1", Direction: "down", Ratio: ratio, Rect: adapter.LayoutRect{W: 100, H: 40}}}
		return layout
	}
	first := int(ratio*100 + 0.5)
	layout.Panes = []adapter.LayoutPane{
		{ID: "w1:p1", Rect: adapter.LayoutRect{X: 0, Y: 0, W: first, H: 40}},
		{ID: "w1:p2", Rect: adapter.LayoutRect{X: first, Y: 0, W: 100 - first, H: 40}, Focused: true},
	}
	layout.Splits = []adapter.LayoutSplit{{ID: "s1", Direction: "right", Ratio: ratio, Rect: adapter.LayoutRect{W: 100, H: 40}}}
	return layout
}

func (f *splitRightFixture) Layout(_ context.Context, s core.Session) (adapter.Layout, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.layoutLocked(s), nil
}

func (f *splitRightFixture) ResizeSplit(_ context.Context, s core.Session, dir adapter.SplitResizeDirection, amount float64) (adapter.Layout, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resizes = append(f.resizes, splitResizeCall{pane: s.ID, direction: dir, amount: amount})
	ratio := f.ratio
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.5
	}
	switch dir {
	case adapter.SplitResizeRight, adapter.SplitResizeDown:
		ratio += amount
	case adapter.SplitResizeLeft, adapter.SplitResizeUp:
		ratio -= amount
	}
	if ratio < 0.1 {
		ratio = 0.1
	}
	if ratio > 0.9 {
		ratio = 0.9
	}
	f.ratio = ratio
	return f.layoutLocked(s), nil
}

func (f *splitRightFixture) resizeCalls() []splitResizeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]splitResizeCall(nil), f.resizes...)
}

func (f *splitRightFixture) SendTerminalKeys(_ context.Context, pane core.Session, text string, keys ...string) error {
	f.sent <- pane.ID + ":" + text + ":" + strings.Join(keys, ",")
	return nil
}

// ResizeTerminal + SendTerminalBytes make this a raw-input runtime, as herdr is:
// the terminal emulator's bytes are sent to the pane's own control stream.
func (f *splitRightFixture) ResizeTerminal(context.Context, core.Session, int, int, int, int) error {
	return nil
}

func (f *splitRightFixture) SendTerminalBytes(_ context.Context, pane core.Session, data []byte) error {
	f.sent <- pane.ID + ":" + string(data) + ":"
	return nil
}

func attachSplitRightFixture(t *testing.T, a *App) *splitRightFixture {
	t.Helper()
	f := &splitRightFixture{ratio: 0.5, sent: make(chan string, 8)}
	if f.workspaceFixture.sent == nil {
		f.workspaceFixture.sent = make(chan string, 8)
	}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	return f
}

// Clicking either half of a split screen focuses that pane's terminal, keeps
// both grids mounted, and routes typed keys to the pane that was clicked.
func TestClickingAPaneFocusesItsTerminal(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := attachSplitRightFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	s, _ := a.client.Session(k)
	a.splitPane(s, adapter.SplitRight)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	for _, id := range []string{"w1:p1", "w1:p2"} {
		key := core.SessionKey{Source: "herdr", ID: id}
		waitForApp(t, a, func() bool { return a.terms[key] != nil && !a.terms[key].readAt.IsZero() && a.terms[key].native != nil })
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	if containsText(tt.Texts(), S("pane.focusTile")) {
		t.Fatalf("a split tile still draws a heading: %v", tt.Texts())
	}
	for _, ref := range tt.Untracked() {
		if strings.HasPrefix(ref, "github.com/vst93/roost") {
			t.Errorf("signal read outside a binding: %s", ref)
		}
	}
	if s := tt.StaticEffects(); len(s) > 0 {
		t.Errorf("watches that read no signal: %v", s)
	}
	// A left/right split lays the two terminal grids side by side and each is
	// sized for its half of the screen, not zero or full-width.
	var grids []ui.Rect
	for _, n := range tt.Access().Nodes {
		if n.Label == S("terminal.grid") {
			grids = append(grids, ui.Rect{X: float32(n.Bounds.X), Y: float32(n.Bounds.Y), W: float32(n.Bounds.W), H: float32(n.Bounds.H)})
		}
	}
	if len(grids) != 2 {
		t.Fatalf("found %d terminal grids, want 2", len(grids))
	}
	if grids[0].X >= grids[1].X || grids[0].Y != grids[1].Y || grids[0].W <= 0 || grids[1].W <= 0 || grids[0].H <= 0 || grids[1].H <= 0 {
		t.Fatalf("split grids are not side by side: %+v %+v", grids[0], grids[1])
	}

	waitType := func(pane, typed string) {
		t.Helper()
		tt.Type(typed)
		tt.Frame()
		want := pane + ":" + typed + ":"
		select {
		case got := <-f.sent:
			if got != want {
				t.Fatalf("typed %q went to %q, want %q", typed, got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("typing in pane %s sent nothing", pane)
		}
	}
	// The newly split pane has the keyboard without another click, and its raw
	// bytes reach that pane.
	if a.term == nil || a.term.key.ID != "w1:p2" {
		t.Fatalf("new pane is not focused: %+v", a.term)
	}
	p2 := a.terms[core.SessionKey{Source: "herdr", ID: "w1:p2"}]
	if p2 == nil || !p2.native.grid.Focused() || !p2.nativeFocused {
		t.Fatalf("new pane's terminal grid is not focused (focused=%v)", p2 != nil && p2.nativeFocused)
	}
	waitType("w1:p2", "z")

	p1 := a.terms[core.SessionKey{Source: "herdr", ID: "w1:p1"}]
	p1Grid, p2Grid := p1.native.grid.ID(), p2.native.grid.ID()
	clickPane := func(index int, pane string, typed string) {
		t.Helper()
		g := grids[index]
		tt.ClickAt(ui.Point{X: g.X + g.W/2, Y: g.Y + g.H/2})
		a.drainPending()
		tt.Frame()
		if a.term == nil || a.term.key.ID != pane {
			t.Fatalf("clicking pane %d focused %+v, want %s", index+1, a.term, pane)
		}
		p := a.terms[core.SessionKey{Source: "herdr", ID: pane}]
		if p == nil || !p.native.grid.Focused() || !p.nativeFocused {
			t.Fatalf("clicking pane %d did not focus its terminal grid", index+1)
		}
		// Switching panes focuses the other terminal without remaking the page
		// or the grids, so the window does not flash.
		if p1.native.grid.ID() != p1Grid || p2.native.grid.ID() != p2Grid || !p1.native.grid.Valid() || !p2.native.grid.Valid() {
			t.Fatalf("switching to pane %d remade the terminal grids", index+1)
		}
		waitType(pane, typed)
	}
	clickPane(0, "w1:p1", "a")
	tt.Frame()
	clickPane(1, "w1:p2", "b")
}

// Dragging the seam between two split panes previews the new ratio and asks the
// runtime for it on release: the first side grows by what the second gives up.
func TestDraggingSplitDividerResizesBothSides(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	for _, tc := range []struct {
		name string
		down bool
		axis int // 0 horizontal, 1 vertical
		move float32
		grow adapter.SplitResizeDirection
		back adapter.SplitResizeDirection
		tail string
	}{
		{"side by side", false, 0, 120, adapter.SplitResizeRight, adapter.SplitResizeLeft, "w1:p2"},
		{"stacked", true, 1, 80, adapter.SplitResizeDown, adapter.SplitResizeUp, "w1:p2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestNoSource(t)
			t.Cleanup(a.client.Close)
			t.Cleanup(a.closeTerminal)
			f := attachSplitRightFixture(t, a)
			f.down = tc.down
			a.setInventory(inventoryHerdr)
			k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
			a.open(k)
			waitLoad(t, a)
			a.openTerminal()
			waitTerminal(t, a)
			s, _ := a.client.Session(k)
			dir := adapter.SplitRight
			if tc.down {
				dir = adapter.SplitDown
			}
			a.splitPane(s, dir)
			waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
			for _, id := range []string{"w1:p1", "w1:p2"} {
				key := core.SessionKey{Source: "herdr", ID: id}
				waitForApp(t, a, func() bool {
					p := a.terms[key]
					return p != nil && !p.readAt.IsZero() && p.native != nil
				})
			}
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			tt.Frame()
			gridBounds := func() []ui.Rect {
				var out []ui.Rect
				for _, n := range tt.Access().Nodes {
					if n.Label == S("terminal.grid") {
						out = append(out, ui.Rect{X: float32(n.Bounds.X), Y: float32(n.Bounds.Y), W: float32(n.Bounds.W), H: float32(n.Bounds.H)})
					}
				}
				return out
			}
			before := gridBounds()
			if len(before) != 2 {
				t.Fatalf("grids = %d, want 2", len(before))
			}
			p1 := a.terms[core.SessionKey{Source: "herdr", ID: "w1:p1"}]
			p2 := a.terms[core.SessionKey{Source: "herdr", ID: "w1:p2"}]
			grid1, grid2 := p1.native.grid.ID(), p2.native.grid.ID()
			handle, ok := tt.AccessByRole(ui.RoleSeparator, S("pane.resizeHandle"))
			if !ok {
				t.Fatalf("no resize divider: %v", tt.Texts())
			}
			start := ui.Point{X: handle.Bounds.X + handle.Bounds.W/2, Y: handle.Bounds.Y + handle.Bounds.H/2}
			end := start
			if tc.axis == 0 {
				end.X += tc.move
			} else {
				end.Y += tc.move
			}
			tt.Drag(start, end)
			waitForApp(t, a, func() bool { return len(f.resizeCalls()) == 1 && !a.splitDrag.pending && !a.splitDrag.active })
			a.drainPending()
			tt.Frame()
			calls := f.resizeCalls()
			if calls[0].pane != "w1:p1" || calls[0].direction != tc.grow || calls[0].amount <= 0 {
				t.Fatalf("resize call = %+v, want pane w1:p1 growing %v", calls[0], tc.grow)
			}
			if r := a.termLayout.Splits[0].Ratio; r <= 0.5 {
				t.Fatalf("layout ratio = %g, want above 0.5", r)
			}
			after := gridBounds()
			if len(after) != 2 {
				t.Fatalf("%s: grids after drag = %d, want 2", tc.name, len(after))
			}
			if tc.axis == 0 {
				if after[0].W <= before[0].W || after[1].W >= before[1].W || after[0].H != before[0].H || after[1].H != before[1].H {
					t.Fatalf("%s: bounds before %+v after %+v, want first wider and second narrower", tc.name, before, after)
				}
			} else {
				if after[0].H <= before[0].H || after[1].H >= before[1].H || after[0].W != before[0].W || after[1].W != before[1].W {
					t.Fatalf("%s: bounds before %+v after %+v, want first taller and second shorter", tc.name, before, after)
				}
			}
			if p1.native.grid.ID() != grid1 || p2.native.grid.ID() != grid2 || !p1.native.grid.Valid() || !p2.native.grid.Valid() {
				t.Fatal("resizing remade the terminal grids")
			}

			// Dragging the other way shrinks the first side by growing the second.
			handle, ok = tt.AccessByRole(ui.RoleSeparator, S("pane.resizeHandle"))
			if !ok {
				t.Fatal("no resize divider after the first drag")
			}
			start = ui.Point{X: handle.Bounds.X + handle.Bounds.W/2, Y: handle.Bounds.Y + handle.Bounds.H/2}
			end = start
			if tc.axis == 0 {
				end.X -= tc.move
			} else {
				end.Y -= tc.move
			}
			tt.Drag(start, end)
			waitForApp(t, a, func() bool { return len(f.resizeCalls()) == 2 && !a.splitDrag.pending && !a.splitDrag.active })
			a.drainPending()
			tt.Frame()
			calls = f.resizeCalls()
			if calls[1].pane != tc.tail || calls[1].direction != tc.back || calls[1].amount <= 0 {
				t.Fatalf("second resize call = %+v, want pane %s growing %v", calls[1], tc.tail, tc.back)
			}
		})
	}
}
