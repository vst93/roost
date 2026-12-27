package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/tasks"
)

// tasksEnv is one place tasks can run: a Relay connection whose address is an
// http(s) base URL. Probing capabilities is a later step; this only reads what
// is already configured.
type tasksEnv struct {
	Source core.SourceID
	Name   string
	Base   string // "http://host:port", no trailing slash
	Token  string
}

func (a *App) taskEnvs() []tasksEnv {
	if a.settings == nil {
		return nil
	}
	var out []tasksEnv
	for _, src := range a.settings.Get().Sources {
		if src.Transport != "relay-http" {
			continue
		}
		addr := strings.TrimSpace(src.Addr)
		if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
			continue
		}
		name := src.Name
		if name == "" {
			name = addr
		}
		out = append(out, tasksEnv{
			Source: src.ID,
			Name:   name,
			Base:   strings.TrimRight(addr, "/"),
			Token:  a.secret(src.ID, "token"),
		})
	}
	return out
}

// taskCap is one Relay connection's probe result. OK means its capabilities
// report tasks.supported and tasks.enabled.
type taskCap struct {
	Checked  bool
	OK       bool
	Hostname string
	Err      string
}

// probeTasks asks every candidate Relay connection for its capabilities. A
// newer probe discards the answers of an older one.
func (a *App) probeTasks() {
	envs := a.taskEnvs()
	a.taskCapSeq++
	seq := a.taskCapSeq
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	for _, e := range envs {
		e := e
		go func() {
			ctx, cancel := context.WithTimeout(parent, 3*time.Second)
			defer cancel()
			cl := tasks.NewClient(e.Base, &http.Client{Timeout: 3 * time.Second}, e.Token)
			caps, err := cl.Capabilities(ctx)
			cap := taskCap{
				Checked:  true,
				OK:       err == nil && caps.Tasks.Supported && caps.Tasks.Enabled,
				Hostname: caps.Hostname,
			}
			if err != nil {
				cap.Err = err.Error()
			}
			a.updateQuiet(func() {
				if a.taskCapSeq != seq {
					return
				}
				if a.taskCaps == nil {
					a.taskCaps = map[core.SourceID]taskCap{}
				}
				a.taskCaps[e.Source] = cap
				a.bump()
			})
		}()
	}
}

// usableTaskEnvs is the subset of candidate connections that serve Tasks.
func (a *App) usableTaskEnvs() []tasksEnv {
	var out []tasksEnv
	for _, e := range a.taskEnvs() {
		if a.taskCaps[e.Source].OK {
			out = append(out, e)
		}
	}
	return out
}

// tasksAvailable says whether any connection can serve the Tasks panel.
func (a *App) tasksAvailable() bool {
	return len(a.usableTaskEnvs()) > 0
}

// tasksOverview is the Tasks overlay's whole state. Its zero value is closed
// and safe to read.
type tasksOverview struct {
	open    bool
	env     core.SourceID
	space   string
	spaces  []tasks.Space
	list    []tasks.Task
	loading bool
	err     string
	loaded  bool
	// rev guards the write-back of a read in flight: a response for an older
	// environment or space must not overwrite what the person chose since.
	rev int

	// Detail view: task is the open task id, empty shows the list.
	task string
	// detailRev guards only detail reads, so a list refresh does not drop them.
	detailRev int
	detail    *tasks.Task
	runs      []tasks.Run
	events    []tasks.Event
	detailErr string
	busy      bool
	actionErr string

	// Create form: shown in place of the list when creating is true.
	creating   bool
	newTitle   string
	newBody    string
	createErr  string
	createBusy bool
	titleSig   *ui.Signal[string]
	bodySig    *ui.Signal[string]
}

func (a *App) openTasks() {
	t := a.tasks
	if t == nil {
		t = &tasksOverview{}
		a.tasks = t
	}
	t.open = true
	t.env = ""
	t.space = ""
	t.spaces = nil
	t.list = nil
	t.err = ""
	t.loaded = false
	t.task = ""
	t.detail = nil
	t.runs = nil
	t.events = nil
	t.detailErr = ""
	t.actionErr = ""
	t.busy = false
	if envs := a.usableTaskEnvs(); len(envs) > 0 {
		t.env = envs[0].Source
	}
	a.refreshTasks()
	a.refresh()
	a.probeTasks()
}

