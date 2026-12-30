package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupArtifactTask(t *testing.T) (*Store, *Module, Task, string, string) {
	t.Helper()
	ctx := context.Background()
	repo, base := initRepoWithCommit(t)
	st, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sp, err := st.CreateSpace(ctx, Space{
		Name: "artifacts", BaseDir: repo, Agent: "codex", TargetBranch: "main",
		Concurrency: 1, Isolation: "worktree", AutoCommit: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "Artifacts"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRun(ctx, Run{
		TaskID: task.ID, State: RunDone,
		Workspace: Workspace{Path: repo, Branch: "roost/task-1", BaseSHA: base},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\nb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-m", "second")
	mod := NewModule(st, t.TempDir(), "")
	return st, mod, task, repo, base
}

func TestTaskChangesReportsFilesAndCommits(t *testing.T) {
	ctx := context.Background()
	_, mod, task, _, base := setupArtifactTask(t)
	rec := doJSON(t, mod.Handler(), http.MethodGet, "/tasks/"+task.ID+"/changes", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("changes status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Changes TaskChanges `json:"changes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	c := body.Changes
	if !c.Git {
		t.Fatalf("git = false, note=%q", c.Note)
	}
	if c.BaseSHA != base || c.Branch != "roost/task-1" {
		t.Fatalf("base=%q branch=%q", c.BaseSHA, c.Branch)
	}
	if c.HeadSHA == "" || c.HeadSHA == base {
		t.Fatalf("head_sha = %q, base = %q", c.HeadSHA, base)
	}
	files := map[string]ChangeFile{}
	for _, f := range c.Files {
		files[f.Path] = f
	}
	a, ok := files["a.txt"]
	if !ok || a.Status != "M" || a.Additions != 1 || a.Deletions != 0 {
		t.Fatalf("a.txt = %+v (ok=%v), files=%+v", a, ok, c.Files)
	}
	b, ok := files["b.txt"]
	if !ok || b.Status != "A" || b.Additions != 1 || b.Deletions != 0 {
		t.Fatalf("b.txt = %+v (ok=%v), files=%+v", b, ok, c.Files)
	}
	if len(c.Commits) != 1 || c.Commits[0].Subject != "second" {
		t.Fatalf("commits = %+v", c.Commits)
	}

	// The client library reaches the same routes under /v1.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/v1")
		mod.Handler().ServeHTTP(w, r2)
	}))
	defer ts.Close()
	cl := NewClient(ts.URL, nil, "tok")
	got, err := cl.TaskChanges(ctx, task.ID)
	if err != nil || got.BaseSHA != base || len(got.Files) != 2 {
		t.Fatalf("client TaskChanges = %+v err=%v", got, err)
	}
	patch, err := cl.TaskPatch(ctx, task.ID, "a.txt")
	if err != nil || !strings.HasPrefix(patch, "diff --git") {
		t.Fatalf("client TaskPatch = %q err=%v", patch, err)
	}

	rec = doJSON(t, mod.Handler(), http.MethodPost, "/tasks/"+task.ID+"/changes", "", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST changes status=%d, want 405", rec.Code)
	}
}

func TestTaskChangesNonGitIsNotAnError(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sp, err := st.CreateSpace(ctx, Space{
		Name: "plain", BaseDir: t.TempDir(), Agent: "codex", TargetBranch: "main", Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "Plain"})
	if err != nil {
		t.Fatal(err)
	}
	mod := NewModule(st, t.TempDir(), "")
	rec := doJSON(t, mod.Handler(), http.MethodGet, "/tasks/"+task.ID+"/changes", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("changes status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Changes TaskChanges `json:"changes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	c := body.Changes
	if c.Git || len(c.Files) != 0 || c.Integration != "not_applicable" || c.Note == "" {
		t.Fatalf("changes = %+v", c)
	}
}

func TestTaskPatchRejectsTraversal(t *testing.T) {
	_, mod, task, _, _ := setupArtifactTask(t)
	base := "/tasks/" + task.ID + "/patch"
	for _, q := range []string{"?path=" + url.QueryEscape("../x"), "?path=" + url.QueryEscape("missing.txt"), ""} {
		rec := doJSON(t, mod.Handler(), http.MethodGet, base+q, "", nil)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid"`) {
			t.Fatalf("patch %q status=%d body=%s, want 400 invalid", q, rec.Code, rec.Body.String())
		}
	}
	rec := doJSON(t, mod.Handler(), http.MethodGet, base+"?path="+url.QueryEscape("a.txt"), "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch a.txt status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Patch string `json:"patch"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body.Patch, "diff --git") {
		t.Fatalf("patch = %q", body.Patch)
	}
}
