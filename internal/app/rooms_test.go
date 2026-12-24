package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type roomsFixture struct {
	testFixture
	rooms []core. // roomsFixture is a runtime with group chats: three sessions and one room, the
		// shape a Hermes gateway reports.
		// rooms is what Rooms answers, and roomsErr what it fails with. A runtime
		// without groups sets unsupported.
		// transcriptMore and transcriptCursor are what the room's log reports about
		// the page it returned.
		// calls counts Rooms calls, so a test can tell a re-read from a redraw.
		// failure, when set, is read on every call so a test can make the next read
		// fail: the fixture is copied into the client, so a plain field would never
		// be seen again.
		// roomsFailure is the mutable half of the fixture: whether the runtime's next
		// groups read works.
		// aRoom is one room as the fixture reports it: two agents seated, one working.
		// roomsTestApp builds an app whose Hermes source has group chats. The fixture
		// answers before Add returns, so the first frame already has them.
		// A gateway that does not know the groups methods answers -32601. That is a
		// runtime without group chats, not a failure: the section is absent and the
		// window says nothing about it.
		// A room row is a conversation row: clicking it puts the room's log in the
		// transcript pane, with each member's message attributed to that member.
		// A room is not a session: there is nothing to select in the session list,
		// so the window must not have decided an inventory from a missing session.
		// And it takes no composer: replying is groups.send, which this window
		// does not do.
		// The runtime announces a change; the list re-reads and the sidebar keeps its
		// identity, so focus and scroll do not jump — the defect a rebuilt list caused
		// the last time a live update touched the sidebar.
		// The list's key function is installed while the sidebar is drawn.
		// The runtime's event goes through the client, which owns the re-read; the
		// window only redraws.
		// A filter that hides every conversation must still say so and offer the way
		// back. The room section sits above the conversations and is never filtered, so
		// the list is not empty — which means the empty-result explanation has to
		// become a row of its own instead of the list's empty state.
		// The room section is still there: the panel has no condition a room could
		// satisfy. It is one focusable row, and a list row's group wrapper carries
		// the same name — so the row is counted by role, not by name alone.
		// And the conversations say what happened, once, with their way out.
		// With nothing filtered the explanation is gone: it describes a state, and
		// the state has ended.
		// A room whose log has more above the page it returned must not draw the pane as
		// a complete read. The page's own HasMore is the only honest source for that, and
		// it used to be hardcoded false.
		// A real groups failure is not invisible. The section keeps the rooms it last
		// read and says, in one line, that it could not read them again — the client's
		// roomErr is what carries that, and nothing read it before.
		// The runtime's next read fails for real: not a runtime without groups, a
		// failure.
		// The rooms are still the last known ones: a failed read is not a disbanded
		// room.
		// A later read that works retires the line: it describes a state, and the
		// state has ended.
		// A room's log is cut to its newest page, so the pane opens at the tail. What
		// it must not do is offer to load what it cannot: the "load earlier" button
		// belongs to the session path, and asking it for a room would page a
		// conversation that is not one. The cut is still stated, in one grey sentence.
		// The fixture's log fits in one page: nothing was cut, so nothing is said.
		// Cut, it says so — and still offers no button, because there is no page
		// before the tail to ask for.
		Room
	roomsErr         error
	transcript       []core.Event
	transcriptMore   bool
	transcriptCursor string
	calls            *atomic.Int64
	failure          *roomsFailure
}

type roomsFailure struct {
	mu  sync.Mutex
	err error
}

func (f *roomsFailure) set(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}
func (f *roomsFailure) get() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}
func (f roomsFixture) Rooms(context.Context) ([]core.Room, error) {
	if f.calls != nil {
		f.calls.Add(1)
	}
	if f.failure != nil {
		if err := f.failure.get(); err != nil {
			return nil, err
		}
	}
	if f.roomsErr != nil {
		return nil, f.roomsErr
	}
	return f.rooms, nil
}
func (f roomsFixture) RoomTranscript(_ context.Context, k core.SessionKey, _ int) (adapter.TranscriptPage, error) {
	if _, ok := core.RoomIDOf(k); !ok {
		return adapter.TranscriptPage{}, &adapter.NoSession{ID: k.ID}
	}
	return adapter.TranscriptPage{Events: f.transcript, HasMore: f.transcriptMore, Cursor: f.transcriptCursor}, nil
}

