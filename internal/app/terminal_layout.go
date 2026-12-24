package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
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
	// key identifies the split for divider drags: the runtime's split id, or a
	// stable fallback when a runtime does not name splits.
	key string
	// ratio is the first child's share of the split at build time, used when
	// no runtime split with this key is found.
	ratio float64
	// parentSplit and parentSide place this node as a child of a split, so its
	// grow weight can follow the split's ratio while a divider is dragged.
	parentSplit string
	parentSide  int
}

// firstPaneID is the first pane leaf under a node, used for fallback split keys.
func firstPaneID(n *screenNode) string {
	for n != nil && n.paneID == "" {
		n = n.first
	}
	if n == nil {
		return ""
	}
	return n.paneID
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
		if split != nil && split.ID != "" {
			node.key = split.ID
		} else {
			node.key = dir + ":" + firstPaneID(first) + ":" + firstPaneID(second)
		}
		node.ratio = 0.5
		if split != nil && split.Ratio > 0 && split.Ratio < 1 {
			node.ratio = split.Ratio
		} else if sum := float64(first.weight + second.weight); sum > 0 {
			node.ratio = float64(first.weight) / sum
		}
		first.parentSplit, first.parentSide = node.key, 0
		second.parentSplit, second.parentSide = node.key, 1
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
			fmt.Fprintf(&b, "|p:%s", p.ID)
		}
		for _, sp := range a.termLayout.Splits {
			fmt.Fprintf(&b, "|s:%s", sp.ID)
		}
		return b.String()
	}
	return "single:" + string(t.key.Source) + ":" + t.key.ID
}

// splitWeights is the split whose ratio a divider drag is moving, or that a
// pending runtime resize is committing. Keeping it beside the layout means the
// pane weights can follow the pointer without remaking the terminal grids.
type splitDragState struct {
	active     bool // pointer is down on the divider
	pending    bool // waiting for the runtime to apply the ratio
	key        string
	source     core.SourceID
	direction  string // "right" or "down"
	startRatio float64
	ratio      float64
	start      float32
	extent     float32
	growPane   string
	shrinkPane string
	seq        uint64
}

// splitRatio returns the ratio the split should draw at: the drag preview while
// one is active or waiting, otherwise the runtime's last layout.
func (a *App) splitRatio(key string) (float64, bool) {
	if (a.splitDrag.active || a.splitDrag.pending) && a.splitDrag.key == key {
		return a.splitDrag.ratio, true
	}
	for _, sp := range a.termLayout.Splits {
		if sp.ID == key && sp.Ratio > 0 && sp.Ratio < 1 {
			return sp.Ratio, true
		}
	}
	return 0, false
}

// splitGrowWeight is the grow weight of one side of a split: the ratio times
// a fixed scale, so both sides share the split's space and taking more by one
// takes the same from the other.
func (a *App) splitGrowWeight(key string, side int, fallback float32) float32 {
	if key == "" {
		return fallback
	}
	ratio, ok := a.splitRatio(key)
	if !ok {
		return fallback
	}
	if side == 0 {
		return float32(ratio * 1000)
	}
	return float32((1 - ratio) * 1000)
}

// splitEdgePanes picks the pane touching a split border in each child: the
// first child's outer-edge pane is what grows toward right/down, and the second
// child's outer-edge pane is what grows toward left/up when the first shrinks.
func (a *App) splitEdgePanes(n *screenNode) (growPane, shrinkPane string) {
	down := n.split != nil && n.split.Direction == "down"
	rects := make(map[string]adapter.LayoutRect, len(a.termLayout.Panes))
	for _, p := range a.termLayout.Panes {
		rects[p.ID] = p.Rect
	}
	var firstIDs, secondIDs []string
	var collect func(*screenNode, *[]string)
	collect = func(node *screenNode, out *[]string) {
		if node == nil {
			return
		}
		if node.paneID != "" {
			*out = append(*out, node.paneID)
			return
		}
		collect(node.first, out)
		collect(node.second, out)
	}
	collect(n.first, &firstIDs)
	collect(n.second, &secondIDs)
	edge := func(id string, trailing bool) (float32, bool) {
		r, ok := rects[id]
		if !ok {
			return 0, false
		}
		if down {
			if trailing {
				return float32(r.Y + r.H), true
			}
			return float32(r.Y), true
		}
		if trailing {
			return float32(r.X + r.W), true
		}
		return float32(r.X), true
	}
	pick := func(ids []string, trailing, maxEdge bool) string {
		best, bestEdge, found := "", float32(0), false
		for _, id := range ids {
			v, ok := edge(id, trailing)
			if !ok {
				continue
			}
			if !found || (maxEdge && v > bestEdge) || (!maxEdge && v < bestEdge) {
				best, bestEdge, found = id, v, true
			}
		}
		return best
	}
	growPane = pick(firstIDs, true, true)
	if growPane == "" {
		growPane = firstPaneID(n.first)
	}
	shrinkPane = pick(secondIDs, false, false)
	if shrinkPane == "" {
		shrinkPane = firstPaneID(n.second)
	}
	return growPane, shrinkPane
}

