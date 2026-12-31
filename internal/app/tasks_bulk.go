package app

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// taskBulkStateKey is the selection group key for one state heading in the
// grouped list, and taskBulkColumnKey the key for one board lane.
func taskBulkStateKey(st tasks.State) string { return "state:" + string(st) }

func taskBulkColumnKey(id string) string { return "col:" + id }

// taskBoardColumnIDForState maps a task state to the board lane that holds it.
func taskBoardColumnIDForState(st tasks.State) string {
	for _, col := range taskBoardColumns {
		if slices.Contains(col.states, st) {
			return col.id
		}
	}
	return ""
}

// taskBulkActive reports whether the given state group is in selection mode.
func (a *App) taskBulkActive(t *tasksOverview, key string) bool {
	return t != nil && key != "" && t.bulkGroup == key
}

// taskBulkReset leaves selection mode for the whole task view.
func (a *App) taskBulkReset(t *tasksOverview) {
	if t == nil {
		return
	}
	t.bulkGroup = ""
	t.bulkSel = nil
}

// taskBulkStart enters selection mode on one state group's cards.
func (a *App) taskBulkStart(t *tasksOverview, key string) {
	if t == nil || key == "" || t.busy {
		return
	}
	t.bulkGroup = key
	t.bulkSel = map[string]bool{}
	a.refresh()
}

// taskBulkClose leaves selection mode and drops the checked ids.
func (a *App) taskBulkClose(t *tasksOverview) {
	if t == nil || t.busy {
		return
	}
	a.taskBulkReset(t)
	a.refresh()
}

// taskBulkToggle flips one task's check box while its group is selecting.
func (a *App) taskBulkToggle(t *tasksOverview, id string) {
	if t == nil || id == "" || t.busy {
		return
	}
	if t.bulkSel == nil {
		t.bulkSel = map[string]bool{}
	}
	if t.bulkSel[id] {
		delete(t.bulkSel, id)
	} else {
		t.bulkSel[id] = true
	}
	a.refresh()
}

// taskBulkSelectAll toggles every task in the visible group: all off when
// everything is already checked, otherwise all on. This is the shortcut for
// clearing a finished or canceled column.
func (a *App) taskBulkSelectAll(t *tasksOverview, items []tasks.Task) {
	if t == nil || t.busy {
		return
	}
	if t.bulkSel == nil {
		t.bulkSel = map[string]bool{}
	}
	all := len(items) > 0
	for _, tk := range items {
		if !t.bulkSel[tk.ID] {
			all = false
			break
		}
	}
	if all {
		for _, tk := range items {
			delete(t.bulkSel, tk.ID)
		}
	} else {
		for _, tk := range items {
			t.bulkSel[tk.ID] = true
		}
	}
	a.refresh()
}

// taskBulkSelectedTasks returns the checked tasks from the visible group in
// their display order.
func (a *App) taskBulkSelectedTasks(t *tasksOverview, items []tasks.Task) []tasks.Task {
	if t == nil || len(t.bulkSel) == 0 {
		return nil
	}
	out := make([]tasks.Task, 0, len(t.bulkSel))
	for _, tk := range items {
		if t.bulkSel[tk.ID] {
			out = append(out, tk)
		}
	}
	return out
}

// taskBulkChecked reports whether all or some of a group is selected.
func (a *App) taskBulkChecked(t *tasksOverview, items []tasks.Task) (all, some bool) {
	if t == nil || len(items) == 0 {
		return false, false
	}
	all = true
	for _, tk := range items {
		if t.bulkSel != nil && t.bulkSel[tk.ID] {
			some = true
		} else {
			all = false
		}
	}
	return all && some, some
}

// taskBulkGroupContains reports whether a task belongs to the active group.
func (t *tasksOverview) taskBulkGroupContains(key string, tk tasks.Task) bool {
	switch {
	case strings.HasPrefix(key, "state:"):
		return string(tk.State) == strings.TrimPrefix(key, "state:")
	case strings.HasPrefix(key, "col:"):
		id := strings.TrimPrefix(key, "col:")
		for _, col := range taskBoardColumns {
			if col.id == id {
				return slices.Contains(col.states, tk.State)
			}
		}
	}
	return false
}

// taskBulkPrune drops checked ids that no longer exist in the active group
// after a poll or a state change.
func (t *tasksOverview) taskBulkPrune() {
	if t == nil || t.bulkGroup == "" || len(t.bulkSel) == 0 {
		return
	}
	for id := range t.bulkSel {
		found := false
		for _, tk := range t.list {
			if tk.ID == id && t.taskBulkGroupContains(t.bulkGroup, tk) {
				found = true
				break
			}
		}
		if !found {
			delete(t.bulkSel, id)
		}
	}
}

