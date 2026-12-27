package tasks

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// hermeticGit points git at empty global/system config files so the tests
// never depend on the machine's identity and never write to it.
func hermeticGit(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.gitconfig")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_SYSTEM", empty)
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		if v, ok := os.LookupEnv(k); ok {
			t.Cleanup(func() { os.Setenv(k, v) })
			os.Unsetenv(k)
		}
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestInspectRepo(t *testing.T) {
	hermeticGit(t)
	ctx := context.Background()

	plain := t.TempDir()
	if err := os.WriteFile(filepath.Join(plain, "note.txt"), []byte("hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := InspectRepo(ctx, plain, "main")
	if err != nil {
		t.Fatal(err)
	}
	if info.IsRepo {
		t.Fatalf("plain dir reported as repo: %+v", info)
	}

	dir := t.TempDir()
	gitIn(t, dir, "init", "-b", "main")
	gitIn(t, dir, "config", "--local", "user.name", "Test User")
	gitIn(t, dir, "config", "--local", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-m", "first")

	info, err = InspectRepo(ctx, dir, "main")
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsRepo || info.Root == "" || info.CommonDir == "" {
		t.Fatalf("repo info incomplete: %+v", info)
	}
	if !info.HasCommits || info.Dirty || info.Branch != "main" {
		t.Fatalf("repo state = %+v", info)
	}
	if len(info.Branches) == 0 || info.Branches[0] != "main" {
		t.Fatalf("branches = %v", info.Branches)
	}
	if !info.TargetExists {
		t.Fatalf("target_exists for main = false: %+v", info)
	}
	if !info.HasIdentity {
		t.Fatalf("has_identity = false: %+v", info)
	}
	if len(info.Worktrees) == 0 {
		t.Fatalf("worktrees empty: %+v", info)
	}

	other, err := InspectRepo(ctx, dir, "release")
	if err != nil {
		t.Fatal(err)
	}
	if other.TargetExists {
		t.Fatalf("target_exists for missing branch = true")
	}

	gitIn(t, dir, "branch", "dev")
	auto, err := InspectRepo(ctx, dir, "")
	if err != nil {
		t.Fatalf("inspect with empty target branch: %v", err)
	}
	if !auto.IsRepo || auto.Branch != "main" || !auto.HasCommits {
		t.Fatalf("empty branch inspect = %+v", auto)
	}
	if auto.TargetExists {
		t.Fatalf("empty target branch reported as existing: %+v", auto)
	}
	hasMain, hasDev := false, false
	for _, b := range auto.Branches {
		if b == "main" {
			hasMain = true
		}
		if b == "dev" {
			hasDev = true
		}
	}
	if !hasMain || !hasDev {
		t.Fatalf("branches = %v, want main and dev", auto.Branches)
	}
	if _, err := InspectRepo(ctx, dir, "-bad"); !errors.As(err, &ValidationError{}) {
		t.Fatalf("empty-branch check: inspect accepted -bad: %v", err)
	}
	if _, err := InspectRepo(ctx, dir, "bad name"); err == nil {
		t.Fatalf("inspect accepted whitespace branch")
	}

	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("u\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dirty, err := InspectRepo(ctx, dir, "main")
	if err != nil {
		t.Fatal(err)
	}
	if !dirty.Dirty {
		t.Fatalf("dirty = false after untracked file")
	}
	found := false
	for _, p := range dirty.Uncommitted {
		if strings.Contains(p, "untracked.txt") {
			found = true
		}
	}
	if !found {
		t.Fatalf("uncommitted = %v", dirty.Uncommitted)
	}
}

func TestInitRepoPreviewThenCommit(t *testing.T) {
	hermeticGit(t)
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	preview, err := InitRepo(ctx, dir, "main", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !preview.Info.IsRepo {
		t.Fatalf("preview did not init repo: %+v", preview.Info)
	}
	if preview.Commit != "" {
		t.Fatalf("preview commit = %q", preview.Commit)
	}
	if len(preview.Files) != 1 || preview.Files[0] != "README.md" {
		t.Fatalf("preview files = %v", preview.Files)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Fatalf(".git missing after preview: %v", err)
	}
	if preview.Info.HasIdentity {
		t.Fatalf("identity present without config: %+v", preview.Info)
	}

	done, err := InitRepo(ctx, dir, "main", "Test User", "test@example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	if done.Commit == "" || len(done.Commit) < 7 {
		t.Fatalf("commit = %q", done.Commit)
	}
	if !done.Info.HasIdentity || !done.Info.HasCommits {
		t.Fatalf("post-commit info = %+v", done.Info)
	}
	logOut := strings.TrimSpace(gitIn(t, dir, "log", "--oneline"))
	if n := len(strings.Split(logOut, "\n")); n != 1 {
		t.Fatalf("log has %d commits: %s", n, logOut)
	}
	if got := strings.TrimSpace(gitIn(t, dir, "config", "--local", "user.name")); got != "Test User" {
		t.Fatalf("local user.name = %q", got)
	}
}

func TestInitRepoRefusesExistingCommits(t *testing.T) {
	hermeticGit(t)
	ctx := context.Background()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-b", "main")
	gitIn(t, dir, "config", "--local", "user.name", "Test User")
	gitIn(t, dir, "config", "--local", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-m", "existing")
	before := strings.TrimSpace(gitIn(t, dir, "rev-parse", "HEAD"))

	_, err := InitRepo(ctx, dir, "main", "Other", "other@example.com", true)
	var ve ValidationError
	if !errors.As(err, &ve) || ve.Field != "dir" {
		t.Fatalf("err = %v, want dir validation error", err)
	}
	if status := strings.TrimSpace(gitIn(t, dir, "status", "--porcelain")); status != "" {
		t.Fatalf("status not clean: %q", status)
	}
	if after := strings.TrimSpace(gitIn(t, dir, "rev-parse", "HEAD")); after != before {
		t.Fatalf("HEAD moved: %s -> %s", before, after)
	}
}

func TestInitRepoNeedsIdentity(t *testing.T) {
	hermeticGit(t)
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := InitRepo(ctx, dir, "main", "", "", true)
	var ve ValidationError
	if !errors.As(err, &ve) || ve.Field != "identity" {
		t.Fatalf("err = %v, want identity validation error", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Fatalf(".git missing: %v", err)
	}
}

func TestListDirsAndClientGitMethods(t *testing.T) {
	hermeticGit(t)
	ctx := context.Background()
	tmp := t.TempDir()
	for _, d := range []string{"a", "b", "repo/.git"} {
		if err := os.MkdirAll(filepath.Join(tmp, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(tmp, ".hidden"), 0o755); err != nil {
		t.Fatal(err)
	}

	listing, err := ListDirs(ctx, tmp+"/./")
	if err != nil {
		t.Fatal(err)
	}
	if listing.Dir != filepath.Clean(tmp) {
		t.Fatalf("dir = %q", listing.Dir)
	}
	if listing.Parent != filepath.Dir(tmp) {
		t.Fatalf("parent = %q", listing.Parent)
	}
	if len(listing.Entries) != 3 || listing.Entries[0].Name != "a" ||
		listing.Entries[1].Name != "b" || listing.Entries[2].Name != "repo" {
		t.Fatalf("entries = %+v", listing.Entries)
	}
	if listing.Entries[0].IsRepo || listing.Entries[1].IsRepo || !listing.Entries[2].IsRepo {
		t.Fatalf("repo flags = %+v", listing.Entries)
	}

	if _, err := ListDirs(ctx, filepath.Join(tmp, "nope")); err == nil {
		t.Fatal("missing dir did not fail")
	}
	empty, err := ListDirs(ctx, filepath.Join(tmp, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Entries) != 0 || empty.Entries == nil {
		t.Fatalf("empty entries = %#v", empty.Entries)
	}

	_, h := newTestAPI(t)
	rec := doJSON(t, h, http.MethodGet, "/git/browse?dir="+url.QueryEscape(tmp), "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"is_repo":true`) {
		t.Fatalf("browse status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/git/browse", "", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("browse POST status = %d", rec.Code)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/v1")
		h.ServeHTTP(w, r2)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, srv.Client(), "")
	got, err := c.BrowseDirs(ctx, tmp)
	if err != nil || len(got.Entries) != 3 || !got.Entries[2].IsRepo {
		t.Fatalf("client browse = %+v err=%v", got, err)
	}
	repo := filepath.Join(tmp, "repo")
	gitIn(t, repo, "init", "-b", "main")
	info, err := c.InspectRepo(ctx, repo, "main")
	if err != nil || !info.IsRepo {
		t.Fatalf("client inspect = %+v err=%v", info, err)
	}
	fresh := filepath.Join(tmp, "b")
	initRes, err := c.InitRepo(ctx, fresh, "main", "", "", false)
	if err != nil || !initRes.Info.IsRepo {
		t.Fatalf("client init = %+v err=%v", initRes, err)
	}
	if got, err := c.InspectRepo(ctx, repo, ""); err != nil || !got.IsRepo || got.Branch != "main" {
		t.Fatalf("client inspect with empty branch = %+v err=%v", got, err)
	}
	if _, err := c.BrowseDirs(ctx, filepath.Join(tmp, "nope")); err == nil {
		t.Fatal("client browse accepted missing dir")
	}
}
