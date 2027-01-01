package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// A tooltip on a rebuilt element stays up while the pointer rests on it, and
// its progress content follows the ring without blinking.
func TestProgressTooltipStaysThroughRebuilds(t *testing.T) {
	a, tk := sidebarTestApp(t)
	tk.list = []tasks.Task{{
		ID: "t1", Number: 1, Title: "One", State: tasks.StateDone,
	}}
	tk.queueRuns = map[string]tasks.Run{
		"t1": {ID: "r1", TaskID: "t1", State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "merged", FinalSHA: "def"}},
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	label := fmt.Sprintf(S("tasks.progress.label"), 4, 5, S("tasks.progress.merged"))
	ring, ok := tt.AccessByRole(ui.RoleProgress, label)
	if !ok {
		t.Fatalf("missing progress ring %q; texts=%q", label, tt.Texts())
	}
	tt.MoveTo(ring.Bounds.Center())
	tt.Frame()
	tt.Advance(750 * time.Millisecond)
	if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); !ok {
		t.Fatalf("progress tip did not show; texts=%q", tt.Texts())
	}
	for i := 0; i < 4; i++ {
		tk.list[0].Title = fmt.Sprintf("Renamed %d", i)
		if i >= 2 {
			run := tk.queueRuns["t1"]
			run.Delivery.Pushed = true
			tk.queueRuns["t1"] = run
		}
		a.refresh()
		for frame := 0; frame < 20; frame++ {
			tt.Advance(16 * time.Millisecond)
			if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); !ok {
				t.Fatalf("round %d frame %d: progress tip flickered away", i, frame)
			}
		}
	}
	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(300 * time.Millisecond)
	if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); ok {
		t.Fatal("progress tip stayed after the pointer left")
	}
}
