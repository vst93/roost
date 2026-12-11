package app

import (
	"fmt"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestConversationTrailBranchIdentityAndLimit(t *testing.T) {
	var n conversationTrail
	a := core.SessionKey{Source: "A", ID: "same"}
	b := core.SessionKey{Source: "B", ID: "same"}
	c := core.SessionKey{Source: "C", ID: "other"}
	n.record(core.SessionKey{})
	n.record(a)
	n.record(a)
	n.record(b)
	n.record(c)
	if !reflect.DeepEqual(n.keys, []core. // A result-find request belongs to the session being left. Back navigation
		// reuses open/loadSeq protection instead of installing a second late jump.
		SessionKey{a, b, c}) || n.at != 2 {
		t.Fatal("identity/duplicate tracking")
	}
	k, pos, ok := n.target(-1)
	if !ok || k != b || pos != 1 {
		t.Fatal("back target")
	}
	n.at = pos
	n.record(a)
	if !reflect.DeepEqual(n.keys, []core.SessionKey{a, b, a}) {
		t.Fatal("new visit did not branch")
	}
	if _, _, ok := n.target(1); ok {
		t.Fatal("old forward branch retained")
	}
	n.traveling = true
	n.record(c)
	if len(n.keys) != 3 {
		t.Fatal("travel appended")
	}
	n.traveling = false
	for i := 0; i < 100; i++ {
		n.record(core.SessionKey{Source: "A", ID: fmt.Sprint(i)})
	}
	if len(n.keys) != conversationTrailLimit || n.at != conversationTrailLimit-1 || n.keys[0].ID != "36" {
		t.Fatal("trail unbounded")
	}
	if _, _, ok := n.target(-2); ok {
		t.Fatal("invalid step")
	}
}
func navigationTestApp(t *testing.T) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	for _, id := range []core.SourceID{"A", "B"} {
		a.client.Add(t.Context(), core.Source{ID: id, Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
			return composerFixture{}, nil
		})
	}
	end := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 6 && time.Now().Before(end) {
		waitTickOf(a)
	}
	if len(a.client.Sessions()) != 6 {
		t.Fatal("fixture missing")
	}
	return a
}
func TestConversationNavigationDraftFailureAndNoSend(t *testing.T) {
	a := navigationTestApp(t)
	first := core.SessionKey{Source: "A", ID: "recent"}
	second := core.SessionKey{Source: "B", ID: "recent"}
	for _, k := range []core.SessionKey{first, second} {
		a.local.Update(k, func(s *store.SessionLocal) {
			s.Draft = string(k.Source) + " draft"
			s.Queue = []string{"UNCERTAIN"}
			s.QueueSending = true
			s.QueuePaused = true
		})
	}
	a.open(first)
	a.open(second)
	if a.navigation.at != 1 {
		t.Fatal("opens not recorded")
	}
	a.composer.Set("  UNSAVED B\n\n")
	f := a.local.Path()
	os.Rename(f, f+".bak")
	os.Mkdir(f, 0700)
	a.navigateConversation(-1)
	if a.selected.Get() != second || a.navigation.at != 1 || a.composer.Get() != "  UNSAVED B\n\n" || a.navigation.traveling {
		t.Fatal("failed save moved cursor or lost draft")
	}
	os.Remove(f)
	os.Rename(f+".bak", f)
	a.navigateConversation(-1)
	if a.selected.Get() != first || a.navigation.at != 0 || a.composer.Get() != "A draft" || a.local.Get(second).Draft != "  UNSAVED B\n\n" {
		t.Fatal("back wrong binding")
	}
	a.showSessionList()
	a.navigateConversation(1)
	if a.selected.Get() != second || !a.hasSel.Get() || a.navigation.at != 1 || a.composer.Get() != "  UNSAVED B\n\n" {
		t.Fatal("forward from hidden editor")
	}
	for _, k := range []core.SessionKey{first, second} {
		s := a.local.Get(k)
		if !s.QueuePaused || !s.QueueSending || !reflect.DeepEqual(s.Queue, []string{"UNCERTAIN"}) {
			t.Fatal("navigation touched queue")
		}
	}
	a.navigateConversation(-1)
	third := core.SessionKey{Source: "A", ID: "pin"}
	a.open(third)
	if !reflect.DeepEqual(a.navigation.keys, []core.SessionKey{first, third}) {
		t.Fatal("failed branch")
	}
}
func TestConversationNavigationUnavailableModalAndLateIntent(t *testing.T) {
	a := navigationTestApp(t)
	k := core.SessionKey{Source: "A", ID: "recent"}
	missing := core.SessionKey{Source: "removed", ID: "recent"}
	a.open(k)
	a.navigation.keys = []core.SessionKey{missing, k}
	a.navigation.at = 1
	a.composer.Set("ONLY CURRENT")
	before := a.local.All()
	a.navigateConversation(-1)
	if a.selected.Get() != k || a.navigation.at != 1 || a.composer.Get() != "ONLY CURRENT" || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("missing target fell back/mutated")
	}
	other := core.SessionKey{Source: "B", ID: "recent"}
	a.navigation.keys = []core.SessionKey{other, k}
	blockers := []func(){func() {
		a.palette.open = true
	}, func() {
		a.newChat.open = true
	}, func() {
		a.confirm.open = true
	}, func() {
		a.queueDetail = &queueDetailState{}
	}, func() {
		a.queues = &queueOverview{}
	}, func() {
		a.drafts = &draftPanel{}
	}, func() {
		a.localRecovery = true
	}, func() {
		a.screen.Set(ScreenSettings)
	}}
	for _, block := range blockers {
		block()
		a.navigateConversation(-1)
		if a.selected.Get() != k || a.navigation.at != 1 || a.composer.Get() != "ONLY CURRENT" {
			t.Fatal("modal navigation escaped")
		}
		a.palette.open = false
		a.newChat.open = false
		a.confirm.open = false
		a.queueDetail = nil
		a.queues = nil
		a.drafts = nil
		a.localRecovery = false
		a.screen.Set(ScreenChat)
	}
	a.findTarget = &resultFind{key: k}
	a.termOpen.Set(true)
	a.navigateConversation(-1)
	if a.selected.Get() != other || a.findTarget != nil || a.termOpen.Get() {
		t.Fatal("late intent or auxiliary pane retained")
	}
}
