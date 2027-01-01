package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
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
	if a.tasks.open || a.screen.Peek() != ScreenChat {
		t.Fatal("tasks panel did not close back to chat")
	}
	// With a capable environment configured the panel names it and asks for a
	// space.
	svc := capabilitiesServer(t, true)
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Build box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true}
	a.screen.Set(ScreenTasks)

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
	if !tt.HasText(S("tasks.detail.close")) || !tt.HasText(S("tasks.tab.runs")) {
		t.Fatalf("detail missing its close button or runs tab; texts = %q", tt.Texts())
	}
}

// The detail view's bottom input posts a steer while the task is running and a
// comment otherwise, then reloads the events; the delivery block shows the last
// run's evidence.
func TestTaskDetailAddsCommentAndSteer(t *testing.T) {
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
	task, err := st.CreateTask(ctx, tasks.Task{SpaceID: space.ID, Title: "follow me"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.TransitionTask(ctx, task.ID, tasks.StateQueued); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TransitionTask(ctx, task.ID, tasks.StateRunning); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRun(ctx, tasks.Run{
		TaskID: task.ID, State: tasks.RunRunning, Phase: "working",
		Workspace: tasks.Workspace{Branch: "roost/task-follow", BaseSHA: "1234567890abcdef"},
		Delivery:  tasks.Delivery{CandidateSHA: "candidate1234567890", Note: "not verified: no verify hook"},
		Session:   tasks.SessionRef{Agent: "claude", PaneID: "pn_1"},
	}); err != nil {
		t.Fatal(err)
	}

	type post struct{ path, text string }
	var mu sync.Mutex
	var posts []post
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) < 3 || r.URL.Path[:3] != "/v1" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost &&
			(strings.HasSuffix(r.URL.Path, "/comment") || strings.HasSuffix(r.URL.Path, "/steer") || strings.HasSuffix(r.URL.Path, "/followup") || strings.HasSuffix(r.URL.Path, "/request_changes")) {
			b, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(b))
			var payload struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(b, &payload)
			mu.Lock()
			posts = append(posts, post{path: r.URL.Path, text: payload.Text})
			mu.Unlock()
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true, spaces: []tasks.Space{space}}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail(task.ID)
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil && a.tasks.detail.State == tasks.StateRunning && len(a.tasks.runs) == 1
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.AccessNamed(S("tasks.composer.send")); !ok || !tt.HasText(S("tasks.delivery")) {
		t.Fatalf("detail missing the composer send button or delivery block; texts = %q", tt.Texts())
	}
	all := strings.Join(tt.Texts(), " | ")
	if !strings.Contains(all, "roost/task-follow") || !strings.Contains(all, S("tasks.delivery.unverified")) ||
		!strings.Contains(all, S("tasks.delivery.session")) {
		t.Fatalf("delivery block missing evidence; texts = %q", tt.Texts())
	}

	a.tasks.followUp = "please steer"
	a.sendTaskFollowUp()
	waitForApp(t, a, func() bool {
		mu.Lock()
		n := len(posts)
		mu.Unlock()
		if n != 1 || a.tasks.followUpBusy {
			return false
		}
		for _, ev := range a.tasks.events {
			if ev.Kind == "task.steer" {
				return true
			}
		}
		return false
	})
	mu.Lock()
	if !strings.HasSuffix(posts[0].path, "/steer") || posts[0].text != "please steer" {
		mu.Unlock()
		t.Fatalf("steer post = %+v", posts[0])
	}
	mu.Unlock()
	if a.tasks.followUp != "" || (a.tasks.followUpSig != nil && a.tasks.followUpSig.Get() != "") {
		t.Fatalf("followUp not cleared: %q", a.tasks.followUp)
	}

	if _, err := st.TransitionTask(ctx, task.ID, tasks.StateReview); err != nil {
		t.Fatal(err)
	}
	a.openTaskDetail(task.ID)
	waitForApp(t, a, func() bool {
		return a.tasks.detail != nil && a.tasks.detail.State == tasks.StateReview && len(a.tasks.runs) == 1
	})
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.action.requestChanges")) || !tt.HasText(S("tasks.action.accept")) {
		t.Fatalf("review detail missing the accept and request-changes buttons; texts = %q", tt.Texts())
	}
	a.tasks.followUp = "a note"
	a.sendTaskFollowUp()
	waitForApp(t, a, func() bool {
		mu.Lock()
		n := len(posts)
		mu.Unlock()
		if n != 2 || a.tasks.followUpBusy {
			return false
		}
		for _, ev := range a.tasks.events {
			if ev.Kind == "task.comment" {
				return true
			}
		}
		return false
	})
	mu.Lock()
	if !strings.HasSuffix(posts[1].path, "/request_changes") || posts[1].text != "a note" {
		mu.Unlock()
		t.Fatalf("request_changes post = %+v", posts[1])
	}
	mu.Unlock()
}

// A review task's message box asks for changes: the send button says so and
// posts to request_changes.
func TestFollowUpDefaultCommentOnReview(t *testing.T) {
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
	task, err := st.CreateTask(ctx, tasks.Task{SpaceID: space.ID, Title: "review me"})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []tasks.State{tasks.StateQueued, tasks.StateRunning, tasks.StateReview} {
		if _, err := st.TransitionTask(ctx, task.ID, state); err != nil {
			t.Fatal(err)
		}
	}

	type post struct{ path, text string }
	var mu sync.Mutex
	var posts []post
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) < 3 || r.URL.Path[:3] != "/v1" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost &&
			(strings.HasSuffix(r.URL.Path, "/comment") || strings.HasSuffix(r.URL.Path, "/request_changes") || strings.HasSuffix(r.URL.Path, "/followup")) {
			b, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(b))
			var payload struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(b, &payload)
			mu.Lock()
			posts = append(posts, post{path: r.URL.Path, text: payload.Text})
			mu.Unlock()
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true, spaces: []tasks.Space{space}}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail(task.ID)
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil && a.tasks.detail.State == tasks.StateReview
	})
	if got := followActionFor(a.tasks.detail.State); got != "request_changes" {
		t.Fatalf("review composer action = %q, want request_changes", got)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.action.requestChanges")) || !tt.HasText(S("tasks.action.accept")) {
		t.Fatalf("review detail missing the request-changes or accept button; texts = %q", tt.Texts())
	}
	a.tasks.followUp = "fix the tests"
	a.sendTaskFollowUp()
	waitForApp(t, a, func() bool {
		mu.Lock()
		n := len(posts)
		mu.Unlock()
		return n == 1 && !a.tasks.followUpBusy
	})
	mu.Lock()
	if !strings.HasSuffix(posts[0].path, "/request_changes") || posts[0].text != "fix the tests" {
		mu.Unlock()
		t.Fatalf("review post = %+v", posts[0])
	}
	mu.Unlock()
}

// A running task's message box guides the bot: sending posts a steer.
func TestFollowUpRunningOffersSteerAndComment(t *testing.T) {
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
	task, err := st.CreateTask(ctx, tasks.Task{SpaceID: space.ID, Title: "steer me"})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []tasks.State{tasks.StateQueued, tasks.StateRunning} {
		if _, err := st.TransitionTask(ctx, task.ID, state); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := st.CreateRun(ctx, tasks.Run{TaskID: task.ID, State: tasks.RunRunning, Phase: "running"}); err != nil {
		t.Fatal(err)
	}
	reply := make(chan struct{})
	releaseReply := sync.OnceFunc(func() { close(reply) })
	type post struct{ path, text string }
	var mu sync.Mutex
	var posts []post
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) < 3 || r.URL.Path[:3] != "/v1" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost &&
			(strings.HasSuffix(r.URL.Path, "/comment") || strings.HasSuffix(r.URL.Path, "/steer")) {
			b, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(b))
			var payload struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(b, &payload)
			mu.Lock()
			posts = append(posts, post{path: r.URL.Path, text: payload.Text})
			mu.Unlock()
			<-reply
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = r.URL.Path[3:]
		tasks.NewHandler(st).ServeHTTP(w, r2)
	})
	ts := httptest.NewServer(api)
	defer ts.Close()
	defer releaseReply()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(sst *store.Settings) {
		sst.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: ts.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true, spaces: []tasks.Space{space}}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail(task.ID)
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil && a.tasks.detail.State == tasks.StateRunning
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if got := followActionFor(a.tasks.detail.State); got != "steer" {
		t.Fatalf("running composer action = %q, want steer", got)
	}
	if _, ok := tt.AccessNamed(S("tasks.composer.send")); !ok {
		t.Fatalf("running detail missing the composer send button; texts = %q", tt.Texts())
	}
	a.tasks.followUpSig.Set("note while running")
	tt.Frame()
	if err := tt.Click(S("tasks.composer.send")); err != nil {
		t.Fatal(err)
	}
	const next = "second instruction still being drafted"
	a.tasks.followUpSig.Set(next)
	tt.Frame()
	releaseReply()
	waitForApp(t, a, func() bool {
		mu.Lock()
		n := len(posts)
		mu.Unlock()
		return n == 1 && !a.tasks.followUpBusy
	})
	tt.Frame()
	if a.tasks.followUpErr != "" || a.tasks.followUp != next || a.tasks.followUpSig.Peek() != next {
		t.Fatalf("draft after delivery = %q, error = %q", a.tasks.followUp, a.tasks.followUpErr)
	}
	mu.Lock()
	if !strings.HasSuffix(posts[0].path, "/steer") || posts[0].text != "note while running" {
		mu.Unlock()
		t.Fatalf("running steer post = %+v", posts[0])
	}
	mu.Unlock()
}

// Editing a backlog task from the detail form patches title, body and
// priority, closes the form and reloads the detail with the new values.
func TestTaskEditForm(t *testing.T) {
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
	task, err := st.CreateTask(ctx, tasks.Task{SpaceID: space.ID, Title: "before", Body: "before body"})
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail(task.ID)
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.AccessNamed(S("tasks.edit")); !ok {
		t.Fatalf("detail missing its edit button; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.edit")); err != nil {
		t.Fatal(err)
	}
	if !a.tasks.taskEdit || a.tasks.tf == nil {
		t.Fatal("edit form did not open")
	}
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.save")) || !tt.HasText(S("tasks.field.acceptance")) || !tt.HasText(S("tasks.field.priority")) {
		t.Fatalf("edit form missing its fields; texts = %q", tt.Texts())
	}
	a.tasks.tf.Title = "after"
	a.tasks.tf.Body = "after body"
	a.tasks.tf.Priority = "3"
	a.saveTaskEdit()
	waitForApp(t, a, func() bool {
		return !a.tasks.taskEdit && a.tasks.detail != nil && a.tasks.detail.Title == "after" && a.tasks.detail.Body == "after body"
	})
	if a.tasks.tf != nil {
		t.Fatal("edit form state not cleared")
	}
	if a.tasks.detail.Title != "after" || a.tasks.detail.Body != "after body" || a.tasks.detail.Priority != 3 {
		t.Fatalf("detail = %+v, want title after, body after body and priority 3", a.tasks.detail)
	}
	tt = ui.NewTester(a.View, 1240, 1100)
	tt.Frame()
	if !tt.HasText("after body") {
		t.Fatalf("detail timeline still shows the old body; texts = %q", tt.Texts())
	}
	if tt.HasText("before body") {
		t.Fatalf("detail timeline kept the pre-edit body; texts = %q", tt.Texts())
	}
	stored, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Body != "after body" || stored.Title != "after" || stored.Priority != 3 {
		t.Fatalf("stored task = %+v, want edited values", stored)
	}
	a.closeTasks()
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
	var starts atomic.Int32
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) < 3 || r.URL.Path[:3] != "/v1" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/start") {
			starts.Add(1)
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true}
	a.screen.Set(ScreenTasks)
	a.openTaskCreate()
	if !a.tasks.autoStart {
		t.Fatal("autoStart should default on when the create form opens")
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.create")) || !tt.HasText(S("tasks.field.titleOptional")) || !tt.HasText(S("tasks.create.autoStart")) {
		t.Fatalf("create form missing; texts = %q", tt.Texts())
	}
	// Both empty: clear error instead of a silent no-op.
	a.createTask()
	if a.tasks.createErr != S("tasks.create.need") {
		t.Fatalf("empty create err = %q", a.tasks.createErr)
	}
	a.tasks.createErr = ""
	// Title empty, body filled: server derives the title and the task is
	// queued right away because autoStart defaults on.
	a.tasks.titleSig.Set("")
	a.tasks.bodySig.Set("do it")
	a.tasks.newTitle = ""
	a.tasks.newBody = "do it"
	a.createTask()
	waitForApp(t, a, func() bool {
		return !a.tasks.creating && !a.tasks.createBusy && len(a.tasks.list) == 1
	})
	if a.tasks.createErr != "" || a.tasks.list[0].Title != "do it" || a.tasks.newTitle != "" {
		t.Fatalf("after create = %+v, err %q", a.tasks.list, a.tasks.createErr)
	}
	if got := starts.Load(); got != 0 {
		t.Fatalf("separate start calls after default create = %d, want 0 (start is in the create body)", got)
	}
	// With autoStart off the task stays in backlog: no start call.
	a.openTaskCreate()
	a.tasks.autoStart = false
	a.tasks.titleSig.Set("")
	a.tasks.bodySig.Set("leave me in backlog")
	a.tasks.newTitle = ""
	a.tasks.newBody = "leave me in backlog"
	a.createTask()
	waitForApp(t, a, func() bool {
		return !a.tasks.creating && !a.tasks.createBusy && len(a.tasks.list) == 2
	})
	if got := starts.Load(); got != 0 {
		t.Fatalf("start calls after autoStart-off create = %d, want 0", got)
	}
	a.closeTasks()
}

// The space manager creates a space from a blank form, edits it (revision
// goes up), and deletes it after the two-step confirm, with the manager's
// labels in the UI.
func TestTaskSpacesManageCRUD(t *testing.T) {
	st, err := tasks.Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay"}
	a.screen.Set(ScreenTasks)
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.loaded && !a.tasks.loading
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.spaces.manage")) || !tt.HasText(S("tasks.spaces.empty")) || !tt.HasText(S("tasks.spaces.new")) {
		t.Fatalf("empty spaces view missing its labels; texts = %q", tt.Texts())
	}
	a.tasks.managing = true
	a.openSpaceForm("new")
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.spaces.save")) || !tt.HasText(S("tasks.space.dir")) {
		t.Fatalf("space form missing its labels; texts = %q", tt.Texts())
	}
	a.tasks.sf.Name = "demo"
	a.tasks.sf.BaseDir = t.TempDir()
	a.tasks.sf.Branch = "main"
	a.tasks.sf.Agent = "claude"
	a.tasks.sf.Concurrency = "2"
	a.saveSpace()
	waitForApp(t, a, func() bool {
		return len(a.tasks.spaces) == 1 && a.tasks.space == a.tasks.spaces[0].ID
	})
	sp := a.tasks.spaces[0]
	if sp.Name != "demo" || sp.Executor != "herdr-tui" || sp.Concurrency != 2 || a.tasks.spaceEdit != "" || a.tasks.managing {
		t.Fatalf("created space = %+v, edit=%q managing=%t", sp, a.tasks.spaceEdit, a.tasks.managing)
	}

	a.tasks.managing = true
	a.openSpaceForm(sp.ID)
	a.tasks.sf.Name = "renamed"
	a.saveSpace()
	waitForApp(t, a, func() bool {
		for _, cur := range a.tasks.spaces {
			if cur.ID == sp.ID && cur.Name == "renamed" {
				return true
			}
		}
		return false
	})
	edited := a.tasks.spaces[0]
	if edited.Revision <= sp.Revision {
		t.Fatalf("revision = %d, want > %d", edited.Revision, sp.Revision)
	}

	a.tasks.managing = true
	a.tasks.delID = sp.ID
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.spaces.confirm")) || !tt.HasText(S("tasks.spaces.edit")) {
		t.Fatalf("space row missing edit or confirm; texts = %q", tt.Texts())
	}
	a.deleteSpace(sp.ID)
	waitForApp(t, a, func() bool {
		return a.tasks.loaded && !a.tasks.loading && len(a.tasks.spaces) == 0
	})
	if a.tasks.space != "" || a.tasks.delID != "" || a.tasks.spaceErr != "" {
		t.Fatalf("after delete space=%q delID=%q err=%q", a.tasks.space, a.tasks.delID, a.tasks.spaceErr)
	}
	a.closeTasks()
}

// capabilitiesServer answers GET /v1/capabilities with enabled, or 404 when
// the connection does not serve Tasks.
func capabilitiesServer(t *testing.T, enabled bool) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !enabled || r.URL.Path != "/v1/capabilities" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
	}))
	t.Cleanup(ts.Close)
	return ts
}

