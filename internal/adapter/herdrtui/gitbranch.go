package herdrtui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// gitBranch is the branch checked out at dir, or "" when dir is not in a
// repository.
//
// Herdr does not report it, and the branch is the fact that decides where a commit
// lands: two checkouts of the same project on two branches are the same
// directory name and different work. Reading `.git/HEAD` is what git itself does
// for `git branch --show-current`, and it costs one small file per pane.
//
// A worktree's `.git` is a file pointing at the real directory, so the pointer is
// followed: without that, every worktree would report no branch at all, which is
// exactly the case where knowing it matters most.
func gitBranch(dir string) string {
	if dir == "" {
		return ""
	}
	gitPath := filepath.Join(dir, ".git")
	info, err := os.Stat(gitPath)
	if err != nil {
		// A pane may run in a subdirectory of the repository.
		for parent := filepath.Dir(dir); parent != dir && parent != "/" && parent != "."; parent = filepath.Dir(parent) {
			if _, err := os.Stat(filepath.Join(parent, ".git")); err == nil {
				return gitBranch(parent)
			}
			dir = parent
		}
		return ""
	}
	head := filepath.Join(gitPath, "HEAD")
	if !info.IsDir() {
		// A worktree: ".git" is a file holding "gitdir: <path>".
		data, err := os.ReadFile(gitPath)
		if err != nil {
			return ""
		}
		line := strings.TrimSpace(string(data))
		if !strings.HasPrefix(line, "gitdir:") {
			return ""
		}
		head = filepath.Join(strings.TrimSpace(strings.TrimPrefix(line, "gitdir:")), "HEAD")
	}
	data, err := os.ReadFile(head)
	if err != nil {
		return ""
	}
	ref := strings.TrimSpace(string(data))
	const prefix = "ref: refs/heads/"
	if !strings.HasPrefix(ref, prefix) {
		// A detached HEAD: the branch is a commit, and saying so is more useful
		// than saying nothing.
		if len(ref) >= 7 {
			return ref[:7]
		}
		return ""
	}
	return strings.TrimPrefix(ref, prefix)
}

// branchCache remembers a directory's branch between inventory reads. Reading a
// small file per pane per refresh is cheap, but the inventory refreshes on every
// status change, and the branch changes far less often than that.
var branchCache = struct {
	sync.Mutex
	byDir map[string]string
}{byDir: map[string]string{}}

func cachedGitBranch(dir string) string {
	branchCache.Lock()
	defer branchCache.Unlock()
	if b, ok := branchCache.byDir[dir]; ok {
		return b
	}
	b := gitBranch(dir)
	branchCache.byDir[dir] = b
	return b
}
