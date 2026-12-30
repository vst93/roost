package tasks

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ChangeFile is one changed file of a task run.
type ChangeFile struct {
	Path      string `json:"path"`
	Status    string `json:"status"` // "A"|"M"|"D"|"R"|"?"
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// ChangeCommit is one commit of a task run since its base.
type ChangeCommit struct {
	SHA     string    `json:"sha"`
	Subject string    `json:"subject"`
	Author  string    `json:"author"`
	At      time.Time `json:"at"`
}

// TaskChanges reports what the latest run of a task changed.
type TaskChanges struct {
	Git         bool           `json:"git"`
	Branch      string         `json:"branch,omitempty"`
	BaseSHA     string         `json:"base_sha,omitempty"`
	HeadSHA     string         `json:"head_sha,omitempty"`
	Integration string         `json:"integration,omitempty"`
	Worktree    string         `json:"worktree,omitempty"`
	Files       []ChangeFile   `json:"files"`
	Commits     []ChangeCommit `json:"commits"`
	Truncated   bool           `json:"truncated"`
	Note        string         `json:"note,omitempty"`
}

const (
	artifactGitTimeout = 5 * time.Second
	maxChangeFiles     = 100
	maxChangeCommits   = 20
	maxPatchBytes      = 64 * 1024
)

// artifactGit runs one read-only git command bounded by artifactGitTimeout.
func artifactGit(ctx context.Context, dir string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, artifactGitTimeout)
	defer cancel()
	return runGit(cctx, dir, args...)
}

