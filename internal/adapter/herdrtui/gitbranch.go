package herdrtui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// branchPathCache remembers where a directory's HEAD lives for a short while.
// A branch switch rewrites HEAD in place, so the file is read again on every
// call; only the walk up to .git and the worktree's gitdir pointer are cached.
// That keeps a branch change visible on the next poll (the composer polls the
// open session every couple of seconds) at the cost of one small file read.
type branchPathEntry struct {
	head string
	ok   bool
	at   time.Time
}

var branchPathCache = struct {
	sync.Mutex
	byDir map[string]branchPathEntry
}{byDir: map[string]branchPathEntry{}}

const branchPathTTL = 10 * time.Second

// resolveGitHead finds the HEAD file of the repository containing dir.
func resolveGitHead(dir string) (string, bool) {
	for d := dir; d != ""; {
		gitPath := filepath.Join(d, ".git")
		info, err := os.Stat(gitPath)
		if err == nil {
			if info.IsDir() {
				return filepath.Join(gitPath, "HEAD"), true
			}
			// A worktree: ".git" is a file holding "gitdir: <path>".
			data, err := os.ReadFile(gitPath)
			if err != nil {
				return "", false
			}
			line := strings.TrimSpace(string(data))
			if !strings.HasPrefix(line, "gitdir:") {
				return "", false
			}
			return filepath.Join(strings.TrimSpace(strings.TrimPrefix(line, "gitdir:")), "HEAD"), true
		}
		parent := filepath.Dir(d)
		if parent == d || parent == "." || d == string(filepath.Separator) {
			break
		}
		d = parent
	}
	return "", false
}

// readGitHead reads one HEAD file: a branch ref, or a detached commit's short
// hash.
func readGitHead(head string) (string, bool) {
	data, err := os.ReadFile(head)
	if err != nil {
		return "", false
	}
	ref := strings.TrimSpace(string(data))
	const prefix = "ref: refs/heads/"
	if !strings.HasPrefix(ref, prefix) {
		if len(ref) >= 7 {
			return ref[:7], true
		}
		return "", false
	}
	return strings.TrimPrefix(ref, prefix), true
}

// LocalBranch is the branch checked out at dir, read fresh from the
// repository's HEAD. The bool reports whether a repository was found at all,
// so a caller can tell "not a repository" from "detached".
func LocalBranch(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	now := time.Now()
	branchPathCache.Lock()
	entry, ok := branchPathCache.byDir[dir]
	if !ok || now.Sub(entry.at) > branchPathTTL {
		head, found := resolveGitHead(dir)
		entry = branchPathEntry{head: head, ok: found, at: now}
		branchPathCache.byDir[dir] = entry
	}
	branchPathCache.Unlock()
	if !entry.ok {
		return "", false
	}
	return readGitHead(entry.head)
}

// gitBranch is LocalBranch's string form, kept for the inventory and tests.
func gitBranch(dir string) string {
	b, _ := LocalBranch(dir)
	return b
}

// cachedGitBranch is the branch for a pane during a list read.
func cachedGitBranch(dir string) string {
	return gitBranch(dir)
}