func (a *App) openTaskCreate() {
	t := a.tasks
	if t == nil || t.task != "" || t.space == "" {
		return
	}
	t.creating = true
	t.newTitle = ""
	t.newBody = ""
	t.createErr = ""
	t.createBusy = false
	t.titleSig = ui.NewSignal("")
	t.bodySig = ui.NewSignal("")
	a.refresh()
}

func (a *App) closeTaskCreate() {
	t := a.tasks
	if t == nil || t.createBusy {
		return
	}
	t.creating = false
	t.newTitle = ""
	t.newBody = ""
	t.createErr = ""
	t.titleSig = nil
	t.bodySig = nil
	a.refresh()
}

// createTask posts the new task in the background and reloads the list on
// success, keeping the form with the error on failure.
func (a *App) createTask() {
	t := a.tasks
	if t == nil || t.createBusy {
		return
	}
	title := strings.TrimSpace(t.newTitle)
	if title == "" {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.createErr = S("tasks.noEnv")
		a.refresh()
		return
	}
	space := t.space
	body := t.newBody
	t.createBusy = true
	t.createErr = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, nil, env.Token)
		_, err := cl.CreateTask(ctx, tasks.Task{SpaceID: space, Title: title, Body: body})
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.createBusy = false
			if err != nil {
				cur.createErr = err.Error()
				a.bump()
				return
			}
			cur.creating = false
			cur.newTitle = ""
			cur.newBody = ""
			cur.createErr = ""
			cur.titleSig = nil
			cur.bodySig = nil
			a.refreshTasks()
		})
	}()
}

func (a *App) closeTasks() {
	if a.tasks == nil {
		return
	}
	a.tasks.open = false
	a.tasks.rev++
	a.refresh()
}

// selectTasksEnv switches environments and drops the space and list that
// belonged to the previous one.
func (a *App) selectTasksEnv(id core.SourceID) {
	t := a.tasks
	if t == nil {
		return
	}
	if t.env == id {
		return
	}
	t.env = id
	t.space = ""
	t.spaces = nil
	t.list = nil
	t.loaded = false
	t.task = ""
	t.detail = nil
	t.runs = nil
	t.events = nil
	a.refreshTasks()
}

// selectTasksSpace picks a space and reads its tasks.
func (a *App) selectTasksSpace(id string) {
	t := a.tasks
	if t == nil || t.space == id {
		return
	}
	t.space = id
	t.list = nil
	t.loaded = false
	t.task = ""
	t.detail = nil
	t.runs = nil
	t.events = nil
	a.refreshTasks()
}

func (a *App) tasksEnvByID(id core.SourceID) (tasksEnv, bool) {
	for _, e := range a.taskEnvs() {
		if e.Source == id {
			return e, true
		}
	}
	return tasksEnv{}, false
}

// refreshTasks starts a background read of spaces and, when one is chosen, its
// tasks. The UI thread never does HTTP for this.
func (a *App) refreshTasks() {
	t := a.tasks
	if t == nil || !t.open {
		return
	}
	t.rev++
	rev := t.rev
	t.loading = true
	t.err = ""
	env, ok := a.tasksEnvByID(t.env)
	if !ok || !a.taskCaps[t.env].OK {
		t.loading = false
		t.loaded = false
		t.spaces = nil
		t.list = nil
		a.refresh()
		return
	}
	space := t.space
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, nil, env.Token)
		spaces, err := cl.ListSpaces(ctx)
		var list []tasks.Task
		if err == nil && space != "" {
			list, _, err = cl.ListTasks(ctx, tasks.TaskFilter{SpaceID: space})
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.rev != rev || !cur.open {
				return
			}
			cur.loading = false
			if err != nil {
				cur.err = err.Error()
				cur.spaces = nil
				cur.list = nil
			} else {
				cur.loaded = true
				cur.spaces = spaces
				cur.list = list
			}
			a.bump()
		})
	}()
}

