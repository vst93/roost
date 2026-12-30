package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// cleanupStatus reports the recorded cleanup outcome for runID: "done",
// "failed" or "" when none was recorded.
func (m *Module) cleanupStatus(ctx context.Context, runID string) string {
	if runID == "" {
		return ""
	}
	var kind string
	err := m.st.db.QueryRowContext(ctx, `SELECT kind FROM events
		WHERE run_id = ? AND kind IN ('cleanup.done', 'cleanup.failed') ORDER BY seq LIMIT 1`, runID).Scan(&kind)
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
	if run == nil || ctx.Err() != nil {
		return
	}
	if m.cleanupStatus(ctx, run.ID) != "" {
		return
	}
	fail := func(step string, err error) {
		_, _ = m.st.AddEvent(ctx, Event{
			Kind: "cleanup.failed", SpaceID: sp.ID, TaskID: run.TaskID, RunID: run.ID,
			Payload: map[string]any{"step": step, "error": err.Error()},
		})
	}
	if run.Workspace.WorkspaceID != "" {
		if err := m.herdr.closeWorkspace(ctx, run.Workspace.WorkspaceID); err != nil {
			fail("close_workspace", err)
			return
		}
	}
	direct := run.Workspace.Kind == "direct" ||
		(run.Workspace.Kind == "" && cleanDir(run.Workspace.Path) == cleanDir(sp.BaseDir))
	if direct {
		// Direct runs share the project directory: never delete or reset it.
		_, _ = m.st.AddEvent(ctx, Event{
			Kind: "cleanup.done", SpaceID: sp.ID, TaskID: run.TaskID, RunID: run.ID,
			Payload: map[string]any{"worktree": "", "mode": "direct"},
		})
		return
	}
	if run.Workspace.Path != "" && run.Delivery.Integration != "unmerged" {
		if _, err := os.Stat(run.Workspace.Path); err == nil {
			if err := RemoveWorktree(ctx, sp.BaseDir, run.Workspace.Path); err != nil {
				fail("remove_worktree", err)
				return
			}
		}
	}
	branch := "roost/task-" + run.TaskID
	if run.Delivery.Integration != "unmerged" && HasBranch(ctx, sp.BaseDir, branch) {
		if err := DeleteBranch(ctx, sp.BaseDir, branch, spaceTarget(sp)); err != nil {
			fail("delete_branch", err)
			return
		}
	}
	_, _ = m.st.AddEvent(ctx, Event{
		Kind: "cleanup.done", SpaceID: sp.ID, TaskID: run.TaskID, RunID: run.ID,
		Payload: map[string]any{"worktree": run.Workspace.Path},
	})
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
			m.cleanupRun(ctx, r, sp)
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
		record(ForceDeleteBranch(ctx, sp.BaseDir, branch))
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
	rows, err := m.st.db.QueryContext(ctx, `SELECT `+runColumns()+` FROM runs r
		WHERE r.state = 'done' AND NOT EXISTS (
			SELECT 1 FROM events e WHERE e.run_id = r.id AND e.kind IN ('cleanup.done', 'cleanup.failed'))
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
			m.cleanupRun(ctx, &run, sp)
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
	m.cleanupRun(ctx, &run, sp)
}
