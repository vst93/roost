package tasks

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// gitBin is the only binary the tasks module may ever start (ADR-4).
const gitBin = "git"

// RepoInfo is a read-only snapshot of a directory's git state.
type RepoInfo struct {
	IsRepo       bool     `json:"is_repo"`
	Root         string   `json:"root,omitempty"`
	CommonDir    string   `json:"common_dir,omitempty"`
	Branch       string   `json:"branch,omitempty"`
	Branches     []string `json:"branches,omitempty"`
	Remotes      []string `json:"remotes,omitempty"`
	Dirty        bool     `json:"dirty"`
	HasCommits   bool     `json:"has_commits"`
	TargetExists bool     `json:"target_exists"`
	Worktrees    []string `json:"worktrees,omitempty"`
	Uncommitted  []string `json:"uncommitted,omitempty"`
	HasIdentity  bool     `json:"has_identity"`
}

// InitResult reports what an init or preview would do to a directory.
type InitResult struct {
	Info   RepoInfo `json:"info"`
	Files  []string `json:"files"`
	Commit string   `json:"commit,omitempty"`
}

// runGit runs the fixed git binary in dir and returns trimmed stdout. Failures
// carry git's stderr, truncated so no long credential-bearing URL leaks.
func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, gitBin, args...)
	cmd.Dir = dir
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if r := []rune(msg); len(r) > 300 {
			msg = string(r[:300])
		}
		if msg == "" {
			return "", fmt.Errorf("git %s: %w", args[0], err)
		}
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, msg)
	}
	return strings.TrimRight(stdout.String(), "\r\n"), nil
}

func validateRepoDir(dir string) error {
	if dir == "" || !filepath.IsAbs(dir) {
		return ValidationError{Field: "dir", Problem: "must be an absolute path"}
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return ValidationError{Field: "dir", Problem: "must be an existing directory"}
	}
	return nil
}

