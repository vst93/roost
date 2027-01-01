package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// HygieneBranch is one local branch that has not been merged into the space's
// target branch yet. TaskID links it to a task record when the branch is
// roost/task-<id> or a recorded run used the branch.
type HygieneBranch struct {
	Name       string    `json:"name"`
	SHA        string    `json:"sha"`
	Subject    string    `json:"subject,omitempty"`
	UpdatedAt  time.Time `json:"updated_at,omitempty"`
	Ahead      int       `json:"ahead,omitempty"`
	Worktree   string    `json:"worktree,omitempty"`
	RoostOwned bool      `json:"roost_owned,omitempty"`
	Orphan     bool      `json:"orphan,omitempty"`
	TaskID     string    `json:"task_id,omitempty"`
	TaskNumber int       `json:"task_number,omitempty"`
	TaskTitle  string    `json:"task_title,omitempty"`
	TaskState  State     `json:"task_state,omitempty"`
}

// HygieneWorktree is one git worktree registered in a space repository. Main
// marks the space's own checkout; dirty reports uncommitted or untracked files.
type HygieneWorktree struct {
	Path       string `json:"path"`
	Branch     string `json:"branch,omitempty"`
	Head       string `json:"head,omitempty"`
	Main       bool   `json:"main,omitempty"`
	Detached   bool   `json:"detached,omitempty"`
	Bare       bool   `json:"bare,omitempty"`
	Locked     bool   `json:"locked,omitempty"`
	Prunable   bool   `json:"prunable,omitempty"`
	Missing    bool   `json:"missing,omitempty"`
	Dirty      bool   `json:"dirty,omitempty"`
	Changes    int    `json:"changes,omitempty"`
	TaskID     string `json:"task_id,omitempty"`
	TaskNumber int    `json:"task_number,omitempty"`
	TaskTitle  string `json:"task_title,omitempty"`
	TaskState  State  `json:"task_state,omitempty"`
}

// HygieneSpace is the git hygiene snapshot of one task space.
type HygieneSpace struct {
	SpaceID   string            `json:"space_id"`
	Name      string            `json:"name"`
	BaseDir   string            `json:"base_dir"`
	Target    string            `json:"target"`
	Archived  bool              `json:"archived,omitempty"`
	Error     string            `json:"error,omitempty"`
	Branches  []HygieneBranch   `json:"branches"`
	Worktrees []HygieneWorktree `json:"worktrees"`
}

// HygieneReport is GET /v1/task-hygiene: unmerged branches and worktrees of
// every task space, read from git without changing the repository.
type HygieneReport struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Spaces      []HygieneSpace `json:"spaces"`
}

// HygieneMergeResult reports one merge attempt of a branch into its space's
// target branch. Conflict leaves the target branch untouched and turns the
// linked task's delivery into a conflict for bot resolution.
type HygieneMergeResult struct {
	SpaceID   string   `json:"space_id"`
	Branch    string   `json:"branch"`
	Target    string   `json:"target"`
	TargetSHA string   `json:"target_sha,omitempty"`
	MergeSHA  string   `json:"merge_sha,omitempty"`
	TaskID    string   `json:"task_id,omitempty"`
	Merged    bool     `json:"merged"`
	Conflict  bool     `json:"conflict,omitempty"`
	Files     []string `json:"files,omitempty"`
	Note      string   `json:"note,omitempty"`
	Pushed    bool     `json:"pushed,omitempty"`
}

type hygieneTaskRef struct {
	Task Task
}

// hygieneScanTimeout bounds one read-only inspection of every space.
var hygieneScanTimeout = 30 * time.Second

