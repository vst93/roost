package app

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// taskProgressStage is one step of a task's delivery pipeline. The order is
// the order work actually moves: the task exists, its work is finished, the
// work is committed, the commit is merged into the target branch, and finally
// the target commit is pushed to the remote.
type taskProgressStage int

const (
	taskProgressCreated taskProgressStage = iota
	taskProgressExecuted
	taskProgressCommitted
	taskProgressMerged
	taskProgressPushed
	taskProgressStages
)

var taskProgressStageKeys = [taskProgressStages]string{
	"tasks.progress.created",
	"tasks.progress.executed",
	"tasks.progress.committed",
	"tasks.progress.merged",
	"tasks.progress.pushed",
}

// taskProgress is how far one task has got through the pipeline. Reached is
// the number of completed stages (1..Total) and Stage is the last one reached.
type taskProgress struct {
	Reached int
	Total   int
	Stage   taskProgressStage
}

// taskProgressFor reads a task's pipeline progress from its state and its
// latest run's delivery record. Without run details (older servers or a list
// that has not loaded runs yet) it falls back to the task's own state and file
// changes so the ring still moves instead of vanishing.
func taskProgressFor(t *tasksOverview, tk tasks.Task) taskProgress {
	created := tk.ID != "" || tk.Title != ""
	// A task back in the backlog, queue or a running attempt is on a fresh
	// iteration: an earlier run's commit, merge or push describes work that
	// no longer belongs to what the task is doing now, so the ring starts over
	// instead of staying full while it waits or runs again.
	if tk.State == tasks.StateBacklog || tk.State == tasks.StateQueued || tk.State == tasks.StateRunning {
		return taskProgress{Reached: 1, Total: int(taskProgressStages), Stage: taskProgressCreated}
	}
	executed := tk.State == tasks.StateReview || tk.State == tasks.StateIntegrating || tk.State == tasks.StateDone
	committed := false
	merged := false
	pushed := false

	run, runKnown := taskLatestRunFor(t, tk)
	if runKnown {
		d := run.Delivery
		if run.State == tasks.RunDone || run.State == tasks.RunReview {
			executed = true
		}
		switch d.Integration {
		case "unmerged", "merged", "conflict":
			committed = true
		}
		if d.CandidateSHA != "" {
			committed = true
		}
		if d.Integration == "" && d.SourceSHA != "" && run.Workspace.BaseSHA != "" && d.SourceSHA != run.Workspace.BaseSHA {
			committed = true
		}
		merged = d.Integration == "merged"
		pushed = d.Pushed
	} else if tk.HasChanges && executed {
		// No run details to tell an uncommitted direct checkout from a real
		// commit, so use the best signal the list carries.
		committed = true
	}

	// A push implies a merge, a merge implies a commit, and a commit implies
	// finished work. Keeping the pipeline monotonic protects cards from
	// partial or older delivery payloads.
	if pushed {
		merged = true
	}
	if merged {
		committed = true
	}
	if committed {
		executed = true
	}
	// Work that has been sent back to review is not delivered yet: an old
	// attempt's merge or push must not leave the ring full while the person
	// decides what happens to the new review.
	if tk.State == tasks.StateReview {
		merged = false
		pushed = false
	}

	reached := 0
	for i, done := range [taskProgressStages]bool{
		created, executed, committed, merged, pushed,
	} {
		if done {
			reached = i + 1
		}
	}
	if reached == 0 {
		reached = 1 // Every listed task exists.
	}
	return taskProgress{Reached: reached, Total: int(taskProgressStages), Stage: taskProgressStage(reached - 1)}
}

// taskLatestRunFor returns the run whose delivery describes a task's progress.
// The open detail's freshly read runs win for that task, so its ring and the
// card it was opened from always agree; every other card uses the run cached
// for the list or board.
func taskLatestRunFor(t *tasksOverview, tk tasks.Task) (tasks.Run, bool) {
	if t == nil {
		return tasks.Run{}, false
	}
	if t.task == tk.ID {
		if run, ok := latestTaskRunOf(t.runs); ok {
			return run, true
		}
	}
	if run, ok := t.queueRuns[tk.ID]; ok {
		return run, true
	}
	return tasks.Run{}, false
}

// latestTaskRunOf picks the run that describes a task's latest attempt: the
// newest run, or the one still running/starting when a newer one is waiting.
func latestTaskRunOf(runs []tasks.Run) (tasks.Run, bool) {
	if len(runs) == 0 {
		return tasks.Run{}, false
	}
	latest := runs[len(runs)-1]
	for _, r := range runs {
		if r.State == tasks.RunRunning || r.State == tasks.RunStarting {
			latest = r
		}
	}
	return latest, true
}

// taskProgressLabel is the accessible/tooltip description of a card's ring.
func (a *App) taskProgressLabel(p taskProgress, tk tasks.Task) string {
	label := fmt.Sprintf(S("tasks.progress.label"), p.Reached, p.Total, S(taskProgressStageKeys[p.Stage]))
	if tk.State == tasks.StateBlocked || tk.State == tasks.StateCanceled {
		label += " · " + a.taskStateLabel(tk.State)
	}
	return label
}

