package codex

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// transcriptRollout is one turn with every line type this adapter maps, plus a
// few it must skip. Shapes are copied from real rollouts (docs/M5-C1.md §3).
func transcriptRollout(ts time.Time) []string {
	id := "dddddddd-0000-0000-0000-000000000001"
	return []string{
		metaLine(id, "/tmp/roost-probe", "codex_exec", "user", ts),
		userMessage("<environment_context>\n  <cwd>/tmp/roost-probe</cwd>\n</environment_context>", ts),
		developerMessage("You are Codex. Do not render me.", ts),
		`{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"world_state","payload":{"full":true,"state":{}}}`,
		`{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"turn_context","payload":{"cwd":"/tmp/roost-probe"}}`,
		taskStarted(ts),
		userMessage("list the directory", ts),
		`{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"response_item","payload":{"type":"custom_tool_call","id":"ctc_1","status":"completed","call_id":"call_1","name":"exec","input":"const r = await tools.exec_command({cmd:\"ls\"});"}}`,
		eventMsg(`{"type":"item_completed","item":{"type":"CommandExecution","id":"exec-1","command":["/usr/sbin/bash","-lc","ls"],"aggregated_output":"a.txt\nb.txt","exit_code":0,"status":"completed"}}`, ts),
		`{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"response_item","payload":{"type":"custom_tool_call_output","id":"ctco_1","call_id":"call_1","output":[{"type":"input_text","text":"a.txt\nb.txt"}]}}`,
		eventMsg(`{"type":"item_completed","item":{"type":"Extension","id":"call_2","kind":"clock.sleep","durationMs":55000}}`, ts),
		`{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"response_item","payload":{"type":"function_call_output","id":"fco_1","call_id":"call_2","output":"slept"}}`,
		eventMsg(`{"type":"item_completed","item":{"type":"UserMessage","id":"u1","content":[{"type":"text","text":"list the directory"}]}}`, ts),
		eventMsg(`{"type":"item_completed","item":{"type":"AgentMessage","id":"a1","content":[{"type":"Text","text":"here you go"}]}}`, ts),
		assistantMessage("here you go", ts),
		`{"timestamp":"` + ts.Format(time.RFC3339Nano) + `","type":"response_item","payload":{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"gAAA"}}`,
		eventMsg(`{"type":"token_count","info":{"total_token_usage":{"input_tokens":100,"cached_input_tokens":40,"output_tokens":7,"total_tokens":107},"last_token_usage":{"input_tokens":100,"cached_input_tokens":40,"output_tokens":7,"total_tokens":107}}}`, ts),
		eventMsg(`{"type":"token_count","info":null,"rate_limits":{"limit_id":"codex"}}`, ts),
		eventMsg(`{"type":"thread_settings_applied","thread_id":"x","thread_settings":{}}`, ts),
		taskComplete(ts),
	}
}