// Only a connection whose capabilities report Tasks enabled is a task
// environment, and the desktop entry appears only while one exists.
func TestTaskProbeEnablesOnlyCapableEnvs(t *testing.T) {
	good := capabilitiesServer(t, true)
	bad := capabilitiesServer(t, false)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{
			{ID: "good", Kind: core.KindHerdrTUI, Name: "Good", Remote: true, Transport: "relay-http", Addr: good.URL},
			{ID: "bad", Kind: core.KindHerdrTUI, Name: "Bad", Remote: true, Transport: "relay-http", Addr: bad.URL},
		}
	})
	a.probeTasks()
	waitForApp(t, a, func() bool { return a.tasksAvailable() })
	envs := a.usableTaskEnvs()
	if len(envs) != 1 || envs[0].Source != "good" {
		t.Fatalf("usable envs = %+v, want only good", envs)
	}
	if c := a.taskCaps["good"]; !c.Checked || !c.OK || c.Hostname != "box" {
		t.Fatalf("good cap = %+v", c)
	}
	if c := a.taskCaps["bad"]; !c.Checked || c.OK || c.Err == "" {
		t.Fatalf("bad cap = %+v", c)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.title")) {
		t.Fatalf("desktop entry missing with a usable connection; texts = %q", tt.Texts())
	}
}

// With no connection serving Tasks the entry stays hidden and opening the
// panel explains what to enable.
func TestTaskNoServiceHidesEntry(t *testing.T) {
	bad := capabilitiesServer(t, false)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "bad", Kind: core.KindHerdrTUI, Name: "Bad", Remote: true, Transport: "relay-http", Addr: bad.URL}}
	})
	a.probeTasks()
	waitForApp(t, a, func() bool { return a.taskCaps["bad"].Checked })
	if a.tasksAvailable() {
		t.Fatal("tasks reported available with no capable connection")
	}
	if c := a.taskCaps["bad"]; !c.ModuleOff || c.OK {
		t.Fatalf("bad cap = %+v, want ModuleOff and not OK", c)
	}
	if S("source.tasksModuleOff") == "" || S("source.tasksModuleOff") == "source.tasksModuleOff" {
		t.Fatalf("missing source.tasksModuleOff translation")
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if tt.HasText(S("tasks.title")) {
		t.Fatalf("desktop entry shown without a task service; texts = %q", tt.Texts())
	}
	a.openTasks()
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.noService")) {
		t.Fatalf("noService state missing; texts = %q", tt.Texts())
	}
	a.closeTasks()
}

// Refreshing re-probes the connection: one that starts without Tasks becomes
// usable without restarting the client, and the open panel selects it.
func TestTaskRefreshReProbesAndSelectsEnv(t *testing.T) {
	st, err := tasks.Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var enabled atomic.Bool
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/capabilities" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":%t,"executors":["herdr-tui"]}}`, enabled.Load())
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/v1/") {
			http.NotFound(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/v1")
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
	a.probeTasks()
	waitForApp(t, a, func() bool { return a.taskCaps["relay"].Checked })
	if cp := a.taskCaps["relay"]; !cp.Supported || cp.Enabled || cp.OK {
		t.Fatalf("disabled cap = %+v, want supported and disabled", cp)
	}
	if envs := a.usableTaskEnvs(); len(envs) != 0 {
		t.Fatalf("usable envs = %+v, want none while Tasks is off", envs)
	}
	a.tasks = &tasksOverview{open: true}
	a.screen.Set(ScreenTasks)
	enabled.Store(true)
	a.refreshTasksNow()
	waitForApp(t, a, func() bool {
		return a.tasksAvailable() && a.tasks != nil && a.tasks.env == "relay"
	})
	waitForApp(t, a, func() bool {
		return a.tasks.loaded && !a.tasks.loading
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.AccessNamed(S("tasks.refresh")); !ok {
		t.Fatalf("refresh button missing; texts = %q", tt.Texts())
	}
	a.closeTasks()
}

// Diagnostics names the Tasks service state for a relay-http connection.
func TestSourceDiagnosticsShowsTaskService(t *testing.T) {
	src := core.Source{
		ID: "relay", Kind: core.KindHerdrTUI, Name: "Box", Remote: true,
		Transport: "relay-http", Addr: "http://127.0.0.1:1",
	}
	a := settingsSourcesApp(t, settingsRemote, src)
	t.Cleanup(a.Close)
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) {
		return errorSourceFixture{}, nil
	})
	waitConnState(t, a, src.ID, client.StateError)
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true, Hostname: "box"}}
	a.openSourceSettings(src.ID)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("source.tasks") + " · " + S("source.tasksReady") + " · box") {
		t.Fatalf("tasks ready line missing; texts = %q", tt.Texts())
	}
}

// The desktop embeds the Tasks service on loopback: it shows up as the first
// environment, passes probing, enforces its bearer token and serves the API.
func TestTaskLocalStartsAndServesAPI(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.startLocalTasks()
	t.Cleanup(a.stopLocalTasks)
	if a.localTasks == nil {
		t.Fatalf("local tasks did not start: %s", a.tasksLocalErr)
	}
	envs := a.taskEnvs()
	if len(envs) == 0 || envs[0].Source != "local" {
		t.Fatalf("envs = %+v, want local first", envs)
	}
	env := envs[0]
	resp, err := http.Get(env.Base + "/v1/capabilities")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 without a token", resp.StatusCode)
	}
	a.probeTasks()
	waitForApp(t, a, func() bool { return a.tasksAvailable() })
	cl := tasks.NewClient(env.Base, nil, env.Token)
	ctx := context.Background()
	if _, err := cl.CreateSpace(ctx, tasks.Space{Name: "local", BaseDir: t.TempDir(), Agent: "claude", TargetBranch: "main"}); err != nil {
		t.Fatalf("create space: %v", err)
	}
	spaces, err := cl.ListSpaces(ctx)
	if err != nil {
		t.Fatalf("list spaces: %v", err)
	}
	if len(spaces) != 1 || spaces[0].Name != "local" {
		t.Fatalf("spaces = %+v", spaces)
	}
}

// A phone has no local runtimes, so it never starts the embedded service.
func TestTaskLocalStaysOffOnPhone(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "ios"
	a.startLocalTasks()
	if a.localTasks != nil {
		t.Fatal("phone started the local tasks service")
	}
}

// The Tasks switch hides the entry and blocks opening the panel; turning it
// on restores the entry, and the switch handler stops and restarts the local
// service (TestTurningTasksOffStopsLocalService).
func TestTaskSwitchHidesEntryAndBlocksOpen(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHerdrTUI, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.probeTasks()
	waitForApp(t, a, func() bool { return a.tasksAvailable() })
	a.setTasksEnabled(false)
	if a.tasksAvailable() {
		t.Fatal("tasks still available with the switch off")
	}
	a.openTasks()
	if a.tasks != nil && a.tasks.open {
		t.Fatal("tasks panel opened with the switch off")
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if tt.HasText(S("tasks.title")) {
		t.Fatalf("desktop entry shown with the switch off; texts = %q", tt.Texts())
	}
	a.setTasksEnabled(true)
	t.Cleanup(a.stopLocalTasks)
	waitForApp(t, a, func() bool { return a.tasksAvailable() })
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.title")) {
		t.Fatalf("desktop entry missing after turning the switch back on; texts = %q", tt.Texts())
	}
}

// Turning the Tasks switch off stops the embedded service (listener,
// scheduler, store) and turning it back on starts it again.
func TestTurningTasksOffStopsLocalService(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.startLocalTasks()
	t.Cleanup(a.stopLocalTasks)
	if a.localTasks == nil {
		t.Fatalf("local tasks did not start: %s", a.tasksLocalErr)
	}
	a.setTasksEnabled(false)
	if a.localTasks != nil {
		t.Fatal("local tasks still running after the switch was turned off")
	}
	if !a.settings.Get().TasksOff {
		t.Fatal("TasksOff was not saved")
	}
	a.setTasksEnabled(true)
	if a.localTasks == nil {
		t.Fatalf("local tasks did not restart: %s", a.tasksLocalErr)
	}
	if a.settings.Get().TasksOff {
		t.Fatal("TasksOff was not cleared")
	}
}

// The settings page shows the task runtime status under the Tasks switch:
// the roostd version, herdr availability and the scheduler's active/max.
func TestTaskRuntimeStatusRendered(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-runtime":
			_, _ = w.Write([]byte(`{"runtime":{"version":"0.4.0","host_id":"h1","herdr_ok":true,"enabled":true,"paused":false,"active":1,"queued":0,"auto_schedule":true}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHerdrTUI, Name: "Box", Remote: true, Transport: "relay-http", Addr: ts.URL}}
	})
	a.probeTasks()
	waitForApp(t, a, func() bool { return a.tasksAvailable() })
	a.openSettings()
	waitForApp(t, a, func() bool { return a.taskRuntime != nil && a.taskRuntime.loaded })
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("0.4.0") || !tt.HasText(S("tasks.runtime.running")+" 1") {
		t.Fatalf("runtime status block missing; texts = %q", tt.Texts())
	}
}

// The general settings page exposes the Tasks switch.
func TestTaskSwitchShownInGeneralSettings(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.openSettings()
	if a.settingsPage != settingsGeneralPage {
		t.Fatalf("settings opened on page %d, want general", a.settingsPage)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("settings.tasks")) {
		t.Fatalf("Tasks switch missing from general settings; texts = %q", tt.Texts())
	}
}

// parseRoostdConfig reads the listen address and token of a remote roostd,
// mapping all-interface listens to loopback and treating a placeholder token
// as absent so the caller falls back to the token file.
func TestParseRoostdConfig(t *testing.T) {
	addr, token, err := parseRoostdConfig([]byte(`{"listen":"0.0.0.0:1198","token":"abc"}`))
	if err != nil {
		t.Fatal(err)
	}
	if addr != "127.0.0.1:1198" || token != "abc" {
		t.Fatalf("addr=%q token=%q", addr, token)
	}
	addr, token, err = parseRoostdConfig([]byte(`{"listen":"0.0.0.0:1198","token":"{{SECRET_x}}"}`))
	if err != nil {
		t.Fatal(err)
	}
	if addr != "127.0.0.1:1198" || token != "" {
		t.Fatalf("placeholder token: addr=%q token=%q", addr, token)
	}
	if _, _, err := parseRoostdConfig([]byte(`{bad`)); err == nil {
		t.Fatal("bad JSON did not error")
	}
}

// sshRoostdAddr keeps an explicit remote host and maps wildcard or empty
// listens to loopback because the tunnel dials on the far side itself.
func TestSSHRoostdAddr(t *testing.T) {
	cases := map[string]string{
		"":              "127.0.0.1:9443",
		"0.0.0.0:1198":  "127.0.0.1:1198",
		":8080":         "127.0.0.1:8080",
		"[::]:9":        "127.0.0.1:9",
		"10.0.0.5:9443": "10.0.0.5:9443",
	}
	for in, want := range cases {
		if got := sshRoostdAddr(in); got != want {
			t.Errorf("sshRoostdAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

// A discovered SSH environment joins taskEnvs() in source order, before any
// other discovered SSH source that appears later in settings.
func TestTaskEnvsIncludeDiscoveredSSH(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{
			{ID: "ssh-a", Kind: core.KindHermes, Name: "Alpha", Remote: true, Transport: "ssh", SSHHost: "alpha.example"},
			{ID: "ssh-b", Kind: core.KindHermes, Remote: true, Transport: "ssh", SSHHost: "beta.example"},
		}
	})
	a.sshTaskEnvs = map[core.SourceID]tasksEnv{
		"ssh-a": {Source: "ssh-a", Name: "Alpha", Base: "http://127.0.0.1:1198", Token: "token-a"},
		"ssh-b": {Source: "ssh-b", Name: "beta.example", Base: "http://127.0.0.1:9443", Token: "token-b"},
	}
	envs := a.taskEnvs()
	if len(envs) != 2 {
		t.Fatalf("envs = %+v, want both discovered ssh sources", envs)
	}
	if envs[0].Source != "ssh-a" || envs[0].Name != "Alpha" || envs[0].Base != "http://127.0.0.1:1198" {
		t.Fatalf("env[0] = %+v", envs[0])
	}
	if envs[1].Source != "ssh-b" || envs[1].Name != "beta.example" || envs[1].Base != "http://127.0.0.1:9443" {
		t.Fatalf("env[1] = %+v", envs[1])
	}
}

// The space form's folder browser feeds the directory field, and reading the
// picked folder fills the branch list and default branch.
func TestSpaceFormDirPickerAndInspect(t *testing.T) {
	st, err := tasks.Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) < 3 || r.URL.Path[:3] != "/v1" {
			http.NotFound(w, r)
			return
		}
		path := r.URL.Path[3:]
		switch path {
		case "/git/browse":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"dir":"/srv","entries":[{"name":"app","is_repo":true},{"name":"docs","is_repo":false}]}`))
			return
		case "/git/inspect":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"is_repo":true,"branch":"master","branches":["master","dev"],"has_commits":true}`))
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = path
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", managing: true}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("new")
	a.openDirPicker()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.sf != nil && a.tasks.sf.listing != nil
	})
	if a.tasks.sf.listErr != "" {
		t.Fatalf("listErr = %q", a.tasks.sf.listErr)
	}
	a.pickSpaceDir("/srv/app")
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.sf != nil && a.tasks.sf.repo != nil
	})
	sf := a.tasks.sf
	if sf.BaseDir != "/srv/app" || sf.Branch != "master" || len(sf.branches) != 2 {
		t.Fatalf("after pick: dir=%q branch=%q branches=%v", sf.BaseDir, sf.Branch, sf.branches)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, key := range []string{"tasks.space.dir", "tasks.space.pick", "tasks.space.dirHint"} {
		if _, ok := tt.AccessNamed(S(key)); !ok && !tt.HasText(S(key)) {
			t.Fatalf("space form missing %s; texts = %q", key, tt.Texts())
		}
	}
}

// A new space's name follows the picked folder until the user types a name;
// once typed, picking another folder leaves it alone.
func TestSpaceFormNameFollowsDirUntilTouched(t *testing.T) {
	st, err := tasks.Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/git/inspect" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"is_repo":true,"branch":"main","branches":["main"],"has_commits":true}`))
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/v1")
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", managing: true}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("new")
	sf := a.tasks.sf
	// Build a frame so the form's watchers are registered.
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.pickSpaceDir("/srv/my-app")
	waitForApp(t, a, func() bool { return a.tasks.sf.repo != nil })
	if sf.Name != "my-app" {
		t.Fatalf("name = %q, want my-app", sf.Name)
	}
	sf.nameSig.Set("custom")
	waitForApp(t, a, func() bool { return a.tasks.sf.Name == "custom" })
	a.pickSpaceDir("/srv/other")
	waitForApp(t, a, func() bool { return a.tasks.sf.repo != nil })
	if sf.Name != "custom" || sf.BaseDir != "/srv/other" {
		t.Fatalf("after second pick: name=%q dir=%q", sf.Name, sf.BaseDir)
	}
}

// A new space form starts on branch main and concurrency 2, shows branch and
// agent chips, and the create-task form shows visible field labels.
func TestTaskSpaceFormDefaultsAndChips(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", managing: true}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("new")
	sf := a.tasks.sf
	if sf.Branch != "main" || sf.Concurrency != "2" {
		t.Fatalf("new space defaults: branch=%q concurrency=%q", sf.Branch, sf.Concurrency)
	}
	sf.branches = []string{"main", "dev"}
	sf.Agent = "pi"
	if sf.agentSig != nil {
		sf.agentSig.Set("pi")
	}
	a.refresh()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, want := range []string{S("tasks.space.agentHint"), S("tasks.space.branchHint"), S("tasks.spaces.save")} {
		if !tt.HasText(want) {
			t.Fatalf("space form missing %q; texts = %q", want, tt.Texts())
		}
	}
	if sf.Branch != "main" {
		t.Fatalf("branch chip changed the branch to %q", sf.Branch)
	}

	a.tasks = &tasksOverview{open: true, env: "relay", space: "sp", loaded: true}
	a.screen.Set(ScreenTasks)
	a.openTaskCreate()
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.field.title")) || !tt.HasText(S("tasks.field.body")) {
		t.Fatalf("create form missing visible labels; texts = %q", tt.Texts())
	}
}

// The space form is laid out in sections: repository, bot, workspace
// instructions and execution/delivery, with the operator settings folded
// under Advanced until someone opens them.
func TestTaskSpaceFormSections(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", managing: true}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("new")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, key := range []string{
		"tasks.section.repo", "tasks.section.bot", "tasks.section.instructions", "tasks.section.run",
		"tasks.space.instructionsHint", "tasks.space.autoMergeHint", "tasks.space.autoPushTargetHint",
		"tasks.space.advanced", "tasks.space.advancedHint",
		"tasks.space.isolationHint", "tasks.space.autoCommitHint", "tasks.space.autoAcceptHint",
		"tasks.spaces.save",
	} {
		if !tt.HasText(S(key)) {
			t.Fatalf("space form missing %s; texts = %q", key, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.space.instructions")); !ok {
		t.Fatalf("workspace instructions field missing; texts = %q", tt.Texts())
	}
	if tt.HasText(S("tasks.space.setup")) || tt.HasText(S("tasks.space.verify")) {
		t.Fatalf("hooks should start folded under Advanced; texts = %q", tt.Texts())
	}
	tt.Scroll(ui.Point{X: 620, Y: 500}, 0, 2000)
	if err := tt.Click(S("tasks.space.advanced")); err != nil {
		t.Fatalf("advanced toggle: %v", err)
	}
	tt.Frame()
	for _, key := range []string{
		"tasks.section.hooks", "tasks.space.setup", "tasks.space.verify", "tasks.space.cleanup",
		"tasks.space.autoScheduleHint", "tasks.space.autoRetryHint",
		"tasks.space.timeoutHint",
	} {
		if !tt.HasText(S(key)) {
			t.Fatalf("advanced section missing %s; texts = %q", key, tt.Texts())
		}
	}
	// Commit, acceptance, merge and target push live in the execution
	// section, not under Advanced, so they stay visible without opening the fold.
	for _, key := range []string{
		"tasks.space.autoCommit", "tasks.space.autoAccept",
		"tasks.space.autoMerge", "tasks.space.autoPushTarget",
	} {
		if !tt.HasText(S(key)) {
			t.Fatalf("%s should not be hidden under Advanced; texts = %q", key, tt.Texts())
		}
	}
}

// A space that already uses hooks or other advanced settings opens the
// Advanced section when edited, so a saved verify command is visible.
func TestSpaceFormOpensAdvancedWhenConfigured(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", loaded: true, managing: true,
		spaces: []tasks.Space{{
			ID: "sp1", Name: "demo", BaseDir: t.TempDir(), TargetBranch: "main", Agent: "pi",
			Isolation: "direct", Delivery: "manual", Hooks: tasks.Hooks{Verify: "go test ./..."},
		}}}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("sp1")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !a.tasks.sf.advancedOpen || !tt.HasText(S("tasks.space.setup")) || !tt.HasText(S("tasks.space.verify")) {
		t.Fatalf("configured space did not open Advanced; texts = %q", tt.Texts())
	}
}

