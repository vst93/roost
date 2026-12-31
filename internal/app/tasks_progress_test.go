package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

func TestTaskProgressStages(t *testing.T) {
	cases := []struct {
		name  string
		tk    tasks.Task
		run   *tasks.Run
		want  int
		stage taskProgressStage
	}{
		{name: "backlog created", tk: tasks.Task{ID: "a", State: tasks.StateBacklog}, want: 1, stage: taskProgressCreated},
		{name: "running not finished", tk: tasks.Task{ID: "b", State: tasks.StateRunning}, want: 1, stage: taskProgressCreated},
		{name: "review no run", tk: tasks.Task{ID: "c", State: tasks.StateReview}, want: 2, stage: taskProgressExecuted},
		{name: "review with changes no run", tk: tasks.Task{ID: "d", State: tasks.StateReview, HasChanges: true}, want: 3, stage: taskProgressCommitted},
		{name: "review unmerged commit", tk: tasks.Task{ID: "e", State: tasks.StateReview}, run: &tasks.Run{
			State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "unmerged", CandidateSHA: "abc"},
		}, want: 3, stage: taskProgressCommitted},
		{name: "integrating unmerged commit", tk: tasks.Task{ID: "f", State: tasks.StateIntegrating}, run: &tasks.Run{
			State: tasks.RunRunning, Delivery: tasks.Delivery{Integration: "unmerged", CandidateSHA: "abc"},
		}, want: 3, stage: taskProgressCommitted},
		{name: "done merged not pushed", tk: tasks.Task{ID: "g", State: tasks.StateDone}, run: &tasks.Run{
			State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "merged", FinalSHA: "def"},
		}, want: 4, stage: taskProgressMerged},
		{name: "done merged and pushed", tk: tasks.Task{ID: "h", State: tasks.StateDone}, run: &tasks.Run{
			State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "merged", FinalSHA: "def", Pushed: true},
		}, want: 5, stage: taskProgressPushed},
		{name: "direct uncommitted", tk: tasks.Task{ID: "i", State: tasks.StateDone, HasChanges: true}, run: &tasks.Run{
			State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "uncommitted", SourceSHA: "head", FinalSHA: "head"},
		}, want: 2, stage: taskProgressExecuted},
		{name: "no file changes", tk: tasks.Task{ID: "j", State: tasks.StateReview}, run: &tasks.Run{
			State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "not_applicable", SourceSHA: "base", FinalSHA: "base"},
		}, want: 2, stage: taskProgressExecuted},
		{name: "blocked run failed", tk: tasks.Task{ID: "k", State: tasks.StateBlocked}, run: &tasks.Run{
			State: tasks.RunFailed, Delivery: tasks.Delivery{Note: "verify failed"},
		}, want: 1, stage: taskProgressCreated},
		{name: "canceled keeps committed work", tk: tasks.Task{ID: "l", State: tasks.StateCanceled}, run: &tasks.Run{
			State: tasks.RunFailed, Delivery: tasks.Delivery{Integration: "unmerged", CandidateSHA: "abc"},
		}, want: 3, stage: taskProgressCommitted},
		{name: "pushed implies merged", tk: tasks.Task{ID: "m", State: tasks.StateDone}, run: &tasks.Run{
			State: tasks.RunDone, Delivery: tasks.Delivery{Pushed: true},
		}, want: 5, stage: taskProgressPushed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			overview := &tasksOverview{}
			if c.run != nil {
				overview.queueRuns = map[string]tasks.Run{c.tk.ID: *c.run}
			}
			got := taskProgressFor(overview, c.tk)
			if got.Reached != c.want || got.Stage != c.stage || got.Total != int(taskProgressStages) {
				t.Fatalf("progress = %+v, want reached=%d stage=%d of %d", got, c.want, c.stage, taskProgressStages)
			}
		})
	}
}