// HygieneScan walks every task space repository and collects unmerged local
// branches and registered worktrees. It never writes to the repository.
func (m *Module) HygieneScan(ctx context.Context) (HygieneReport, error) {
	report := HygieneReport{GeneratedAt: nowUTC(), Spaces: []HygieneSpace{}}
	if m == nil || m.st == nil {
		return report, ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, hygieneScanTimeout)
	defer cancel()
	spaces, err := m.st.ListSpaces(ctx)
	if err != nil {
		return report, err
	}
	refs, branchesByRun, pathsByRun, err := m.hygieneTaskIndex(ctx)
	if err != nil {
		return report, err
	}
	for _, sp := range spaces {
		hs := m.hygieneSpace(ctx, sp, refs, branchesByRun, pathsByRun)
		report.Spaces = append(report.Spaces, hs)
	}
	return report, nil
}

// hygieneTaskIndex reads every task once and maps branch and worktree paths
// recorded by runs back to their task.
func (m *Module) hygieneTaskIndex(ctx context.Context) (map[string]Task, map[string]string, map[string]string, error) {
	tasks := map[string]Task{}
	rows, err := m.st.db.QueryContext(ctx, `SELECT `+taskColumns()+` FROM tasks ORDER BY created_at, id`)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("tasks: hygiene tasks: %w", err)
	}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		tasks[t.ID] = t
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, nil, err
	}
	rows.Close()
	branches := map[string]string{}
	paths := map[string]string{}
	rrows, err := m.st.db.QueryContext(ctx, `SELECT task_id, workspace FROM runs ORDER BY seq, id`)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("tasks: hygiene runs: %w", err)
	}
	defer rrows.Close()
	for rrows.Next() {
		var taskID, raw string
		if err := rrows.Scan(&taskID, &raw); err != nil {
			return nil, nil, nil, err
		}
		if _, ok := tasks[taskID]; !ok {
			continue
		}
		var ws Workspace
		if strings.TrimSpace(raw) != "" && raw != "{}" {
			if err := json.Unmarshal([]byte(raw), &ws); err != nil {
				continue
			}
		}
		if ws.Kind == "direct" {
			continue
		}
		if ws.Branch != "" {
			branches[ws.Branch] = taskID
		}
		if ws.Path != "" {
			paths[cleanDir(ws.Path)] = taskID
		}
	}
	return tasks, branches, paths, rrows.Err()
}

func hygieneTaskFields(tasks map[string]Task, id string) (int, string, State) {
	if t, ok := tasks[id]; ok {
		return t.Number, t.Title, t.State
	}
	return 0, "", ""
}

