package history

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkPiHistoryAppend(b *testing.B) {
	path := filepath.Join(b.TempDir(), "session.jsonl")
	f, err := os.Create(path)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	add := func(i int, text string) {
		if _, err := fmt.Fprintf(f, `{"type":"message","id":"m%d","parentId":"m%d","message":{"role":"user","content":"%s"}}`+"\n", i, i-1, text); err != nil {
			b.Fatal(err)
		}
	}
	body := strings.Repeat("history ", 128)
	for i := range 4000 {
		add(i, body)
	}
	a := New(Config{Kind: Pi})
	read := func() {
		if _, err := a.TranscriptPage(b.Context(), path, "", 200); err != nil {
			b.Fatal(err)
		}
	}
	read()
	i := 4000
	for b.Loop() {
		add(i, "new turn")
		read()
		i++
	}
}

func TestCodexRolloutMapsToEvents(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "2026", "01", "02", "rollout-abc.jsonl")
	write(t, path, `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"why?"}]},"timestamp":"2026-01-02T10:00:00Z"}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"because"}]},"timestamp":"2026-01-02T10:00:01Z"}
{"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"{\"command\":\"ls\"}"},"timestamp":"2026-01-02T10:00:02Z"}
{"type":"response_item","payload":{"type":"reasoning","summary":[{"type":"summary_text","text":"look first"}]},"timestamp":"2026-01-02T10:00:03Z"}
{"type":"something_else","payload":{}}
`)
	a := New(Config{Kind: Codex, Root: dir, SourceID: "cx"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 {
		t.Fatalf("sessions = %d", len(ss))
	}
	if ss[0].Writable {
		t.Error("a history source must not claim it can take a reply")
	}
	if ss[0].Source != "cx" {
		t.Errorf("source = %q", ss[0].Source)
	}

	evs, err := a.Transcript(context.Background(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	var user, assistant, tool, thinking int
	for _, e := range evs {
		switch {
		case e.Role == core.RoleUser:
			user++
		case e.Kind == core.EventTool:
			tool++
		case e.Kind == core.EventThinking:
			thinking++
		case e.Role == core.RoleAssistant:
			assistant++
		}
	}
	if user != 1 || assistant != 1 || tool != 1 || thinking != 1 {
		t.Errorf("user=%d assistant=%d tool=%d thinking=%d", user, assistant, tool, thinking)
	}
}

func TestClaudeTranscriptKeepsBlocks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "proj", "ses_1.jsonl")
	write(t, path, `{"type":"user","message":{"role":"user","content":"fix it"},"timestamp":"2026-01-02T10:00:00Z"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"looking"},{"type":"tool_use","name":"Read","input":{"file_path":"a.go"}},{"type":"thinking","thinking":"hmm"}]},"timestamp":"2026-01-02T10:00:01Z"}
`)
	a := New(Config{Kind: Claude, Root: dir, SourceID: "cl"})
	evs, err := a.Transcript(context.Background(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	var text, tool, thinking int
	for _, e := range evs {
		switch e.Kind {
		case core.EventMessage:
			text++
		case core.EventTool:
			tool++
		case core.EventThinking:
			thinking++
		}
	}
	if text != 2 || tool != 1 || thinking != 1 {
		t.Errorf("text=%d tool=%d thinking=%d", text, tool, thinking)
	}
}

func TestPiTranscriptUsesActiveBranch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	write(t, path, `{"type":"session","version":3}
{"type":"message","id":"u1","parentId":null,"timestamp":"2026-01-02T10:00:00Z","message":{"role":"user","content":"first"}}
{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-01-02T10:00:01Z","message":{"role":"assistant","content":"first reply"}}
{"type":"message","id":"u2-old","parentId":"u1","timestamp":"2026-01-02T10:00:02Z","message":{"role":"user","content":"old branch"}}
{"type":"message","id":"a2-old","parentId":"u2-old","timestamp":"2026-01-02T10:00:03Z","message":{"role":"assistant","content":"old answer"}}
{"type":"message","id":"u2","parentId":"a1","timestamp":"2026-01-02T10:00:04Z","message":{"role":"user","content":"current branch"}}
{"type":"message","id":"a2","parentId":"u2","timestamp":"2026-01-02T10:00:05Z","message":{"role":"assistant","content":"current answer"}}
`)
	events, err := piTranscriptContext(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 4 {
		t.Fatalf("events = %d, want active branch only: %+v", len(events), events)
	}
	want := []struct {
		role core.Role
		text string
	}{{core.RoleUser, "first"}, {core.RoleAssistant, "first reply"}, {core.RoleUser, "current branch"}, {core.RoleAssistant, "current answer"}}
	for i, got := range events {
		if got.Role != want[i].role || got.Text != want[i].text {
			t.Fatalf("event %d = role %q text %q, want role %q text %q", i, got.Role, got.Text, want[i].role, want[i].text)
		}
	}
}

func TestPiAppendMatchesColdRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	a := New(Config{Kind: Pi})
	data := `{"type":"message","id":"u","message":{"role":"user","content":"first"}}` + "\n\n"
	for _, row := range []string{
		`{"type":"message","id":"a","parentId":"u","message":{"role":"assistant","content":[{"type":"toolCall","id":"c","name":"read"}]}}`,
		`{"type":"message","id":"r","parentId":"a","message":{"role":"toolResult","toolCallId":"c","content":"output"}}`,
		`{"type":"message","id":"u2","parentId":"r","message":{"role":"user","content":"next"}}`,
		`{"type":"message","id":"b","parentId":"u","message":{"role":"assistant","content":"other branch"}}`,
		`{"type":"message","id":"d","parentId":"u2","message":{"role":"assistant","content":"back"}}`,
	} {
		data += row + "\n"
		write(t, path, data)
		got, err := a.Transcript(t.Context(), path, 0)
		if err != nil {
			t.Fatal(err)
		}
		want, err := piTranscript(path)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("after %s: incremental=%+v cold=%+v err=%v", row, got, want, err)
		}
	}
}

func TestPiTranscriptKeepsToolsAndIgnoresTailRecords(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	write(t, path, `{"type":"session","version":3}
{"type":"message","id":"u1","parentId":null,"timestamp":"2026-01-02T10:00:00Z","message":{"role":"user","content":"run it"}}
{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-01-02T10:00:01Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"call-1","name":"shell","arguments":{"command":"pwd"}}]}}
{"type":"message","id":"r1","parentId":"a1","timestamp":"2026-01-02T10:00:02Z","message":{"role":"toolResult","toolCallId":"call-1","toolName":"shell","content":[{"type":"text","text":"/tmp"}],"isError":false}}
{"type":"message","id":"a2","parentId":"r1","timestamp":"2026-01-02T10:00:03Z","message":{"role":"assistant","model":"pi-recorded-model","provider":"openai-codex","usage":{"input":300,"output":40},"content":[{"type":"text","text":"done"}]}}
{"type":"custom","id":"c1","parentId":"a2","timestamp":"2026-01-02T10:00:04Z","customType":"extension"}
{"type":"usage","id":"v1","parentId":"c1","timestamp":"2026-01-02T10:00:05Z","kind":"cache_warm"}
`)
	events, err := piTranscriptContext(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 {
		t.Fatalf("events = %d, want user, joined tool, assistant: %+v", len(events), events)
	}
	if events[0].Role != core.RoleUser || events[0].Text != "run it" {
		t.Fatalf("user event = %+v", events[0])
	}
	if events[1].Kind != core.EventTool || events[1].Role != core.RoleTool || events[1].Tool != "shell" || events[1].Output != "/tmp" || events[1].ToolStatus != "completed" {
		t.Fatalf("tool event = %+v", events[1])
	}
	if events[2].Role != core.RoleAssistant || events[2].Text != "done" || events[2].Model != "pi-recorded-model" || events[2].Provider != "openai-codex" || events[2].Tokens == nil || *events[2].Tokens != (core.Tokens{In: 300, Out: 40}) {
		t.Fatalf("assistant event = %+v", events[2])
	}
}

func TestToolResultsDoNotCrossUserBoundary(t *testing.T) {
	call := historyTool("shell", "{}")
	call.ID, call.ToolCallID = "call", "shared"
	user := core.Event{ID: "user", Kind: core.EventMessage, Role: core.RoleUser, Text: "next"}
	late := historyResult("late", "shared", "late result", time.Time{}, false)
	events := adapter.FoldToolResults([]core.Event{call, user, late})
	if len(events) != 3 || events[0].Output != "" || events[2].Text != "late result" {
		t.Fatalf("events = %+v", events)
	}
}

func TestCapsAreReadOnly(t *testing.T) {
	a := New(Config{Kind: Codex, Root: t.TempDir()})
	caps := a.Caps()
	if caps.Has(core.CapSend) || caps.Has(core.CapApprove) || caps.Has(core.CapInterrupt) {
		t.Errorf("a history source promised a write: %v", caps.Names())
	}
	if !caps.Has(core.CapRead) {
		t.Error("a history source must be readable")
	}
}

func TestMissingRootSaysSo(t *testing.T) {
	a := New(Config{Kind: Codex, Root: filepath.Join(t.TempDir(), "absent")})
	_, err := a.List(context.Background())
	var u *adapter.Unavailable
	if !asUnavailable(err, &u) {
		t.Fatalf("err = %v, want Unavailable", err)
	}
}

func TestUnknownSessionIsNoSession(t *testing.T) {
	a := New(Config{Kind: Codex, Root: t.TempDir()})
	_, err := a.Transcript(context.Background(), filepath.Join(t.TempDir(), "nope.jsonl"), 0)
	if !adapter.IsNoSession(err) {
		t.Fatalf("err = %v, want NoSession", err)
	}
}

func asUnavailable(err error, target **adapter.Unavailable) bool {
	for err != nil {
		if u, ok := err.(*adapter.Unavailable); ok {
			*target = u
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// TestPiSessionFileIsReadAsAConversation is the shape herdr reports for a pi
// pane: an event-sourced JSONL where only `type:message` rows carry the
// conversation.
func TestHistoryTranscriptPageLoadsOlderPiMessagesAndInvalidatesOnAppend(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	var lines []string
	for i := 0; i < 530; i++ {
		lines = append(lines, fmt.Sprintf(`{"type":"message","id":"m%d","timestamp":"2026-01-02T10:00:00Z","message":{"role":"user","content":"message %d"}}`, i, i))
	}
	write(t, path, strings.Join(lines, "\n")+"\n")
	a := New(Config{Kind: Pi, Root: dir, SourceID: "pi"})
	first, err := a.TranscriptPage(context.Background(), path, "", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Events) != 200 || !first.HasMore || first.Cursor != "l331" {
		t.Fatalf("first page = len %d more %v cursor %q", len(first.Events), first.HasMore, first.Cursor)
	}
	second, err := a.TranscriptPage(context.Background(), path, first.Cursor, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Events) != 200 || !second.HasMore || second.Cursor != "l131" {
		t.Fatalf("second page = len %d more %v cursor %q", len(second.Events), second.HasMore, second.Cursor)
	}
	if second.Events[0].Text != "message 130" || second.Events[len(second.Events)-1].Text != "message 329" {
		t.Fatalf("second page range = %q .. %q", second.Events[0].Text, second.Events[len(second.Events)-1].Text)
	}
	withAppend := lines[:]
	withAppend = append(withAppend, `{"type":"message","id":"new","timestamp":"2026-01-02T10:00:01Z","message":{"role":"assistant","content":"new reply"}}`)
	write(t, path, strings.Join(withAppend, "\n")+"\n")
	latest, err := a.TranscriptPage(context.Background(), path, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(latest.Events) != 1 || latest.Events[0].ID != "l531" || latest.Events[0].Text != "new reply" {
		t.Fatalf("after append = %+v", latest.Events)
	}
}

func TestHistoryAppendMatchesColdRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex.jsonl")
	first := `{"type":"response_item","payload":{"type":"message","role":"user","content":"first"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"c","name":"shell","arguments":"{}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c","output":"one"}}
`
	second := `{"type":"response_item","payload":{"type":"function_call_output","call_id":"c","output":"two"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"next"}}
`
	a := New(Config{Kind: Codex})
	write(t, path, first)
	read := func(a *Adapter) []core.Event {
		t.Helper()
		events, err := a.Transcript(t.Context(), path, 0)
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
	before := read(a)
	write(t, path, first+second)
	got := read(a)
	if len(got) != 3 || got[1].Output != "one\ntwo" || before[1].Output != "one" {
		t.Fatalf("got %+v after append, old snapshot %+v", got, before)
	}
	partial := `{"type":"response_item","payload":{"type":"message","role":"assistant","content":"done"}}`
	for _, data := range []string{first + second + partial[:len(partial)-3], first + second + partial + "\n",
		strings.Replace(first, "first", "edited", 1) + second + partial + "\n\n"} {
		write(t, path, data)
		if want := read(New(Config{Kind: Codex})); !reflect.DeepEqual(read(a), want) {
			t.Fatalf("cached read differs from cold read for %q", data)
		}
	}
}

func TestPiSessionFileIsReadAsAConversation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	write(t, path, `{"type":"session","id":"abc","timestamp":"2026-01-02T10:00:00Z"}
{"type":"message","id":"m1","timestamp":"2026-01-02T10:00:01Z","message":{"role":"system","content":""}}
{"type":"message","id":"m2","timestamp":"2026-01-02T10:00:02Z","message":{"role":"user","content":[{"type":"text","text":"why is it slow?"}]}}
{"type":"message","id":"m3","timestamp":"2026-01-02T10:00:03Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":"look at the cache"},{"type":"text","text":"Found it."},{"type":"toolCall","id":"c1","name":"read","arguments":{"path":"a.go"}}]}}
{"type":"model_change","timestamp":"2026-01-02T10:00:04Z"}
`)
	evs, err := piTranscript(path)
	if err != nil {
		t.Fatal(err)
	}
	var user, assistant, thinking, tool int
	for _, e := range evs {
		switch {
		case e.Kind == core.EventThinking:
			thinking++
		case e.Kind == core.EventTool:
			tool++
		case e.Role == core.RoleUser:
			user++
		case e.Role == core.RoleAssistant:
			assistant++
		}
	}
	if user != 1 || assistant != 1 || thinking != 1 || tool != 1 {
		t.Errorf("user=%d assistant=%d thinking=%d tool=%d, want 1 each", user, assistant, thinking, tool)
	}
}

// TestAgentSessionPicksTheReaderFromTheSource keeps an unknown runtime from
// being guessed at.
func TestAgentSessionPicksTheReaderFromTheSource(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	write(t, path, `{"type":"message","timestamp":"2026-01-02T10:00:01Z","message":{"role":"user","content":"hi"}}`)
	if evs, err := AgentSession(path, "herdr:pi"); err != nil || len(evs) == 0 {
		t.Errorf("pi: %v (%d events)", err, len(evs))
	}
	if _, err := AgentSession(path, "herdr:unknown"); err == nil {
		t.Error("an unknown runtime was read as if it were known")
	}
}

// A tool row names what the call was pointed at. Before this, every bash call
// in a pi, Codex or Claude transcript showed its raw JSON arguments.
func TestToolRowsNameWhatTheCallTouched(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tool  string
		input string
		want  string
	}{
		{"read", "read", `{"path":"internal/app/view.go","limit":40}`, "internal/app/view.go"},
		{"shell command", "bash", `{"command":"rg -n 'func main' .","timeout":10}`, "rg -n 'func main' ."},
		{"cd is skipped", "bash", `{"command":"cd /tmp && go test ./..."}`, "go test ./..."},
		{"search", "grep", `{"pattern":"TODO"}`, "TODO"},
		{"no arguments", "bash", `{}`, "{}"},
		{"not json", "bash", `just text`, "just text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := historyTool(tc.tool, tc.input).Title; got != tc.want {
				t.Errorf("title = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHistoryPageReportsWholeSessionTokenUsage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	write(t, path, `{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-5","content":"one","usage":{"input_tokens":100,"cache_read_input_tokens":400,"cache_creation_input_tokens":50,"output_tokens":20,"output_tokens_details":{"thinking_tokens":5}}}}
{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-5","content":"two","usage":{"input_tokens":50,"cache_read_input_tokens":100,"output_tokens":10}}}
`)
	a := New(Config{Kind: Claude, Root: dir})
	page, err := a.TranscriptPage(context.Background(), path, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	// The returned page is only the latest response; the usage covers both.
	if len(page.Events) != 1 {
		t.Fatalf("page events = %d", len(page.Events))
	}
	want := core.TokenUsage{Input: 150, Output: 30, CacheRead: 500, CacheWrite: 50, Reasoning: 5}
	if page.TokenUsage == nil || *page.TokenUsage != want || page.TokenUsage.Total() != 730 {
		t.Fatalf("page usage = %+v, want %+v", page.TokenUsage, want)
	}
}
