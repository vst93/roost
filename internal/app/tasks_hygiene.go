package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// hygieneBranchCount counts unmerged branches across the loaded report, for
// the view's sidebar badge. Zero while the report has not been read.
func hygieneBranchCount(t *tasksOverview) int {
	if t == nil || t.hygiene == nil {
		return 0
	}
	n := 0
	for _, sp := range t.hygiene.Spaces {
		n += len(sp.Branches)
	}
	return n
}

// hygieneSpaceCounts totals branches and worktrees, with the main checkouts
// of each space left out of the worktree count.
func hygieneSpaceCounts(sp tasks.HygieneSpace) (branches, worktrees int) {
	branches = len(sp.Branches)
	for _, wt := range sp.Worktrees {
		if !wt.Main {
			worktrees++
		}
	}
	return
}

// tasksHygieneKey covers everything the hygiene view draws: the report, any
// in-flight merge outcome, and the phone sheet. It deliberately does not
// include tasksSignature, so unrelated refreshes do not rebuild the page.
func (a *App) tasksHygieneKey(t *tasksOverview) string {
	if t == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%t|%t|%s|", t.open, t.hygieneLoading, t.hygieneErr)
	if t.hygiene != nil {
		for _, sp := range t.hygiene.Spaces {
			fmt.Fprintf(&b, "s:%s:%s:%t:%s|", sp.SpaceID, sp.Name, sp.Archived, sp.Error)
			for _, br := range sp.Branches {
				fmt.Fprintf(&b, "b:%s:%s:%s:%d:%t:%s:%s;", br.Name, br.SHA, br.TaskID, br.Ahead, br.RoostOwned, br.Worktree, br.TaskState)
			}
			for _, wt := range sp.Worktrees {
				fmt.Fprintf(&b, "w:%s:%s:%t:%t:%t:%t:%d:%s;", wt.Path, wt.Branch, wt.Main, wt.Dirty, wt.Missing, wt.Locked, wt.Changes, wt.TaskID)
			}
		}
	}
	fmt.Fprintf(&b, "r:")
	for k, res := range t.hygieneResults {
		fmt.Fprintf(&b, "%s:%t:%t:%s:%s;", k, res.Merged, res.Conflict, res.Note, res.MergeSHA)
	}
	fmt.Fprintf(&b, "|busy:%t|err:%s", t.busy, t.actionErr)
	return b.String()
}

// refreshHygiene starts a background hygiene read without touching the task
// list, for the sheet's refresh action.
func (a *App) refreshHygiene() {
	t := a.tasks
	if t == nil {
		return
	}
	a.refreshTasks()
}

// runHygieneMerge merges one branch into its space target. A conflict is a
// normal outcome stored on the branch row so the person can hand it to the
// bot; other failures surface as a toast.
func (a *App) runHygieneMerge(spaceID, branch string) {
	t := a.tasks
	if t == nil || t.busy {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		a.toastErr(S("tasks.noEnv"))
		return
	}
	key := spaceID + "|" + branch
	t.busy = true
	t.actionErr = ""
	clearHygieneResult(t, key)
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, taskDeliveryCallTimeout)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		res, err := cl.MergeHygieneBranch(ctx, spaceID, branch)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.busy = false
			if err != nil {
				cur.actionErr = err.Error()
				a.toastErr(err.Error())
				a.bump()
				return
			}
			if cur.hygieneResults == nil {
				cur.hygieneResults = map[string]tasks.HygieneMergeResult{}
			}
			cur.hygieneResults[key] = res
			switch {
			case res.Conflict:
				a.toast(S("tasks.hygiene.conflictToast"))
			case res.Merged:
				a.toast(S("tasks.hygiene.mergedToast"))
			}
			if cur.hasActiveWork() {
				a.armTasksPoll()
			}
			a.refreshTasks()
		})
	}()
}

