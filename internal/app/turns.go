package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

const turnGutter = Space32 + Space16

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

func conversationTurns(events []core.Event) []conversationTurn {
	var turns []conversationTurn
	for i, e := range events {
		if e.Kind == core.EventMessage && e.Role == core.RoleUser {
			turns = append(turns, conversationTurn{row: i, prompt: e.Text})
		}
	}
	return turns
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

func (a *App) jumpToTurn(turn conversationTurn) {
	a.turnJump = turnJumpState{id: a.transcript[turn.row].ID}
	a.following = false
	a.list.FollowEnd = false
	a.list.ScrollTo(turn.row, ui.Start)
	a.refresh()
}

func (a *App) turnRail(c *ui.Context, turns []conversationTurn, inset float32) {
	// Reserve a gutter in the transcript. The rail floats within it above the
	// scroll edge and never shares the composer's or transcript's hit area.
	ui.Column(c).Absolute().Right(Space4).Top(inset).Bottom(Space16).Justify(ui.Center).
		PassThrough().ZIndex(1).Children(func() {
		ui.Column(c).Padding(Space4, 0).AlignItems(ui.Center).Radius(RadiusPill).
			Border(1, a.pal.Hairline.Alpha(.5)).Material(a.pal.chrome()).Children(func() {
			current := a.currentTurn(turns)
			if b := bareIconSquare(c, "arrow-up", S("turn.previous"), a.actionSize()).Disabled(current == 0); b.Clicked() {
				a.jumpToTurn(turns[current-1])
			}
			a.turnPicker(c, turns, current, true)
			if b := bareIconSquare(c, "arrow-down", S("turn.next"), a.actionSize()).Disabled(current == len(turns)-1); b.Clicked() {
				a.jumpToTurn(turns[current+1])
			}
		})
	})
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
	if *open || trigger.Hovered() || trigger.Pressed() {
		trigger.Background(a.pal.Selected)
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
		a.pal.Elevation(panel.Width(min(float32(304), w-2*Space16)).Radius(RadiusPanel).Clip().
			Background(a.pal.Elevated))
		ui.Row(c).AlignItems(ui.Center).Padding(Space12).Gap(Space8).Children(func() {
			ui.Text(c, S("turn.title")).FontSize(FontBodySm).Bold().TextColor(a.pal.Text).Grow(1)
			ui.Text(c, fmt.Sprintf("%d / %d", current+1, len(turns))).FontSize(FontLabel).TextColor(a.pal.Text2)
		})
		ui.Scroll(c.Key("turn-options")).MaxHeight(min(float32(320), h*.42)).Padding(0, Space8, Space8, Space8).Children(func() {
			for i, turn := range turns {
				prompt := strings.Join(strings.Fields(turn.prompt), " ")
				if chars := []rune(prompt); len(chars) > 100 {
					prompt = string(chars[:100]) + "…"
				}
				label := fmt.Sprintf("%d · %s", i+1, prompt)
				b := ui.ButtonBase(c).Label(label).MinHeight(a.actionSize()).Padding(Space4, Space8).
					Radius(RadiusControl).Gap(Space8).Justify(ui.Start).FillWidth()
				if i == current {
					b.Background(a.pal.Selected).Description(S("turn.current")).AutoFocus()
				} else if b.Hovered() || b.Pressed() {
					b.Background(a.pal.Hover)
				}
				b.Children(func() {
					ui.Text(c, fmt.Sprint(i+1)).FontSize(FontLabel).TextColor(a.pal.AccentText).MinWidth(Space24)
					ui.Text(c, prompt).FontSize(12).TextColor(a.pal.Text).Grow(1).MaxLines(1)
				})
				if b.Clicked() {
					a.jumpToTurn(turn)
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
