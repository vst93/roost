package app

import (
	"context"
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// The header's first job is to say which conversation this is. When the right
// cluster grows — herdr mode adds the Chat/Terminal switch on top of the usual
// action buttons — the title used to be the first thing squeezed, down to a
// single character and an ellipsis, while the working directory beside it kept
// its full width. A title nobody can read is not a header.

type headerFixture struct {
	events []core.Event
}

func (headerFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (headerFixture) Close() error { return nil }
func (headerFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{{
		ID: "w1:p2", Title: "Review the build", Agent: "pi", Status: core.StatusIdle,
		Runtime: "tui", Cwd: "/home/dev/apps/upload-service",
		Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t2", TabLabel: "Agent", TerminalID: "term2",
	}}, nil
}
func (f headerFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	if f.events != nil {
		return f.events, nil
	}
	return []core.Event{{ID: "a", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "hello"}}, nil
}
func (headerFixture) ReadScreen(context.Context, string) (adapter.Screen, error) {
	return adapter.Screen{Target: "w1:p2", Workspace: "w1", Tab: "w1:t2", Text: "pi"}, nil
}

// headerTitleWidth is how wide the session title renders at a window width.
func headerTitleWidth(t *testing.T, w int) (float32, bool) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return headerFixture{}, nil })
	waitConnState(t, a, "herdr", "connected")
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)

	tt := ui.NewTester(a.View, w, 820)
	tt.Frame()
	tt.Advance(300 * 1000 * 1000)
	tt.Frame()
	title, ok := tt.Access("Review the build")
	if !ok {
		return 0, false
	}
	return title.Bounds.W, true
}

// The title keeps a readable width even when the header is crowded, and the
// metadata beside it yields instead.
func TestHeaderTitleStaysReadableInHerdrMode(t *testing.T) {
	for _, w := range []int{1240, 1000, 900, 880} {
		got, ok := headerTitleWidth(t, w)
		if !ok {
			t.Fatalf("w=%d: the session title is not in the accessibility tree at all", w)
		}
		// "Review the build" needs about 110 points at 15-point bold. Requiring
		// half of that leaves room for the layout to shorten it with an
		// ellipsis while still naming the conversation.
		if got < 60 {
			t.Errorf("w=%d: the session title renders %.0f points wide, too narrow to read", w, got)
		}
	}
}

func TestOpeningHerdrChatDoesNotShowJumpToLatest(t *testing.T) {
	var events []core.Event
	for i := 1; i <= 24; i++ {
		events = append(events,
			core.Event{ID: fmt.Sprintf("q%d", i), Kind: core.EventMessage, Role: core.RoleUser, Text: fmt.Sprintf("Question %d", i)},
			core.Event{ID: fmt.Sprintf("a%d", i), Kind: core.EventMessage, Role: core.RoleAssistant, Text: fmt.Sprintf("Answer %d", i)},
		)
	}
	a := newTestNoSource(t)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"},
		func(core.Source) (adapter.Adapter, error) { return headerFixture{events: events}, nil })
	waitSessions(t, a)
	key := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	if err := a.local.Update(key, func(st *store.SessionLocal) {
		st.ScrollID = "q1"
		st.Follow = false
	}); err != nil {
		t.Fatal(err)
	}
	a.setInventory(inventoryHerdr)
	tt := ui.NewTester(a.View, 880, 600)
	tt.SetVibrancy(true)
	tt.Frame()
	if err := tt.Click("Review the build"); err != nil {
		t.Fatal(err)
	}
	waitLoad(t, a)
	tt.Frame()
	if a.selected != key || a.following || a.list.AtEnd() {
		t.Fatal("opening the conversation did not restore its saved reading position")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("chat.latest")); ok {
		t.Fatal("herdr conversation shows a Jump to the latest button")
	}
}