// splitResizer is the runtime that can move a split divider for this source.
func (a *App) splitResizer(source core.SourceID) adapter.SplitResizer {
	conn, ok := a.client.Conn(source)
	if !ok || conn.State != client.StateConnected {
		return nil
	}
	resizer, _ := conn.Adapter.(adapter.SplitResizer)
	return resizer
}

// originalTerminalDeckView draws the open tab as one screen: one tile per pane
// in the runtime's own layout, with the focused pane carrying the status line
// and the keyboard.
func (a *App) originalTerminalDeckView() {
	root := a.screenTree()
	if root == nil || a.term == nil {
		return
	}
	if a.phone() {
		a.mobileTerminalDeckView(root)
		return
	}
	a.splitAreas = map[string]ui.Element{}
	source := a.term.key.Source
	inset := a.terminalSideInset()
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, inset, paneInset, inset), style.Gap(Space4)).Children(func() {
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

// screenPaneIDs lists the panes of a split tree in reading order: left/top
// before right/bottom. A phone stacks them as cards instead of drawing the
// desktop's nested rows and columns.
func screenPaneIDs(n *screenNode, out *[]string) {
	if n == nil {
		return
	}
	if n.paneID != "" {
		*out = append(*out, n.paneID)
		return
	}
	screenPaneIDs(n.first, out)
	screenPaneIDs(n.second, out)
}

// mobileTerminalDeckView draws a split screen on a phone as a vertical stack
// of terminal cards. Side-by-side or top-and-bottom splits would each leave a
// few unreadable columns or rows in half a phone; stacked cards give every
// pane a readable grid, keep each one's name in its header, and scroll
// between them. The active pane carries the accent border and receives the
// keyboard on its own double tap.
func (a *App) mobileTerminalDeckView(root *screenNode) {
	if a.term == nil {
		return
	}
	source := a.term.key.Source
	var ids []string
	screenPaneIDs(root, &ids)
	var panes []*termPane
	for _, id := range ids {
		if t := a.terms[core.SessionKey{Source: source, ID: id}]; t != nil {
			panes = append(panes, t)
		}
	}
	if len(panes) == 0 {
		return
	}
	_, winH := windowSize()
	cardH := min(float32(420), max(float32(220), winH*.34))
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Dynamic(func() {
			a.rev.Get()
			if cur := a.term; cur != nil {
				a.terminalStatus(cur, a.terminalPaneState(cur).current)
			}
		})
		scroll := ui.ScrollView().Key("mobile-terminal-cards").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
		scroll.Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(Space8), style.Gap(Space8)).Children(func() {
				for _, t := range panes {
					t := t
					state := a.watchTerminalScreen(t)
					a.mobileTerminalCard(t, state, cardH)
				}
			})
		})
		a.mobileTerminalKeys(a.term)
	})
}