// On a wide desktop window the space form uses two columns, so the repository
// fields and the auto commit/push switches sit side by side instead of
// stacking into one long column.
func TestSpaceFormWideLayoutUsesTwoColumns(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", managing: true}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("new")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	name, ok := tt.AccessNamed(S("tasks.space.name"))
	if !ok {
		t.Fatalf("name field missing; texts = %q", tt.Texts())
	}
	branch, ok := tt.AccessNamed(S("tasks.space.branch"))
	if !ok {
		t.Fatalf("branch field missing; texts = %q", tt.Texts())
	}
	if branch.Bounds.X <= name.Bounds.X+name.Bounds.W-1 {
		t.Fatalf("name and branch are not side by side: name=%+v branch=%+v", name.Bounds, branch.Bounds)
	}
	tt.Scroll(ui.Point{X: 620, Y: 500}, 0, 2000)
	tt.Frame()
	commit, ok := tt.Find(S("tasks.space.autoCommit"))
	if !ok {
		t.Fatalf("auto commit missing; texts = %q", tt.Texts())
	}
	accept, ok := tt.Find(S("tasks.space.autoAccept"))
	if !ok {
		t.Fatalf("auto accept missing; texts = %q", tt.Texts())
	}
	if accept.X <= commit.X+commit.W-1 {
		t.Fatalf("auto commit and auto accept are not side by side: commit=%+v accept=%+v", commit, accept)
	}
	merge, ok := tt.Find(S("tasks.space.autoMerge"))
	if !ok {
		t.Fatalf("auto merge missing; texts = %q", tt.Texts())
	}
	pushTarget, ok := tt.Find(S("tasks.space.autoPushTarget"))
	if !ok {
		t.Fatalf("auto push target missing; texts = %q", tt.Texts())
	}
	if pushTarget.X <= merge.X+merge.W-1 {
		t.Fatalf("auto merge and auto push target are not side by side: merge=%+v push=%+v", merge, pushTarget)
	}
	if merge.Y <= commit.Y+commit.H-1 {
		t.Fatalf("auto merge should sit below auto commit: commit=%+v merge=%+v", commit, merge)
	}
}

// Auto accept, auto merge and target push are independent space settings; the
// form does not expose or send the deprecated feature-branch auto_push switch,
// and saving a repository with a remote records origin so the server has a
// push target.
func TestSpaceFormSavesDeliverySwitches(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost || r.Method == http.MethodPatch {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			bodies = append(bodies, string(b))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"space":{"id":"sp1","name":"demo","revision":2}}`))
			return
		}
		switch r.URL.Path {
		case "/v1/task-spaces", "/v1/task-spaces/sp1":
			_, _ = w.Write([]byte(`{"spaces":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[],"next":""}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", loaded: true, managing: true,
		spaces: []tasks.Space{{
			ID: "sp1", Name: "demo", BaseDir: t.TempDir(), TargetBranch: "main", Agent: "claude",
			Isolation: "direct", Delivery: "auto", AutoCommit: true, HumanReview: false,
			AutoMerge: true, AutoPushTarget: true,
		}}}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("sp1")
	sf := a.tasks.sf
	if !sf.AutoAccept || !sf.AutoCommit || !sf.AutoMerge || !sf.AutoPushTarget {
		t.Fatalf("loaded space auto commit=%v accept=%v merge=%v pushTarget=%v, want all true",
			sf.AutoCommit, sf.AutoAccept, sf.AutoMerge, sf.AutoPushTarget)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.space.autoAccept")) {
		t.Fatalf("auto accept field missing from the form; texts = %q", tt.Texts())
	}
	if tt.HasText("自动 Push（功能分支）") || tt.HasText("Auto push (feature branch)") {
		t.Fatalf("deprecated feature branch auto push field is still shown; texts = %q", tt.Texts())
	}
	sf.autoAcceptSig.Set(false)
	tt.Frame()
	if sf.AutoAccept {
		t.Fatal("auto accept checkbox did not update the form state")
	}
	sf.autoAcceptSig.Set(true)
	tt.Frame()
	if !sf.AutoAccept {
		t.Fatal("auto accept checkbox did not turn back on")
	}
	sf.autoPushTargetSig.Set(false)
	tt.Frame()
	if sf.AutoPushTarget {
		t.Fatal("auto push target checkbox did not update the form state")
	}
	sf.autoPushTargetSig.Set(true)
	sf.autoMergeSig.Set(false)
	tt.Frame()
	if !sf.AutoPushTarget || sf.AutoMerge {
		t.Fatalf("auto merge/target push signals did not update the form: merge=%v pushTarget=%v", sf.AutoMerge, sf.AutoPushTarget)
	}
	sf.autoMergeSig.Set(true)
	tt.Frame()
	if !sf.AutoMerge {
		t.Fatal("auto merge checkbox did not turn back on")
	}
	sf.repo = &tasks.RepoInfo{IsRepo: true, Branch: "main", Remotes: []string{"upstream", "origin"}}
	a.saveSpace()
	waitForApp(t, a, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(bodies) > 0
	})
	mu.Lock()
	body := bodies[len(bodies)-1]
	mu.Unlock()
	var saved map[string]any
	if err := json.Unmarshal([]byte(body), &saved); err != nil {
		t.Fatalf("saved space is not JSON: %v (%s)", err, body)
	}
	if _, ok := saved["auto_push"]; ok {
		t.Fatalf("saved space still sends deprecated auto_push: %s", body)
	}
	for key, want := range map[string]any{
		"auto_commit": true, "auto_merge": true, "auto_push_target": true,
		"human_review": false, "remote": "origin",
	} {
		if saved[key] != want {
			t.Fatalf("saved space[%s] = %v, want %v (body %s)", key, saved[key], want, body)
		}
	}
}

// Walking back out of the Tasks page unwinds the open form, detail and space
// manager before leaving for chat.
func TestTaskPageBackNavigation(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.openTasks()
	if !a.tasks.open {
		t.Fatal("openTasks did not open the window")
	}
	a.backTasks()
	if a.tasks.open {
		t.Fatal("backTasks did not close the window")
	}

	a.openTasks()
	a.tasks.space = "sp"
	a.openTaskDetail("task-1")
	a.backTasks()
	if !a.tasks.open || a.tasks.task != "" {
		t.Fatalf("backTasks closed the window or kept the detail: open=%v task=%q", a.tasks.open, a.tasks.task)
	}

	a.tasks.managing = true
	a.openSpaceForm("new")
	a.backTasks()
	if !a.tasks.open || a.tasks.sf != nil || a.tasks.spaceEdit != "" {
		t.Fatalf("backTasks did not close the space form: open=%v sf=%v edit=%q", a.tasks.open, a.tasks.sf, a.tasks.spaceEdit)
	}
	a.backTasks()
	if a.tasks.managing {
		t.Fatal("backTasks did not leave the space manager")
	}
	a.backTasks()
	if a.tasks.open {
		t.Fatal("final backTasks did not close the window")
	}
}

// The ticket list filters by state and title query, keeps the chip counts,
// and shows the filter controls and localized state labels.
func TestTaskListFilters(t *testing.T) {
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"s1","name":"demo"}]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[{"id":"t1","title":"Alpha","state":"backlog"},{"id":"t2","title":"Beta","state":"running"},{"id":"t3","title":"Gamma","state":"running"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(svc.Close)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "s1", loaded: true,
		spaces: []tasks.Space{{ID: "s1", Name: "demo"}},
		list: []tasks.Task{
			{ID: "t1", Title: "Alpha", State: tasks.StateBacklog},
			{ID: "t2", Title: "Beta", State: tasks.StateRunning},
			{ID: "t3", Title: "Gamma", State: tasks.StateRunning},
		},
	}
	a.screen.Set(ScreenTasks)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("Alpha") || !tt.HasText("Beta") || !tt.HasText("Gamma") {
		t.Fatalf("all tickets missing; texts = %q", tt.Texts())
	}
	if !tt.HasText(S("tasks.all")+" 3") || !tt.HasText(S("tasks.search")) || !tt.HasText(a.taskStateLabel(tasks.StateRunning)) {
		t.Fatalf("filter row missing labels; texts = %q", tt.Texts())
	}
	a.tasks.filter = string(tasks.StateRunning)
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if tt.HasText("Alpha") || !tt.HasText("Beta") || !tt.HasText("Gamma") {
		t.Fatalf("state filter wrong; texts = %q", tt.Texts())
	}
	a.tasks.query = "gam"
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if tt.HasText("Alpha") || tt.HasText("Beta") || !tt.HasText("Gamma") {
		t.Fatalf("query filter wrong; texts = %q", tt.Texts())
	}
}

// The list groups tickets by state in lifecycle order under a stage heading
// with its count, shows the ticket number ahead of the title, queued position
// and running time, and goes flat when a state is pinned.
func TestTasksListGroupsByState(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	now := time.Now()
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "s1", loaded: true, view: "list",
		spaces: []tasks.Space{{ID: "s1", Name: "demo"}},
		list: []tasks.Task{
			{ID: "r1", Number: 1, Title: "Refactor connector", State: tasks.StateRunning, UpdatedAt: now.Add(-12 * time.Minute)},
			{ID: "r2", Number: 2, Title: "Second runner", State: tasks.StateRunning, UpdatedAt: now.Add(-3 * time.Minute)},
			{ID: "q1", Number: 24, Position: 1, Title: "Fix SSH reconnect", State: tasks.StateQueued},
			{ID: "d1", Number: 30, Title: "Done ticket", State: tasks.StateDone},
		},
		queueRuns: map[string]tasks.Run{
			"r1": {ID: "run1", TaskID: "r1", Seq: 1, State: tasks.RunRunning, CreatedAt: now.Add(-12 * time.Minute)},
		},
	}
	a.screen.Set(ScreenTasks)

	tt := ui.NewTester(a.View, 700, 820)
	tt.Frame()
	runningHead := a.taskStateLabel(tasks.StateRunning)
	queuedHead := a.taskStateLabel(tasks.StateQueued)
	doneHead := a.taskStateLabel(tasks.StateDone)
	for _, want := range []string{runningHead, queuedHead, doneHead, "#1 Refactor connector", "#24 Fix SSH reconnect", "Queue #1", "12m"} {
		if !tt.HasText(want) {
			t.Fatalf("grouped list missing %q; texts = %q", want, tt.Texts())
		}
	}
	if tt.HasText(a.taskStateLabel(tasks.StateBlocked)) {
		t.Fatal("empty state group should not render a heading")
	}

	a.tasks.filter = string(tasks.StateRunning)
	tt = ui.NewTester(a.View, 700, 820)
	tt.Frame()
	// The other stages' cards are filtered out, so a bare stage name for them
	// can only be a group heading (chips and pills carry counts or sit on a
	// running card).
	hasBare := func(label string) bool {
		for _, text := range tt.Texts() {
			if text == label {
				return true
			}
		}
		return false
	}
	if hasBare(queuedHead) || hasBare(doneHead) {
		t.Fatalf("state filter kept a group heading; texts = %q", tt.Texts())
	}
	if !tt.HasText("Refactor connector") || !tt.HasText("Second runner") {
		t.Fatalf("running tasks missing under state filter; texts = %q", tt.Texts())
	}
	if tt.HasText("Fix SSH reconnect") || tt.HasText("Done ticket") {
		t.Fatalf("other states leaked through the filter; texts = %q", tt.Texts())
	}
}

// The page starts at the top: the header sits in the top bar and the ticket
// list begins right under it, not centred halfway down the window.
func TestTaskPageStartsAtTheTop(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "s1", loaded: true,
		spaces: []tasks.Space{{ID: "s1", Name: "demo", TargetBranch: "main", Agent: "pi"}},
		list:   []tasks.Task{{ID: "t1", Title: "Alpha", State: tasks.StateBacklog}},
	}
	a.screen.Set(ScreenTasks)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	title, ok := tt.Find(S("tasks.title"))
	if !ok || title.Y > 80 {
		t.Fatalf("page header not at the top: %+v ok=%v", title, ok)
	}
	card, ok := tt.Find("Alpha")
	if !ok || card.Y > 320 {
		t.Fatalf("ticket list starts too low: %+v ok=%v", card, ok)
	}
}

