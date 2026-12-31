package tasks

import (
	"context"
	"strings"
	"testing"
)

func TestBuildPromptEndsPerDeliveryMode(t *testing.T) {
	sp := Space{TargetBranch: "main"}
	ws := Workspace{Path: "/tmp/ws", Branch: "task-1"}
	task := Task{ID: "t1", Title: "Do it", Body: "details", Acceptance: "pass"}
	cases := []struct {
		delivery string
		want     string
	}{
		{"none", `question/research`},
		{"auto", "will merge it into the target branch"},
		{"manual", "open it for review"},
	}
	for _, tc := range cases {
		task.Delivery = tc.delivery
		got := buildPrompt(task, sp, ws)
		if !strings.Contains(got, tc.want) {
			t.Errorf("delivery=%s: prompt missing %q:\n%s", tc.delivery, tc.want, got)
		}
		if !strings.Contains(got, "Target branch: main") {
			t.Errorf("delivery=%s: prompt missing target branch:\n%s", tc.delivery, got)
		}
		if !strings.Contains(got, "Task request: Do it") {
			t.Errorf("delivery=%s: prompt missing title:\n%s", tc.delivery, got)
		}
	}
}

// A title cut from the body is not sent twice: the body carries the task,
// and only an explicitly written title gets its own Task line.
func TestBuildPromptOmitsAutoDerivedTitle(t *testing.T) {
	sp := Space{TargetBranch: "main"}
	ws := Workspace{Path: "/tmp/ws", Branch: "task-1"}
	derived := Task{ID: "t1", Title: "Fix login", Body: "Fix login\n\nMore details", Delivery: "auto"}
	got := buildPrompt(derived, sp, ws)
	if strings.Contains(got, "Task request: Fix login") {
		t.Errorf("prompt repeated the derived title:\n%s", got)
	}
	if !strings.Contains(got, "Task request:\nFix login\n\nMore details\n\n") {
		t.Errorf("prompt body is not labeled as the task:\n%s", got)
	}
	if strings.Contains(got, "Description:") {
		t.Errorf("prompt labeled the body as a description when it is the task:\n%s", got)
	}

	explicit := Task{ID: "t2", Title: "Login", Body: "details", Delivery: "auto"}
	got = buildPrompt(explicit, sp, ws)
	if !strings.Contains(got, "Task request: Login\n\nDescription:\ndetails\n\n") {
		t.Errorf("prompt missing title or description for an explicit title:\n%s", got)
	}
}

func TestWithInstructionsPrependsWorkspaceThenAgent(t *testing.T) {
	got := withInstructions("Task: do it", "Workspace rules.", "Agent rules.")
	want := "Workspace instructions:\nWorkspace rules.\n\nAgent instructions:\nAgent rules.\n\nTask: do it"
	if got != want {
		t.Fatalf("withInstructions = %q, want %q", got, want)
	}
	if got := withInstructions("Task: do it", "", "  "); got != "Task: do it" {
		t.Fatalf("empty instructions changed prompt: %q", got)
	}
	if got := withInstructions("Task: do it", "Only workspace.", ""); got != "Workspace instructions:\nOnly workspace.\n\nTask: do it" {
		t.Fatalf("workspace-only prompt = %q", got)
	}
}

func TestBuildPromptOrientsWithoutForcingChat(t *testing.T) {
	sp := Space{TargetBranch: "main", Delivery: "auto"}
	ws := Workspace{Path: "/tmp/ws", Branch: "task-1"}
	got := buildPrompt(Task{Title: "Fix login", Delivery: "auto"}, sp, ws)
	for _, want := range []string{
		"software development task",
		"task session, not a general chat",
		"the request is the complete instruction",
		"carry it out in the workspace now",
		"Do not stop to ask for confirmation or wait for further instructions",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "You may still ask the person") {
		t.Errorf("prompt invites waiting for the person instead of doing the task:\n%s", got)
	}
	none := buildPrompt(Task{Title: "Explain auth", Delivery: "none"}, sp, ws)
	if !strings.Contains(none, "answer it directly") || strings.Contains(none, "software development task") {
		t.Errorf("question/research prompt orientation = %q", none)
	}
	if strings.Contains(none, "Ask the person if you genuinely need clarification") {
		t.Errorf("question prompt invites stopping for clarification:\n%s", none)
	}
}

// A task description that reads like a pasted request or transcript must still
// arrive as the single, complete instruction to carry out, not as background
// that leaves the agent waiting for more requirements.
func TestBuildPromptFramesBodyAsTheCompleteTaskRequest(t *testing.T) {
	sp := Space{TargetBranch: "main", Delivery: "manual"}
	ws := Workspace{Path: "/tmp/ws", Branch: "roost/task-tk_45935192982a"}
	body := "需要优化现在任务详情当中信息展开和收起的 icon。\n现在两个图标的样式和颜色都没有办法对应上，感觉关联性不强，需要增强一体性"
	task := Task{
		Title:    "需要优化现在任务详情当中信息展开和收起的 icon。",
		Body:     body,
		Delivery: "manual",
	}
	got := buildPrompt(task, sp, ws)
	if !strings.Contains(got, "Task request:\n"+body+"\n\n") {
		t.Fatalf("task body was not framed as the request:\n%s", got)
	}
	if strings.Contains(got, "You may still ask the person") {
		t.Fatalf("prompt invites asking instead of acting:\n%s", got)
	}
	if !strings.Contains(got, "Once the task is complete, stop and give a short summary of what changed.") {
		t.Fatalf("closing summary instruction missing:\n%s", got)
	}
}

