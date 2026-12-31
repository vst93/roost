package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// cleanupStatus reports the latest recorded cleanup outcome for runID: "done",
// "failed" or "" when none was recorded.
func (m *Module) cleanupStatus(ctx context.Context, runID string) string {
	if runID == "" {
		return ""
	}
	var kind string
	err := m.st.db.QueryRowContext(ctx, `SELECT kind FROM events
		WHERE run_id = ? AND kind IN ('cleanup.done', 'cleanup.failed') ORDER BY seq DESC LIMIT 1`, runID).Scan(&kind)
	if err != nil {
		return ""
	}
	return kind
}

// cleanupRun removes the site of a finished run: it closes the herdr
// workspace first, then removes the worktree and deletes the task branch. Any
// step failing writes one cleanup.failed event and keeps the site as it is
// (and is not retried); a fully successful cleanup writes cleanup.done.
func (m *Module) cleanupRun(ctx context.Context, run *Run, sp Space) {
	m.cleanupRunRetry(ctx, run, sp, false)
}

// cleanupRunRetry is cleanupRun with an explicit retry. A run waiting for a
// manual merge keeps its worktree and branch and records no outcome, so a
// later merge can clean it up. A previously recorded cleanup.done whose site
// is still on disk (written before unmerged runs were left alone) is repaired.
func (m *Module) cleanupRunRetry(ctx context.Context, run *Run, sp Space, retry bool) {
	m.cleanupRunWith(ctx, run, sp, retry, false)
}

// cleanupRunWith is cleanupRunRetry with discard set for canceled tasks, whose
// site is abandoned even when the run never merged its branch.
func (m *Module) cleanupRunWith(ctx context.Context, run *Run, sp Space, retry, discard bool) {
	if run == nil || ctx.Err() != nil {
		return
	}
	direct := run.Workspace.Kind == "direct" ||
		(run.Workspace.Kind == "" && cleanDir(run.Workspace.Path) == cleanDir(sp.BaseDir))
	branch := "roost/task-" + run.TaskID
	worktreeLeft := false
	if !direct && run.Workspace.Path != "" {
		if _, err := os.Stat(run.Workspace.Path); err == nil {
			worktreeLeft = true
		}
	}
	branchLeft := !direct && HasBranch(ctx, sp.BaseDir, branch)
	status := m.cleanupStatus(ctx, run.ID)
	if status == "cleanup.done" && !worktreeLeft && !branchLeft {
		return
	}
	if status == "cleanup.failed" && !retry {
		return
	}
	if !direct && !discard && !m.siteIntegrated(ctx, run, sp, branch, branchLeft) {
		// The task branch has not been merged into the target yet: keep the
		// worktree and branch so the person can still inspect, compare and
		// merge it later. No cleanup outcome is recorded.
		return
	}
	fail := func(step string, err error) {
		_, _ = m.st.AddEvent(ctx, Event{
			Kind: "cleanup.failed", SpaceID: sp.ID, TaskID: run.TaskID, RunID: run.ID,
			Payload: map[string]any{"step": step, "error": err.Error()},
		})
	}
	if run.Workspace.WorkspaceID != "" {
		if err := m.herdr.closeWorkspace(ctx, run.Workspace.WorkspaceID); err != nil && !herdrWorkspaceGone(err) {
			fail("close_workspace", err)
			return
		}
	}
	if direct {
		// Direct runs share the project directory: never delete or reset it.
		_, _ = m.st.AddEvent(ctx, Event{
			Kind: "cleanup.done", SpaceID: sp.ID, TaskID: run.TaskID, RunID: run.ID,
			Payload: map[string]any{"worktree": "", "mode": "direct"},
		})
		return
	}
	if worktreeLeft {
		if err := RemoveWorktree(ctx, sp.BaseDir, run.Workspace.Path); err != nil {
			fail("remove_worktree", err)
			return
		}
	}
	if branchLeft {
		var err error
		switch {
		case discard || run.Delivery.Integration == "not_applicable":
			// Canceled tasks and delivery-none/no-change runs discard the
			// roost-owned branch; there is no merged commit to point at.
			err = DeleteBranchForce(ctx, sp.BaseDir, branch)
		default:
			// A merged run records the exact commit that contains the task
			// branch. Local target may lag behind when its checkout had
			// conflicting uncommitted files, but the branch is still merged.
			if run.Delivery.Integration == "merged" && run.Delivery.FinalSHA != "" &&
				IsAncestor(ctx, sp.BaseDir, "refs/heads/"+branch, run.Delivery.FinalSHA) {
				err = DeleteBranchForce(ctx, sp.BaseDir, branch)
			} else {
				// Judge merged status against the local target branch, not
				// HEAD or remote-tracking refs.
				err = DeleteBranch(ctx, sp.BaseDir, branch, spaceTarget(sp))
			}
		}
		if err != nil {
			fail("delete_branch", err)
			return
		}
	}
	_, _ = m.st.AddEvent(ctx, Event{
		Kind: "cleanup.done", SpaceID: sp.ID, TaskID: run.TaskID, RunID: run.ID,
		Payload: map[string]any{"worktree": run.Workspace.Path},
	})
}

