package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// r26QueueApp is an app with the queue seeded and no drain in progress, so what
// is on disk is the whole truth.
func r26QueueApp(t *testing.T, tweak func(*store.SessionLocal), texts ...string) (*App, core.SessionKey) {
	t.Helper()
	a, k := r17IdleApp(t)
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Queue = append([]string(nil), texts...)
		if tweak != nil {
			tweak(s)
		}
	}); err != nil {
		t.Fatalf("R26 seeding the queue: %v", err)
	}
	a.refresh()
	return a, k
}

// TestLeftoverMarkerIsVisibleOnScreen is G1: the distinction is not only in a
// helper — it is what the window says, in the queue strip and in the overview.
func TestLeftoverMarkerIsVisibleOnScreen(t *testing.T) {
	a, k := r26QueueApp(t, func(s *store.SessionLocal) { s.QueueSending = true }, "unsent?")
	a.open(k)
	waitLoad(t, a)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	text := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(text, S("queue.uncertain")) {
		t.Errorf("G1 the conversation does not say the delivery is unconfirmed:\n%s", text)
	}
	if strings.Contains(text, S("composer.sending")) {
		t.Errorf("G1 the conversation claims a send is happening now, for a marker no process is behind")
	}

	// The cross-session overview is the other place a person looks, and it is
	// where a queue whose source is gone shows up.
	a.openQueues()
	tt.Frame()
	ov := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(ov, S("queue.uncertain")) {
		t.Errorf("G1 the queue overview does not say the delivery is unconfirmed:\n%s", ov)
	}
	if strings.Contains(ov, S("composer.sending")) {
		t.Errorf("G1 the queue overview claims a send is happening now")
	}
	_ = k
}