// openTaskDetail shows one task and reads its runs and events.
func (a *App) openTaskDetail(id string) {
	t := a.tasks
	if t == nil {
		return
	}
	t.task = id
	t.detail = nil
	t.runs = nil
	t.events = nil
	t.detailErr = ""
	t.actionErr = ""
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.detailErr = S("tasks.noEnv")
		a.refresh()
		return
	}
	t.detailRev++
	rev := t.detailRev
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, nil, env.Token)
		task, runs, err := cl.GetTask(ctx, id)
		var events []tasks.Event
		if err == nil {
			events, _, err = cl.ListEvents(ctx, tasks.EventFilter{TaskID: id})
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.detailRev != rev || !cur.open || cur.task != id {
				return
			}
			if err != nil {
				cur.detailErr = err.Error()
				cur.detail = nil
				cur.runs = nil
				cur.events = nil
			} else {
				cur.detail = &task
				cur.runs = runs
				cur.events = tailEvents(events, 20)
			}
			a.bump()
		})
	}()
}

// tailEvents keeps the newest n events in seq order.
func tailEvents(events []tasks.Event, n int) []tasks.Event {
	if len(events) <= n {
		return events
	}
	return events[len(events)-n:]
}

// closeTaskDetail returns from the detail view to the list.
func (a *App) closeTaskDetail() {
	t := a.tasks
	if t == nil {
		return
	}
	t.detailRev++
	t.task = ""
	t.detail = nil
	t.runs = nil
	t.events = nil
	t.detailErr = ""
	t.actionErr = ""
	a.refresh()
}

// taskAction runs one state action on the open task and reloads it on success.
func (a *App) taskAction(action string) {
	t := a.tasks
	if t == nil || t.busy || t.detail == nil {
		return
	}
	id := t.detail.ID
	if action == "approve" {
		sha := ""
		if len(t.runs) > 0 {
			sha = t.runs[len(t.runs)-1].Delivery.CandidateSHA
		}
		if sha == "" {
			t.actionErr = S("tasks.action.noCandidate")
			a.refresh()
			return
		}
		a.runTaskAction(id, action, sha)
		return
	}
	a.runTaskAction(id, action, "")
}

// runTaskAction posts the action in the background; approve carries candidate.
func (a *App) runTaskAction(id, action, candidate string) {
	t := a.tasks
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.actionErr = S("tasks.noEnv")
		a.refresh()
		return
	}
	t.busy = true
	t.actionErr = ""
	t.detailRev++
	rev := t.detailRev
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, nil, env.Token)
		var err error
		if action == "approve" {
			_, err = cl.ApproveTask(ctx, id, candidate)
		} else {
			_, _, err = cl.TaskAction(ctx, id, action, "")
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.detailRev != rev || cur.task != id {
				return
			}
			cur.busy = false
			if err != nil {
				cur.actionErr = err.Error()
				a.bump()
				return
			}
			a.refreshTasks()
			a.openTaskDetail(id)
		})
	}()
}

// taskActionLabel names the one state action the detail view offers.
func (a *App) taskActionLabel(st tasks.State) string {
	switch st {
	case tasks.StateBacklog:
		return S("tasks.action.start")
	case tasks.StateQueued, tasks.StateRunning, tasks.StateIntegrating:
		return S("tasks.action.cancel")
	case tasks.StateReview:
		return S("tasks.action.approve")
	case tasks.StateBlocked:
		return S("tasks.action.retry")
	case tasks.StateDone, tasks.StateCanceled:
		return S("tasks.action.reopen")
	}
	return ""
}

func (a *App) taskStateColor(st tasks.State) s.Color {
	switch st {
	case tasks.StateDone:
		return a.pal.Done
	case tasks.StateRunning, tasks.StateIntegrating:
		return a.pal.Accent
	case tasks.StateReview:
		return a.pal.Working
	case tasks.StateBlocked:
		return a.pal.Danger
	default:
		return a.pal.Text3
	}
}

// tasksChip is a pill that reads as one choice among a row of them.
func (a *App) tasksChip(label string, active bool, onClick func()) {
	ink, bg := a.pal.Text2, a.pal.Elevated
	if active {
		ink, bg = a.pal.AccentText, a.pal.AccentTint
	}
	b := ui.ButtonBase().Style(
		s.Padding(Space4, Space12), s.Radius(RadiusPill), s.Background(bg),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	).Label(label)
	b.FocusRing(true)
	b.Children(func() {
		ui.Text(label).Style(s.FontSize(FontLabel), s.TextColor(ink), s.SingleLine(true))
	})
	b.OnClick(onClick)
}