// taskBulkCheckVisual draws the check square used by both the select-all
// control and card check boxes. It is decorative; the surrounding control
// carries the role, label and checked state.
func (a *App) taskBulkCheckVisual(checked, partial bool) ui.Element {
	box := ui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Radius(4), s.BorderWidth(1.5), s.Align(s.Center), s.Justify(s.Center), ui.Animate(colourTransition()))
	switch {
	case partial:
		box = box.Style(s.Background(a.pal.AccentFill), s.BorderColor(a.pal.AccentFill))
		box.Children(func() {
			ui.Box().Style(s.Width(8), s.Height(2), s.Radius(1), s.Background(a.pal.OnAccent))
		})
	case checked:
		box = box.Style(s.Background(a.pal.AccentFill), s.BorderColor(a.pal.AccentFill))
		box.Children(func() {
			ui.Icon(icon("check")).Style(s.Width(12), s.Height(12), s.TextColor(a.pal.OnAccent), s.NoShrink(true))
		})
	default:
		box = box.Style(s.BorderColor(a.pal.Text3.Alpha(.65)))
	}
	return box
}

// taskBulkCardCheck is the selectable check box shown on a card in an active
// group. The whole card also toggles it, so the hit target is generous.
func (a *App) taskBulkCardCheck(t *tasksOverview, tk tasks.Task, key string) ui.Element {
	label := fmt.Sprintf(S("tasks.bulk.selectTask"), tk.Title)
	checked := t.bulkSel != nil && t.bulkSel[tk.ID]
	el := ui.Box().Role(ui.RoleCheckBox).Label(label).Tooltip(label).Checked(checked)
	el = el.Style(s.Width(18), s.Height(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(5), s.Hover(s.Background(a.pal.hoverWash())))
	el = el.Focusable().FocusRing(true)
	el.OnClick(func() { a.taskBulkToggle(t, tk.ID) })
	el.Children(func() { a.taskBulkCheckVisual(checked, false) })
	return el
}

// taskBulkSelectAllControl is the tri-state select-all check box in a group's
// selection bar.
func (a *App) taskBulkSelectAllControl(t *tasksOverview, items []tasks.Task, compact bool) ui.Element {
	all, some := a.taskBulkChecked(t, items)
	label := S("tasks.bulk.selectAll")
	text := label
	if compact {
		text = S("tasks.bulk.all")
	}
	size := float32(24)
	if a.phone() {
		size = a.actionSize()
	}
	btn := ui.ButtonBase().Role(ui.RoleCheckBox).Label(label).Tooltip(label).Checked(all)
	btn = btn.Style(s.MinHeight(size), s.Padding(0, Space4), s.Gap(Space4), s.Align(s.Center), s.Radius(RadiusPill), s.Hover(s.Background(a.pal.hoverWash())), s.Pressed(s.Background(a.pal.pressWash()))).FocusRing(true)
	btn.OnClick(func() { a.taskBulkSelectAll(t, items) })
	btn.Children(func() {
		a.taskBulkCheckVisual(all, some && !all)
		ui.Text(text).Style(s.FontSize(10), s.TextColor(a.pal.Text2), s.SingleLine(true))
	})
	return btn
}

// taskBulkButton is the batch-entry button each task group's heading carries.
func (a *App) taskBulkButton(t *tasksOverview, key string, items []tasks.Task, compact bool) ui.Element {
	label := S("tasks.bulk.button")
	btn := a.button("").Label(label).Tooltip(label).Disabled(t.busy)
	if a.phone() {
		btn = btn.Style(s.MinHeight(phoneTasksControlH), s.Padding(0, Space8), s.NoShrink(true))
	} else {
		btn = btn.Style(s.MinHeight(0), s.Padding(Space4, Space8), s.NoShrink(true))
	}
	btn.Children(func() {
		ui.Text(label).Style(s.FontSize(10), s.TextColor(a.pal.Text2), s.SingleLine(true))
	})
	btn.OnClick(func() { a.taskBulkStart(t, key) })
	return btn
}

// taskBulkBar is the selection line under a group heading: select all, the
// checked count and the batch-actions menu.
func (a *App) taskBulkBar(t *tasksOverview, key string, items []tasks.Task, compact bool) {
	selected := a.taskBulkSelectedTasks(t, items)
	n := len(selected)
	ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
		a.taskBulkSelectAllControl(t, items, compact)
		count := fmt.Sprintf(S("tasks.bulk.selected"), n)
		if compact {
			count = fmt.Sprintf("%d/%d", n, len(items))
		}
		ui.Text(count).Style(s.FontSize(10), s.TextColor(a.pal.Text2), s.NoShrink(true))
		var actions ui.Element
		if a.phone() {
			actions = a.button(S("tasks.bulk.actions")).Disabled(t.busy || n == 0).Style(s.FontSize(12))
		} else {
			actions = a.glassIconSquare("more", S("tasks.bulk.actions"), 24).Disabled(t.busy || n == 0)
		}
		a.menuButton(actions, a.taskBulkMenu(t, items))
	})
}