// mobileTerminalCard is one pane of a phone split screen: a flat card with a
// name header and a live terminal grid below it.
func (a *App) mobileTerminalCard(t *termPane, state *ui.Memo[termPaneState], height float32) {
	key := "terminal-card:" + t.key.ID
	label := firstNonEmptyString(t.pane.Title, t.pane.Agent, t.pane.ID)
	if label == "" {
		label = t.key.ID
	}
	focus := func() {
		if a.term != t {
			a.focusTermPane(t)
		}
	}
	card := ui.Column().Key(key).Style(
		style.Width(style.Fill), style.Height(height), style.MinHeight(0),
		style.Radius(RadiusCard), style.Overflow(style.Clip),
		style.Background(a.pal.Panel), style.BorderWidth(1),
		style.Dynamic(func() style.Attr {
			a.rev.Get()
			if a.term == t {
				return style.Of(style.BorderColor(a.pal.Accent.Alpha(.70)))
			}
			return style.Of(style.BorderColor(a.pal.Stroke))
		}),
	).OnClick(focus)
	card.Children(func() {
		ui.Row().Key(key+":header").Style(
			style.Width(style.Fill), style.Height(TouchTarget), style.NoShrink(true),
			style.Padding(0, Space12), style.Gap(Space8), style.Align(style.Center),
			style.Dynamic(func() style.Attr {
				a.rev.Get()
				if a.term == t {
					return style.Of(style.Background(a.pal.AccentTint.Alpha(.55)))
				}
				return style.Of(style.Background(style.Transparent))
			}),
		).OnClick(focus).Role(ui.RoleGroup).Label(label).Children(func() {
			ui.Icon(icon("terminal")).Style(style.Width(14), style.Height(14), style.TextColor(a.pal.Text2), style.NoShrink(true))
			ui.Text(label).Style(
				style.FontSize(FontBodySm), style.FontWeight(style.Semibold),
				style.TextColor(func() style.Color {
					a.rev.Get()
					if a.term == t {
						return a.pal.Text
					}
					return a.pal.Text2
				}),
				style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"),
			).Tooltip(label)
		})
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Overflow(style.Clip)).OnClick(focus).Children(func() {
			a.terminalPaneBody(t, state)
		})
	})
}

func (a *App) appendScreenNode(n *screenNode, source core.SourceID) {
	if n == nil {
		return
	}
	applyWeight := func(el ui.Element, n *screenNode) {
		attrs := []style.Attr{style.Basis(0), style.MinWidth(0), style.MinHeight(0)}
		if n.parentSplit != "" {
			attrs = append(attrs, style.Dynamic(func() style.Attr {
				a.rev.Get()
				return style.Grow(a.splitGrowWeight(n.parentSplit, n.parentSide, n.weight))
			}))
		} else {
			attrs = append(attrs, style.Grow(n.weight))
		}
		el.Style(attrs...)
	}
	if n.paneID != "" {
		k := core.SessionKey{Source: source, ID: n.paneID}
		t := a.terms[k]
		el := a.screenPaneTile(t)
		applyWeight(el, n)
		return
	}
	down := n.split != nil && n.split.Direction == "down"
	var el ui.Element
	if down {
		el = ui.Column()
	} else {
		el = ui.Row()
	}
	el.Style(style.Width(style.Fill), style.Height(style.Fill))
	applyWeight(el, n)
	if n.key != "" {
		a.splitAreas[n.key] = el
	}
	el.Children(func() {
		a.appendScreenNode(n.first, source)
		a.splitDivider(n, source, down)
		a.appendScreenNode(n.second, source)
	})
}

// splitDivider is the draggable seam between the two sides of a split. It
// takes the place of the gap the two tiles had before, so a drag moves the
// border and one side grows while the other gives up the same space.
func (a *App) splitDivider(n *screenNode, source core.SourceID, down bool) {
	thick := Space4
	if a.phone() {
		// A finger needs more than a four-point seam to catch a split divider.
		thick = Space12
	}
	var attrs []style.Attr
	if down {
		attrs = []style.Attr{
			style.Width(style.Fill), style.Height(thick), style.NoShrink(true),
			style.Cursor(style.CursorResizeRow),
			style.Hover(style.Background(a.pal.hoverWash())),
			style.Pressed(style.Background(a.pal.pressWash())),
			ui.Animate(colourTransition()),
		}
	} else {
		attrs = []style.Attr{
			style.Width(thick), style.Height(style.Fill), style.NoShrink(true),
			style.Cursor(style.CursorResizeColumn),
			style.Hover(style.Background(a.pal.hoverWash())),
			style.Pressed(style.Background(a.pal.pressWash())),
			ui.Animate(colourTransition()),
		}
	}
	handle := ui.Box().Style(attrs...).Role(ui.RoleSeparator).Label(S("pane.resizeHandle"))
	handle.DrawOver(func(p *ui.Painter, r ui.Rect) {
		active := a.splitDrag.active && a.splitDrag.key == n.key
		if !p.Hovered() && !p.Pressed() && !active && !a.phone() {
			return
		}
		ink := a.pal.Accent
		if !p.Hovered() && !p.Pressed() && !active {
			ink = a.pal.Text3.Alpha(.35)
		}
		if down {
			y := r.Y + r.H/2
			p.Fill(ui.Rect{X: r.X + Space8, Y: y - 1, W: max(r.W-2*Space8, 0), H: 2}, ink, 1)
		} else {
			x := r.X + r.W/2
			p.Fill(ui.Rect{X: x - 1, Y: r.Y + Space8, W: 2, H: max(r.H-2*Space8, 0)}, ink, 1)
		}
	})
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			a.startSplitDrag(n, source, down, ev)
		case ui.PointerMove:
			if !a.splitDrag.active || a.splitDrag.key != n.key {
				return
			}
			a.moveSplitDrag(ev)
		case ui.PointerRelease, ui.PointerCancel:
			if !a.splitDrag.active || a.splitDrag.key != n.key {
				return
			}
			a.endSplitDrag(ev.Kind == ui.PointerCancel)
		}
	})
}

