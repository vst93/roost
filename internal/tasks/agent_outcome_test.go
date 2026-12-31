package tasks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentSessionOutcomeDetectsPiError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	body := `{"type":"message","id":"u1","message":{"role":"user","content":"Task: fix the build"}}
{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"Error reading response: malformed server-sent event JSON.","provider":"magpie","model":"group/dsv41"}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	outcome, ok := agentSessionOutcome(context.Background(), path, "pi")
	if !ok || !outcome.Failed || !strings.Contains(outcome.Error, "malformed server-sent event JSON") {
		t.Fatalf("outcome = %+v ok=%v", outcome, ok)
	}
	if outcome.Reply != "" {
		t.Fatalf("reply = %q, want empty on failed turn", outcome.Reply)
	}
}

func TestAgentSessionOutcomeKeepsPartialReplyAndError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	body := `{"type":"message","id":"u1","message":{"role":"user","content":"Task: fix"}}
{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","content":[{"type":"text","text":"partial"}],"stopReason":"aborted","errorMessage":"Operation aborted"}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	outcome, ok := agentSessionOutcome(context.Background(), path, "pi")
	if !ok || !outcome.Failed || outcome.Error != "Operation aborted" || outcome.Reply != "partial" {
		t.Fatalf("outcome = %+v ok=%v", outcome, ok)
	}
}

func TestAgentSessionOutcomeRecoveredErrorEndsNormal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	body := `{"type":"message","id":"u1","message":{"role":"user","content":"Task: fix"}}
{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"temporary provider error"}}
{"type":"message","id":"a2","parentId":"a1","message":{"role":"assistant","content":[{"type":"text","text":"all fixed"}]}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	outcome, ok := agentSessionOutcome(context.Background(), path, "pi")
	if !ok || outcome.Failed || outcome.Reply != "all fixed" || outcome.Error != "" {
		t.Fatalf("outcome = %+v ok=%v", outcome, ok)
	}
}

func TestAgentSessionOutcomeDetectsCodexTaskCompleteError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout-abc.jsonl")
	body := `{"type":"event_msg","payload":{"type":"task_complete","error":{"message":"unexpected status 521"}},"timestamp":"2026-01-02T10:00:00Z"}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	outcome, ok := agentSessionOutcome(context.Background(), path, "codex")
	if !ok || !outcome.Failed || outcome.Error != "unexpected status 521" {
		t.Fatalf("outcome = %+v ok=%v", outcome, ok)
	}
}

func TestFinishRunBlocksOnAgentError(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	repo, _ := initRepoWithCommit(t)
	session := filepath.Join(t.TempDir(), "session.jsonl")
	var err error
	writeSession := func() error {
		body := `{"type":"message","id":"u1","message":{"role":"user","content":"Task: fix the build"}}
{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"Error reading response: malformed server-sent event JSON."}}
`
		return os.WriteFile(session, []byte(body), 0o644)
	}
	if err = writeSession(); err != nil {
		t.Fatal(err)
	}
	herdr.onPrompt = func(string) {
		_ = os.WriteFile(filepath.Join(herdr.lastCwd, "agent-change.txt"), []byte("x"), 0o644)
		// onPrompt runs with the fake herdr state lock held.
		for i := range herdr.panes {
			herdr.panes[i].Agent = "pi"
			herdr.panes[i].AgentSession.Agent = "pi"
			herdr.panes[i].AgentSession.Value = session
		}
	}
	st, mod, _ := startScheduler(t, sock)

	sp, err := st.CreateSpace(ctx, Space{
		Name: "demo", BaseDir: repo, Agent: "pi", TargetBranch: "main", Concurrency: 1,
		Isolation: "worktree", AutoCommit: true, AutoSchedule: true, HumanReview: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "Agent errors out")

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mod.Start(runCtx)
	defer mod.Close()

	waitPrompted(t, herdr)
	waitFor(t, func() bool {
		runs, _ := st.ListRuns(ctx, task.ID)
		return len(runs) == 1 && runs[0].Session.Session == session
	})
	herdr.setStatus("idle")
	got := waitTaskState(t, st, task.ID, StateBlocked)
	if got.State != StateBlocked {
		t.Fatalf("task state = %q, want blocked", got.State)
	}
	runs, err := st.ListRuns(ctx, task.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
	last := runs[len(runs)-1]
	if last.State != RunFailed || !strings.Contains(last.Error, "malformed server-sent event JSON") {
		t.Fatalf("run = %+v, want failed with agent error", last)
	}
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	sawErrorEvent, sawReply := false, false
	for _, ev := range events {
		switch ev.Kind {
		case "run.agent_error":
			sawErrorEvent = true
			raw, _ := json.Marshal(ev.Payload)
			if !strings.Contains(string(raw), "malformed server-sent event JSON") {
				t.Fatalf("run.agent_error payload = %s", raw)
			}
		case "task.agent.reply":
			sawReply = true
		}
	}
	if !sawErrorEvent {
		t.Fatal("missing run.agent_error event")
	}
	if sawReply {
		t.Fatal("a failed agent turn was recorded as a normal reply")
	}
}