// tasksBulkGroup renders a state group heading with its batch-entry button or,
// while selection is active, its select-all/action bar. The same heading is
// used by board columns and grouped lists.
func (a *App) tasksBulkGroup(t *tasksOverview, key, label string, items []tasks.Task, compact bool, pad []s.Attr) {
	attrs := []s.Attr{s.Gap(Space4), s.Width(s.Fill)}
	attrs = append(attrs, pad...)
	ui.Column().Style(attrs...).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Text(label).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(a.pal.Text2), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(strconv.Itoa(len(items))).Style(
				s.FontSize(10), s.TextColor(a.pal.Text3), s.NoShrink(true),
				s.Padding(0, Space4), s.Radius(RadiusPill), s.Background(a.pal.tasksCardFill()),
			)
			if a.taskBulkActive(t, key) {
				if a.phone() {
					closeBtn := a.button(S("tasks.bulk.exit")).Style(s.FontSize(12))
					closeBtn.OnClick(func() { a.taskBulkClose(t) })
				} else {
					closeBtn := a.glassIconSquare("close", S("tasks.bulk.exit"), 22)
					closeBtn.OnClick(func() { a.taskBulkClose(t) })
				}
			} else if len(items) > 0 {
				a.taskBulkButton(t, key, items, compact)
			}
		})
		if a.taskBulkActive(t, key) {
			a.taskBulkBar(t, key, items, compact)
		}
	})
}

// taskBulkMoveLabel titles one batch move for a target state, matching the
// wording the single-card menu uses for the same move.
func (a *App) taskBulkMoveLabel(target tasks.State) string {
	switch target {
	case tasks.StateBacklog:
		return S("tasks.card.move.backlog")
	case tasks.StateQueued:
		return S("tasks.card.move.queued")
	case tasks.StateReview:
		return S("tasks.card.move.review")
	case tasks.StateCanceled:
		return S("tasks.card.cancel")
	}
	return fmt.Sprintf(S("tasks.bulk.move"), a.taskStateLabel(target))
}

func allTasksMoveAllowed(selected []tasks.Task, target tasks.State) bool {
	if len(selected) == 0 {
		return false
	}
	for _, tk := range selected {
		if !taskMoveAllowed(tk.State, target) {
			return false
		}
	}
	return true
}

func allTasksInState(selected []tasks.Task, st tasks.State) bool {
	if len(selected) == 0 {
		return false
	}
	for _, tk := range selected {
		if tk.State != st {
			return false
		}
	}
	return true
}

// taskBulkMenu fills the batch actions menu from the checked tasks: moves or
// accept when every checked task allows them, then delete.
func (a *App) taskBulkMenu(t *tasksOverview, items []tasks.Task) func(*appMenu) {
	return func(m *appMenu) {
		selected := a.taskBulkSelectedTasks(t, items)
		if len(selected) == 0 {
			m.Item(S("tasks.bulk.none")).Disabled(true)
			return
		}
		ids := make([]string, len(selected))
		for i, tk := range selected {
			ids[i] = tk.ID
		}
		if allTasksInState(selected, tasks.StateReview) {
			m.Item(S("tasks.action.accept")).OnClick(func() {
				if t.busy {
					return
				}
				a.acceptTasksAction(t, ids)
			})
		}
		for _, target := range []tasks.State{tasks.StateBacklog, tasks.StateQueued, tasks.StateReview, tasks.StateCanceled} {
			if !allTasksMoveAllowed(selected, target) {
				continue
			}
			target := target
			m.Item(a.taskBulkMoveLabel(target)).OnClick(func() {
				if t.busy {
					return
				}
				a.moveTasksAction(t, ids, string(target))
			})
		}
		m.Separator()
		m.Item(fmt.Sprintf(S("tasks.bulk.delete"), len(ids))).Danger().OnClick(func() {
			if t.busy {
				return
			}
			a.confirmDeleteTasks(t, selected)
		})
	}
}

