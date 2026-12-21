package app

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// A herdr tab is one screen, and its split layout is the runtime's: the panes
// and splits come from `pane.layout` with their rectangles in terminal cells.
// This file turns that geometry into the nested rows and columns the window
// draws, and draws each pane as its own terminal view.

type screenNode struct {
	paneID string
	split  *adapter.LayoutSplit
	first  *screenNode
	second *screenNode
	weight float32
}

type screenItem struct {
	rect   adapter.LayoutRect
	paneID string
	split  *adapter.LayoutSplit
}

func rectEqual(a, b adapter.LayoutRect) bool {
	return a.X == b.X && a.Y == b.Y && a.W == b.W && a.H == b.H
}

func rectContains(outer, inner adapter.LayoutRect) bool {
	return inner.X >= outer.X && inner.Y >= outer.Y &&
		inner.X+inner.W <= outer.X+outer.W && inner.Y+inner.H <= outer.Y+outer.H
}

// buildScreenTree reconstructs the split tree from the flat panes and splits.
// A child is a pane or split strictly inside its parent and not inside another
// split of that parent; the two children are ordered along the split's
// direction, and their sizes are the weights the flex rows and columns use.
func buildScreenTree(layout adapter.Layout) *screenNode {
	if len(layout.Panes) == 0 {
		return nil
	}
	var build func(r adapter.LayoutRect, paneID string) *screenNode
	build = func(r adapter.LayoutRect, paneID string) *screenNode {
		if paneID != "" {
			return &screenNode{paneID: paneID, weight: float32(max(r.W, 1))}
		}
		var split *adapter.LayoutSplit
		for i := range layout.Splits {
			if rectEqual(layout.Splits[i].Rect, r) {
				split = &layout.Splits[i]
				break
			}
		}
		var cand []screenItem
		for _, p := range layout.Panes {
			if p.Rect.W > 0 && p.Rect.H > 0 && !rectEqual(p.Rect, r) && rectContains(r, p.Rect) {
				cand = append(cand, screenItem{rect: p.Rect, paneID: p.ID})
			}
		}
		for i := range layout.Splits {
			s := &layout.Splits[i]
			if s.Rect.W > 0 && s.Rect.H > 0 && !rectEqual(s.Rect, r) && rectContains(r, s.Rect) {
				cand = append(cand, screenItem{rect: s.Rect, split: s})
			}
		}
		var direct []screenItem
		for _, it := range cand {
			nested := false
			for _, other := range cand {
				if other.split == nil || rectEqual(other.rect, it.rect) {
					continue
				}
				if rectContains(other.rect, it.rect) && !rectEqual(other.rect, it.rect) {
					nested = true
					break
				}
			}
			if !nested {
				direct = append(direct, it)
			}
		}
		if len(direct) != 2 {
			return nil
		}
		dir := "right"
		if split != nil {
			dir = split.Direction
		}
		sort.SliceStable(direct, func(i, j int) bool {
			if dir == "down" {
				return direct[i].rect.Y < direct[j].rect.Y
			}
			return direct[i].rect.X < direct[j].rect.X
		})
		first := build(direct[0].rect, direct[0].paneID)
		second := build(direct[1].rect, direct[1].paneID)
		if first == nil || second == nil {
			return nil
		}
		node := &screenNode{split: split, first: first, second: second}
		if dir == "down" {
			node.weight = float32(max(direct[0].rect.H+direct[1].rect.H, 1))
			first.weight = float32(max(direct[0].rect.H, 1))
			second.weight = float32(max(direct[1].rect.H, 1))
		} else {
			node.weight = float32(max(direct[0].rect.W+direct[1].rect.W, 1))
			first.weight = float32(max(direct[0].rect.W, 1))
			second.weight = float32(max(direct[1].rect.W, 1))
		}
		return node
	}
	for _, p := range layout.Panes {
		if rectEqual(p.Rect, layout.Area) {
			return &screenNode{paneID: p.ID, weight: 1}
		}
	}
	if root := build(layout.Area, ""); root != nil {
		return root
	}
	// A runtime whose area does not line up exactly: use the one split that
	// holds every other item, or the single pane.
	for i := range layout.Splits {
		s := layout.Splits[i]
		holds := true
		for _, p := range layout.Panes {
			if !rectContains(s.Rect, p.Rect) {
				holds = false
				break
			}
		}
		if holds {
			return build(s.Rect, "")
		}
	}
	if len(layout.Panes) == 1 {
		return &screenNode{paneID: layout.Panes[0].ID, weight: 1}
	}
	return nil
}

// screenTree is the open screen's split tree, when the terminal shows a tab with
// more than one pane and every pane is resolved.
func (a *App) screenTree() *screenNode {
	if a.term == nil || !a.term.original {
		return nil
	}
	layout := a.termLayout
	if layout.Zoomed || len(layout.Panes) < 2 {
		return nil
	}
	if layout.Tab != "" && a.term.pane.Tab != "" && layout.Tab != a.term.pane.Tab {
		return nil
	}
	for _, p := range layout.Panes {
		k := core.SessionKey{Source: a.term.key.Source, ID: p.ID}
		if a.terms[k] == nil {
			return nil
		}
	}
	return buildScreenTree(layout)
}

