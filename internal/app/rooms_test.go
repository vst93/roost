package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// roomsFixture is a runtime with group chats: three sessions and one room, the
// shape a Hermes gateway reports.
type roomsFixture struct {
	groupFixture
	// rooms is what Rooms answers, and roomsErr what it fails with. A runtime
	// without groups sets unsupported.
	rooms      []core.Room
	roomsErr   error
	transcript []core.Event
	// calls counts Rooms calls, so a test can tell a re-read from a redraw.
	calls *int
}

func (f roomsFixture) Rooms(context.Context) ([]core.Room, error) {
	if f.calls != nil {
		*f.calls++
	}
	if f.roomsErr != nil {
		return nil, f.roomsErr
	}
	return f.rooms, nil
}

func (f roomsFixture) RoomTranscript(_ context.Context, k core.SessionKey, _ int) ([]core.Event, error) {
	if _, ok := core.RoomIDOf(k); !ok {
		return nil, &adapter.NoSession{ID: k.ID}
	}
	return f.transcript, nil
}

// aRoom is one room as the fixture reports it: two agents seated, one working.
func aRoom(source core.SourceID) core.Room {
	return core.Room{
		Source: source,
		ID:     "r-1",
		Name:   "Roost iteration",
		Members: []core.RoomMember{
			{ID: "dev", Profile: "dev", Handle: "dev"},
			{ID: "pm", Profile: "pm", Handle: "pm"},
		},
		Driver:    core.RoomDriver{Running: true, Working: true, RunningN: 1, Settled: 4},
		Activity:  []core.RoomActivity{{MemberID: "dev", Status: "running", Tool: "terminal"}},
		LatestSeq: 9,
		Updated:   time.Unix(100, 0),
	}
}

// roomsTestApp builds an app whose Hermes source has group chats. The fixture
// answers before Add returns, so the first frame already has them.
func roomsTestApp(t *testing.T, fixture roomsFixture) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "demo", Kind: core.KindHermes, Name: "Demo"},
		func(core.Source) (adapter.Adapter, error) { return fixture, nil })
	waitForApp(t, a, func() bool { return len(a.client.Sessions()) == 3 })
	waitForApp(t, a, func() bool { return len(a.client.Rooms()) > 0 })
	return a
}

// A gateway that does not know the groups methods answers -32601. That is a
// runtime without group chats, not a failure: the section is absent and the
// window says nothing about it.
func TestGatewayWithoutGroupsDrawsNoRoomSection(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "demo", Kind: core.KindHermes, Name: "Demo"},
		func(core.Source) (adapter.Adapter, error) {
			return roomsFixture{roomsErr: &adapter.Unsupported{What: "group chats"}}, nil
		})
	waitForApp(t, a, func() bool { return len(a.client.Sessions()) == 3 })

	if rooms := a.client.Rooms(); len(rooms) != 0 {
		t.Fatalf("a runtime without groups reported %d rooms", len(rooms))
	}
	if items := a.roomItems(); len(items) != 0 {
		t.Fatalf("the room section is drawn with nothing in it: %+v", items)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if n := countTextNamed(tt, S("rooms.section")); n != 0 {
		t.Fatalf("the section heading is drawn by a runtime without groups (%d nodes)", n)
	}
}