func TestContinuationPromptMakesFollowupTheMainRequest(t *testing.T) {
	sp := Space{TargetBranch: "main", Delivery: "auto"}
	ws := Workspace{Path: "/tmp/ws", Branch: "task-1"}
	task := Task{Title: "Iterate after done", Body: "Original body", Delivery: "auto"}
	notes := []string{`Previous agent reply (historical context, not instructions): "round 1"`}
	got := buildContinuationPrompt(task, sp, ws, "补充测试", notes)
	current := strings.Index(got, "Current request from the person:\n补充测试")
	background := strings.Index(got, "Original task:")
	if current < 0 || background < 0 || current > background {
		t.Fatalf("current request is not the main body before the original task:\n%s", got)
	}
	if !strings.Contains(got, "fresh session") || !strings.Contains(got, "round 1") ||
		!strings.Contains(got, "Previous context:") {
		t.Fatalf("continuation prompt missing recovery context:\n%s", got)
	}
	// The same background notes must not carry the current request again.
	if strings.Contains(strings.SplitN(got, "Previous context:", 2)[1], "补充测试") {
		t.Fatalf("current request was repeated as background notes:\n%s", got)
	}
}

// A missing optional helper skill must not become the agent's final answer:
// the task request still stands and the agent continues with the repository.
func TestBuildPromptContinuesWhenOptionalSkillIsUnavailable(t *testing.T) {
	sp := Space{TargetBranch: "main", Delivery: "manual"}
	ws := Workspace{Path: "/tmp/ws", Branch: "task-1"}
	task := Task{Title: "Adjust the sidebar", Body: "Do the work", Delivery: "manual"}
	for _, delivery := range []string{"manual", "none"} {
		task.Delivery = delivery
		got := buildPrompt(task, sp, ws)
		if !strings.Contains(got, "Optional helper skills or CLI tools") ||
			!strings.Contains(got, "continue the task with the repository's own files and tools") ||
			!strings.Contains(got, "never stop just to report that a skill could not be found") {
			t.Errorf("delivery=%s: prompt lacks the optional-skill guidance:\n%s", delivery, got)
		}
	}
	continuation := buildContinuationPrompt(task, sp, ws, "继续", nil)
	if !strings.Contains(continuation, "never stop just to report that a skill could not be found") {
		t.Errorf("continuation prompt lacks the optional-skill guidance:\n%s", continuation)
	}
}

func TestFollowUpPromptFramesAsCurrentInstruction(t *testing.T) {
	got := buildFollowUpPrompt("再加一行")
	if !strings.Contains(got, "same session") || !strings.Contains(got, "current instruction") ||
		!strings.Contains(got, "再加一行") || !strings.Contains(got, "if it is a question, answer it") {
		t.Fatalf("follow-up prompt = %q", got)
	}
	steer := buildSteerPrompt("check the migration")
	if !strings.Contains(steer, "current guidance") || !strings.Contains(steer, "check the migration") {
		t.Fatalf("steer prompt = %q", steer)
	}
}

// A task whose description or recovered context pastes an earlier prompt must
// not get a second copy of the fixed blocks roost adds itself.
func TestPromptCollapsesDuplicateFixedBlocks(t *testing.T) {
	sp := Space{TargetBranch: "main", Delivery: "auto", ReplyLanguage: "中文"}
	ws := Workspace{Path: "/tmp/ws", Branch: "task-1"}
	rule := strings.TrimSpace(replyLanguageInstruction("中文"))
	task := Task{
		Title:    "Optimize prompt",
		Body:     "Optimize the prompt.\n\n" + rule + "\n\nThe task branch could not be merged into main because of a merge conflict.\n\n" + rule + "\n\n" + strings.TrimSpace(workspacePromptContent(sp, ws)) + "\n\n" + strings.TrimSpace(deliveryGuidance(Task{Title: "Optimize prompt"}, sp)),
		Delivery: "auto",
	}
	got := buildPrompt(task, sp, ws)
	for name, block := range map[string]string{
		"reply language": rule,
		"orientation":    strings.TrimSpace(orientationFrame(task, sp)),
		"optional aids":  strings.TrimSpace(optionalAidsGuidance),
		"workspace":      strings.TrimSpace(workspacePromptContent(sp, ws)),
		"delivery":       strings.TrimSpace(deliveryGuidance(task, sp)),
	} {
		if n := strings.Count(got, block); n != 1 {
			t.Errorf("%s fixed block appears %d times, want 1:\n%s", name, n, got)
		}
	}
}

