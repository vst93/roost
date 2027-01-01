package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// taskUserInput is one message recorded on a task after filing it: a note a
// person added, a steer to the running bot, or the bot's own reply. The copy
// dialog lists these in order so a replacement task can carry only the
// messages that matter.
type taskUserInput struct {
	Seq  int64
	TS   time.Time
	Kind string
	Text string
}

const (
	taskDuplicateModeOriginal = "original"
	taskDuplicateModeMerged   = "merged"
)

// taskDuplicateState is the open copy dialog or a copy in flight. source is a
// snapshot taken when the action starts, so a background refresh of the detail
// cannot change what is being copied mid-dialog.
type taskDuplicateState struct {
	open     bool
	mode     string
	source   tasks.Task
	original string
	inputs   []taskUserInput
	selected map[int64]bool
	busy     bool
	err      string
}

// taskDuplicateBusy reports whether a task copy is already being created.
func (t *tasksOverview) taskDuplicateBusy() bool {
	return t != nil && t.duplicate != nil && t.duplicate.busy
}

// taskUserInputs extracts the person's messages from a task's event log in
// chronological order. Agent replies, receipts, and server-generated conflict
// prompts are not user input.
func taskUserInputs(events []tasks.Event) []taskUserInput {
	out := make([]taskUserInput, 0)
	for _, ev := range events {
		var kind string
		switch ev.Kind {
		case "task.comment":
			if payloadField(ev.Payload, "conflict") == "true" {
				continue
			}
			kind = ev.Kind
		case "task.steer":
			kind = ev.Kind
		default:
			continue
		}
		text := strings.TrimSpace(payloadField(ev.Payload, "text"))
		if text == "" {
			continue
		}
		out = append(out, taskUserInput{Seq: ev.Seq, TS: ev.TS, Kind: kind, Text: text})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// taskDuplicateMessages lists every message the copy dialog can show: the
// person's comments and steers plus the bot's readable replies. Raw tool-call
// payloads and server conflict prompts are skipped.
func taskDuplicateMessages(events []tasks.Event) []taskUserInput {
	out := make([]taskUserInput, 0)
	for _, ev := range events {
		var kind, text string
		switch ev.Kind {
		case "task.comment":
			if payloadField(ev.Payload, "conflict") == "true" {
				continue
			}
			kind = ev.Kind
			text = payloadField(ev.Payload, "text")
		case "task.steer":
			kind = ev.Kind
			text = payloadField(ev.Payload, "text")
		case "task.agent.reply":
			kind = ev.Kind
			text = taskEventReplyText(ev)
			trimmed := strings.TrimSpace(text)
			if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
				continue
			}
		default:
			continue
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		out = append(out, taskUserInput{Seq: ev.Seq, TS: ev.TS, Kind: kind, Text: text})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// taskDuplicateDefaultSelection checks the person's own messages by default;
// bot replies stay optional so a copy does not grow a transcript by accident.
func taskDuplicateDefaultSelection(inputs []taskUserInput) map[int64]bool {
	sel := make(map[int64]bool, len(inputs))
	for _, in := range inputs {
		if in.Kind != "task.agent.reply" {
			sel[in.Seq] = true
		}
	}
	return sel
}

// applyTaskDuplicateInputs replaces the dialog's message list. When initial is
// false the person's existing checks are kept and newly arrived messages use
// the default selection.
func applyTaskDuplicateInputs(d *taskDuplicateState, inputs []taskUserInput, initial bool) {
	if initial {
		d.inputs = inputs
		d.selected = taskDuplicateDefaultSelection(inputs)
		return
	}
	prev := make(map[int64]bool, len(d.inputs))
	for _, in := range d.inputs {
		prev[in.Seq] = true
	}
	sel := make(map[int64]bool, len(inputs))
	for _, in := range inputs {
		if prev[in.Seq] {
			if d.selected[in.Seq] {
				sel[in.Seq] = true
			}
			continue
		}
		if in.Kind != "task.agent.reply" {
			sel[in.Seq] = true
		}
	}
	d.inputs = inputs
	d.selected = sel
}

// taskInitialDescription returns the description the task was filed with,
// taken from its task.created event, falling back to the current body for
// older logs that did not record it. An edit to the task does not replace this
// initial description.
func taskInitialDescription(tk tasks.Task, events []tasks.Event) string {
	for _, ev := range events {
		if ev.Kind != "task.created" || (ev.TaskID != "" && tk.ID != "" && ev.TaskID != tk.ID) {
			continue
		}
		if body := strings.TrimSpace(payloadField(ev.Payload, "body")); body != "" {
			return body
		}
	}
	return strings.TrimSpace(tk.Body)
}

// mergedTaskBody is the description a merged copy carries: the original body
// followed by the selected messages, each marked with its number and time.
func mergedTaskBody(original string, inputs []taskUserInput, selected map[int64]bool) string {
	parts := make([]string, 0, len(inputs)+2)
	if body := strings.TrimSpace(original); body != "" {
		parts = append(parts, body)
	}
	var picked []taskUserInput
	for _, in := range inputs {
		if selected[in.Seq] {
			picked = append(picked, in)
		}
	}
	if len(picked) == 0 {
		return strings.Join(parts, "\n\n")
	}
	parts = append(parts, S("tasks.duplicate.mergedHeading"))
	for i, in := range picked {
		header := fmt.Sprintf(S("tasks.duplicate.inputLabel"), i+1)
		if !in.TS.IsZero() {
			header += " · " + in.TS.Local().Format("2006-01-02 15:04")
		}
		parts = append(parts, header+"\n"+in.Text)
	}
	return strings.Join(parts, "\n\n")
}

func cloneTaskForDuplicate(tk tasks.Task) tasks.Task {
	out := tk
	out.Deps = append([]string(nil), tk.Deps...)
	out.Attachments = append([]tasks.TaskAttachment(nil), tk.Attachments...)
	return out
}

// copyTaskAttachments stages fresh server-side uploads with the same bytes and
// names as the source task's attachments, because an upload belongs to one
// task and cannot be referenced by a second one.
func copyTaskAttachments(ctx context.Context, cl *tasks.Client, atts []tasks.TaskAttachment) ([]tasks.TaskAttachment, []string, error) {
	refs := make([]tasks.TaskAttachment, 0, len(atts))
	uploaded := make([]string, 0, len(atts))
	for _, att := range atts {
		if att.ID == "" {
			continue
		}
		data, err := cl.FetchTaskAttachment(ctx, att.ID)
		if err != nil {
			discardTaskUploads(ctx, cl, uploaded)
			return nil, nil, fmt.Errorf("%s: %w", att.Name, err)
		}
		name := att.Name
		if strings.TrimSpace(name) == "" {
			name = "attachment"
		}
		up, err := cl.UploadTaskAttachment(ctx, name, data, "")
		if err != nil {
			discardTaskUploads(ctx, cl, uploaded)
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
		uploaded = append(uploaded, up.ID)
		refs = append(refs, tasks.TaskAttachment{ID: up.ID})
	}
	return refs, uploaded, nil
}

func discardTaskUploads(ctx context.Context, cl *tasks.Client, ids []string) {
	for _, id := range ids {
		_ = cl.DeleteTaskUpload(ctx, id)
	}
}

// duplicateTaskOriginal opens a confirmation dialog for a copy that keeps the
// task's current configuration and its original description.
func (a *App) duplicateTaskOriginal(tk tasks.Task) {
	t := a.tasks
	if t == nil || t.busy || t.taskDuplicateBusy() || tk.ID == "" {
		return
	}
	orig := taskInitialDescription(tk, t.events)
	source := cloneTaskForDuplicate(tk)
	source.Body = orig
	t.duplicate = &taskDuplicateState{
		open:     true,
		mode:     taskDuplicateModeOriginal,
		source:   source,
		original: orig,
	}
	a.refresh()
}

// openTaskDuplicateMerge opens the message picker over the task's messages,
// with the person's own messages checked by default. The complete event log
// is fetched in the background so the dialog never opens empty from a stale
// or partial local list.
func (a *App) openTaskDuplicateMerge(tk tasks.Task) {
	t := a.tasks
	if t == nil || t.busy || t.taskDuplicateBusy() || tk.ID == "" {
		return
	}
	orig := taskInitialDescription(tk, t.events)
	source := cloneTaskForDuplicate(tk)
	source.Body = orig
	d := &taskDuplicateState{
		open:     true,
		mode:     taskDuplicateModeMerged,
		source:   source,
		original: orig,
	}
	applyTaskDuplicateInputs(d, taskDuplicateMessages(t.events), true)
	t.duplicate = d
	a.refresh()
	a.loadTaskDuplicateMessages(t, d, tk.ID)
}

// loadTaskDuplicateMessages reads the task's full event log and refreshes the
// open picker if it differs from what the detail had loaded.
func (a *App) loadTaskDuplicateMessages(t *tasksOverview, d *taskDuplicateState, id string) {
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		return
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		events, err := taskEventsAfter(ctx, cl, id, 0)
		if err != nil {
			return
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.duplicate != d || !d.open || d.busy {
				return
			}
			next := taskDuplicateMessages(events)
			if taskDuplicateInputsSigOf(next) == taskDuplicateInputsSigOf(d.inputs) {
				return
			}
			applyTaskDuplicateInputs(d, next, false)
			a.bump()
		})
	}()
}

// syncTaskDuplicateInputs folds newly polled events into the open picker.
func (a *App) syncTaskDuplicateInputs(t *tasksOverview) {
	d := t.duplicate
	if d == nil || !d.open || d.busy || d.mode != taskDuplicateModeMerged {
		return
	}
	next := taskDuplicateMessages(t.events)
	if taskDuplicateInputsSigOf(next) == taskDuplicateInputsSigOf(d.inputs) {
		return
	}
	applyTaskDuplicateInputs(d, next, false)
}

// closeTaskDuplicate dismisses the copy dialog unless a copy is in flight.
func (a *App) closeTaskDuplicate() {
	t := a.tasks
	if t == nil || t.duplicate == nil || t.duplicate.busy {
		return
	}
	t.duplicate = nil
	a.refresh()
}

// confirmTaskDuplicate builds the copy's description from the dialog mode and
// starts the copy.
func (a *App) confirmTaskDuplicate() {
	t := a.tasks
	if t == nil || t.busy || t.duplicate == nil || !t.duplicate.open || t.duplicate.busy {
		return
	}
	d := t.duplicate
	if d.source.ID == "" {
		return
	}
	body := d.original
	if d.mode == taskDuplicateModeMerged {
		body = mergedTaskBody(d.original, d.inputs, d.selected)
	}
	a.startTaskDuplicateCopy(d.source, body)
}

// startTaskDuplicateCopy creates the new task with every configuration field
// copied from source and body as its description. It runs in the background
// and reports failures in the dialog when one is open.
func (a *App) startTaskDuplicateCopy(source tasks.Task, body string) {
	t := a.tasks
	if t == nil || t.busy || t.taskDuplicateBusy() || source.ID == "" || source.SpaceID == "" {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.actionErr = S("tasks.noEnv")
		a.toastErr(t.actionErr)
		a.refresh()
		return
	}
	dup := t.duplicate
	if dup == nil {
		dup = &taskDuplicateState{}
		t.duplicate = dup
	}
	dialog := dup.open
	dup.busy = true
	dup.err = ""
	src := cloneTaskForDuplicate(source)
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		timeout := 15 * time.Second
		if len(src.Attachments) > 0 {
			timeout = 2 * time.Minute
		}
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		refs, uploaded, err := copyTaskAttachments(ctx, cl, src.Attachments)
		var created tasks.Task
		if err == nil {
			created, err = cl.CreateTask(ctx, tasks.Task{
				SpaceID:     src.SpaceID,
				AgentID:     src.AgentID,
				Title:       src.Title,
				Body:        body,
				Acceptance:  src.Acceptance,
				Priority:    src.Priority,
				Delivery:    src.Delivery,
				Deps:        append([]string(nil), src.Deps...),
				Attachments: refs,
			})
			if err != nil {
				discardTaskUploads(ctx, cl, uploaded)
			}
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.duplicate != dup {
				return
			}
			dup.busy = false
			if err != nil {
				if dialog && dup.open {
					dup.err = err.Error()
				} else {
					cur.duplicate = nil
				}
				a.toastErr(err.Error())
				a.bump()
				return
			}
			cur.duplicate = nil
			a.toast(S("tasks.duplicate.created"))
			if created.ID != "" {
				a.openTaskDetail(created.ID)
			}
			a.refreshTasks()
		})
	}()
}

type taskDuplicateOverlayKey struct {
	open   bool
	taskID string
	mode   string
}

type taskDuplicateContentKey struct {
	open     bool
	taskID   string
	mode     string
	original int
	inputs   string
	sel      string
	busy     bool
	err      string
}

func taskDuplicateSelectionSig(d *taskDuplicateState) string {
	var b strings.Builder
	for _, in := range d.inputs {
		if d.selected[in.Seq] {
			fmt.Fprintf(&b, "%d,", in.Seq)
		}
	}
	return b.String()
}

func taskDuplicateInputsSigOf(inputs []taskUserInput) string {
	var b strings.Builder
	for _, in := range inputs {
		fmt.Fprintf(&b, "%d:%s:%d;", in.Seq, in.Kind, len(in.Text))
	}
	return b.String()
}

// taskDuplicateOverlay draws the copy dialog: a confirmation with the original
// description, or the message picker that merges chosen messages into the new
// task's description. Its outer layer is keyed only by the open task so
// toggling a message does not replay the dialog's arrival motion.
func (a *App) taskDuplicateOverlay() {
	ui.DynamicOn(func() taskDuplicateOverlayKey {
		a.rev.Get()
		t := a.tasks
		if t == nil || t.duplicate == nil || !t.duplicate.open {
			return taskDuplicateOverlayKey{}
		}
		return taskDuplicateOverlayKey{open: true, taskID: t.duplicate.source.ID, mode: t.duplicate.mode}
	}, func(k taskDuplicateOverlayKey) {
		if !k.open {
			return
		}
		title := S("tasks.duplicate.originalTitle")
		if k.mode == taskDuplicateModeMerged {
			title = S("tasks.duplicate.merged")
		}
		w, h := windowSize()
		ui.Overlay(func() {
			back := a.overlayBack()
			var panel ui.Element
			back.Children(func() {
				panel = a.overlaySurface(ui.Column().Style(
					s.Width(min(float32(560), w-32)),
					s.MaxHeight(h-32),
					s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel),
				).Role(ui.RoleDialog).Label(title)).Children(func() {
					ui.DynamicOn(func() taskDuplicateContentKey {
						a.rev.Get()
						t := a.tasks
						if t == nil || t.duplicate == nil || !t.duplicate.open {
							return taskDuplicateContentKey{}
						}
						d := t.duplicate
						return taskDuplicateContentKey{
							open:     true,
							taskID:   d.source.ID,
							mode:     d.mode,
							original: len(d.original),
							inputs:   taskDuplicateInputsSigOf(d.inputs),
							sel:      taskDuplicateSelectionSig(d),
							busy:     d.busy,
							err:      d.err,
						}
					}, func(k taskDuplicateContentKey) {
						if !k.open {
							return
						}
						t := a.tasks
						if t == nil || t.duplicate == nil || !t.duplicate.open {
							return
						}
						d := t.duplicate
						isMerge := d.mode == taskDuplicateModeMerged
						title := S("tasks.duplicate.originalTitle")
						hint := S("tasks.duplicate.originalHint")
						if isMerge {
							title = S("tasks.duplicate.merged")
							hint = S("tasks.duplicate.hint")
						}
						selectedCount := 0
						for _, in := range d.inputs {
							if d.selected[in.Seq] {
								selectedCount++
							}
						}
						ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
							ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0))
							closeBtn := bareIconSquare("close", S("tasks.close"), a.actionSize()).Disabled(d.busy)
							closeBtn.OnClick(func() { a.closeTaskDuplicate() })
						})
						ui.Text(hint).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
						if isMerge {
							ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
								ui.Text(fmt.Sprintf(S("tasks.duplicate.selectedCount"), selectedCount, len(d.inputs))).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Grow(1), s.MinWidth(0))
								allBtn := a.glassWordedButton("checkbox", S("tasks.duplicate.selectAll"), 11).Style(s.FontSize(11), s.MinHeight(a.actionSize())).Disabled(d.busy || len(d.inputs) == 0 || selectedCount == len(d.inputs))
								allBtn.OnClick(func() {
									if d.busy {
										return
									}
									for _, in := range d.inputs {
										d.selected[in.Seq] = true
									}
									a.refresh()
								})
								noneBtn := a.glassWordedButton("close", S("tasks.duplicate.selectNone"), 11).Style(s.FontSize(11), s.MinHeight(a.actionSize())).Disabled(d.busy || selectedCount == 0)
								noneBtn.OnClick(func() {
									if d.busy {
										return
									}
									d.selected = map[int64]bool{}
									a.refresh()
								})
							})
						}
						maxScroll := max(float32(140), h-360)
						ui.ScrollView().Key("task-duplicate-inputs").Style(s.MaxHeight(maxScroll), s.Width(s.Fill)).Children(func() {
							ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
								if body := strings.TrimSpace(d.original); body != "" {
									ui.Column().Style(s.Gap(Space4), s.Width(s.Fill), s.Padding(Space8), s.Radius(RadiusControl), s.Background(a.pal.Elevated)).Children(func() {
										ui.Text(S("tasks.duplicate.originalDescription")).Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(a.pal.Text3))
										ui.Text(body).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(4))
									})
								}
								if !isMerge {
									if strings.TrimSpace(d.original) == "" {
										ui.Text(S("tasks.duplicate.emptyDescription")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
									}
									return
								}
								if len(d.inputs) == 0 {
									ui.Text(S("tasks.duplicate.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
									return
								}
								for i, in := range d.inputs {
									i, in := i, in
									kindLabel := S("tasks.ev.comment")
									switch in.Kind {
									case "task.steer":
										kindLabel = S("tasks.ev.steer")
									case "task.agent.reply":
										kindLabel = S("tasks.duplicate.replyKind")
									}
									label := fmt.Sprintf(S("tasks.duplicate.inputLabel"), i+1) + " · " + kindLabel
									if !in.TS.IsZero() {
										label += " · " + in.TS.Local().Format("01-02 15:04")
									}
									on := d.selected[in.Seq]
									fill := a.pal.Elevated
									rim := s.Transparent
									if on {
										fill = a.pal.Selected
										rim = a.pal.Accent.Alpha(.55)
									}
									card := ui.Box().Key(fmt.Sprintf("task-dup-input-%d", in.Seq)).
										Role(ui.RoleCheckBox).Label(label).Checked(on).Focusable().FocusRing(true).Disabled(d.busy).
										Style(s.Width(s.Fill), s.Padding(Space8), s.Radius(RadiusControl),
											s.Background(fill), s.BorderWidth(1), s.BorderColor(rim),
											s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()))
									toggle := func() {
										if d.busy {
											return
										}
										if on {
											delete(d.selected, in.Seq)
										} else {
											d.selected[in.Seq] = true
										}
										a.refresh()
									}
									card.OnClick(toggle)
									card.OnKey(func(k ui.KeyEvent) bool {
										if k.Key == ui.KeySpace || k.Key == ui.KeyEnter {
											toggle()
											return true
										}
										return false
									})
									card.Children(func() {
										ui.Row().Style(s.Gap(Space8), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
											ui.Box().Style(s.Padding(Space4), s.NoShrink(true)).Children(func() {
												a.taskBulkCheckVisual(on, false)
											})
											ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
												ui.Text(label).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
												textColor := a.pal.Text2
												if on {
													textColor = a.pal.Text
												}
												ui.Text(in.Text).Style(s.FontSize(12), s.TextColor(textColor), s.MaxLines(8))
											})
										})
									})
								}
							})
						})
						if d.err != "" {
							ui.Text(d.err).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
						}
						ui.Row().Style(s.Gap(Space8), s.Wrap(true), s.Justify(s.End), s.Width(s.Fill)).Children(func() {
							cancel := a.button(S("tasks.cancel")).Disabled(d.busy)
							cancel.OnClick(func() { a.closeTaskDuplicate() })
							label := S("tasks.duplicate.confirm")
							if d.busy {
								label = S("tasks.duplicate.creating")
							}
							confirm := a.primaryButton(label).Disabled(d.busy)
							confirm.OnClick(func() { a.confirmTaskDuplicate() })
						})
					})
				})
			})
			close := func() { a.closeTaskDuplicate() }
			back.OverlayShortcut(0, ui.KeyEscape, close)
			panel.OnPressOutside(close)
		})
	})
}
