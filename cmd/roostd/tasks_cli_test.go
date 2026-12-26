package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/tasks"
)

// newTasksCLIServer serves the Tasks API under /v1 the way the relay does.
func newTasksCLIServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	store, err := tasks.Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/") && r.URL.Path != "/v1" {
			http.NotFound(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/v1")
		tasks.NewHandler(store).ServeHTTP(w, r2)
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, t.TempDir()
}

func runTasks(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(append([]string{"tasks"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestTasksCLISpaces(t *testing.T) {
	t.Setenv("ROOST_RELAY_TOKEN", "")
	t.Setenv("ROOST_RELAY_SERVER", "")
	srv, base := newTasksCLIServer(t)

	code, out, errOut := runTasks(t, "-server", srv.URL, "spaces", "create",
		"-name", "demo", "-base-dir", base, "-agent", "claude", "-branch", "main")
	if code != 0 {
		t.Fatalf("spaces create exit=%d out=%q err=%q", code, out, errOut)
	}
	fields := strings.Fields(out)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "sp_") || !strings.Contains(out, "demo") {
		t.Fatalf("spaces create output = %q", out)
	}

	code, out, errOut = runTasks(t, "spaces", "list", "-server", srv.URL)
	if code != 0 || !strings.Contains(out, "demo") || !strings.Contains(out, base) {
		t.Fatalf("spaces list exit=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runTasks(t, "spaces", "list", "-server", srv.URL, "-json")
	if code != 0 {
		t.Fatalf("spaces list -json exit=%d err=%q", code, errOut)
	}
	var parsed struct {
		Spaces []tasks.Space `json:"spaces"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("spaces list -json output %q: %v", out, err)
	}
	if len(parsed.Spaces) != 1 || parsed.Spaces[0].Name != "demo" || parsed.Spaces[0].TargetBranch != "main" {
		t.Fatalf("parsed spaces = %+v", parsed.Spaces)
	}

	// Deleting the space works and leaves the list empty.
	code, out, errOut = runTasks(t, "-server", srv.URL, "spaces", "delete", parsed.Spaces[0].ID)
	if code != 0 {
		t.Fatalf("spaces delete exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, _ = runTasks(t, "-server", srv.URL, "spaces", "list")
	if code != 0 || strings.Contains(out, "demo") {
		t.Fatalf("spaces list after delete exit=%d out=%q", code, out)
	}
}

func TestTasksCLITasks(t *testing.T) {
	t.Setenv("ROOST_RELAY_TOKEN", "")
	t.Setenv("ROOST_RELAY_SERVER", "")
	srv, base := newTasksCLIServer(t)

	code, out, errOut := runTasks(t, "-server", srv.URL, "spaces", "create",
		"-name", "demo", "-base-dir", base, "-agent", "claude", "-branch", "main")
	if code != 0 {
		t.Fatalf("spaces create exit=%d err=%q", code, errOut)
	}
	spaceID := strings.Fields(out)[0]

	code, out, errOut = runTasks(t, "-server", srv.URL, "create", "-space", spaceID, "-title", "first task")
	if code != 0 {
		t.Fatalf("create exit=%d out=%q err=%q", code, out, errOut)
	}
	taskID := strings.TrimSpace(out)
	if !strings.HasPrefix(taskID, "tk_") {
		t.Fatalf("create printed %q, want a task id", out)
	}

	code, out, errOut = runTasks(t, "list", "-server", srv.URL, "-space", spaceID)
	if code != 0 || !strings.Contains(out, "first task") || !strings.Contains(out, taskID) {
		t.Fatalf("list exit=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runTasks(t, "-server", srv.URL, "start", taskID)
	if code != 0 || strings.TrimSpace(out) != "queued" {
		t.Fatalf("start exit=%d out=%q err=%q, want queued", code, out, errOut)
	}

	code, out, errOut = runTasks(t, "-server", srv.URL, "cancel", taskID)
	if code != 0 || strings.TrimSpace(out) != "canceled" {
		t.Fatalf("cancel exit=%d out=%q err=%q, want canceled", code, out, errOut)
	}

	code, out, errOut = runTasks(t, "-server", srv.URL, "get", taskID)
	if code != 0 || !strings.Contains(out, taskID) || !strings.Contains(out, "canceled") {
		t.Fatalf("get exit=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runTasks(t, "-server", srv.URL, "comment", taskID, "looks", "good")
	if code != 0 || !strings.Contains(out, "task.comment") {
		t.Fatalf("comment exit=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runTasks(t, "-server", srv.URL, "events", "-task", taskID)
	if code != 0 || !strings.Contains(out, "task.created") || !strings.Contains(out, "task.state") {
		t.Fatalf("events exit=%d out=%q err=%q", code, out, errOut)
	}
}

func TestTasksCLIErrors(t *testing.T) {
	t.Setenv("ROOST_RELAY_TOKEN", "")
	t.Setenv("ROOST_RELAY_SERVER", "")
	srv, _ := newTasksCLIServer(t)

	code, _, errOut := runTasks(t, "-server", srv.URL, "get", "tk_doesnotexist")
	if code != 1 || !strings.Contains(errOut, "not_found") {
		t.Fatalf("missing task exit=%d err=%q, want exit 1 with not_found", code, errOut)
	}

	code, _, _ = runTasks(t, "-server", srv.URL, "spaces", "create", "-name", "x")
	if code != 2 {
		t.Fatalf("spaces create missing flags exit=%d, want 2", code)
	}

	code, _, _ = runTasks(t, "-server", srv.URL, "create", "-space", "sp_x")
	if code != 2 {
		t.Fatalf("create missing title exit=%d, want 2", code)
	}

	code, _, _ = runTasks(t, "-server", srv.URL, "nope")
	if code != 2 {
		t.Fatalf("unknown subcommand exit=%d, want 2", code)
	}
}