func validateBranch(branch string) error {
	if branch == "" {
		return ValidationError{Field: "branch", Problem: "must not be empty"}
	}
	if strings.ContainsAny(branch, " \t\r\n") {
		return ValidationError{Field: "branch", Problem: "must not contain whitespace"}
	}
	if strings.HasPrefix(branch, "-") {
		return ValidationError{Field: "branch", Problem: "must not start with -"}
	}
	return nil
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func gitConfigValue(ctx context.Context, dir, key string) string {
	v, err := runGit(ctx, dir, "config", "--get", key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// InspectRepo reports the git state of dir without changing anything.
func InspectRepo(ctx context.Context, dir, targetBranch string) (RepoInfo, error) {
	if err := validateRepoDir(dir); err != nil {
		return RepoInfo{}, err
	}
	if err := validateBranch(targetBranch); err != nil {
		return RepoInfo{}, err
	}
	var info RepoInfo
	root, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return info, nil
	}
	info.IsRepo = true
	info.Root = root

	if common, err := runGit(ctx, dir, "rev-parse", "--git-common-dir"); err == nil && common != "" {
		if !filepath.IsAbs(common) {
			common = filepath.Join(dir, common)
		}
		if abs, err := filepath.Abs(common); err == nil {
			common = abs
		}
		info.CommonDir = common
	}
	if branch, err := runGit(ctx, dir, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		info.Branch = strings.TrimSpace(branch)
	}
	if refs, err := runGit(ctx, dir, "for-each-ref", "--format=%(refname:short)", "refs/heads"); err == nil {
		info.Branches = splitLines(refs)
	}
	for _, b := range info.Branches {
		if b == targetBranch {
			info.TargetExists = true
			break
		}
	}
	if remotes, err := runGit(ctx, dir, "remote"); err == nil {
		info.Remotes = splitLines(remotes)
	}
	if status, err := runGit(ctx, dir, "status", "--porcelain"); err == nil {
		lines := splitLines(status)
		info.Dirty = len(lines) > 0
		for _, line := range lines {
			if len(info.Uncommitted) >= 50 {
				break
			}
			path := line
			if len(line) > 3 {
				path = strings.TrimSpace(line[3:])
			}
			info.Uncommitted = append(info.Uncommitted, path)
		}
	}
	if _, err := runGit(ctx, dir, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		info.HasCommits = true
	}
	if wt, err := runGit(ctx, dir, "worktree", "list", "--porcelain"); err == nil {
		for _, line := range splitLines(wt) {
			if strings.HasPrefix(line, "worktree ") {
				info.Worktrees = append(info.Worktrees, strings.TrimSpace(strings.TrimPrefix(line, "worktree ")))
			}
		}
	}
	info.HasIdentity = gitConfigValue(ctx, dir, "user.name") != "" &&
		gitConfigValue(ctx, dir, "user.email") != ""
	return info, nil
}

// parseDryRunFiles turns `git add -A --dry-run` output into relative paths.
func parseDryRunFiles(out string) []string {
	files := []string{}
	for _, line := range splitLines(out) {
		if len(files) >= 200 {
			break
		}
		path := line
		if i := strings.IndexByte(line, '\''); i >= 0 {
			path = strings.TrimSuffix(line[i+1:], "'")
		} else if j := strings.IndexByte(line, ' '); j >= 0 {
			path = line[j+1:]
		}
		path = strings.TrimSpace(path)
		if path != "" {
			files = append(files, path)
		}
	}
	return files
}

// InitRepo bootstraps a git repository in dir (when needed) and optionally
// makes the initial commit. An existing repository is never re-initialized,
// and its existing commits are never amended or added to.
func InitRepo(ctx context.Context, dir, branch, name, email string, commit bool) (InitResult, error) {
	var res InitResult
	res.Files = []string{}
	if err := validateRepoDir(dir); err != nil {
		return res, err
	}
	if err := validateBranch(branch); err != nil {
		return res, err
	}

	_, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	existed := err == nil
	if !existed {
		if _, err := runGit(ctx, dir, "init", "-b", branch); err != nil {
			return res, err
		}
	}

	name = strings.TrimSpace(name)
	email = strings.TrimSpace(email)
	if name != "" {
		if _, err := runGit(ctx, dir, "config", "--local", "user.name", name); err != nil {
			return res, err
		}
	}
	if email != "" {
		if _, err := runGit(ctx, dir, "config", "--local", "user.email", email); err != nil {
			return res, err
		}
	}

	info, err := InspectRepo(ctx, dir, branch)
	if err != nil {
		return res, err
	}

	dryRun, err := runGit(ctx, dir, "add", "-A", "--dry-run")
	if err != nil {
		return res, err
	}
	res.Files = parseDryRunFiles(dryRun)

	if commit {
		if existed && info.HasCommits {
			return res, ValidationError{Field: "dir", Problem: "repository already has commits"}
		}
		if !info.HasIdentity {
			return res, ValidationError{Field: "identity", Problem: "user.name and user.email are not configured"}
		}
		if _, err := runGit(ctx, dir, "add", "-A"); err != nil {
			return res, err
		}
		if _, err := runGit(ctx, dir, "commit", "-m", "Initial commit"); err != nil {
			return res, err
		}
		sha, err := runGit(ctx, dir, "rev-parse", "HEAD")
		if err != nil {
			return res, err
		}
		res.Commit = sha
		if info, err = InspectRepo(ctx, dir, branch); err != nil {
			return res, err
		}
	}
	res.Info = info
	return res, nil
}

// CreateWorktree adds a new branch checked out at path from baseRef and returns
// the branch's starting commit. An existing branch is never reused, and path
// must be absent or an empty directory.
func CreateWorktree(ctx context.Context, repoDir, path, branch, baseRef string) (string, error) {
	if err := validateBranch(branch); err != nil {
		return "", err
	}
	if path == "" {
		return "", ValidationError{Field: "path", Problem: "must not be empty"}
	}
	info, err := os.Stat(path)
	switch {
	case err == nil:
		if !info.IsDir() {
			return "", ValidationError{Field: "path", Problem: "already exists and is not a directory"}
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return "", err
		}
		if len(entries) > 0 {
			return "", ValidationError{Field: "path", Problem: "directory is not empty"}
		}
	case !os.IsNotExist(err):
		return "", err
	}
	if HasBranch(ctx, repoDir, branch) {
		return "", ValidationError{Field: "branch", Problem: "branch already exists"}
	}
	if baseRef == "" {
		baseRef = "HEAD"
	}
	if _, err := runGit(ctx, repoDir, "worktree", "add", "-b", branch, path, baseRef); err != nil {
		return "", err
	}
	return HeadSHA(ctx, path)
}

// RemoveWorktree removes a clean worktree (never forced) and prunes stale
// worktree metadata. Uncommitted or untracked files make git refuse.
func RemoveWorktree(ctx context.Context, repoDir, path string) error {
	if path == "" {
		return ValidationError{Field: "path", Problem: "must not be empty"}
	}
	if _, err := runGit(ctx, repoDir, "worktree", "remove", path); err != nil {
		return err
	}
	if _, err := runGit(ctx, repoDir, "worktree", "prune"); err != nil {
		return err
	}
	return nil
}

// HeadSHA returns the commit checked out at dir.
func HeadSHA(ctx context.Context, dir string) (string, error) {
	return runGit(ctx, dir, "rev-parse", "HEAD")
}

// CommitAll stages everything in dir and commits it when anything changed.
// The repository's configured identity and hooks are used as-is.
func CommitAll(ctx context.Context, dir, message string) (string, bool, error) {
	if _, err := runGit(ctx, dir, "add", "-A"); err != nil {
		return "", false, err
	}
	status, err := runGit(ctx, dir, "status", "--porcelain")
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(status) == "" {
		return "", false, nil
	}
	if _, err := runGit(ctx, dir, "commit", "-m", message); err != nil {
		return "", false, err
	}
	sha, err := HeadSHA(ctx, dir)
	if err != nil {
		return "", false, err
	}
	return sha, true, nil
}

// HasBranch reports whether repoDir has a local branch of that name.
func HasBranch(ctx context.Context, repoDir, branch string) bool {
	if err := validateBranch(branch); err != nil {
		return false
	}
	_, err := runGit(ctx, repoDir, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}
