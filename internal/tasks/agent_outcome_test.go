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

// A Claude transcript can mix subagent sidechain rows into the main file;
// those rows are not the person's conversation and must not become the
// task's reply.
func TestAgentSessionOutcomeIgnoresClaudeSidechain(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	body := `{"type":"user","message":{"role":"user","content":"Task: fix the build"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}
{"type":"user","isSidechain":true,"message":{"role":"user","content":"subagent prompt"}}
{"type":"assistant","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"unrelated sidechain answer"}]}}
{"type":"user","isMeta":true,"message":{"role":"user","content":"<local-command-caveat>note"}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	outcome, ok := agentSessionOutcome(context.Background(), path, "claude")
	if !ok || outcome.Failed || outcome.Reply != "done" {
		t.Fatalf("outcome = %+v ok=%v, want the main turn's reply", outcome, ok)
	}
}

// The legacy JSONL fallback must not report an earlier turn's assistant text
// when the current turn has no reply yet.
func TestAgentSessionReplyStopsAtLastUserMessage(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.jsonl")
	body := `{"type":"message","message":{"role":"user","content":"first prompt"}}
{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"first reply"}]}}
{"type":"message","message":{"role":"user","content":"second prompt"}}
`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := agentSessionReply(p); got != "" {
		t.Fatalf("agentSessionReply = %q, want empty when the current turn has no reply", got)
	}
}

// A pause between turns (user message with no reply yet) yields an empty
// outcome instead of the previous answer.
func TestOutcomeFromEventsIgnoresPreviousTurnReply(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	body := `{"type":"message","id":"u1","message":{"role":"user","content":"first"}}
{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","content":"first answer"}}
{"type":"message","id":"u2","parentId":"a1","message":{"role":"user","content":"second"}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	outcome, ok := agentSessionOutcome(context.Background(), path, "pi")
	if !ok || outcome.Failed || outcome.Reply != "" {
		t.Fatalf("outcome = %+v ok=%v, want empty reply for an unanswered turn", outcome, ok)
	}
}

// A pane snapshot still holds the prompt, chrome and older output; only the
// last output block is a candidate reply.
func TestPaneReplyTextTakesLastBlock(t *testing.T) {
	screen := "roost-tk_abc | codex\n\nTask request: fix the bug\n\nworking...\n\nAll done: fixed the bug\nand added a test.\n"
	if got := paneReplyText(screen); got != "All done: fixed the bug\nand added a test." {
		t.Fatalf("paneReplyText = %q", got)
	}
}

// When the session transcript is readable and the current turn has no
// assistant text yet, recordAgentReply must not fall back to the pane screen
// (which still shows the prompt and older output) as the reply.
func TestRecordAgentReplyDoesNotUsePaneScreenWhenTranscriptIsReadable(t *testing.T) {
	ctx := context.Background()
	herdr, sock := newFakeHerdrState(t)
	herdr.setReply("OLD PANE OUTPUT\nTask request: fix the bug")
	st, mod, _ := startScheduler(t, sock)
	sp, err := st.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatal(err)
	}
	task := createQueuedTask(t, st, sp.ID, "No reply yet")
	dir := t.TempDir()
	session := filepath.Join(dir, "session.jsonl")
	// A legacy linear transcript whose current turn is unanswered.
	body := `{"type":"message","id":"u1","message":{"role":"user","content":"first"}}
{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","content":"first answer"}}
{"type":"message","id":"u2","parentId":"a1","message":{"role":"user","content":"second"}}
`
	if err := os.WriteFile(session, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	herdr.addPane("pn_reply")
	herdr.mu.Lock()
	herdr.panes[0].Agent = "pi"
	herdr.panes[0].AgentSession.Value = session
	herdr.mu.Unlock()
	run, err := st.CreateRun(ctx, Run{TaskID: task.ID, State: RunRunning, Phase: "running",
		Session: SessionRef{PaneID: "pn_reply", Agent: "pi", Session: session}})
	if err != nil {
		t.Fatal(err)
	}
	mod.recordAgentReply(ctx, &run, task)
	events, _, err := st.ListEvents(ctx, EventFilter{TaskID: task.ID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Kind == "task.agent.reply" {
			raw, _ := json.Marshal(ev.Payload)
			t.Fatalf("recorded a reply from the pane/old turn: %s", raw)
		}
	}
}
