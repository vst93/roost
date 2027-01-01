package app

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/vst93/roost/internal/tasks"
)

// followActionFor is the message action a task's state takes: a line to the
// running bot guides it, a note on a queued task is recorded, a review message
// asks for changes, and a message to a settled task starts it again.
func followActionFor(st tasks.State) string {
	switch st {
	case tasks.StateRunning:
		return "steer"
	case tasks.StateQueued, tasks.StateIntegrating:
		return "comment"
	case tasks.StateReview:
		return "request_changes"
	}
	return "followup"
}

// taskComposerCopy is the placeholder and send label for a state's composer.
func (a *App) taskComposerCopy(action string) (placeholder, button string) {
	switch action {
	case "steer":
		return S("tasks.follow.steerPlaceholder"), S("tasks.composer.send")
	case "comment":
		return S("tasks.follow.commentPlaceholder"), S("tasks.follow.comment")
	case "request_changes":
		return S("tasks.follow.reviewPlaceholder"), S("tasks.action.requestChanges")
	}
	return S("tasks.follow.placeholder"), S("tasks.composer.send")
}

// taskDetailActions is the detail's next-step card: what the task is waiting
// on, in one sentence, with the buttons that answer it right there. A review
// waits on a person, a blocked run on a retry; both say so instead of leaving
// the state to be read off a pill.
func (a *App) taskDetailActions(t *tasksOverview) {
	d := t.detail
	if d == nil {
		return
	}
	title, hint := a.taskNextCopy(t, *d)
	ink, bg := a.taskNextTone(d.State)

	pad, gap, hintSize, hintLines := float32(Space12), float32(Space8), float32(12), 3
	if a.phone() {
		// Phone detail is dense: the next step stays a compact card pinned to
		// the content edges instead of a roomy desktop banner.
		pad, gap, hintSize, hintLines = Space8, Space4, 11, 2
	}
	card := ui.Column().Style(
		s.Width(s.Fill), s.Gap(gap), s.Padding(pad), s.Radius(RadiusCard),
		s.Background(bg),
	)
	card.Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			iconSize := float32(Space16)
			if a.phone() {
				iconSize = 14
			}
			ui.Icon(icon(a.taskNextIcon(d.State))).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(ink), s.NoShrink(true))
			ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(ink), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			if d.State == tasks.StateQueued || d.State == tasks.StateRunning || d.State == tasks.StateIntegrating {
				if n := a.taskRunningCount(t); n > 0 {
					ui.Text(fmt.Sprintf(S("tasks.next.runNumber"), n)).Style(s.FontSize(11), s.TextColor(ink), s.NoShrink(true))
				}
			}
		})
		if hint != "" {
			ui.Text(hint).Style(s.FontSize(hintSize), s.TextColor(a.pal.Text2), s.MaxLines(hintLines))
		}
		a.taskNextButtons(t, d)
	})
}

func (t *tasksOverview) queueExplanation() tasks.TaskExplain {
	if t.detail == nil || t.detail.State != tasks.StateQueued {
		return tasks.TaskExplain{}
	}
	if t.detailExplain.State == tasks.StateQueued || t.detailExplain.BlockedReason != "" {
		return t.detailExplain
	}
	return t.explain[t.detail.ID]
}

func (a *App) taskBlockingDeps(t *tasksOverview) {
	for _, id := range t.queueExplanation().DepsBlocking {
		label := t.depLabel(id)
		row := ui.ButtonBase().Label(label).Style(s.Width(s.Fill), s.Padding(Space8), s.Radius(RadiusControl), s.Hover(s.Background(a.pal.hoverWash())))
		row.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(Space8)).Children(func() {
				ui.Text(label).Style(s.FontSize(12), s.TextColor(a.pal.AccentText), s.Grow(1), s.MinWidth(0), s.MaxLines(2), s.Ellipsis("…"))
				ui.Icon(icon("chevron-right")).Style(s.Width(Space12), s.Height(Space12), s.TextColor(a.pal.Text2))
			})
		})
		row.OnClick(func() { a.openTaskDetail(id) })
	}
}

// taskNextCopy is the heading and the one-line explanation of a state.
func (a *App) taskNextCopy(t *tasksOverview, d tasks.Task) (string, string) {
	switch d.State {
	case tasks.StateBacklog:
		return S("tasks.next.backlog"), S("tasks.next.backlogHint")
	case tasks.StateQueued:
		hint := S("tasks.next.queuedHint")
		if ex := t.queueExplanation(); ex.BlockedReason != "" {
			ex.DepsBlocking = nil
			if text := t.taskQueueReasonText(ex); text != "" {
				hint = text
			}
		}
		return S("tasks.next.queued"), hint
	case tasks.StateRunning:
		return S("tasks.next.running"), S("tasks.next.runningHint")
	case tasks.StateIntegrating:
		return S("tasks.next.integrating"), S("tasks.next.integratingHint")
	case tasks.StateReview:
		hint := S("tasks.next.reviewHint")
		if last, ok := latestTaskRun(t); ok && strings.TrimSpace(last.Delivery.Note) == tasks.AutoAcceptFailedNoChangesNote {
			hint = last.Delivery.Note
		}
		return S("tasks.next.review"), hint
	case tasks.StateBlocked:
		hint := S("tasks.next.blockedHint")
		if last, ok := latestTaskRun(t); ok {
			if e := strings.TrimSpace(last.Error); e != "" {
				hint = e
			} else if note := strings.TrimSpace(last.Delivery.Note); note != "" && note != "not verified: no verify hook" {
				hint = note
			}
		}
		return S("tasks.next.blocked"), hint
	case tasks.StateDone:
		hint := S("tasks.next.doneHint")
		if len(t.runs) > 0 {
			last := t.runs[len(t.runs)-1]
			switch {
			case last.Delivery.Integration == "unmerged":
				hint = S("tasks.integration.unmerged")
			case last.Delivery.Integration == "merged" && !last.Delivery.Pushed:
				hint = S("tasks.delivery.notPushed")
			case last.Delivery.Integration == "merged":
				hint = S("tasks.integration.merged")
			}
		}
		return S("tasks.next.done"), hint
	case tasks.StateCanceled:
		return S("tasks.next.canceled"), S("tasks.next.canceledHint")
	}
	return "", ""
}

