package app

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"sort"
	"strings"
	"time"
)

const (
	turnRailMinWidth = 520
	turnTickHeight   = Space24
)

func sideTurnRail() bool {
	c := ui.Current()
	w, _ := windowSize(c)
	return w >= turnRailMinWidth
}

type conversationTurn struct {
	row    int
	prompt string
}
type turnJumpState struct {
	id          string
	first, last int
	ready       bool
}

func (a *App) conversationTurns() []conversationTurn { // TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// Keep an explicit selection when the list cannot align it to the reading
	// line (for example, all turns fit). Moving to another visible range clears it.
	// Snapshots are replaced as pages arrive. Ordinary paints reuse their turn
	// index, so scrolling only lays out the visible rows.
	// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
	// MyGo measures a virtual transcript as it scrolls. Glide toward an estimated
	// offset and refine it as soon as the target row enters the viewport.
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// Keep the overview useful on tall and short windows. At most five direct
	// stops flank the current turn. The index opens the full set.
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	// Recenter the visible window whenever the active turn changes. The
	// clamp keeps the first and last turns reachable while putting roughly
	// two neighbouring stops above and below the active one.
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// Retarget from the currently painted point when scrolling crosses another turn.
	// TODO(mygo 1.0): .Size(a.actionSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MaxHeight(min(float32(320), h*.42)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MinHeight(a.actionSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): .TextColor(a.pal.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})

	events := a.transcript.Get()
	if len(events) == len(a.turnSource.Get()) && (len(events) == 0 || &events[0] == &a.turnSource.Get()[0]) {
		return a.turns.Get()
	}
	a.turnSource.Set(events)
	clear(a.turns.Get())
	a.turns.Set(a.turns.Get()[:0])
	for i, e := range events {
		if e.Kind == core.EventMessage && e.Role == core.RoleUser {
			a.turns.Set(append(a.turns.Get(), conversationTurn{row: i, prompt: e.Text}))
		}
	}
	return a.turns.Get()
}
func (a *App) currentTurn(turns []conversationTurn) int {
	first, last := 0, -1
	if a.list != nil {
		first, last = a.list.Visible()
	}
	jump := &a.turnJump
	if jump.id != "" {
		if !jump.ready || first == jump.first && last == jump.last {
			for i, turn := range turns {
				if a.transcript.Get()[turn.row].ID == jump.id {
					return i
				}
			}
		}
		*jump = turnJumpState{}
	}
	if a.list == nil || a.list.AtEnd() {
		return len(turns) - 1
	}
	first = max(first, a.turnAtTop)
	return max(0, sort.Search(len(turns), func(i int) bool {
		return turns[i].row > first
	})-1)
}

const turnScrollTime = 340 * time.Millisecond

type turnGlide struct {
	active, measured bool
	destination      float32
	attempts         int
}

func (a *App) jumpToTurn(turn conversationTurn) {
	c := ui.Current()
	a.turnJump = turnJumpState{id: a.transcript.Get()[turn.row].ID}
	a.following.Set(false)
	if c.Preferences().ReduceMotion {
		a.turnGlide = turnGlide{}
		if a.list != nil {
			a.list.ScrollTo(turn.row, s.Start)
		}
	} else {
		a.turnGlide = turnGlide{active: true}
	}
}
func (a *App) advanceTurnGlide(row int, viewport ui.Rect, rowY float32, found bool, topPadding float32) {
	g, scroll := &a.turnGlide, a.transcriptScroll
	if !g.active {
		return
	}
	duration := turnScrollTime
	destination := scroll.Y()
	if g.attempts > 0 {
		destination = g.destination
		duration = turnScrollTime / 2
	}
	if found && !g.measured {
		destination = scroll.Y() + rowY - viewport.Y - topPadding
		g.measured = true
	} else if g.attempts == 0 && !g.measured {
		first := 0
		if a.list != nil {
			first, _ = a.list.Visible()
		}
		average := (scroll.MaxY() + viewport.H - topPadding) / float32(len(a.transcript.Get()))
		destination = float32(row) * average
		_ = first
		g.attempts++
	} else {
		return
	}
	g.destination = max(0, min(scroll.MaxY(), destination))
	if g.attempts == 0 {
		g.attempts = 1
	}
	scroll.ScrollTo(0, g.destination, ui.Animation{Duration: duration})
}
func abs32(v float32) float32 {
	return max(v, -v)
}
func (a *App) turnRail(turns []conversationTurn, inset, bottom float32) {
	c := ui.Current()
	if len(turns) < 2 {
		return
	}
	_, height := windowSize(c)
	current := a.currentTurn(turns)
	count := min(len(turns), max(1, min(5, int((height-inset-bottom-ToolbarHeight-Space32)/turnTickHeight))))
	ui.Column().Style(s.Position(s.Absolute), s.Right(Space12), s.Top(inset), s.Bottom(max(Space16, bottom)), s.Justify(s.Center), s.ZIndex(2)).PassThrough(true).Children(func() {
		rail := ui.Column().Key(a.selected.Get()).Style(s.Padding(Space4, 0), s.Align(s.Center))
		marker := newLocal(func() turnMarker {
			return turnMarker{}
		})
		marker.first = turnWindowStart(current, count, len(turns))
		start := marker.first
		rail.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if count == 0 {
				return
			}
			target := Space4 + (float32(current-start)+.5)*turnTickHeight
			y := marker.position(p.Now(), target, p.Preferences().ReduceMotion)
			y = max(Space4+turnTickHeight/2, min(Space4+(float32(count)-.5)*turnTickHeight, y))
			p.Fill(ui.Rect{X: r.X + (r.W-Space16)/2, Y: r.Y + y - 1.5, W: Space16, H: 3}, a.pal.Accent, 2)
			if y != target {
				p.AnimationFrameRate(60)
			}
		}).Children(func() {
			for i := start; i < start+count; i++ {
				label := fmt.Sprintf(S("turn.position"), i+1, len(turns))
				b := ui.ButtonBase().Key(a.transcript.Get()[turns[i].row].ID).Style(s.Width(Space32), s.Height(turnTickHeight), s.Radius(RadiusPill)).Label(label).Tooltip(turnPrompt(turns[i].prompt)).AccessSelected(i == current)
				b.Group()
				b.Children(func() {
					ui.Box().Style(s.Width(Space8), s.Height(3), s.Radius(2), s.Background(a.pal.Text3.Alpha(.54)), s.GroupHover(s.Width(Space12), s.Background(a.pal.Text)), s.GroupPressed(s.Width(Space12), s.Background(a.pal.Text)))
				})
				b.OnClick(func() {
					a.jumpToTurn(turns[i])
				})
			}
			a.turnPicker(turns, current, true)
		})
	})
}

