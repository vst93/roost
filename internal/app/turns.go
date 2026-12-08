package app

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

const (
	turnRailMinWidth = 520
	turnTickHeight   = Space24
)

func sideTurnRail(c *ui.Context) bool {
	w, _ := c.Size()
	return w >= turnRailMinWidth
}

type conversationTurn struct {
	row    int
	prompt string
}

// Keep an explicit selection when the list cannot align it to the reading
// line (for example, all turns fit). Moving to another visible range clears it.
type turnJumpState struct {
	id          string
	first, last int
	ready       bool
}

// Snapshots are replaced as pages arrive. Ordinary paints reuse their turn
// index, so scrolling only lays out the visible rows.
func (a *App) conversationTurns() []conversationTurn {
	events := a.transcript
	if len(events) == len(a.turnSource) && (len(events) == 0 || &events[0] == &a.turnSource[0]) {
		return a.turns
	}
	a.turnSource = events
	clear(a.turns)
	a.turns = a.turns[:0]
	for i, e := range events {
		if e.Kind == core.EventMessage && e.Role == core.RoleUser {
			a.turns = append(a.turns, conversationTurn{row: i, prompt: e.Text})
		}
	}
	return a.turns
}

func (a *App) currentTurn(turns []conversationTurn) int {
	first, last := a.list.Visible()
	jump := &a.turnJump
	if jump.id != "" {
		if !jump.ready || first == jump.first && last == jump.last {
			for i, turn := range turns {
				if a.transcript[turn.row].ID == jump.id {
					return i
				}
			}
		}
		*jump = turnJumpState{}
	}
	if a.list.AtEnd() {
		return len(turns) - 1
	}
	first = max(first, a.turnAtTop)
	return max(0, sort.Search(len(turns), func(i int) bool { return turns[i].row > first })-1)
}

const turnScrollTime = 340 * time.Millisecond

type turnGlide struct {
	active, measured bool
	destination      float32
	attempts         int
}

func (a *App) jumpToTurn(c *ui.Context, turn conversationTurn) {
	a.turnJump = turnJumpState{id: a.transcript[turn.row].ID}
	a.following = false
	a.list.FollowEnd = false
	if c.Preferences().ReduceMotion {
		a.turnGlide = turnGlide{}
		a.list.ScrollTo(turn.row, ui.Start)
	} else {
		a.turnGlide = turnGlide{active: true}
	}
	c.Invalidate()
}

// MyGo measures a virtual transcript as it scrolls. Glide toward an estimated
// offset and refine it as soon as the target row enters the viewport.
func (a *App) advanceTurnGlide(c *ui.Context, row int, viewport ui.Rect, rowY float32, found bool, topPadding float32) {
	g, scroll := &a.turnGlide, &a.transcriptScroll
	if !g.active {
		return
	}
	duration := turnScrollTime
	destination := scroll.Y
	if g.attempts > 0 {
		destination = g.destination
		if !scroll.Scrolling() && abs32(scroll.Y-destination) > 2 {
			// The native scroller cancels its animation on wheel, drag and touch.
			a.turnJump, *g = turnJumpState{}, turnGlide{}
			c.Invalidate()
			return
		}
		duration = turnScrollTime / 2
	}
	if found && !g.measured {
		destination = scroll.Y + rowY - viewport.Y - topPadding
		g.measured = true
	} else if (g.attempts == 0 || !scroll.Scrolling()) && !g.measured {
		if g.attempts >= 3 {
			a.list.ScrollTo(row, ui.Start)
			*g = turnGlide{}
			c.Invalidate()
			return
		}
		first, _ := a.list.Visible()
		average := (scroll.MaxY + viewport.H - topPadding) / float32(len(a.transcript))
		if g.attempts == 0 {
			destination = float32(row) * average
		} else {
			destination = scroll.Y + float32(row-first)*average
		}
		g.attempts++
	} else if !scroll.Scrolling() {
		*g = turnGlide{}
		c.Invalidate()
		return
	} else {
		return
	}
	g.destination = max(0, min(scroll.MaxY, destination))
	if g.attempts == 0 {
		g.attempts = 1
	}
	scroll.ScrollTo(0, g.destination, ui.Animation{Duration: duration})
	c.Invalidate()
}

func abs32(v float32) float32 { return max(v, -v) }