// While the list holds a task that is still moving the panel arms its own
// silent reread; once everything is terminal it stops arming.
func TestTasksAutoPollWhileActive(t *testing.T) {
	var detailReads atomic.Int32
	gate := make(chan struct{})
	var gateDetail atomic.Bool
	var active atomic.Bool
	active.Store(true)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case r.URL.Path == "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo","revision":1}]}`))
		case r.URL.Path == "/v1/tasks/t1":
			detailReads.Add(1)
			if gateDetail.Load() {
				select {
				case <-gate:
					fmt.Fprint(w, `{"task":{"id":"t1","state":"running"}}`)
				case <-r.Context().Done():
				}
				return
			}
			fmt.Fprint(w, `{"task":{"id":"t1","state":"running"},"runs":[]}`)
		case r.URL.Path == "/v1/task-events":
			fmt.Fprint(w, `{"events":[]}`)
		case r.URL.Path == "/v1/tasks":
			state := "done"
			if active.Load() {
				state = "running"
			}
			_, _ = fmt.Fprintf(w, `{"tasks":[{"id":"t1","space_id":"sp1","title":"work","state":%q,"revision":1}],"next":""}`, state)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	defer ts.CloseClientConnections()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(sst *store.Settings) {
		sst.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: ts.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	// Board refreshes do not prefetch running task details for elapsed times.
	a.tasks = &tasksOverview{open: true, env: "relay", space: "sp1", loaded: true, view: "board"}
	a.screen.Set(ScreenTasks)

	old := tasksPollInterval
	tasksPollInterval = 30 * time.Millisecond
	defer func() { tasksPollInterval = old }()

	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.loaded && !a.tasks.loading && len(a.tasks.list) == 1
	})
	if !a.tasks.pollArmed {
		t.Fatal("active task did not arm the poll")
	}

	detailReads.Store(0)
	gateDetail.Store(true)
	a.openTaskDetail("t1")
	startRev := a.tasks.rev
	waitForApp(t, a, func() bool { return detailReads.Load() > 0 && a.tasks.rev >= startRev+2 })
	close(gate)
	waitForApp(t, a, func() bool { return a.tasks.detail != nil })
	if detailReads.Load() != 1 {
		t.Fatalf("poll superseded slow detail request: %d reads", detailReads.Load())
	}
	a.closeTaskDetail()

	active.Store(false)
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks.loaded && !a.tasks.loading && len(a.tasks.list) == 1 && a.tasks.list[0].State == tasks.StateDone
	})
	waitForApp(t, a, func() bool { return !a.tasks.pollArmed })
	time.Sleep(4 * tasksPollInterval)
	a.drainPending()
	if a.tasks.pollArmed {
		t.Fatal("poll stayed armed after every task finished")
	}
	a.closeTasks()
}

// One connection is one Tasks server, however many runtimes it serves, and a
// disabled connection is not offered at all.
func TestTaskEnvsOnePerConnection(t *testing.T) {
	t.Setenv("HERDR_SOCKET_PATH", "/tmp/default.sock")
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{
			{ID: "lap", Kind: core.KindHermes, ConnectionID: "lap", Name: "Laptop", Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9443"},
			{ID: "lap-herdr", Kind: core.KindHerdrTUI, ConnectionID: "lap", Name: "Laptop", Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9443"},
			{ID: "off", Kind: core.KindHerdrTUI, ConnectionID: "off", Name: "Old box", Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9555"},
			{ID: "other", Kind: core.KindHerdrTUI, Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9666"},
			{ID: "local-herdr", Kind: core.KindHerdrTUI, Addr: "/tmp/local.sock"},
			{ID: "other-socket", Kind: core.KindHerdrTUI, Addr: "/tmp/other.sock"},
			{ID: "default-socket", Kind: core.KindHerdrTUI},
		}
		st.Access = map[core.SourceID]store.SourceAccess{"off": {Disabled: true}}
	})
	a.rememberSecret("lap", "token", "s3cret")
	envs := a.taskEnvs()
	if len(envs) != 2 {
		t.Fatalf("envs = %+v, want one per enabled connection", envs)
	}
	if envs[0].Name != "Laptop" || envs[0].Token != "s3cret" {
		t.Fatalf("env = %+v, want the connection name and its shared token", envs[0])
	}
	a.tasks = &tasksOverview{env: envs[0].Source}
	seed := func(id core.SourceID) {
		a.client.SeedSessions(id, []core.Session{{ID: "session", Workspace: "same-ws"}})
	}
	seed("other")
	seed("off")
	seed("other-socket")
	seed("default-socket")
	if s, ok := a.taskWorkspaceSession("same-ws"); ok {
		t.Fatalf("matched another connection: %s", s.Source)
	}
	seed("lap-herdr")
	if s, ok := a.taskWorkspaceSession("same-ws"); !ok || s.Source != "lap-herdr" {
		t.Fatalf("missing sibling source: %s", s.Source)
	}
	a.tasks.env = "local"
	if s, ok := a.taskWorkspaceSession("same-ws"); ok {
		t.Fatalf("matched wrong local socket: %s", s.Source)
	}
	seed("local-herdr")
	if s, ok := a.taskWorkspaceSession("same-ws"); !ok || s.Source != "local-herdr" {
		t.Fatalf("missing local source: %s", s.Source)
	}
}

// On a phone the space form runs to the bottom of its own screen: the save
// row sits at the foot of the page instead of above a blank band left for the
// list's dock, which is not on this screen.
func TestSpaceFormFillsPhoneScreen(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "android"
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "s1", loaded: true,
		spaces: []tasks.Space{{ID: "s1", Name: "demo"}}}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("new")
	longName := strings.Repeat("Integration ", 8) + "agent"
	a.tasks.agents = []tasks.Agent{{ID: "ag_1", Name: longName, Kind: "pi"}}
	const w, h = 390, 844
	tt := ui.NewTester(a.View, w, h)
	tt.Frame()
	save, ok := tt.Find(S("tasks.spaces.save"))
	if !ok {
		t.Fatal("save button missing")
	}
	if bottom := save.Y + save.H; bottom < h-36 || bottom > h-12 {
		t.Fatalf("save row bottom = %.0f, want it at the foot of the %d-high screen (rect %+v)", bottom, h, save)
	}
	if err := tt.Click(S("tasks.agent.none")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	opt, ok := tt.AccessByRole(ui.RoleListItem, longName)
	if !ok || opt.Bounds.X < 0 || opt.Bounds.X+opt.Bounds.W > w || opt.Bounds.H < TouchTarget {
		t.Fatalf("phone option bounds: %+v", opt.Bounds)
	}
	if err := tt.Click(longName); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, open := tt.AccessByRole(ui.RoleListItem, longName); open || a.tasks.sf.AgentID != "ag_1" {
		t.Fatalf("selected agent=%q open=%v", a.tasks.sf.AgentID, open)
	}
}

// On a desktop the Tasks page is a floating window nine tenths of the app in
// each direction, centred, with a close button in its top right instead of a
// back arrow.
func TestTasksIsACentredWindow(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "s1", loaded: true,
		spaces: []tasks.Space{{ID: "s1", Name: "demo"}},
		list:   []tasks.Task{{ID: "t1", Title: "Alpha", State: tasks.StateReview}}}
	a.screen.Set(ScreenChat)
	const w, h = 1240, 820
	tt := ui.NewTester(a.View, w, h)
	tt.Frame()
	dialog, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.title"))
	if !ok {
		t.Fatal("tasks window not found as a dialog")
	}
	if want := float32(w) * 0.9; dialog.Bounds.W < want-4 || dialog.Bounds.W > want+4 {
		t.Fatalf("window width = %.0f, want %.0f", dialog.Bounds.W, want)
	}
	if want := float32(h) * 0.9; dialog.Bounds.H < want-4 || dialog.Bounds.H > want+4 {
		t.Fatalf("window height = %.0f, want %.0f", dialog.Bounds.H, want)
	}
	if cx := dialog.Bounds.X + dialog.Bounds.W/2; cx < w/2-4 || cx > w/2+4 {
		t.Fatalf("window not centred: centre x = %.0f", cx)
	}
	if _, ok := tt.AccessNamed(S("tasks.close")); !ok {
		t.Fatal("close button missing")
	}
	if _, ok := tt.AccessNamed(S("tasks.back")); ok {
		t.Fatal("back button still shown on the desktop window")
	}
	a.tasks.spaces[0].Name = strings.Repeat("Long space ", 10)
	tt.Resize(680, h)
	tt.Frame()
	dialog, ok = tt.AccessByRole(ui.RoleDialog, S("tasks.title"))
	if !ok {
		t.Fatal("resized dialog missing")
	}
	for _, key := range []string{"tasks.view.board", "tasks.view.list", "tasks.view.queue", "tasks.view.inbox", "tasks.new"} {
		r, ok := tt.Find(S(key))
		if !ok || r.W <= 0 || r.X < dialog.Bounds.X || r.X+r.W > dialog.Bounds.X+dialog.Bounds.W {
			t.Errorf("%s outside narrow dialog: %+v", key, r)
		}
	}
	// Returning to the selected space must also leave an auxiliary view.
	a.tasks.view, a.tasks.spaceView = "inbox", "board"
	a.tasks.query, a.tasks.filter = "Alpha", "needs"
	a.tasks.querySig = ui.NewSignal("Alpha")
	a.refresh()
	tt.Frame()
	if err := tt.Click(a.tasks.spaces[0].Name); err != nil {
		t.Fatal(err)
	}
	if a.tasks.view != "board" || a.tasks.space != "s1" {
		t.Fatalf("returned to %q / %q", a.tasks.space, a.tasks.view)
	}
	if a.tasks.query != "Alpha" || a.tasks.filter != "needs" {
		t.Fatal("returning cleared filters")
	}
	waitForApp(t, a, func() bool { return !a.tasks.loading })
}

// Closing the window keeps what was open: the environment, space, filters,
// open ticket and where every list was scrolled to.
func TestTasksKeepsStateAcrossReopen(t *testing.T) {
	base := capabilitiesServer(t, true)
	var revision atomic.Int32
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/tasks/t1":
			fmt.Fprintf(w, `{"task":{"id":"t1","space_id":"s1","state":"done","revision":%d}}`, revision.Add(1))
		case "/v1/task-events":
			if r.URL.Query().Get("after") != "42" {
				t.Errorf("lost timeline cursor: %s", r.URL)
			}
			fmt.Fprint(w, `{"events":[]}`)
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
	defer svc.Close()
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.openTasks()
	cards, detail := a.tasks.cardsScroll, a.tasks.detailScroll
	a.tasks.space = "s1"
	a.tasks.filter = string(tasks.StateReview)
	a.tasks.query = "alp"
	if a.tasks.querySig != nil {
		a.tasks.querySig.Set("alp")
	}
	a.tasks.task = "t1"
	a.tasks.detail = &tasks.Task{ID: "t1", State: tasks.StateRunning}
	a.tasks.events = []tasks.Event{{Seq: 42}}
	draft := ui.NewSignal("draft")
	a.tasks.followUpSig = draft
	a.closeTasks()
	if a.tasks.open {
		t.Fatal("closeTasks left the window open")
	}
	a.openTasks()
	if a.tasks.space != "s1" || a.tasks.filter != string(tasks.StateReview) || a.tasks.query != "alp" || a.tasks.task != "t1" {
		t.Fatalf("reopen lost state: space=%q filter=%q query=%q task=%q", a.tasks.space, a.tasks.filter, a.tasks.query, a.tasks.task)
	}
	if a.tasks.querySig == nil || a.tasks.querySig.Get() != "alp" {
		t.Fatal("reopen lost the search field's value")
	}
	if a.tasks.cardsScroll != cards || a.tasks.detailScroll != detail {
		t.Fatal("reopen replaced the scroll state")
	}
	waitForApp(t, a, func() bool { return a.tasks.detail != nil && a.tasks.detail.State == tasks.StateDone })
	a.refreshTasksNow()
	waitForApp(t, a, func() bool { return a.tasks.detail.Revision == 2 })
	if a.tasks.followUpSig != draft || draft.Peek() != "draft" || len(a.tasks.events) != 1 {
		t.Fatal("refresh lost the draft or timeline")
	}
}

// The board groups tasks into six fixed columns, including canceled ones, and
// the "Needs you" filter keeps only review and blocked tasks.
func TestTaskBoardGroupsAndNeedsYou(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "s1", loaded: true, view: "board",
		spaces: []tasks.Space{{ID: "s1", Name: "demo"}},
		list: []tasks.Task{
			{ID: "t-backlog", Title: "Backlog task", State: tasks.StateBacklog},
			{ID: "t-queued", Title: "Queued task", State: tasks.StateQueued},
			{ID: "t-running", Title: "Running task", State: tasks.StateRunning},
			{ID: "t-integrating", Title: "Integrating task", State: tasks.StateIntegrating},
			{ID: "t-review", Title: "Review task", State: tasks.StateReview},
			{ID: "t-blocked", Title: "Blocked task", State: tasks.StateBlocked},
			{ID: "t-done", Title: "Done task", State: tasks.StateDone},
			{ID: "t-canceled", Title: "Canceled task", State: tasks.StateCanceled},
		},
	}
	a.screen.Set(ScreenTasks)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, key := range []string{
		"tasks.board.backlog", "tasks.board.queued", "tasks.board.running",
		"tasks.board.review", "tasks.board.done", "tasks.board.canceled",
	} {
		if !tt.HasText(S(key)) {
			t.Fatalf("board missing column %q; texts = %q", S(key), tt.Texts())
		}
	}
	if !tt.HasText("Canceled task") {
		t.Fatalf("board missing the canceled card; texts = %q", tt.Texts())
	}

	sigBefore := a.tasksSignature()
	a.tasks.filter = "needs"
	if a.tasksSignature() == sigBefore {
		t.Fatal("tasksSignature did not change for the needs filter")
	}
	needs := a.filteredTasks(a.tasks)
	if len(needs) != 2 {
		t.Fatalf("needs filter kept %d tasks, want review+blocked only: %+v", len(needs), needs)
	}
	for _, tk := range needs {
		if tk.State != tasks.StateReview && tk.State != tasks.StateBlocked {
			t.Fatalf("needs filter kept %s (%s)", tk.Title, tk.State)
		}
	}

	if err := tt.Click(S("tasks.view.list")); err != nil {
		t.Fatalf("click list chip: %v", err)
	}
	tt.Frame()
	if a.tasks.view == "board" {
		t.Fatal("list chip did not leave the board")
	}
	if !tt.HasText("Review task") || !tt.HasText("Blocked task") {
		t.Fatalf("list cards missing after switching back; texts = %q", tt.Texts())
	}
}

// The create form sends priority, rejects a non-numeric priority without a
// request, and does not offer a dependency picker (follow-ups belong under the
// existing task instead). The edit form keeps it.
func TestTaskFormCarriesPriorityAndNoDeps(t *testing.T) {
	type created struct {
		Priority int      `json:"priority"`
		Deps     []string `json:"deps"`
	}
	var mu sync.Mutex
	var posts []created
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tasks" && r.Method == http.MethodPost:
			var c created
			_ = json.NewDecoder(r.Body).Decode(&c)
			mu.Lock()
			posts = append(posts, c)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"task":{"id":"t3","space_id":"sp1","title":"X","revision":1,"state":"backlog"}}`))
		case r.URL.Path == "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[],"next":""}`))
		case r.URL.Path == "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo"}]}`))
		default:
			_, _ = w.Write([]byte(`{"task":{"id":"t3","space_id":"sp1","title":"X","revision":1,"state":"backlog"}}`))
		}
	}))
	defer ts.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(sst *store.Settings) {
		sst.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: ts.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "sp1", loaded: true,
		list: []tasks.Task{
			{ID: "t1", SpaceID: "sp1", Title: "backlog task", State: tasks.StateBacklog},
			{ID: "t2", SpaceID: "sp1", Title: "done task", State: tasks.StateDone},
		},
	}
	a.screen.Set(ScreenTasks)

	a.openTaskCreate()
	a.tasks.autoStart = false
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.field.priority")) {
		t.Fatalf("create form missing priority field; texts = %q", tt.Texts())
	}
	if tt.HasText(S("tasks.field.deps")) || tt.HasText(S("tasks.field.depsHint")) {
		t.Fatalf("create form should not offer dependencies; texts = %q", tt.Texts())
	}
	a.tasks.titleSig.Set("X")
	a.tasks.newPrioSig.Set("5")
	tt.Frame()
	a.createTask()
	waitForApp(t, a, func() bool {
		mu.Lock()
		n := len(posts)
		mu.Unlock()
		return n == 1 && !a.tasks.creating && !a.tasks.createBusy
	})
	mu.Lock()
	got := posts[0]
	mu.Unlock()
	if got.Priority != 5 || len(got.Deps) != 0 {
		t.Fatalf("create body = %+v, want priority 5 with no deps", got)
	}

	a.openTaskCreate()
	if !a.tasks.creating {
		t.Fatalf("second create form did not open: space=%q task=%q", a.tasks.space, a.tasks.task)
	}
	a.tasks.titleSig.Set("Y")
	a.tasks.newTitle = "Y"
	a.tasks.newPrioSig.Set("abc")
	a.tasks.newPriority = "abc"
	if a.tasks.newTitle != "Y" || a.tasks.newPriority != "abc" {
		t.Fatalf("form state = title %q prio %q", a.tasks.newTitle, a.tasks.newPriority)
	}
	a.createTask()
	if a.tasks.createErr != S("tasks.field.priorityBad") {
		t.Fatalf("bad priority err = %q", a.tasks.createErr)
	}
	mu.Lock()
	n := len(posts)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("bad priority posted %d requests, want 1", n)
	}
	a.closeTasks()
}

// The desktop window must not be built anew on every frame the app redraws:
// while it is open, an unrelated refresh leaves the window (and its body, when
// nothing it shows moved) exactly as it was, so clicks and scrolling don't
// pay for a rebuild of a nine-tenths window.
func TestTasksWindowSurvivesUnrelatedFrames(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "s1", loaded: true,
		spaces: []tasks.Space{{ID: "s1", Name: "demo"}},
		list:   []tasks.Task{{ID: "t1", Title: "Alpha", State: tasks.StateReview}}}
	a.screen.Set(ScreenChat)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	n := len(tt.Remakes())
	a.refresh()
	tt.Frame()
	for _, r := range tt.Remakes()[n:] {
		if r.Remade() && strings.Contains(r.At, "tasks.go") {
			t.Fatalf("%s made %d nodes anew (%s)", r.At, r.Made, r.Cause)
		}
	}
}

// On a desktop the create, edit and space forms are cards over the window,
// not full-page takeovers: the ticket list stays visible behind the create
// form, and the card is far smaller than the window.
func TestTaskFormsFloatOverTheDesktopWindow(t *testing.T) {
	svc := capabilitiesServer(t, true)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "s1", loaded: true,
		spaces: []tasks.Space{{ID: "s1", Name: "demo"}},
		list:   []tasks.Task{{ID: "t1", Title: "Alpha", State: tasks.StateReview}}}
	a.screen.Set(ScreenChat)
	tt := ui.NewTester(a.View, 1240, 820)

	a.openTaskCreate()
	tt.Frame()
	dlg, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.new"))
	if !ok {
		t.Fatal("create form is not a dialog")
	}
	if dlg.Bounds.W > 600 || dlg.Bounds.H > 620 {
		t.Fatalf("create dialog is too big: %+v", dlg.Bounds)
	}
	if !tt.HasText("Alpha") {
		t.Fatalf("list behind the create dialog disappeared; texts = %q", tt.Texts())
	}
	a.closeTaskCreate()

	a.tasks.detail = &tasks.Task{ID: "t1", SpaceID: "s1", Title: "Alpha", State: tasks.StateBacklog, Revision: 1}
	a.openTaskEdit()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.edit")); !ok {
		t.Fatal("edit form is not a dialog")
	}
	a.closeTaskEdit()

	a.openSpaceForm("new")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.spaces.new")); !ok {
		t.Fatal("space form is not a dialog")
	}
	if !tt.HasText("Alpha") && !tt.HasText("demo") {
		t.Fatalf("page behind the space dialog disappeared; texts = %q", tt.Texts())
	}
}

// In the desktop dialog the directory picker and repository inspection still
// appear: the card's key follows the picking and inspection state, which is
// what repaints those parts without touching the text fields.
func TestSpaceFormDirPickerInDesktopDialog(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/git/browse":
			_, _ = w.Write([]byte(`{"dir":"/srv","entries":[{"name":"app","is_repo":true},{"name":"docs","is_repo":false}]}`))
		case "/v1/git/inspect":
			_, _ = w.Write([]byte(`{"is_repo":true,"branch":"master","branches":["master","dev"],"has_commits":true}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[],"next":""}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", loaded: true}
	a.screen.Set(ScreenChat)
	a.openSpaceForm("new")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("tasks.space.pick")); err != nil {
		t.Fatalf("choose folder button: %v", err)
	}
	waitForApp(t, a, func() bool { return a.tasks.sf != nil && a.tasks.sf.listing != nil })
	tt.Frame()
	if !a.tasks.sf.picking {
		t.Fatal("picking did not start")
	}
	for _, want := range []string{S("tasks.space.pickTitle"), "app", "docs"} {
		if !tt.HasText(want) {
			t.Fatalf("picker missing %q after clicking Choose folder; texts = %q", want, tt.Texts())
		}
	}
	a.pickSpaceDir("/srv/app")
	waitForApp(t, a, func() bool { return a.tasks.sf != nil && a.tasks.sf.repo != nil })
	tt.Frame()
	if !tt.HasText(S("tasks.space.repoOk") + " · " + "master") {
		t.Fatalf("inspect result not shown; texts = %q", tt.Texts())
	}
}

