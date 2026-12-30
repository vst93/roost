package tasks

import (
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
		if !strings.Contains(got, "Task: Do it") {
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
	if strings.Contains(got, "Task: Fix login") {
		t.Errorf("prompt repeated the derived title:\n%s", got)
	}
	if !strings.Contains(got, "Task:\nFix login\n\nMore details\n\n") {
		t.Errorf("prompt body is not labeled as the task:\n%s", got)
	}
	if strings.Contains(got, "Description:") {
		t.Errorf("prompt labeled the body as a description when it is the task:\n%s", got)
	}

	explicit := Task{ID: "t2", Title: "Login", Body: "details", Delivery: "auto"}
	got = buildPrompt(explicit, sp, ws)
	if !strings.Contains(got, "Task: Login\n\nDescription:\ndetails\n\n") {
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
		"carry the task out in the workspace",
		"ask the person when you genuinely need clarification",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q:\n%s", want, got)
		}
	}
	none := buildPrompt(Task{Title: "Explain auth", Delivery: "none"}, sp, ws)
	if !strings.Contains(none, "stay focused on the task") || strings.Contains(none, "software development task") {
		t.Errorf("question/research prompt orientation = %q", none)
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