func (a *App) taskNextTone(st tasks.State) (ink, bg s.Color) {
	switch st {
	case tasks.StateReview, tasks.StateRunning, tasks.StateIntegrating:
		return a.pal.AccentText, a.pal.AccentText.Alpha(.09)
	case tasks.StateBlocked:
		return a.pal.Danger, a.pal.Danger.Alpha(.09)
	case tasks.StateDone:
		return a.pal.Done, a.pal.Done.Alpha(.09)
	case tasks.StateCanceled:
		return a.pal.Text3, a.pal.Elevated
	}
	return a.pal.Text2, a.pal.Elevated
}

func (a *App) taskNextIcon(st tasks.State) string {
	switch st {
	case tasks.StateBacklog:
		return "tasks"
	case tasks.StateQueued:
		return "queue"
	case tasks.StateRunning, tasks.StateIntegrating:
		return "agent"
	case tasks.StateReview:
		return "check"
	case tasks.StateBlocked:
		return "alert"
	case tasks.StateDone:
		return "check"
	}
	return "tasks"
}

// taskRunningCount is how many runs the task has had; the next-step card shows
// it while the task is in flight so the number on screen matches the Runs tab.
func (a *App) taskRunningCount(t *tasksOverview) int { return len(t.runs) }

// taskNextAction is one button in the next-step card. Its kind carries the
// flow guidance: primary is the recommended next step, danger stops or discards
// work instead of moving it forward, and neutral is available without being
// pushed. The order and colour follow what the task needs next, not a fixed
// state-to-button table.
type taskNextAction struct {
	key    string
	action string
	kind   taskActionKind
}

type taskActionKind int

const (
	taskActionNeutral taskActionKind = iota
	taskActionPrimary
	taskActionDanger
)

// taskNextActionPlan orders a task's actions by the workflow's next step. A
// finished or conflict-blocked task with delivery left recommends Merge/Push
// first, with Reopen/Retry after it; Review recommends accepting first; claims
// that stop or discard work (Stop, Cancel task) never take the primary style
// and sit at the end.
func (a *App) taskNextActionPlan(t *tasksOverview, d *tasks.Task) ([]taskNextAction, *taskNextAction) {
	state := taskNextAction{}
	switch d.State {
	case tasks.StateBacklog:
		state = taskNextAction{key: "tasks.action.start", action: "start", kind: taskActionPrimary}
	case tasks.StateQueued:
		state = taskNextAction{key: "tasks.next.cancel", action: "cancel", kind: taskActionDanger}
	case tasks.StateRunning, tasks.StateIntegrating:
		state = taskNextAction{key: "tasks.action.stop", action: "stop", kind: taskActionDanger}
	case tasks.StateReview:
		state = taskNextAction{key: "tasks.action.accept", action: "approve", kind: taskActionPrimary}
	case tasks.StateBlocked:
		state = taskNextAction{key: "tasks.action.retry", action: "retry", kind: taskActionPrimary}
	case tasks.StateDone, tasks.StateCanceled:
		state = taskNextAction{key: "tasks.action.reopen", action: "reopen", kind: taskActionPrimary}
	}
	var delivery []taskNextAction
	if len(t.runs) > 0 {
		last := t.runs[len(t.runs)-1]
		sp, known := a.taskSpaceByID(t, d.SpaceID)
		canMergeState := d.State == tasks.StateReview || d.State == tasks.StateDone ||
			(d.State == tasks.StateBlocked && last.Delivery.Integration == "conflict")
		if canMergeState && a.taskHasCandidate(t) && last.Workspace.Kind != "direct" &&
			last.Delivery.Integration != "merged" && last.Delivery.Integration != "not_applicable" {
			delivery = append(delivery, taskNextAction{key: "tasks.action.merge", action: "merge"})
		}
		if (d.State == tasks.StateReview || d.State == tasks.StateDone) &&
			last.Delivery.Integration == "merged" && !last.Delivery.Pushed && (!known || strings.TrimSpace(sp.Remote) != "") {
			delivery = append(delivery, taskNextAction{key: "tasks.action.push", action: "push"})
		}
	}
	if (d.State == tasks.StateDone || d.State == tasks.StateBlocked) && len(delivery) > 0 {
		delivery[0].kind = taskActionPrimary
		state.kind = taskActionNeutral
	}

	var ordered []taskNextAction
	for _, act := range delivery {
		if act.kind == taskActionPrimary {
			ordered = append(ordered, act)
		}
	}
	if state.action != "" && state.kind == taskActionPrimary {
		ordered = append(ordered, state)
	}
	var cancel *taskNextAction
	if state.action != "" && state.kind != taskActionPrimary {
		if state.action == "cancel" {
			cp := state
			cancel = &cp
		} else {
			ordered = append(ordered, state)
		}
	}
	for _, act := range delivery {
		if act.kind != taskActionPrimary {
			ordered = append(ordered, act)
		}
	}
	if (d.State == tasks.StateReview || d.State == tasks.StateBlocked) && cancel == nil {
		cancel = &taskNextAction{key: "tasks.next.cancel", action: "cancel", kind: taskActionDanger}
	}
	return ordered, cancel
}

