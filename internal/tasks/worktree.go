package tasks

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// WorktreeChanges reports the uncommitted changes in a working directory:
// tracked files changed against HEAD (staged and unstaged together) and files
// git does not track yet. It is the conversation page's view of what the agent
// has touched in its working directory; a directory outside a repository is an
// ordinary answer, not an error.
type WorktreeChanges struct {
	Git       bool         `json:"git"`
	Branch    string       `json:"branch,omitempty"`
	Root      string       `json:"root,omitempty"`
	HeadSHA   string       `json:"head_sha,omitempty"`
	Files     []ChangeFile `json:"files"`
	Truncated bool         `json:"truncated"`
	Note      string       `json:"note,omitempty"`
}

// worktreeRoot returns the repository root containing dir, or "" when dir is
// not in a git working tree.
func worktreeRoot(ctx context.Context, dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	out, err := artifactGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	root := strings.TrimSpace(out)
	if root == "" {
		return ""
	}
	return root
}

// WorktreeChangesAt reads the working tree changes of dir.
func WorktreeChangesAt(ctx context.Context, dir string) WorktreeChanges {
	changes := WorktreeChanges{Files: []ChangeFile{}}
	root := worktreeRoot(ctx, dir)
	if root == "" {
		changes.Note = "not a git repository"
		return changes
	}
	changes.Git = true
	changes.Root = root
	if branch, err := artifactGit(ctx, root, "symbolic-ref", "--short", "-q", "HEAD"); err == nil && strings.TrimSpace(branch) != "" {
		changes.Branch = strings.TrimSpace(branch)
	} else if sha, err := artifactGit(ctx, root, "rev-parse", "--short", "-q", "HEAD"); err == nil {
		changes.Branch = strings.TrimSpace(sha)
	}
	headOut, headErr := artifactGit(ctx, root, "rev-parse", "--verify", "-q", "HEAD")
	hasHead := headErr == nil && strings.TrimSpace(headOut) != ""
	if hasHead {
		changes.HeadSHA = strings.TrimSpace(headOut)
	}

	var numstat, nameStatus string
	if hasHead {
		numstat, _ = artifactGit(ctx, root, "diff", "--no-ext-diff", "--numstat", "-z", "HEAD")
		nameStatus, _ = artifactGit(ctx, root, "diff", "--no-ext-diff", "--name-status", "-z", "HEAD")
	} else {
		// A repository with no commit yet has all its tracked work in the index
		// (staged) plus any unstaged edits on top. Read both and merge them.
		stagedNum, _ := artifactGit(ctx, root, "diff", "--no-ext-diff", "--cached", "--numstat", "-z")
		unstagedNum, _ := artifactGit(ctx, root, "diff", "--no-ext-diff", "--numstat", "-z")
		stagedName, _ := artifactGit(ctx, root, "diff", "--no-ext-diff", "--cached", "--name-status", "-z")
		unstagedName, _ := artifactGit(ctx, root, "diff", "--no-ext-diff", "--name-status", "-z")
		numstat = joinNulRecords(stagedNum, unstagedNum)
		nameStatus = joinNulRecords(stagedName, unstagedName)
	}

	others := ""
	if out, err := artifactGit(ctx, root, "ls-files", "--others", "--exclude-standard", "-z"); err == nil {
		others = out
	}
	changes.Files, changes.Truncated = buildWorktreeFiles(numstat, nameStatus, others, func(path string) int {
		return countWorktreeLines(root, path)
	})
	return changes
}

// ParseWorktreeChanges builds the changed-file list of a working tree from
// git's numstat -z, name-status -z and untracked -z outputs. lineCount may be
// nil when the files live on another host; untracked files then report zero
// additions.
func ParseWorktreeChanges(numstat, nameStatus, untracked string, lineCount func(rel string) int) ([]ChangeFile, bool) {
	return buildWorktreeFiles(numstat, nameStatus, untracked, lineCount)
}

func buildWorktreeFiles(numstat, nameStatus, untracked string, lineCount func(rel string) int) ([]ChangeFile, bool) {
	files := []ChangeFile{}
	truncated := false
	statuses := parseNameStatus(nameStatus)
	byPath := map[string]ChangeFile{}
	var order []string
	addFile := func(f ChangeFile) {
		if f.Path == "" {
			return
		}
		if existing, ok := byPath[f.Path]; ok {
			existing.Additions += f.Additions
			existing.Deletions += f.Deletions
			if existing.Status == "" || existing.Status == "M" {
				if f.Status != "" {
					existing.Status = f.Status
				}
			}
			byPath[f.Path] = existing
			return
		}
		if f.Status == "" || f.Status == "?" {
			if st := statuses[f.Path]; st != "" {
				f.Status = st
			}
		}
		if f.Status == "" || f.Status == "?" {
			f.Status = "M"
		}
		byPath[f.Path] = f
		order = append(order, f.Path)
	}
	for _, f := range parseNumstat(numstat) {
		addFile(f)
	}
	// Untracked files are part of the work an agent produced even though no
	// `git diff` contains them; list them as added files with their line count.
	for _, path := range splitNulRecords(untracked) {
		if path == "" {
			continue
		}
		additions := 0
		if lineCount != nil {
			additions = lineCount(path)
		}
		addFile(ChangeFile{Path: path, Status: "A", Additions: additions})
	}
	for _, path := range order {
		if len(files) >= maxChangeFiles {
			truncated = true
			break
		}
		files = append(files, byPath[path])
	}
	return files, truncated
}