func (a *App) tasksView() {
	ui.DynamicOn(func() bool {
		a.rev.Get()
		return a.tasks != nil && a.tasks.open
	}, func(open bool) {
		if !open || a.tasks == nil {
			return
		}
		w, h := windowSize()
		ui.Overlay(func() {
			back := a.overlayBack()
			var panel ui.Element
			back.Children(func() {
				panelW := min(float32(720), w-32)
				panelH := min(float32(640), h*0.7)
				panel = a.overlaySurface(ui.Column().Style(
					s.Width(panelW), s.Height(panelH), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel),
				)).Role(ui.RoleDialog).Label(S("tasks.title")).Children(func() {
					// Content is keyed by what it shows, so an unrelated revision
					// does not remake the controls under the pointer.
					ui.DynamicOn(func() string {
						a.rev.Get()
						return a.tasksSignature()
					}, func(string) {
						a.tasksBody()
					})
				})
			})
			close := func() { a.closeTasks() }
			back.OverlayShortcut(0, ui.KeyEscape, close)
			panel.OnPressOutside(close)
		})
	})
}

func (a *App) tasksSignature() string {
	t := a.tasks
	if t == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s|%t/%t|%s|%s|%t|%s|%s|%t/%t/%s|", t.env, t.space, t.loading, t.loaded, t.err, t.task, t.busy, t.actionErr, t.detailErr, t.creating, t.createBusy, t.createErr)
	if t.detail != nil {
		fmt.Fprintf(&b, "d:%s:%s:%d;", t.detail.ID, t.detail.State, t.detail.Revision)
	}
	for _, r := range t.runs {
		fmt.Fprintf(&b, "r:%s:%s:%s;", r.ID, r.State, r.Delivery.CandidateSHA)
	}
	for _, ev := range t.events {
		fmt.Fprintf(&b, "v:%d:%s;", ev.Seq, ev.Kind)
	}
	for _, e := range a.usableTaskEnvs() {
		fmt.Fprintf(&b, "e:%s:%s;", e.Source, e.Name)
	}
	for _, e := range a.taskEnvs() {
		c := a.taskCaps[e.Source]
		fmt.Fprintf(&b, "c:%s:%t:%t:%s;", e.Source, c.Checked, c.OK, c.Hostname)
	}
	for _, sp := range t.spaces {
		fmt.Fprintf(&b, "s:%s:%s;", sp.ID, sp.Name)
	}
	for _, tk := range t.list {
		fmt.Fprintf(&b, "t:%s:%s:%s;", tk.ID, tk.State, tk.Title)
	}
	return b.String()
}

