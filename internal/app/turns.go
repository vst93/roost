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

// sideTurnRail reports whether the conversation shows its turn rail down the
// right edge. A phone always does: its header is too narrow for a turn count
// beside the title, and the rail is the same navigation the desktop uses.
func (a *App) sideTurnRail() bool {
	if a.phone() {
		return true
	}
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

func (a *App) conversationTurns() []conversationTurn {
	events := a.transcript.Peek()
	out := make([]conversationTurn, 0, len(events))
	for i, e := range events {
		if e.Kind == core.EventMessage && e.Role == core.RoleUser {
			out = append(out, conversationTurn{row: i, prompt: e.Text})
		}
	}
	return out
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
				if a.transcript.Peek()[turn.row].ID == jump.id {
					return i
				}
			}
		}
		*jump = turnJumpState{}
	}
	if a.list == nil || a.list.AtEnd() {
		return len(turns) - 1
	}
	first = max(a.transcriptEventIndex(first), a.turnAtTop)
	return max(0, sort.Search(len(turns), func(i int) bool {
		return turns[i].row > first
	})-1)
}

const turnScrollTime = 340 * time.Millisecond

type turnGlide struct {
	active, measured bool
	// seen is set once the scroll reports that it is moving: a ScrollTo is
	// applied by the next layout, and a glide that has not started yet is
	// not one that was taken over.
	seen        bool
	destination float32
	attempts    int
}

