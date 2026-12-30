package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// integLock returns the mutex serializing integration work in dir.
func (m *Module) integLock(path string) *sync.Mutex {
	m.integMu.Lock()
	defer m.integMu.Unlock()
	if m.integLocks == nil {
		m.integLocks = map[string]*sync.Mutex{}
	}
	mu, ok := m.integLocks[path]
	if !ok {
		mu = &sync.Mutex{}
		m.integLocks[path] = mu
	}
	return mu
}

// integDirFor computes the integration worktree path for a space. The name is
// derived from the repository's common dir so every worktree of one repo
// shares the same integration checkout. The target branch often is checked out
// in the user's main worktree, so the integration worktree is always detached.
func (m *Module) integDirFor(ctx context.Context, sp Space) (string, error) {
	info, err := InspectRepo(ctx, sp.BaseDir, spaceTarget(sp))
	if err != nil {
		return "", err
	}
	if info.CommonDir == "" {
		return "", fmt.Errorf("tasks: %s is not a git repository", sp.BaseDir)
	}
	sum := sha256.Sum256([]byte(info.CommonDir))
	return filepath.Join(m.dir, "integration", hex.EncodeToString(sum[:])[:12]), nil
}

// tail keeps the last n runes of s, for bounded delivery notes.
func tail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// recordMergeEvent appends a task.merge event carrying ok and optional error.
func (m *Module) recordMergeEvent(ctx context.Context, run *Run, task Task, sp Space, ok bool, errMsg string) {
	if m == nil || m.st == nil {
		return
	}
	payload := map[string]any{"ok": ok}
	if errMsg != "" {
		payload["error"] = errMsg
	}
	runID := ""
	taskID := task.ID
	if run != nil {
		runID = run.ID
		if run.TaskID != "" {
			taskID = run.TaskID
		}
	}
	_, _ = m.st.AddEvent(ctx, Event{
		Kind: "task.merge", SpaceID: sp.ID, TaskID: taskID, RunID: runID, Payload: payload,
	})
}

// deliverCandidate merges the run's source commit into a detached integration
// worktree and runs the verify hook there. The merge is only for verification:
// the target branch is untouched and the candidate stays the task commit.
// On failure the integration worktree is reset to the target commit.
func (m *Module) deliverCandidate(ctx context.Context, run *Run, task Task, sp Space) error {
	integDir, err := m.integDirFor(ctx, sp)
	if err != nil {
		return err
	}
	mu := m.integLock(integDir)
	mu.Lock()
	defer mu.Unlock()

	target := spaceTarget(sp)
	targetSHA, err := runGit(ctx, sp.BaseDir, "rev-parse", "refs/heads/"+target)
	if err != nil {
		return err
	}
	if err := EnsureDetachedWorktree(ctx, sp.BaseDir, integDir, targetSHA); err != nil {
		return err
	}
	run.Delivery.TargetBranch = target
	run.Delivery.TargetSHA = targetSHA
	if run.Delivery.CandidateSHA == "" {
		run.Delivery.CandidateSHA = run.Delivery.SourceSHA
	}

	if _, err := MergeInto(ctx, integDir, run.Delivery.SourceSHA, "Merge "+task.ID+": "+task.Title); err != nil {
		run.Delivery.Integration = "conflict"
		run.Delivery.Note = "merge conflict: " + err.Error()
		_ = ResetHard(ctx, integDir, targetSHA)
		_ = m.saveRun(ctx, run)
		m.recordMergeEvent(ctx, run, task, sp, false, run.Delivery.Note)
		return fmt.Errorf("merge conflict: %w", err)
	}
	run.Delivery.Integration = "unmerged"
	if run.Delivery.SourceSHA != "" {
		run.Delivery.CandidateSHA = run.Delivery.SourceSHA
	}

	out, ran, herr := runHook(ctx, integDir, sp.Hooks.Verify)
	run.Delivery.Verified = ran && herr == nil
	switch {
	case !ran:
		run.Delivery.Note = "not verified: no verify hook"
	case herr != nil:
		run.Delivery.Note = "verify failed: " + tail(out, 500)
	default:
		run.Delivery.Note = ""
	}
	if err := m.saveRun(ctx, run); err != nil {
		return err
	}
	if herr != nil {
		_ = ResetHard(ctx, integDir, targetSHA)
		return fmt.Errorf("verify hook failed: %w", herr)
	}
	return nil
}