// taskNextButtons lays out the buttons the state offers in workflow order: the
// recommended next step first and blue, the remaining follow-up and delivery
// actions after it, quiet session/log shortcuts, and destructive cancellation
// last in the danger ink.
func (a *App) taskNextButtons(t *tasksOverview, d *tasks.Task) {
	actions, cancel := a.taskNextActionPlan(t, d)
	var last *tasks.Run
	if len(t.runs) > 0 {
		last = &t.runs[len(t.runs)-1]
	}
	phone := a.phone()
	makeButton := func(spec taskNextAction) {
		label := S(spec.key)
		if spec.kind == taskActionPrimary && t.busy {
			label = S("tasks.action.busy")
		}
		var b ui.Element
		switch spec.kind {
		case taskActionPrimary:
			b = a.primaryButton(label)
		case taskActionDanger:
			b = a.dangerButton(label)
		default:
			b = a.button(label)
		}
		if phone {
			b = b.Style(s.FontSize(12))
		}
		b = b.Disabled(t.busy)
		action := spec.action
		b.OnClick(func() {
			if t.busy {
				return
			}
			a.taskAction(action)
		})
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
		for _, spec := range actions {
			makeButton(spec)
		}
		if d.State == tasks.StateBlocked && last != nil && last.ID != "" && t.detailTab != "runs" {
			if phone {
				lb := a.button(S("tasks.run.log")).Disabled(t.busy).Style(s.FontSize(12))
				lb.OnClick(func() {
					t.expandedRun = last.ID
					a.selectDetailTab("runs")
				})
			} else {
				wordedIconButton("terminal", S("tasks.run.log"), 12).Style(s.MinHeight(a.actionSize())).OnClick(func() {
					t.expandedRun = last.ID
					a.selectDetailTab("runs")
				})
			}
		}
		if last != nil && last.Workspace.WorkspaceID != "" {
			if phone {
				// Phone actions all share the worded button form: session and log
				// shortcuts are complex enough that a bare chat/terminal glyph on
				// a phone left people guessing, and icon keys looked out of place
				// beside the worded primary and cancel actions.
				ob := a.button(S("tasks.action.openSession")).Disabled(t.busy).Style(s.FontSize(12))
				ob.OnClick(func() {
					if t.busy {
						return
					}
					a.openTaskSession(t)
				})
			} else {
				ob := wordedIconButton("chat", S("tasks.action.openSession"), 12).Style(s.MinHeight(a.actionSize())).Disabled(t.busy)
				ob.OnClick(func() {
					if t.busy {
						return
					}
					a.openTaskSession(t)
				})
			}
		}
		if last != nil && last.Workspace.WorkspaceID != "" &&
			last.State != tasks.RunRunning && last.State != tasks.RunStarting && last.State != tasks.RunQueued {
			if _, ok := a.taskWorkspaceSession(last.Workspace.WorkspaceID); ok {
				if phone {
					cb := a.button(S("tasks.action.closeSession")).Disabled(t.busy).Style(s.FontSize(12))
					cb.OnClick(func() {
						if t.busy {
							return
						}
						a.taskCloseConversation(t)
					})
				} else {
					cb := a.button(S("tasks.action.closeSession")).Disabled(t.busy)
					cb.OnClick(func() {
						if t.busy {
							return
						}
						a.taskCloseConversation(t)
					})
				}
			}
		}
		if cancel != nil {
			makeButton(*cancel)
		}
	})
}

// taskHasCandidate reports whether the last run left something to merge or
// push: a recorded task commit or a saved task branch. A cleaned worktree does
// not erase the candidate, because the branch commit is still mergeable.
func (a *App) taskHasCandidate(t *tasksOverview) bool {
	if len(t.runs) == 0 {
		return false
	}
	last := t.runs[len(t.runs)-1]
	return last.Delivery.CandidateSHA != "" || last.Delivery.SourceSHA != "" ||
		(last.Workspace.Branch != "" && last.Workspace.Kind != "direct")
}

// taskChangesTabDisabled reports whether the Changes tab has nothing to show:
// its file list is loaded and empty, or the task is done/canceled and the list
// has not arrived yet. Done and canceled tasks have already pushed, merged or
// discarded their git records, so switching to Changes would only show an
// empty pane.
func taskChangesTabDisabled(t *tasksOverview) bool {
	if t == nil {
		return false
	}
	if t.changes != nil {
		return len(t.changes.Files) == 0
	}
	d := t.detail
	return d != nil && (d.State == tasks.StateDone || d.State == tasks.StateCanceled)
}