func (a *App) jumpToTurn(turn conversationTurn) {
	c := ui.Current()
	a.turnJump = turnJumpState{id: a.transcript.Get()[turn.row].ID}
	a.following.Set(false)
	// The count in the picker is where the jump goes, before the glide gets
	// there: the choice is what the reader asked for.
	a.refresh()
	if c.Preferences().ReduceMotion {
		a.turnGlide = turnGlide{}
		if a.list != nil {
			a.list.ScrollTo(a.transcriptItemIndex(turn.row), s.Start)
		}
	} else {
		a.turnGlide = turnGlide{active: true}
	}
	// The glide is worked out as the transcript paints, so a jump asks for
	// the frame that starts it: nothing else on the page changed.
	if a.list != nil {
		a.list.Repaint()
	}
}
func (a *App) advanceTurnGlide(row int, viewport ui.Rect, rowY float32, found bool, topPadding float32) {
	g, scroll := &a.turnGlide, a.transcriptScroll
	if !g.active {
		return
	}
	if scroll.Scrolling() {
		g.seen = true
	}
	duration := turnScrollTime
	destination := scroll.Y()
	if g.attempts > 0 {
		destination = g.destination
		if g.seen && !scroll.Scrolling() && abs32(scroll.Y()-destination) > 2 {
			// The scroll stopped short of where this sent it: it was taken
			// over by a wheel, a drag or a finger.
			a.turnJump, *g = turnJumpState{}, turnGlide{}
			return
		}
		duration = turnScrollTime / 2
	}
	if found && !g.measured {
		destination = scroll.Y() + rowY - viewport.Y - topPadding
		g.measured = true
	} else if (g.attempts == 0 || !scroll.Scrolling()) && !g.measured {
		if g.attempts >= 3 {
			if a.list != nil {
				a.list.ScrollTo(row, s.Start)
			}
			*g = turnGlide{}
			return
		}
		first := 0
		if a.list != nil {
			first, _ = a.list.Visible()
		}
		count := max(1, len(a.transcriptLayout()))
		average := (scroll.MaxY() + viewport.H - topPadding) / float32(count)
		if g.attempts == 0 {
			destination = float32(row) * average
		} else {
			destination = scroll.Y() + float32(row-first)*average
		}
		g.attempts++
	} else if !scroll.Scrolling() {
		// The scroll stopped short of where this sent it: it was taken over.
		*g = turnGlide{}
		return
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
	if len(turns) < 2 {
		return
	}
	// Retain the marker across turns and leave the rail alone between them.
	var marker turnMarker
	ui.DynamicOn(func() int {
		a.transcriptScroll.Y()
		a.turnTop.Get()
		a.rev.Get()
		return a.currentTurn(turns)
	}, func(current int) {
		a.turnRailBody(turns, inset, bottom, current, &marker)
	})
}

func (a *App) turnRailBody(turns []conversationTurn, inset, bottom float32, current int, marker *turnMarker) {
	c := ui.Current()
	_, height := windowSize(c)
	tickH, tickW, markerW, right := float32(turnTickHeight), float32(Space32), float32(Space16), float32(Space12)
	if a.phone() {
		// A finger needs a 44-point target, but a phone's reading column is
		// narrow: keep the visible tick a slim bar in the right gutter and
		// align it to the edge instead of centering it in the hit box.
		tickH, tickW, markerW, right = TouchTarget, TouchTarget, Space12, 0
	}
	count := min(len(turns), max(1, min(5, int((height-inset-bottom-ToolbarHeight-Space32)/tickH))))
	ui.Column().Style(s.Position(s.Absolute), s.Right(right), s.Top(inset), s.Bottom(max(Space16, bottom)), s.Justify(s.Center), s.ZIndex(2)).PassThrough(true).Children(func() {
		rail := ui.Column().Key(a.selected.Peek()).Style(s.Width(tickW), s.Padding(Space4, 0), s.Align(s.Center))
		marker.first = turnWindowStart(current, count, len(turns))
		start := marker.first
		rail.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if count == 0 {
				return
			}
			target := Space4 + (float32(current-start)+.5)*tickH
			y := marker.position(p.Now(), target, p.Preferences().ReduceMotion)
			y = max(Space4+tickH/2, min(Space4+(float32(count)-.5)*tickH, y))
			x := r.X + (r.W-markerW)/2
			if a.phone() {
				x = r.X + r.W - markerW
			}
			p.Fill(ui.Rect{X: x, Y: r.Y + y - 1.5, W: markerW, H: 3}, a.pal.Accent, 2)
			if y != target {
				p.AnimationFrameRate(60)
			}
		}).Children(func() {
			for i := start; i < start+count; i++ {
				label := fmt.Sprintf(S("turn.position"), i+1, len(turns))
				b := ui.ButtonBase().Key(a.transcript.Peek()[turns[i].row].ID).Style(s.Width(tickW), s.Height(tickH), s.Radius(RadiusPill)).Label(label).Tooltip(turnPrompt(turns[i].prompt)).AccessSelected(i == current)
				if a.phone() {
					b.Style(s.Justify(s.End), s.Padding(0, Space4, 0, 0))
				}
				b.Group()
				b.Children(func() {
					bar := float32(Space8)
					if a.phone() {
						bar = Space4
					}
					ui.Box().Style(s.Width(bar), s.Height(3), s.Radius(2), s.Background(a.pal.Text3.Alpha(.54)), s.GroupHover(s.Width(Space12), s.Background(a.pal.Text)), s.GroupPressed(s.Width(Space12), s.Background(a.pal.Text)))
				})
				b.OnClick(func() {
					a.jumpToTurn(turns[i])
				})
			}
			a.turnPicker(turns, func() int { return current }, true)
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
func (a *App) turnPicker(turns []conversationTurn, current func() int, rail bool) {
	c := ui.Current()
	position := func() string { return fmt.Sprintf(S("turn.position"), current()+1, len(turns)) }
	trigger := ui.ButtonBase().Key(a.selected.Peek()).Style(s.Width(a.actionSize()), s.Height(a.actionSize()), s.Padding(0, Space4), s.Radius(RadiusPill), s.Pressed(s.Scale(.94)), ui.Animate(colourTransition())).Label(S("turn.title")).Tooltip(position)
	open := ui.NewSignal(false)
	trigger.OnClick(func() {
		open.Set(!open.Peek())
	})
	trigger.Expanded(open)
	if !rail {
		trigger = withOpenGlassMaterial(trigger, open, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
	} else {
		trigger.Style(s.Hover(s.Background(a.pal.Hover.Alpha(.18))), s.Pressed(s.Background(a.pal.Selected.Alpha(.28)), s.Scale(.94)), ui.Animate(colourTransition()))
	}
	trigger.Children(func() {
		ui.Text(func() string {
			if len(turns) >= 100 {
				return fmt.Sprint(current() + 1)
			}
			return fmt.Sprintf("%d/%d", current()+1, len(turns))
		}).Style(s.FontSize(FontLabel), s.FontWeight(s.Bold), s.TextColor(a.pal.AccentText))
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
			bareIconSquare("arrow-up", S("turn.previous"), a.actionSize()).Disabled(func() bool { return current() == 0 }).OnClick(func() {
				a.jumpToTurn(turns[current()-1])
				open.Set(false)
				trigger.Focus()
			})
			bareIconSquare("arrow-down", S("turn.next"), a.actionSize()).Disabled(func() bool { return current() == len(turns)-1 }).OnClick(func() {
				a.jumpToTurn(turns[current()+1])
				open.Set(false)
				trigger.Focus()
			})
		})
		ui.ScrollView().Key("turn-options").Style(s.MaxHeight(min(float32(320), h*.42)), s.Padding(0, Space8, Space8, Space8)).Children(func() {
			for i, turn := range turns {
				prompt := turnPrompt(turn.prompt)
				label := fmt.Sprintf("%d · %s", i+1, prompt)
				b := ui.ButtonBase().Label(label).Style(s.MinHeight(a.actionSize()), s.Padding(Space4, Space8), s.Radius(RadiusControl), s.Gap(Space8), s.Justify(s.Start), s.Width(s.Fill)).Material(a.pal.controlGlass())
				if i == current() {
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
	}, func(v, wasOpen bool) {
		// The watch runs once as it is made: only a menu that closes hands
		// the keyboard back.
		if !v && wasOpen {
			trigger.Focus()
		}
	})
}