// deckActive reports whether the terminal should draw the whole screen rather
// than one pane.
func (a *App) deckActive() bool {
	return a.screenTree() != nil
}

// terminalDeckKey changes only when the structure of the terminal body changes
// (single pane or the layout of panes that make up the screen), so focus
// moving between tiles does not remake the grids.
func (a *App) terminalDeckKey() string {
	t := a.term
	if t == nil || !t.original {
		return ""
	}
	if root := a.screenTree(); root != nil {
		var b strings.Builder
		b.WriteString("deck:")
		b.WriteString(string(t.key.Source))
		b.WriteByte(':')
		b.WriteString(a.termLayout.Tab)
		b.WriteByte(':')
		b.WriteString(termDeckSignature(root))
		for _, p := range a.termLayout.Panes {
			fmt.Fprintf(&b, "|p:%s@%d,%d,%d,%d", p.ID, p.Rect.X, p.Rect.Y, p.Rect.W, p.Rect.H)
		}
		for _, sp := range a.termLayout.Splits {
			fmt.Fprintf(&b, "|s:%s@%d,%d,%d,%d", sp.Direction, sp.Rect.X, sp.Rect.Y, sp.Rect.W, sp.Rect.H)
		}
		return b.String()
	}
	return "single:" + string(t.key.Source) + ":" + t.key.ID
}

// originalTerminalDeckView draws the open tab as one screen: one tile per pane
// in the runtime's own layout, with the focused pane carrying the status line
// and the keyboard.
func (a *App) originalTerminalDeckView() {
	root := a.screenTree()
	if root == nil || a.term == nil {
		return
	}
	source := a.term.key.Source
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, Space4, paneInset, Space4), style.Gap(Space4)).Children(func() {
		ui.Dynamic(func() {
			a.rev.Get()
			if cur := a.term; cur != nil {
				a.terminalStatus(cur, a.terminalPaneState(cur).current)
			}
		})
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
			a.appendScreenNode(root, source)
		})
		ui.Show(func() bool {
			a.rev.Get()
			cur := a.term
			if cur == nil {
				return false
			}
			kb, _ := a.termPaneReady(cur)
			return !kb
		}, func() {
			if a.term != nil {
				a.terminalInputView(a.term)
			}
		})
	})
}

func (a *App) appendScreenNode(n *screenNode, source core.SourceID) {
	if n == nil {
		return
	}
	if n.paneID != "" {
		k := core.SessionKey{Source: source, ID: n.paneID}
		t := a.terms[k]
		el := a.screenPaneTile(t)
		el.Style(style.Grow(n.weight), style.Basis(0), style.MinWidth(0), style.MinHeight(0))
		return
	}
	var el ui.Element
	if n.split != nil && n.split.Direction == "down" {
		el = ui.Column()
	} else {
		el = ui.Row()
	}
	el.Style(style.Grow(n.weight), style.Basis(0), style.MinWidth(0), style.MinHeight(0), style.Width(style.Fill), style.Height(style.Fill), style.Gap(Space4))
	el.Children(func() {
		a.appendScreenNode(n.first, source)
		a.appendScreenNode(n.second, source)
	})
}

// termPaneReady tells whether a pane's grid can take keyboard input and whether
// its terminal identity is still current.
func (a *App) termPaneReady(t *termPane) (keyboard, ready bool) {
	if t == nil {
		return false, false
	}
	conn, ok := a.client.Conn(t.key.Source)
	if !ok {
		return false, false
	}
	keyboard = conn.Caps.Has(core.CapTerminal|core.CapKeys) && t.native != nil
	if keyboard {
		_, keyboard = conn.Adapter.(adapter.TerminalKeys)
	}
	s, exists := a.client.Session(t.key)
	current := exists && identityOf(s) == identityOf(t.pane) && a.connected(t.key)
	ready = current && !t.readAt.IsZero() && t.err == nil && t.keyErr == nil && !a.navigationBlocked()
	return keyboard, ready
}