func (m *Module) hygieneSpace(ctx context.Context, sp Space, tasks map[string]Task, branchesByRun, pathsByRun map[string]string) HygieneSpace {
	hs := HygieneSpace{SpaceID: sp.ID, Name: sp.Name, BaseDir: sp.BaseDir, Target: spaceTarget(sp), Archived: sp.Archived, Branches: []HygieneBranch{}, Worktrees: []HygieneWorktree{}}
	if err := validateRepoDir(sp.BaseDir); err != nil {
		hs.Error = err.Error()
		return hs
	}
	if _, err := runGit(ctx, sp.BaseDir, "rev-parse", "--show-toplevel"); err != nil {
		hs.Error = "not a git repository"
		return hs
	}
	target := spaceTarget(sp)
	targetRef := "refs/heads/" + target
	if LocalRefSHA(ctx, sp.BaseDir, target) == "" {
		remoteRef := "refs/remotes/origin/" + target
		if _, err := runGit(ctx, sp.BaseDir, "rev-parse", "--verify", "-q", remoteRef); err == nil {
			targetRef = remoteRef
		} else {
			hs.Error = fmt.Sprintf("target branch %s not found", target)
			return hs
		}
	}

	// Worktrees first, so each branch can name the checkout holding it.
	worktrees := m.hygieneWorktrees(ctx, sp, tasks, branchesByRun, pathsByRun)
	hs.Worktrees = worktrees
	byBranch := map[string]string{}
	for _, wt := range worktrees {
		if wt.Branch != "" {
			byBranch[wt.Branch] = wt.Path
		}
	}

	out, err := runGit(ctx, sp.BaseDir, "for-each-ref",
		"--format=%(refname:short)%00%(objectname)%00%(committerdate:unix)%00%(subject)",
		"refs/heads")
	if err != nil {
		hs.Error = err.Error()
		return hs
	}
	for _, line := range splitLines(out) {
		parts := strings.SplitN(line, "\x00", 4)
		if len(parts) < 2 {
			continue
		}
		name := parts[0]
		if name == "" || name == target {
			continue
		}
		if validateBranch(name) != nil {
			continue
		}
		ref := "refs/heads/" + name
		if IsAncestor(ctx, sp.BaseDir, ref, targetRef) {
			continue
		}
		br := HygieneBranch{Name: name, SHA: parts[1]}
		if len(parts) > 2 {
			if sec, err := strconv.ParseInt(parts[2], 10, 64); err == nil && sec > 0 {
				br.UpdatedAt = time.Unix(sec, 0).UTC()
			}
		}
		if len(parts) > 3 {
			br.Subject = parts[3]
		}
		if ahead, err := runGit(ctx, sp.BaseDir, "rev-list", "--count", targetRef+".."+ref); err == nil {
			br.Ahead, _ = strconv.Atoi(strings.TrimSpace(ahead))
		}
		br.Worktree = byBranch[name]
		if strings.HasPrefix(name, "roost/task-") {
			br.RoostOwned = true
			id := strings.TrimPrefix(name, "roost/task-")
			if _, ok := tasks[id]; ok {
				br.TaskID = id
			} else {
				br.Orphan = true
			}
		}
		if br.TaskID == "" {
			if id, ok := branchesByRun[name]; ok {
				br.TaskID = id
			}
		}
		if br.TaskID != "" {
			br.TaskNumber, br.TaskTitle, br.TaskState = hygieneTaskFields(tasks, br.TaskID)
		}
		hs.Branches = append(hs.Branches, br)
	}
	return hs
}

func (m *Module) hygieneWorktrees(ctx context.Context, sp Space, tasks map[string]Task, branchesByRun, pathsByRun map[string]string) []HygieneWorktree {
	out := []HygieneWorktree{}
	raw, err := runGit(ctx, sp.BaseDir, "worktree", "list", "--porcelain")
	if err != nil {
		return out
	}
	var cur *HygieneWorktree
	flush := func() {
		if cur == nil {
			return
		}
		wt := *cur
		cur = nil
		if wt.Path == "" {
			return
		}
		if cleanDir(wt.Path) == cleanDir(sp.BaseDir) {
			wt.Main = true
		}
		if _, err := os.Stat(wt.Path); err != nil {
			wt.Missing = true
		}
		if !wt.Missing && !wt.Bare && wt.Path != "" {
			if status, err := runGit(ctx, wt.Path, "status", "--porcelain"); err == nil {
				lines := splitLines(status)
				wt.Changes = len(lines)
				wt.Dirty = len(lines) > 0
			}
		}
		id := ""
		if wt.Branch != "" {
			if pid, ok := pathsByRun[cleanDir(wt.Path)]; ok {
				id = pid
			} else if strings.HasPrefix(wt.Branch, "roost/task-") {
				if _, ok := tasks[strings.TrimPrefix(wt.Branch, "roost/task-")]; ok {
					id = strings.TrimPrefix(wt.Branch, "roost/task-")
				}
			}
			if id == "" {
				if pid, ok := branchesByRun[wt.Branch]; ok {
					id = pid
				}
			}
		} else if pid, ok := pathsByRun[cleanDir(wt.Path)]; ok {
			id = pid
		}
		if id != "" {
			wt.TaskID = id
			wt.TaskNumber, wt.TaskTitle, wt.TaskState = hygieneTaskFields(tasks, id)
		}
		out = append(out, wt)
	}
	for _, line := range splitLines(raw) {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &HygieneWorktree{Path: strings.TrimSpace(strings.TrimPrefix(line, "worktree "))}
		case strings.HasPrefix(line, "HEAD "):
			if cur != nil {
				cur.Head = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
			}
		case strings.HasPrefix(line, "branch "):
			if cur != nil {
				cur.Branch = strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(line, "branch ")), "refs/heads/")
			}
		case line == "detached":
			if cur != nil {
				cur.Detached = true
			}
		case line == "bare":
			if cur != nil {
				cur.Bare = true
			}
		case line == "locked" || strings.HasPrefix(line, "locked "):
			if cur != nil {
				cur.Locked = true
			}
		case line == "prunable" || strings.HasPrefix(line, "prunable "):
			if cur != nil {
				cur.Prunable = true
			}
		}
	}
	flush()
	return out
}