type turnMarker struct {
	from, target float32
	started      time.Time
	first        int
}

func (m *turnMarker) position(now time.Time, target float32, still bool) float32 {
	if m.started.IsZero() || still {
		m.from, m.target, m.started = target, target, now
		return target
	}
	const duration = 170 * time.Millisecond
	t := min(1, float32(now.Sub(m.started))/float32(duration))
	y := m.from + (m.target-m.from)*ui.EaseOut(t)
	if m.target != target {
		m.from, m.target, m.started = y, target, now
	}
	return y
}
func turnWindowStart(current, visible, total int) int {
	if total <= visible {
		return 0
	}
	return max(0, min(total-visible, current-visible/2))
}
func turnPrompt(prompt string) string {
	prompt = strings.Join(strings.Fields(prompt), " ")
	if chars := []rune(prompt); len(chars) > 100 {
		return string(chars[:100]) + "…"
	}
	return prompt
}
func (a *App) turnPicker(turns []conversationTurn, current int, rail bool) {
	c := ui.Current()
	position := fmt.Sprintf(S("turn.position"), current+1, len(turns))
	trigger := ui.ButtonBase().Key(a.selected.Get()).Style(s.Width(a.actionSize()), s.Height(a.actionSize()), s.Padding(0, Space4), s.Radius(RadiusPill)).Label(S("turn.title")).Description(position).Tooltip(position)
	open := ui.NewSignal(false)
	trigger.OnClick(func() {
		open.Set(!open.Peek())
	})
	trigger.Expanded(open)
	if !rail {
		trigger = withOpenGlassMaterial(trigger, open, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
	} else {
		trigger.Style(s.Hover(s.Background(a.pal.Hover.Alpha(.18))), s.Pressed(s.Background(a.pal.Selected.Alpha(.28))))
	}
	trigger.Children(func() {
		count := fmt.Sprintf("%d/%d", current+1, len(turns))
		if len(turns) >= 100 {
			count = fmt.Sprint(current + 1)
		}
		ui.Text(count).Style(s.FontSize(FontLabel), s.FontWeight(s.Bold), s.TextColor(a.pal.AccentText))
	})
	var place ui.Placement
	if rail {
		place = ui.Placement{Side: ui.SideRight, Align: s.Start}
	} else {
		place = ui.Placement{Side: ui.SideBottom, Align: s.End}
	}
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		w, h := windowSize(c)
		panel.Style(s.Width(min(float32(304), w-2*Space16)), s.Radius(RadiusPanel), s.Overflow(s.Clip))
		a.popoverSurface(panel)
		ui.Row().Style(s.Align(s.Center), s.Padding(Space12), s.Gap(Space8)).Children(func() {
			ui.Text(S("turn.title")).Style(s.FontSize(FontBodySm), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
			bareIconSquare("arrow-up", S("turn.previous"), a.actionSize()).Disabled(current == 0).OnClick(func() {
				a.jumpToTurn(turns[current-1])
				open.Set(false)
				trigger.Focus()
			})
			bareIconSquare("arrow-down", S("turn.next"), a.actionSize()).Disabled(current == len(turns)-1).OnClick(func() {
				a.jumpToTurn(turns[current+1])
				open.Set(false)
				trigger.Focus()
			})
		})
		ui.ScrollView().Key("turn-options").Style(s.MaxHeight(min(float32(320), h*.42)), s.Padding(0, Space8, Space8, Space8)).Children(func() {
			for i, turn := range turns {
				prompt := turnPrompt(turn.prompt)
				label := fmt.Sprintf("%d · %s", i+1, prompt)
				b := ui.ButtonBase().Label(label).Style(s.MinHeight(a.actionSize()), s.Padding(Space4, Space8), s.Radius(RadiusControl), s.Gap(Space8), s.Justify(s.Start), s.Width(s.Fill)).Material(a.pal.controlGlass())
				if i == current {
					b.Material(a.pal.controlGlassPressed()).Description(S("turn.current")).AutoFocus()
				} else {
					b = withGlassMaterial(b, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
				}
				b.Children(func() {
					ui.Text(fmt.Sprint(i+1)).Style(s.FontSize(FontLabel), s.TextColor(a.pal.AccentText), s.MinWidth(Space24))
					ui.Text(prompt).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.Grow(1), s.MaxLines(1))
				})
				b.OnClick(func() {
					a.jumpToTurn(turn)
					open.Set(false)
					trigger.Focus()
				})
			}
		})
	}, place)
	ui.Watch(func() bool {
		return open.Get()
	}, func(v, _ bool) {
		if !v {
			trigger.Focus()
		}
	})
}