func (a *App) tasksBody() {
	t := a.tasks
	if t == nil {
		return
	}
	envs := a.usableTaskEnvs()
	// Title and environment chips sit 4px apart so the chips read as the
	// dialog's subtitle rather than a second toolbar.
	ui.Column().Style(s.Gap(Space4)).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
			ui.Text(S("tasks.title")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
			if t.space != "" && t.task == "" && !t.creating {
				a.button(S("tasks.new")).OnClick(func() {
					a.openTaskCreate()
				})
			}
			bareIconSquare("close", S("tasks.title"), a.actionSize()).OnClick(func() {
				a.closeTasks()
			})
		})
		if len(envs) > 0 {
			ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
				for _, e := range envs {
					e := e
					a.tasksChip(e.Name, e.Source == t.env, func() {
						a.selectTasksEnv(e.Source)
					})
				}
			})
		}
	})
	if len(envs) > 0 && len(t.spaces) > 0 {
		ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
			for _, sp := range t.spaces {
				sp := sp
				label := sp.Name
				if label == "" {
					label = sp.ID
				}
				a.tasksChip(label, sp.ID == t.space, func() {
					a.selectTasksSpace(sp.ID)
				})
			}
		})
	}
	if t.err != "" {
		ui.Text(S("tasks.error")+": "+t.err).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
	}
	if t.task != "" {
		a.taskDetailBody(t)
		ui.Text(S("tasks.hint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Padding(0, Space4))
		return
	}
	switch {
	case len(a.taskEnvs()) == 0:
		ui.Text(S("tasks.noEnv")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	case len(envs) == 0:
		checking := false
		for _, e := range a.taskEnvs() {
			if !a.taskCaps[e.Source].Checked {
				checking = true
				break
			}
		}
		if checking {
			ui.Text(S("tasks.checking")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		} else {
			ui.Text(S("tasks.noService")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		}
	case t.loading && !t.loaded:
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
	case t.space == "":
		ui.Text(S("tasks.noSpace")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	case t.creating:
		a.taskCreateForm(t)
	default:
		ui.Show(func() bool { return len(t.list) > 0 }, func() {
			ui.ScrollView().Key("tasks-list").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill)).Dividers(s.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
					for _, tk := range t.list {
						tk := tk
						i := ui.Row().Key(tk.ID).Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space8, Space8)).Children(func() {
							ui.Text(string(tk.State)).Style(
								s.FontSize(10), s.TextColor(a.taskStateColor(tk.State)),
								s.Padding(2, Space8), s.Radius(RadiusPill), s.Background(a.pal.Elevated), s.NoShrink(true),
							)
							ui.Text(tk.Title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
							ui.Text(shortTaskID(tk.ID)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
						})
						i.OnClick(func() { a.openTaskDetail(tk.ID) })
					}
				})
			})
		})
		if len(t.list) == 0 && !t.loading {
			ui.Text(S("tasks.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		}
	}
	ui.Text(S("tasks.hint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Padding(0, Space4))
}

// taskCreateForm is the new-task form shown in place of the list: a title, an
// optional body, and create/cancel.
func (a *App) taskCreateForm(t *tasksOverview) {
	if t.titleSig == nil {
		t.titleSig = ui.NewSignal(t.newTitle)
	}
	if t.bodySig == nil {
		t.bodySig = ui.NewSignal(t.newBody)
	}
	titleSig, bodySig := t.titleSig, t.bodySig
	ui.Watch(func() string { return titleSig.Get() }, func(v, _ string) {
		t.newTitle = v
	})
	ui.Watch(func() string { return bodySig.Get() }, func(v, _ string) {
		t.newBody = v
	})
	ui.Column().Style(s.Gap(Space8), s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		in := a.formInput(titleSig)
		in.Placeholder(S("tasks.field.title"))
		in.Label(S("tasks.field.title"))
		in.Element = in.Element.Style(s.Width(s.Fill))
		in.AutoFocus()
		body := a.formTextArea(a.textArea(bodySig))
		body.Placeholder(S("tasks.field.body"))
		body.Label(S("tasks.field.body"))
		body.Lines(3, 8)
		body.Element = body.Element.Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
		if t.createErr != "" {
			ui.Text(t.createErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
		}
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			create := a.primaryButton(S("tasks.create")).Disabled(func() bool {
				if t.createBusy {
					return true
				}
				title := t.newTitle
				if t.titleSig != nil {
					title = t.titleSig.Get()
				}
				return strings.TrimSpace(title) == ""
			})
			create.OnClick(func() {
				a.createTask()
			})
			a.button(S("tasks.cancel")).Disabled(t.createBusy).OnClick(func() {
				a.closeTaskCreate()
			})
		})
	})
}

// taskActionName is the API action the detail view offers for a state.
func taskActionName(st tasks.State) string {
	switch st {
	case tasks.StateBacklog:
		return "start"
	case tasks.StateQueued, tasks.StateRunning, tasks.StateIntegrating:
		return "cancel"
	case tasks.StateReview:
		return "approve"
	case tasks.StateBlocked:
		return "retry"
	case tasks.StateDone, tasks.StateCanceled:
		return "reopen"
	}
	return ""
}

// taskEventsPayload clips an event payload to one short line.
func taskEventsPayload(ev tasks.Event) string {
	var raw string
	switch v := ev.Payload.(type) {
	case nil:
		return ""
	case string:
		raw = v
	case []byte:
		raw = string(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		raw = string(b)
	}
	runes := []rune(raw)
	if len(runes) > 120 {
		return string(runes[:120]) + "…"
	}
	return raw
}

// taskDetailBody renders one task: header, fields, runs, events and actions.
func (a *App) taskDetailBody(t *tasksOverview) {
	if t.detailErr != "" {
		ui.Text(t.detailErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
		back := a.button(S("tasks.back"))
		back.OnClick(func() { a.closeTaskDetail() })
	})
	d := t.detail
	if d == nil {
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Start)).Children(func() {
		ui.Text(d.Title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0))
		ui.Text(string(d.State)).Style(
			s.FontSize(10), s.TextColor(a.taskStateColor(d.State)),
			s.Padding(2, Space8), s.Radius(RadiusPill), s.Background(a.pal.Elevated), s.NoShrink(true),
		)
	})
	meta := shortTaskID(d.ID)
	if d.Priority != 0 {
		meta += fmt.Sprintf(" · p%d", d.Priority)
	}
	ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	if len(d.Deps) > 0 {
		ui.Text("deps: "+strings.Join(d.Deps, ", ")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
	}
	if d.Body != "" {
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(S("tasks.body")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			ui.Text(d.Body).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.MaxLines(4))
		})
	}
	if d.Acceptance != "" {
		ui.Text(d.Acceptance).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(3))
	}
	ui.ScrollView().Key("tasks-detail").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space8)).Children(func() {
			a.taskDetailRuns(t)
			a.taskDetailEvents(t)
		})
	})
	a.taskDetailActions(t)
}

