package app

import (
	"context"
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"slices"
	"testing"
	"time"
)

type headerFixture struct {
	events []core. // The header's first job is to say which conversation this is. When the right
		// cluster grows — herdr mode adds the Chat/Terminal switch on top of the usual
		// action buttons — the title used to be the first thing squeezed, down to a
		// single character and an ellipsis, while the working directory beside it kept
		// its full width. A title nobody can read is not a header.
		// headerTitleWidth is how wide the session title renders at a window width.
		// The title keeps a readable width even when the header is crowded, and the
		// metadata beside it yields instead.
		// "Review the build" needs about 110 points at 15-point bold. Requiring
		// half of that leaves room for the layout to shorten it with an
		// ellipsis while still naming the conversation.
		// The list holds workspaces, so the conversation is opened by its key: its
		// pane is a tab of the workspace, not a row of the list.
		// Opening it for the first time starts at its newest message, whatever
		// position was stored: "open this conversation" means "show me the end".
		// Scrolling to the start loads older messages even without a pinned button.
		// The pane opened at its newest message, so this takes more than one notch:
		// what is asserted is that reaching the top asks for the page above it.
		Event
}

func (headerFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapKeys | core.CapTerminal
}
func (headerFixture) Close() error {
	return nil
}
func (headerFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{{ID: "w1:p2", Title: "Review the build", Agent: "pi", Status: core.StatusIdle, Runtime: "tui", Cwd: "/home/dev/apps/upload-service", Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t2", TabLabel: "Agent", TerminalID: "term2"}}, nil
}
func (f headerFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	if f.events != nil {
		return f.events, nil
	}
	return []core.Event{{ID: "a", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "hello"}}, nil
}
func (f headerFixture) TranscriptPage(ctx context.Context, id, before string, limit int) (adapter.TranscriptPage, error) {
	events, err := f.Transcript(ctx, id, limit)
	if err != nil {
		return adapter.TranscriptPage{}, err
	}
	end := len(events)
	if before != "" {
		end = slices.IndexFunc(events, func(event core.Event) bool {
			return event.ID == before
		})
		if end < 0 {
			return adapter.TranscriptPage{}, fmt.Errorf("unknown history cursor %q", before)
		}
	}
	start := max(0, end-limit)
	page := adapter.TranscriptPage{Events: events[start:end], HasMore: start > 0}
	if start < end {
		page.Cursor = events[start].ID
	}
	return page, nil
}
func (headerFixture) ReadScreen(context.Context, string) (adapter.Screen, error) {
	return adapter.Screen{Target: "w1:p2", Workspace: "w1", Tab: "w1:t2", Text: "pi"}, nil
}

func headerTitleWidth(t *testing.T, w int) (float32, bool) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return headerFixture{}, nil
	})
	waitConnState(t, a, "herdr", "connected")
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, float32(w), 820)
	if w < 1240 {
		tt.SetTitleBar(ui.TitleBar{Height: 32, Bottom: 28, Left: 76})
	}
	tt.Frame()
	tt.Advance(300 * 1000 * 1000)
	tt.Frame()
	inventory, hasInventory := tt.AccessByRole(ui.RoleRadio, "Herdr")
	_, hasAction := tt.AccessByRole(ui.RoleButton, S("header.unfoldAll"))
	if !hasInventory || !hasAction {
		t.Fatalf("w=%d: sidebar switch or conversation actions missing (switch=%v actions=%v)", w, hasInventory, hasAction)
	}
	if inventory.Bounds.W <= 0 || inventory.Bounds.H <= 0 {
		t.Fatalf("w=%d: sidebar switch has no box: %v", w, inventory.Bounds)
	}
	title, ok := tt.AccessNamed("Review the build")
	if !ok {
		return 0, false
	}
	return title.Bounds.W, true
}

func TestHeaderTitleStaysReadableInHerdrMode(t *testing.T) {
	for _, w := range []int{1240, 1000, 900, 880} {
		got, ok := headerTitleWidth(t, w)
		if !ok {
			t.Fatalf("w=%d: the session title is not in the accessibility tree at all", w)
		}
		if got < 60 {
			t.Errorf("w=%d: the session title renders %.0f points wide, too narrow to read", w, got)
		}
	}
}
func TestHerdrPagedChatKeepsHeaderClearAndCanJumpToLatest(t *testing.T) {
	var events []core.Event
	for i := 1; i <= 110; i++ {
		events = append(events, core.Event{ID: fmt.Sprintf("q%d", i), Kind: core.EventMessage, Role: core.RoleUser, Text: fmt.Sprintf("Question %d", i)}, core.Event{ID: fmt.Sprintf("a%d", i), Kind: core.EventMessage, Role: core.RoleAssistant, Text: fmt.Sprintf("Answer %d", i)})
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(a.ctx, core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return headerFixture{events: events}, nil
	})
	waitSessions(t, a)
	key := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	if err := a.local.Update(key, func(st *store.SessionLocal) {
		st.ScrollID = "q20"
		st.Follow = false
	}); err != nil {
		t.Fatal(err)
	}
	a.setInventory(inventoryHerdr)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.SetVibrancy(true)
	tt.Frame()
	a.open(key)
	waitLoad(t, a)
	tt.Frame()
	if a.selected.Get() != key || !a.following.Get() || !a.list.AtEnd() {
		t.Fatal("opening the conversation for the first time did not land on its newest message")
	}
	if button, ok := tt.AccessByRole(ui.RoleButton, S("history.loadEarlier")); ok {
		t.Errorf("a permanent Load earlier messages button is behind the floating header: %+v", button.Bounds)
	}
	for i := 0; i < 12 && !a.transcriptOlder.Get(); i++ {
		tt.Scroll(ui.Point{X: 700, Y: 300}, 0, -4000)
		tt.Frame()
	}
	if !a.transcriptOlder.Get() && a.transcriptMore.Get() {
		t.Fatal("scrolling to the top did not request older messages")
	}
	deadline := time.Now().Add(3 * time.Second)
	for a.transcriptOlder.Get() && time.Now().Before(deadline) {
		waitTickOf(a)
		tt.Frame()
	}
	if a.transcriptMore.Get() || len(a.transcript.Get()) != len(events) || a.list.AtEnd() {
		t.Fatal("loading earlier messages did not preserve the reading position")
	}
	if err := tt.Click(S("chat.latest")); err != nil {
		t.Fatal(err)
	}
	if !a.following.Get() || !a.list.AtEnd() {
		t.Fatal("the bottom Jump to the latest button did not return to the newest message")
	}
}
