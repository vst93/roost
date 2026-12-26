package app

import (
	"context"
	"fmt"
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
	if envs := a.taskEnvs(); len(envs) > 0 {
		t.env = envs[0].Source
	}
	a.refreshTasks()
	a.refresh()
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
	if !ok {
		t.loading = false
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
	fmt.Fprintf(&b, "%s|%s|%t/%t|%s|", t.env, t.space, t.loading, t.loaded, t.err)
	for _, e := range a.taskEnvs() {
		fmt.Fprintf(&b, "e:%s:%s;", e.Source, e.Name)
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
	envs := a.taskEnvs()
	// Title and environment chips sit 4px apart so the chips read as the
	// dialog's subtitle rather than a second toolbar.
	ui.Column().Style(s.Gap(Space4)).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
			ui.Text(S("tasks.title")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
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
	switch {
	case len(envs) == 0:
		ui.Text(S("tasks.noEnv")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	case t.loading && !t.loaded:
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
	case t.space == "":
		ui.Text(S("tasks.noSpace")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	default:
		ui.Show(func() bool { return len(t.list) > 0 }, func() {
			ui.ScrollView().Key("tasks-list").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill)).Dividers(s.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
					for _, tk := range t.list {
						ui.Row().Key(tk.ID).Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space8, Space8)).Children(func() {
							ui.Text(string(tk.State)).Style(
								s.FontSize(10), s.TextColor(a.taskStateColor(tk.State)),
								s.Padding(2, Space8), s.Radius(RadiusPill), s.Background(a.pal.Elevated), s.NoShrink(true),
							)
							ui.Text(tk.Title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
							ui.Text(shortTaskID(tk.ID)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
						})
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
