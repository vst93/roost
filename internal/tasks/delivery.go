package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// deliveryOperationTimeout bounds one HTTP-triggered delivery after it is
// detached from the request context. It covers a worst-case verify hook plus
// git fetch/push and finalization.
var deliveryOperationTimeout = 20 * time.Minute

// detachedDeliveryContext keeps an HTTP-triggered merge/push running to
// completion even when the client disconnects or its request deadline fires.
// The work updates the repository and persists its result, so abandoning it
// halfway would leave a partially applied merge for the next request.
func detachedDeliveryContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), deliveryOperationTimeout)
}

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

// addMergeWorktree creates a throwaway detached worktree under parentDir at
// sha. The returned cleanup removes both the worktree and its temporary folder.
func addMergeWorktree(ctx context.Context, repoDir, parentDir, prefix, sha string) (string, func(), error) {
	if err := os.MkdirAll(parentDir, 0o700); err != nil {
		return "", nil, err
	}
	tmp, err := os.MkdirTemp(parentDir, prefix)
	if err != nil {
		return "", nil, err
	}
	wt := filepath.Join(tmp, "wt")
	cleanup := func() {
		// Cleanup must run even when the merge context was canceled.
		done := context.WithoutCancel(ctx)
		_ = ForceRemoveWorktree(done, repoDir, wt)
		_ = os.RemoveAll(tmp)
	}
	if _, err := runGit(ctx, repoDir, "worktree", "add", "--detach", wt, sha); err != nil {
		cleanup()
		return "", nil, err
	}
	return wt, cleanup, nil
}

// deliveryCandidateSHA returns the commit a merge/accept binds to: the
// reviewed candidate when recorded, otherwise the run's source commit.
func deliveryCandidateSHA(d Delivery) string {
	if d.CandidateSHA != "" {
		return d.CandidateSHA
	}
	return d.SourceSHA
}

// taskBranchName returns the run's task branch, defaulting to the roost-owned
// branch name for the task.
func taskBranchName(run *Run, task Task) string {
	if run != nil && run.Workspace.Branch != "" {
		return run.Workspace.Branch
	}
	if task.ID != "" {
		return "roost/task-" + task.ID
	}
	if run != nil && run.TaskID != "" {
		return "roost/task-" + run.TaskID
	}
	return ""
}

// prepareTaskSite makes sure an unmerged run still has its commit, branch and
// worktree before a merge or conflict resolution. A cleaned worktree is
// recreated from the saved task branch; a missing branch is recreated from the
// recorded task commit. A foreign directory at the worktree path is left alone.
func (m *Module) prepareTaskSite(ctx context.Context, run *Run, task Task, sp Space) error {
	if run == nil {
		return fmt.Errorf("no task branch to merge")
	}
	if sp.Isolation != "worktree" || run.Workspace.Kind == "direct" {
		return nil
	}
	branch := taskBranchName(run, task)
	source := ""
	for _, sha := range []string{run.Delivery.SourceSHA, run.Delivery.CandidateSHA} {
		if sha != "" && CommitExists(ctx, sp.BaseDir, sha) {
			source = sha
			break
		}
	}
	if source == "" && branch != "" {
		if sha := LocalRefSHA(ctx, sp.BaseDir, branch); sha != "" && CommitExists(ctx, sp.BaseDir, sha) {
			source = sha
		}
	}
	if source == "" {
		return fmt.Errorf("no task branch to merge")
	}
	if branch != "" && !HasBranch(ctx, sp.BaseDir, branch) {
		if err := CreateBranchAt(ctx, sp.BaseDir, branch, source); err != nil {
			return err
		}
	}
	changed := false
	if run.Workspace.Branch == "" && branch != "" {
		run.Workspace.Branch = branch
		changed = true
	}
	if run.Delivery.SourceSHA == "" || !CommitExists(ctx, sp.BaseDir, run.Delivery.SourceSHA) {
		run.Delivery.SourceSHA = source
		changed = true
	}
	if run.Delivery.CandidateSHA == "" || !CommitExists(ctx, sp.BaseDir, run.Delivery.CandidateSHA) {
		run.Delivery.CandidateSHA = source
		changed = true
	}
	if run.Workspace.Path != "" && branch != "" && !worktreeOnBranch(ctx, run.Workspace.Path, branch) && !WorktreeValid(ctx, run.Workspace.Path) {
		if _, _, err := EnsureWorktree(ctx, sp.BaseDir, run.Workspace.Path, branch, source); err == nil {
			changed = true
		}
	}
	if changed {
		return m.saveRun(ctx, run)
	}
	return nil
}

