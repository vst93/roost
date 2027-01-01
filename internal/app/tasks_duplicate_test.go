package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

func TestTaskUserInputsCollectsHumanMessages(t *testing.T) {
	when := time.Date(2026, 2, 3, 4, 5, 0, 0, time.UTC)
	events := []tasks.Event{
		{Seq: 1, Kind: "task.created", Payload: map[string]any{"body": "original"}},
		{Seq: 2, Kind: "task.agent.reply", Payload: map[string]any{"text": "bot reply"}},
		{Seq: 3, TS: when, Kind: "task.steer", Payload: map[string]any{"text": "  steer one  "}},
		{Seq: 4, Kind: "task.comment", Payload: map[string]any{"text": "note two", "followup": true}},
		{Seq: 5, Kind: "task.comment", Payload: map[string]any{"text": "server conflict prompt", "conflict": true}},
		{Seq: 6, Kind: "task.comment", Payload: map[string]any{"text": "   "}},
		{Seq: 7, Kind: "task.comment.delivered", Payload: map[string]any{"text": "receipt"}},
		{Seq: 8, Kind: "task.comment", Payload: map[string]any{"text": "third"}},
	}
	inputs := taskUserInputs(events)
	if len(inputs) != 3 {
		t.Fatalf("inputs = %+v, want 3 human messages", inputs)
	}
	want := []struct {
		seq  int64
		kind string
		text string
	}{
		{3, "task.steer", "steer one"},
		{4, "task.comment", "note two"},
		{8, "task.comment", "third"},
	}
	for i, w := range want {
		if inputs[i].Seq != w.seq || inputs[i].Kind != w.kind || inputs[i].Text != w.text {
			t.Fatalf("input %d = %+v, want %+v", i, inputs[i], w)
		}
	}
	if !inputs[0].TS.Equal(when) {
		t.Fatalf("input timestamp = %v, want %v", inputs[0].TS, when)
	}

	merged := mergedTaskBody("Original body", inputs, map[int64]bool{3: true, 8: true})
	for _, wantPart := range []string{"Original body", S("tasks.duplicate.mergedHeading"), fmt.Sprintf(S("tasks.duplicate.inputLabel"), 1), "steer one", fmt.Sprintf(S("tasks.duplicate.inputLabel"), 2), "third"} {
		if !strings.Contains(merged, wantPart) {
			t.Fatalf("merged body missing %q:\n%s", wantPart, merged)
		}
	}
	if strings.Contains(merged, "note two") {
		t.Fatalf("merged body included an unselected input:\n%s", merged)
	}
	if got := mergedTaskBody("  Original body  ", inputs, nil); got != "Original body" {
		t.Fatalf("merged body with no selection = %q, want just the original body", got)
	}
}

func TestTaskDetailMoreMenuOffersDuplicate(t *testing.T) {
	a := detailTestApp(t, tasks.StateBlocked, nil, nil)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	var more ui.AccessInfo
	found := false
	for _, info := range tt.AccessAll() {
		if info.Name == S("tasks.card.more") {
			if !found || info.Bounds.X > more.Bounds.X {
				more, found = info, true
			}
		}
	}
	if !found {
		t.Fatalf("detail header has no more button; texts = %q", tt.Texts())
	}
	tt.ClickAt(more.Bounds.Center())
	tt.Frame()
	if !tt.HasText(S("tasks.duplicate.original")) || !tt.HasText(S("tasks.duplicate.merged")) {
		t.Fatalf("detail menu missing duplicate actions; texts = %q", tt.Texts())
	}
}

func TestPhoneTaskDetailMenuOffersDuplicate(t *testing.T) {
	a := detailTestApp(t, tasks.StateBlocked, nil, nil)
	a.platform = "ios"
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("tasks.phone.actions")); err != nil {
		t.Fatalf("open phone detail menu: %v", err)
	}
	tt.Frame()
	if !tt.HasText(S("tasks.duplicate.original")) || !tt.HasText(S("tasks.duplicate.merged")) {
		t.Fatalf("phone detail menu missing duplicate actions; texts = %q", tt.Texts())
	}
}