// resolveHygieneConflict hands a conflicted branch to a bot. The linked task
// keeps its ID; a loose branch gets a fresh task in the same space that
// adopts the branch head, so the usual conflict-resolution flow applies.
func (a *App) resolveHygieneConflict(spaceID, branch, taskID, note string) {
	t := a.tasks
	if t == nil || t.busy {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		a.toastErr(S("tasks.noEnv"))
		return
	}
	key := spaceID + "|" + branch
	t.busy = true
	t.actionErr = ""
	clearHygieneResult(t, key)
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, taskCallTimeout)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		task, err := cl.ResolveHygieneConflict(ctx, spaceID, branch, taskID, note)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.busy = false
			if err != nil {
				cur.actionErr = err.Error()
				a.toastErr(err.Error())
				a.bump()
				return
			}
			a.toast(S("tasks.hygiene.resolveQueued"))
			a.openHygieneTask(cur, task, spaceID)
		})
	}()
}

// openHygieneTask navigates from the hygiene view to a task detail. A newly
// created task may belong to another space, so its space is selected first.
func (a *App) openHygieneTask(t *tasksOverview, task tasks.Task, spaceID string) {
	if t == nil {
		return
	}
	if task.SpaceID != "" && task.SpaceID != t.space {
		t.space = task.SpaceID
		t.list = nil
		t.loaded = false
		t.filter = ""
		t.query = ""
		t.querySig = nil
	}
	if t.view == "hygiene" {
		t.view = t.spaceView
		if t.view == "" || t.view == "hygiene" {
			t.view = "board"
		}
	}
	a.openTaskDetail(task.ID)
	a.refreshTasks()
}

func clearHygieneResult(t *tasksOverview, key string) {
	if t == nil {
		return
	}
	delete(t.hygieneResults, key)
}

// tasksHygiene draws the desktop Git hygiene page: every space's unmerged
// branches and extra worktrees, with links to related tasks, a merge action
// per branch, and bot conflict resolution.
func (a *App) tasksHygiene(t *tasksOverview) {
	if t.hygieneScroll == nil {
		t.hygieneScroll = ui.NewScrollState()
	}
	if t.hygieneErr != "" {
		a.noticeBar(S("tasks.hygiene.error")+": "+t.hygieneErr, a.pal.Danger, func() {
			a.noticeAction(S("tasks.refresh"), func() { a.refreshHygiene() })
		})
	}
	if t.hygiene == nil {
		msg := S("tasks.loading")
		if !t.hygieneLoading {
			msg = S("tasks.hygiene.emptyHint")
		}
		ui.Text(msg).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	}
	hasItems := false
	for _, sp := range t.hygiene.Spaces {
		if len(sp.Branches) > 0 {
			hasItems = true
		}
		for _, wt := range sp.Worktrees {
			if !wt.Main {
				hasItems = true
			}
		}
		if sp.Error != "" {
			hasItems = true
		}
	}
	if !hasItems {
		ui.Column().Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space24, 0)).Children(func() {
			ui.Text(S("tasks.hygiene.empty")).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(a.pal.Text2))
			ui.Text(S("tasks.hygiene.emptyHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(3))
			refresh := a.glassWordedButton("refresh", S("tasks.refresh"), 12)
			refresh.OnClick(func() { a.refreshHygiene() })
		})
		return
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Text(S("tasks.hygiene.subtitle")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		refresh := a.glassWordedButton("refresh", S("tasks.refresh"), 12).Disabled(t.hygieneLoading)
		refresh.OnClick(func() {
			if !t.hygieneLoading {
				a.refreshHygiene()
			}
		})
	})
	ui.ScrollView().TrackScroll(t.hygieneScroll).Key("tasks-hygiene").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(Space12), s.Width(s.Fill), s.Padding(0, 0, Space16, 0)).Children(func() {
			for _, sp := range t.hygiene.Spaces {
				a.hygieneSpaceSection(t, sp)
			}
		})
	})
}