// The folder picker opens as a dialog with path controls, filters entries in
// place and navigates through folders and breadcrumbs. Choosing the folder
// closes it and fills the form's directory field.
func TestSpaceFormDirPickerFiltersAndNavigates(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/git/browse":
			switch r.URL.Query().Get("dir") {
			case "/srv/app":
				_, _ = w.Write([]byte(`{"dir":"/srv/app","parent":"/srv","entries":[{"name":"cmd","is_repo":false},{"name":"pkg","is_repo":true}]}`))
			default:
				_, _ = w.Write([]byte(`{"dir":"/srv","parent":"/","entries":[{"name":"app","is_repo":true},{"name":"docs","is_repo":false},{"name":"alpine","is_repo":false}]}`))
			}
		case "/v1/git/inspect":
			_, _ = w.Write([]byte(`{"is_repo":true,"branch":"master","branches":["master","dev"],"has_commits":true}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[],"next":""}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", loaded: true}
	a.screen.Set(ScreenChat)
	a.openSpaceForm("new")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("tasks.space.pick")); err != nil {
		t.Fatalf("browse button: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.sf != nil && a.tasks.sf.listing != nil
	})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.space.pickTitle")); !ok {
		t.Fatalf("picker is not a dialog; texts = %q", tt.Texts())
	}
	for _, key := range []string{"tasks.space.pickUp", "tasks.space.pickHome", "tasks.space.pickRefresh", "tasks.space.pickHere"} {
		if _, ok := tt.AccessNamed(S(key)); !ok && !tt.HasText(S(key)) {
			t.Fatalf("picker missing %s; texts = %q", key, tt.Texts())
		}
	}
	filter, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.space.pickFilter"))
	if !ok {
		t.Fatalf("picker filter field missing; texts = %q", tt.Texts())
	}
	tt.ClickAt(filter.Bounds.Center())
	tt.Frame()
	tt.Type("alp")
	tt.Frame()
	if !tt.HasText("alpine") || tt.HasText("docs") {
		t.Fatalf("filter did not narrow the list; texts = %q", tt.Texts())
	}
	a.tasks.sf.pickFilterSig.Set("")
	tt.Frame()
	if !tt.HasText("docs") {
		t.Fatalf("clearing the filter did not restore the list; texts = %q", tt.Texts())
	}
	if err := tt.Click("app"); err != nil {
		t.Fatalf("open app folder: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.sf != nil && a.tasks.sf.listing != nil && a.tasks.sf.listing.Dir == "/srv/app"
	})
	tt.Frame()
	if !tt.HasText("pkg") {
		t.Fatalf("navigated folder entries missing; texts = %q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "/srv"); !ok {
		t.Fatalf("breadcrumb for /srv missing; texts = %q", tt.Texts())
	}
	if err := tt.Click("/srv"); err != nil {
		t.Fatalf("breadcrumb /srv: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.sf.listing != nil && a.tasks.sf.listing.Dir == "/srv"
	})
	tt.Frame()
	if !tt.HasText("docs") {
		t.Fatalf("breadcrumb did not return to /srv; texts = %q", tt.Texts())
	}
	if err := tt.Click("app"); err != nil {
		t.Fatalf("reopen app folder: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.sf.listing != nil && a.tasks.sf.listing.Dir == "/srv/app"
	})
	tt.Frame()
	if err := tt.Click(S("tasks.space.pickHere")); err != nil {
		t.Fatalf("use this folder: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.sf != nil && !a.tasks.sf.picking && a.tasks.sf.BaseDir == "/srv/app" && a.tasks.sf.repo != nil
	})
	tt.Frame()
	if _, open := tt.AccessByRole(ui.RoleDialog, S("tasks.space.pickTitle")); open {
		t.Fatalf("picker stayed open after choosing a folder; texts = %q", tt.Texts())
	}
	if !tt.HasText(S("tasks.space.repoOk") + " · " + "master") {
		t.Fatalf("repo status missing after pick; texts = %q", tt.Texts())
	}

	// Escape dismisses the picker without closing the space form.
	if err := tt.Click(S("tasks.space.pick")); err != nil {
		t.Fatalf("reopen picker: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.sf.picking && a.tasks.sf.listing != nil
	})
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if a.tasks.sf.picking || a.tasks.spaceEdit != "new" {
		t.Fatalf("Escape left picking=%v edit=%q", a.tasks.sf.picking, a.tasks.spaceEdit)
	}
}

// A failed listing shows the error inside the picker and Retry repeats the
// same request rather than the previous folder.
func TestSpaceFormDirPickerErrorRetry(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/git/browse":
			if r.URL.Query().Get("dir") == "/missing" {
				mu.Lock()
				attempts++
				n := attempts
				mu.Unlock()
				if n == 1 {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"code":"missing_dir","message":"no such folder"}}`))
					return
				}
			}
			_, _ = w.Write([]byte(`{"dir":"/srv","parent":"/","entries":[{"name":"app","is_repo":true}]}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[],"next":""}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", loaded: true}
	a.screen.Set(ScreenChat)
	a.openSpaceForm("new")
	a.tasks.sf.BaseDir = "/missing"
	a.openDirPicker()
	waitForApp(t, a, func() bool {
		return a.tasks.sf != nil && a.tasks.sf.listErr != "" && !a.tasks.sf.listBusy
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.space.pickFail")) || !tt.HasText("no such folder") {
		t.Fatalf("inline listing error missing; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("action.retry")); err != nil {
		t.Fatalf("retry listing: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.sf != nil && a.tasks.sf.listErr == "" && a.tasks.sf.listing != nil
	})
	tt.Frame()
	if !tt.HasText("app") {
		t.Fatalf("retry did not load the folder; texts = %q", tt.Texts())
	}
}

// On a phone the folder picker is a full-width sheet above the form, with
// thumb-high rows and footer actions that stay inside the screen.
func TestSpaceFormDirPickerPhoneSheet(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/git/browse":
			if r.URL.Query().Get("dir") == "/srv/app" {
				_, _ = w.Write([]byte(`{"dir":"/srv/app","parent":"/srv","entries":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"dir":"/srv","parent":"/","entries":[{"name":"app","is_repo":true},{"name":"docs","is_repo":false}]}`))
		case "/v1/git/inspect":
			_, _ = w.Write([]byte(`{"is_repo":true,"branch":"main","branches":["main"],"has_commits":true}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[],"next":""}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	})
	ts := httptest.NewServer(api)
	defer ts.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "ios"
	a.setSettings(func(sst *store.Settings) {
		sst.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: ts.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "s1", loaded: true,
		spaces: []tasks.Space{{ID: "s1", Name: "demo"}}}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("new")
	const w, h = 390, 844
	tt := ui.NewTester(a.View, w, h)
	tt.Frame()
	if err := tt.Click(S("tasks.space.pick")); err != nil {
		t.Fatalf("phone browse button: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.sf != nil && a.tasks.sf.listing != nil
	})
	tt.Frame()
	dlg, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.space.pickTitle"))
	if !ok {
		t.Fatalf("phone picker dialog missing; texts = %q", tt.Texts())
	}
	if dlg.Bounds.X < 0 || dlg.Bounds.X+dlg.Bounds.W > w+1 || dlg.Bounds.H > h {
		t.Fatalf("phone picker does not fit the screen: %+v", dlg.Bounds)
	}
	if dlg.Bounds.W < w-2 {
		t.Fatalf("phone picker is not full width: %+v", dlg.Bounds)
	}
	app, ok := tt.Find("app")
	if !ok || app.H < TouchTarget || app.X < 0 || app.X+app.W > w {
		t.Fatalf("phone folder row bounds = %+v ok=%v", app, ok)
	}
	here, ok := tt.Find(S("tasks.space.pickHere"))
	if !ok || here.H < TouchTarget || here.X < 0 || here.X+here.W > w {
		t.Fatalf("phone use-folder button bounds = %+v ok=%v", here, ok)
	}
	if err := tt.Click("app"); err != nil {
		t.Fatalf("phone open app folder: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.sf != nil && a.tasks.sf.listing != nil && a.tasks.sf.listing.Dir == "/srv/app"
	})
	tt.Frame()
	if err := tt.Click(S("tasks.space.pickHere")); err != nil {
		t.Fatalf("phone use this folder: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.sf != nil && !a.tasks.sf.picking && a.tasks.sf.BaseDir == "/srv/app"
	})
}

func TestSpaceFormModelCatalogAndSave(t *testing.T) {
	var mu sync.Mutex
	var saved []byte
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/task-spaces/models":
			if r.URL.Query().Get("agent") != "pi" {
				_, _ = w.Write([]byte(`{"agent":"","default":"","models":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"agent":"pi","default":"group/dsv41","models":["group/dsv41","xy-codex/gpt-6-astra"]}`))
		case "/v1/task-spaces":
			if r.Method == http.MethodPost || r.Method == http.MethodPatch {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				saved = append([]byte(nil), b...)
				mu.Unlock()
				_, _ = w.Write([]byte(`{"space":{"id":"sp1","name":"demo","agent":"pi","model":"xy-codex/gpt-6-astra"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"spaces":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[],"next":""}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", loaded: true}
	a.screen.Set(ScreenChat)
	a.openSpaceForm("new")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if a.tasks.sf.agentSig == nil || a.tasks.sf.modelSig == nil {
		t.Fatal("space form signals were not created")
	}
	a.tasks.sf.agentSig.Set("pi")
	tt.Frame()
	waitForApp(t, a, func() bool {
		return a.tasks.sf != nil && len(a.tasks.sf.models) > 0
	})
	tt.Frame()
	if _, ok := tt.AccessNamed("xy-codex/gpt-6-astra"); !ok && !tt.HasText("xy-codex/gpt-6-astra") {
		if err := tt.Click(S("tasks.space.model")); err != nil {
			t.Fatalf("model field: %v", err)
		}
		tt.Frame()
	}
	if _, ok := tt.AccessNamed("xy-codex/gpt-6-astra"); !ok && !tt.HasText("xy-codex/gpt-6-astra") {
		t.Fatalf("model option not shown; texts = %q", tt.Texts())
	}
	sf := a.tasks.sf
	sf.Name = "demo"
	sf.BaseDir = t.TempDir()
	sf.Branch = "main"
	sf.Concurrency = "2"
	if sf.modelSig == nil {
		t.Fatal("model signal was not created")
	}
	if err := tt.Click("xy-codex/gpt-6-astra"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.saveSpace()
	waitForApp(t, a, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(saved) > 0
	})
	mu.Lock()
	body := string(saved)
	mu.Unlock()
	var got struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || got.Model != "xy-codex/gpt-6-astra" {
		t.Fatalf("saved space model = %q (err=%v), body = %s", got.Model, err, body)
	}
}

// The space form saves the execution settings: isolation, delivery, the
// advanced switches, timeout and workspace instructions.
func TestSpaceFormSavesExecutionSettings(t *testing.T) {
	var mu sync.Mutex
	var saved []byte
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/task-spaces":
			if r.Method == http.MethodPost || r.Method == http.MethodPatch {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				saved = append([]byte(nil), b...)
				mu.Unlock()
				_, _ = w.Write([]byte(`{"space":{"id":"sp1","name":"demo","isolation":"worktree"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"spaces":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[],"next":""}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", loaded: true, managing: true}
	a.screen.Set(ScreenTasks)
	a.openSpaceForm("new")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	sf := a.tasks.sf
	sf.Name = "demo"
	sf.BaseDir = t.TempDir()
	sf.Branch = "main"
	sf.Agent = "claude"
	sf.Concurrency = "2"
	sf.Isolation = "worktree"
	sf.Delivery = "auto"
	sf.AutoAccept = true
	sf.AutoMerge = true
	sf.AutoRetry = true
	sf.MaxAutoRetries = "3"
	sf.TimeoutSeconds = "1800"
	sf.Instructions = "Always run the tests before finishing."
	a.saveSpace()
	waitForApp(t, a, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(saved) > 0
	})
	mu.Lock()
	body := string(saved)
	mu.Unlock()
	for _, want := range []string{
		`"isolation":"worktree"`, `"delivery":"auto"`, `"auto_merge":true`, `"human_review":false`,
		`"auto_retry":true`, `"max_auto_retries":3`, `"timeout_seconds":1800`,
		`"instructions":"Always run the tests before finishing."`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("saved space body = %s, want %s", body, want)
		}
	}
}

// A settled task's follow-up input posts the followup action, while a running
// task still steers.
func TestTaskDetailFollowupUsesFollowupAction(t *testing.T) {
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
	task, err := st.CreateTask(ctx, tasks.Task{SpaceID: space.ID, Title: "follow me"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.MoveTask(ctx, task.ID, tasks.StateDone, ""); err != nil {
		t.Fatal(err)
	}

	type post struct{ path, text string }
	var mu sync.Mutex
	var posts []post
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) < 3 || r.URL.Path[:3] != "/v1" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost &&
			(strings.HasSuffix(r.URL.Path, "/followup") || strings.HasSuffix(r.URL.Path, "/comment") || strings.HasSuffix(r.URL.Path, "/steer")) {
			b, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(b))
			var payload struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(b, &payload)
			mu.Lock()
			posts = append(posts, post{path: r.URL.Path, text: payload.Text})
			mu.Unlock()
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true, spaces: []tasks.Space{space}}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail(task.ID)
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil && a.tasks.detail.State == tasks.StateDone
	})
	a.tasks.followUp = "please change it"
	a.sendTaskFollowUp()
	waitForApp(t, a, func() bool {
		mu.Lock()
		n := len(posts)
		mu.Unlock()
		return n == 1 && !a.tasks.followUpBusy && a.tasks.detail != nil && a.tasks.detail.State == tasks.StateQueued
	})
	mu.Lock()
	if !strings.HasSuffix(posts[0].path, "/followup") || posts[0].text != "please change it" {
		mu.Unlock()
		t.Fatalf("followup post = %+v", posts[0])
	}
	mu.Unlock()
}

// Agents are listed in the space manager's Agents block and a new one is
// created from the agent form with the kind, model and instructions typed in.
func TestAgentsListedAndCreatedFromTasksWindow(t *testing.T) {
	var mu sync.Mutex
	var postBodies []string
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case r.URL.Path == "/v1/task-agents" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"agents":[{"id":"ag_1","name":"Reviewer","kind":"pi","model":"","args":"","instructions":"","revision":1}]}`))
		case r.URL.Path == "/v1/task-agents" && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			postBodies = append(postBodies, string(b))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"agent":{"id":"ag_2","name":"Builder","kind":"codex","instructions":"be brief","revision":1}}`))
		case r.URL.Path == "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"s1","name":"demo","revision":1}]}`))
		case r.URL.Path == "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer svc.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay"}
	a.screen.Set(ScreenTasks)
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks.loaded && !a.tasks.loading && len(a.tasks.agents) == 1
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("Reviewer") {
		t.Fatalf("agent row missing; texts = %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed(S("tasks.agents.new")); !ok || !tt.HasText(S("tasks.agents.title")+" · 1") {
		t.Fatalf("agents heading missing; texts = %q", tt.Texts())
	}

	a.openAgentForm(nil)
	a.tasks.af.Name = "Builder"
	a.tasks.af.Kind = "codex"
	a.tasks.af.Instructions = "be brief"
	a.saveAgentForm()
	waitForApp(t, a, func() bool {
		return a.tasks.af == nil && !a.tasks.agentsBusy && len(a.tasks.agents) == 1
	})
	mu.Lock()
	defer mu.Unlock()
	if len(postBodies) != 1 {
		t.Fatalf("post bodies = %v", postBodies)
	}
	var body struct {
		Name         string `json:"name"`
		Kind         string `json:"kind"`
		Instructions string `json:"instructions"`
	}
	if err := json.Unmarshal([]byte(postBodies[0]), &body); err != nil {
		t.Fatalf("post body %q: %v", postBodies[0], err)
	}
	if body.Name != "Builder" || body.Kind != "codex" || body.Instructions != "be brief" {
		t.Fatalf("agent post body = %+v", body)
	}
}

