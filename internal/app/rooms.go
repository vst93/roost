package app

import (
	"context"
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"time"
)

func (a *App) roomItems() []sidebarItem { // Group chats in the sidebar.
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
	// inventoryRooms is this inventory's rooms, newest activity first. The client
	// already sorts across sources; this keeps only the sources this inventory
	// draws.
	// roomSectionHeader draws the section's heading, in the same inset block as a
	// session section's: both go through sectionHeading, so a room heading cannot
	// drift into a slightly different row.
	// TODO(mygo 1.0): this handler changes a.collapsedRooms, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	// A groups read that failed is said once, under the heading, rather than
	// as an empty section: the rooms listed above it are the last ones that
	// were read, and the person needs to know they may be stale.
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// roomsUnavailable reports whether any source this inventory draws failed its
	// last groups read. It is per inventory for the same reason the section is: a
	// failure in a source this window is not showing is not this list's news.
	// roomRow draws one room: its name, how many agents are seated, and what the
	// room is doing now.
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// roomRowLabel is the row's accessible name: the same three facts the row
	// draws, in one sentence, because a reader gets no layout.
	// roomActivity is what the room is doing, in the same vocabulary the session
	// rows use: waiting on a person first, then working with the tool in hand, then
	// nothing.
	// roomHeaderTitle is what the window header calls a room. A room is not in the
	// session list, so the ordinary title lookup has nothing to find.
	// loadRoom reads a room's conversation into the transcript pane.
	//
	// It runs on the same path a session read does, with the same cancellation
	// discipline: switching away must not leave a read running against a pane that
	// has moved on.
	// A room's log is read from the start and cut to its newest page, so
	// the cursor it reports is the newest sequence read, not a way back
	// into the log: the pane shows the tail and says so when there is
	// more above it.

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
func (a *App) inventoryRooms() []core.Room {
	rooms := a.client.Rooms()
	out := make([]core.Room, 0, len(rooms))
	for _, r := range rooms {
		if inventoryOf(a.sourceOf(r.Source).Kind) == a.inventory.Get() {
			out = append(out, r)
		}
	}
	return out
}
func (a *App) roomSectionHeader(it sidebarItem) {
	ui.Column().Children(func() {
		row := a.sectionHeading(S("rooms.section"), fmt.Sprint(it.roomCount), a.collapsedRooms)
		row.OnClick(func() {
			a.collapsedRooms = !a.collapsedRooms
			a.refresh()
		})
		if a.roomsUnavailable() {
			ui.Row().Style(s.Padding(0, Space16, Space4, Space16)).Children(func() {
				ui.Text(S("rooms.unavailable")).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1))
			})
		}
	})
}
func (a *App) roomsUnavailable() bool {
	for _, conn := range a.inventoryConnections() {
		if a.client.RoomErr(conn.Source.ID) != nil {
			return true
		}
	}
	return false
}
func (a *App) roomRow(r core.Room, selectedBounds *ui.Rect) {
	k := r.Key()
	sel := a.hasSel.Peek() && a.selected.Peek() == k
	ui.Column().Style(s.Padding(0, Space12)).Children(func() {
		e := ui.Column().Style(s.Padding(Space4, Space16), s.Gap(Space4), s.Height(RowHeight), s.Justify(s.Center), s.Radius(RadiusControl), ui.Animate(colourTransition()), s.Hover(s.Background(a.pal.hoverWash()))).Focusable().Role(ui.RoleButton).AccessSelected(sel).Label(roomRowLabel(r))
		if sel {
			*selectedBounds = e.Bounds()
			e.DrawOver(func(_ *ui.Painter, rect ui.Rect) {
				if *selectedBounds != rect {
				}
			})
		}
		e.Children(func() {
			title := ui.Text(r.Name).Style(s.FontSize(FontBodySm), s.FixedLineHeight(18), s.TextColor(a.pal.Text), s.MaxLines(1))
			if sel {
				title.Style(s.FontWeight(s.Bold))
			}
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
				ui.Textf(S("rooms.agents"), len(r.Members)).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text3), s.Grow(1), s.MaxLines(1))
				if status, tool := roomActivity(r); status != "" {
					ui.Text(status).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text3), s.MaxLines(1))
					if tool != "" {
						ui.Text(tool).Style(s.Font(MonoCode), s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1))
					}
				}
			})
		})
		e.OnClick(func() {
			a.open(k)
		})
	})
}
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
func (a *App) roomTitle(k core.SessionKey) (string, bool) {
	r, ok := a.client.Room(k)
	if !ok {
		return "", false
	}
	return r.Name, true
}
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
		page, err := cl.RoomTranscript(ctx, k, 500)
		a.update(func() {
			if a.client != cl || a.selected.Get() != k || !a.hasSel.Get() || a.loadSeq != seq {
				return
			}
			a.loadCancel = nil
			a.loading.Set(false)
			if err != nil {
				a.loadErr.Set(err)
				return
			}
			a.loadErr.Set(nil)
			a.transcript.Set(page.Events)
			a.transcriptMore.Set(page.HasMore)
			a.transcriptOlder.Set(false)
			a.transcriptHistoryFull.Set(false)
			a.historyCursor.Set(page.Cursor)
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