func TestTaskDuplicateMergeDialogSelectsInputs(t *testing.T) {
	events := []tasks.Event{
		{Seq: 1, Kind: "task.created", Payload: map[string]any{"body": "original"}},
		{Seq: 2, TS: time.Now(), Kind: "task.comment", Payload: map[string]any{"text": "first note"}},
		{Seq: 3, TS: time.Now(), Kind: "task.steer", Payload: map[string]any{"text": "second note"}},
	}
	a := detailTestApp(t, tasks.StateBlocked, nil, events)
	a.tasks.detail.Body = "original description"
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	var more ui.AccessInfo
	found := false
	for _, info := range tt.AccessAll() {
		if info.Name == S("tasks.card.more") {
			if !found || info.Bounds.X > more.Bounds.X {
				more, found = info, true
			}
		}
	}
	if !found {
		t.Fatalf("detail header has no more button; texts = %q", tt.Texts())
	}
	tt.ClickAt(more.Bounds.Center())
	tt.Frame()
	if err := tt.Click(S("tasks.duplicate.merged")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	d := a.tasks.duplicate
	if d == nil || !d.open || len(d.inputs) != 2 || len(d.selected) != 2 {
		t.Fatalf("merged dialog state = %+v", d)
	}
	if !tt.HasText("first note") || !tt.HasText("second note") {
		t.Fatalf("dialog missing user inputs; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.duplicate.selectNone")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.tasks.duplicate.selected) != 0 {
		t.Fatalf("clear left selections: %+v", a.tasks.duplicate.selected)
	}
	if err := tt.Click(S("tasks.duplicate.selectAll")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.tasks.duplicate.selected) != 2 {
		t.Fatalf("select all left selections: %+v", a.tasks.duplicate.selected)
	}
}

func TestTaskDuplicateCopiesConfigAndMergesSelectedInputs(t *testing.T) {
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
	agent, err := st.CreateAgent(ctx, tasks.Agent{Name: "Bot", Kind: "pi"})
	if err != nil {
		t.Fatal(err)
	}
	dep, err := st.CreateTask(ctx, tasks.Task{SpaceID: space.ID, Title: "dep"})
	if err != nil {
		t.Fatal(err)
	}
	upload, err := st.CreateTaskUpload(ctx, "spec.txt", []byte("attached bytes"), "")
	if err != nil {
		t.Fatal(err)
	}
	original, err := st.CreateTask(ctx, tasks.Task{
		SpaceID: space.ID, AgentID: agent.ID, Title: "Original task",
		Body: "Initial description", Acceptance: "Tests pass", Priority: 3,
		Delivery: "manual", Deps: []string{dep.ID},
		Attachments: []tasks.TaskAttachment{{ID: upload.ID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateTask(ctx, tasks.Task{
		ID: original.ID, Revision: original.Revision, SpaceID: original.SpaceID,
		AgentID: original.AgentID, Title: original.Title, Body: "Edited body",
		Acceptance: original.Acceptance, Priority: original.Priority, Delivery: original.Delivery,
		Deps: original.Deps, Attachments: original.Attachments,
	}); err != nil {
		t.Fatal(err)
	}
	comment, err := st.AddEvent(ctx, tasks.Event{
		TaskID: original.ID, SpaceID: original.SpaceID, Kind: "task.comment",
		Payload: map[string]any{"text": "first follow up", "followup": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	steer, err := st.AddEvent(ctx, tasks.Event{
		TaskID: original.ID, SpaceID: original.SpaceID, Kind: "task.steer", RunID: "r1",
		Payload: map[string]any{"text": "second follow up"},
	})
	if err != nil {
		t.Fatal(err)
	}

	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", space: space.ID, loaded: true}
	a.screen.Set(ScreenTasks)

	a.openTaskDetail(original.ID)
	waitForApp(t, a, func() bool {
		return a.tasks.detail != nil && a.tasks.detail.ID == original.ID && len(a.tasks.events) >= 3
	})

	a.duplicateTaskOriginal(*a.tasks.detail)
	if a.tasks.duplicate == nil || !a.tasks.duplicate.open || a.tasks.duplicate.mode != taskDuplicateModeOriginal {
		t.Fatalf("original copy confirmation = %+v", a.tasks.duplicate)
	}
	a.confirmTaskDuplicate()
	waitForApp(t, a, func() bool {
		return a.tasks.duplicate == nil && a.tasks.detail != nil && a.tasks.detail.ID != original.ID
	})
	firstCopyID := a.tasks.detail.ID
	page, _, err := st.ListTasks(ctx, tasks.TaskFilter{SpaceID: space.ID, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 3 {
		t.Fatalf("tasks after original copy = %d, want 3", len(page))
	}
	var firstCopy tasks.Task
	for _, tk := range page {
		if tk.ID == firstCopyID {
			firstCopy = tk
		}
	}
	if firstCopy.ID == "" {
		t.Fatalf("new task %s not listed", firstCopyID)
	}
	if firstCopy.State != tasks.StateBacklog {
		t.Fatalf("copy state = %s, want backlog", firstCopy.State)
	}
	if firstCopy.Title != original.Title || firstCopy.Body != "Initial description" ||
		firstCopy.Acceptance != original.Acceptance || firstCopy.Priority != original.Priority ||
		firstCopy.Delivery != original.Delivery || firstCopy.AgentID != original.AgentID ||
		firstCopy.SpaceID != original.SpaceID || len(firstCopy.Deps) != 1 || firstCopy.Deps[0] != dep.ID {
		t.Fatalf("copy config = %+v, want original %+v", firstCopy, original)
	}
	if len(firstCopy.Attachments) != 1 || firstCopy.Attachments[0].ID == upload.ID || firstCopy.Attachments[0].Name != "spec.txt" {
		t.Fatalf("copy attachments = %+v, want a fresh copy of spec.txt", firstCopy.Attachments)
	}
	_, data, err := st.GetTaskUpload(ctx, firstCopy.Attachments[0].ID)
	if err != nil || string(data) != "attached bytes" {
		t.Fatalf("copied attachment = %q err=%v", data, err)
	}

	// Open the original again and create a merged copy with only the second
	// user input selected.
	a.openTaskDetail(original.ID)
	waitForApp(t, a, func() bool {
		return a.tasks.detail != nil && a.tasks.detail.ID == original.ID && len(a.tasks.events) >= 3
	})
	a.openTaskDuplicateMerge(*a.tasks.detail)
	if a.tasks.duplicate == nil || !a.tasks.duplicate.open || a.tasks.duplicate.mode != taskDuplicateModeMerged || len(a.tasks.duplicate.inputs) != 2 {
		t.Fatalf("merge dialog = %+v", a.tasks.duplicate)
	}
	if comment.Seq == 0 || steer.Seq == 0 {
		t.Fatal("events missing sequence numbers")
	}
	a.tasks.duplicate.selected = map[int64]bool{steer.Seq: true}
	a.confirmTaskDuplicate()
	waitForApp(t, a, func() bool {
		return a.tasks.duplicate == nil && a.tasks.detail != nil && a.tasks.detail.ID != original.ID && a.tasks.detail.ID != firstCopyID
	})
	mergedID := a.tasks.detail.ID
	page, _, err = st.ListTasks(ctx, tasks.TaskFilter{SpaceID: space.ID, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	var merged tasks.Task
	for _, tk := range page {
		if tk.ID == mergedID {
			merged = tk
		}
	}
	if merged.ID == "" {
		t.Fatalf("merged task %s not listed", mergedID)
	}
	if !strings.Contains(merged.Body, "Initial description") || !strings.Contains(merged.Body, "second follow up") {
		t.Fatalf("merged body = %q, want original plus selected input", merged.Body)
	}
	if strings.Contains(merged.Body, "first follow up") {
		t.Fatalf("merged body = %q, included unselected input", merged.Body)
	}
	if merged.AgentID != original.AgentID || merged.Priority != original.Priority || merged.Delivery != original.Delivery || merged.Acceptance != original.Acceptance {
		t.Fatalf("merged copy config = %+v, want original %+v", merged, original)
	}
}

func TestTaskDuplicateOriginalAsksBeforeCreating(t *testing.T) {
	events := []tasks.Event{
		{Seq: 1, Kind: "task.created", Payload: map[string]any{"body": "original description"}},
	}
	a := detailTestApp(t, tasks.StateBlocked, nil, events)
	// Open the detail header menu and choose the original-description copy.
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	var more ui.AccessInfo
	found := false
	for _, info := range tt.AccessAll() {
		if info.Name == S("tasks.card.more") {
			if !found || info.Bounds.X > more.Bounds.X {
				more, found = info, true
			}
		}
	}
	if !found {
		t.Fatalf("detail header has no more button; texts = %q", tt.Texts())
	}
	tt.ClickAt(more.Bounds.Center())
	tt.Frame()
	if err := tt.Click(S("tasks.duplicate.original")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	d := a.tasks.duplicate
	if d == nil || !d.open || d.mode != taskDuplicateModeOriginal {
		t.Fatalf("original copy should ask before creating, dialog = %+v", d)
	}
	if !tt.HasText("original description") || !tt.HasText(S("tasks.duplicate.confirm")) {
		t.Fatalf("confirmation dialog missing description or confirm; texts = %q", tt.Texts())
	}
	// A single copy must not exist until confirmed.
	if len(a.tasks.list) != 1 {
		t.Fatalf("task list changed before confirmation: %+v", a.tasks.list)
	}
	if err := tt.Click(S("tasks.cancel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.tasks.duplicate != nil {
		t.Fatalf("cancel left dialog open: %+v", a.tasks.duplicate)
	}
}

func TestTaskDuplicateMergeDialogShowsMessagesWithoutUserComments(t *testing.T) {
	events := []tasks.Event{
		{Seq: 1, Kind: "task.created", Payload: map[string]any{"body": "original description"}},
		{Seq: 2, TS: time.Now(), Kind: "task.agent.reply", Payload: map[string]any{"text": "bot answer text"}},
		{Seq: 3, TS: time.Now(), Kind: "task.agent.reply", Payload: map[string]any{"text": "{\"tool_calls\":[]}"}},
		{Seq: 4, TS: time.Now(), Kind: "task.comment", Payload: map[string]any{"text": "merge conflict prompt", "conflict": true}},
	}
	a := detailTestApp(t, tasks.StateBlocked, nil, events)
	msgs := taskDuplicateMessages(events)
	if len(msgs) != 1 || msgs[0].Kind != "task.agent.reply" || msgs[0].Text != "bot answer text" {
		t.Fatalf("messages = %+v, want only the readable bot reply", msgs)
	}
	a.openTaskDuplicateMerge(*a.tasks.detail)
	if a.tasks.duplicate == nil || !a.tasks.duplicate.open || len(a.tasks.duplicate.inputs) != 1 {
		t.Fatalf("merge dialog = %+v", a.tasks.duplicate)
	}
	if len(a.tasks.duplicate.selected) != 0 {
		t.Fatalf("bot replies should start unchecked: %+v", a.tasks.duplicate.selected)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("original description") || !tt.HasText("bot answer text") {
		t.Fatalf("dialog missing description or bot reply; texts = %q", tt.Texts())
	}
	clicked := false
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleCheckBox && strings.Contains(info.Name, S("tasks.duplicate.replyKind")) {
			tt.ClickAt(info.Bounds.Center())
			clicked = true
			break
		}
	}
	if !clicked {
		t.Fatalf("no selectable bot reply in dialog; texts = %q", tt.Texts())
	}
	tt.Frame()
	if len(a.tasks.duplicate.selected) != 1 {
		t.Fatalf("clicking the message card did not select it: %+v", a.tasks.duplicate.selected)
	}
	d := a.tasks.duplicate
	body := mergedTaskBody(d.original, d.inputs, d.selected)
	if !strings.Contains(body, "original description") || !strings.Contains(body, "bot answer text") {
		t.Fatalf("merged body = %q", body)
	}
}