// hygieneSpaceSection draws one space's branches and worktrees.
func (a *App) hygieneSpaceSection(t *tasksOverview, sp tasks.HygieneSpace) {
	branches, worktrees := hygieneSpaceCounts(sp)
	name := sp.Name
	if name == "" {
		name = sp.SpaceID
	}
	ui.Column().Style(
		s.Width(s.Fill), s.Gap(Space8), s.Padding(Space12), s.Radius(RadiusCard),
		s.Background(a.pal.tasksCardFill()), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
	).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Icon(icon("branch")).Style(s.Width(14), s.Height(14), s.TextColor(a.pal.AccentText), s.NoShrink(true))
			ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			if sp.Archived {
				ui.Text(S("tasks.spaces.archived")).Style(s.FontSize(10), s.TextColor(a.pal.Text3), s.NoShrink(true))
			}
			if sp.Target != "" {
				ui.Text(S("tasks.hygiene.target")+" "+sp.Target).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
			}
		})
		if sp.Error != "" {
			ui.Text(sp.Error).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.MaxLines(2))
			return
		}
		if sp.BaseDir != "" {
			ui.Text(sp.BaseDir).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		}
		if branches == 0 && worktrees == 0 {
			ui.Text(S("tasks.hygiene.spaceClean")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			return
		}
		if len(sp.Branches) > 0 {
			a.hygieneGroupHeader(S("tasks.hygiene.branches"), len(sp.Branches))
			for _, br := range sp.Branches {
				a.hygieneBranchRow(t, sp, br)
			}
		}
		var extra []tasks.HygieneWorktree
		for _, wt := range sp.Worktrees {
			if !wt.Main {
				extra = append(extra, wt)
			}
		}
		if len(extra) > 0 {
			a.hygieneGroupHeader(S("tasks.hygiene.worktrees"), len(extra))
			for _, wt := range extra {
				a.hygieneWorktreeRow(t, sp, wt)
			}
		}
	})
}

func (a *App) hygieneGroupHeader(title string, count int) {
	ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.Width(s.Fill), s.Padding(Space4, 0, 0, 0)).Children(func() {
		ui.Text(title).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(a.pal.Text2), s.Grow(1))
		ui.Text(fmt.Sprintf("%d", count)).Style(
			s.FontSize(10), s.TextColor(a.pal.Text3), s.NoShrink(true),
			s.Padding(0, Space4), s.Radius(RadiusPill), s.Background(a.pal.Elevated),
		)
	})
}

// hygieneMentionedInWorktree reports whether another space's worktree holds
// the branch, which is worth calling out because only one checkout can.
func hygieneMentionedInWorktree(br tasks.HygieneBranch) bool {
	return br.Worktree != ""
}

// hygieneBranchMeta is the muted summary line under a branch name.
func hygieneBranchMeta(br tasks.HygieneBranch) string {
	parts := []string{}
	short := br.SHA
	if len(short) > 8 {
		short = short[:8]
	}
	if short != "" {
		parts = append(parts, short)
	}
	if br.Ahead > 0 {
		parts = append(parts, fmt.Sprintf(S("tasks.hygiene.ahead"), br.Ahead))
	}
	if br.UpdatedAt.IsZero() == false {
		parts = append(parts, br.UpdatedAt.Local().Format("01-02 15:04"))
	}
	if br.Subject != "" {
		parts = append(parts, clipRunes(br.Subject, 48))
	}
	return strings.Join(parts, " · ")
}

func hygieneBranchTitle(br tasks.HygieneBranch) string {
	if br.Orphan {
		return br.Name + " · " + S("tasks.hygiene.orphan")
	}
	if !br.RoostOwned {
		return br.Name
	}
	return br.Name
}

