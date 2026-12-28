package app

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

// taskRuntimeState is the last GET /v1/task-runtime answer the settings page
// shows. Nil means nothing has been read yet.
type taskRuntimeState struct {
	status tasks.RuntimeStatus
	err    string
	loaded bool
}

// setTasksEnabled is the Tasks switch's handler. Turning it off stops the
// embedded service (listener, scheduler, store) and hides the entry; turning
// it on starts it again. Data and worktrees stay on disk either way.
func (a *App) setTasksEnabled(on bool) {
	a.setSettings(func(st *store.Settings) {
		st.TasksOff = !on
	})
	if on {
		a.startLocalTasks()
	} else {
		a.stopLocalTasks()
	}
	a.probeTasks()
	a.loadTaskRuntime()
	a.refresh()
}

// taskRuntimeEnv picks the connection the runtime block reads: the built-in
// service when it runs, else the first usable remote, else the first candidate.
func (a *App) taskRuntimeEnv() (tasksEnv, bool) {
	if a.localTasks != nil {
		for _, e := range a.taskEnvs() {
			if e.Source == "local" {
				return e, true
			}
		}
	}
	if envs := a.usableTaskEnvs(); len(envs) > 0 {
		return envs[0], true
	}
	envs := a.taskEnvs()
	if len(envs) == 0 {
		return tasksEnv{}, false
	}
	return envs[0], true
}

// loadTaskRuntime reads GET /v1/task-runtime once for the settings runtime
// block. When Tasks is off nothing is requested.
func (a *App) loadTaskRuntime() {
	if a.settings != nil && a.settings.Get().TasksOff {
		a.taskRuntime = nil
		return
	}
	env, ok := a.taskRuntimeEnv()
	if !ok {
		a.taskRuntime = &taskRuntimeState{loaded: true, err: S("tasks.runtime.unreachable")}
		return
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 3*time.Second)
		defer cancel()
		rt, err := tasks.NewClient(env.Base, env.hc, env.Token).TaskRuntime(ctx)
		a.updateQuiet(func() {
			st := &taskRuntimeState{loaded: true, status: rt}
			if err != nil {
				st.err = err.Error()
			}
			a.taskRuntime = st
			a.refresh()
		})
	}()
}

// tasksRuntimeSection is the runtime status block under the Tasks switch in
// general settings.
func (a *App) tasksRuntimeSection() {
	ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
		a.preferenceSectionHeading(S("tasks.runtime.title"))
		a.preferenceGroup(func() {
			ui.DynamicOn(func() string {
				a.rev.Get()
				return a.tasksRuntimeKey()
			}, func(_ string) {
				a.tasksRuntimeLines()
			})
		})
	})
}

func (a *App) tasksRuntimeKey() string {
	if a.settings != nil && a.settings.Get().TasksOff {
		return "off"
	}
	st := a.taskRuntime
	if st == nil {
		return "loading"
	}
	if st.err != "" {
		return "err:" + st.err
	}
	rt := st.status
	return fmt.Sprintf("%s|%t|%s|%t|%d|%d|%s", rt.Version, rt.HerdrOK, rt.HerdrErr, rt.Paused, rt.Active, rt.MaxConc, rt.HostID)
}

func (a *App) tasksRuntimeLines() {
	lineStyle := []style.Attr{style.FontSize(12), style.TextColor(a.pal.Text3)}
	ui.Column().Style(style.Padding(Space8, 0), style.Gap(Space4)).Children(func() {
		if a.settings != nil && a.settings.Get().TasksOff {
			ui.Text(S("tasks.runtime.off")).Style(lineStyle...)
			return
		}
		st := a.taskRuntime
		if st == nil {
			return
		}
		if st.err != "" {
			ui.Text(S("tasks.runtime.unreachable")).Style(lineStyle...)
			return
		}
		rt := st.status
		version := rt.Version
		if version == "" {
			version = S("tasks.runtime.builtin")
		}
		ui.Text(S("tasks.runtime.roostd") + " " + version).Style(lineStyle...)
		herdr := S("tasks.runtime.herdr") + " " + S("tasks.runtime.missing")
		if rt.HerdrOK {
			herdr = S("tasks.runtime.herdr") + " " + S("tasks.runtime.ok")
		}
		if rt.HerdrErr != "" {
			herdr += " · " + clipRunes(rt.HerdrErr, 60)
		}
		ui.Text(herdr).Style(lineStyle...)
		sched := S("tasks.runtime.scheduler") + " " + S("tasks.runtime.running")
		if rt.Paused {
			sched = S("tasks.runtime.scheduler") + " " + S("tasks.runtime.paused")
		}
		sched += " " + fmt.Sprintf("%d/%d", rt.Active, rt.MaxConc)
		ui.Text(sched).Style(lineStyle...)
	})
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