// mergeWorktreeRun merges the run's task commit into the target branch. It
// always builds the merge in a temporary worktree based on the newest target
// available (fetched from the remote when possible), pushes or advances the
// target, then removes the temporary worktree. Dirty files or another checkout
// of the target branch no longer block the merge itself.
func (m *Module) mergeWorktreeRun(ctx context.Context, run *Run, task Task, sp Space) error {
	integDir, err := m.integDirFor(ctx, sp)
	if err != nil {
		return err
	}
	mu := m.integLock(integDir)
	mu.Lock()
	defer mu.Unlock()

	target := spaceTarget(sp)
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
	if !CommitExists(ctx, sp.BaseDir, source) {
		return fmt.Errorf("task commit %s no longer exists", tail(source, 12))
	}

	remote := spaceRemote(sp)
	hasRemote := RemoteExists(ctx, sp.BaseDir, remote)
	parentDir := filepath.Dir(integDir)
	prefix := filepath.Base(integDir) + "-merge-"
	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		remoteSHA := ""
		if hasRemote {
			if sha, ferr := FetchBranch(ctx, sp.BaseDir, remote, target); ferr == nil {
				remoteSHA = sha
			}
		}
		localSHA := LocalRefSHA(ctx, sp.BaseDir, target)

		var baseSHA string
		mergeLocal := false
		switch {
		case localSHA == "" && remoteSHA == "":
			if hasRemote {
				if _, ferr := FetchBranch(ctx, sp.BaseDir, remote, target); ferr != nil {
					return fmt.Errorf("target branch %s not found: %w", target, ferr)
				}
			}
			return fmt.Errorf("target branch %s not found", target)
		case localSHA == "":
			baseSHA = remoteSHA
		case remoteSHA == "":
			baseSHA = localSHA
		case localSHA == remoteSHA:
			baseSHA = localSHA
		case IsAncestor(ctx, sp.BaseDir, localSHA, remoteSHA):
			baseSHA = remoteSHA
		case IsAncestor(ctx, sp.BaseDir, remoteSHA, localSHA):
			baseSHA = localSHA
		default:
			// Local and remote both moved: combine them in the temp worktree
			// so neither side is dropped.
			baseSHA = remoteSHA
			mergeLocal = true
		}

		wt, cleanup, err := addMergeWorktree(ctx, sp.BaseDir, parentDir, prefix, baseSHA)
		if err != nil {
			return err
		}
		retry, err := m.mergeAttempt(ctx, run, task, sp, wt, target, source, remote, hasRemote, remoteSHA, baseSHA, mergeLocal, attempt+1 < maxAttempts)
		cleanup()
		if err != nil {
			return err
		}
		if retry {
			continue
		}
		return nil
	}
	return fmt.Errorf("merge did not converge after %d attempts", maxAttempts)
}