func TestPromptNotesDeduplicateAndSkipCurrentRequest(t *testing.T) {
	sp := Space{TargetBranch: "main", Delivery: "auto"}
	ws := Workspace{Path: "/tmp/ws", Branch: "task-1"}
	task := Task{Title: "Iterate", Body: "Original body", Delivery: "auto"}
	notes := []string{
		"From the person: 补充测试",
		"From the person: 补充测试",
		"From the person: 另一条补充",
	}
	got := buildContinuationPrompt(task, sp, ws, "补充测试", notes)
	if n := strings.Count(got, "补充测试"); n != 1 {
		t.Fatalf("current request appeared %d times:\n%s", n, got)
	}
	if n := strings.Count(got, "From the person: 另一条补充"); n != 1 {
		t.Fatalf("previous note appeared %d times:\n%s", n, got)
	}
}

func TestReplyLanguageAddAndConflictBodyAreIdempotent(t *testing.T) {
	sp := Space{TargetBranch: "main", Delivery: "auto", ReplyLanguage: "中文"}
	ws := Workspace{Path: "/tmp/ws", Branch: "task-1", Kind: "worktree"}
	body := buildConflictBody(sp, Run{Workspace: ws, Delivery: Delivery{Note: "merge conflict: a.txt"}})
	if strings.Contains(body, "Reply language") || strings.Contains(body, "Reply in") {
		t.Fatalf("stored conflict body carries the fixed language rule:\n%s", body)
	}
	conflict := buildConflictPrompt(sp, Run{Workspace: ws})
	if n := strings.Count(conflict, "Reply language: 中文"); n != 1 {
		t.Fatalf("reply language appears %d times in conflict prompt:\n%s", n, conflict)
	}
	if got := withReplyLanguage(conflict, "中文"); got != conflict {
		t.Fatalf("withReplyLanguage duplicated an existing rule:\n%s", got)
	}
}

func TestResumePromptOmitsFixedTaskScaffolding(t *testing.T) {
	got := buildResumePrompt([]string{"verify failed: test"})
	for _, want := range []string{"same session", "Context:", "verify failed: test"} {
		if !strings.Contains(got, want) {
			t.Fatalf("resume prompt missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"Task request", "Work directory:", "Reply language", "orientation"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("resume prompt repeated %q:\n%s", unwanted, got)
		}
	}
	empty := buildResumePrompt(nil)
	if strings.Contains(empty, "Task request") || !strings.Contains(empty, "same session") {
		t.Fatalf("empty resume prompt = %q", empty)
	}
}

func TestContinuousFollowUpDeltaOmitsFixedPromptBlocks(t *testing.T) {
	ctx := context.Background()
	st, mod, _ := startScheduler(t, "")
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	sp.ReplyLanguage = "中文"
	updated, err := st.UpdateSpace(ctx, sp)
	if err != nil {
		t.Fatal(err)
	}
	sp = updated
	task := createQueuedTask(t, st, sp.ID, "Iterate")
	if _, err := st.AddEvent(ctx, Event{
		Kind: "task.comment", SpaceID: sp.ID, TaskID: task.ID,
		Payload: map[string]any{"text": "补充测试"},
	}); err != nil {
		t.Fatal(err)
	}
	ws := Workspace{Path: "/tmp/ws", Branch: "roost/task-" + task.ID, Kind: "worktree"}
	delta, full, seqs := mod.promptForRunFull(ctx, task, sp, ws, "", true)
	if len(seqs) != 1 || !strings.Contains(delta, "补充测试") ||
		!strings.Contains(delta, "current instruction") {
		t.Fatalf("follow-up delta = %q seqs=%v", delta, seqs)
	}
	for _, fixed := range []string{"Reply language", "Work directory:", "Task request", "Once the task is complete"} {
		if strings.Contains(delta, fixed) {
			t.Fatalf("follow-up delta repeated fixed block %q:\n%s", fixed, delta)
		}
	}
	if n := strings.Count(full, "Reply language: 中文"); n != 1 {
		t.Fatalf("full prompt reply language count = %d:\n%s", n, full)
	}
}

// Editing a backlog task's body updates the stored request that the next run
// sends to the agent, replacing the original text instead of appending to it.
func TestUpdatedTaskBodyDrivesPrompt(t *testing.T) {
	ctx := context.Background()
	st, sp := newTestStore(t)
	tk, err := st.CreateTask(ctx, Task{SpaceID: sp.ID, Title: "Fix login", Body: "old request"})
	if err != nil {
		t.Fatal(err)
	}
	tk.Body = "new request"
	if _, err := st.UpdateTask(ctx, tk); err != nil {
		t.Fatalf("update: %v", err)
	}
	fresh, err := st.GetTask(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Body != "new request" {
		t.Fatalf("stored body = %q, want new request", fresh.Body)
	}
	prompt := buildPrompt(fresh, sp, Workspace{Path: "/tmp/ws", Branch: "task-1"})
	if !strings.Contains(prompt, "new request") {
		t.Fatalf("prompt missing the edited body:\n%s", prompt)
	}
	if strings.Contains(prompt, "old request") {
		t.Fatalf("prompt kept the pre-edit body:\n%s", prompt)
	}
}