// A room row is a conversation row: clicking it puts the room's log in the
// transcript pane, with each member's message attributed to that member.
func TestRoomRowOpensTheLogAsTheTranscript(t *testing.T) {
	room := aRoom("demo")
	fixture := roomsFixture{rooms: []core.Room{room}, transcript: []core.Event{
		{ID: "e1", Kind: core.EventMessage, Role: core.RoleUser, Text: "有人吗", At: time.Unix(10, 0)},
		{ID: "e2", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "在。", Speaker: "pm", At: time.Unix(11, 0)},
	}}
	a := roomsTestApp(t, fixture)

	items := a.sidebarItems()
	var found *sidebarItem
	for i := range items {
		if items[i].room.ID == room.ID {
			found = &items[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("the room is not in the sidebar: %+v", items)
	}
	if found.room.Name != "Roost iteration" || len(found.room.Members) != 2 {
		t.Fatalf("room row lost its facts: %+v", found.room)
	}

	a.open(found.room.Key())
	waitForApp(t, a, func() bool { return len(a.transcript) == 2 })
	if a.loadErr != nil {
		t.Fatalf("reading the room's log failed: %v", a.loadErr)
	}
	if got := a.transcript[0].Text; got != "有人吗" {
		t.Fatalf("first event = %q", got)
	}
	if got := a.transcript[1].Speaker; got != "pm" {
		t.Fatalf("the reply is attributed to %q, want pm", got)
	}
	// A room is not a session: there is nothing to select in the session list,
	// so the window must not have decided an inventory from a missing session.
	if !a.hasSel || a.selected != found.room.Key() {
		t.Fatalf("selection = %+v (hasSel %v)", a.selected, a.hasSel)
	}
	// And it takes no composer: replying is groups.send, which this window
	// does not do.
	if caps := a.capsOf(a.selected); caps.Has(core.CapSend) {
		t.Fatalf("a room reports CapSend: %v", caps)
	}
}

// The runtime announces a change; the list re-reads and the sidebar keeps its
// identity, so focus and scroll do not jump — the defect a rebuilt list caused
// the last time a live update touched the sidebar.
func TestGroupsChangedReReadsRoomsAndKeepsTheListKeys(t *testing.T) {
	calls := 0
	room := aRoom("demo")
	a := roomsTestApp(t, roomsFixture{rooms: []core.Room{room}, calls: &calls})

	before := len(a.sidebarItems())
	key := a.sidebarList.Key
	if key == nil {
		// The list's key function is installed while the sidebar is drawn.
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		key = a.sidebarList.Key
	}
	beforeKeys := make([]any, before)
	for i := range beforeKeys {
		beforeKeys[i] = key(i)
	}
	reads := calls

	// The runtime's event goes through the client, which owns the re-read; the
	// window only redraws.
	a.client.Apply(core.Notice{Source: "demo", RoomsChanged: true})
	waitForApp(t, a, func() bool { return calls > reads })

	after := len(a.sidebarItems())
	if after != before {
		t.Fatalf("the sidebar grew from %d to %d rows on a room change", before, after)
	}
	for i := range beforeKeys {
		if got := key(i); fmt.Sprint(got) != fmt.Sprint(beforeKeys[i]) {
			t.Fatalf("row %d changed identity: %v -> %v", i, beforeKeys[i], got)
		}
	}
}

// A filter that hides every conversation must still say so and offer the way
// back. The room section sits above the conversations and is never filtered, so
// the list is not empty — which means the empty-result explanation has to
// become a row of its own instead of the list's empty state.
func TestFilteredEmptyConversationsStillExplainThemselvesUnderRooms(t *testing.T) {
	room := aRoom("demo")
	a := roomsTestApp(t, roomsFixture{rooms: []core.Room{room}})

	a.sidebarNav.query = "zzz-no-such-conversation"
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	// The room section is still there: the panel has no condition a room could
	// satisfy. It is one focusable row, and a list row's group wrapper carries
	// the same name — so the row is counted by role, not by name alone.
	if n := countRoleNamed(tt, ui.RoleButton, S("rooms.section")); n != 1 {
		t.Fatalf("the room section is drawn %d times with a filter active, want 1", n)
	}
	if n := countRoleNamed(tt, ui.RoleButton, roomRowLabel(room)); n != 1 {
		t.Fatalf("the room row is drawn %d times, want 1", n)
	}
	// And the conversations say what happened, once, with their way out.
	if n := countTextNamed(tt, S("sidebar.noMatches")); n != 1 {
		t.Fatalf("the empty result is explained %d times, want 1", n)
	}
	if n := countNamed(tt, S("sidebar.clearFilters")); n != 1 {
		t.Fatalf("%q is offered %d times, want 1", S("sidebar.clearFilters"), n)
	}

	// With nothing filtered the explanation is gone: it describes a state, and
	// the state has ended.
	a.sidebarNav.query = ""
	tt.Frame()
	if n := countTextNamed(tt, S("sidebar.noMatches")); n != 0 {
		t.Fatalf("the empty result is explained with nothing filtered (%d nodes)", n)
	}
}