// taskFollowUpKey names the states that change the follow-up composer's own
// controls or shape. Task data refreshes (runs, events, revisions) stay out of
// it: remaking the editor under a poll drops the platform's text client and
// the input method's composition, which is what broke voice input on macOS.
func (a *App) taskFollowUpKey(t *tasksOverview) string {
	if t == nil || t.detail == nil {
		return ""
	}
	return fmt.Sprintf("%s|%s|%t|%s|%t", t.detail.ID, followActionFor(t.detail.State), t.followUpBusy, t.followUpErr, a.composerEnterSends())
}

// taskDetailFollowUpView keeps the composer mounted while only the task's
// data changes, and remakes it when its own state (action, busy, error, key
// preference) or task changes.
func (a *App) taskDetailFollowUpView(t *tasksOverview) {
	ui.DynamicOn(func() string {
		a.rev.Get()
		return a.taskFollowUpKey(t)
	}, func(key string) {
		if key == "" {
			return
		}
		a.taskDetailFollowUp(t)
	})
}

// taskDetailFollowUp is the dialog at the bottom of the detail: the same kind
// of message editor as the conversation composer, with a placeholder and send
// label that say what sending does in the task's state (guide a running bot,
// ask for changes on review, start a settled task again). It is a bounded
// multiline TextArea: plain Enter adds a line and the composer's submit chord
// sends, as it does in the conversation. A single-line TextInput here breaks
// composition and voice input on macOS (WeChat's voice input commits with
// Return/newlines, and its plain Enter submitted early or read a stale draft).
// It must stay mounted across background task refreshes like the conversation
// composer; see taskFollowUpKey.
func (a *App) taskDetailFollowUp(t *tasksOverview) {
	if t.detail == nil {
		return
	}
	if t.followUpSig == nil {
		t.followUpSig = ui.NewSignal(t.followUp)
	}
	sig := t.followUpSig
	ui.Watch(func() string { return sig.Get() }, func(v, _ string) { t.followUp = v })
	action := followActionFor(t.detail.State)
	placeholder, button := a.taskComposerCopy(action)
	if t.followUpBusy {
		button = S("tasks.follow.sending")
	}
	enterSends := a.composerEnterSends()
	returnKey := ui.ReturnDefault
	if enterSends {
		returnKey = ui.ReturnSend
	}
	keys := fmt.Sprintf(S("composer.newlineKey"), composerModifierLabel())
	if enterSends {
		keys = fmt.Sprintf(S("composer.sendKey"), composerModifierLabel())
	}
	_, winH := windowSize()
	box := ui.Column().Style(
		s.Width(s.Fill), s.Gap(Space4), s.Padding(Space8), s.Radius(RadiusPanel),
	).Material(a.pal.barSurface())
	box.Children(func() {
		input := func() {
			in := a.textArea(sig)
			in.Placeholder(placeholder)
			in.Label(S("tasks.composer.label")).Description(keys)
			in.Lines(1, 8).ReturnKey(returnKey)
			in.Element = in.Element.Style(
				s.Grow(1), s.MinWidth(0), s.MinHeight(TouchTarget),
				s.MaxHeight(composerEditorMaxHeight(winH)), s.Padding(Space8, Space4),
				s.FixedLineHeight(21), s.FontSize(FontInput), s.Radius(RadiusControl),
				s.BorderWidth(0), s.BorderColor(s.Transparent), s.Background(s.Transparent),
			)
			in.OnTextKey(func(key ui.TextKey) bool {
				if a.composerSubmitChord(key.Key, key.Mods) {
					if t.followUpBusy {
						return true
					}
					// Take the native editor's text before the next binding
					// pass: voice input commits and presses Return in one go,
					// so the watched field can still hold the previous draft.
					text := key.Text()
					if text != sig.Peek() {
						sig.Set(text)
					}
					t.followUp = text
					a.sendTaskFollowUp()
					return true
				}
				if enterSends && key.Key == ui.KeyEnter && (key.Mods == ui.Ctrl || key.Mods == ui.Cmd) {
					start, end := in.TextSelection()
					in.ReplaceText(start, end, "\n")
					return true
				}
				return a.handleShortcutKey(key.Mods, key.Key)
			})
		}
		sendBtn := func() ui.Element {
			var send ui.Element
			if action == "steer" || action == "followup" {
				send = bareIconSquare("send", button, a.actionSize()).Style(s.TextColor(a.pal.OnAccent))
				withGlassMaterial(send, a.pal.primaryGlass(), a.pal.primaryGlassHover(), a.pal.primaryGlassPressed())
			} else {
				send = a.primaryButton(button)
			}
			send.Disabled(t.followUpBusy)
			send.OnClick(func() {
				if t.followUpBusy {
					return
				}
				a.sendTaskFollowUp()
			})
			return send
		}
		// Keep a single input mounted while the drawer is resized.
		stacked := func() bool {
			return action == "request_changes" && (a.phone() || (a.tasksDrawerSig != nil && a.tasksDrawerWidthNow() < 440))
		}
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill), s.Wrap(true), s.Justify(s.End)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Basis(0), s.When(stacked, s.Basis(s.Fill))).Children(input)
			sendBtn().Style(s.NoShrink(true))
		})
		if t.followUpErr != "" && !t.followUpErrToast {
			// A state-backed message that was not raised through the toast
			// path (tests or a restored error) still floats as a bubble
			// instead of becoming a row that moves the composer.
			ui.Box().Style(
				s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(Space16), s.ZIndex(30), s.Align(s.Center),
			).IgnoreInput(true).Children(func() {
				a.toastPillWith(t.followUpErr, true, func(ink s.Color) {
					a.toastDismissButton(func() {
						t.followUpErr = ""
						t.followUpErrToast = false
						a.refresh()
					}, ink)
				})
			})
		}
	})
}

