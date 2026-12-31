package tasks

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// gitBin is the only binary the tasks module may ever start (ADR-4).
const gitBin = "git"

// Git calls must never hang the integration lock forever. Local operations
// get a generous ceiling and network operations a shorter one; tests may
// shorten these to exercise cancellation.
var (
	gitCommandTimeout = 5 * time.Minute
	gitNetworkTimeout = 2 * time.Minute
)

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
	cctx, cancel := context.WithTimeout(ctx, gitCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, gitBin, args...)
	cmd.Dir = dir
	// Never let git wait on a credential prompt in the daemon, and do not let
	// a surviving grandchild keep Wait blocked after cancellation.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.WaitDelay = 3 * time.Second
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if cctx.Err() != nil {
			return "", fmt.Errorf("git %s: %w", args[0], cctx.Err())
		}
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
	if targetBranch != "" {
		if err := validateBranch(targetBranch); err != nil {
			return RepoInfo{}, err
		}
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
	if refs, err := runGit(ctx, dir, "for-each-ref", "--format=%(refname:short)", "refs/remotes/origin"); err == nil {
		seen := make(map[string]bool, len(info.Branches))
		for _, b := range info.Branches {
			seen[b] = true
		}
		for _, b := range splitLines(refs) {
			local := strings.TrimPrefix(b, "origin/")
			if local == "HEAD" || local == "" || seen[local] {
				continue
			}
			seen[local] = true
			info.Branches = append(info.Branches, local)
		}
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

// CreateWorktree ensures branch is checked out at path and returns its HEAD
// commit. An existing worktree on that branch or an existing branch is reused
// so retries after partial setup continue instead of failing; only a missing
// branch is created from baseRef. path must be absent, an empty directory, or
// already a worktree on branch.
func CreateWorktree(ctx context.Context, repoDir, path, branch, baseRef string) (string, error) {
	sha, _, err := EnsureWorktree(ctx, repoDir, path, branch, baseRef)
	return sha, err
}

// EnsureWorktree makes path a worktree checked out on branch and reports
// whether existing worktree/branch state was reused. A path already checked
// out on branch is left untouched, including any uncommitted work; a missing
// worktree for an existing branch is added from that branch; otherwise a new
// branch is created from baseRef.
func EnsureWorktree(ctx context.Context, repoDir, path, branch, baseRef string) (string, bool, error) {
	if err := validateBranch(branch); err != nil {
		return "", false, err
	}
	if path == "" {
		return "", false, ValidationError{Field: "path", Problem: "must not be empty"}
	}
	if WorktreeValid(ctx, path) {
		cur, err := worktreeBranch(ctx, path)
		if err == nil && cur == branch {
			sha, err := HeadSHA(ctx, path)
			return sha, true, err
		}
		problem := "worktree is detached"
		if err == nil && cur != "" {
			problem = "worktree is on " + cur
		}
		return "", false, ValidationError{Field: "path", Problem: problem + ", want " + branch}
	}
	info, err := os.Stat(path)
	switch {
	case err == nil:
		if !info.IsDir() {
			return "", false, ValidationError{Field: "path", Problem: "already exists and is not a directory"}
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return "", false, err
		}
		if len(entries) > 0 {
			return "", false, ValidationError{Field: "path", Problem: "directory is not empty"}
		}
	case !os.IsNotExist(err):
		return "", false, err
	}
	addWorktree := func(args ...string) error {
		full := append([]string{"worktree", "add"}, args...)
		if _, err := runGit(ctx, repoDir, full...); err == nil {
			return nil
		}
		// A vanished worktree can leave a stale, locked registration that
		// blocks checking out the branch at path. unlock+prune may not be
		// enough for this state, so retry with double -f to overwrite the
		// stale registration as the git error message suggests.
		_, _ = runGit(ctx, repoDir, "worktree", "unlock", path)
		_, _ = runGit(ctx, repoDir, "worktree", "prune")
		fullForce := append([]string{"worktree", "add", "-f", "-f"}, args...)
		if _, retryErr := runGit(ctx, repoDir, fullForce...); retryErr != nil {
			return retryErr
		}
		return nil
	}
	if HasBranch(ctx, repoDir, branch) {
		if err := addWorktree(path, branch); err != nil {
			return "", false, err
		}
		sha, err := HeadSHA(ctx, path)
		return sha, true, err
	}
	if baseRef == "" {
		baseRef = "HEAD"
	}
	if err := addWorktree("-b", branch, path, baseRef); err != nil {
		// A failed add can still leave the new branch behind; reuse it on
		// retry instead of asking git to create it a second time.
		if HasBranch(ctx, repoDir, branch) {
			if retryErr := addWorktree(path, branch); retryErr == nil {
				sha, herr := HeadSHA(ctx, path)
				return sha, false, herr
			}
		}
		return "", false, err
	}
	sha, err := HeadSHA(ctx, path)
	return sha, false, err
}

// worktreeBranch reports the branch checked out at path, empty when detached.
func worktreeBranch(ctx context.Context, path string) (string, error) {
	out, err := runGit(ctx, path, "symbolic-ref", "--short", "-q", "HEAD")
	return strings.TrimSpace(out), err
}

// worktreeOnBranch reports whether path is a valid worktree checked out on
// branch.
func worktreeOnBranch(ctx context.Context, path, branch string) bool {
	if !WorktreeValid(ctx, path) {
		return false
	}
	cur, err := worktreeBranch(ctx, path)
	return err == nil && cur == branch
}

// WorktreeValid reports whether path exists and is inside a git worktree.
func WorktreeValid(ctx context.Context, path string) bool {
	if path == "" {
		return false
	}
	if _, err := os.Stat(path); err != nil {
		return false
	}
	out, err := runGit(ctx, path, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

// ForceRemoveWorktree removes a worktree even with uncommitted or untracked
// changes, falling back to deleting the directory, and prunes stale metadata.
func ForceRemoveWorktree(ctx context.Context, repoDir, path string) error {
	if path == "" {
		return ValidationError{Field: "path", Problem: "must not be empty"}
	}
	_, rmErr := runGit(ctx, repoDir, "worktree", "remove", "--force", path)
	if rmErr != nil {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	_, pruneErr := runGit(ctx, repoDir, "worktree", "prune")
	if rmErr != nil && pruneErr != nil {
		return pruneErr
	}
	return nil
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

// CommitExists reports whether repoDir has the commit named by ref.
func CommitExists(ctx context.Context, repoDir, ref string) bool {
	if strings.TrimSpace(ref) == "" {
		return false
	}
	_, err := runGit(ctx, repoDir, "cat-file", "-e", ref+"^{commit}")
	return err == nil
}

// CreateBranchAt creates branch at commit when it does not exist yet.
func CreateBranchAt(ctx context.Context, repoDir, branch, commit string) error {
	if err := validateBranch(branch); err != nil {
		return err
	}
	if HasBranch(ctx, repoDir, branch) {
		return nil
	}
	if !CommitExists(ctx, repoDir, commit) {
		return fmt.Errorf("commit %s does not exist", commit)
	}
	_, err := runGit(ctx, repoDir, "branch", branch, commit)
	return err
}

// HasBranch reports whether repoDir has a local branch of that name.
func HasBranch(ctx context.Context, repoDir, branch string) bool {
	if err := validateBranch(branch); err != nil {
		return false
	}
	_, err := runGit(ctx, repoDir, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// TargetRef resolves target to origin/<target> when that remote-tracking ref
// exists, else to the local <target>. It never touches the network.
func TargetRef(ctx context.Context, repoDir, target string) string {
	if validateBranch(target) != nil {
		return target
	}
	remote := "origin/" + target
	if _, err := runGit(ctx, repoDir, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote); err == nil {
		return remote
	}
	return target
}

// RemoteExists reports whether repoDir has a remote named remote.
func RemoteExists(ctx context.Context, repoDir, remote string) bool {
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return false
	}
	_, err := runGit(ctx, repoDir, "remote", "get-url", remote)
	return err == nil
}

// FetchBranch fetches remote's branch into the matching remote-tracking ref
// and returns the fetched commit. It never touches a working tree.
func FetchBranch(ctx context.Context, repoDir, remote, branch string) (string, error) {
	if err := validateBranch(branch); err != nil {
		return "", err
	}
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return "", fmt.Errorf("remote: must not be empty")
	}
	refspec := "+refs/heads/" + branch + ":refs/remotes/" + remote + "/" + branch
	nctx, cancel := context.WithTimeout(ctx, gitNetworkTimeout)
	defer cancel()
	if _, err := runGit(nctx, repoDir, "fetch", "--no-tags", "--quiet", remote, refspec); err != nil {
		return "", err
	}
	sha, err := runGit(ctx, repoDir, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote+"/"+branch)
	return strings.TrimSpace(sha), err
}

// LocalRefSHA returns refs/heads/<branch>, or "" when the branch is absent.
func LocalRefSHA(ctx context.Context, repoDir, branch string) string {
	if validateBranch(branch) != nil {
		return ""
	}
	sha, err := runGit(ctx, repoDir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(sha)
}

// RemoteRefSHA returns refs/remotes/<remote>/<branch>, or "" when it is absent.
func RemoteRefSHA(ctx context.Context, repoDir, remote, branch string) string {
	remote = strings.TrimSpace(remote)
	if validateBranch(branch) != nil || remote == "" {
		return ""
	}
	sha, err := runGit(ctx, repoDir, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote+"/"+branch)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(sha)
}

// SetRemoteTrackingRef updates refs/remotes/<remote>/<branch> locally after a
// successful push so later integrations start from the pushed commit.
func SetRemoteTrackingRef(ctx context.Context, repoDir, remote, branch, sha string) error {
	if err := validateBranch(branch); err != nil {
		return err
	}
	_, err := runGit(ctx, repoDir, "update-ref", "refs/remotes/"+remote+"/"+branch, sha)
	return err
}

// EnsureIntegrationWorktree makes path a worktree of repoDir checked out on an
// existing branch. A path that already is that worktree on that branch is fine;
// a path that exists for any other reason is an error and is never removed.
func EnsureIntegrationWorktree(ctx context.Context, repoDir, path, branch string) error {
	if err := validateBranch(branch); err != nil {
		return err
	}
	if path == "" {
		return ValidationError{Field: "path", Problem: "must not be empty"}
	}
	if info, err := os.Stat(path); err == nil {
		if !info.IsDir() {
			return ValidationError{Field: "path", Problem: "exists and is not a directory"}
		}
		cur, err := runGit(ctx, path, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return ValidationError{Field: "path", Problem: "exists and is not a git worktree"}
		}
		if strings.TrimSpace(cur) != branch {
			return ValidationError{Field: "path", Problem: "worktree is on " + strings.TrimSpace(cur) + ", want " + branch}
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if !HasBranch(ctx, repoDir, branch) {
		return ValidationError{Field: "branch", Problem: "does not exist"}
	}
	_, err := runGit(ctx, repoDir, "worktree", "add", path, branch)
	return err
}

// AbortMerge aborts an in-progress merge in dir; errors are ignored because
// the caller is already on a failure path.
func AbortMerge(ctx context.Context, dir string) {
	_, _ = runGit(ctx, dir, "merge", "--abort")
}

// MergeInto merges sourceRef into the branch checked out at dir with a merge
// commit. On conflict or failure the merge is aborted and the error names the
// conflicted files (first 20 porcelain lines). On success it returns the new
// HEAD sha.
func MergeInto(ctx context.Context, dir, sourceRef, message string) (string, error) {
	if strings.TrimSpace(message) == "" {
		message = "Merge " + sourceRef
	}
	if _, err := runGit(ctx, dir, "merge", "--no-ff", "--no-edit", "-m", message, sourceRef); err != nil {
		status, _ := runGit(ctx, dir, "status", "--porcelain")
		lines := splitLines(status)
		if len(lines) > 20 {
			lines = lines[:20]
		}
		AbortMerge(ctx, dir)
		if len(lines) > 0 {
			return "", fmt.Errorf("%w (conflicts: %s)", err, strings.Join(lines, "; "))
		}
		return "", err
	}
	return HeadSHA(ctx, dir)
}

// IsAncestor reports whether ancestor is reachable from descendant in dir. A
// non-zero exit is an answer ("no"), not a failure.
func IsAncestor(ctx context.Context, dir, ancestor, descendant string) bool {
	_, err := runGit(ctx, dir, "merge-base", "--is-ancestor", ancestor, descendant)
	return err == nil
}

// FastForwardRef moves refs/heads/<branch> to sha only when sha descends from
// the branch's current commit. It uses a compare-and-swap update-ref and never
// touches any working tree.
func FastForwardRef(ctx context.Context, repoDir, branch, sha string) error {
	if err := validateBranch(branch); err != nil {
		return err
	}
	old, err := runGit(ctx, repoDir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err != nil {
		return fmt.Errorf("branch %s: %w", branch, err)
	}
	if !IsAncestor(ctx, repoDir, old, sha) {
		return fmt.Errorf("not a fast-forward: %s is not an ancestor of %s", old, sha)
	}
	_, err = runGit(ctx, repoDir, "update-ref", "refs/heads/"+branch, sha, old)
	return err
}

// BranchCheckout reports which worktree of repoDir has branch checked out, its
// path, and whether that worktree has uncommitted or untracked changes. The
// main worktree counts too.
func BranchCheckout(ctx context.Context, repoDir, branch string) (string, bool, bool) {
	path, dirty, err := branchCheckout(ctx, repoDir, branch)
	return path, dirty, err == nil && path != ""
}

func branchCheckout(ctx context.Context, repoDir, branch string) (string, bool, error) {
	if err := validateBranch(branch); err != nil {
		return "", false, err
	}
	out, err := runGit(ctx, repoDir, "worktree", "list", "--porcelain")
	if err != nil {
		return "", false, err
	}
	want := "refs/heads/" + branch
	var cur string
	for _, line := range splitLines(out) {
		switch {
		case strings.HasPrefix(line, "worktree "):
			cur = strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
		case strings.TrimSpace(line) == "branch "+want:
			if cur == "" {
				return "", false, fmt.Errorf("missing worktree path for %s", branch)
			}
			status, err := runGit(ctx, cur, "status", "--porcelain")
			return cur, strings.TrimSpace(status) != "", err
		}
	}
	return "", false, nil
}

// ResetHard moves dir's HEAD, index and worktree to sha, discarding any
// uncommitted or staged leftovers.
func ResetHard(ctx context.Context, dir, sha string) error {
	_, err := runGit(ctx, dir, "reset", "--hard", sha)
	return err
}

// DeleteBranch deletes a local branch once it is merged into the local target
// branch, regardless of remote-tracking refs. Merged status is judged against
// the local target only; when the target branch is absent, git's safe delete
// decides. An unmerged branch is left alone as an error; a missing branch is
// already deleted.
func DeleteBranch(ctx context.Context, repoDir, branch, target string) error {
	if err := validateBranch(branch); err != nil {
		return err
	}
	if !HasBranch(ctx, repoDir, branch) {
		return nil
	}
	if validateBranch(target) == nil && HasBranch(ctx, repoDir, target) {
		if !IsAncestor(ctx, repoDir, "refs/heads/"+branch, "refs/heads/"+target) {
			return fmt.Errorf("branch %s is not merged into local %s", branch, target)
		}
		_, err := runGit(ctx, repoDir, "branch", "-D", branch)
		return err
	}
	_, err := runGit(ctx, repoDir, "branch", "-d", branch)
	return err
}

// DeleteBranchForce deletes a roost-owned task branch whose work is being
// discarded (delivery none, canceled runs, no-change runs).
func DeleteBranchForce(ctx context.Context, repoDir, branch string) error {
	if err := validateBranch(branch); err != nil {
		return err
	}
	if !HasBranch(ctx, repoDir, branch) {
		return nil
	}
	_, err := runGit(ctx, repoDir, "branch", "-D", branch)
	return err
}

// EnsureDetachedWorktree makes path a detached worktree of repoDir at sha.
// A missing path is added; an existing path is checked out detached at sha and
// failures are returned as-is (an unrelated directory is never removed).
// Finally path is reset hard to sha so any leftover state is cleared.
func EnsureDetachedWorktree(ctx context.Context, repoDir, path, sha string) error {
	if path == "" {
		return ValidationError{Field: "path", Problem: "must not be empty"}
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if _, err := runGit(ctx, repoDir, "worktree", "add", "--detach", path, sha); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		if _, err := runGit(ctx, path, "checkout", "--detach", "--quiet", sha); err != nil {
			return err
		}
	}
	return ResetHard(ctx, path, sha)
}

// PushBranch pushes branch to remote without force and returns the trimmed
// summary output. Failures come back as-is, truncated to 300 characters.
func PushBranch(ctx context.Context, repoDir, remote, branch string) (string, error) {
	return pushTaskCommit(ctx, repoDir, remote, branch, "")
}

func pushTaskCommit(ctx context.Context, repoDir, remote, branch, sha string) (string, error) {
	if strings.TrimSpace(remote) == "" {
		remote = "origin"
	}
	if err := validateBranch(branch); err != nil {
		return "", err
	}
	refspec := branch
	if sha != "" {
		// A concurrent local commit must not be included in this delivery.
		refspec = sha + ":refs/heads/" + branch
	}
	nctx, cancel := context.WithTimeout(ctx, gitNetworkTimeout)
	defer cancel()
	out, err := runGit(nctx, repoDir, "push", "--", remote, refspec)
	if err != nil {
		msg := []rune(err.Error())
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return "", fmt.Errorf("%s", string(msg))
	}
	return strings.TrimSpace(out), nil
}

// DirEntry is one subdirectory offered by the directory browser.
type DirEntry struct {
	Name   string `json:"name"`
	IsRepo bool   `json:"is_repo"`
}

// DirListing is the response of the directory browser.
type DirListing struct {
	Dir     string     `json:"dir"`
	Parent  string     `json:"parent,omitempty"`
	Entries []DirEntry `json:"entries"`
}

// ListDirs lists the subdirectories of dir (default: the user's home). Hidden
// entries (leading dot) are skipped. IsRepo marks a child containing .git.
func ListDirs(ctx context.Context, dir string) (DirListing, error) {
	if err := ctx.Err(); err != nil {
		return DirListing{}, err
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return DirListing{}, ValidationError{Field: "dir", Problem: "cannot determine home directory"}
		}
		dir = home
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return DirListing{}, ValidationError{Field: "dir", Problem: "must be an existing directory"}
	}
	dir = filepath.Clean(abs)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return DirListing{}, ValidationError{Field: "dir", Problem: "must be an existing directory"}
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		return DirListing{}, ValidationError{Field: "dir", Problem: "cannot read directory: " + err.Error()}
	}
	listing := DirListing{Dir: dir, Entries: []DirEntry{}}
	if parent := filepath.Dir(dir); parent != dir {
		listing.Parent = parent
	}
	for _, e := range des {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(dir, name)
		fi, err := os.Stat(full)
		if err != nil || !fi.IsDir() {
			continue
		}
		_, gitErr := os.Stat(filepath.Join(full, ".git"))
		listing.Entries = append(listing.Entries, DirEntry{Name: name, IsRepo: gitErr == nil})
	}
	return listing, nil
}