func taskIDList(selected []tasks.Task) []string {
	ids := make([]string, 0, len(selected))
	for _, tk := range selected {
		if tk.ID != "" {
			ids = append(ids, tk.ID)
		}
	}
	return ids
}

// confirmDeleteTasks asks once before removing every selected task, since
// their worktrees, branches and history go with them.
func (a *App) confirmDeleteTasks(t *tasksOverview, selected []tasks.Task) {
	ids := taskIDList(selected)
	if len(ids) == 0 {
		return
	}
	a.confirm = confirmState{
		open:   true,
		title:  S("tasks.bulk.deleteTitle"),
		body:   fmt.Sprintf(S("tasks.bulk.deleteConfirm"), len(ids)),
		action: S("tasks.bulk.deleteAction"),
		onYes:  func() { a.deleteTasksAction(t, ids) },
	}
	a.refresh()
}

// queueTaskBulkCall runs one call per selected id, keeps t.busy held while the
// batch is in flight, removes succeeded ids from the selection and reports
// partial failures without losing the failed cards.
func (a *App) queueTaskBulkCall(t *tasksOverview, timeout time.Duration, ids []string, call func(context.Context, *tasks.Client, string) error, ok func(int)) {
	if t == nil || t.busy || len(ids) == 0 {
		return
	}
	env, okEnv := a.tasksEnvByID(t.env)
	if !okEnv {
		t.actionErr = S("tasks.noEnv")
		a.toastErr(t.actionErr)
		a.refresh()
		return
	}
	t.busy = true
	t.actionErr = ""
	t.sessionHint = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		done := make([]string, 0, len(ids))
		failed := make([]string, 0)
		var firstErr error
		for i, id := range ids {
			err := call(ctx, cl, id)
			if err == nil {
				done = append(done, id)
				continue
			}
			failed = append(failed, id)
			if firstErr == nil {
				firstErr = err
			}
			if ctx.Err() != nil {
				if i+1 < len(ids) {
					failed = append(failed, ids[i+1:]...)
				}
				break
			}
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur != t {
				return
			}
			cur.busy = false
			for _, id := range done {
				delete(cur.bulkSel, id)
			}
			if firstErr != nil {
				cur.actionErr = fmt.Sprintf(S("tasks.bulk.partial"), len(done), len(failed), firstErr)
				a.toastErr(cur.actionErr)
				if len(cur.bulkSel) == 0 {
					cur.bulkGroup = ""
					cur.bulkSel = nil
				}
				a.bump()
			} else {
				cur.actionErr = ""
				cur.bulkGroup = ""
				cur.bulkSel = nil
				if ok != nil {
					ok(len(done))
				}
				a.bump()
			}
			a.refreshTasks()
		})
	}()
}

func taskBulkTimeout(perTask time.Duration, n int) time.Duration {
	if n < 1 {
		n = 1
	}
	return perTask * time.Duration(n)
}

func (a *App) deleteTasksAction(t *tasksOverview, ids []string) {
	a.queueTaskBulkCall(t, taskBulkTimeout(taskCallTimeout, len(ids)), ids, func(ctx context.Context, cl *tasks.Client, id string) error {
		return cl.DeleteTask(ctx, id)
	}, func(done int) {
		a.toast(fmt.Sprintf(S("tasks.bulk.deleted"), done))
	})
}

func (a *App) moveTasksAction(t *tasksOverview, ids []string, state string) {
	label := a.taskStateLabel(tasks.State(state))
	a.queueTaskBulkCall(t, taskBulkTimeout(taskCallTimeout, len(ids)), ids, func(ctx context.Context, cl *tasks.Client, id string) error {
		_, _, err := cl.TaskAction(ctx, id, "move", state)
		return err
	}, func(done int) {
		a.toast(fmt.Sprintf(S("tasks.bulk.moved"), done, label))
	})
}

func (a *App) acceptTasksAction(t *tasksOverview, ids []string) {
	a.queueTaskBulkCall(t, taskBulkTimeout(taskDeliveryCallTimeout, len(ids)), ids, func(ctx context.Context, cl *tasks.Client, id string) error {
		_, err := cl.AcceptTask(ctx, id)
		return err
	}, func(done int) {
		a.toast(fmt.Sprintf(S("tasks.bulk.accepted"), done))
	})
}