// latestRun returns the most recent run of a task, or nil when it has none.
func (m *Module) latestRun(ctx context.Context, taskID string) (*Run, error) {
	runs, err := m.st.ListRuns(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if len(runs) == 0 {
		return nil, nil
	}
	run := runs[len(runs)-1]
	return &run, nil
}

// changesContext resolves the directory and base SHA to diff for a task.
func (m *Module) changesContext(ctx context.Context, t Task, sp Space) (dir, base string, run *Run, err error) {
	run, err = m.latestRun(ctx, t.ID)
	if err != nil {
		return "", "", nil, err
	}
	dir, base, err = m.changesDirBase(ctx, t, sp, run)
	if err != nil {
		return "", "", run, err
	}
	return dir, base, run, nil
}

// changesDirBase resolves the directory and base SHA for an already-loaded run.
func (m *Module) changesDirBase(ctx context.Context, t Task, sp Space, run *Run) (dir, base string, err error) {
	dir = sp.BaseDir
	if run != nil {
		if run.Workspace.Path != "" {
			dir = run.Workspace.Path
		}
		base = run.Workspace.BaseSHA
	}
	if base == "" {
		target := spaceTarget(sp)
		if target != "" {
			if out, merr := artifactGit(ctx, dir, "merge-base", "HEAD", target); merr == nil {
				base = strings.TrimSpace(out)
			}
		}
	}
	if base == "" {
		if out, herr := artifactGit(ctx, dir, "rev-parse", "HEAD"); herr == nil {
			base = strings.TrimSpace(out)
		}
	}
	return dir, base, nil
}

// parseNumstat parses `git diff --numstat -z` output into files. Rename
// records carry an empty path followed by the old and new paths.
func parseNumstat(out string) []ChangeFile {
	tokens := strings.Split(out, "\x00")
	files := []ChangeFile{}
	for i := 0; i < len(tokens); {
		tok := tokens[i]
		if tok == "" {
			i++
			continue
		}
		parts := strings.SplitN(tok, "\t", 3)
		if len(parts) < 3 {
			i++
			continue
		}
		f := ChangeFile{Status: "?"}
		f.Additions, _ = strconv.Atoi(parts[0])
		f.Deletions, _ = strconv.Atoi(parts[1])
		if parts[2] == "" {
			// Rename or copy: next two tokens are old and new path.
			if i+2 >= len(tokens) {
				break
			}
			f.Path = tokens[i+2]
			i += 3
		} else {
			f.Path = parts[2]
			i++
		}
		if f.Path != "" {
			files = append(files, f)
		}
	}
	return files
}

// parseNameStatus parses `git diff --name-status -z` into path → status code.
func parseNameStatus(out string) map[string]string {
	tokens := strings.Split(out, "\x00")
	status := map[string]string{}
	for i := 0; i < len(tokens); {
		tok := tokens[i]
		if tok == "" {
			i++
			continue
		}
		code := tok[:1]
		i++
		var path string
		if code == "R" || code == "C" {
			if i+1 >= len(tokens) {
				break
			}
			path = tokens[i+1]
			i += 2
		} else {
			if i >= len(tokens) {
				break
			}
			path = tokens[i]
			i++
		}
		if path != "" {
			if code == "C" {
				code = "?"
			}
			status[path] = code
		}
	}
	return status
}

// parseCommits parses `git log --format=%H%x1f%s%x1f%an%x1f%aI` output.
func parseCommits(out string) []ChangeCommit {
	commits := []ChangeCommit{}
	for _, line := range splitLines(out) {
		parts := strings.Split(line, "\x1f")
		if len(parts) < 4 {
			continue
		}
		at, _ := time.Parse(time.RFC3339, parts[3])
		commits = append(commits, ChangeCommit{SHA: parts[0], Subject: parts[1], Author: parts[2], At: at})
	}
	return commits
}

// taskChanges reports the files and commits produced by the latest run of a
// task relative to its base commit. A non-git workdir is not an error.
func (m *Module) taskChanges(ctx context.Context, t Task, sp Space) (TaskChanges, error) {
	changes := TaskChanges{Files: []ChangeFile{}, Commits: []ChangeCommit{}}
	dir, base, run, err := m.changesContext(ctx, t, sp)
	if err != nil {
		return changes, err
	}
	if out, gerr := artifactGit(ctx, dir, "rev-parse", "--is-inside-work-tree"); gerr != nil || strings.TrimSpace(out) != "true" {
		changes.Git = false
		changes.Integration = "not_applicable"
		changes.Note = "not a git repository"
		return changes, nil
	}
	changes.Git = true
	if run != nil {
		changes.Branch = run.Workspace.Branch
		changes.Integration = run.Delivery.Integration
		changes.Worktree = run.Workspace.Path
	}
	changes.BaseSHA = base
	if head, herr := artifactGit(ctx, dir, "rev-parse", "HEAD"); herr == nil {
		changes.HeadSHA = strings.TrimSpace(head)
	}

	var numstat, nameStatus string
	if base != "" {
		numstat, _ = artifactGit(ctx, dir, "diff", "--numstat", "-z", base)
		nameStatus, _ = artifactGit(ctx, dir, "diff", "--name-status", "-z", base)
		if numstat == "" {
			numstat, _ = artifactGit(ctx, dir, "diff", "--numstat", "-z", base+"..HEAD")
			nameStatus, _ = artifactGit(ctx, dir, "diff", "--name-status", "-z", base+"..HEAD")
		}
	} else {
		numstat, _ = artifactGit(ctx, dir, "diff", "--numstat", "-z", "HEAD")
		nameStatus, _ = artifactGit(ctx, dir, "diff", "--name-status", "-z", "HEAD")
	}

	statuses := parseNameStatus(nameStatus)
	for _, f := range parseNumstat(numstat) {
		if len(changes.Files) >= maxChangeFiles {
			changes.Truncated = true
			break
		}
		if s, ok := statuses[f.Path]; ok {
			f.Status = s
		}
		changes.Files = append(changes.Files, f)
	}

	var logOut string
	if base != "" {
		logOut, _ = artifactGit(ctx, dir, "log", "--format=%H%x1f%s%x1f%an%x1f%aI", "-n", strconv.Itoa(maxChangeCommits), base+"..HEAD")
	} else {
		logOut, _ = artifactGit(ctx, dir, "log", "--format=%H%x1f%s%x1f%an%x1f%aI", "-n", strconv.Itoa(maxChangeCommits), "HEAD")
	}
	changes.Commits = parseCommits(logOut)
	return changes, nil
}

// annotateTaskChanges fills Task.HasChanges for a listed page of tasks when
// artifacts are available. Spaces are read once and tasks are checked with a
// small worker pool so one large list does not run its git checks serially.
func (m *Module) annotateTaskChanges(ctx context.Context, st *Store, list []Task) {
	if m == nil || len(list) == 0 {
		return
	}
	spaces := make(map[string]Space)
	for _, t := range list {
		if _, ok := spaces[t.SpaceID]; ok {
			continue
		}
		sp, err := st.GetSpace(ctx, t.SpaceID)
		if err == nil {
			spaces[t.SpaceID] = sp
		}
	}
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range list {
		sp, ok := spaces[list[i].SpaceID]
		if !ok {
			continue
		}
		i, t := i, list[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			list[i].HasChanges = m.taskHasFileChanges(ctx, t, sp)
		}()
	}
	wg.Wait()
}

// taskHasFileChanges reports whether the latest run of t changed any files
// relative to its base. Runs without a workspace or a git repository report
// false. Idle tasks reuse a cached answer until their revision or run changes;
// active tasks are checked live so edits appear as the agent works.
func (m *Module) taskHasFileChanges(ctx context.Context, t Task, sp Space) bool {
	run, err := m.latestRun(ctx, t.ID)
	if err != nil || run == nil {
		return false
	}
	key := strconv.FormatInt(t.Revision, 10) + "|" + string(t.State) + "|" +
		run.ID + "|" + string(run.State) + "|" + run.Phase + "|" +
		strconv.FormatInt(run.UpdatedAt.UnixNano(), 10)
	active := t.State == StateRunning || t.State == StateIntegrating ||
		run.State == RunStarting || run.State == RunRunning
	if !active {
		m.changesMu.Lock()
		cached, ok := m.changeChecks[t.ID]
		m.changesMu.Unlock()
		if ok && cached.key == key {
			return cached.has
		}
	}
	has := false
	if dir, base, err := m.changesDirBase(ctx, t, sp, run); err == nil {
		if out, gerr := artifactGit(ctx, dir, "rev-parse", "--is-inside-work-tree"); gerr == nil && strings.TrimSpace(out) == "true" {
			if base != "" {
				if out, _ := artifactGit(ctx, dir, "diff", "--name-only", "-z", base); out != "" {
					has = true
				} else if out, _ := artifactGit(ctx, dir, "diff", "--name-only", "-z", base+"..HEAD"); out != "" {
					has = true
				}
			} else if out, _ := artifactGit(ctx, dir, "diff", "--name-only", "-z", "HEAD"); out != "" {
				has = true
			}
		}
	}
	m.changesMu.Lock()
	if m.changeChecks == nil {
		m.changeChecks = map[string]changeCheck{}
	}
	m.changeChecks[t.ID] = changeCheck{key: key, has: has}
	m.changesMu.Unlock()
	return has
}

// safeRelativePath reports whether p is a relative path with no parent
// traversal or absolute prefix.
func safeRelativePath(p string) bool {
	if p == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") {
		return false
	}
	if strings.ContainsRune(p, 0) {
		return false
	}
	for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return false
		}
	}
	return true
}

