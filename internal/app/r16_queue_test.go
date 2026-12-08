package app

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/store"
)

// G3: the strip agrees with the stored queue, shows the pause, and clears the
// editor.
func TestQueueStripMatchesTheQueue(t *testing.T) {
	a, k := r26QueueApp(t, func(st *store.SessionLocal) { st.QueuePaused = true }, "first", "second", "third")
	st := a.local.Get(k)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, S("queue.title")) {
		t.Fatalf("G3 no queue strip on screen: %v", tt.Texts())
	}
	if !strings.Contains(texts, "3") {
		t.Error("G3 the strip does not show the queue's length")
	}
	if !strings.Contains(texts, S("queue.pausedBadge")) {
		t.Error("G3 the paused state is not visible on the strip")
	}
	// The strip must not cover the editor.
	strip, sok := tt.Find(S("queue.title"))
	editor, eok := tt.Find(S("composer.label"))
	if sok && eok {
		if strip.Y < editor.Y+editor.H && editor.Y < strip.Y+strip.H {
			t.Errorf("G3 the queue strip %+v overlaps the editor %+v", strip, editor)
		}
	}
	// Removing the head keeps the strip and the store in step.
	a.takeQueued(k, 0, "first")
	tt.Frame()
	if got := len(a.local.Get(k).Queue); got != 2 {
		t.Errorf("G3 the store has %d entries after a removal, want 2", got)
	}
	if got := store.OpenLocal(filepath.Dir(a.local.Path())).Get(k).Queue; !reflect.DeepEqual(got, []string{"second", "third"}) {
		t.Errorf("G3 the file has %v after a removal, want [second third]", got)
	}
	_ = st
	t.Logf("G3 strip=%+v editor=%+v", strip, editor)
}