// Saving the space form sends the assigned agent id in the request body.
func TestSpaceFormSendsAgentID(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/v1/task-spaces" {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			bodies = append(bodies, string(b))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"space":{"id":"sp_new","name":"demo","agent":"pi","agent_id":"ag_1","target_branch":"main","revision":1}}`))
			return
		}
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-agents":
			_, _ = w.Write([]byte(`{"agents":[{"id":"ag_1","name":"Reviewer","kind":"pi","revision":1}]}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer svc.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", managing: true}
	a.screen.Set(ScreenTasks)
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks.loaded && !a.tasks.loading && len(a.tasks.agents) == 1
	})
	a.openSpaceForm("new")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.tasks.sf.dirSig.Set(t.TempDir())
	a.tasks.sf.nameSig.Set("demo")
	a.tasks.sf.branchSig.Set("main")
	tt.Frame()
	if err := tt.Click(S("tasks.agent.none")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Reviewer"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.tasks.sf.AgentID != "ag_1" {
		t.Fatalf("selected agent=%s", a.tasks.sf.AgentID)
	}
	a.saveSpace()
	if sf := a.tasks.sf; sf != nil && sf.err != "" {
		t.Fatalf("save: %s", sf.err)
	}
	waitForApp(t, a, func() bool {
		mu.Lock()
		n := len(bodies)
		mu.Unlock()
		return n == 1 && a.tasks.sf == nil
	})
	if a.tasks.spaceErr != "" {
		t.Fatalf("spaceErr=%q", a.tasks.spaceErr)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(bodies[0], `"agent_id":"ag_1"`) {
		t.Fatalf("space post body missing agent_id: %s", bodies[0])
	}
}

// Creating with autoStart posts start in the same POST /v1/tasks request and
// never issues a second /start call.
func TestCreateTaskSendsStartInOneRequest(t *testing.T) {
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
	var mu sync.Mutex
	var createBodies []map[string]any
	var starts atomic.Int32
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) < 3 || r.URL.Path[:3] != "/v1" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1/tasks" {
			b, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(b))
			var body map[string]any
			_ = json.Unmarshal(b, &body)
			mu.Lock()
			createBodies = append(createBodies, body)
			mu.Unlock()
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/start") {
			starts.Add(1)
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true}
	a.screen.Set(ScreenTasks)
	a.openTaskCreate()
	a.tasks.titleSig.Set("one shot")
	a.tasks.newTitle = "one shot"
	a.createTask()
	waitForApp(t, a, func() bool {
		return !a.tasks.creating && !a.tasks.createBusy && len(a.tasks.list) == 1
	})
	mu.Lock()
	defer mu.Unlock()
	if len(createBodies) != 1 {
		t.Fatalf("create bodies = %d, want 1", len(createBodies))
	}
	if v, _ := createBodies[0]["start"].(bool); !v {
		t.Fatalf("create body start = %v, want true (body %+v)", createBodies[0]["start"], createBodies[0])
	}
	if got := starts.Load(); got != 0 {
		t.Fatalf("separate /start calls = %d, want 0", got)
	}
	a.closeTasks()
}

// The detail view shows the agent's answer event as an Agent message.
func TestTaskDetailShowsAgentReply(t *testing.T) {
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
	task, err := st.CreateTask(ctx, tasks.Task{SpaceID: space.ID, Title: "reply me"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddEvent(ctx, tasks.Event{
		Kind: "task.agent.reply", SpaceID: space.ID, TaskID: task.ID,
		Payload: map[string]any{"text": "已完成，改了 a.txt"},
	}); err != nil {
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true}
	a.screen.Set(ScreenTasks)
	a.openTaskDetail(task.ID)
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil && len(a.tasks.events) > 0
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("已完成，改了 a.txt") {
		t.Fatalf("detail missing agent reply; texts = %q", tt.Texts())
	}
	if !tt.HasText(S("tasks.event.agentReply")) {
		t.Fatalf("detail missing agent reply label; texts = %q", tt.Texts())
	}
	if got := a.tasks.lastReply[task.ID]; got != "已完成，改了 a.txt" {
		t.Fatalf("lastReply = %q, want the reply text", got)
	}
	a.closeTasks()
}

// The host bar shows the scheduler's active runs and its pause button
// PATCHes the host settings.
func TestHostBarShowsPauseAndToggles(t *testing.T) {
	var mu sync.Mutex
	var patches []map[string]any
	paused := false
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo","revision":1}]}`))
		case "/v1/task-agents":
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[]}`))
		case "/v1/task-host":
			mu.Lock()
			if r.Method == http.MethodPatch {
				b, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(b, &body)
				patches = append(patches, body)
				if v, ok := body["paused"].(bool); ok {
					paused = v
				}
			}
			p := paused
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"host": map[string]any{
				"id": "h1", "paused": p, "active": 1, "queued": 0,
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(svc.Close)

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "sp1", loaded: true}
	a.screen.Set(ScreenTasks)

	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.host != nil && !a.tasks.loading
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.host.running") + " 1") {
		t.Fatalf("host bar missing running count; texts = %q", tt.Texts())
	}
	if tt.HasText(S("tasks.host.active")) {
		t.Fatalf("host bar still shows the meaningless scheduler active line; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.host.pause")); err != nil {
		t.Fatalf("click pause: %v", err)
	}
	tt.Frame()
	if !a.confirm.open || !tt.HasText(S("tasks.host.pauseConfirmTitle")) {
		t.Fatal("pausing did not ask for confirmation")
	}
	if err := tt.Click(S("settings.cancel")); err != nil {
		t.Fatalf("cancel pause: %v", err)
	}
	tt.Frame()
	mu.Lock()
	got := len(patches)
	mu.Unlock()
	if got != 0 {
		t.Fatalf("cancelling still patched the host: %+v", patches)
	}
	if err := tt.Click(S("tasks.host.pause")); err != nil {
		t.Fatalf("click pause again: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("tasks.host.pauseConfirmAction")); err != nil {
		t.Fatalf("confirm pause: %v", err)
	}
	waitForApp(t, a, func() bool {
		mu.Lock()
		n := len(patches)
		mu.Unlock()
		return n > 0
	})
	mu.Lock()
	body := patches[0]
	mu.Unlock()
	if v, ok := body["paused"].(bool); !ok || !v {
		t.Fatalf("PATCH body = %+v, want paused:true", body)
	}
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.host != nil && a.tasks.host.Paused && !a.tasks.hostBusy && !a.tasks.loading
	})
	tt.Frame()
	if err := tt.Click(S("tasks.host.resume")); err != nil {
		t.Fatalf("click resume: %v", err)
	}
	waitForApp(t, a, func() bool {
		mu.Lock()
		n := len(patches)
		mu.Unlock()
		return n > 1
	})
	if a.confirm.open {
		t.Fatal("resuming asked for confirmation")
	}
	mu.Lock()
	body = patches[1]
	mu.Unlock()
	if v, ok := body["paused"].(bool); !ok || v {
		t.Fatalf("resume PATCH body = %+v, want paused:false", body)
	}
}

// Review offers Accept/Merge; a done task offers Merge while unmerged and
// Push once merged but not pushed.
func TestDetailShowsAcceptMergePush(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}

	task := tasks.Task{ID: "t1", SpaceID: "s1", Title: "review me", State: tasks.StateReview, Revision: 1}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "s1", loaded: true,
		task:   task.ID,
		detail: &task,
		runs: []tasks.Run{{
			ID: "r1", TaskID: task.ID, State: tasks.RunDone,
			Delivery: tasks.Delivery{Integration: "unmerged", CandidateSHA: "abc123"},
		}},
	}
	a.screen.Set(ScreenTasks)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.action.accept")) || !tt.HasText(S("tasks.action.merge")) {
		t.Fatalf("review detail missing Accept/Merge; texts = %q", tt.Texts())
	}

	done := task
	done.State = tasks.StateDone
	a.tasks.detail = &done
	a.tasks.runs = []tasks.Run{{
		ID: "r2", TaskID: task.ID, State: tasks.RunDone,
		Delivery: tasks.Delivery{Integration: "merged", Pushed: false},
	}}
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.action.push")) {
		t.Fatalf("done detail missing Push; texts = %q", tt.Texts())
	}
}

// queueMockServer serves the task endpoints the queue view reads and records
// the reorder/run-now actions as {"action": ..., "position": ...} objects.
func queueMockServer(t *testing.T, list []tasks.Task, explain map[string]tasks.TaskExplain, runs map[string][]tasks.Run) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	record := func(call map[string]any) {
		b, _ := json.Marshal(call)
		mu.Lock()
		calls = append(calls, string(b))
		mu.Unlock()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case path == "/v1/capabilities" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case path == "/v1/task-spaces" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo","concurrency":3,"revision":1}]}`))
		case path == "/v1/task-agents" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case path == "/v1/task-host" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"host":{"id":"h1","paused":false,"active":1,"queued":3}}`))
		case path == "/v1/tasks" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": list})
		case strings.HasSuffix(path, "/explain") && r.Method == http.MethodGet:
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/tasks/"), "/explain")
			ex := explain[id]
			if ex.DepsBlocking == nil {
				ex.DepsBlocking = []string{}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"explain": ex})
		case strings.HasSuffix(path, "/reorder") && r.Method == http.MethodPost:
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/tasks/"), "/reorder")
			var body struct {
				Position int     `json:"position"`
				Before   *string `json:"before_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			record(map[string]any{"action": "reorder", "id": id, "before": body.Before, "position": body.Position})
			_ = json.NewEncoder(w).Encode(map[string]any{"task": tasks.Task{ID: id, State: tasks.StateQueued, Position: body.Position}})
		case strings.HasSuffix(path, "/run_now") && r.Method == http.MethodPost:
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/tasks/"), "/run_now")
			record(map[string]any{"action": "run_now"})
			_ = json.NewEncoder(w).Encode(map[string]any{"task": tasks.Task{ID: id, State: tasks.StateQueued}})
		case strings.HasPrefix(path, "/v1/tasks/") && r.Method == http.MethodGet:
			id := strings.TrimPrefix(path, "/v1/tasks/")
			var task tasks.Task
			for _, tk := range list {
				if tk.ID == id {
					task = tk
					break
				}
			}
			rs := runs[id]
			if rs == nil {
				rs = []tasks.Run{}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"task": task, "runs": rs})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	read := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), calls...)
	}
	return srv, read
}

// cardMenuMockServer serves the task reads a board or list needs and records
// each move/reorder/accept POST as "METHOD path body". It also counts GET /v1/tasks
// so a test can tell the list was refreshed after an action.
func cardMenuMockServer(t *testing.T, list []tasks.Task) (*httptest.Server, func() []string, func() int) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case path == "/v1/capabilities" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case path == "/v1/task-spaces" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo","concurrency":2,"revision":1}]}`))
		case path == "/v1/task-agents" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case path == "/v1/task-host" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"host":{"id":"h1","paused":false,"active":0,"queued":0}}`))
		case path == "/v1/inbox" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"items":[],"counts":{}}`))
		case path == "/v1/tasks" && r.Method == http.MethodGet:
			mu.Lock()
			gets++
			current := append([]tasks.Task(nil), list...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": current})
		case strings.HasPrefix(path, "/v1/tasks/") && r.Method == http.MethodDelete:
			b, _ := io.ReadAll(r.Body)
			id := strings.TrimPrefix(path, "/v1/tasks/")
			mu.Lock()
			calls = append(calls, r.Method+" "+path+" "+string(b))
			kept := list[:0]
			for _, tk := range list {
				if tk.ID != id {
					kept = append(kept, tk)
				}
			}
			list = kept
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case path == "/v1/tasks/review" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"task":{"id":"review"},"runs":[{"delivery":{"candidate_sha":"old"}},{"delivery":{"candidate_sha":"latest"}}]}`))
		case (strings.HasSuffix(path, "/move") || strings.HasSuffix(path, "/accept")) && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			if strings.HasSuffix(path, "/accept") && string(b) != `{"candidate_sha":"latest"}` {
				t.Errorf("accept body = %s, want the latest candidate", b)
			}
			mu.Lock()
			calls = append(calls, r.Method+" "+path+" "+string(b))
			mu.Unlock()
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/tasks/"), "/move")
			_ = json.NewEncoder(w).Encode(map[string]any{"task": tasks.Task{ID: id, SpaceID: "sp1", State: tasks.StateQueued}})
		case strings.HasSuffix(path, "/reorder") && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			calls = append(calls, r.Method+" "+path+" "+string(b))
			mu.Unlock()
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/tasks/"), "/reorder")
			_ = json.NewEncoder(w).Encode(map[string]any{"task": tasks.Task{ID: id, SpaceID: "sp1", State: tasks.StateQueued}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	read := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), calls...)
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return gets
	}
	return srv, read, count
}

// newTasksMockApp wires a relay task source to svc and opens the panel on sp1.
func newTasksMockApp(t *testing.T, svc *httptest.Server, view string) *App {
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
	a.tasks = &tasksOverview{open: true, env: "relay", space: "sp1", loaded: true, view: view}
	a.screen.Set(ScreenTasks)
	return a
}

// The board card menu adds a backlog ticket to the queue through the move
// endpoint and rereads the list.
func TestBoardCardMoveToQueue(t *testing.T) {
	list := []tasks.Task{
		{ID: "tb1", SpaceID: "sp1", Number: 1, Title: "Backlog one", State: tasks.StateBacklog},
	}
	svc, calls, gets := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "board")

	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1
	})
	before := gets()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("Backlog one") {
		t.Fatalf("board missing the backlog card; texts = %q", tt.Texts())
	}
	a.moveTaskAction("tb1", string(tasks.StateQueued))
	waitForApp(t, a, func() bool {
		return len(calls()) > 0 && gets() > before
	})
	if got := calls()[0]; got != `POST /v1/tasks/tb1/move {"state":"queued"}` {
		t.Fatalf("move call = %s, want POST /v1/tasks/tb1/move {\"state\":\"queued\"}", got)
	}
}

// Moving a queued card up posts the neighbour's zero-based position.
func TestCardMoveUpReorders(t *testing.T) {
	list := []tasks.Task{
		{ID: "tq1", SpaceID: "sp1", Number: 1, Position: 1, Title: "Alpha", State: tasks.StateQueued},
		{ID: "tq2", SpaceID: "sp1", Number: 2, Position: 2, Title: "Beta", State: tasks.StateQueued},
	}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "board")

	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 2
	})
	a.moveCardQueued(list[1], -1)
	waitForApp(t, a, func() bool { return len(calls()) > 0 })
	if got := calls()[0]; got != `POST /v1/tasks/tq2/reorder {"position":0}` {
		t.Fatalf("reorder call = %s, want POST /v1/tasks/tq2/reorder {\"position\":0}", got)
	}
}

// The queue view lists running tasks and queued tasks in position order,
// shows why a queued task is blocked, and posts a reorder to the task's new
// queue position.
func TestTasksQueueViewOrdersAndMoves(t *testing.T) {
	now := time.Now()
	list := []tasks.Task{
		{ID: "tq3", SpaceID: "sp1", Number: 3, Position: 2, Title: "Gamma", State: tasks.StateQueued},
		{ID: "tq1", SpaceID: "sp1", Number: 1, Position: 0, Title: "Alpha", State: tasks.StateQueued},
		{ID: "tr1", SpaceID: "sp1", Number: 4, Position: 0, Title: "Running one", State: tasks.StateRunning, AgentID: "ag1"},
		{ID: "tq2", SpaceID: "sp1", Number: 2, Position: 1, Title: "Beta", State: tasks.StateQueued},
	}
	explain := map[string]tasks.TaskExplain{
		"tq1": {State: tasks.StateQueued, BlockedReason: "concurrency:space", Position: 0},
		"tq2": {State: tasks.StateQueued, BlockedReason: "concurrency:space", DepsBlocking: []string{"dep-abcdef12"}, Position: 1},
		"tq3": {State: tasks.StateQueued, BlockedReason: "concurrency:space", Position: 2},
	}
	runs := map[string][]tasks.Run{
		"tr1": {{ID: "rn1", TaskID: "tr1", Seq: 7, State: tasks.RunRunning, CreatedAt: now.Add(-5 * time.Minute)}},
	}
	svc, calls := queueMockServer(t, list, explain, runs)

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "sp1", loaded: true, view: "board"}
	a.screen.Set(ScreenTasks)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("tasks.view.queue")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 4 &&
			len(a.tasks.explain) == 3 && len(a.tasks.queueRuns) == 1
	})
	tt.Frame()
	for _, want := range []string{
		S("tasks.view.queue"), S("tasks.queue.running"), S("tasks.queue.queued"),
		S("tasks.queue.blocked"), "#1", "#2", "#3", "Alpha", "Beta", "Gamma",
		fmt.Sprintf(S("tasks.queue.number"), 1), fmt.Sprintf(S("tasks.queue.number"), 2), fmt.Sprintf(S("tasks.queue.number"), 3),
		"Running one", "Run #7", "1/3", S("tasks.queue.reason.deps"), "abcdef12",
		S("tasks.queue.reason.concurrency.space"),
	} {
		if !tt.HasText(want) {
			t.Fatalf("queue view missing %q; texts = %q", want, tt.Texts())
		}
	}
	texts := tt.Texts()
	pos := map[string]int{}
	for i, text := range texts {
		if _, ok := pos[text]; !ok {
			pos[text] = i
		}
	}
	// Queued rows run in position order; the blocked one is listed once, in
	// its own section below them.
	if !(pos["#1"] < pos["#3"] && pos["#3"] < pos["#2"]) {
		t.Fatalf("queue rows not ordered by position: #1=%d #3=%d #2=%d", pos["#1"], pos["#3"], pos["#2"])
	}

	if err := tt.Click(S("tasks.queue.moveDown")); err != nil {
		t.Fatalf("click move down: %v", err)
	}
	if q := a.queuedSiblings(a.tasks, "sp1"); len(q) != 3 || q[1].ID != "tq3" || q[2].ID != "tq1" {
		t.Fatalf("optimistic order: %+v", q)
	}
	waitForApp(t, a, func() bool { return len(calls()) > 0 })
	got := calls()[0]
	if got != `{"action":"reorder","before":"","id":"tq1","position":2}` {
		t.Fatalf("move Alpha below Gamma, across blocked Beta: %s", got)
	}
	waitForApp(t, a, func() bool { return !a.tasks.busy && !a.tasks.loading })
	tt.Frame()
	var arrows []ui.AccessInfo
	for _, el := range tt.AccessAll() {
		if el.Name == S("tasks.queue.moveUp") && el.Role == ui.RoleButton {
			arrows = append(arrows, el)
		}
	}
	if len(arrows) != 2 || !arrows[0].Disabled || arrows[1].Disabled {
		t.Fatalf("expected only Gamma to move up: %+v", arrows)
	}
	tt.ClickAt(arrows[1].Bounds.Center())
	waitForApp(t, a, func() bool { return len(calls()) == 2 })
	if got := calls()[1]; got != `{"action":"reorder","before":"tq1","id":"tq3","position":0}` {
		t.Fatalf("move Gamma above Alpha: %s", got)
	}
}

// Run now in the queue view posts the run_now action for the chosen queued
// task.
func TestTasksQueueRunNow(t *testing.T) {
	list := []tasks.Task{
		{ID: "tq1", SpaceID: "sp1", Number: 1, Position: 0, Title: "Alpha", State: tasks.StateQueued},
	}
	explain := map[string]tasks.TaskExplain{
		"tq1": {State: tasks.StateQueued, BlockedReason: "paused:host", Position: 0},
	}
	svc, calls := queueMockServer(t, list, explain, nil)

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "sp1", loaded: true, view: "queue"}
	a.screen.Set(ScreenTasks)

	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 && len(a.tasks.explain) == 1
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.queue.reason.paused.host")) {
		t.Fatal("paused host reason missing")
	}
	if err := tt.Click(S("tasks.queue.runNow")); err != nil {
		t.Fatalf("click run now: %v", err)
	}
	waitForApp(t, a, func() bool { return len(calls()) > 0 })
	got := calls()[0]
	if got != `{"action":"run_now"}` {
		t.Fatalf("run_now call = %s, want {\"action\":\"run_now\"}", got)
	}
}

// inboxMockServer serves the inbox endpoints plus the capabilities, spaces,
// agents, host and tasks reads refreshTasks makes.
func inboxMockServer(t *testing.T, items []tasks.InboxItem, counts tasks.InboxCounts) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	record := func(r *http.Request, body string) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+body)
		mu.Unlock()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case path == "/v1/capabilities" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case path == "/v1/task-spaces" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo","concurrency":2,"revision":1}]}`))
		case path == "/v1/task-agents" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case path == "/v1/task-host" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"host":{"id":"h1","paused":false,"active":0,"queued":0}}`))
		case path == "/v1/tasks" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"tasks":[]}`))
		case path == "/v1/inbox" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "counts": counts})
		case path == "/v1/inbox/ack" && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			record(r, string(b))
			var req struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(b, &req)
			item := tasks.InboxItem{ID: req.ID, Read: true}
			for _, it := range items {
				if it.ID == req.ID {
					item = it
					item.Read = true
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"item": item})
		case path == "/v1/inbox/ack-all" && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			record(r, string(b))
			_ = json.NewEncoder(w).Encode(map[string]any{"acked": 1})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	read := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), calls...)
	}
	return srv, read
}