// taskPatch returns the unified diff of one changed file of a task. Only paths
// reported by taskChanges are accepted.
func (m *Module) taskPatch(ctx context.Context, id, path string) (string, error) {
	if !safeRelativePath(path) {
		return "", ValidationError{Field: "path", Problem: "must be a relative path inside the task files"}
	}
	t, err := m.st.GetTask(ctx, id)
	if err != nil {
		return "", err
	}
	sp, err := m.st.GetSpace(ctx, t.SpaceID)
	if err != nil {
		return "", err
	}
	changes, err := m.taskChanges(ctx, t, sp)
	if err != nil {
		return "", err
	}
	found := false
	for _, f := range changes.Files {
		if f.Path == path {
			found = true
			break
		}
	}
	if !found {
		return "", ValidationError{Field: "path", Problem: "not in the task's changed files"}
	}
	dir, base, _, err := m.changesContext(ctx, t, sp)
	if err != nil {
		return "", err
	}
	var out string
	if base != "" {
		out, _ = artifactGit(ctx, dir, "diff", base, "--", path)
		if strings.TrimSpace(out) == "" {
			out, _ = artifactGit(ctx, dir, "diff", base+"..HEAD", "--", path)
		}
	} else {
		out, _ = artifactGit(ctx, dir, "diff", "HEAD", "--", path)
	}
	if strings.TrimSpace(out) == "" {
		return "", nil
	}
	if len(out) > maxPatchBytes {
		out = out[:maxPatchBytes] + "\n... (truncated)"
	}
	return out, nil
}