func (a *App) turnRail(c *ui.Context, turns []conversationTurn, inset, bottom float32) {
	if len(turns) < 2 {
		return
	}
	_, height := c.Size()
	// Keep the overview useful on tall and short windows. At most five direct
	// stops flank the current turn. The index opens the full set.
	current := a.currentTurn(turns)
	count := min(len(turns), max(1, min(5, int((height-inset-bottom-ToolbarHeight-Space32)/turnTickHeight))))
	ui.Column(c).Absolute().Right(Space12).Top(inset).Bottom(max(Space16, bottom)).Justify(ui.Center).
		PassThrough().ZIndex(2).Children(func() {
		rail := ui.Column(c.Key(a.selected)).Padding(Space4, 0).AlignItems(ui.Center)
		marker := ui.Local(rail, "turn-marker", func() turnMarker { return turnMarker{} })
		// Recenter the visible window whenever the active turn changes. The
		// clamp keeps the first and last turns reachable while putting roughly
		// two neighbouring stops above and below the active one.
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
				b := ui.ButtonBase(c.Key(a.transcript[turns[i].row].ID)).Size(Space32, turnTickHeight).
					Label(label).Tooltip(turnPrompt(turns[i].prompt)).Radius(RadiusPill).AccessSelected(i == current)
				col, width := a.pal.Text3.Alpha(.54), Space8
				if b.Hovered() || b.Pressed() {
					col, width = a.pal.Text, Space12
				}
				b.Children(func() { ui.Box(c).Size(width, 3).Radius(2).Background(col) })
				if b.Clicked() {
					a.jumpToTurn(c, turns[i])
				}
			}
			a.turnPicker(c, turns, current, true)
		})
	})
}

// Retarget from the currently painted point when scrolling crosses another turn.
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

func (a *App) turnPicker(c *ui.Context, turns []conversationTurn, current int, rail bool) {
	position := fmt.Sprintf(S("turn.position"), current+1, len(turns))
	trigger := ui.ButtonBase(c.Key(a.selected)).Size(a.actionSize(), a.actionSize()).
		Padding(0, Space4).Radius(RadiusPill).Label(S("turn.title")).Description(position).Tooltip(position)
	open := ui.Local(trigger, "open", func() bool { return false })
	if trigger.Clicked() {
		*open = !*open
	}
	trigger.Expanded(*open)
	if !rail {
		trigger.Material(a.pal.controlGlass())
		if *open || trigger.Pressed() {
			trigger.Material(a.pal.controlGlassPressed())
		} else if trigger.Hovered() {
			trigger.Material(a.pal.controlGlassHover())
		}
	} else if trigger.Pressed() {
		trigger.Background(a.pal.Selected.Alpha(.28))
	} else if trigger.Hovered() {
		trigger.Background(a.pal.Hover.Alpha(.18))
	}
	trigger.Children(func() {
		count := fmt.Sprintf("%d/%d", current+1, len(turns))
		if len(turns) >= 100 {
			count = fmt.Sprint(current + 1)
		}
		ui.Text(c, count).FontSize(FontLabel).Bold().TextColor(a.pal.AccentText)
	})
	pick := ui.PopoverBase(c, trigger, open, func(panel ui.Element) {
		w, h := c.Size()
		if rail {
			panel.AttachTo(trigger, ui.AnchorTopStart, ui.AnchorTopEnd).MarginRight(Space8)
		} else {
			panel.AttachTo(trigger, ui.AnchorBottomEnd, ui.AnchorTopEnd).MarginTop(Space8)
		}
		a.popoverSurface(panel.Width(min(float32(304), w-2*Space16)).Radius(RadiusPanel).Clip())
		ui.Row(c).AlignItems(ui.Center).Padding(Space12).Gap(Space8).Children(func() {
			ui.Text(c, S("turn.title")).FontSize(FontBodySm).Bold().TextColor(a.pal.Text).Grow(1)
			if b := bareIconSquare(c, "arrow-up", S("turn.previous"), a.actionSize()).Disabled(current == 0); b.Clicked() {
				a.jumpToTurn(c, turns[current-1])
				*open = false
				trigger.Focus()
			}
			if b := bareIconSquare(c, "arrow-down", S("turn.next"), a.actionSize()).Disabled(current == len(turns)-1); b.Clicked() {
				a.jumpToTurn(c, turns[current+1])
				*open = false
				trigger.Focus()
			}
		})
		ui.Scroll(c.Key("turn-options")).MaxHeight(min(float32(320), h*.42)).Padding(0, Space8, Space8, Space8).Children(func() {
			for i, turn := range turns {
				prompt := turnPrompt(turn.prompt)
				label := fmt.Sprintf("%d · %s", i+1, prompt)
				b := ui.ButtonBase(c).Label(label).MinHeight(a.actionSize()).Padding(Space4, Space8).
					Radius(RadiusControl).Gap(Space8).Justify(ui.Start).FillWidth().Material(a.pal.controlGlass())
				if i == current {
					b.Material(a.pal.controlGlassPressed()).Description(S("turn.current")).AutoFocus()
				} else if b.Hovered() || b.Pressed() {
					b.Material(a.pal.controlGlassHover())
				}
				b.Children(func() {
					ui.Text(c, fmt.Sprint(i+1)).FontSize(FontLabel).TextColor(a.pal.AccentText).MinWidth(Space24)
					ui.Text(c, prompt).FontSize(12).TextColor(a.pal.Text).Grow(1).MaxLines(1)
				})
				if b.Clicked() {
					a.jumpToTurn(c, turn)
					*open = false
					trigger.Focus()
				}
			}
		})
	})
	if pick.Dismissed() {
		trigger.Focus()
	}
}
