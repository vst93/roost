package tasks

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gone.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-m", "init")
	return dir
}

func TestWorktreeChangesAtReportsModifiedAddedAndUntracked(t *testing.T) {
	dir := gitTestRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := WorktreeChangesAt(context.Background(), dir)
	if !got.Git || got.Branch != "main" || len(got.Files) != 3 {
		t.Fatalf("changes = %+v", got)
	}
	byPath := map[string]ChangeFile{}
	for _, f := range got.Files {
		byPath[f.Path] = f
	}
	if f := byPath["main.go"]; f.Status != "M" || f.Additions != 3 || f.Deletions != 1 {
		t.Errorf("main.go = %+v", f)
	}
	if f := byPath["gone.txt"]; f.Status != "D" || f.Deletions != 1 {
		t.Errorf("gone.txt = %+v", f)
	}
	if f := byPath["new.txt"]; f.Status != "A" || f.Additions != 2 {
		t.Errorf("new.txt = %+v", f)
	}
}

func TestWorktreeChangesAtNonRepoIsNotAnError(t *testing.T) {
	got := WorktreeChangesAt(context.Background(), t.TempDir())
	if got.Git || len(got.Files) != 0 {
		t.Fatalf("changes = %+v", got)
	}
}

func TestWorktreePatchAtCoversModificationAndUntrackedFile(t *testing.T) {
	dir := gitTestRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	patch, err := WorktreePatchAt(context.Background(), dir, "main.go")
	if err != nil || patch == "" {
		t.Fatalf("main.go patch = %q err=%v", patch, err)
	}
	if !strings.Contains(patch, "@@") || !strings.Contains(patch, "+\tprintln(\"hi\")") {
		t.Errorf("main.go patch missing hunk: %q", patch)
	}
	newPatch, err := WorktreePatchAt(context.Background(), dir, "new.txt")
	if err != nil || newPatch == "" {
		t.Fatalf("new.txt patch = %q err=%v", newPatch, err)
	}
	if !strings.Contains(newPatch, "+++ b/new.txt") || !strings.Contains(newPatch, "+one\n+two") {
		t.Errorf("new.txt patch = %q", newPatch)
	}
	if _, err := WorktreePatchAt(context.Background(), dir, "../outside"); err == nil {
		t.Error("a parent-traversal path was accepted")
	}
}
