package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

// The environment list is the Relay connections already configured: no probe,
// no network, and nothing that is not an http(s) Relay source.
func TestTaskEnvsFromRelaySources(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{
			{ID: "relay", Kind: core.KindHermes, Name: "Build box", Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9443/"},
			{ID: "ssh", Kind: core.KindHerdrTUI, Name: "Over ssh", Remote: true, Transport: "ssh", SSHHost: "example.invalid"},
			{ID: "plain", Kind: core.KindHermes, Addr: "https://tasks.example.test"},
			{ID: "relay-noaddr", Kind: core.KindHermes, Remote: true, Transport: "relay-http"},
		}
	})
	a.rememberSecret("relay", "token", "s3cret")
	envs := a.taskEnvs()
	if len(envs) != 1 {
		t.Fatalf("envs = %+v, want only the relay-http source", envs)
	}
	e := envs[0]
	if e.Source != "relay" || e.Name != "Build box" || e.Base != "http://127.0.0.1:9443" || e.Token != "s3cret" {
		t.Fatalf("env = %+v", e)
	}
	a.closeTasks()
}

// Opening the panel with no environment configured shows the empty state
// rather than starting a request.
func TestTasksViewOpensEmptyWithoutAnEnvironment(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.openTasks()
	if a.tasks == nil || !a.tasks.open {
		t.Fatal("tasks panel did not open")
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.noEnv")) {
		t.Fatalf("empty state missing; texts = %q", tt.Texts())
	}
	a.closeTasks()
	if a.tasks.open {
		t.Fatal("tasks panel did not close")
	}
	// With an environment configured the panel names it and asks for a space;
	// an unreachable address reports the error instead of panicking.
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Build box", Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:1"}}
	})
	a.openTasks()
	if a.tasks.env != "relay" {
		t.Fatalf("env = %q, want the first relay source", a.tasks.env)
	}
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.title")) || !tt.HasText("Build box") {
		t.Fatalf("panel missing its title or environment chip; texts = %q", tt.Texts())
	}
	a.closeTasks()
}

// The detail view loads one task with its runs and events, and its state
// action posts to the API and reloads the task in its new state.
func TestTaskDetailActions(t *testing.T) {
	st, err := tasks.Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	space, err := st.CreateSpace(ctx, tasks.Space{
		Name: "demo", BaseDir: t.TempDir(), Agent: "claude", TargetBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, tasks.Task{SpaceID: space.ID, Title: "detail me"})
	if err != nil {
		t.Fatal(err)
	}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) < 3 || r.URL.Path[:3] != "/v1" {
			http.NotFound(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = r.URL.Path[3:]
		tasks.NewHandler(st).ServeHTTP(w, r2)
	})
	ts := httptest.NewServer(api)
	defer ts.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(sst *store.Settings) {
		sst.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: ts.URL,
		}}
	})
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true}

	a.openTaskDetail(task.ID)
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil
	})
	if a.tasks.detail.ID != task.ID {
		t.Fatalf("detail = %+v, want %s", a.tasks.detail, task.ID)
	}
	if len(a.tasks.events) == 0 {
		t.Fatal("detail has no events")
	}
	a.taskAction("start")
	waitForApp(t, a, func() bool {
		return a.tasks.detail != nil && !a.tasks.busy && a.tasks.detail.State == tasks.StateQueued
	})
	if a.tasks.actionErr != "" {
		t.Fatalf("actionErr = %q", a.tasks.actionErr)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.back")) || !tt.HasText(S("tasks.runs")) {
		t.Fatalf("detail missing its back button or runs heading; texts = %q", tt.Texts())
	}
}

// Creating a task from the form posts to the API, closes the form and reloads
// the list with the new task.
func TestTaskCreateForm(t *testing.T) {
	st, err := tasks.Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	space, err := st.CreateSpace(ctx, tasks.Space{
		Name: "demo", BaseDir: t.TempDir(), Agent: "claude", TargetBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) < 3 || r.URL.Path[:3] != "/v1" {
			http.NotFound(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = r.URL.Path[3:]
		tasks.NewHandler(st).ServeHTTP(w, r2)
	})
	ts := httptest.NewServer(api)
	defer ts.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(sst *store.Settings) {
		sst.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: ts.URL,
		}}
	})
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true, creating: true, newTitle: "Hello"}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.create")) || !tt.HasText(S("tasks.field.title")) {
		t.Fatalf("create form missing; texts = %q", tt.Texts())
	}
	a.createTask()
	waitForApp(t, a, func() bool {
		return !a.tasks.creating && !a.tasks.createBusy && len(a.tasks.list) == 1
	})
	if a.tasks.createErr != "" || a.tasks.list[0].Title != "Hello" || a.tasks.newTitle != "" {
		t.Fatalf("after create = %+v, err %q", a.tasks.list, a.tasks.createErr)
	}
	a.closeTasks()
}