// taskDetailEvents is the Activity tab: the task's story as a timeline rather
// than raw event payloads.
func (a *App) taskDetailEvents(t *tasksOverview) {
	if len(t.events) == 0 {
		ui.Text(S("tasks.events.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	}
	ui.Row().Style(s.Gap(Space4), s.Width(s.Fill), s.Wrap(true)).Children(func() {
		for _, filter := range []string{"all", "messages", "issues"} {
			active := t.eventFilter == filter || filter == "all" && t.eventFilter == ""
			a.tasksChip(S("tasks.events."+filter), active, func() {
				t.eventFilter = filter
				t.earlierEvents = 0
				t.copyEvent = 0
				t.copyText = ""
				a.refresh()
			})
		}
	})
	const batch = 20
	var visible []tasks.Event
	for i := len(t.events) - 1; i >= 0; i-- {
		ev := t.events[i]
		if ev.Kind == "task.steer.delivered" || ev.Kind == "task.comment.delivered" {
			continue
		}
		if t.eventFilter == "messages" && !taskMessage(ev.Kind) || t.eventFilter == "issues" && !taskIssue(ev) {
			continue
		}
		if len(visible) == batch+t.earlierEvents {
			a.button(S("tasks.events.earlier")).OnClick(func() {
				t.earlierEvents += batch
				a.refresh()
			})
			break
		}
		visible = append(visible, ev)
	}
	if len(visible) == 0 {
		ui.Text(S("tasks.events.noMatch")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
	}
	for i := len(visible) - 1; i >= 0; i-- {
		a.taskTimelineRow(t, visible[i], false)
	}
}

func taskMessage(kind string) bool {
	return kind == "task.agent.reply" || kind == "task.comment" || kind == "task.steer"
}

func taskIssue(ev tasks.Event) bool {
	switch ev.Kind {
	case "run.timeout", "run.interrupted", "run.agent_error", "cleanup.failed", "task.retry":
		return true
	case "task.merge":
		return payloadField(ev.Payload, "ok") == "false"
	case "run.state", "task.state":
		to := payloadField(ev.Payload, "to")
		return to == "blocked" || to == "failed"
	}
	return false
}

// taskEventLook is the label and colour a timeline entry carries.
func (a *App) taskEventLook(ev tasks.Event) (string, s.Color) {
	kind := ev.Kind
	switch kind {
	case "task.reordered":
		return S("tasks.ev.reordered"), a.pal.Text2
	case "task.agent.reply":
		return S("tasks.event.agentReply"), a.pal.AccentText
	case "task.created":
		return S("tasks.ev.created"), a.pal.Text2
	case "task.state":
		return S("tasks.ev.state"), a.pal.Text2
	case "run.state":
		return S("tasks.ev.run"), a.pal.Text2
	case "task.comment":
		return S("tasks.ev.comment"), a.pal.Working
	case "task.steer":
		return S("tasks.ev.steer"), a.pal.Working
	case "task.steer.delivered", "task.comment.delivered":
		return S("tasks.ev.delivered"), a.pal.Text3
	case "task.retry":
		return S("tasks.ev.retryLabel"), a.pal.Working
	case "task.accepted":
		return S("tasks.ev.accepted"), a.pal.Done
	case "task.merge":
		if payloadField(ev.Payload, "ok") == "false" {
			return S("tasks.ev.mergeFailed"), a.pal.Danger
		}
		return S("tasks.ev.merge"), a.pal.Done
	case "task.pushed":
		return S("tasks.ev.push"), a.pal.Done
	case "task.branch_pushed":
		return S("tasks.ev.branchPush"), a.pal.Done
	case "run.timeout":
		return S("tasks.ev.timeoutLabel"), a.pal.Danger
	case "run.interrupted":
		return S("tasks.ev.interrupted"), a.pal.Danger
	case "run.agent_error":
		return S("tasks.ev.agentError"), a.pal.Danger
	case "task.stopped", "run.stopped":
		return S("tasks.ev.stopped"), a.pal.Working
	case "task.recovered", "run.recovered":
		return S("tasks.ev.recovered"), a.pal.Working
	case "cleanup.done", "cleanup.skipped", "cleanup.failed":
		return S("tasks.ev.cleanup"), a.pal.Text3
	}
	return kind, a.pal.Text3
}

// taskEventTime prints an event's time as the reader's clock reads it, with
// the date when it is not today.
func taskEventTime(when time.Time) string {
	if when.IsZero() {
		return ""
	}
	local := when.Local()
	now := time.Now()
	if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
		return local.Format("15:04")
	}
	return local.Format("01-02 15:04")
}

// payloadField reads a string/number field out of an event's payload.
func payloadField(payload any, key string) string {
	m, ok := payload.(map[string]any)
	if !ok {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%g", t)
	case int:
		return strconv.Itoa(t)
	case int32:
		return strconv.FormatInt(int64(t), 10)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint:
		return strconv.FormatUint(uint64(t), 10)
	case uint32:
		return strconv.FormatUint(uint64(t), 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case bool:
		if t {
			return "true"
		}
		return "false"
	}
	return ""
}

// taskEventBody is the readable sentence under a timeline entry's label.
func (a *App) taskEventBody(t *tasksOverview, ev tasks.Event) string {
	switch ev.Kind {
	case "task.reordered":
		return ""
	case "task.agent.reply":
		return taskEventReplyText(ev)
	case "task.state":
		from, to := payloadField(ev.Payload, "from"), payloadField(ev.Payload, "to")
		if from != "" && to != "" {
			return S("tasks.state."+from) + " → " + S("tasks.state."+to)
		}
	case "run.state":
		from, to := payloadField(ev.Payload, "from"), payloadField(ev.Payload, "to")
		line := ""
		if from != "" && to != "" {
			line = a.taskRunStateLabel(from) + " → " + a.taskRunStateLabel(to)
		} else if to != "" {
			line = a.taskRunStateLabel(to)
		}
		if phase := payloadField(ev.Payload, "phase"); phase != "" {
			line += " (" + phase + ")"
		}
		return line
	case "task.created":
		return a.taskCreatedText(t, ev)
	case "task.comment":
		return payloadField(ev.Payload, "text")
	case "task.steer":
		body := payloadField(ev.Payload, "text")
		if status := a.taskSteerStatus(t, ev); status != "" {
			body += " · " + status
		}
		return body
	case "task.retry":
		reason := payloadField(ev.Payload, "reason")
		attempt := payloadField(ev.Payload, "attempt")
		if attempt != "" && attempt != "0" {
			return fmt.Sprintf(S("tasks.ev.retry"), atoiSafe(attempt), reason)
		}
		return reason
	case "run.timeout":
		if sec := payloadField(ev.Payload, "seconds"); sec != "" {
			return fmt.Sprintf(S("tasks.ev.timeout"), atoiSafe(sec))
		}
	case "run.agent_error":
		return payloadField(ev.Payload, "error")
	case "task.stopped", "run.stopped", "task.recovered", "run.recovered":
		if reason := payloadField(ev.Payload, "reason"); reason != "" {
			return reason
		}
	case "task.merge":
		if payloadField(ev.Payload, "ok") == "false" {
			return payloadField(ev.Payload, "error")
		}
		if sha := payloadField(ev.Payload, "sha"); sha != "" {
			return shortSHA(sha)
		}
	case "task.pushed", "task.branch_pushed":
		if sha := payloadField(ev.Payload, "sha"); sha != "" {
			return shortSHA(sha)
		}
	case "cleanup.done", "cleanup.skipped", "cleanup.failed", "task.accepted":
		if note := payloadField(ev.Payload, "note"); note != "" {
			return note
		}
	}
	// Unknown kinds keep their payload readable as key: value pairs rather
	// than raw JSON.
	if m, ok := ev.Payload.(map[string]any); ok && len(m) > 0 {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			if v := payloadField(m, k); v != "" {
				parts = append(parts, k+": "+v)
			}
		}
		return clipRunes(strings.Join(parts, " · "), 160)
	}
	return ""
}

// taskCreatedText is the task's description in the timeline: the whole body,
// which is the only place the detail view reads it back. An edited task's body
// changes after the created event was recorded, so the open task's current
// body wins over the original payload; a cleared body on a revised task drops
// the old description instead of showing stale text. Events recorded before
// the payload carried a body keep using the open task too, and a task filed
// without one keeps the title it was given.
func (a *App) taskCreatedText(t *tasksOverview, ev tasks.Event) string {
	if t.detail != nil && t.detail.ID == ev.TaskID {
		if body := strings.TrimSpace(t.detail.Body); body != "" {
			return body
		}
		if t.detail.Revision > 1 {
			return payloadField(ev.Payload, "title")
		}
	}
	if body := strings.TrimSpace(payloadField(ev.Payload, "body")); body != "" {
		return body
	}
	return payloadField(ev.Payload, "title")
}

func (a *App) taskSteerStatus(t *tasksOverview, ev tasks.Event) string {
	if ev.RunID != "" {
		wantSeq := strconv.FormatInt(ev.Seq, 10)
		for _, receipt := range t.events {
			if receipt.Kind == "task.steer.delivered" && receipt.RunID == ev.RunID &&
				payloadField(receipt.Payload, "steer_seq") == wantSeq {
				return S("tasks.ev.steerDelivered")
			}
		}
	}

	for _, run := range t.runs {
		if run.ID != ev.RunID || ev.RunID == "" {
			continue
		}
		if run.State == tasks.RunQueued || run.State == tasks.RunStarting || run.State == tasks.RunRunning {
			return S("tasks.ev.steerPending")
		}
		return S("tasks.ev.steerMissed")
	}
	if t.detail != nil && (t.detail.State == tasks.StateQueued || t.detail.State == tasks.StateRunning || t.detail.State == tasks.StateIntegrating) {
		return S("tasks.ev.steerPending")
	}
	return S("tasks.ev.steerMissed")
}

func atoiSafe(v string) int {
	n := 0
	for _, r := range v {
		if r < '0' || r > '9' {
			return n
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// taskTimelineMarkdown renders a timeline message as Markdown at the preview
// scale: bot replies use the reply behavior, while anything a person wrote
// keeps their line breaks.
func (a *App) taskTimelineMarkdown(kind, body string) {
	opts := &a.timelineUserMarkdown
	if kind == "task.agent.reply" {
		opts = &a.timelineReplyMarkdown
	}
	if a.phone() {
		opts = &a.timelinePhoneUserMarkdown
		if kind == "task.agent.reply" {
			opts = &a.timelinePhoneReplyMarkdown
		}
	}
	markdown.View(body, opts)
}

// taskTimelineLongPress shows the copy button for a timeline text block on a
// phone, where selecting a whole block with a finger is awkward.
func (a *App) taskTimelineLongPress(t *tasksOverview, seq int64, text string) {
	if !a.phone() || t.copyEvent == seq && t.copyText == text {
		return
	}
	t.copyEvent, t.copyText = seq, text
	a.impactHaptic()
	a.refresh()
}

// taskTimelineCopyButton copies the whole text of the long-pressed timeline
// block, including any part folded away in the preview.
func (a *App) taskTimelineCopyButton(t *tasksOverview) {
	b := ui.ButtonBase().Style(
		s.Height(Space32), s.Padding(0, Space12), s.Radius(RadiusPill),
		s.Background(a.pal.Panel), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
		s.Pressed(s.Scale(.95)), ui.Animate(colourTransition()),
	).Label(S("action.copyText")).Tooltip(S("action.copyText")).KeepFocus()
	b.Children(func() {
		ui.Row().Style(s.Gap(Space4), s.Align(s.Center)).Children(func() {
			ui.Icon(icon("copy")).Style(s.Width(Space12), s.Height(Space12), s.TextColor(a.pal.Text2))
			ui.Text(S("action.copyText")).Style(s.FontSize(FontLabel), s.FontWeight(s.Medium), s.TextColor(a.pal.Text))
		})
	})
	b.OnClick(func() {
		a.tapHaptic()
		text := t.copyText
		t.copyEvent, t.copyText = 0, ""
		a.copyText(text)
		a.refresh()
	})
}

// taskTimelineRunChip is the run an event belongs to, as a quiet pill in the
// entry's header.
func (a *App) taskTimelineRunChip(seq int, onClick func()) {
	label := fmt.Sprintf(S("tasks.runNumber"), seq)
	b := ui.ButtonBase().Label(label).Style(
		s.Padding(0, Space8), s.Height(18), s.Radius(RadiusPill), s.Background(a.pal.Elevated),
		s.Hover(s.Background(a.pal.hoverWash())), s.Pressed(s.Background(a.pal.pressWash())),
		ui.Animate(colourTransition()),
	).FocusRing(true)
	b.Children(func() {
		ui.Text(label).Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(a.pal.Text2), s.SingleLine(true))
	})
	b.OnClick(onClick)
}

// taskTimelineToggle is the compact Show more / Collapse control under a
// folded entry.
func (a *App) taskTimelineToggle(t *tasksOverview, ev tasks.Event, expanded bool) {
	key, glyph := "event.expand", "expand"
	if expanded {
		key, glyph = "queue.collapse", "fold"
	}
	ink := a.pal.AccentText
	label := S(key)
	b := ui.ButtonBase().Label(label).Style(
		s.Padding(Space4, Space8), s.Radius(RadiusPill), s.AlignSelf(s.Start),
		s.Hover(s.Background(a.pal.hoverWash())), s.Pressed(s.Background(a.pal.pressWash())),
		ui.Animate(colourTransition()),
	).FocusRing(true)
	b.Children(func() {
		ui.Row().Style(s.Gap(Space4), s.Align(s.Center)).Children(func() {
			ui.Icon(icon(glyph)).Style(s.Width(Space12), s.Height(Space12), s.TextColor(ink))
			ui.Text(label).Style(s.FontSize(FontLabel), s.FontWeight(s.Medium), s.TextColor(ink), s.SingleLine(true))
		})
	})
	b.OnClick(func() {
		t.expandedEvent = ev.Seq
		t.copyEvent = 0
		t.copyText = ""
		if expanded {
			t.expandedEvent = 0
		}
		a.refresh()
	})
}

// taskTimelineRow draws one entry: a dot on a rail, the event's name and time,
// and its sentence. A bot reply or a person's note reads as a bubble, because
// it is a message rather than a state change.
func (a *App) taskTimelineRow(t *tasksOverview, ev tasks.Event, inRun bool) {
	label, ink := a.taskEventLook(ev)
	body := strings.TrimSpace(a.taskEventBody(t, ev))
	isMessage := taskMessage(ev.Kind) || ev.Kind == "task.created"
	isIssue := taskIssue(ev)
	labelWeight := s.Medium
	if isMessage || isIssue {
		labelWeight = s.Semibold
	}
	var textWidth float32
	if body != "" {
		textWidth = a.taskTimelineTextWidth(inRun)
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
		rail := ui.Box().Style(s.Width(14), s.NoShrink(true), s.Height(s.Fill), s.MinHeight(22))
		rail.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if r.H <= 0 {
				return
			}
			cy := r.Y + 8
			switch {
			case isMessage:
				// Messages get a soft halo: they are the entries worth finding
				// while scanning the rail.
				p.Fill(ui.Rect{X: r.X + 1, Y: cy - 5, W: 10, H: 10}, ink.Alpha(.18), 5)
				p.Fill(ui.Rect{X: r.X + 3, Y: cy - 3, W: 6, H: 6}, ink, 3)
			case isIssue:
				p.Fill(ui.Rect{X: r.X + 2, Y: cy - 4, W: 8, H: 8}, ink, 4)
			default:
				p.Fill(ui.Rect{X: r.X + 4, Y: cy - 2, W: 4, H: 4}, ink.Alpha(.9), 2)
			}
			if r.H > 20 {
				p.Fill(ui.Rect{X: r.X + 6, Y: cy + 8, W: 1, H: r.H - 18}, a.pal.Hairline.Alpha(.72), 0)
			}
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text(label).Style(s.FontSize(FontLabel), s.FontWeight(labelWeight), s.TextColor(ink), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				if !inRun && ev.RunID != "" {
					for _, run := range t.runs {
						if run.ID == ev.RunID {
							a.taskTimelineRunChip(run.Seq, func() {
								t.expandedRun = run.ID
								a.selectDetailTab("runs")
							})
							break
						}
					}
				}
				ui.Text(taskEventTime(ev.TS)).Style(s.FontSize(10), s.TextColor(a.pal.Text3), s.NoShrink(true))
			})
			if body == "" {
				return
			}
			expanded := t.expandedEvent == ev.Seq
			// The created entry carries the task's description, and a long message
			// reads the same way: a bubble that folds by height into a preview.
			// Messages render as Markdown; a person's own messages take the
			// accent-tinted bubble so they stand apart from the bot's replies.
			if isMessage {
				bg := a.pal.tasksCardFill()
				if ev.Kind == "task.comment" || ev.Kind == "task.steer" {
					bg = a.pal.Bubble.Alpha(.88)
				}
				preview, folded := a.taskTimelinePreview(ev.Kind, body, textWidth, true)
				shown := body
				if folded && !expanded {
					shown = preview
				}
				block := ui.Column().Style(
					s.Width(s.Fill), s.Gap(Space4), s.Padding(Space8, Space12), s.Radius(RadiusControl), s.Background(bg),
				).Children(func() {
					a.taskTimelineMarkdown(ev.Kind, shown)
					if folded {
						a.taskTimelineToggle(t, ev, expanded)
					}
				})
				if a.phone() {
					block = block.Unselectable().OnLongPress(func() { a.taskTimelineLongPress(t, ev.Seq, body) })
				}
				return
			}
			preview, folded := a.taskTimelinePreview(ev.Kind, body, textWidth, false)
			shown := body
			if folded && !expanded {
				shown = preview
			}
			bodyInk, bodyWeight := a.pal.Text2, s.Regular
			if isIssue {
				bodyInk, bodyWeight = ink, s.Medium
			}
			block := ui.Column().Style(s.Width(s.Fill), s.Gap(Space4)).Children(func() {
				ui.Text(shown).Style(s.FontSize(12), s.FontWeight(bodyWeight), s.TextColor(bodyInk), s.LineHeight(1.45))
				if folded {
					a.taskTimelineToggle(t, ev, expanded)
				}
			})
			if a.phone() {
				block = block.Unselectable().OnLongPress(func() { a.taskTimelineLongPress(t, ev.Seq, body) })
			}
		})
	})
}

// tasksWindowDismissStrips covers the page behind the floating tasks window
// with four strips that take clicks; a click outside the panel closes the
// window. The panel keeps its own clicks: only the strips are clickable.
func (a *App) tasksWindowDismissStrips(w, h, pw, ph float32) {
	x0, y0 := (w-pw)/2, (h-ph)/2
	x1, y1 := x0+pw, y0+ph
	add := func(rect ui.Rect) {
		if rect.W <= 0 || rect.H <= 0 {
			return
		}
		ui.Box().Style(
			s.Position(s.Absolute), s.Left(rect.X), s.Top(rect.Y),
			s.Width(rect.W), s.Height(rect.H), s.ZIndex(21),
		).OnClick(func() { a.closeTasks() })
	}
	add(ui.Rect{X: 0, Y: 0, W: x0, H: h})
	add(ui.Rect{X: x1, Y: 0, W: w - x1, H: h})
	add(ui.Rect{X: x0, Y: 0, W: pw, H: y0})
	add(ui.Rect{X: x0, Y: y1, W: pw, H: h - y1})
}

// taskRunStateLabel is a run state as the reader knows it.
func (a *App) taskRunStateLabel(st string) string {
	if st == "" {
		return ""
	}
	return S("tasks.runstate." + st)
}