// MergeHygieneBranch merges one local branch into its space's target branch.
// A branch linked to a review/done task goes through the ordinary task delivery
// path (verify hook, task state, cleanup); any other branch is merged in a
// throwaway detached worktree. A conflict leaves the target untouched and is
// returned as a result with Conflict=true for bot resolution.
func (m *Module) MergeHygieneBranch(ctx context.Context, spaceID, branch string) (HygieneMergeResult, error) {
	if m == nil || m.st == nil {
		return HygieneMergeResult{}, ErrNotFound
	}
	if err := validateBranch(branch); err != nil {
		return HygieneMergeResult{}, err
	}
	sp, err := m.st.GetSpace(ctx, spaceID)
	if err != nil {
		return HygieneMergeResult{}, err
	}
	target := spaceTarget(sp)
	if branch == target {
		return HygieneMergeResult{}, ValidationError{Field: "branch", Problem: "must not be the target branch"}
	}
	if err := validateRepoDir(sp.BaseDir); err != nil {
		return HygieneMergeResult{}, err
	}
	branchSHA := LocalRefSHA(ctx, sp.BaseDir, branch)
	if branchSHA == "" {
		return HygieneMergeResult{}, fmt.Errorf("%w: branch %s not found", ErrNotFound, branch)
	}
	res := HygieneMergeResult{SpaceID: sp.ID, Branch: branch, Target: target, TargetSHA: LocalRefSHA(ctx, sp.BaseDir, target)}

	// A review/done task whose recorded branch is this branch uses the normal
	// delivery path so verify, cleanup and task state stay consistent.
	if strings.HasPrefix(branch, "roost/task-") {
		if task, err := m.st.GetTask(ctx, strings.TrimPrefix(branch, "roost/task-")); err == nil && task.SpaceID == sp.ID &&
			(task.State == StateReview || task.State == StateDone) {
			if runs, rerr := m.st.ListRuns(ctx, task.ID); rerr == nil && len(runs) > 0 {
				last := runs[len(runs)-1]
				if taskBranchName(&last, task) == branch &&
					last.Delivery.Integration != "merged" && last.Delivery.Integration != "not_applicable" {
					last.Delivery.SourceSHA = branchSHA
					last.Delivery.CandidateSHA = branchSHA
					last.Delivery.Integration = "unmerged"
					last.Delivery.TargetBranch = target
					if err := m.saveRun(ctx, &last); err != nil {
						return HygieneMergeResult{}, err
					}
					res.TaskID = task.ID
					if err := m.completeDelivery(ctx, &last, task, sp); err != nil {
						note := err.Error()
						if fresh, gerr := m.getRun(ctx, last.ID); gerr == nil && fresh.Delivery.Note != "" {
							note = fresh.Delivery.Note
						}
						if strings.Contains(strings.ToLower(note), "conflict") {
							res.Conflict = true
							res.Note = note
							res.Files = conflictFilesFromNote(note)
							return res, nil
						}
						res.Note = note
						return res, err
					}
					if fresh, gerr := m.getRun(ctx, last.ID); gerr == nil {
						res.TargetSHA = fresh.Delivery.TargetSHA
						res.MergeSHA = fresh.Delivery.FinalSHA
						res.Pushed = fresh.Delivery.Pushed
					}
					res.Merged = true
					return res, nil
				}
			}
		}
	}
	return m.mergeLooseBranch(ctx, sp, branch, res)
}

