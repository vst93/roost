package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

func TestSmallWheelStepsCanLeaveTheEndAgain(t *testing.T) {
	for _, precise := range []bool{false, true} {
		t.Run(fmt.Sprint(precise), func(t *testing.T) {
			a, tt := followTestApp(t)
			defer a.client.Close()
			p := ui.Point{X: 620, Y: 400}
			for pass := 0; pass < 2; pass++ {
				for i := 0; i < 16; i++ {
					tt.Wheel(p, 0, -6, precise, 0)
					tt.Frame()
				}
				tt.Advance(500 * time.Millisecond)
				tt.Frame()
				gap := a.transcriptScroll.MaxY() - a.transcriptScroll.Y()
				if gap <= FollowSlack || a.following.Peek() || a.list.AtEnd() {
					t.Fatalf("pass %d: gap=%g following=%v atEnd=%v", pass, gap, a.following.Peek(), a.list.AtEnd())
				}
				tt.Wheel(p, 0, 10000, precise, 0)
				tt.Advance(500 * time.Millisecond)
				tt.Frame()
				if !a.following.Peek() || !a.list.AtEnd() {
					t.Fatal("lost follow after returning to the end")
				}
			}
		})
	}
}

func TestTerminalSnapshotArrivingAfterMount(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	defer a.closeTerminal()
	a.platform = "android"
	attachWorkspaceFixture(t, a)
	tt := ui.NewTester(a.View, 420, 800)
	tt.Frame()
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	tt.Frame()
	waitTerminal(t, a)
	tt.Frame()
	if a.term.phone != nil {
		a.term.phone.mu.Lock()
		plain := a.term.phone.plain
		a.term.phone.mu.Unlock()
		if !strings.Contains(strings.TrimSpace(plain), strings.TrimSpace(rawShellPrompt)) {
			t.Fatalf("snapshot never replaced loading: %q / %v", plain, tt.Texts())
		}
	} else if !tt.HasText(rawShellPrompt) {
		t.Fatalf("snapshot never replaced loading: %v", tt.Texts())
	}
}

func TestTurnsArriveAfterMount(t *testing.T) {
	a, tt := followTestApp(t)
	defer a.client.Close()
	events := append([]core.Event(nil), a.transcript.Peek()...)
	events[0].Role, events[10].Role = core.RoleUser, core.RoleUser
	a.transcript.Set(events)
	a.refresh()
	tt.Frame()
	if _, ok := tt.AccessNamed(fmt.Sprintf(S("turn.position"), 1, 2)); !ok {
		t.Fatal("missing turn navigation after loading history")
	}
}

func TestTerminalCoalescesHiddenHistoryReads(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	defer a.closeTerminal()
	attachWorkspaceFixture(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.openTerminal()
	waitTerminal(t, a)
	tt.Frame()
	before := a.transcriptFeed.Get()
	seq := a.loadSeq
	for range 10 {
		a.refreshTranscript()
		a.refresh()
		tt.Frame()
	}
	if after := a.transcriptFeed.Get(); len(before) == 0 || len(after) == 0 || &before[0] != &after[0] {
		t.Fatal("terminal refresh rebuilt the hidden transcript")
	}
	if a.loadSeq != seq {
		t.Fatal("terminal view kept reading hidden chat history")
	}
	a.openTerminal()
	waitLoad(t, a)
	if a.loadSeq != seq+1 {
		t.Fatalf("returning to chat started %d reads, want one", a.loadSeq-seq)
	}
}

func TestInventorySwitchTracksModeWithoutOpeningSession(t *testing.T) {
	a := newTest(t)
	defer a.client.Close()
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, mode := range []inventoryKind{inventoryHerdr, inventoryHistory, inventoryHermes} {
		a.setInventory(mode)
		tt.Frame()
		radio, ok := tt.AccessByRole(ui.RoleRadio, inventoryLabel(mode))
		if !ok || !radio.Checked {
			t.Fatalf("inventory switch did not follow mode %d: %v", mode, tt.Texts())
		}
	}
}

func TestLoadEarlierControlIsBelowTheHeaderBar(t *testing.T) {
	a := newTest(t, func(w *fake.World) {
		w.CrowdHistory(260)
	})
	defer a.client.Close()
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Wheel(ui.Point{X: 620, Y: 400}, 0, -1_000_000, false, 0)
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, S("history.loadEarlier"))
	if !ok {
		t.Fatal("the load-earlier control is missing")
	}
	header, ok := tt.AccessByRole(ui.RoleButton, S("header.readingStandard"))
	if !ok {
		t.Fatal("header is missing")
	}
	// The control is in the chat pane, below the header: it must clear the
	// header's own bottom edge.
	if btn.Bounds.Y < header.Bounds.Y+header.Bounds.H-1 {
		t.Fatalf("load-earlier button at y=%g overlaps the header at y=%g", btn.Bounds.Y, header.Bounds.Y)
	}
	if err := tt.Click(S("history.loadEarlier")); err != nil {
		t.Fatal("load-earlier button was not clickable: ", err)
	}
}