func (a *App) taskDetailRuns(t *tasksOverview) {
	ui.Text(S("tasks.runs")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	if len(t.runs) == 0 {
		return
	}
	runs := t.runs
	if len(runs) > 3 {
		runs = runs[len(runs)-3:]
	}
	for _, r := range runs {
		line := fmt.Sprintf("%s / %s", r.State, r.Phase)
		if r.Workspace.Branch != "" {
			line += " · " + r.Workspace.Branch
		}
		sha := r.Delivery.CandidateSHA
		if len(sha) > 8 {
			sha = sha[:8]
		}
		if sha != "" || r.Delivery.Verified || r.Delivery.Pushed {
			line += fmt.Sprintf(" · %s verified=%t pushed=%t", sha, r.Delivery.Verified, r.Delivery.Pushed)
		}
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(line).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.MaxLines(2))
			if r.Delivery.Note != "" {
				ui.Text(r.Delivery.Note).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.MaxLines(2))
			}
		})
	}
}

func (a *App) taskDetailEvents(t *tasksOverview) {
	ui.Text(S("tasks.events")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	for _, ev := range t.events {
		line := fmt.Sprintf("#%d %s %s", ev.Seq, ev.Kind, taskEventsPayload(ev))
		ui.Text(strings.TrimSpace(line)).Style(s.FontSize(10), s.TextColor(a.pal.Text3), s.MaxLines(1), s.Ellipsis("…"))
	}
}

func (a *App) taskDetailActions(t *tasksOverview) {
	d := t.detail
	if d == nil {
		return
	}
	label := a.taskActionLabel(d.State)
	action := taskActionName(d.State)
	if label == "" || action == "" {
		return
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
		if t.busy {
			label = S("tasks.action.busy")
		}
		b := a.primaryButton(label).Disabled(t.busy)
		b.OnClick(func() {
			if t.busy {
				return
			}
			a.taskAction(action)
		})
	})
	if t.actionErr != "" {
		ui.Text(t.actionErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
	}
}

// shortTaskID keeps the tail of a task id, which is the part a person can tell
// apart at a glance.
func shortTaskID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[len(id)-8:]
}

// sidebarTasks floats the Tasks entry above the settings gear in the same
// liquid glass, for the same reason: the sidebar list runs under it.
func (a *App) sidebarTasks() {
	surface := ui.Box().Style(s.Height(a.actionSize()), s.Radius(RadiusPill)).Material(a.pal.glassSurface(.62, .58))
	surface = a.pal.Elevation(surface)
	var trigger ui.Element
	surface.Children(func() {
		trigger = ui.ButtonBase().Style(
			s.Height(a.actionSize()),
			s.Padding(0, Space12),
			s.Radius(RadiusPill),
			s.Hover(s.Background(a.pal.hoverWash())),
			s.Pressed(s.Background(a.pal.pressWash())),
			ui.Animate(colourTransition()),
		).Label(S("tasks.title")).Tooltip(S("tasks.title"))
		trigger.FocusRing(true)
		trigger.Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
				ui.Icon(icon("queue")).Style(s.Width(Space16), s.Height(Space16))
				ui.Text(S("tasks.title")).Style(s.FontSize(FontLabel), s.SingleLine(true))
			})
		})
		trigger.OnClick(func() {
			a.openTasks()
		})
	})
}