func newInboxTestApp(t *testing.T, svc *httptest.Server) *App {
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
	a.tasks = &tasksOverview{open: true, env: "relay", space: "sp1", loaded: true, view: "inbox"}
	a.screen.Set(ScreenTasks)
	return a
}

// The inbox view splits unread attention items from recent ones, shows the
// open count on its chip, and its Read button posts the ack for that item.
func TestTasksInboxShowsAttentionAndAcks(t *testing.T) {
	items := []tasks.InboxItem{
		{ID: "review:tk_aaa", Kind: "review", TaskID: "tk_aaa", SpaceID: "sp1", Number: 1, Title: "Review me"},
		{ID: "done:tk_bbb", Kind: "done", TaskID: "tk_bbb", SpaceID: "sp1", Number: 2, Title: "Finished one"},
	}
	counts := tasks.InboxCounts{Open: 1, ByKind: map[string]int{"review": 1}}
	svc, calls := inboxMockServer(t, items, counts)
	a := newInboxTestApp(t, svc)

	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.inbox) == 2
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, want := range []string{
		S("tasks.inbox.attention"), S("tasks.inbox.recent"),
		"Review me", "Finished one", S("tasks.inbox.kind.review"), S("tasks.inbox.kind.done"),
	} {
		if !tt.HasText(want) {
			t.Fatalf("inbox view missing %q; texts = %q", want, tt.Texts())
		}
	}
	if !tt.HasText(S("tasks.view.inbox")) {
		t.Fatalf("inbox chip missing its label; texts = %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed(S("tasks.view.inbox") + " 1"); !ok {
		t.Fatalf("inbox chip missing its open count; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.inbox.ack")); err != nil {
		t.Fatalf("click ack: %v", err)
	}
	waitForApp(t, a, func() bool { return len(calls()) > 0 })
	got := calls()[0]
	if got != `POST /v1/inbox/ack {"id":"review:tk_aaa"}` {
		t.Fatalf("ack call = %s", got)
	}
}

// Mark all read posts ack-all for the environment.
func TestTasksInboxAckAll(t *testing.T) {
	items := []tasks.InboxItem{
		{ID: "review:tk_aaa", Kind: "review", TaskID: "tk_aaa", SpaceID: "sp1", Number: 1, Title: "Review me"},
	}
	counts := tasks.InboxCounts{Open: 1, ByKind: map[string]int{"review": 1}}
	svc, calls := inboxMockServer(t, items, counts)
	a := newInboxTestApp(t, svc)

	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.inbox) == 1
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("tasks.inbox.ackAll")); err != nil {
		t.Fatalf("click ack all: %v", err)
	}
	waitForApp(t, a, func() bool { return len(calls()) > 0 })
	got := calls()[0]
	if !strings.HasPrefix(got, "POST /v1/inbox/ack-all") {
		t.Fatalf("ack-all call = %s", got)
	}
}

// The view switch is on a phone too, so the Queue and Inbox views are
// reachable on a narrow screen.
func TestTasksViewSwitchVisibleOnPhone(t *testing.T) {
	list := []tasks.Task{
		{ID: "tq1", SpaceID: "sp1", Number: 1, Position: 0, Title: "Alpha", State: tasks.StateQueued},
	}
	svc, _ := queueMockServer(t, list, map[string]tasks.TaskExplain{"tq1": {State: tasks.StateQueued}}, nil)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "ios"
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "sp1", loaded: true, view: "list",
		spaces: []tasks.Space{{ID: "sp1", Name: "demo"}},
		list:   list,
	}
	a.screen.Set(ScreenTasks)

	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if a.tasks.loading || a.tasks.rev != 0 {
		t.Fatal("mounting the view switch started a refresh")
	}
	if !tt.HasText(S("tasks.view.queue")) {
		t.Fatalf("phone tasks page missing the Queue chip; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.view.queue")); err != nil {
		t.Fatalf("click queue chip: %v", err)
	}
	tt.Frame()
	if a.tasks.view != "queue" {
		t.Fatalf("view = %q, want queue after tapping the chip", a.tasks.view)
	}
	if a.tasks.rev != 1 {
		t.Fatalf("refresh count after one switch = %d", a.tasks.rev)
	}
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading })
	a.selectTasksView("inbox")
	a.selectTasksSpace("sp1")
	if a.tasks.view != "list" {
		t.Fatalf("returned to %q, want list", a.tasks.view)
	}
	waitForApp(t, a, func() bool { return !a.tasks.loading })
}

func TestTaskChangesIgnoreLateResponses(t *testing.T) {
	var lists, patches atomic.Int32
	listGate, patchGate := make(chan struct{}), make(chan struct{})
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/tasks/t1/changes":
			if lists.Add(1) == 1 {
				select {
				case <-listGate:
				case <-r.Context().Done():
					return
				}
				http.Error(w, "obsolete list", 500)
				return
			}
			fmt.Fprint(w, `{"changes":{"git":true,"files":[{"path":"a.txt"}]}}`)
		case "/v1/tasks/t1/patch":
			if patches.Add(1) == 1 {
				select {
				case <-patchGate:
				case <-r.Context().Done():
					return
				}
				http.Error(w, "obsolete patch", 500)
				return
			}
			fmt.Fprint(w, `{"patch":"+latest"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer svc.Close()
	defer svc.CloseClientConnections()
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	d := &tasksOverview{open: true, env: "relay", task: "t1"}
	a.tasks = d
	a.loadTaskChanges()
	waitForApp(t, a, func() bool { return lists.Load() == 1 })
	a.selectDetailTab("changes")
	waitForApp(t, a, func() bool { return d.changes != nil })
	// No other requests are outstanding: drain the stale callback explicitly.
	finishOld := func(gate chan struct{}) {
		close(gate)
		waitForApp(t, nil, func() bool { return !a.drainQueueEmpty() })
		a.drainPending()
	}
	finishOld(listGate)
	if d.changes == nil || d.changesErr != "" {
		t.Fatal("old list error replaced new files")
	}
	a.toggleTaskPatch("a.txt")
	waitForApp(t, a, func() bool { return patches.Load() == 1 })
	a.toggleTaskPatch("a.txt")
	a.toggleTaskPatch("a.txt")
	waitForApp(t, a, func() bool { return d.patchLoaded })
	finishOld(patchGate)
	if d.patch != "+latest" || d.patchErr != "" {
		t.Fatal("old patch error replaced new diff")
	}
}

func TestTaskDetailTabsSwitch(t *testing.T) {
	var changesCalls int32
	var patchCalls atomic.Int32
	var removed atomic.Bool
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/tasks/t1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"task": tasks.Task{ID: "t1", SpaceID: "s1", Title: "tab me", State: tasks.StateReview, Revision: 1},
				"runs": []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone, Phase: "finished", Workspace: tasks.Workspace{Branch: "roost/task-tabs"}}},
			})
		case "/v1/task-events":
			_, _ = w.Write([]byte(`{"events":[],"last":0}`))
		case "/v1/tasks/t1/patch":
			fmt.Fprintf(w, `{"patch":"+version %d"}`, patchCalls.Add(1))
		case "/v1/tasks/t1/changes":
			atomic.AddInt32(&changesCalls, 1)
			if removed.Load() {
				_, _ = w.Write([]byte(`{"changes":{"git":true,"files":[]}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"changes": map[string]any{
				"git": true, "branch": "roost/task-tabs", "integration": "uncommitted",
				"files": []map[string]any{
					{"path": "a.txt", "status": "M", "additions": 12, "deletions": 3},
					{"path": "b.txt", "status": "A", "additions": 4, "deletions": 0},
				},
				"commits": []map[string]any{{"sha": "abcdef1234567890", "subject": "add b"}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer svc.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "s1", loaded: true}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail("t1")
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil && atomic.LoadInt32(&changesCalls) > 0
	})
	before := atomic.LoadInt32(&changesCalls)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.tab.activity")) || !tt.HasText(S("tasks.tab.changes")) {
		t.Fatalf("detail missing tab chips; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.tab.changes")); err != nil {
		t.Fatalf("click changes tab: %v", err)
	}
	waitForApp(t, a, func() bool {
		return atomic.LoadInt32(&changesCalls) > before && a.tasks.detailTab == "changes" && !a.tasks.changesBusy
	})
	tt.Frame()
	if !tt.HasText("a.txt") || !tt.HasText("+12") {
		t.Fatalf("changes tab missing file row; texts = %q", tt.Texts())
	}
	if err := tt.Click("a.txt"); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool { return a.tasks.patch == "+version 1" })
	tt.Frame()
	if !tt.HasText("+version 1") {
		t.Fatal("first patch missing")
	}
	previous := a.tasksSignature()
	a.reloadTaskDetail("t1")
	waitForApp(t, a, func() bool { return a.tasks.patch == "+version 2" })
	tt.Frame()
	if previous == a.tasksSignature() || !tt.HasText("+version 2") || tt.HasText("+version 1") {
		t.Fatalf("stale equal-length patch: %q", tt.Texts())
	}
	removed.Store(true)
	a.reloadTaskDetail("t1")
	waitForApp(t, a, func() bool { return !a.tasks.changesBusy })
	if a.tasks.patchPath != "" || a.tasks.patch != "" || patchCalls.Load() != 2 {
		t.Fatal("removed file retained or reloaded patch")
	}
	tt.Frame()
	if err := tt.Click(S("tasks.tab.runs")); err != nil {
		t.Fatalf("click runs tab: %v", err)
	}
	tt.Frame()
	if a.tasks.detailTab != "runs" || !tt.HasText("roost/task-tabs") {
		t.Fatalf("runs tab missing run line; texts = %q", tt.Texts())
	}
}

// The changes tab explains a task that produced no git changes and a git task
// with nothing changed yet.
func TestTaskDetailChangesEmptyStates(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	task := tasks.Task{ID: "t1", SpaceID: "s1", Title: "empty changes", State: tasks.StateBacklog, Revision: 1}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "s1", loaded: true,
		task: "t1", detail: &task, detailTab: "changes",
		changes: &tasks.TaskChanges{Git: false, Integration: "not_applicable"},
	}
	a.screen.Set(ScreenTasks)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.changes.noGit")) {
		t.Fatalf("non-git task missing noGit note; texts = %q", tt.Texts())
	}
	a.tasks.changes = &tasks.TaskChanges{Git: true, Files: []tasks.ChangeFile{}, Commits: []tasks.ChangeCommit{}}
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.changes.noChanges")) {
		t.Fatalf("git task with no files missing noChanges note; texts = %q", tt.Texts())
	}
}

// A session's context menu opens the Tasks create form with the title, the
// session id and its cwd filled in, the space chosen by the cwd's base
// directory, and nothing submitted.
func TestCreateTaskFromSessionPrefills(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(sst *store.Settings) {
		sst.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: "http://127.0.0.1:1",
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	sp := tasks.Space{ID: "sp1", Name: "proj", BaseDir: "/tmp/proj"}
	a.tasks = &tasksOverview{open: true, env: "relay", spaces: []tasks.Space{
		{ID: "sp0", Name: "root", BaseDir: "/tmp"},
		sp,
	}, loaded: true}

	a.createTaskFromSession(core.Session{
		ID: "sess-1", Source: "relay", Title: "Fix the thing", Cwd: "/tmp/proj/sub",
	})
	tk := a.tasks
	if tk == nil || !tk.creating {
		t.Fatal("create form did not open")
	}
	if tk.space != sp.ID {
		t.Fatalf("space = %q, want the longest matching base %q", tk.space, sp.ID)
	}
	if tk.newTitle != "Fix the thing" {
		t.Fatalf("newTitle = %q", tk.newTitle)
	}
	if !strings.Contains(tk.newBody, "sess-1") || !strings.Contains(tk.newBody, "/tmp/proj/sub") {
		t.Fatalf("newBody = %q, want the session id and cwd", tk.newBody)
	}
	if tk.titleSig == nil || tk.titleSig.Get() != tk.newTitle || tk.bodySig.Get() != tk.newBody {
		t.Fatalf("signals not seeded: title %v body %v", tk.titleSig, tk.bodySig)
	}
	a.createTaskFromSession(core.Session{ID: "other", Source: "relay", Title: "overwrite", Cwd: "/tmp/proj"})
	if tk.newTitle != "Fix the thing" {
		t.Fatal("replaced an existing draft")
	}
	// No matching base: the create form stays closed rather than guessing a space.
	a.closeTaskCreate()
	a.tasks.spaces = append(a.tasks.spaces, tasks.Space{ID: "archived", BaseDir: "/srv/other", Archived: true})
	a.createTaskFromSession(core.Session{ID: "sess-2", Source: "relay", Title: "Elsewhere", Cwd: "/srv/other"})
	if a.tasks.creating || a.tasks.actionErr != S("tasks.session.noSpace") {
		t.Fatal("create form opened without a matching space")
	}
	a.closeTasks()
	base, _, _ := cardMenuMockServer(t, nil)
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/task-spaces" {
			fmt.Fprint(w, `{"spaces":[{"id":"remote","base_dir":"/tmp/proj"}]}`)
			return
		}
		base.Config.Handler.ServeHTTP(w, r)
	}))
	defer svc.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = append(st.Sources, core.Source{ID: "other", ConnectionID: "other-conn", Remote: true, Transport: "relay-http", Addr: svc.URL}, core.Source{ID: "other-herdr", ConnectionID: "other-conn", Remote: true, Transport: "relay-http", Addr: svc.URL})
	})
	a.taskCaps["other"] = taskCap{Checked: true, OK: true}
	a.createTaskFromSession(core.Session{ID: "sess-3", Source: "other-herdr", Title: "Remote", Cwd: "/tmp/proj/sub"})
	waitForApp(t, a, func() bool { return a.tasks.creating })
	if tk.env != "other" || tk.space != "remote" || tk.newTitle != "Remote" {
		t.Fatalf("wrong prefill: %s %s %s", tk.env, tk.space, tk.newTitle)
	}
}

