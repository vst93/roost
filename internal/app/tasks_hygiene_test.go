package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

func hygieneMockServer(t *testing.T, report tasks.HygieneReport) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case path == "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case path == "/v1/task-spaces" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo","target_branch":"main","concurrency":2,"revision":1}]}`))
		case path == "/v1/task-agents":
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case path == "/v1/task-host":
			_, _ = w.Write([]byte(`{"host":{"id":"h1","paused":false,"active":0,"queued":0}}`))
		case path == "/v1/inbox":
			_, _ = w.Write([]byte(`{"items":[],"counts":{}}`))
		case path == "/v1/tasks" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"tasks":[]}`))
		case path == "/v1/task-hygiene" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(report)
		case path == "/v1/task-hygiene/merge" && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			calls = append(calls, "merge "+string(b))
			mu.Unlock()
			res := tasks.HygieneMergeResult{SpaceID: "sp1", Branch: "feature/wip", Target: "main", Conflict: true, Files: []string{"a.txt"}, Note: "merge conflict: a.txt"}
			if strings.Contains(string(b), "feature/ok") {
				res = tasks.HygieneMergeResult{SpaceID: "sp1", Branch: "feature/ok", Target: "main", Merged: true, MergeSHA: "abc123"}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": res})
		case path == "/v1/task-hygiene/resolve_conflict" && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			calls = append(calls, "resolve "+string(b))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"task": tasks.Task{ID: "tk_1", SpaceID: "sp1", State: tasks.StateQueued}})
		case strings.HasPrefix(path, "/v1/tasks/") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"task":{"id":"tk_1","space_id":"sp1","title":"Work","state":"review","revision":1},"runs":[]}`))
		case strings.HasPrefix(path, "/v1/tasks/") && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"task":{"id":"tk_1","space_id":"sp1","title":"Work","state":"review","revision":1}}`))
		case strings.HasPrefix(path, "/v1/task-events"):
			_, _ = w.Write([]byte(`{"events":[],"last":0}`))
		case strings.HasPrefix(path, "/v1/tasks/tk_1/changes"):
			_, _ = w.Write([]byte(`{"changes":{"files":[]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), calls...)
	}
}

func hygieneTestReport() tasks.HygieneReport {
	return tasks.HygieneReport{Spaces: []tasks.HygieneSpace{{
		SpaceID: "sp1", Name: "demo", BaseDir: "/tmp/demo", Target: "main",
		Branches: []tasks.HygieneBranch{
			{Name: "feature/ok", SHA: "11111111", Ahead: 1, Subject: "add ok"},
			{Name: "feature/wip", SHA: "22222222", Ahead: 2, TaskID: "tk_1", TaskNumber: 7, TaskTitle: "Work", TaskState: tasks.StateReview},
			{Name: "roost/task-tk_gone", SHA: "33333333", Ahead: 1, RoostOwned: true, Orphan: true},
		},
		Worktrees: []tasks.HygieneWorktree{
			{Path: "/tmp/demo", Branch: "main", Main: true},
			{Path: "/tmp/wt", Branch: "feature/wip", TaskID: "tk_1", TaskNumber: 7, TaskTitle: "Work", TaskState: tasks.StateReview, Dirty: true, Changes: 1},
		},
	}}}
}

func newHygieneTestApp(t *testing.T, svc *httptest.Server) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(func() { a.client.Close() })
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "sp1", loaded: true, view: "hygiene", spaceView: "board"}
	a.screen.Set(ScreenTasks)
	return a
}

func TestTasksHygieneDesktopListsBranchesWorktreesAndMerges(t *testing.T) {
	svc, calls := hygieneMockServer(t, hygieneTestReport())
	a := newHygieneTestApp(t, svc)
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks.hygiene != nil && !a.tasks.hygieneLoading })
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, want := range []string{
		S("tasks.view.hygiene"), "feature/ok", "feature/wip", "roost/task-tk_gone",
		S("tasks.hygiene.orphan"), "1 uncommitted", "#7 Work", "/tmp/wt",
	} {
		if !tt.HasText(want) {
			t.Fatalf("hygiene view missing %q; texts = %q", want, tt.Texts())
		}
	}
	// Merging a conflicted branch stores the conflict and offers bot resolution.
	a.runHygieneMerge("sp1", "feature/wip")
	waitForApp(t, a, func() bool {
		return len(calls()) > 0 && !a.tasks.busy && a.tasks.hygieneResults["sp1|feature/wip"].Conflict
	})
	tt.Frame()
	if !tt.HasText(S("tasks.hygiene.resolve")) {
		t.Fatalf("conflict did not offer bot resolution; texts = %q", tt.Texts())
	}
	a.resolveHygieneConflict("sp1", "feature/wip", "tk_1", "merge conflict: a.txt")
	waitForApp(t, a, func() bool { return len(calls()) > 1 && !a.tasks.busy })
	if got := calls()[1]; !strings.Contains(got, `"branch":"feature/wip"`) || !strings.Contains(got, `"task_id":"tk_1"`) {
		t.Fatalf("resolve call = %s", got)
	}
}

func TestTasksHygienePhoneShowsCardsAndBack(t *testing.T) {
	svc, _ := hygieneMockServer(t, hygieneTestReport())
	a := newHygieneTestApp(t, svc)
	a.platform = "ios"
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks.hygiene != nil && !a.tasks.hygieneLoading })
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	for _, want := range []string{S("tasks.view.hygiene"), "feature/ok", "feature/wip", S("tasks.hygiene.merge")} {
		if !tt.HasText(want) {
			t.Fatalf("phone hygiene missing %q; texts = %q", want, tt.Texts())
		}
	}
	for _, label := range []string{S("tasks.back"), S("tasks.refresh"), S("tasks.hygiene.merge")} {
		r, ok := tt.Find(label)
		if !ok || r.H < TouchTarget-1 || r.X < 0 || r.X+r.W > 390 {
			t.Fatalf("phone %q missing or too small: %+v (%v)", label, r, ok)
		}
	}
	if err := tt.Click(S("tasks.back")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.tasks.view != "board" {
		t.Fatalf("back left view = %q, want board", a.tasks.view)
	}
}
