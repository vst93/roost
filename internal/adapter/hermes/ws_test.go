package hermes

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

// sink is a wsConn whose events are collected instead of sent, so the mapping
// from the gateway's vocabulary to roost's is tested without a socket.
type sink struct {
	conn  *wsConn
	notes []core.Notice
}

func newSink() *sink {
	s := &sink{}
	s.conn = &wsConn{
		pending: map[string]chan frame{},
		asks:    map[string]core.Ask{},
		stored:  map[string]string{},
		lastSeq: map[string]int64{},
		closed:  make(chan struct{}),
	}
	s.conn.emit = func(n core.Notice) { s.notes = append(s.notes, n) }
	return s
}

func (s *sink) event(typ, session string, seq int64, payload any) {
	raw, _ := json.Marshal(payload)
	params, _ := json.Marshal(map[string]any{
		"type": typ, "session_id": session, "seq": seq, "payload": json.RawMessage(raw),
	})
	s.conn.handleEvent(params)
}

func TestMessageDeltaAppendsAndCompleteReplaces(t *testing.T) {
	s := newSink()
	s.event("message.delta", "rt1", 1, map[string]any{"text": "Hello "})
	s.event("message.delta", "rt1", 2, map[string]any{"text": "world"})
	if len(s.notes) != 2 {
		t.Fatalf("notes = %d", len(s.notes))
	}
	for _, n := range s.notes {
		if n.Event == nil || !n.Event.Streaming {
			t.Fatalf("delta not streamed: %+v", n)
		}
		if n.Event.Role != core.RoleAssistant || n.Event.Kind != core.EventMessage {
			t.Errorf("delta role/kind = %v/%v", n.Event.Role, n.Event.Kind)
		}
	}
	s.event("message.complete", "rt1", 3, map[string]any{"text": "Hello world"})
	last := s.notes[len(s.notes)-1]
	if last.Event.Streaming {
		t.Error("the complete event is still marked streaming")
	}
	if last.Status != core.StatusDone {
		t.Errorf("status = %v, want done", last.Status)
	}
	if last.Event.Text != "Hello world" {
		t.Errorf("text = %q", last.Event.Text)
	}
	if !last.TranscriptChanged {
		t.Error("a completed turn did not ask for one snapshot refresh")
	}
}

func TestNullDeltaIsNotAnEmptyMessage(t *testing.T) {
	s := newSink()
	s.event("message.delta", "rt1", 1, map[string]any{"text": nil})
	if len(s.notes) != 0 {
		t.Errorf("a null delta became %d events", len(s.notes))
	}
}

func TestThinkingDeltasMapToThinking(t *testing.T) {
	s := newSink()
	s.event("thinking.delta", "rt1", 1, map[string]any{"text": "let me look"})
	s.event("reasoning.delta", "rt1", 2, map[string]any{"text": " at the test"})
	for _, n := range s.notes {
		if n.Event.Kind != core.EventThinking {
			t.Errorf("kind = %v", n.Event.Kind)
		}
	}
}

func TestToolStartAndComplete(t *testing.T) {
	s := newSink()
	s.event("tool.start", "rt1", 1, map[string]any{
		"name": "Read", "args_text": `{"path":"internal/upload/upload_test.go"}`,
	})
	s.event("tool.complete", "rt1", 2, map[string]any{
		"name": "Read", "result_text": "package upload_test", "summary": "upload_test.go",
	})
	if len(s.notes) != 2 {
		t.Fatalf("notes = %d", len(s.notes))
	}
	start, done := s.notes[0].Event, s.notes[1].Event
	if start.Kind != core.EventTool || start.Tool != "Read" {
		t.Errorf("start = %+v", start)
	}
	if start.Title == "" {
		t.Error("a tool call needs a one-line title")
	}
	if done.Text != "package upload_test" {
		t.Errorf("result = %q", done.Text)
	}
	if done.Streaming {
		t.Error("a finished tool result is not streaming")
	}
}

