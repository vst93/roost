package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// fixture builds a Claude Code root with the two real file shapes and returns
// the adapter plus the file names it wrote.
func fixture(t *testing.T, history []string, transcripts map[string][]string) (*Adapter, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "transcripts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if history != nil {
		write(t, filepath.Join(root, "history.jsonl"), history)
	}
	for name, lines := range transcripts {
		write(t, filepath.Join(dir, name), lines)
	}
	a, err := Open(root)
	if err != nil {
		t.Fatalf("Open(%s): %v", root, err)
	}
	return a, root
}

func write(t *testing.T, path string, lines []string) {
	t.Helper()
	body := strings.Join(lines, "\n")
	if len(lines) > 0 {
		body += "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func hist(session, display, project string, ms int64) string {
	b, _ := json.Marshal(map[string]any{
		"display":   display,
		"project":   project,
		"sessionId": session,
		"timestamp": ms,
	})
	return string(b)
}

func TestOpenRequiresOneSource(t *testing.T) {
	root := t.TempDir()
	if _, err := Open(root); err == nil {
		t.Fatalf("Open(%s) with neither history nor transcripts should fail", root)
	} else if !strings.Contains(err.Error(), "nothing to read") {
		t.Fatalf("error should say there is nothing to read, got %v", err)
	}
	// A transcripts directory alone is enough: that is a real listing source.
	if err := os.MkdirAll(filepath.Join(root, "transcripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root); err != nil {
		t.Fatalf("Open with transcripts/ only: %v", err)
	}
}

func TestListMergesHistoryAndTranscripts(t *testing.T) {
	a, _ := fixture(t, []string{
		hist("s-1", "你是谁", "/home/tar", 1000),                 // oldest
		hist("s-1", "  you   are\twho?  ", "/home/tar", 5000), // newest, same session
		hist("s-2", "123", "/tmp", 3000),
		hist("", "no session id", "/tmp", 9000), // dropped: cannot be opened
		`{"display":"torn`,                      // torn tail while claude appends
	}, map[string][]string{
		"ses_a.jsonl": {
			`{"type":"user","timestamp":"2026-10-19T17:41:30.938Z","content":"hello there"}`,
			`{"type":"assistant","timestamp":"2026-10-19T17:42:00.000Z","content":[{"type":"text","text":"hi"},{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}`,
			`{"type":"user","timestamp":"2026-10-19T17:43:00.000Z","content":[{"type":"text","text":"thanks"}]}`,
		},
	})

	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 3 {
		t.Fatalf("want 3 sessions (2 history + 1 transcript), got %d: %+v", len(sessions), sessions)
	}

	// Newest first: ses_a (17:43Z) > s-1 (17:30:03Z) > s-2 (17:30:01Z).
	if sessions[0].ID != "ses_a" || sessions[1].ID != "s-1" || sessions[2].ID != "s-2" {
		t.Fatalf("order = %s,%s,%s", sessions[0].ID, sessions[1].ID, sessions[2].ID)
	}
	first := sessions[1]
	if first.Agent != AgentName || first.Source != "history" || first.Cwd != "/home/tar" {
		t.Fatalf("history row = %+v", first)
	}
	if first.MessageCount != 2 {
		t.Fatalf("two prompts in s-1 should count 2 messages, got %d", first.MessageCount)
	}
	if first.Title != "你是谁" {
		t.Fatalf("title should be the first prompt, got %q", first.Title)
	}
	if first.Status != proto.StatusUnknown {
		t.Fatalf("status must stay unanswered rather than guessed, got %q", first.Status)
	}

	tr := sessions[0]
	if tr.Source != "transcript" || tr.MessageCount != 3 || tr.ToolCallCount != 1 {
		t.Fatalf("transcript row = %+v", tr)
	}
	if tr.Title != "hello there" {
		t.Fatalf("transcript title = %q", tr.Title)
	}
	if tr.UpdatedAt == nil || !tr.UpdatedAt.Equal(time.Date(2026, 10, 19, 17, 43, 0, 0, time.UTC)) {
		t.Fatalf("transcript UpdatedAt should be the last event, got %v", tr.UpdatedAt)
	}
}

func TestListLimit(t *testing.T) {
	a, _ := fixture(t, []string{
		hist("s-1", "one", "/p", 1000),
		hist("s-2", "two", "/p", 2000),
		hist("s-3", "three", "/p", 3000),
	}, nil)
	got, err := a.List(context.Background(), agent.ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 || got[0].ID != "s-3" || got[1].ID != "s-2" {
		t.Fatalf("limit=2 should give the two newest, got %+v", got)
	}
}

// TestReadOnly is the D0 check: listing and reading must leave every file's
// content, size and mtime untouched and create nothing.
func TestReadOnly(t *testing.T) {
	a, root := fixture(t, []string{hist("s-1", "hello", "/p", 1787216000515)},
		map[string][]string{"ses_a.jsonl": {`{"type":"user","timestamp":"2026-10-19T17:41:30.938Z","content":"hi"}`}})

	before := snapshot(t, root)
	if _, err := a.List(context.Background(), agent.ListOptions{}); err != nil {
		t.Fatalf("List: %v", err)
	}
	if _, _, err := a.Transcript(context.Background(), "ses_a", agent.Cursor{}, 0); err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	// Give the filesystem a moment to publish any delayed mtime write.
	time.Sleep(10 * time.Millisecond)
	after := snapshot(t, root)

	if len(before) != len(after) {
		t.Fatalf("file set changed: before %v after %v", keys(before), keys(after))
	}
	for name, b := range before {
		if after[name] != b {
			t.Fatalf("%s changed: before %+v after %+v", name, b, after[name])
		}
	}
}

type fileState struct {
	size  int64
	mtime time.Time
}

func snapshot(t *testing.T, root string) map[string]fileState {
	t.Helper()
	out := map[string]fileState{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			out[path+"/"] = fileState{}
			return nil
		}
		out[path] = fileState{size: info.Size(), mtime: info.ModTime()}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	return out
}

func keys(m map[string]fileState) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestTranscriptExpandsBlocksAndCursors(t *testing.T) {
	a, _ := fixture(t, nil, map[string][]string{"ses_a.jsonl": {
		`{"type":"user","timestamp":"2026-10-19T17:41:30Z","content":"first question"}`,
		`{"type":"assistant","timestamp":"2026-10-19T17:42:00Z","content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"answer"},{"type":"tool_use","name":"Bash","input":{"command":"ls -la"}},{"type":"tool_result","content":"total 0"}]}`,
		`{"type":"mystery","content":"ignored"}`,
		`{"type":"summary","content":"a summary line"}`,
	}})

	evs, cur, err := a.Transcript(context.Background(), "ses_a", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(evs) != 6 {
		t.Fatalf("want 6 events (1 user + 4 blocks + 1 summary), got %d: %+v", len(evs), evs)
	}
	if evs[0].Type != proto.EventUserMessage || evs[0].Text != "first question" || evs[0].ID != 1 {
		t.Fatalf("event 0 = %+v", evs[0])
	}
	// The four blocks of line 2 share id 2.
	for i := 1; i <= 4; i++ {
		if evs[i].ID != 2 {
			t.Fatalf("block %d should carry line id 2, got %d", i, evs[i].ID)
		}
	}
	if evs[1].Type != proto.EventThinking || evs[1].Text != "hmm" {
		t.Fatalf("thinking = %+v", evs[1])
	}
	if evs[2].Type != proto.EventAssistantText || evs[2].Text != "answer" {
		t.Fatalf("text = %+v", evs[2])
	}
	if evs[3].Type != proto.EventToolCall || evs[3].ToolName != "Bash" || !strings.Contains(evs[3].Text, "ls -la") {
		t.Fatalf("tool call = %+v", evs[3])
	}
	if evs[4].Type != proto.EventToolResult || evs[4].Text != "total 0" {
		t.Fatalf("tool result = %+v", evs[4])
	}
	if evs[5].Type != proto.EventSessionMeta || evs[5].ID != 4 {
		t.Fatalf("summary = %+v", evs[5])
	}
	if cur.SinceID != 4 {
		t.Fatalf("cursor should be the last line read, got %d", cur.SinceID)
	}

	// Resume from the cursor: nothing new.
	more, cur2, err := a.Transcript(context.Background(), "ses_a", cur, 0)
	if err != nil {
		t.Fatalf("Transcript resume: %v", err)
	}
	if len(more) != 0 || cur2.SinceID != cur.SinceID {
		t.Fatalf("resume should be empty, got %d events, cursor %d", len(more), cur2.SinceID)
	}

	// Incremental from line 1 returns lines 2..4.
	part, _, err := a.Transcript(context.Background(), "ses_a", agent.Cursor{SinceID: 1}, 0)
	if err != nil {
		t.Fatalf("Transcript since 1: %v", err)
	}
	if len(part) != 5 || part[0].ID != 2 {
		t.Fatalf("since=1 should return the 5 later events, got %d: %+v", len(part), part)
	}
}

func TestTranscriptLimitAndTornLines(t *testing.T) {
	a, _ := fixture(t, nil, map[string][]string{"ses_a.jsonl": {
		`{"type":"user","content":"one"}`,
		`{"type":"assistant","content":"two"}`,
		`{"type":"assistant","cont`, // torn
		`{"type":"assistant","content":"four"}`,
	}})

	evs, cur, err := a.Transcript(context.Background(), "ses_a", agent.Cursor{}, 2)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(evs) != 2 || cur.SinceID != 2 {
		t.Fatalf("limit=2 should stop after two events, got %d cursor %d", len(evs), cur.SinceID)
	}
	rest, cur2, err := a.Transcript(context.Background(), "ses_a", cur, 0)
	if err != nil {
		t.Fatalf("Transcript rest: %v", err)
	}
	if len(rest) != 1 || rest[0].Text != "four" || cur2.SinceID != 4 {
		t.Fatalf("torn line must be skipped, not fatal: %+v cursor %d", rest, cur2.SinceID)
	}
}

// M11-C3: the display bound is a rendering choice, not a limit on what roost
// reads, so --expand returns the whole tool body and keeps the cursor identical.
func TestTranscriptExpandKeepsFullToolText(t *testing.T) {
	huge := strings.Repeat("y", maxToolText+500)
	a, _ := fixture(t, nil, map[string][]string{"ses_b.jsonl": {
		`{"type":"assistant","timestamp":"2026-10-19T17:42:00Z","content":[{"type":"tool_use","name":"Bash","input":{"command":"cat big"}},{"type":"tool_result","content":"` + huge + `"}]}`,
	}})

	bounded, cur, err := a.Transcript(context.Background(), "ses_b", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(bounded) != 2 {
		t.Fatalf("got %d events, want 2", len(bounded))
	}
	if n := len([]rune(bounded[1].Text)); n != maxToolText+1 {
		t.Fatalf("bounded tool_result is %d runes, want maxToolText+1 (%d)", n, maxToolText+1)
	}

	full, cur2, err := a.Transcript(context.Background(), "ses_b", agent.Cursor{Expand: true}, 0)
	if err != nil {
		t.Fatalf("Transcript expand: %v", err)
	}
	if len(full) != 2 {
		t.Fatalf("expand returned %d events, want 2", len(full))
	}
	if full[1].Text != huge {
		t.Fatalf("expand tool_result is %d runes, want the whole %d-rune body", len([]rune(full[1].Text)), len(huge))
	}
	// The tool_use body is short, so expand must not change it at all.
	if full[0].Text != bounded[0].Text {
		t.Fatalf("expand changed a short body: %q vs %q", full[0].Text, bounded[0].Text)
	}
	if cur2.SinceID != cur.SinceID {
		t.Fatalf("expand moved the cursor: %d vs %d", cur2.SinceID, cur.SinceID)
	}
}

func TestTranscriptUnknownSessionSaysWhy(t *testing.T) {
	a, _ := fixture(t, []string{hist("s-1", "hi", "/p", 1000)},
		map[string][]string{"ses_a.jsonl": {`{"type":"user","content":"x"}`}})

	_, _, err := a.Transcript(context.Background(), "s-1", agent.Cursor{}, 0)
	if err == nil {
		t.Fatalf("a history-only session has no transcript; the call must say so")
	}
	for _, want := range []string{"no transcript", "history.jsonl records the prompt", "1 transcript file(s)"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q should mention %q", err, want)
		}
	}
}

func TestTranscriptRejectsPathTraversal(t *testing.T) {
	a, _ := fixture(t, nil, map[string][]string{"ses_a.jsonl": {`{"type":"user","content":"x"}`}})
	for _, id := range []string{"../secret", "a/b", "", "ses a"} {
		if _, _, err := a.Transcript(context.Background(), id, agent.Cursor{}, 0); err == nil {
			t.Fatalf("id %q must be rejected", id)
		}
	}
}

func TestUnsupportedSurfaceIsHonest(t *testing.T) {
	a, _ := fixture(t, nil, map[string][]string{"ses_a.jsonl": {`{"type":"user","content":"x"}`}})

	caps := a.Capabilities()
	if caps != agent.CapList|agent.CapRead {
		t.Fatalf("capabilities must be list|read only, got %v", caps)
	}
	if _, err := a.Search(context.Background(), "x", agent.SearchOptions{}); err == nil ||
		!strings.Contains(err.Error(), "not supported") {
		t.Fatalf("search must refuse loudly, got %v", err)
	}
	if _, err := a.Send(context.Background(), agent.SendRequest{Text: "x"}); err == nil ||
		!strings.Contains(err.Error(), "read-only") {
		t.Fatalf("send must refuse loudly, got %v", err)
	}
}

func TestNormalizeStamp(t *testing.T) {
	if got := normalizeStamp(1787216000515); got.Year() != 2026 {
		t.Fatalf("millisecond stamp should land in 2026, got %v", got)
	}
	if got := normalizeStamp(1787216000); got.Year() != 2026 {
		t.Fatalf("second stamp should also land in 2026, got %v", got)
	}
	if got := normalizeStamp(0); !got.IsZero() {
		t.Fatalf("missing stamp must be zero, got %v", got)
	}
}