// hygieneBranchRow is one unmerged branch: its name and metadata, a task link
// when one is known, and merge / conflict-resolution actions.
func (a *App) hygieneBranchRow(t *tasksOverview, sp tasks.HygieneSpace, br tasks.HygieneBranch) {
	key := sp.SpaceID + "|" + br.Name
	res, hasRes := t.hygieneResults[key]
	ui.Column().Style(
		s.Width(s.Fill), s.Gap(Space4), s.Padding(Space8, Space8), s.Radius(RadiusControl),
		s.Background(a.pal.Elevated.Alpha(.45)),
	).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Icon(icon("branch")).Style(s.Width(13), s.Height(13), s.TextColor(a.hygieneBranchTone(br, hasRes, res)), s.NoShrink(true))
			ui.Text(hygieneBranchTitle(br)).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			if br.Orphan {
				a.hygieneTag(S("tasks.hygiene.orphan"), a.pal.Working)
			}
			if hygieneMentionedInWorktree(br) {
				a.hygieneTag(S("tasks.hygiene.inWorktree"), a.pal.Text3)
			}
		})
		if meta := hygieneBranchMeta(br); meta != "" {
			ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		}
		a.hygieneTaskLink(t, sp, br.TaskID, br.TaskNumber, br.TaskTitle, br.TaskState)
		if hasRes {
			a.hygieneResultLine(sp, br, res)
		}
		a.hygieneBranchActions(t, sp, br, res, hasRes)
	})
}

func (a *App) hygieneBranchTone(br tasks.HygieneBranch, hasRes bool, res tasks.HygieneMergeResult) s.Color {
	if hasRes {
		if res.Conflict {
			return a.pal.Working
		}
		if res.Merged {
			return a.pal.Done
		}
	}
	if br.Orphan {
		return a.pal.Working
	}
	if br.RoostOwned {
		return a.pal.AccentText
	}
	return a.pal.Text2
}

func (a *App) hygieneTag(text string, col s.Color) {
	ui.Text(text).Style(
		s.FontSize(10), s.TextColor(col), s.Padding(0, Space4), s.Radius(RadiusPill),
		s.Background(col.Alpha(.12)), s.NoShrink(true),
	)
}