// mergeLooseBranch merges a branch that is not tied to a task delivery into
// the target branch in a temporary detached worktree.
func (m *Module) mergeLooseBranch(ctx context.Context, sp Space, branch string, res HygieneMergeResult) (HygieneMergeResult, error) {
	target := spaceTarget(sp)
	integDir, err := m.integDirFor(ctx, sp)
	if err != nil {
		return res, err
	}
	mu := m.integLock(integDir)
	mu.Lock()
	defer mu.Unlock()

	remote := spaceRemote(sp)
	hasRemote := RemoteExists(ctx, sp.BaseDir, remote)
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
		return res, fmt.Errorf("target branch %s not found", target)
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
		baseSHA = remoteSHA
		mergeLocal = true
	}
	res.TargetSHA = baseSHA
	wt, cleanup, err := addMergeWorktree(ctx, sp.BaseDir, filepath.Dir(integDir), filepath.Base(integDir)+"-hygiene-", baseSHA)
	if err != nil {
		return res, err
	}
	defer cleanup()
	if mergeLocal {
		if _, err := MergeInto(ctx, wt, "refs/heads/"+target, "Merge local "+target+" into "+target); err != nil {
			return res, fmt.Errorf("merge conflict: %w", err)
		}
		if head, herr := HeadSHA(ctx, wt); herr == nil {
			baseSHA = head
		}
	}
	// Verification applies to the combination that would land on the target.
	if strings.TrimSpace(sp.Hooks.Verify) != "" {
		out, _, herr := runHook(ctx, wt, sp.Hooks.Verify)
		if herr != nil {
			res.Note = "verify failed: " + tail(out, 500)
			return res, fmt.Errorf("%s", res.Note)
		}
	}
	msg := "Merge " + branch + " into " + target
	if _, err := runGit(ctx, wt, "merge", "--no-ff", "--no-edit", "-m", msg, "refs/heads/"+branch); err != nil {
		status, _ := runGit(ctx, wt, "status", "--porcelain")
		files := parseConflictFiles(status)
		AbortMerge(ctx, wt)
		note := "merge conflict: " + err.Error()
		if len(files) > 0 {
			note += " (conflicts: " + strings.Join(files, ", ") + ")"
		}
		res.Conflict = true
		res.Files = files
		res.Note = note
		return res, nil
	}
	mergeSHA, err := HeadSHA(ctx, wt)
	if err != nil {
		return res, err
	}
	if sp.AutoPushTarget {
		if _, perr := pushTaskCommit(ctx, sp.BaseDir, remote, target, mergeSHA); perr != nil {
			if lerr := advanceTaskTarget(ctx, sp.BaseDir, target, baseSHA, mergeSHA); lerr != nil {
				return res, fmt.Errorf("push failed: %v; local update failed: %w", perr, lerr)
			}
			res.Merged = true
			res.MergeSHA = mergeSHA
			res.Note = "push failed: " + tail(perr.Error(), 300)
			return res, nil
		}
		_ = SetRemoteTrackingRef(ctx, sp.BaseDir, remote, target, mergeSHA)
		res.Pushed = true
	}
	if err := advanceTaskTarget(ctx, sp.BaseDir, target, baseSHA, mergeSHA); err != nil {
		return res, err
	}
	res.Merged = true
	res.MergeSHA = mergeSHA
	return res, nil
}

func parseConflictFiles(status string) []string {
	seen := map[string]bool{}
	files := []string{}
	for _, line := range splitLines(status) {
		if len(line) < 4 {
			continue
		}
		code := line[:2]
		if code != "UU" && code != "AA" && code != "DD" && code != "AU" && code != "UA" && code != "DU" && code != "UD" {
			continue
		}
		path := strings.TrimSpace(line[3:])
		if path != "" && !seen[path] {
			seen[path] = true
			files = append(files, path)
		}
	}
	return files
}