// startSplitDrag begins a divider drag. It reads the split's box in pixels and
// its ratio from the runtime's layout; the preview changes only what the window
// draws until the drop asks for the new ratio.
func (a *App) startSplitDrag(n *screenNode, source core.SourceID, down bool, ev ui.PointerEvent) {
	if n == nil || n.key == "" || a.splitDrag.active || a.splitDrag.pending {
		return
	}
	if a.splitResizer(source) == nil {
		return
	}
	ratio, ok := a.splitRatio(n.key)
	if !ok || ratio <= 0 || ratio >= 1 {
		ratio = n.ratio
	}
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.5
	}
	el := a.splitAreas[n.key]
	b := el.Bounds()
	extent := b.W
	if down {
		extent = b.H
	}
	if extent <= 0 {
		return
	}
	growPane, shrinkPane := a.splitEdgePanes(n)
	if growPane == "" || shrinkPane == "" {
		return
	}
	start := ev.Window.X
	if down {
		start = ev.Window.Y
	}
	dir := "right"
	if down {
		dir = "down"
	}
	a.splitDrag = splitDragState{
		active: true, key: n.key, source: source, direction: dir,
		startRatio: ratio, ratio: ratio, start: start, extent: extent,
		growPane: growPane, shrinkPane: shrinkPane,
	}
	a.refresh()
}

func clampSplitRatio(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (a *App) moveSplitDrag(ev ui.PointerEvent) {
	d := &a.splitDrag
	if !d.active || d.extent <= 0 {
		return
	}
	pos := ev.Window.X
	if d.direction == "down" {
		pos = ev.Window.Y
	}
	const minRatio, maxRatio = 0.1, 0.9
	lo := clampSplitRatio(d.startRatio-0.5, minRatio, maxRatio)
	hi := clampSplitRatio(d.startRatio+0.5, minRatio, maxRatio)
	target := clampSplitRatio(d.startRatio+float64((pos-d.start)/d.extent), lo, hi)
	if target == d.ratio {
		return
	}
	d.ratio = target
	a.refresh()
}

func (a *App) endSplitDrag(canceled bool) {
	d := a.splitDrag
	if !d.active {
		return
	}
	if canceled || abs64(d.ratio-d.startRatio) < 0.0001 {
		a.splitDrag = splitDragState{}
		a.refresh()
		return
	}
	resizer := a.splitResizer(d.source)
	if resizer == nil {
		a.splitDrag = splitDragState{}
		a.refresh()
		return
	}
	a.splitSeq++
	seq := a.splitSeq
	d.active = false
	d.pending = true
	d.seq = seq
	a.splitDrag = d
	source, key := d.source, d.key
	grow, shrink := d.growPane, d.shrinkPane
	dir := d.direction
	delta := d.ratio - d.startRatio
	paneID := grow
	growth := adapter.SplitResizeRight
	growAmount := delta
	if delta < 0 {
		paneID = shrink
		growAmount = -delta
		if dir == "down" {
			growth = adapter.SplitResizeUp
		} else {
			growth = adapter.SplitResizeLeft
		}
	} else if dir == "down" {
		growth = adapter.SplitResizeDown
	}
	cl := a.client
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
		defer cancel()
		session, ok := cl.Session(core.SessionKey{Source: source, ID: paneID})
		if !ok {
			session = core.Session{ID: paneID}
		}
		layout, err := resizer.ResizeSplit(ctx, session, growth, growAmount)
		a.update(func() {
			if a.splitSeq != seq || cl != a.client {
				return
			}
			if a.splitDrag.key == key {
				a.splitDrag = splitDragState{}
			}
			if err != nil {
				a.toastErr(fmt.Sprintf(S("pane.resizeFailed"), err))
				a.refresh()
				return
			}
			if a.term != nil && a.term.original && a.term.key.Source == source {
				a.termLayout = layout
			}
			a.refresh()
		})
	}()
}