// The whole filled arc takes one colour that moves along a regular ramp as
// the task advances: neutral grey while it only exists, blue once the work is
// done, teal once it is committed, amber once it is merged and waiting on the
// push, and green when everything is delivered. Cold to warm to success makes
// the stage readable at a glance without splitting the ring into segments.
func (a *App) taskProgressColor(stage taskProgressStage) s.Color {
	switch stage {
	case taskProgressCreated:
		return a.pal.Text3
	case taskProgressExecuted:
		return a.pal.Accent
	case taskProgressCommitted:
		return a.pal.ScreenTones[2]
	case taskProgressMerged:
		return a.pal.Working
	case taskProgressPushed:
		return a.pal.Done
	}
	return a.pal.Text3
}

// progressCirclePath builds a circle starting at twelve o'clock and going
// clockwise, so a trim from zero fills the ring the way a progress arc should.
func progressCirclePath(cx, cy, radius float32) ui.Path {
	const k = 0.5522847498
	c := radius * k
	var p ui.Path
	p.MoveTo(cx, cy-radius).
		CubeTo(cx+c, cy-radius, cx+radius, cy-c, cx+radius, cy).
		CubeTo(cx+radius, cy+c, cx+c, cy+radius, cx, cy+radius).
		CubeTo(cx-c, cy+radius, cx-radius, cy+c, cx-radius, cy).
		CubeTo(cx-radius, cy-c, cx-c, cy-radius, cx, cy-radius).
		Close()
	return p
}

// taskProgressRing is the circular progress indicator shown on every task
// card, list row and detail page. One solid arc in a single stage colour fills
// the ring by percentage over a muted track; hovering it opens a small list of
// every stage and whether it has been reached.
func (a *App) taskProgressRing(t *tasksOverview, tk tasks.Task, size float32) ui.Element {
	if size <= 0 {
		size = 18
	}
	progress := taskProgressFor(t, tk)
	label := a.taskProgressLabel(progress, tk)
	ring := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).
		Role(ui.RoleProgress).
		Label(label).
		Range(0, float64(progress.Total), float64(progress.Reached)).
		Value(fmt.Sprintf("%d of %d", progress.Reached, progress.Total))
	ring.Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		stroke := max(float32(1.8), size/9)
		radius := float32(math.Min(float64(r.W), float64(r.H)))/2 - stroke/2 - 0.5
		if radius < 1 {
			return
		}
		circle := progressCirclePath(cx, cy, radius)
		track := a.pal.Text3.Alpha(.22)
		if tk.State == tasks.StateBlocked {
			track = a.pal.Danger.Alpha(.38)
		}
		p.StrokePath(&circle, stroke, track)
		fraction := float32(progress.Reached) / float32(progress.Total)
		if fraction > 1 {
			fraction = 1
		}
		if fraction <= 0 {
			return
		}
		ink := a.taskProgressColor(progress.Stage)
		if tk.State == tasks.StateCanceled {
			ink = ink.Alpha(.55)
		}
		arc := circle.Trim(0, fraction)
		p.StrokePath(arc, stroke, ink)
	})
	return withProgressTip(ring, label, progress, tk.State)
}

// taskProgressTipContent fills the ring's hover card: the stage the arc is on
// and the five pipeline steps, with reached steps marked quietly so the card
// stays light instead of turning into a bordered list.
func (a *App) taskProgressTipContent(p taskProgress, st tasks.State) {
	ink := a.taskProgressColor(p.Stage)
	if st == tasks.StateCanceled {
		ink = ink.Alpha(.6)
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(Space4), s.MinWidth(150)).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(RadiusPill), s.Background(ink), s.NoShrink(true))
			ui.Text(S(taskProgressStageKeys[p.Stage])).Style(
				s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text),
				s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"),
			)
			ui.Text(fmt.Sprintf("%d/%d", p.Reached, p.Total)).Style(
				s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true),
			)
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space4), s.Padding(Space4, 0, 0, 0)).Children(func() {
			for stage := taskProgressStage(0); stage < taskProgressStages; stage++ {
				done := int(stage) < p.Reached
				current := int(stage) == p.Reached-1
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					switch {
					case current:
						ui.Icon(icon("check")).Style(s.Width(10), s.Height(10), s.TextColor(ink), s.NoShrink(true))
					case done:
						ui.Icon(icon("check")).Style(s.Width(10), s.Height(10), s.TextColor(a.pal.Text2), s.NoShrink(true))
					default:
						ui.Box().Style(s.Width(10), s.Height(10), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
							ui.Box().Style(s.Width(4), s.Height(4), s.Radius(RadiusPill), s.Background(a.pal.Text3.Alpha(.45)))
						})
					}
					textInk := a.pal.Text3
					attrs := []s.Attr{s.FontSize(12), s.TextColor(textInk), s.Grow(1), s.MinWidth(0), s.MaxLines(1)}
					if current {
						attrs[1] = s.TextColor(a.pal.Text)
						attrs = append(attrs, s.FontWeight(s.Medium))
					} else if done {
						attrs[1] = s.TextColor(a.pal.Text2)
					}
					ui.Text(S(taskProgressStageKeys[stage])).Style(attrs...)
				})
			}
		})
	})
}