// screenPaneTile is one pane of a split screen. The tile carries no heading of
// its own: the sidebar already names every pane, and a second copy over each
// half only took rows from the terminal.
func (a *App) screenPaneTile(t *termPane) ui.Element {
	tile := ui.Column().Style(style.Grow(1), style.Basis(0), style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
	if t == nil {
		return tile
	}
	// A click anywhere on the tile focuses its pane: the border, the padding,
	// or the grid the terminal draws.
	tile.OnClick(func() {
		a.focusTermPane(t)
	})
	state := a.watchTerminalScreen(t)
	ui.Watch(func() uint64 { return a.rev.Get() }, func(_, _ uint64) {
		if a.term != t || !t.focusGrid || t.native == nil {
			return
		}
		if grid := t.native.grid; grid.Valid() {
			t.focusGrid = false
			grid.Focus()
		}
	})
	tile.Children(func() {
		sheet := ui.Column().Key("terminal-sheet:"+t.key.ID).Style(
			style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0),
			style.Radius(RadiusPanel), style.Overflow(style.Clip),
		).OnClick(func() {
			a.focusTermPane(t)
		})
		a.terminalGlass(sheet)
		sheet.Style(style.Dynamic(func() style.Attr {
			a.rev.Get()
			if a.term == t {
				return style.BorderColor(a.pal.Accent)
			}
			return style.BorderColor(a.pal.Hairline)
		}))
		sheet.Draw(func(_ *ui.Painter, _ ui.Rect) {
			if a.termLive(t) && t.native != nil {
				t.native.noteSize(t)
			}
		})
		sheet.Children(func() {
			a.terminalPaneBody(t, state)
		})
	})
	return tile
}

// termPaneState is what a pane's grid depends on to be mounted and ready: a
// renderer, a session identity and a connection that still hold, and a screen
// that has been read. Focus is not part of it, so moving between tiles does
// not remake the grid that holds the keyboard.
type termPaneState struct {
	native                   *terminalScreen
	current, keyboard, ready bool
}

func (a *App) terminalPaneState(t *termPane) termPaneState {
	s, exists := a.client.Session(t.key)
	current := exists && identityOf(s) == identityOf(t.pane) && a.connected(t.key)
	keyboard := false
	if conn, ok := a.client.Conn(t.key.Source); ok && t.native != nil && conn.Caps.Has(core.CapTerminal|core.CapKeys) {
		_, keyboard = conn.Adapter.(adapter.TerminalKeys)
	}
	return termPaneState{t.native, current, keyboard, current && !t.readAt.IsZero() && t.err == nil && t.keyErr == nil && !a.navigationBlocked()}
}

// watchTerminalScreen keeps one pane's renderer and its snapshot polling alive
// wherever the pane is drawn: the single terminal view or one tile of a split
// screen. It returns the memo the grid is mounted from.
func (a *App) watchTerminalScreen(t *termPane) *ui.Memo[termPaneState] {
	c := ui.Current()
	ui.Watch(func() uint64 { return a.rev.Get() }, func(_, _ uint64) {
		if t == nil || !a.termLive(t) || t.native == nil {
			return
		}
		st := a.settings.Get()
		if !t.native.paddingMatches(st.TerminalPaddingX, st.TerminalPaddingY) {
			t.native.Close()
			t.native, _ = a.newTerminalScreen(t)
		}
	})
	state := ui.NewMemo(func() termPaneState {
		a.rev.Get()
		return a.terminalPaneState(t)
	})
	ui.Watch(func() time.Duration {
		a.rev.Get()
		p := state.Get()
		if !p.keyboard || !p.ready || t.loading || c.WindowHidden().Get() || p.native.live.Load() {
			return 0
		}
		return a.terminalPollDelay(t)
	}, func(delay, _ time.Duration) {
		if delay > 0 {
			ui.OnCleanup(c.After(delay, func() {
				if a.termLive(t) && t.native != nil && !t.native.live.Load() {
					t.inputReceived = false
					a.readTerminalPane(t)
				}
			}))
		}
	})
	return state
}

// terminalPaneBody draws one pane's grid, or its text fallback while its
// renderer is still arriving. DynamicOn is keyed by the pane state and fn is
// not tracked, so updates inside the terminal (rows, selection, live frames)
// repaint without remaking the grid and losing its focus.
func (a *App) terminalPaneBody(t *termPane, state *ui.Memo[termPaneState]) {
	ui.DynamicOn(state.Get, func(p termPaneState) {
		if p.native == nil {
			a.terminalTextView(t)
			return
		}
		st := a.settings.Get()
		t.nativeFocused = p.native.draw(t, a.pal, st.TerminalCursor, st.TerminalFontSize, st.TerminalCopyOnSelect, p.keyboard && p.ready)
	})
	ui.Watch(func() uint64 { return a.rev.Get() }, func(_, _ uint64) {
		if !a.termLive(t) || t.native == nil {
			return
		}
		st := a.settings.Get()
		t.native.noteSize(t)
		t.native.applyLook(a.pal, st.TerminalCursor, st.TerminalFontSize, st.TerminalCopyOnSelect)
	})
}

// termDeckSignature is a short description used in diagnostics and tests.
func termDeckSignature(root *screenNode) string {
	if root == nil {
		return ""
	}
	if root.paneID != "" {
		return root.paneID
	}
	dir := "right"
	if root.split != nil {
		dir = root.split.Direction
	}
	return fmt.Sprintf("%s(%s,%s)", dir, termDeckSignature(root.first), termDeckSignature(root.second))
}