func abs64(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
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
	hovered := ui.NewSignal(false)
	lineStyle := ui.NewMemo(func() bool {
		a.rev.Get()
		return a.settings != nil && a.settings.Get().SplitPaneFocus == store.SplitPaneFocusBorder
	})
	tile.Children(func() {
		sheet := ui.Column().Key("terminal-sheet:"+t.key.ID).Style(
			style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0),
			style.Radius(RadiusPanel), style.Overflow(style.Clip),
		).OnClick(func() {
			a.focusTermPane(t)
		})
		sheet.OnHover(hovered.Set)
		a.terminalGlassPane(sheet, false)
		// In the liquid-glass style the pane's own rim is drawn by the focus
		// overlay, so the base border stays as the inset box without drawing a
		// second line under it. The original style keeps the accent/hairline
		// border on the sheet itself and casts no glass shadow.
		sheet.Style(style.Dynamic(func() style.Attr {
			a.rev.Get()
			active := a.term == t
			if lineStyle.Get() {
				border := a.pal.Hairline
				if active {
					border = a.pal.Accent
				}
				return style.Of(style.BorderColor(border), style.Shadow(style.BoxShadow{}))
			}
			hot := !active && hovered.Get()
			return style.Of(style.BorderColor(style.Transparent), style.Shadow(a.pal.paneFocusShadow(active, hot)))
		}))
		sheet.Draw(func(_ *ui.Painter, _ ui.Rect) {
			if !a.termLive(t) {
				return
			}
			if t.mobile != nil {
				t.mobile.noteSize(t)
			} else if t.native != nil {
				t.native.noteSize(t)
			}
		})
		emphasis := ui.AnimateTo(func() float32 {
			if a.rev.Get(); a.term == t {
				return 1
			}
			if lineStyle.Get() {
				return 0
			}
			if hovered.Get() {
				return paneHoverFocus
			}
			return 0
		}, ui.Animation{Duration: paneFocusDuration, Ease: ui.EaseOut})
		sheet.Children(func() {
			a.terminalPaneBody(t, state)
			overlay := ui.Box().Key("terminal-pane-focus:"+t.key.ID).Style(
				style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
			).IgnoreInput(true)
			overlay.Draw(func(p *ui.Painter, r ui.Rect) {
				if lineStyle.Peek() {
					a.paintPaneLineStyle(p, r)
					return
				}
				a.paintPaneFocus(p, r, emphasis.Peek())
			})
			ui.Effect(func() {
				emphasis.Get()
				lineStyle.Get()
				overlay.Repaint()
			})
		})
		if a.phone() && a.deckActive() {
			// The sidebar that names panes is off screen on a phone, so each
			// split tile carries a small translucent label.
			label := firstNonEmptyString(t.pane.Title, t.pane.Agent, t.pane.ID)
			ink := a.pal.Text2
			if a.term == t {
				ink = a.pal.Text
			}
			sheet.Children(func() {
				chip := ui.Row().Key("terminal-pane-label:"+t.key.ID).Style(
					style.Position(style.Absolute), style.Top(Space4), style.Left(Space4), style.Right(Space4),
					style.Align(style.Start), style.Radius(RadiusPill), style.Padding(0, Space8),
				).Material(a.pal.controlGlass()).Role(ui.RoleGroup).Label(label).PassThrough(true)
				chip.Children(func() {
					ui.Text(label).Style(style.FontSize(FontLabel), style.TextColor(ink), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…")).Tooltip(label)
				})
			})
		}
	})
	return tile
}

// termPaneState is what a pane's grid depends on to be mounted and ready: a
// renderer, a session identity and a connection that still hold, and a screen
// that has been read. Focus is not part of it, so moving between tiles does
// not remake the grid that holds the keyboard.
type termPaneState struct {
	native                   *terminalScreen
	mobile                   *mobileTerminal
	current, keyboard, ready bool
}

// termPaneMount is what a pane's mounted view depends on: its renderer and
// whether the source can take keys. Readiness, errors, connection state and
// overlays change without remounting the grid: remaking a focused grid dropped
// its keyboard focus and left a dialog opened over it with a dead node to give
// the focus back to.
type termPaneMount struct {
	native   *terminalScreen
	mobile   *mobileTerminal
	keyboard bool
}