// siteIntegrated reports whether a worktree run's branch is safely merged into
// the target (or deliberately discarded) so its worktree and branch can be
// removed. An unmerged branch keeps its whole site, including conflict and
// other failed-merge states.
func (m *Module) siteIntegrated(ctx context.Context, run *Run, sp Space, branch string, branchLeft bool) bool {
	if run.Delivery.Integration == "not_applicable" {
		return true
	}
	if branchLeft {
		if run.Delivery.Integration == "merged" && run.Delivery.FinalSHA != "" &&
			IsAncestor(ctx, sp.BaseDir, "refs/heads/"+branch, run.Delivery.FinalSHA) {
			return true
		}
		target := spaceTarget(sp)
		if validateBranch(target) == nil && HasBranch(ctx, sp.BaseDir, target) {
			return IsAncestor(ctx, sp.BaseDir, "refs/heads/"+branch, "refs/heads/"+target)
		}
		return run.Delivery.Integration == "merged"
	}
	// No branch remains: only clean a worktree when the run has nothing left
	// to merge, not when a conflict/unmerged run lost its branch unexpectedly.
	switch run.Delivery.Integration {
	case "merged", "not_applicable", "":
		return true
	}
	return false
}

// cleanupCanceledTask closes the workspace and removes the worktree of a task
// that was just canceled. Like reconcileCleanup it only acts on paths the
// module itself recorded, and it writes the same cleanup.done/failed events.
func (m *Module) cleanupCanceledTask(ctx context.Context, task Task) {
	if m == nil || task.State != StateCanceled {
		return
	}
	m.cancelTaskRuns(task.ID)
	sp, err := m.st.GetSpace(ctx, task.SpaceID)
	if err != nil {
		return
	}
	runs, err := m.st.ListRuns(ctx, task.ID)
	if err != nil {
		return
	}
	for i := len(runs) - 1; i >= 0; i-- {
		r := &runs[i]
		if r.Workspace.Path != "" || r.Workspace.WorkspaceID != "" {
			m.cleanupRunWith(ctx, r, sp, true, true)
			return
		}
	}
}

// cleanupDeletedTask tears down everything a task owns on disk before its
// rows are deleted: live runs are stopped, herdr workspaces closed, recorded
// worktrees force-removed even when dirty and the task branch force-deleted
// even when unmerged. Direct runs share the project directory, so it and its
// checked-out branch are never touched. It attempts every resource and returns
// the first error, so a failed site keeps the task so deletion can be retried.
func (m *Module) cleanupDeletedTask(ctx context.Context, task Task) error {
	return cleanupDeletedTaskFiles(ctx, m.st, m, task)
}