func aRoom(source core.SourceID) core.Room {
	return core.Room{Source: source, ID: "r-1", Name: "Roost iteration", Members: []core.RoomMember{{ID: "dev", Profile: "dev", Handle: "dev"}, {ID: "pm", Profile: "pm", Handle: "pm"}}, Driver: core.RoomDriver{Running: true, Working: true, RunningN: 1, Settled: 4}, Activity: []core.RoomActivity{{MemberID: "dev", Status: "running", Tool: "terminal"}}, LatestSeq: 9, Updated: time.Unix(100, 0)}
}

func roomsTestApp(t *testing.T, fixture roomsFixture) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "demo", Kind: core.KindHermes, Name: "Demo"}, func(core.Source) (adapter.Adapter, error) {
		return fixture, nil
	})
	waitForApp(t, a, func() bool {
		return len(a.client.Sessions()) == 3
	})
	waitForApp(t, a, func() bool {
		return len(a.client.Rooms()) > 0
	})
	a.setInventory(inventoryHermes)
	return a
}

func TestGatewayWithoutGroupsDrawsNoRoomSection(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "demo", Kind: core.KindHermes, Name: "Demo"}, func(core.Source) (adapter.Adapter, error) {
		return roomsFixture{roomsErr: &adapter.Unsupported{What: "group chats"}}, nil
	})
	waitForApp(t, a, func() bool {
		return len(a.client.Sessions()) == 3
	})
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

func TestRoomRowOpensTheLogAsTheTranscript(t *testing.T) {
	room := aRoom("demo")
	fixture := roomsFixture{rooms: []core.Room{room}, transcript: []core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleUser, Text: "有人吗", At: time.Unix(10, 0)}, {ID: "e2", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "在。", Speaker: "pm", At: time.Unix(11, 0)}}}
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
	waitForApp(t, a, func() bool {
		return len(a.transcript.Get()) == 2
	})
	if a.loadErr.Get() != nil {
		t.Fatalf("reading the room's log failed: %v", a.loadErr.Get())
	}
	if got := a.transcript.Get()[0].Text; got != "有人吗" {
		t.Fatalf("first event = %q", got)
	}
	if got := a.transcript.Get()[1].Speaker; got != "pm" {
		t.Fatalf("the reply is attributed to %q, want pm", got)
	}
	if !a.hasSel.Get() || a.selected.Get() != found.room.Key() {
		t.Fatalf("selection = %+v (hasSel %v)", a.selected.Get(), a.hasSel.Get())
	}
	if caps := a.capsOf(a.selected.Get()); caps.Has(core.CapSend) {
		t.Fatalf("a room reports CapSend: %v", caps)
	}
}