func joinNulRecords(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		b.WriteString(p)
		if !strings.HasSuffix(p, "\x00") {
			b.WriteByte(0)
		}
	}
	return b.String()
}

func splitNulRecords(out string) []string {
	if out == "" {
		return nil
	}
	parts := strings.Split(out, "\x00")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

// countWorktreeLines counts a file's lines for the addition summary. Binary
// files report zero additions rather than a meaningless newline count.
func countWorktreeLines(root, rel string) int {
	if !safeRelativePath(rel) {
		return 0
	}
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return 0
	}
	defer f.Close()
	rd := bufio.NewReaderSize(f, 32*1024)
	const probe = 8000
	head, _ := rd.Peek(min(probe, rd.Size()))
	if bytes.IndexByte(head, 0) >= 0 {
		return 0
	}
	lines := 0
	last := byte(0)
	any := false
	var buf [32 * 1024]byte
	for {
		n, err := rd.Read(buf[:])
		if n > 0 {
			any = true
			chunk := buf[:n]
			lines += bytes.Count(chunk, []byte{'\n'})
			last = chunk[n-1]
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0
		}
	}
	if any && last != '\n' {
		lines++
	}
	return lines
}

// WorktreePatchAt returns the unified diff of one changed file in dir.
func WorktreePatchAt(ctx context.Context, dir, path string) (string, error) {
	if !safeRelativePath(path) {
		return "", ValidationError{Field: "path", Problem: "must be a relative path inside the worktree"}
	}
	root := worktreeRoot(ctx, dir)
	if root == "" {
		return "", nil
	}
	// An untracked file has no git diff against HEAD; build its new-file diff
	// from the file itself so clicking it still shows its contents.
	if out, err := artifactGit(ctx, root, "ls-files", "--others", "--exclude-standard", "-z", "--", path); err == nil && strings.TrimSpace(out) != "" {
		return untrackedPatch(root, path), nil
	}
	hasHead := false
	if _, err := artifactGit(ctx, root, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		hasHead = true
	}
	var out string
	if hasHead {
		out, _ = artifactGit(ctx, root, "diff", "--no-ext-diff", "HEAD", "--", path)
	} else {
		out, _ = artifactGit(ctx, root, "diff", "--no-ext-diff", "--cached", "--", path)
		if strings.TrimSpace(out) == "" {
			out, _ = artifactGit(ctx, root, "diff", "--no-ext-diff", "--", path)
		}
	}
	if strings.TrimSpace(out) == "" {
		return "", nil
	}
	if len(out) > maxPatchBytes {
		out = out[:maxPatchBytes] + "\n... (truncated)"
	}
	return out, nil
}

func untrackedPatch(root, path string) string {
	full := filepath.Join(root, filepath.FromSlash(path))
	data, err := os.ReadFile(full)
	if err != nil {
		return ""
	}
	return UntrackedPatch(path, data)
}

// UntrackedPatch builds a new-file unified diff from an untracked file's
// contents. Binary files and files with no text return an empty patch.
func UntrackedPatch(path string, data []byte) string {
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return ""
	}
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	text := string(data)
	lines := []string{}
	if text != "" {
		lines = strings.Split(text, "\n")
		if strings.HasSuffix(text, "\n") {
			lines = lines[:len(lines)-1]
		}
	}
	var b strings.Builder
	b.WriteString("diff --git a/")
	b.WriteString(path)
	b.WriteString(" b/")
	b.WriteString(path)
	b.WriteString("\nnew file mode 100644\n--- /dev/null\n+++ b/")
	b.WriteString(path)
	b.WriteString("\n@@ -0,0 +1,")
	b.WriteString(strconv.Itoa(len(lines)))
	b.WriteString(" @@\n")
	for _, ln := range lines {
		b.WriteString("+")
		b.WriteString(ln)
		b.WriteString("\n")
		if b.Len() > maxPatchBytes {
			b.WriteString("+... (truncated)\n")
			break
		}
	}
	return b.String()
}