func conflictFilesFromNote(note string) []string {
	const marker = "(conflicts: "
	i := strings.Index(note, marker)
	if i < 0 {
		return nil
	}
	rest := note[i+len(marker):]
	if j := strings.Index(rest, ")"); j >= 0 {
		rest = rest[:j]
	}
	var files []string
	for _, part := range strings.Split(rest, ";") {
		part = strings.TrimSpace(part)
		if len(part) > 3 {
			part = strings.TrimSpace(part[2:])
		}
		if part != "" {
			files = append(files, part)
		}
	}
	return files
}

// ResolveHygieneConflict queues bot work to resolve a merge conflict for a
// branch while keeping the linked task's ID. When the branch has no task
// record, a new task adopts the branch head as roost/task-<new id>, so the
// normal worktree, delivery and cleanup flow still applies.
func (m *Module) ResolveHygieneConflict(ctx context.Context, spaceID, branch, taskID, note string) (Task, error) {
	if m == nil || m.st == nil {
		return Task{}, ErrNotFound
	}
	if err := validateBranch(branch); err != nil {
		return Task{}, err
	}
	sp, err := m.st.GetSpace(ctx, spaceID)
	if err != nil {
		return Task{}, err
	}
	target := spaceTarget(sp)
	if branch == target {
		return Task{}, ValidationError{Field: "branch", Problem: "must not be the target branch"}
	}
	branchSHA := LocalRefSHA(ctx, sp.BaseDir, branch)
	if branchSHA == "" {
		return Task{}, fmt.Errorf("%w: branch %s not found", ErrNotFound, branch)
	}
	if taskID == "" && strings.HasPrefix(branch, "roost/task-") {
		taskID = strings.TrimPrefix(branch, "roost/task-")
	}
	if taskID != "" {
		task, terr := m.st.GetTask(ctx, taskID)
		if terr == nil && task.SpaceID == sp.ID {
			if task.State == StateQueued || task.State == StateRunning || task.State == StateIntegrating {
				return Task{}, fmt.Errorf("%w: task is already running", ErrConflict)
			}
			runs, rerr := m.st.ListRuns(ctx, task.ID)
			if rerr == nil && len(runs) > 0 {
				run := runs[len(runs)-1]
				if run.Workspace.Kind != "direct" && taskBranchName(&run, task) == branch {
					mu := m.integLock("task:" + task.ID)
					mu.Lock()
					defer mu.Unlock()
					if run.Delivery.Integration != "conflict" {
						run.Delivery.Integration = "conflict"
						run.Delivery.TargetBranch = target
						run.Delivery.Note = strings.TrimSpace(note)
						if run.Delivery.Note == "" {
							run.Delivery.Note = "merge conflict: " + branch + " into " + target
						}
						if err := m.saveRun(ctx, &run); err != nil {
							return Task{}, err
						}
					}
					updated, _, rerr := m.resolveConflict(ctx, task, sp, run)
					if rerr != nil {
						// The old agent session may be gone after a restart or
						// cleanup. Queue the same task with its existing ID and
						// let dispatch start a fresh session on the same branch.
						msg := strings.ToLower(rerr.Error())
						if !strings.Contains(msg, "session") && !strings.Contains(msg, "pane") &&
							!strings.Contains(msg, "socket") && !strings.Contains(msg, "herdr") {
							return Task{}, rerr
						}
						fresh, _, ferr := m.st.followUpWith(ctx, task.ID, buildConflictBody(sp, run), map[string]any{"conflict": true})
						if ferr != nil {
							return Task{}, ferr
						}
						return fresh, nil
					}
					return updated, nil
				}
			}
		} else if terr != nil && !strings.HasPrefix(branch, "roost/task-") {
			// A taskID pointing at another space is ignored; adopt the branch.
			taskID = ""
		}
	}
	// No usable task record: create one that adopts the branch head.
	title := "Resolve merge conflict on " + branch
	if len([]rune(title)) > 200 {
		title = string([]rune(title)[:200])
	}
	created, err := m.st.CreateTask(ctx, Task{
		SpaceID:  sp.ID,
		Title:    title,
		Body:     fmt.Sprintf("Resolve the merge conflict between %s and %s, keeping both sides' intended changes.", branch, target),
		Delivery: "auto",
	})
	if err != nil {
		return Task{}, err
	}
	newBranch := "roost/task-" + created.ID
	if err := CreateBranchAt(ctx, sp.BaseDir, newBranch, branchSHA); err != nil {
		_ = m.st.DeleteTask(ctx, created.ID)
		return Task{}, err
	}
	mu := m.integLock("task:" + created.ID)
	mu.Lock()
	defer mu.Unlock()
	updated, _, err := m.st.followUpWith(ctx, created.ID, buildHygieneConflictBody(sp, branch, note), map[string]any{"conflict": true, "hygiene_branch": branch})
	if err != nil {
		return Task{}, err
	}
	return updated, nil
}