// mergeAttempt runs one merge inside wt. It returns retry=true when a push was
// rejected because the remote target moved, so the caller fetches and retries
// on the newer base.
func (m *Module) mergeAttempt(ctx context.Context, run *Run, task Task, sp Space, wt, target, source, remote string, hasRemote bool, remoteSHA, baseSHA string, mergeLocal, canRetry bool) (bool, error) {
	if mergeLocal {
		mergedBase, err := MergeInto(ctx, wt, "refs/heads/"+target, "Merge local "+target+" into "+target)
		if err != nil {
			msg := "merge conflict: " + err.Error()
			run.Delivery.Integration = "conflict"
			run.Delivery.Note = msg
			_ = m.saveRun(ctx, run)
			m.recordMergeEvent(ctx, run, task, sp, false, msg)
			return false, fmt.Errorf("merge conflict: %w", err)
		}
		baseSHA = mergedBase
	}

	// Verification applies to the combination of source and target, not the
	// task commit alone. Without a verify hook there is nothing to re-run, so
	// a moved target must not block the merge.
	if run.Delivery.TargetSHA != baseSHA && strings.TrimSpace(sp.Hooks.Verify) != "" {
		out, ran, herr := runHook(ctx, wt, sp.Hooks.Verify)
		if !ran || herr != nil {
			msg := "target changed; verification required"
			if herr != nil {
				msg = "target changed; verify failed: " + tail(out, 500)
			}
			m.recordMergeEvent(ctx, run, task, sp, false, msg)
			return false, fmt.Errorf("%s", msg)
		}
		run.Delivery.Verified = true
	}

	mergeSHA, err := MergeInto(ctx, wt, source, "Merge "+task.ID+": "+task.Title)
	if err != nil {
		msg := "merge conflict: " + err.Error()
		run.Delivery.Integration = "conflict"
		run.Delivery.Note = msg
		_ = m.saveRun(ctx, run)
		m.recordMergeEvent(ctx, run, task, sp, false, msg)
		return false, fmt.Errorf("merge conflict: %w", err)
	}

	if sp.AutoPushTarget {
		_, perr := pushTaskCommit(ctx, sp.BaseDir, remote, target, mergeSHA)
		if perr != nil {
			if canRetry && hasRemote {
				if newRemote, ferr := FetchBranch(ctx, sp.BaseDir, remote, target); ferr == nil && newRemote != remoteSHA {
					return true, nil
				}
			}
			// Preserve the old contract: a failed push leaves the merge in
			// place locally and is noted on the delivery.
			if lerr := advanceTaskTarget(ctx, sp.BaseDir, target, baseSHA, mergeSHA); lerr != nil {
				msg := "push failed: " + tail(perr.Error(), 300) + "; local update failed: " + lerr.Error()
				run.Delivery.Note = msg
				_ = m.saveRun(ctx, run)
				m.recordMergeEvent(ctx, run, task, sp, false, msg)
				return false, fmt.Errorf("%s", msg)
			}
			run.Delivery.TargetBranch = target
			run.Delivery.TargetSHA = baseSHA
			run.Delivery.FinalSHA = mergeSHA
			run.Delivery.Integration = "merged"
			run.Delivery.Pushed = false
			run.Delivery.Note = "push failed: " + tail(perr.Error(), 300)
			if err := m.saveRun(ctx, run); err != nil {
				return false, err
			}
			m.recordMergeEvent(ctx, run, task, sp, true, "")
			return false, nil
		}
		_ = SetRemoteTrackingRef(ctx, sp.BaseDir, remote, target, mergeSHA)
		localNote := ""
		if lerr := advanceTaskTarget(ctx, sp.BaseDir, target, baseSHA, mergeSHA); lerr != nil {
			localNote = "local checkout not updated: " + lerr.Error()
		}
		run.Delivery.TargetBranch = target
		run.Delivery.TargetSHA = baseSHA
		run.Delivery.FinalSHA = mergeSHA
		run.Delivery.Integration = "merged"
		run.Delivery.Pushed = true
		run.Delivery.Note = localNote
		m.recordPushEvent(ctx, run, task, sp, remote, mergeSHA)
		if err := m.saveRun(ctx, run); err != nil {
			return false, err
		}
		m.recordMergeEvent(ctx, run, task, sp, true, "")
		return false, nil
	}

	if err := advanceTaskTarget(ctx, sp.BaseDir, target, baseSHA, mergeSHA); err != nil {
		run.Delivery.Note = err.Error()
		_ = m.saveRun(ctx, run)
		m.recordMergeEvent(ctx, run, task, sp, false, err.Error())
		return false, err
	}
	run.Delivery.TargetBranch = target
	run.Delivery.TargetSHA = baseSHA
	run.Delivery.FinalSHA = mergeSHA
	run.Delivery.Integration = "merged"
	run.Delivery.Pushed = false
	run.Delivery.Note = ""
	if err := m.saveRun(ctx, run); err != nil {
		return false, err
	}
	m.recordMergeEvent(ctx, run, task, sp, true, "")
	return false, nil
}

// spaceRemote names the remote a push goes to: the configured remote, or
// origin when the space leaves it empty.
func spaceRemote(sp Space) string {
	if r := strings.TrimSpace(sp.Remote); r != "" {
		return r
	}
	return "origin"
}

// recordPushEvent appends the task.pushed event for one successful push.
func (m *Module) recordPushEvent(ctx context.Context, run *Run, task Task, sp Space, remote, sha string) {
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
	m.recordPushEvent(ctx, run, task, sp, remote, sha)
}

// Never update a checked-out ref behind Git's back: a subsequent hard reset
// could discard edits made between the status check and the fast-forward.
// A dirty checkout is allowed when the fast-forward preserves those edits;
// git itself refuses only when incoming changes would overwrite them. When
// the target branch is checked out in another worktree, that worktree is
// updated the same safe way.
func advanceTaskTarget(ctx context.Context, dir, target, base, commit string) error {
	path, _, err := branchCheckout(ctx, dir, target)
	if err != nil {
		return err
	}
	if path == "" {
		if !HasBranch(ctx, dir, target) {
			_, err := runGit(ctx, dir, "update-ref", "refs/heads/"+target, commit)
			return err
		}
		return FastForwardRef(ctx, dir, target, commit)
	}
	ref, err := runGit(ctx, path, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return err
	}
	if ref != "refs/heads/"+target {
		return fmt.Errorf("target checkout changed during integration")
	}
	_, err = runGit(ctx, path, "merge", "--ff-only", "--no-overwrite-ignore", commit)
	return err
}

// completeDelivery merges the task commit into the target branch, marks the
// run and task done (when they are not already) and cleans the run site up.
// It is shared by automatic delivery, accept with auto-merge and manual merge.
func (m *Module) completeDelivery(ctx context.Context, run *Run, task Task, sp Space) error {
	if run.Delivery.Integration == "merged" {
		// A previous request may have merged and then timed out before
		// finalizing the run/task or cleanup. Finish that work idempotently.
		target := spaceTarget(sp)
		if run.Delivery.TargetBranch != "" && run.Delivery.TargetBranch != target {
			return fmt.Errorf("target branch changed since verification")
		}
	} else {
		if err := m.prepareTaskSite(ctx, run, task, sp); err != nil {
			return err
		}
		if err := m.mergeWorktreeRun(ctx, run, task, sp); err != nil {
			return err
		}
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