// hygieneTaskLink draws a jump link to the task related to a branch or
// worktree, when one exists.
func (a *App) hygieneTaskLink(t *tasksOverview, sp tasks.HygieneSpace, taskID string, number int, title string, state tasks.State) {
	if taskID == "" {
		return
	}
	label := taskID
	if number > 0 {
		label = fmt.Sprintf("#%d", number)
	}
	if title != "" {
		label += " " + clipRunes(title, 36)
	} else {
		label += " " + taskID
	}
	row := ui.ButtonBase().Label(S("tasks.hygiene.openTask")+" "+label).FocusRing(true).Style(
		s.Width(s.Fill), s.Gap(Space4), s.Align(s.Center), s.Justify(s.Start),
		s.Padding(Space4, Space4), s.Radius(RadiusControl),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	)
	row.Children(func() {
		ui.Icon(icon("tasks")).Style(s.Width(12), s.Height(12), s.TextColor(a.pal.AccentText), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(11), s.TextColor(a.pal.AccentText), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		if state != "" {
			a.tasksStatePill(state)
		}
		ui.Icon(icon("chevron-right")).Style(s.Width(12), s.Height(12), s.TextColor(a.pal.Text3), s.NoShrink(true))
	})
	row.OnClick(func() {
		if t.busy {
			return
		}
		a.openTaskDetail(taskID)
		if t.view == "hygiene" {
			t.view = t.spaceView
			if t.view == "" || t.view == "hygiene" {
				t.view = "board"
			}
		}
		if sp.SpaceID != t.space {
			t.space = sp.SpaceID
			t.list = nil
			t.loaded = false
			a.refreshTasks()
		}
	})
}

// hygieneResultLine reports the outcome of the last merge attempt for a row.
func (a *App) hygieneResultLine(sp tasks.HygieneSpace, br tasks.HygieneBranch, res tasks.HygieneMergeResult) {
	col, text := a.pal.Done, S("tasks.hygiene.merged")
	if res.Conflict {
		col, text = a.pal.Working, S("tasks.hygiene.conflict")
	} else if !res.Merged {
		col, text = a.pal.Danger, S("tasks.hygiene.failed")
	}
	if res.Note != "" {
		text += " · " + clipRunes(res.Note, 120)
	}
	ui.Text(text).Style(s.FontSize(11), s.TextColor(col), s.MaxLines(2))
}

// hygieneBranchActions draws Merge and, after a conflict, Resolve with bot.
func (a *App) hygieneBranchActions(t *tasksOverview, sp tasks.HygieneSpace, br tasks.HygieneBranch, res tasks.HygieneMergeResult, hasRes bool) {
	if hasRes && res.Merged {
		return
	}
	busy := t.busy
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
		mergeLabel := S("tasks.hygiene.merge")
		if hasRes && res.Conflict {
			mergeLabel = S("tasks.hygiene.retryMerge")
		}
		merge := a.glassWordedButton("branch", mergeLabel, 12).Disabled(busy || (br.RoostOwned && br.TaskID == "" && !br.Orphan))
		merge.OnClick(func() {
			if t.busy {
				return
			}
			a.runHygieneMerge(sp.SpaceID, br.Name)
		})
		if hasRes && res.Conflict {
			resolve := a.glassWordedButton("check", S("tasks.hygiene.resolve"), 12).Disabled(busy)
			resolve.OnClick(func() {
				if t.busy {
					return
				}
				a.resolveHygieneConflict(sp.SpaceID, br.Name, br.TaskID, res.Note)
			})
		}
		if br.Orphan {
			ui.Text(S("tasks.hygiene.orphanHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
		}
	})
}

// hygieneWorktreeRow is one extra worktree: its path, branch, clean or dirty
// state, a related task link, and a merge action for its branch when unmerged.
func (a *App) hygieneWorktreeRow(t *tasksOverview, sp tasks.HygieneSpace, wt tasks.HygieneWorktree) {
	var branch *tasks.HygieneBranch
	if wt.Branch != "" {
		for i := range sp.Branches {
			if sp.Branches[i].Name == wt.Branch {
				branch = &sp.Branches[i]
				break
			}
		}
	}
	ui.Column().Style(
		s.Width(s.Fill), s.Gap(Space4), s.Padding(Space8, Space8), s.Radius(RadiusControl),
		s.Background(a.pal.Elevated.Alpha(.45)),
	).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			iconCol := a.pal.Text2
			if wt.Missing {
				iconCol = a.pal.Danger
			} else if wt.Dirty {
				iconCol = a.pal.Working
			}
			ui.Icon(icon("folder")).Style(s.Width(13), s.Height(13), s.TextColor(iconCol), s.NoShrink(true))
			name := wt.Branch
			if name == "" {
				name = S("tasks.hygiene.detached")
			}
			ui.Text(name).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			if wt.Missing {
				a.hygieneTag(S("tasks.hygiene.missing"), a.pal.Danger)
			}
			if wt.Dirty {
				a.hygieneTag(fmt.Sprintf(S("tasks.hygiene.dirty"), wt.Changes), a.pal.Working)
			}
			if wt.Locked {
				a.hygieneTag(S("tasks.hygiene.locked"), a.pal.Text3)
			}
		})
		ui.Text(wt.Path).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		a.hygieneTaskLink(t, sp, wt.TaskID, wt.TaskNumber, wt.TaskTitle, wt.TaskState)
		if branch != nil {
			key := sp.SpaceID + "|" + branch.Name
			res, hasRes := t.hygieneResults[key]
			if hasRes {
				a.hygieneResultLine(sp, *branch, res)
			}
			if !(hasRes && res.Merged) {
				merge := a.glassWordedButton("branch", S("tasks.hygiene.merge"), 12).Disabled(t.busy || (branch.RoostOwned && branch.TaskID == "" && !branch.Orphan))
				merge.OnClick(func() {
					if t.busy {
						return
					}
					a.runHygieneMerge(sp.SpaceID, branch.Name)
				})
				if hasRes && res.Conflict {
					resolve := a.glassWordedButton("check", S("tasks.hygiene.resolve"), 12).Disabled(t.busy)
					resolve.OnClick(func() {
						if t.busy {
							return
						}
						a.resolveHygieneConflict(sp.SpaceID, branch.Name, branch.TaskID, res.Note)
					})
				}
			}
		} else if wt.Branch == "" && !wt.Missing {
			ui.Text(S("tasks.hygiene.detachedHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
		}
	})
}