func buildHygieneConflictBody(sp Space, branch, note string) string {
	var b strings.Builder
	target := spaceTarget(sp)
	b.WriteString("The branch ")
	b.WriteString(branch)
	b.WriteString(" could not be merged into ")
	b.WriteString(target)
	b.WriteString(" because of a merge conflict.\n\n")
	if n := strings.TrimSpace(truncateRunes(note, 600)); n != "" {
		b.WriteString("Merge result:\n")
		b.WriteString(n)
		b.WriteString("\n\n")
	}
	b.WriteString("The current branch already contains the work from ")
	b.WriteString(branch)
	b.WriteString(". Merge ")
	b.WriteString(target)
	b.WriteString(" into the current branch, resolve all conflicts while keeping both sides' intended changes, and commit the result. Do not push. Once the merge is complete, stop and give a short summary of what changed.")
	return b.String()
}

// hygieneHandler serves the task hygiene endpoints mounted under /task-hygiene.
func hygieneHandler(st *Store, mod *Module, w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if mod == nil {
		writeError(w, http.StatusNotImplemented, "unsupported", "git hygiene is not available")
		return
	}
	switch {
	case r.URL.Path == "/task-hygiene" || r.URL.Path == "/task-hygiene/":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		report, err := mod.HygieneScan(ctx)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, report)
	case r.URL.Path == "/task-hygiene/merge":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		var req struct {
			SpaceID string `json:"space_id"`
			Branch  string `json:"branch"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		if strings.TrimSpace(req.SpaceID) == "" || strings.TrimSpace(req.Branch) == "" {
			writeError(w, http.StatusBadRequest, "invalid", "space_id and branch are required")
			return
		}
		opCtx, cancel := detachedDeliveryContext(ctx)
		defer cancel()
		res, err := mod.MergeHygieneBranch(opCtx, req.SpaceID, req.Branch)
		if err != nil {
			writeError(w, http.StatusConflict, "conflict", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"result": res})
	case r.URL.Path == "/task-hygiene/resolve_conflict":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		var req struct {
			SpaceID string `json:"space_id"`
			Branch  string `json:"branch"`
			TaskID  string `json:"task_id"`
			Note    string `json:"note"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		if strings.TrimSpace(req.SpaceID) == "" || strings.TrimSpace(req.Branch) == "" {
			writeError(w, http.StatusBadRequest, "invalid", "space_id and branch are required")
			return
		}
		task, err := mod.ResolveHygieneConflict(ctx, req.SpaceID, req.Branch, req.TaskID, req.Note)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task})
	default:
		writeError(w, http.StatusNotFound, "not_found", "unknown path")
	}
}
