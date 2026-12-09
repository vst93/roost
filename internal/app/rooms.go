package app

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// Group chats in the sidebar.
//
// A room is drawn as its own section above the conversations, inside the same
// inventory, because it is a different kind of thing: a conversation is one
// agent's turn-taking, a room is several agents answering one shared log. They
// share the window's one navigation gesture — a row here is a pane there — and
// nothing else.
//
// The section is deliberately outside the filter panel's reach. A room has no
// status, no draft and no pin, so a filter that narrows conversations has
// nothing to say about it; hiding rooms because a person filtered by status
// would make them disappear for a reason the panel never mentioned. The
// heading's count is therefore only ever the conversations' count.

// roomItems is the room section: one heading, then one row per room.
//
// It returns nothing at all when this inventory's runtimes have no rooms, which
// is what an older gateway that refuses the groups methods produces. No
// heading, no empty state, no error: a runtime without group chats simply has
// no group chats.
func (a *App) roomItems() []sidebarItem {
	rooms := a.inventoryRooms()
	if len(rooms) == 0 {
		return nil
	}
	out := []sidebarItem{{roomHeader: true, roomCount: len(rooms)}}
	if a.collapsedRooms {
		return out
	}
	for i := range rooms {
		out = append(out, sidebarItem{room: rooms[i]})
	}
	return out
}

// inventoryRooms is this inventory's rooms, newest activity first. The client
// already sorts across sources; this keeps only the sources this inventory
// draws.
func (a *App) inventoryRooms() []core.Room {
	rooms := a.client.Rooms()
	out := make([]core.Room, 0, len(rooms))
	for _, r := range rooms {
		if inventoryOf(a.sourceOf(r.Source).Kind) == a.inventory {
			out = append(out, r)
		}
	}
	return out
}

// roomSectionHeader draws the section's heading, in the same inset block as a
// session section's.
func (a *App) roomSectionHeader(c *ui.Context, it sidebarItem) {
	row := ui.Row(c).FillWidth().Padding(Space12, Space16, Space8, Space16).Gap(Space8).AlignItems(ui.Center).
		MinHeight(a.tapMin()).Radius(RadiusControl).
		Focusable().Role(ui.RoleButton).Label(S("rooms.section")).Transition(colourTransition(c))
	if row.Hovered() {
		row.Background(a.pal.hoverWash())
	}
	row.Children(func() {
		name := "chevron-down"
		if a.collapsedRooms {
			name = "chevron-right"
		}
		ui.Icon(c, icon(name)).Size(11, 11).TextColor(a.pal.Text3)
		ui.Text(c, S("rooms.section")).FontSize(FontLabel).Bold().
			LetterSpacing(TrackingLabel(FontLabel)).TextColor(a.pal.Text3)
		ui.Text(c, fmt.Sprint(it.roomCount)).FontSize(11).TextColor(a.pal.Text3)
	})
	if row.Clicked() {
		a.collapsedRooms = !a.collapsedRooms
		a.refresh()
	}
}

// roomRow draws one room: its name, how many agents are seated, and what the
// room is doing now.
func (a *App) roomRow(c *ui.Context, r core.Room, selectedBounds *ui.Rect) {
	k := r.Key()
	sel := a.hasSel && a.selected == k
	ui.Column(c).Padding(0, Space12).Children(func() {
		e := ui.Column(c).Padding(Space4, Space16).Gap(Space4).Height(RowHeight).Justify(ui.Center).Radius(RadiusControl).
			Transition(colourTransition(c)).
			Focusable().Role(ui.RoleButton).AccessSelected(sel).Label(roomRowLabel(r))
		if sel {
			*selectedBounds = e.Bounds()
			e.DrawOver(func(_ *ui.Painter, rect ui.Rect) {
				if *selectedBounds != rect {
					c.Invalidate()
				}
			})
		} else if e.Hovered() {
			e.Background(a.pal.hoverWash())
		}
		e.Children(func() {
			title := ui.Text(c, r.Name).FontSize(FontBodySm).FixedLineHeight(18).TextColor(a.pal.Text).MaxLines(1)
			if sel {
				title.Bold()
			}
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf(S("rooms.agents"), len(r.Members))).FontSize(FontLabel).
					TextColor(a.pal.Text3).Grow(1).MaxLines(1)
				if status, tool := roomActivity(r); status != "" {
					ui.Text(c, status).FontSize(FontLabel).TextColor(a.pal.Text3).MaxLines(1)
					if tool != "" {
						ui.Text(c, tool).Font(MonoCode).FontSize(11).TextColor(a.pal.Text3).MaxLines(1)
					}
				}
			})
		})
		e.OnClick(func() { a.open(k) })
	})
}

// roomRowLabel is the row's accessible name: the same three facts the row
// draws, in one sentence, because a reader gets no layout.
func roomRowLabel(r core.Room) string {
	label := r.Name + " · " + fmt.Sprintf(S("rooms.agents"), len(r.Members))
	if status, tool := roomActivity(r); status != "" {
		label += " · " + status
		if tool != "" {
			label += " " + tool
		}
	}
	return label + " · " + string(r.Source) + " / " + r.ID
}

// roomActivity is what the room is doing, in the same vocabulary the session
// rows use: waiting on a person first, then working with the tool in hand, then
// nothing.
func roomActivity(r core.Room) (status, tool string) {
	if r.Driver.Blocked {
		return S("status.blocked"), ""
	}
	for _, act := range r.Activity {
		if act.Status == "running" || act.Status == "working" {
			return S("status.working"), act.Tool
		}
	}
	if r.Driver.Working || r.Driver.Running {
		return S("status.working"), ""
	}
	return "", ""
}

// roomHeaderTitle is what the window header calls a room. A room is not in the
// session list, so the ordinary title lookup has nothing to find.
func (a *App) roomTitle(k core.SessionKey) (string, bool) {
	r, ok := a.client.Room(k)
	if !ok {
		return "", false
	}
	return r.Name, true
}

// loadRoom reads a room's conversation into the transcript pane.
//
// It runs on the same path a session read does, with the same cancellation
// discipline: switching away must not leave a read running against a pane that
// has moved on.
func (a *App) loadRoom(k core.SessionKey) {
	if a.loadCancel != nil {
		a.loadCancel()
		a.loadCancel = nil
	}
	a.loadSeq++
	seq, cl := a.loadSeq, a.client
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	a.loadCancel = cancel
	go func() {
		defer cancel()
		evs, err := cl.RoomTranscript(ctx, k, 500)
		a.update(func() {
			if a.client != cl || a.selected != k || !a.hasSel || a.loadSeq != seq {
				return
			}
			a.loadCancel = nil
			a.loading = false
			if err != nil {
				a.loadErr = err
				return
			}
			a.loadErr = nil
			// A room's log is read whole, not paged: the gateway caps one
			// answer at 500 events, which is what a room holds in a sitting,
			// and there is no cursor to walk backwards with.
			a.transcript = evs
			a.transcriptMore, a.transcriptOlder, a.transcriptHistoryFull = false, false, false
			a.historyCursor = ""
			a.transcriptOlder = false
			a.rememberTranscript(k)
			a.reindexFind()
			if a.restoreOnLoad {
				a.restoreReading(k)
				a.restoreOnLoad = false
			}
			a.finishResultFind()
		})
	}()
}