func TestApprovalBecomesAnAsk(t *testing.T) {
	s := newSink()
	params, _ := json.Marshal(map[string]any{
		"session_id": "rt1", "request_id": "req1",
		"command": "go test ./internal/upload -count=10",
		"choices": []string{"once", "session", "deny"},
	})
	s.conn.handleRequest(frame{ID: "7", Method: "approval", Params: params})
	if len(s.notes) != 1 {
		t.Fatalf("notes = %d", len(s.notes))
	}
	ask := s.notes[0].Ask
	if ask == nil {
		t.Fatal("no ask in the notice")
	}
	if ask.Kind != core.AskApproval || ask.ID != "req1" {
		t.Errorf("ask = %+v", ask)
	}
	if len(ask.Options) != 3 {
		t.Errorf("options = %d", len(ask.Options))
	}
	if s.notes[0].Status != core.StatusBlocked {
		t.Errorf("status = %v, want blocked", s.notes[0].Status)
	}
	// The person must be able to tell a session-wide grant from a one-off.
	var danger int
	for _, o := range ask.Options {
		if o.Danger {
			danger++
		}
		if o.Label == "" {
			t.Errorf("option %q has no label", o.Value)
		}
	}
	if danger == 0 {
		t.Error("no option is marked as granting more than once")
	}
}

func TestClarifyQuestionsKeepTheirChoices(t *testing.T) {
	s := newSink()
	params, _ := json.Marshal(map[string]any{
		"session_id": "rt1", "request_id": "req2",
		"questions": []map[string]any{
			{"qid": "q1", "question": "Which branch?", "choices": []string{"main", "release"}},
			{"qid": "q2", "question": "Why?"},
		},
	})
	s.conn.handleRequest(frame{ID: "8", Method: "clarify", Params: params})
	ask := s.notes[0].Ask
	if ask == nil || ask.Kind != core.AskClarify {
		t.Fatalf("ask = %+v", ask)
	}
	if len(ask.Questions) != 2 {
		t.Fatalf("questions = %d", len(ask.Questions))
	}
	if len(ask.Questions[0].Options) != 2 {
		t.Error("a question the service narrowed to buttons lost them")
	}
	if len(ask.Questions[1].Options) != 0 {
		t.Error("an open question grew options")
	}
}

func TestSecretIsMarkedSecret(t *testing.T) {
	s := newSink()
	params, _ := json.Marshal(map[string]any{"session_id": "rt1", "prompt": "sudo password"})
	s.conn.handleRequest(frame{ID: "9", Method: "sudo", Params: params})
	ask := s.notes[0].Ask
	if ask == nil || ask.Kind != core.AskSecret || !ask.Secret {
		t.Fatalf("ask = %+v", ask)
	}
}

func TestUsageReportsContextWithoutCreatingATranscriptEvent(t *testing.T) {
	s := newSink()
	s.conn.stored["rt1"] = "saved1"
	s.event("session.usage", "rt1", 1, json.RawMessage(`{
		"provider":"openrouter", "model":"anthropic/claude", "context_tokens":82000,
		"context_length":100000, "usage":{"context_used":22000,"context_max":100000}}`))
	s.event("session.usage", "rt1", 2, json.RawMessage(`{"usage":{"context_used":0,"context_max":100000}}`))
	s.event("session.usage", "rt1", 3, json.RawMessage(`{"input_tokens":42000,"context_length":100000}`))
	if len(s.notes) != 3 {
		t.Fatalf("expected three metadata notices, got %+v", s.notes)
	}
	for i, used := range []int64{82000, 0} {
		n := s.notes[i]
		if n.Session != "saved1" || n.Event != nil || n.Status != "" || n.TranscriptChanged ||
			n.Usage == nil || n.Usage.Context == nil || *n.Usage.Context != (core.ContextUsage{Used: used, Size: 100000}) {
			t.Fatalf("unexpected usage notice: %+v / %+v", n, n.Usage)
		}
	}
	if got := s.notes[0].Usage; got.Provider != "openrouter" || got.Model != "anthropic/claude" {
		t.Fatalf("model route = %+v", got)
	}
	if got := s.notes[2].Usage; got == nil || got.TokenUsage == nil || got.TokenUsage.Input != 42000 {
		t.Fatalf("cumulative counters = %+v", got)
	}
}

func TestUnknownEventIsIgnoredNotFatal(t *testing.T) {
	s := newSink()
	s.event("session.title", "rt1", 1, map[string]any{"title": "x"})
	s.event("something.new", "rt1", 2, map[string]any{})
	if len(s.notes) != 0 {
		t.Errorf("unknown events produced %d notes", len(s.notes))
	}
}

func TestRequestCancelRemovesTheAsk(t *testing.T) {
	s := newSink()
	params, _ := json.Marshal(map[string]any{
		"session_id": "rt1", "request_id": "req1", "command": "x",
	})
	s.conn.handleRequest(frame{ID: "7", Method: "approval", Params: params})
	if len(s.conn.pendingAsks()) != 1 {
		t.Fatal("ask not recorded")
	}
	s.event("request.cancel", "rt1", 3, map[string]any{"request_id": "req1"})
	if len(s.conn.pendingAsks()) != 0 {
		t.Error("a cancelled request is still pending")
	}
}