func TestTaskProgressRingOnBoardAndList(t *testing.T) {
	a, tk := sidebarTestApp(t)
	tk.list = []tasks.Task{
		{ID: "t1", Number: 1, Title: "Merged and pushed", State: tasks.StateDone},
		{ID: "t2", Number: 2, Title: "Waiting review", State: tasks.StateReview},
	}
	tk.queueRuns = map[string]tasks.Run{
		"t1": {ID: "r1", TaskID: "t1", State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "merged", FinalSHA: "def", Pushed: true}},
		"t2": {ID: "r2", TaskID: "t2", State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "unmerged", CandidateSHA: "abc"}},
	}
	pushedLabel := fmt.Sprintf(S("tasks.progress.label"), 5, 5, S("tasks.progress.pushed"))
	committedLabel := fmt.Sprintf(S("tasks.progress.label"), 3, 5, S("tasks.progress.committed"))

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, label := range []string{pushedLabel, committedLabel} {
		if _, ok := tt.AccessByRole(ui.RoleProgress, label); !ok {
			t.Fatalf("board missing progress ring %q; progress labels in texts = %q", label, tt.Texts())
		}
	}

	tk.view = "list"
	a.refresh()
	tt.Frame()
	for _, label := range []string{pushedLabel, committedLabel} {
		if _, ok := tt.AccessByRole(ui.RoleProgress, label); !ok {
			t.Fatalf("list missing progress ring %q", label)
		}
	}
}

func TestTaskProgressLabelMarksBlocked(t *testing.T) {
	a, _ := sidebarTestApp(t)
	got := a.taskProgressLabel(taskProgress{Reached: 2, Total: 5, Stage: taskProgressExecuted}, tasks.Task{State: tasks.StateBlocked})
	want := fmt.Sprintf(S("tasks.progress.label"), 2, 5, S("tasks.progress.executed")) + " · " + S("tasks.state.blocked")
	if got != want {
		t.Fatalf("blocked label = %q, want %q", got, want)
	}
}

func TestTaskProgressColorFollowsWholeRingStage(t *testing.T) {
	a, _ := sidebarTestApp(t)
	seen := map[any]taskProgressStage{}
	for stage := taskProgressCreated; stage < taskProgressStages; stage++ {
		c := a.taskProgressColor(stage)
		if prev, dup := seen[c]; dup {
			t.Fatalf("stage %d reuses colour of stage %d; each stage should shift the whole ring's colour", stage, prev)
		}
		seen[c] = stage
	}
}

// The open detail reads its runs fresh, so its ring must use those instead of
// the cached card run that may still describe an earlier delivery step.
func TestTaskProgressPrefersFreshDetailRun(t *testing.T) {
	tk := tasks.Task{ID: "t1", Number: 1, Title: "Delivered", State: tasks.StateDone}
	overview := &tasksOverview{
		task:   tk.ID,
		detail: &tk,
		list:   []tasks.Task{tk},
		queueRuns: map[string]tasks.Run{
			"t1": {ID: "r1", TaskID: "t1", State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "merged", FinalSHA: "def"}},
		},
		runs: []tasks.Run{
			{ID: "r1", TaskID: "t1", State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "merged", FinalSHA: "def", Pushed: true}},
		},
	}
	for _, target := range []tasks.Task{*overview.detail, overview.list[0]} {
		got := taskProgressFor(overview, target)
		if got.Reached != 5 || got.Stage != taskProgressPushed {
			t.Fatalf("progress = %+v, want 5/5 pushed from the fresh detail run", got)
		}
	}
}

func TestLatestTaskRunOfPrefersRunningRun(t *testing.T) {
	runs := []tasks.Run{
		{ID: "r1", State: tasks.RunDone},
		{ID: "r2", State: tasks.RunRunning},
		{ID: "r3", State: tasks.RunQueued},
	}
	got, ok := latestTaskRunOf(runs)
	if !ok || got.ID != "r2" {
		t.Fatalf("latest run = %+v (%v), want the running run", got, ok)
	}
	if _, ok := latestTaskRunOf(nil); ok {
		t.Fatal("empty runs should not report a run")
	}
}