func TestTranscriptMapping(t *testing.T) {
	a, root := newTestAdapter(t)
	now := time.Now()
	id := "dddddddd-0000-0000-0000-000000000001"
	writeRollout(t, root, now, id, transcriptRollout(now))

	events, next, err := a.Transcript(context.Background(), id, agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	var types []string
	for _, ev := range events {
		types = append(types, string(ev.Type))
	}
	want := []string{
		"status",         // task_started
		"user_message",   // "list the directory"
		"tool_call",      // custom_tool_call exec
		"tool_result",    // item_completed CommandExecution
		"tool_result",    // item_completed Extension
		"assistant_text", // role=assistant
		"meta",           // token_count with info
		"status",         // task_complete
	}
	if strings.Join(types, ",") != strings.Join(want, ",") {
		t.Fatalf("event types = %v, want %v", types, want)
	}

	// developer + environment_context + reasoning + duplicate outputs are gone.
	for _, ev := range events {
		if strings.Contains(ev.Text, "Do not render me") {
			t.Fatalf("developer message leaked into the transcript: %+v", ev)
		}
		if strings.Contains(ev.Text, "<environment_context>") {
			t.Fatalf("environment_context leaked into the transcript: %+v", ev)
		}
	}

	if events[1].Text != "list the directory" || events[1].Role != "user" {
		t.Errorf("user event = %+v", events[1])
	}
	if events[2].ToolName != "exec" || !strings.Contains(events[2].Text, "tools.exec_command") {
		t.Errorf("tool_call = %+v", events[2])
	}
	if events[3].ToolName != "command_execution" || !strings.Contains(events[3].Text, "a.txt") || !strings.Contains(events[3].Text, "exit 0") {
		t.Errorf("command result = %+v", events[3])
	}
	if events[4].ToolName != "extension" || !strings.Contains(events[4].Text, "clock.sleep") {
		t.Errorf("extension result = %+v", events[4])
	}
	if events[5].Text != "here you go" || events[5].Role != "assistant" {
		t.Errorf("assistant event = %+v", events[5])
	}
	if !strings.Contains(events[6].Text, "last input=100") {
		t.Errorf("meta event = %+v", events[6])
	}
	// Cursor is the line ordinal of the last consumed line.
	if next.SinceID == 0 {
		t.Fatalf("next cursor = 0, want the last line ordinal")
	}
}

func TestTranscriptCursorAndLimit(t *testing.T) {
	a, root := newTestAdapter(t)
	now := time.Now()
	id := "dddddddd-0000-0000-0000-000000000002"
	writeRollout(t, root, now, id, transcriptRollout(now))

	first, next, err := a.Transcript(context.Background(), id, agent.Cursor{}, 3)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(first) != 3 {
		t.Fatalf("limit: got %d events, want 3", len(first))
	}
	rest, next2, err := a.Transcript(context.Background(), id, next, 0)
	if err != nil {
		t.Fatalf("Transcript (resume): %v", err)
	}
	if len(rest) == 0 {
		t.Fatalf("resume returned no events")
	}
	if next2.SinceID <= next.SinceID {
		t.Fatalf("cursor did not advance: %d -> %d", next.SinceID, next2.SinceID)
	}
	for _, ev := range rest {
		if ev.ID <= next.SinceID {
			t.Fatalf("resume replayed event id %d (cursor %d)", ev.ID, next.SinceID)
		}
	}
	if first[len(first)-1].ID >= rest[0].ID {
		t.Fatalf("pages overlap: %d then %d", first[len(first)-1].ID, rest[0].ID)
	}
}

func TestTranscriptUnknownSession(t *testing.T) {
	a, _ := newTestAdapter(t)
	_, _, err := a.Transcript(context.Background(), "ffffffff-0000-0000-0000-000000000000", agent.Cursor{}, 0)
	if err == nil {
		t.Fatal("Transcript of a missing rollout succeeded")
	}
	var noSess *agent.NoSession
	if !errors.As(err, &noSess) {
		t.Fatalf("err = %T %v, want *agent.NoSession (the hub maps the type to 404)", err, err)
	}
	if want := `codex: unknown session "ffffffff-0000-0000-0000-000000000000"`; err.Error() != want {
		t.Fatalf("message = %q, want %q", err.Error(), want)
	}
	if _, _, err := a.Transcript(context.Background(), "../etc/passwd", agent.Cursor{}, 0); err == nil {
		t.Fatalf("path traversal in an id must be refused")
	}
}

// M11-C3: --expand is the same read with the display bound off. The cursor
// must not move differently, otherwise a client could not resume after asking
// for more text than it normally sees.
func TestTranscriptExpandKeepsFullToolText(t *testing.T) {
	a, root := newTestAdapter(t)
	now := time.Now()
	id := "dddddddd-0000-0000-0000-000000000004"
	huge := strings.Repeat("x", maxToolText+500)
	writeRollout(t, root, now, id, []string{
		metaLine(id, "/tmp", "codex_exec", "user", now),
		eventMsg(`{"type":"item_completed","item":{"type":"CommandExecution","id":"exec-1","command":["bash","-lc","cat big"],"aggregated_output":"`+huge+`","exit_code":0}}`, now),
	})

	bounded, cur, err := a.Transcript(context.Background(), id, agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(bounded) != 1 {
		t.Fatalf("got %d events, want 1", len(bounded))
	}
	if n := len([]rune(bounded[0].Text)); n != maxToolText+1 {
		t.Fatalf("bounded text is %d runes, want maxToolText+1 (%d) with the … mark", n, maxToolText+1)
	}

	full, cur2, err := a.Transcript(context.Background(), id, agent.Cursor{Expand: true}, 0)
	if err != nil {
		t.Fatalf("Transcript expand: %v", err)
	}
	if len(full) != 1 {
		t.Fatalf("expand returned %d events, want 1", len(full))
	}
	if !strings.Contains(full[0].Text, huge) {
		t.Fatalf("expand text lost the body: %d runes, want it to contain all %d", len([]rune(full[0].Text)), len(huge))
	}
	if strings.HasSuffix(full[0].Text, "…") {
		t.Fatal("expand text still ends with the truncation mark")
	}
	if cur2.SinceID != cur.SinceID {
		t.Fatalf("expand moved the cursor: %d vs %d", cur2.SinceID, cur.SinceID)
	}
}

func TestTranscriptToolTextTruncated(t *testing.T) {
	a, root := newTestAdapter(t)
	now := time.Now()
	id := "dddddddd-0000-0000-0000-000000000003"
	huge := strings.Repeat("x", maxToolText+500)
	writeRollout(t, root, now, id, []string{
		metaLine(id, "/tmp", "codex_exec", "user", now),
		eventMsg(`{"type":"item_completed","item":{"type":"CommandExecution","id":"exec-1","command":["bash","-lc","cat big"],"aggregated_output":"`+huge+`","exit_code":0}}`, now),
	})
	events, _, err := a.Transcript(context.Background(), id, agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	if n := len([]rune(events[0].Text)); n > maxToolText+200 {
		t.Fatalf("tool result text is %d runes, want it truncated near %d", n, maxToolText)
	}
	if events[0].Type != proto.EventToolResult {
		t.Fatalf("type = %q", events[0].Type)
	}
}