func TestSequenceKeepsEventIDsStable(t *testing.T) {
	s := newSink()
	s.event("message.delta", "rt1", 7, map[string]any{"text": "a"})
	s.event("message.delta", "rt1", 8, map[string]any{"text": "b"})
	if s.notes[0].Event.ID == s.notes[1].Event.ID {
		t.Error("two events share an id, so a delta would replace the wrong one")
	}
	if got := s.conn.lastSeq["rt1"]; got != 8 {
		t.Errorf("lastSeq = %d, want 8", got)
	}
}

func TestChoiceLabelsAreReadable(t *testing.T) {
	for _, v := range []string{"once", "session", "always", "deny"} {
		if got := choiceLabel(v); got == v {
			t.Errorf("choice %q is shown raw", v)
		}
	}
	_ = time.Now()
}

// TestSnapshotPromptKindsAreMapped is the mapping a window relies on for a
// question the runtime is already holding: neither kind arrives as a frame, so
// both are read from the session snapshot's `prompts`.
func TestSnapshotPromptKindsAreMapped(t *testing.T) {
	a := New(Config{BaseURL: "http://127.0.0.1:1", SourceID: "s"})

	approval := a.askOf(snapshotPrompt{
		PromptID: "p1", Kind: "approval",
		Question: "Allow this command?",
		Command:  "rm -rf /tmp/x",
		Choices:  []string{"once", "session", "deny"},
	}, "sess")

	if approval.Kind != core.AskApproval {
		t.Errorf("kind = %v, want approval", approval.Kind)
	}
	if approval.Title == "" {
		t.Error("an approval needs a title to show")
	}
	if len(approval.Options) != 3 {
		t.Errorf("options = %d, want the runtime's three", len(approval.Options))
	}
	// A grant that outlives the one command is marked, so a person can tell it
	// from "just this once".
	var danger int
	for _, o := range approval.Options {
		if o.Danger {
			danger++
		}
	}
	if danger == 0 {
		t.Error("no option is marked as granting more than once")
	}
	if approval.Session != "sess" || approval.ID != "p1" {
		t.Errorf("ask = %+v", approval)
	}

	clarify := a.askOf(snapshotPrompt{
		PromptID: "p2", Kind: "clarify",
		Question: "Which branch?",
		Choices:  []string{"main (Recommended)", "develop"},
	}, "sess")
	if clarify.Kind != core.AskClarify {
		t.Errorf("kind = %v, want clarify", clarify.Kind)
	}
	if len(clarify.Questions) != 1 || len(clarify.Questions[0].Options) != 2 {
		t.Errorf("questions = %+v", clarify.Questions)
	}
	// The label the runtime sent is what goes back: the service maps the shown
	// text to the original value itself.
	if clarify.Options[0].Value != "main (Recommended)" {
		t.Errorf("choice = %q, want the label as sent", clarify.Options[0].Value)
	}
}

// TestDuplicateChoicesAreCollapsed keeps a repeated option from showing twice.
func TestDuplicateChoicesAreCollapsed(t *testing.T) {
	a := New(Config{BaseURL: "http://127.0.0.1:1", SourceID: "s"})
	ask := a.askOf(snapshotPrompt{
		PromptID: "p", Kind: "approval",
		Choices: []string{"once", "once", "deny"},
	}, "s")
	if len(ask.Options) != 2 {
		t.Errorf("options = %d, want 2", len(ask.Options))
	}
}

// TestAsksThePersonNamesTheBlockingTools is what turns "working" into a card.
func TestAsksThePersonNamesTheBlockingTools(t *testing.T) {
	for _, name := range []string{"clarify", "approval", "sudo", "secret", "Clarify"} {
		if !asksThePerson(name) {
			t.Errorf("%q should be treated as blocking on a person", name)
		}
	}
	for _, name := range []string{"read", "bash", "grep", ""} {
		if asksThePerson(name) {
			t.Errorf("%q should not be treated as blocking", name)
		}
	}
}