func cleanupDeletedTaskFiles(ctx context.Context, st *Store, mod *Module, task Task) error {
	if mod != nil {
		mod.cancelTaskRuns(task.ID)
	}
	sp, err := st.GetSpace(ctx, task.SpaceID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil {
		return err
	}
	var firstErr error
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	record(st.cleanupTaskUploads(ctx, task.ID))
	seenWS := map[string]bool{}
	seenPaths := map[string]bool{}
	seenBranches := map[string]bool{}
	removeWorktree := func(path string) {
		if path == "" || cleanDir(path) == cleanDir(sp.BaseDir) || seenPaths[path] {
			return
		}
		seenPaths[path] = true
		if _, err := os.Stat(path); err != nil {
			return
		}
		if err := ForceRemoveWorktree(ctx, sp.BaseDir, path); err != nil {
			if _, serr := os.Stat(path); serr == nil {
				record(err)
			}
		}
	}
	removeBranch := func(branch string) {
		if branch == "" || branch == spaceTarget(sp) || !strings.HasPrefix(branch, "roost/task-") || seenBranches[branch] {
			return
		}
		seenBranches[branch] = true
		record(DeleteBranchForce(ctx, sp.BaseDir, branch))
	}
	for i := range runs {
		r := &runs[i]
		if mod != nil && r.Workspace.WorkspaceID != "" && !seenWS[r.Workspace.WorkspaceID] {
			seenWS[r.Workspace.WorkspaceID] = true
			_ = mod.herdr.closeWorkspace(ctx, r.Workspace.WorkspaceID)
		}
		direct := r.Workspace.Kind == "direct" ||
			(r.Workspace.Kind == "" && cleanDir(r.Workspace.Path) == cleanDir(sp.BaseDir))
		if direct {
			continue
		}
		removeWorktree(r.Workspace.Path)
		branch := r.Workspace.Branch
		if branch == "" {
			branch = "roost/task-" + task.ID
		}
		removeBranch(branch)
	}
	// Catch sites left behind when a run failed before recording its workspace.
	if mod != nil && mod.dir != "" {
		removeWorktree(filepath.Join(mod.dir, "worktrees", sp.ID, task.ID))
	}
	removeBranch("roost/task-" + task.ID)
	return firstErr
}

// cancelActiveRuns transitions every unfinished run of taskID to canceled so
// the poller stops tracking it. The pane and worktree stay for inspection.
func cancelActiveRuns(ctx context.Context, st *Store, taskID string) {
	runs, err := st.ListRuns(ctx, taskID)
	if err != nil {
		return
	}
	for _, r := range runs {
		switch r.State {
		case RunQueued, RunStarting, RunRunning:
			_, _ = st.TransitionRun(ctx, r.ID, RunCanceled, r.Phase)
		}
	}
}

// reconcileCleanup catches up on cleanup that was interrupted: done runs with
// no cleanup outcome are cleaned again, and leftover worktree directories of
// done or canceled tasks are cleaned the same way. Directories it does not
// recognize get one cleanup.skipped event and are never deleted.
func (m *Module) reconcileCleanup(ctx context.Context) {
	if m.st != nil {
		m.st.ReconcileTaskUploads(ctx)
	}
	rows, err := m.st.db.QueryContext(ctx, `SELECT `+runColumns()+` FROM runs r
		WHERE r.state IN ('done', 'canceled') AND (
			NOT EXISTS (
				SELECT 1 FROM events e WHERE e.run_id = r.id AND e.kind IN ('cleanup.done', 'cleanup.failed'))
			OR (
				EXISTS (
					SELECT 1 FROM events e WHERE e.run_id = r.id AND e.kind = 'cleanup.failed'
					AND e.payload LIKE '%"step":"delete_branch"%')
				AND NOT EXISTS (
					SELECT 1 FROM events e WHERE e.run_id = r.id AND e.kind = 'cleanup.done')))
		ORDER BY created_at, id`)
	if err == nil {
		var pending []Run
		for rows.Next() {
			r, err := scanRun(rows)
			if err != nil {
				rows.Close()
				pending = nil
				break
			}
			pending = append(pending, r)
		}
		rows.Close()
		for i := range pending {
			run := pending[i]
			task, err := m.st.GetTask(ctx, run.TaskID)
			if err != nil {
				continue
			}
			sp, err := m.st.GetSpace(ctx, task.SpaceID)
			if err != nil {
				continue
			}
			discard := task.State == StateCanceled
			retry := discard || m.cleanupStatus(ctx, run.ID) == "cleanup.failed"
			m.cleanupRunWith(ctx, &run, sp, retry, discard)
		}
	}

	root := filepath.Join(m.dir, "worktrees")
	spaceDirs, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, sd := range spaceDirs {
		if !sd.IsDir() {
			continue
		}
		spaceID := sd.Name()
		children, err := os.ReadDir(filepath.Join(root, spaceID))
		if err != nil {
			continue
		}
		for _, cd := range children {
			if !cd.IsDir() {
				continue
			}
			path := filepath.Join(root, spaceID, cd.Name())
			m.reconcileWorktreeDir(ctx, spaceID, path, cd.Name())
		}
	}
}

func (m *Module) reconcileWorktreeDir(ctx context.Context, spaceID, path, taskID string) {
	skip := func(reason string) {
		// Periodic sweeps revisit the same foreign directory; record the
		// skip once instead of appending an identical event every time.
		var existing int
		like := "%\"path\":\"" + path + "\"%"
		if err := m.st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events
			WHERE kind = 'cleanup.skipped' AND space_id = ? AND payload LIKE ?`, spaceID, like).Scan(&existing); err == nil && existing > 0 {
			return
		}
		_, _ = m.st.AddEvent(ctx, Event{
			Kind: "cleanup.skipped", SpaceID: spaceID,
			Payload: map[string]any{"path": path, "reason": reason},
		})
	}
	sp, err := m.st.GetSpace(ctx, spaceID)
	if err != nil {
		skip("unknown space")
		return
	}
	task, err := m.st.GetTask(ctx, taskID)
	if err != nil || task.SpaceID != sp.ID {
		skip("unknown task")
		return
	}
	if task.State != StateDone && task.State != StateCanceled {
		return
	}
	runs, err := m.st.ListRuns(ctx, task.ID)
	if err != nil {
		return
	}
	for _, r := range runs {
		if r.State == RunStarting || r.State == RunRunning || r.State == RunReview ||
			(r.Phase == "integrating" && r.State != RunDone && r.State != RunFailed && r.State != RunCanceled) {
			return
		}
	}
	run := Run{TaskID: task.ID}
	if len(runs) > 0 {
		run = runs[len(runs)-1]
	}
	if run.Workspace.Path == "" {
		run.Workspace.Path = path
	}
	discard := task.State == StateCanceled
	m.cleanupRunWith(ctx, &run, sp, discard, discard)
}