func (a *App) terminalPaneState(t *termPane) termPaneState {
	s, exists := a.client.Session(t.key)
	current := exists && identityOf(s) == identityOf(t.pane) && a.connected(t.key)
	keyboard := a.terminalPaneKeyboard(t)
	return termPaneState{t.native, t.mobile, current, keyboard, current && !t.readAt.IsZero() && t.err == nil && t.keyErr == nil && !a.navigationBlocked()}
}

// watchTerminalScreen keeps one pane's renderer and its snapshot polling alive
// wherever the pane is drawn: the single terminal view or one tile of a split
// screen. It returns the memo the grid is mounted from.
func (a *App) watchTerminalScreen(t *termPane) *ui.Memo[termPaneState] {
	c := ui.Current()
	ui.Watch(func() uint64 { return a.rev.Get() }, func(_, _ uint64) {
		if t == nil || !a.termLive(t) || t.mobile != nil || t.native == nil {
			return
		}
		st := a.settings.Get()
		if !t.native.paddingMatches(st.TerminalPaddingX, st.TerminalPaddingY) {
			wasFocused := a.term == t && t.native.grid.Valid() && t.native.grid.Focused()
			t.native.Close()
			t.native, _ = a.newTerminalScreen(t)
			if wasFocused {
				t.focusGrid = true
			}
		}
	})
	state := ui.NewMemo(func() termPaneState {
		a.rev.Get()
		return a.terminalPaneState(t)
	})
	ui.Watch(func() time.Duration {
		a.rev.Get()
		p := state.Get()
		live := p.native != nil && p.native.live.Load() || p.mobile != nil && p.mobile.live.Load()
		if !p.ready || t.loading || c.WindowHidden().Get() || live || !p.keyboard && p.mobile == nil {
			return 0
		}
		if a.phone() && !a.termOpen.Get() {
			return 0
		}
		return a.terminalPollDelay(t)
	}, func(delay, _ time.Duration) {
		if delay > 0 {
			ui.OnCleanup(c.After(delay, func() {
				if !a.termLive(t) {
					return
				}
				live := t.native != nil && t.native.live.Load() || t.mobile != nil && t.mobile.live.Load()
				if !live {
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
	c := ui.Current()
	if t != nil && t.native != nil {
		t.native.armResizeRetry(c)
	}
	// Focus requests happen without a pane-state change (refocusing the pane
	// that is already open, or returning to a warm one), so the grid's own draw
	// is not always rerun. This watches revisions and hands the keyboard to the
	// mounted grid when a request is pending, in both the single-pane and split
	// views, before anything else can leave focus behind. A dialog holds the
	// keyboard while one is open; the request waits for its close.
	ui.Watch(func() uint64 { return a.rev.Get() }, func(_, _ uint64) {
		if t == nil || !a.termLive(t) || a.term != t || !t.focusGrid || a.navigationBlocked() {
			return
		}
		grid := a.paneGrid(t)
		if grid.Valid() {
			if a.focusPaneGrid(t) {
				t.focusGrid = false
			} else {
				a.retryPaneGridFocus(c, t)
			}
		}
	})
	ui.DynamicOn(func() termPaneMount {
		p := state.Get()
		return termPaneMount{native: p.native, mobile: p.mobile, keyboard: p.keyboard}
	}, func(m termPaneMount) {
		st := a.settings.Get()
		ready := state.Peek().ready
		if m.mobile != nil {
			m.mobile.draw(t, a.pal, st.TerminalCursor, st.TerminalFontSize, st.TerminalCopyOnSelect, ready)
			return
		}
		if m.native == nil {
			a.terminalTextView(t)
			return
		}
		t.nativeFocused = m.native.draw(t, a.pal, st.TerminalCursor, st.TerminalFontSize, st.TerminalCopyOnSelect, m.keyboard && ready, a.term == t)
	})
	ui.Watch(func() uint64 { return a.rev.Get() }, func(_, _ uint64) {
		if !a.termLive(t) {
			return
		}
		st := a.settings.Get()
		p := state.Peek()
		ready := p.keyboard && p.ready
		if t.mobile != nil {
			t.mobile.setReady(p.ready)
			t.mobile.noteSize(t)
			t.mobile.applyLook(a.pal, st.TerminalCursor, st.TerminalFontSize, st.TerminalCopyOnSelect)
			return
		}
		if t.native == nil {
			return
		}
		t.native.setReady(t, ready)
		t.native.allowCursor(a.term == t)
		t.native.noteSize(t)
		t.native.applyLook(a.pal, st.TerminalCursor, st.TerminalFontSize, st.TerminalCopyOnSelect)
		t.native.armResizeRetry(c)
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