// mergeWorktreeRun merges the run's task commit into the target branch,
// updates the user's checkout when it holds that branch, optionally pushes,
// and records the final integration state and task.merge event. On conflict
// the target branch is left untouched and Integration becomes "conflict".
func (m *Module) mergeWorktreeRun(ctx context.Context, run *Run, task Task, sp Space) error {
	integDir, err := m.integDirFor(ctx, sp)
	if err != nil {
		return err
	}
	mu := m.integLock(integDir)
	mu.Lock()
	defer mu.Unlock()

	target := spaceTarget(sp)
	targetSHA, err := runGit(ctx, sp.BaseDir, "rev-parse", "refs/heads/"+target)
	if err != nil {
		return err
	}
	if run.Delivery.TargetBranch != "" && run.Delivery.TargetBranch != target {
		return fmt.Errorf("target branch changed since verification")
	}
	source := run.Delivery.SourceSHA
	if source == "" {
		source = run.Delivery.CandidateSHA
	}
	if run.Delivery.CandidateSHA != "" && run.Delivery.CandidateSHA != source {
		return fmt.Errorf("candidate does not match source commit")
	}
	if source == "" {
		return fmt.Errorf("no source commit to merge")
	}
	if err := EnsureDetachedWorktree(ctx, sp.BaseDir, integDir, targetSHA); err != nil {
		return err
	}

	mergeSHA, err := MergeInto(ctx, integDir, source, "Merge "+task.ID+": "+task.Title)
	if err != nil {
		_ = ResetHard(ctx, integDir, targetSHA)
		msg := "merge conflict: " + err.Error()
		run.Delivery.Integration = "conflict"
		run.Delivery.Note = msg
		_ = m.saveRun(ctx, run)
		m.recordMergeEvent(ctx, run, task, sp, false, msg)
		return fmt.Errorf("merge conflict: %w", err)
	}

	// Verification applies to the combination of source and target, not
	// the task commit alone. Never persist a new base on a failed check.
	if run.Delivery.TargetSHA != targetSHA {
		out, ran, err := runHook(ctx, integDir, sp.Hooks.Verify)
		if !ran || err != nil {
			msg := "target changed; verification required"
			if err != nil {
				msg = "target changed; verify failed: " + tail(out, 500)
			}
			m.recordMergeEvent(ctx, run, task, sp, false, msg)
			return fmt.Errorf("%s", msg)
		}
		run.Delivery.Verified = true
	}
	run.Delivery.TargetBranch = target
	run.Delivery.TargetSHA = targetSHA
	if err := advanceTaskTarget(ctx, sp.BaseDir, target, targetSHA, mergeSHA); err != nil {
		_ = ResetHard(ctx, integDir, targetSHA)
		run.Delivery.Note = err.Error()
		_ = m.saveRun(ctx, run)
		m.recordMergeEvent(ctx, run, task, sp, false, err.Error())
		return err
	}

	run.Delivery.FinalSHA = mergeSHA
	run.Delivery.Integration = "merged"
	run.Delivery.Note = ""
	if sp.AutoPush {
		m.pushMerged(ctx, run, task, sp, mergeSHA)
	}
	if err := m.saveRun(ctx, run); err != nil {
		return err
	}
	m.recordMergeEvent(ctx, run, task, sp, true, "")
	return nil
}

// spaceRemote names the remote a push goes to: the configured remote, or
// origin when the space leaves it empty.
func spaceRemote(sp Space) string {
	if r := strings.TrimSpace(sp.Remote); r != "" {
		return r
	}
	return "origin"
}

// pushMerged pushes one merged target commit and records the push event. A
// failed push leaves the merge in place and is noted on the delivery.
func (m *Module) pushMerged(ctx context.Context, run *Run, task Task, sp Space, sha string) {
	remote := spaceRemote(sp)
	if _, err := pushTaskCommit(ctx, sp.BaseDir, remote, spaceTarget(sp), sha); err != nil {
		run.Delivery.Pushed = false
		run.Delivery.Note = "push failed: " + tail(err.Error(), 300)
		return
	}
	run.Delivery.Pushed = true
	taskID := task.ID
	if taskID == "" && run != nil {
		taskID = run.TaskID
	}
	runID := ""
	if run != nil {
		runID = run.ID
	}
	_, _ = m.st.AddEvent(ctx, Event{
		Kind: "task.pushed", SpaceID: sp.ID, TaskID: taskID, RunID: runID,
		Payload: map[string]any{"remote": remote, "sha": sha},
	})
}

// Never update a checked-out ref behind Git's back: a subsequent hard reset
// could discard edits made between the status check and the fast-forward.
func advanceTaskTarget(ctx context.Context, dir, target, base, commit string) error {
	path, dirty, err := branchCheckout(ctx, dir, target)
	if err != nil {
		return err
	}
	if path == "" {
		return FastForwardRef(ctx, dir, target, commit)
	}
	if dirty {
		return fmt.Errorf("target checkout is dirty: %s", path)
	}
	if filepath.Clean(path) != filepath.Clean(dir) {
		return fmt.Errorf("target branch is checked out at %s", path)
	}
	ref, err := runGit(ctx, dir, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return err
	}
	head, err := runGit(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if ref != "refs/heads/"+target || head != base {
		return fmt.Errorf("target checkout changed during integration")
	}
	_, err = runGit(ctx, dir, "merge", "--ff-only", "--no-overwrite-ignore", commit)
	return err
}

// completeDelivery merges the task commit into the target branch, marks the
// run and task done (when they are not already) and cleans the run site up.
// It is shared by automatic delivery, accept with auto-merge and manual merge.
func (m *Module) completeDelivery(ctx context.Context, run *Run, task Task, sp Space) error {
	if err := m.mergeWorktreeRun(ctx, run, task, sp); err != nil {
		return err
	}
	if run.State != RunDone {
		updated, err := m.st.TransitionRun(ctx, run.ID, RunDone, "")
		if err != nil {
			return err
		}
		run.State = updated.State
	}
	current, err := m.st.GetTask(ctx, task.ID)
	if err != nil {
		return err
	}
	if current.State != StateDone {
		if _, err := m.st.TransitionTask(ctx, task.ID, StateDone); err != nil {
			return err
		}
	}
	m.cleanupRunRetry(ctx, run, sp, true)
	return nil
}
