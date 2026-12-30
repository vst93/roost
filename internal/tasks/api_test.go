package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestAPI(t *testing.T) (*Store, http.Handler) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, NewHandler(st)
}

func doJSON(t *testing.T, h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandlerSpaces(t *testing.T) {
	st, h := newTestAPI(t)
	ctx := context.Background()
	space := validSpace(t)
	body, _ := json.Marshal(space)

	rec := doJSON(t, h, http.MethodGet, "/capabilities", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("capabilities status = %d body=%s", rec.Code, rec.Body.String())
	}
	var caps Capabilities
	if err := json.Unmarshal(rec.Body.Bytes(), &caps); err != nil {
		t.Fatal(err)
	}
	if caps.Protocol != 1 || !caps.Tasks.Supported || !caps.Tasks.Enabled ||
		len(caps.Tasks.Executors) != 1 || caps.Tasks.Executors[0] != "herdr-tui" {
		t.Fatalf("capabilities = %+v", caps)
	}
	wantID, err := st.ServerID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if caps.ServerID == "" || caps.ServerID != wantID {
		t.Fatalf("server_id = %q, want %q", caps.ServerID, wantID)
	}
	wantHost, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	if caps.Hostname == "" || caps.Hostname != wantHost {
		t.Fatalf("hostname = %q, want %q", caps.Hostname, wantHost)
	}

	rec = doJSON(t, h, http.MethodGet, "/task-spaces", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"spaces":[]`) {
		t.Fatalf("empty list status=%d body=%s", rec.Code, rec.Body.String())
	}

	idem := map[string]string{"Idempotency-Key": "space-once"}
	rec = doJSON(t, h, http.MethodPost, "/task-spaces", string(body), idem)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created struct{ Space Space }
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Space.ID == "" || created.Space.Revision != 1 {
		t.Fatalf("created = %+v", created.Space)
	}

	rec = doJSON(t, h, http.MethodPost, "/task-spaces", string(body), idem)
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent replay status = %d body=%s", rec.Code, rec.Body.String())
	}
	var replayed struct{ Space Space }
	if err := json.Unmarshal(rec.Body.Bytes(), &replayed); err != nil {
		t.Fatal(err)
	}
	if replayed.Space.ID != created.Space.ID {
		t.Fatalf("replay id = %q, want %q", replayed.Space.ID, created.Space.ID)
	}

	rec = doJSON(t, h, http.MethodGet, "/task-spaces", "", nil)
	var list struct{ Spaces []Space }
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Spaces) != 1 || list.Spaces[0].ID != created.Space.ID {
		t.Fatalf("list = %+v", list.Spaces)
	}

	upd := created.Space
	upd.Concurrency = 4
	updBody, _ := json.Marshal(upd)
	rec = doJSON(t, h, http.MethodPatch, "/task-spaces/"+created.Space.ID, string(updBody), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d body=%s", rec.Code, rec.Body.String())
	}
	var patched struct{ Space Space }
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatal(err)
	}
	if patched.Space.Concurrency != 4 || patched.Space.Revision != 2 {
		t.Fatalf("patched = %+v", patched.Space)
	}

	rec = doJSON(t, h, http.MethodPatch, "/task-spaces/"+created.Space.ID, string(updBody), nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"conflict"`) {
		t.Fatalf("stale patch status = %d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodDelete, "/task-spaces/sp_missing", "", nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
		t.Fatalf("delete missing status = %d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodDelete, "/task-spaces/"+created.Space.ID, "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/task-spaces/"+created.Space.ID, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete status = %d", rec.Code)
	}

	plain := t.TempDir()
	rec = doJSON(t, h, http.MethodGet, "/git/inspect?dir="+plain+"&branch=main", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"is_repo":false`) {
		t.Fatalf("inspect non-repo status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/git/inspect?branch=main", "", nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid"`) {
		t.Fatalf("inspect missing dir status=%d body=%s", rec.Code, rec.Body.String())
	}

	repoDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repoDir, "seed.txt"), []byte("seed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	initBody, _ := json.Marshal(map[string]any{"dir": repoDir, "branch": "main", "commit": false})
	rec = doJSON(t, h, http.MethodPost, "/git/init", string(initBody), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("init preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	var preview InitResult
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Files) == 0 || preview.Commit != "" {
		t.Fatalf("init preview = %+v", preview)
	}
}

func TestHandlerErrors(t *testing.T) {
	_, h := newTestAPI(t)

	for _, tc := range []struct {
		name, method, path, body, wantCode string
		wantStatus                         int
	}{
		{"bad json", http.MethodPost, "/task-spaces", "{", "invalid", http.StatusBadRequest},
		{"empty name", http.MethodPost, "/task-spaces", `{"name":"","base_dir":"/tmp","target_branch":"main","agent":"claude"}`, "invalid", http.StatusBadRequest},
		{"missing revision", http.MethodPatch, "/task-spaces/sp_x", `{"name":"n"}`, "invalid", http.StatusBadRequest},
		{"get missing", http.MethodGet, "/task-spaces/sp_nope", "", "not_found", http.StatusNotFound},
		{"method not allowed", http.MethodDelete, "/task-spaces", "", "invalid", http.StatusMethodNotAllowed},
	} {
		rec := doJSON(t, h, tc.method, tc.path, tc.body, nil)
		if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), `"code":"`+tc.wantCode+`"`) {
			t.Errorf("%s: status = %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s: content-type = %q", tc.name, ct)
		}
	}

	rec := doJSON(t, h, http.MethodGet, "/nope", "", nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
		t.Fatalf("unknown path status = %d body=%s", rec.Code, rec.Body.String())
	}

	// A valid space still works after all the error cases.
	space := validSpace(t)
	body, _ := json.Marshal(space)
	rec = doJSON(t, h, http.MethodPost, "/task-spaces", string(body), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create after errors status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHandlerTasks(t *testing.T) {
	_, h := newTestAPI(t)
	space := validSpace(t)
	body, _ := json.Marshal(space)
	rec := doJSON(t, h, http.MethodPost, "/task-spaces", string(body), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create space status=%d body=%s", rec.Code, rec.Body.String())
	}
	var createdSpace struct{ Space Space }
	if err := json.Unmarshal(rec.Body.Bytes(), &createdSpace); err != nil {
		t.Fatal(err)
	}
	spaceID := createdSpace.Space.ID

	rec = doJSON(t, h, http.MethodGet, "/tasks", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"tasks":[]`) {
		t.Fatalf("empty tasks status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPost, "/tasks",
		`{"space_id":"`+spaceID+`","title":"ship it","priority":2}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create task status=%d body=%s", rec.Code, rec.Body.String())
	}
	var createdTask struct{ Task Task }
	if err := json.Unmarshal(rec.Body.Bytes(), &createdTask); err != nil {
		t.Fatal(err)
	}
	taskID := createdTask.Task.ID
	if taskID == "" || createdTask.Task.State != StateBacklog {
		t.Fatalf("created task = %+v", createdTask.Task)
	}

	rec = doJSON(t, h, http.MethodGet, "/tasks?space_id="+spaceID, "", nil)
	var list struct {
		Tasks []Task `json:"tasks"`
		Next  string `json:"next"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || len(list.Tasks) != 1 || list.Tasks[0].ID != taskID || list.Next != "" {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPost, "/tasks/"+taskID+"/start", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"queued"`) {
		t.Fatalf("start status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/tasks/"+taskID+"/approve", `{"candidate_sha":"x"}`, nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"conflict"`) {
		t.Fatalf("illegal approve status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/tasks/"+taskID+"/accept", ``, nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"conflict"`) {
		t.Fatalf("accept before review status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodGet, "/tasks/"+taskID, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"runs":[]`) {
		t.Fatalf("get task status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPost, "/tasks/"+taskID+"/comment", `{"text":"looks good"}`, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"kind":"task.comment"`) {
		t.Fatalf("comment status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/tasks/"+taskID+"/steer", `{"text":"slow down"}`, nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `no active run`) {
		t.Fatalf("steer without run status=%d body=%s", rec.Code, rec.Body.String())
	}

	patch := createdTask.Task
	patch.Revision = 2
	patch.Title = "ship it now"
	// Fetch current revision: start bumped it.
	rec = doJSON(t, h, http.MethodGet, "/tasks/"+taskID, "", nil)
	var current struct{ Task Task }
	if err := json.Unmarshal(rec.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	patch = current.Task
	patch.Title = "ship it now"
	patchBody, _ := json.Marshal(patch)
	rec = doJSON(t, h, http.MethodPatch, "/tasks/"+taskID, string(patchBody), nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"title":"ship it now"`) {
		t.Fatalf("patch status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodGet, "/task-events?task_id="+taskID, "", nil)
	var evs struct {
		Events []Event `json:"events"`
		Last   int64   `json:"last"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &evs); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || len(evs.Events) < 3 || evs.Last != evs.Events[len(evs.Events)-1].Seq {
		t.Fatalf("events status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodDelete, "/tasks/"+taskID, "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete task status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/tasks/"+taskID, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted task status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestFollowupOnBlockedAndReview(t *testing.T) {
	ctx := context.Background()
	st, h := newTestAPI(t)
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	advance := func(tk Task, states ...State) Task {
		t.Helper()
		for _, to := range states {
			tk, err = st.TransitionTask(ctx, tk.ID, to)
			if err != nil {
				t.Fatalf("transition %s→%s: %v", tk.State, to, err)
			}
		}
		return tk
	}
	hasEvent := func(taskID, kind string, match func(map[string]any) bool) bool {
		t.Helper()
		events, _, err := st.ListEvents(ctx, EventFilter{TaskID: taskID, Limit: 500})
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range events {
			if ev.Kind != kind {
				continue
			}
			raw, _ := json.Marshal(ev.Payload)
			var p map[string]any
			_ = json.Unmarshal(raw, &p)
			if match(p) {
				return true
			}
		}
		return false
	}

	blocked, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "blocked one"})
	if err != nil {
		t.Fatal(err)
	}
	blocked = advance(blocked, StateQueued, StateRunning, StateBlocked)
	rec := doJSON(t, h, http.MethodPost, "/tasks/"+blocked.ID+"/followup", `{"text":"try again"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("followup blocked status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Task Task `json:"task"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Task.State != StateQueued {
		t.Fatalf("blocked followup state = %s, want queued", resp.Task.State)
	}
	if !hasEvent(blocked.ID, "task.retry", func(p map[string]any) bool {
		auto, _ := p["auto"].(bool)
		return !auto && p["reason"] == "followup"
	}) {
		t.Fatal("blocked followup did not write manual task.retry")
	}
	if !hasEvent(blocked.ID, "task.comment", func(p map[string]any) bool {
		return p["text"] == "try again" && p["followup"] == true
	}) {
		t.Fatal("blocked followup did not write followup comment")
	}

	review, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "review one"})
	if err != nil {
		t.Fatal(err)
	}
	review = advance(review, StateQueued, StateRunning, StateReview)
	rec = doJSON(t, h, http.MethodPost, "/tasks/"+review.ID+"/reject", `{"text":"rename it"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reject status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Task.State != StateQueued {
		t.Fatalf("reject state = %s, want queued", resp.Task.State)
	}
	if !hasEvent(review.ID, "task.comment", func(p map[string]any) bool {
		return p["text"] == "changes requested: rename it" && p["followup"] == true
	}) {
		t.Fatal("reject did not write prefixed followup comment")
	}
}

func TestMoveTaskCannotDisplaceActiveRun(t *testing.T) {
	ctx := t.Context()
	st, h := newTestAPI(t)
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "busy", State: StateRunning})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateRun(ctx, Run{TaskID: tk.ID, State: RunRunning}); err != nil {
		t.Fatal(err)
	}
	path := "/tasks/" + tk.ID + "/move"
	for _, to := range []string{"backlog", "queued", "done", "review"} {
		resp := doJSON(t, h, http.MethodPost, path, `{"state":"`+to+`"}`, nil)
		if resp.Code != http.StatusConflict {
			t.Fatalf("move to %s = %d: %s", to, resp.Code, resp.Body.String())
		}
	}
	resp := doJSON(t, h, http.MethodPost, path, `{"state":"canceled"}`, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("cancel = %d: %s", resp.Code, resp.Body.String())
	}
	runs, err := st.ListRuns(ctx, tk.ID)
	if err != nil || len(runs) != 1 || runs[0].State != RunCanceled {
		t.Fatalf("cancel runs=%+v err=%v", runs, err)
	}
}

func TestMoveTaskManual(t *testing.T) {
	ctx := context.Background()
	st, h := newTestAPI(t)
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "move me"})
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []State{StateQueued, StateRunning} {
		task, err = st.TransitionTask(ctx, task.ID, to)
		if err != nil {
			t.Fatalf("transition to %s: %v", to, err)
		}
	}
	var resp struct {
		Task Task `json:"task"`
	}
	rec := doJSON(t, h, http.MethodPost, "/tasks/"+task.ID+"/move", `{"state":"done","note":"shipped by hand"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("move running→done status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Task.State != StateDone {
		t.Fatalf("state after move = %s, want done", resp.Task.State)
	}
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	manual := false
	for _, ev := range events {
		if ev.Kind != "task.state" {
			continue
		}
		raw, _ := json.Marshal(ev.Payload)
		var p struct {
			From   string `json:"from"`
			To     string `json:"to"`
			Manual bool   `json:"manual"`
			Note   string `json:"note"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.From == "running" && p.To == "done" && p.Manual && p.Note == "shipped by hand" {
			manual = true
		}
	}
	if !manual {
		t.Fatalf("move did not write manual task.state event: %+v", events)
	}

	rec = doJSON(t, h, http.MethodPost, "/tasks/"+task.ID+"/move", `{"state":"running"}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("move→running status=%d body=%s, want 400", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPost, "/tasks/"+task.ID+"/move", `{"state":"queued"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("move done→queued status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Task.State != StateQueued {
		t.Fatalf("state after move = %s, want queued", resp.Task.State)
	}
}

func TestHandlerAgents(t *testing.T) {
	_, h := newTestAPI(t)

	rec := doJSON(t, h, http.MethodPost, "/task-agents",
		`{"name":"terse","kind":"pi","model":"group/dsv41","instructions":"Be terse."}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create agent status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct{ Agent Agent }
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Agent.ID == "" || created.Agent.Revision != 1 || created.Agent.Kind != "pi" {
		t.Fatalf("created agent = %+v", created.Agent)
	}

	for _, kind := range []string{"dsh", "acp"} {
		rec = doJSON(t, h, http.MethodPost, "/task-agents", `{"name":"`+kind+`","kind":"`+kind+`"}`, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s agent status=%d body=%s", kind, rec.Code, rec.Body.String())
		}
	}
	rec = doJSON(t, h, http.MethodPost, "/task-agents", `{"name":"bad","kind":"gpt"}`, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid"`) {
		t.Fatalf("invalid agent status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodGet, "/task-agents", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list agents status=%d body=%s", rec.Code, rec.Body.String())
	}
	var list struct{ Agents []Agent }
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	foundCreated := false
	for _, ag := range list.Agents {
		if ag.ID == created.Agent.ID {
			foundCreated = true
		}
	}
	if len(list.Agents) != 3 || !foundCreated {
		t.Fatalf("agents = %+v", list.Agents)
	}

	rec = doJSON(t, h, http.MethodGet, "/task-agents/"+created.Agent.ID, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"terse"`) {
		t.Fatalf("get agent status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/task-agents/ag_missing", "", nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
		t.Fatalf("get missing agent status=%d body=%s", rec.Code, rec.Body.String())
	}

	paused := created.Agent
	paused.Instructions = "Be even terser."
	patchBody, _ := json.Marshal(paused)
	rec = doJSON(t, h, http.MethodPatch, "/task-agents/"+created.Agent.ID, string(patchBody), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch agent status=%d body=%s", rec.Code, rec.Body.String())
	}
	var patched struct{ Agent Agent }
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatal(err)
	}
	if patched.Agent.Revision != 2 || patched.Agent.Instructions != "Be even terser." {
		t.Fatalf("patched agent = %+v", patched.Agent)
	}
	rec = doJSON(t, h, http.MethodPatch, "/task-agents/"+created.Agent.ID, string(patchBody), nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"conflict"`) {
		t.Fatalf("stale patch agent status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPatch, "/task-agents/ag_missing", `{"name":"x","kind":"pi","revision":1}`, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("patch missing agent status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodDelete, "/task-agents/"+created.Agent.ID, "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete agent status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/task-agents/"+created.Agent.ID, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted agent status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodDelete, "/task-agents/ag_missing", "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing agent status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCreateTaskWithStartQueues(t *testing.T) {
	ctx := context.Background()
	st, h := newTestAPI(t)
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}

	rec := doJSON(t, h, http.MethodPost, "/tasks",
		`{"space_id":"`+sp.ID+`","title":"auto start","start":true}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create with start status=%d body=%s", rec.Code, rec.Body.String())
	}
	var started struct{ Task Task }
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	if started.Task.State != StateQueued {
		t.Fatalf("state = %q, want queued", started.Task.State)
	}

	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: started.Task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	sawQueued := false
	for _, ev := range events {
		if ev.Kind != "task.state" {
			continue
		}
		raw, _ := json.Marshal(ev.Payload)
		var p struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.From == "backlog" && p.To == "queued" {
			sawQueued = true
		}
	}
	if !sawQueued {
		t.Fatalf("missing backlog→queued task.state event: %+v", events)
	}

	rec = doJSON(t, h, http.MethodPost, "/tasks",
		`{"space_id":"`+sp.ID+`","title":"stay backlog"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create without start status=%d body=%s", rec.Code, rec.Body.String())
	}
	var plain struct{ Task Task }
	if err := json.Unmarshal(rec.Body.Bytes(), &plain); err != nil {
		t.Fatal(err)
	}
	if plain.Task.State != StateBacklog {
		t.Fatalf("state without start = %q, want backlog", plain.Task.State)
	}
}

func TestStartActionIsIdempotent(t *testing.T) {
	ctx := context.Background()
	st, h := newTestAPI(t)
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "idempotent start"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.TransitionTask(ctx, task.ID, StateQueued); err != nil {
		t.Fatal(err)
	}
	for _, to := range []State{StateQueued, StateRunning, StateIntegrating, StateReview} {
		if to != StateQueued {
			if _, err := st.TransitionTask(ctx, task.ID, to); err != nil {
				t.Fatalf("transition to %s: %v", to, err)
			}
		}
		rec := doJSON(t, h, http.MethodPost, "/tasks/"+task.ID+"/start", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("start on %s status=%d body=%s, want 200", to, rec.Code, rec.Body.String())
		}
	}
	if _, err := st.TransitionTask(ctx, task.ID, StateDone); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, h, http.MethodPost, "/tasks/"+task.ID+"/start", "", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("start on done status=%d body=%s, want 409", rec.Code, rec.Body.String())
	}
}

func TestTaskPlacementAcrossStages(t *testing.T) {
	ctx := t.Context()
	st, h := newTestAPI(t)
	srv := httptest.NewServer(http.StripPrefix("/v1", h))
	defer srv.Close()
	cl := NewClient(srv.URL, srv.Client(), "")
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	makeTask := func(title string, state State) Task {
		tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: title, State: state})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	get := func(tk Task) Task {
		got, err := st.GetTask(ctx, tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	a, b := makeTask("a", StateBacklog), makeTask("b", StateBacklog)
	x, y := makeTask("x", StateQueued), makeTask("y", StateQueued)
	if _, err = cl.PlaceTask(ctx, a.ID, StateBacklog, StateBacklog, b.ID, 0); err != nil {
		t.Fatal(err)
	}
	if get(a).StageRank >= get(b).StageRank || get(a).Position != a.Position || get(b).Position != b.Position {
		t.Fatal("display order changed queue positions")
	}
	if _, err = cl.PlaceTask(ctx, a.ID, StateBacklog, StateQueued, b.ID, 0); err == nil {
		t.Fatal("accepted target outside queue")
	}
	if got := get(a); got.State != StateBacklog || got.StageRank != 1 {
		t.Fatalf("failed move did not roll back: %+v", got)
	}
	if _, err = cl.PlaceTask(ctx, a.ID, StateBacklog, StateQueued, y.ID, 0); err != nil {
		t.Fatal(err)
	}
	if get(x).Position != 0 || get(a).Position != 1 || get(y).Position != 2 {
		t.Fatal("incorrect cross-stage order")
	}
	if taskHasEvent(t, st, a.ID, "task.retry", nil) {
		t.Fatal("first queue placement recorded as retry")
	}
	if _, err = cl.PlaceTask(ctx, a.ID, StateBacklog, StateCanceled, "", 0); err == nil {
		t.Fatal("accepted stale source state")
	}
	if _, err = cl.PlaceTask(ctx, y.ID, StateQueued, StateQueued, x.ID, 1); err != nil {
		t.Fatal(err)
	}
	if get(y).Position != 0 || get(x).Position != 1 || get(a).Position != 2 {
		t.Fatal("anchor should take precedence over legacy position")
	}
	blocked, review := makeTask("blocked", StateBlocked), makeTask("review", StateReview)
	if _, err = cl.PlaceTask(ctx, blocked.ID, StateBlocked, StateBlocked, review.ID, 0); err != nil {
		t.Fatal(err)
	}
	if get(blocked).State != StateBlocked || get(review).StageRank <= get(blocked).StageRank {
		t.Fatal("mixed column reordered by changing state")
	}
	if _, err = cl.PlaceTask(ctx, blocked.ID, StateBlocked, StateQueued, "", 0); err != nil || !taskHasEvent(t, st, blocked.ID, "task.retry", nil) {
		t.Fatalf("missing retry after requeue: %v", err)
	}
}

func TestTaskReorderRunNowAndExplain(t *testing.T) {
	ctx := context.Background()
	st, h := newTestAPI(t)
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	mk := func(title string, deps ...string) Task {
		t.Helper()
		task, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: title, Deps: deps})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	a, b, c := mk("a"), mk("b"), mk("c")
	for _, id := range []string{a.ID, b.ID, c.ID} {
		if _, err := st.TransitionTask(ctx, id, StateQueued); err != nil {
			t.Fatal(err)
		}
	}
	var resp struct{ Task Task }
	rec := doJSON(t, h, http.MethodPost, "/tasks/"+c.ID+"/reorder", `{"position":0}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reorder status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Task.Position != 0 {
		t.Fatalf("reordered position = %d, want 0", resp.Task.Position)
	}
	gotA, _ := st.GetTask(ctx, a.ID)
	gotB, _ := st.GetTask(ctx, b.ID)
	if gotA.Position != 1 || gotB.Position != 2 {
		t.Fatalf("positions after reorder: a=%d b=%d, want 1,2", gotA.Position, gotB.Position)
	}
	// Reorder on a non-queued task is a conflict.
	backlog := mk("backlog")
	rec = doJSON(t, h, http.MethodPost, "/tasks/"+backlog.ID+"/reorder", `{"position":0}`, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("reorder backlog status=%d body=%s, want 409", rec.Code, rec.Body.String())
	}
	// Run now on a backlog task queues it at the front.
	rec = doJSON(t, h, http.MethodPost, "/tasks/"+backlog.ID+"/run_now", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("run_now status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Task.State != StateQueued || resp.Task.Position != 0 {
		t.Fatalf("run_now task = state %s pos %d, want queued pos 0", resp.Task.State, resp.Task.Position)
	}
	if gotC, _ := st.GetTask(ctx, c.ID); gotC.Position != 1 {
		t.Fatalf("c position after run_now = %d, want 1", gotC.Position)
	}
	// Explain: deps blocking.
	dep := mk("dependent", a.ID)
	rec = doJSON(t, h, http.MethodPost, "/tasks/"+dep.ID+"/start", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start dep status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/tasks/"+dep.ID+"/explain", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("explain status=%d body=%s", rec.Code, rec.Body.String())
	}
	var exp struct{ Explain TaskExplain }
	if err := json.Unmarshal(rec.Body.Bytes(), &exp); err != nil {
		t.Fatal(err)
	}
	if exp.Explain.State != StateQueued || exp.Explain.BlockedReason != "deps" ||
		len(exp.Explain.DepsBlocking) != 1 || exp.Explain.DepsBlocking[0] != a.ID {
		t.Fatalf("explain deps = %+v", exp.Explain)
	}
	// Explain: host paused.
	if err := st.SetHostSettings(ctx, HostSettings{MaxConcurrency: 2, Paused: true}); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, http.MethodGet, "/tasks/"+dep.ID+"/explain", "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &exp); err != nil {
		t.Fatal(err)
	}
	if exp.Explain.BlockedReason != "paused:host" {
		t.Fatalf("explain paused host = %q", exp.Explain.BlockedReason)
	}
	// The queue page shares one dispatch snapshot, including beyond the
	// old 20-task prefetch limit. Ordinary lists do not request this work.
	for range 16 {
		task := mk("waiting")
		if _, err := st.TransitionTask(ctx, task.ID, StateQueued); err != nil {
			t.Fatal(err)
		}
	}
	other := mk("not queued")
	svc := httptest.NewServer(http.StripPrefix("/v1", h))
	defer svc.Close()
	cl := NewClient(svc.URL, svc.Client(), "")
	f := TaskFilter{SpaceID: sp.ID, Limit: 100}
	page, err := cl.ListTaskPage(ctx, f, true)
	if err != nil || len(page.Explain) != 21 || page.Explain[dep.ID].BlockedReason != "paused:host" || len(page.Explain[dep.ID].DepsBlocking) != 1 || page.Explain[other.ID].State != "" {
		t.Fatalf("queue explanations: %+v, %v", page.Explain, err)
	}
	plain, err := cl.ListTaskPage(ctx, f, false)
	if err != nil || plain.Explain != nil || len(plain.Tasks) != 22 {
		t.Fatalf("ordinary task list: %d tasks, %v", len(plain.Tasks), err)
	}
	if err := st.SetHostSettings(ctx, HostSettings{MaxConcurrency: 2, Paused: false}); err != nil {
		t.Fatal(err)
	}
	// Explain: space auto_schedule off and non-queued.
	sp2 := sp
	sp2.AutoSchedule = false
	if _, err := st.UpdateSpace(ctx, sp2); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, http.MethodGet, "/tasks/"+dep.ID+"/explain", "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &exp); err != nil {
		t.Fatal(err)
	}
	if exp.Explain.BlockedReason != "auto_schedule_off" {
		t.Fatalf("explain auto_schedule off = %q", exp.Explain.BlockedReason)
	}
	rec = doJSON(t, h, http.MethodGet, "/tasks/"+backlog.ID+"/explain", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("explain backlog status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &exp); err != nil {
		t.Fatal(err)
	}
	if exp.Explain.BlockedReason != "" && exp.Explain.State != StateQueued {
		t.Fatalf("explain queued = %+v", exp.Explain)
	}
	rec = doJSON(t, h, http.MethodPost, "/tasks/"+backlog.ID+"/cancel", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/tasks/"+backlog.ID+"/explain", "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &exp); err != nil {
		t.Fatal(err)
	}
	if exp.Explain.BlockedReason != "not_queued" {
		t.Fatalf("explain canceled = %+v", exp.Explain)
	}
}