func TestGroupsChangedReReadsRoomsAndKeepsTheListKeys(t *testing.T) {
	var calls atomic.Int64
	room := aRoom("demo")
	a := roomsTestApp(t, roomsFixture{rooms: []core.Room{room}, calls: &calls})
	before := len(a.sidebarItems())
	// The sidebar list is made by the view; before the first frame there is
	// nothing to read its key function from.
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	key := a.sidebarList.Key
	if key == nil {
		t.Fatal("the sidebar list has no key after a frame")
	}
	beforeKeys := make([]any, before)
	for i := range beforeKeys {
		beforeKeys[i] = key(i)
	}
	reads := calls.Load()
	a.client.Apply(core.Notice{Source: "demo", RoomsChanged: true})
	waitForApp(t, a, func() bool {
		return calls.Load() > reads
	})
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

func TestFilteredEmptyConversationsStillExplainThemselvesUnderRooms(t *testing.T) {
	room := aRoom("demo")
	a := roomsTestApp(t, roomsFixture{rooms: []core.Room{room}})
	a.sidebarNav.query = "zzz-no-such-conversation"
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if n := countRoleNamed(tt, ui.RoleButton, S("rooms.section")); n != 1 {
		t.Fatalf("the room section is drawn %d times with a filter active, want 1", n)
	}
	if n := countRoleNamed(tt, ui.RoleButton, roomRowLabel(room)); n != 1 {
		t.Fatalf("the room row is drawn %d times, want 1", n)
	}
	if n := countTextNamed(tt, S("sidebar.noMatches")); n != 1 {
		t.Fatalf("the empty result is explained %d times, want 1", n)
	}
	if n := countNamed(tt, S("sidebar.clearFilters")); n != 1 {
		t.Fatalf("%q is offered %d times, want 1", S("sidebar.clearFilters"), n)
	}
	a.sidebarNav.query = ""
	a.refresh()
	tt.Frame()
	if n := countTextNamed(tt, S("sidebar.noMatches")); n != 0 {
		t.Fatalf("the empty result is explained with nothing filtered (%d nodes)", n)
	}
}

func TestRoomTranscriptMoreComesFromThePage(t *testing.T) {
	room := aRoom("demo")
	a := roomsTestApp(t, roomsFixture{rooms: []core.Room{room}, transcript: []core.Event{{ID: "e2", Kind: core.EventMessage, Role: core.RoleUser, Text: "newest"}}, transcriptMore: true, transcriptCursor: "41"})
	a.open(room.Key())
	waitForApp(t, a, func() bool {
		return len(a.transcript.Get()) == 1
	})
	if !a.transcriptMore.Get() {
		t.Fatal("a page that said older events exist was drawn as a complete read")
	}
	if a.historyCursor.Get() == "" {
		t.Fatal("the page's cursor was dropped, so the pane cannot say where it is")
	}
}

func TestAFailedGroupsReadIsSaidUnderTheHeading(t *testing.T) {
	room := aRoom("demo")
	var calls atomic.Int64
	fail := &roomsFailure{}
	a := roomsTestApp(t, roomsFixture{rooms: []core.Room{room}, calls: &calls, failure: fail})
	fail.set(errors.New("gateway said no"))
	a.client.Apply(core.Notice{Source: "demo", RoomsChanged: true})
	waitForApp(t, a, func() bool {
		return a.client.RoomErr("demo") != nil
	})
	if rooms := a.client.Rooms(); len(rooms) != 1 || rooms[0].ID != room.ID {
		t.Fatalf("a failed re-read dropped the rooms: %+v", rooms)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if n := countTextNamed(tt, S("rooms.unavailable")); n != 1 {
		t.Fatalf("%q is drawn %d times, want 1", S("rooms.unavailable"), n)
	}
	if n := countRoleNamed(tt, ui.RoleButton, S("rooms.section")); n != 1 {
		t.Fatalf("the section is still drawn %d times, want 1", n)
	}
	fail.set(nil)
	a.client.Apply(core.Notice{Source: "demo", RoomsChanged: true})
	waitForApp(t, a, func() bool {
		return a.client.RoomErr("demo") == nil
	})
	tt.Frame()
	if n := countTextNamed(tt, S("rooms.unavailable")); n != 0 {
		t.Fatalf("the failure line outlived the failure (%d nodes)", n)
	}
}

func TestTruncatedRoomSaysSoInsteadOfOfferingADeadButton(t *testing.T) {
	room := aRoom("demo")
	a := roomsTestApp(t, roomsFixture{rooms: []core.Room{room}, transcript: []core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleUser, Text: "有人吗", At: time.Unix(10, 0)}, {ID: "e2", Kind: core.EventMessage, Role: core.RoleAssistant, Speaker: "pm", Text: "在。", At: time.Unix(11, 0)}}})
	a.open(room.Key())
	waitForApp(t, a, func() bool {
		return !a.loading.Get() && len(a.transcript.Get()) == 2
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if n := countTextNamed(tt, S("rooms.truncated")); n != 0 {
		t.Fatalf("a complete room says its log was cut (%d nodes)", n)
	}
	a.transcriptMore.Set(true)
	tt.Frame()
	if n := countTextNamed(tt, S("rooms.truncated")); n != 1 {
		t.Fatalf("a truncated room is explained %d times, want 1", n)
	}
	if n := countNamed(tt, S("history.loadEarlier")); n != 0 {
		t.Fatalf("a room offers %q, which cannot load anything", S("history.loadEarlier"))
	}
}