func TestUsageReadingPrefersTheExactOccupancy(t *testing.T) {
	exact, nested := int64(82000), int64(22000)
	d := usageFrame{Model: "claude", Provider: "openrouter", Used: &exact, Size: 100000}
	d.Usage.Used, d.Usage.Size = &nested, 200000
	if got := d.reading(); got == nil || *got.Context != (core.ContextUsage{Used: 82000, Size: 100000}) {
		t.Fatalf("exact counters = %+v", got)
	}
	// A ticker that only carries the status-bar view still describes occupancy.
	only := usageFrame{}
	only.Usage.Used, only.Usage.Size = &nested, 200000
	if got := only.reading(); got == nil || *got.Context != (core.ContextUsage{Used: 22000, Size: 200000}) {
		t.Fatalf("nested view = %+v", got)
	}
	// No agent yet: an empty frame is not a zero reading.
	if got := (usageFrame{}).reading(); got != nil {
		t.Fatalf("an empty frame invented a reading: %+v", got)
	}
	// The session-cumulative counters survive beside the context window and
	// keep the provider's buckets apart.
	usedCount := usageFrame{
		InputTokens: 1000, OutputTokens: 400, CacheReadTokens: 5000,
		CacheWriteTokens: 200, ReasoningTokens: 100, PromptTokens: 6200,
	}
	u := usedCount.reading()
	if u == nil || u.TokenUsage == nil || *u.TokenUsage != (core.TokenUsage{
		Input: 1000, Output: 400, CacheRead: 5000, CacheWrite: 200, Reasoning: 100,
	}) || u.TokenUsage.Total() != 6600 {
		t.Fatalf("token usage = %+v", u)
	}
}

// A failed turn reports the service's error text as an error row, so the
// conversation shows why no answer arrived.
func TestMessageCompleteErrorBecomesErrorEvent(t *testing.T) {
	s := newSink()
	s.conn.stored["rt1"] = "saved1"
	s.event("message.complete", "rt1", 3, map[string]any{
		"text": "", "error": "provider returned 521", "failure_reason": "upstream",
	})
	if len(s.notes) != 1 {
		t.Fatalf("notes = %+v", s.notes)
	}
	n := s.notes[0]
	if n.Session != "saved1" || n.Event == nil || n.Event.Kind != core.EventError || n.Event.Text != "provider returned 521" {
		t.Fatalf("error notice = %+v / %+v", n, n.Event)
	}
	if n.Status != core.StatusDone || !n.TranscriptChanged {
		t.Fatalf("status/refresh = %v/%v", n.Status, n.TranscriptChanged)
	}
}

// session.info pushed as an event is a usage source, and a window-only reading
// is kept marked unmeasured rather than dropped.
func TestSessionInfoPushCarriesWindow(t *testing.T) {
	s := newSink()
	s.conn.stored["rt1"] = "saved1"
	s.event("session.info", "rt1", 1, json.RawMessage(`{"model":"m","provider":"p","context_length":200000}`))
	if len(s.notes) != 1 || s.notes[0].Usage == nil || s.notes[0].Usage.Context == nil {
		t.Fatalf("notes = %+v", s.notes)
	}
	if got := *s.notes[0].Usage.Context; got != (core.ContextUsage{Used: -1, Size: 200000}) {
		t.Fatalf("context = %+v", got)
	}
}

// message.complete carrying context_used/context_max reports context usage
// even when the gateway never sends a session.usage frame.
func TestMessageCompleteCarriesContext(t *testing.T) {
	s := newSink()
	s.conn.stored["rt1"] = "saved1"
	s.event("message.complete", "rt1", 1, json.RawMessage(`{
		"text":"hi","usage":{"input":100,"output":20,"context_used":13966,"context_max":1048576}}`))
	var usage *core.SessionUsage
	for _, n := range s.notes {
		if n.Usage != nil && n.Usage.Context != nil {
			usage = n.Usage
		}
	}
	if usage == nil || *usage.Context != (core.ContextUsage{Used: 13966, Size: 1048576}) {
		t.Fatalf("usage = %+v notices = %+v", usage, s.notes)
	}
}

func TestHermesUsageCarriesReportedCost(t *testing.T) {
	est := 0.42
	actual := 0.5
	d := usageFrame{InputTokens: 1000, OutputTokens: 100, EstimatedCostUSD: est}
	u := d.reading()
	if u == nil || u.TokenUsage == nil || u.TokenUsage.CostUSD != est || !u.TokenUsage.CostKnown || !u.TokenUsage.CostEstimated {
		t.Fatalf("estimated cost usage = %+v", u)
	}
	d.ActualCostUSD = &actual
	u = d.reading()
	if u.TokenUsage.CostUSD != actual || u.TokenUsage.CostEstimated {
		t.Fatalf("actual cost usage = %+v", u.TokenUsage)
	}
	d.ActualCostUSD, d.EstimatedCostUSD = nil, 0
	if u := d.reading(); u.TokenUsage == nil || u.TokenUsage.CostKnown {
		t.Fatalf("zero cost should leave cost unknown: %+v", u)
	}
}