// tasksPhoneHygiene draws the phone Git hygiene page: a back header, the same
// grouped branch and worktree cards as the desktop view, thumb-sized buttons.
func (a *App) tasksPhoneHygiene(t *tasksOverview) {
	outer := ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(Space8),
		s.Padding(phoneTasksPadTop, phoneTasksPadX, 0, phoneTasksPadX),
		s.Background(a.pal.conversationCanvas()),
	)
	outer.Children(func() {
		ui.DynamicOn(func() string {
			a.rev.Get()
			tt := a.tasks
			if tt == nil {
				return ""
			}
			return fmt.Sprintf("%t|%t|%s|%s", tt.hygieneLoading, tt.hygieneErr != "", tt.actionErr, tt.hygieneGeneratedAt())
		}, func(string) {
			tt := a.tasks
			if tt == nil {
				return
			}
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				back := a.glassIconSquare("chevron-left", S("tasks.back"), a.actionSize())
				back.OnClick(func() {
					tt.view = tt.spaceView
					if tt.view == "" || tt.view == "hygiene" {
						tt.view = "board"
					}
					a.refresh()
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(S("tasks.view.hygiene")).Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
					if sub := hygieneUpdatedText(tt); sub != "" {
						ui.Text(sub).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
					}
				})
				refresh := a.glassIconSquare("refresh", S("tasks.refresh"), a.actionSize()).Disabled(tt.hygieneLoading)
				refresh.OnClick(func() {
					if !tt.hygieneLoading {
						a.refreshHygiene()
					}
				})
			})
			if tt.actionErr != "" {
				a.noticeBar(tt.actionErr, a.pal.Danger, nil)
			}
		})
		ui.DynamicOn(func() string {
			a.rev.Get()
			tt := a.tasks
			if tt == nil {
				return ""
			}
			return a.tasksHygieneKey(tt)
		}, func(string) {
			tt := a.tasks
			if tt == nil {
				return
			}
			if tt.hygieneErr != "" {
				a.noticeBar(S("tasks.hygiene.error")+": "+tt.hygieneErr, a.pal.Danger, func() {
					a.noticeAction(S("tasks.refresh"), func() { a.refreshHygiene() })
				})
			}
			if tt.hygiene == nil {
				msg := S("tasks.loading")
				if !tt.hygieneLoading {
					msg = S("tasks.hygiene.emptyHint")
				}
				ui.Text(msg).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
				return
			}
			hasItems := false
			for _, sp := range tt.hygiene.Spaces {
				if len(sp.Branches) > 0 || sp.Error != "" {
					hasItems = true
				}
				for _, wt := range sp.Worktrees {
					if !wt.Main {
						hasItems = true
					}
				}
			}
			if !hasItems {
				ui.Column().Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space24, 0)).Children(func() {
					ui.Text(S("tasks.hygiene.empty")).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(a.pal.Text2))
					ui.Text(S("tasks.hygiene.emptyHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(3))
				})
				return
			}
			ui.Text(S("tasks.hygiene.subtitle")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
			if tt.hygieneScroll == nil {
				tt.hygieneScroll = ui.NewScrollState()
			}
			ui.ScrollView().TrackScroll(tt.hygieneScroll).Key("tasks-hygiene").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(Space12), s.Width(s.Fill), s.Padding(0, 0, Space16, 0)).Children(func() {
					for _, sp := range tt.hygiene.Spaces {
						a.hygieneSpaceSection(tt, sp)
					}
				})
			})
		})
	})
}

// hygieneUpdatedText names when the report was read, for the phone header.
func hygieneUpdatedText(t *tasksOverview) string {
	if t == nil || t.hygiene == nil || t.hygiene.GeneratedAt.IsZero() {
		return ""
	}
	return S("tasks.hygiene.updated") + " " + t.hygiene.GeneratedAt.Local().Format("15:04")
}

// hygieneGeneratedAt is the report's timestamp stamp for the header key.
func (t *tasksOverview) hygieneGeneratedAt() string {
	if t == nil || t.hygiene == nil {
		return ""
	}
	return t.hygiene.GeneratedAt.Format(time.RFC3339)
}