// The phone home shows the scheduler's running and queued counts on two cards
// above the list, with the pause switch beside the status.
func TestTaskDetailStopAndOpenSession(t *testing.T) {
	var cancelCalls int32
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tasks/t1" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"task": tasks.Task{ID: "t1", SpaceID: "s1", Title: "running task", State: tasks.StateRunning, Revision: 1},
				"runs": []tasks.Run{{
					ID: "r1", TaskID: "t1", State: tasks.RunRunning, Phase: "working",
					Workspace: tasks.Workspace{WorkspaceID: "ws_1"},
				}},
			})
		case r.URL.Path == "/v1/tasks/t1/stop" && r.Method == http.MethodPost:
			atomic.AddInt32(&cancelCalls, 1)
			_ = json.NewEncoder(w).Encode(map[string]any{"task": tasks.Task{ID: "t1", State: tasks.StateRunning}})
		case r.URL.Path == "/v1/task-events":
			_, _ = w.Write([]byte(`{"events":[],"last":0}`))
		case r.URL.Path == "/v1/tasks/t1/changes":
			_, _ = w.Write([]byte(`{"changes":{"git":false}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer svc.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.client.SeedSessions("relay", []core.Session{{
		ID: "sess-1", Source: "relay", Title: "task session", Workspace: "ws_1", Status: core.StatusWorking,
	}})
	a.tasks = &tasksOverview{open: true, env: "relay", space: "s1", loaded: true}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail("t1")
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil && len(a.tasks.runs) == 1
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.action.stop")) || !tt.HasText(S("tasks.action.openSession")) {
		t.Fatalf("detail missing Stop/Open session; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.action.stop")); err != nil {
		t.Fatalf("click stop: %v", err)
	}
	tt.Frame()
	if !a.confirm.open || !tt.HasText(S("tasks.confirm.stopTitle")) {
		t.Fatal("stopping did not ask for confirmation")
	}
	if atomic.LoadInt32(&cancelCalls) > 0 {
		t.Fatal("stopping ran before confirmation")
	}
	if err := tt.Click(S("tasks.confirm.stopAction")); err != nil {
		t.Fatalf("confirm stop: %v", err)
	}
	waitForApp(t, a, func() bool {
		return atomic.LoadInt32(&cancelCalls) > 0 && !a.tasks.busy
	})
	tt.Frame()
	if err := tt.Click(S("tasks.action.openSession")); err != nil {
		t.Fatalf("click open session: %v", err)
	}
	want := core.SessionKey{Source: "relay", ID: "sess-1"}
	waitForApp(t, a, func() bool {
		return a.hasSel.Get() && a.selected.Get() == want
	})
}

// A conflict run shows the warning block with Retry merge, which posts merge.
func TestTaskDetailConflictShowsRetry(t *testing.T) {
	var reads, mergeCalls int32
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tasks/t1" && r.Method == http.MethodGet:
			candidate := "reviewed1234567890"
			if atomic.AddInt32(&reads, 1) > 1 {
				candidate = "newer"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"task": tasks.Task{ID: "t1", SpaceID: "s1", Title: "conflicted", State: tasks.StateReview, Revision: 1},
				"runs": []tasks.Run{{
					ID: "r1", TaskID: "t1", State: tasks.RunDone,
					Delivery: tasks.Delivery{CandidateSHA: candidate, Integration: "conflict", Note: "merge conflict: CONFLICT (content)"},
				}},
			})
		case r.URL.Path == "/v1/tasks/t1/merge" && r.Method == http.MethodPost:
			if b, _ := io.ReadAll(r.Body); string(b) != `{"candidate_sha":"reviewed1234567890"}` {
				t.Errorf("merge body = %s, want the displayed candidate", b)
			}
			atomic.AddInt32(&mergeCalls, 1)
			_ = json.NewEncoder(w).Encode(map[string]any{"task": tasks.Task{ID: "t1", State: tasks.StateDone}})
		case r.URL.Path == "/v1/task-events":
			_, _ = w.Write([]byte(`{"events":[],"last":0}`))
		case r.URL.Path == "/v1/tasks/t1/changes":
			_, _ = w.Write([]byte(`{"changes":{"git":false}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer svc.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "s1", loaded: true}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail("t1")
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil && len(a.tasks.runs) == 1
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.conflict.title")) || !tt.HasText(S("tasks.conflict.retry")) {
		t.Fatalf("detail missing conflict block; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.conflict.retry")); err != nil {
		t.Fatalf("click retry merge: %v", err)
	}
	tt.Frame()
	if !a.confirm.open {
		t.Fatal("retrying a merge did not ask for confirmation")
	}
	if err := tt.Click(S("tasks.confirm.mergeAction")); err != nil {
		t.Fatalf("confirm merge: %v", err)
	}
	waitForApp(t, a, func() bool {
		return atomic.LoadInt32(&mergeCalls) > 0
	})
}

func TestTaskDetailConflictResolvesWithAI(t *testing.T) {
	var resolveCalls int32
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tasks/t1" && r.Method == http.MethodGet:
			state := tasks.StateReview
			if atomic.LoadInt32(&resolveCalls) > 0 {
				state = tasks.StateQueued
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"task": tasks.Task{ID: "t1", SpaceID: "s1", Title: "conflicted", State: state, Revision: 1},
				"runs": []tasks.Run{{
					ID: "r1", TaskID: "t1", State: tasks.RunDone,
					Session:   tasks.SessionRef{PaneID: "pn_1"},
					Workspace: tasks.Workspace{WorkspaceID: "ws_1"},
					Delivery:  tasks.Delivery{CandidateSHA: "cand", Integration: "conflict", Note: "merge conflict: CONFLICT (content)"},
				}},
			})
		case r.URL.Path == "/v1/tasks/t1/resolve_conflict" && r.Method == http.MethodPost:
			atomic.AddInt32(&resolveCalls, 1)
			_ = json.NewEncoder(w).Encode(map[string]any{"task": tasks.Task{ID: "t1", State: tasks.StateQueued}})
		case r.URL.Path == "/v1/task-events":
			_, _ = w.Write([]byte(`{"events":[],"last":0}`))
		case r.URL.Path == "/v1/tasks/t1/changes":
			_, _ = w.Write([]byte(`{"changes":{"git":false}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer svc.Close()

	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "s1", loaded: true}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail("t1")
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil && len(a.tasks.runs) == 1
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.conflict.resolve")) {
		t.Fatalf("detail missing AI conflict action; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.conflict.resolve")); err != nil {
		t.Fatalf("click resolve conflict: %v", err)
	}
	waitForApp(t, a, func() bool {
		return atomic.LoadInt32(&resolveCalls) > 0
	})
}

func TestTasksPhoneShowsStats(t *testing.T) {
	var mu sync.Mutex
	var patches []map[string]any
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo","revision":1}]}`))
		case "/v1/task-agents":
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case "/v1/tasks":
			_, _ = w.Write([]byte(`{"tasks":[{"id":"t1","space_id":"sp1","number":1,"position":0,"title":"Alpha","state":"queued","revision":1}]}`))
		case "/v1/task-host":
			paused := false
			if r.Method == http.MethodPatch {
				b, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(b, &body)
				mu.Lock()
				patches = append(patches, body)
				mu.Unlock()
				if v, ok := body["paused"].(bool); ok {
					paused = v
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"host": map[string]any{
				"id": "h1", "paused": paused, "active": 1, "queued": 3,
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(svc.Close)

	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "ios"
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "sp1", loaded: true, view: "list",
		spaces: []tasks.Space{{ID: "sp1", Name: "demo"}},
	}
	a.screen.Set(ScreenTasks)

	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.host != nil && !a.tasks.loading && len(a.tasks.list) == 1
	})
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	want := []string{"1", S("tasks.stats.running"), "3", S("tasks.stats.queued")}
	texts := tt.Texts()
	i := 0
	for _, text := range texts {
		if i < len(want) && text == want[i] {
			i++
		}
	}
	if i != len(want) {
		t.Fatalf("phone stats cards missing %q; texts = %q", want, texts)
	}
	if err := tt.Click(S("tasks.host.pause")); err != nil {
		t.Fatalf("click pause: %v", err)
	}
	tt.Frame()
	if !a.confirm.open || !tt.HasText(S("tasks.host.pauseConfirmTitle")) {
		t.Fatal("phone pause did not ask for confirmation")
	}
	mu.Lock()
	got := len(patches)
	mu.Unlock()
	if got != 0 {
		t.Fatalf("phone pause patched before confirmation: %+v", patches)
	}
	if err := tt.Click(S("tasks.host.pauseConfirmAction")); err != nil {
		t.Fatalf("confirm pause: %v", err)
	}
	waitForApp(t, a, func() bool {
		mu.Lock()
		n := len(patches)
		mu.Unlock()
		return n > 0
	})
	mu.Lock()
	body := patches[0]
	mu.Unlock()
	if v, ok := body["paused"].(bool); !ok || !v {
		t.Fatalf("PATCH body = %+v, want paused:true", body)
	}
}

// desktopTasksMockServer serves everything the desktop tasks window reads:
// the environment, its space and host, the list, one task's detail with its
// runs, events and changes, and records each move POST as "METHOD path body".
func desktopTasksMockServer(t *testing.T, list []tasks.Task) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case path == "/v1/capabilities" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case path == "/v1/task-spaces" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo","concurrency":2,"revision":1}]}`))
		case path == "/v1/task-agents" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case path == "/v1/task-host" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"host":{"id":"h1","paused":false,"active":0,"queued":0}}`))
		case path == "/v1/inbox" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"items":[],"counts":{}}`))
		case path == "/v1/task-events" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"events":[],"last":0}`))
		case path == "/v1/tasks" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": list})
		case strings.HasSuffix(path, "/move") && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			calls = append(calls, r.Method+" "+path+" "+string(b))
			mu.Unlock()
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/tasks/"), "/move")
			_ = json.NewEncoder(w).Encode(map[string]any{"task": tasks.Task{ID: id, SpaceID: "sp1", State: tasks.StateDone}})
		case strings.HasSuffix(path, "/changes") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"changes":{"git":false,"files":[],"commits":[]}}`))
		case strings.HasPrefix(path, "/v1/tasks/") && r.Method == http.MethodGet:
			id := strings.TrimPrefix(path, "/v1/tasks/")
			var task tasks.Task
			for _, tk := range list {
				if tk.ID == id {
					task = tk
					break
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"task": task, "runs": []tasks.Run{}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	read := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), calls...)
	}
	return srv, read
}

// On desktop the tasks window is three columns: views and spaces on the left,
// the chosen space's tickets in the middle, and the open ticket on the right
// without replacing the page or showing a Back button.
func TestDesktopTasksThreeColumns(t *testing.T) {
	list := []tasks.Task{
		{ID: "tk1", SpaceID: "sp1", Number: 1, Title: "Backlog one", State: tasks.StateBacklog},
	}
	svc, _ := desktopTasksMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}

	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("demo") || !tt.HasText(S("tasks.new")) {
		t.Fatalf("desktop layout missing the space name or New task button; texts = %q", tt.Texts())
	}
	if !tt.HasText("Backlog one") {
		t.Fatalf("centre column missing the ticket; texts = %q", tt.Texts())
	}

	a.openTaskDetail("tk1")
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil
	})
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("Backlog one") {
		t.Fatalf("detail side panel lost the ticket title; texts = %q", tt.Texts())
	}
	if _, ok := tt.Find(S("tasks.back")); ok {
		t.Fatal("desktop detail still shows the phone Back button")
	}
	if _, ok := tt.Find(S("tasks.detail.close")); !ok {
		t.Fatalf("detail side panel missing its close control; texts = %q", tt.Texts())
	}
}

// The state pill on the detail panel is the move menu: choosing a state posts
// the move for the open task.
func TestTaskStatePillOpensMenu(t *testing.T) {
	list := []tasks.Task{
		{ID: "tk1", SpaceID: "sp1", Number: 1, Title: "Pill me", State: tasks.StateBacklog},
	}
	svc, calls := desktopTasksMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}

	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1
	})
	a.openTaskDetail("tk1")
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.detail != nil
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("tasks.state.menu")); err != nil {
		t.Fatalf("click state pill: %v", err)
	}
	tt.Frame()
	if err := tt.Click(moveStateLabel("queued")); err != nil {
		t.Fatalf("menu has no queued item: %v", err)
	}
	waitForApp(t, a, func() bool { return len(calls()) > 0 })
	if got := calls()[0]; got != `POST /v1/tasks/tk1/move {"state":"queued"}` {
		t.Fatalf("move call = %s, want POST /v1/tasks/tk1/move {\"state\":\"queued\"}", got)
	}
}

// A queue whose only task is blocked still lists that task under Blocked: it
// used to fall through to the "no tasks yet" empty state because the ready
// list had been emptied.
func TestTasksQueueWithOnlyBlockedTaskListsIt(t *testing.T) {
	list := []tasks.Task{
		{ID: "tq1", SpaceID: "sp1", Number: 1, Position: 0, Title: "Alpha", State: tasks.StateQueued},
	}
	explain := map[string]tasks.TaskExplain{
		"tq1": {State: tasks.StateQueued, BlockedReason: "deps", DepsBlocking: []string{"dep-abcdef12"}},
	}
	svc, _ := queueMockServer(t, list, explain, nil)
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: "sp1", loaded: true, view: "queue"}
	a.screen.Set(ScreenTasks)
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 && len(a.tasks.explain) == 1
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("Alpha") {
		t.Fatalf("blocked task missing; texts = %q", tt.Texts())
	}
	if tt.HasText(S("tasks.empty")) {
		t.Fatalf("queue fell back to the empty state with a blocked task present")
	}
}

// A review task whose last run changed no files has nothing to merge or push:
// it offers Accept only, while a run with a candidate keeps both.
func TestReviewWithoutChangesHidesMergeAndPush(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}

	task := tasks.Task{ID: "t1", SpaceID: "s1", Title: "answer only", State: tasks.StateReview, Revision: 1}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "s1", loaded: true,
		task:   task.ID,
		detail: &task,
		runs: []tasks.Run{{
			ID: "r1", TaskID: task.ID, State: tasks.RunDone,
			Delivery: tasks.Delivery{Integration: "not_applicable", Note: "no file changes"},
		}},
	}
	a.screen.Set(ScreenTasks)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.action.accept")) {
		t.Fatalf("review detail missing Accept; texts = %q", tt.Texts())
	}
	if tt.HasText(S("tasks.action.merge")) || tt.HasText(S("tasks.action.push")) {
		t.Fatalf("review detail offered merge/push with no changes; texts = %q", tt.Texts())
	}
}

func TestLocalHerdrSocketUsesDiscovery(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	t.Setenv("HERDR_SOCKET_PATH", "/tmp/roost-herdr-discovery.sock")
	if got := a.localHerdrSocket(); got != "/tmp/roost-herdr-discovery.sock" {
		t.Fatalf("localHerdrSocket = %q, want HERDR_SOCKET_PATH", got)
	}
}

// The board lays out all six lanes on narrow windows and scrolls sideways so
// the last lane (Canceled) stays reachable without squeezing cards.
func TestBoardCanceledColumnHorizontalScroll(t *testing.T) {
	list := []tasks.Task{
		{ID: "tb1", SpaceID: "sp1", Number: 1, Title: "Backlog one", State: tasks.StateBacklog},
		{ID: "tc1", SpaceID: "sp1", Number: 2, Title: "Canceled one", State: tasks.StateCanceled},
	}
	svc, _, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "board")
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 2 })
	tt := ui.NewTester(a.View, 640, 760)
	tt.Frame()
	if !tt.HasText(S("tasks.board.canceled")) || !tt.HasText("Canceled one") {
		t.Fatalf("canceled lane missing; texts = %q", tt.Texts())
	}
	if a.tasks.boardScroll == nil || a.tasks.boardScroll.MaxX() <= 0 {
		t.Fatalf("board does not overflow horizontally at a narrow width: maxX=%v", a.tasks.boardScroll.MaxX())
	}
	r := a.taskViewport.Bounds()
	tt.Wheel(ui.Point{X: r.Center().X, Y: r.Center().Y}, 300, 0, false, 0)
	tt.Frame()
	if a.tasks.boardScroll.X() <= 0 {
		t.Fatalf("horizontal wheel did not scroll board: x=%v", a.tasks.boardScroll.X())
	}
}

// A phone board with only canceled matches shows its canceled lane instead of
// falling back to the list.
func TestPhoneBoardShowsCanceledOnly(t *testing.T) {
	list := []tasks.Task{
		{ID: "tc1", SpaceID: "sp1", Number: 1, Title: "Canceled one", State: tasks.StateCanceled},
	}
	svc, _, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "board")
	a.platform = "android"
	a.screen.Set(ScreenTasks)
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 })
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if a.tasks.boardScroll == nil || !tt.HasText(S("tasks.board.canceled")) || !tt.HasText("Canceled one") {
		t.Fatalf("phone board hid the canceled lane; texts = %q", tt.Texts())
	}
}

// Deleting a card works for a finished task too: the menu asks once, sends
// DELETE and closes the confirm dialog.
func TestTaskCardDeleteConfirm(t *testing.T) {
	list := []tasks.Task{
		{ID: "td1", SpaceID: "sp1", Number: 1, Title: "Done one", State: tasks.StateDone},
	}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 })
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("tasks.card.more")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(S("tasks.card.delete")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.confirm.open {
		t.Fatal("delete did not ask for confirmation")
	}
	if err := tt.Click(S("tasks.card.delete")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool {
		got := calls()
		return len(got) > 0 && strings.HasPrefix(got[0], "DELETE /v1/tasks/td1")
	})
	waitForApp(t, a, func() bool { return len(a.tasks.list) == 0 && !a.tasks.busy })
}
