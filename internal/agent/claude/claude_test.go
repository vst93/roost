package claude

import (
	"context"
	"encoding/json"
	"errors"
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
	// M92-S9: the *type* is the wire contract — the hub answers 404 not_found
	// for it instead of 502 upstream_error. A sentence alone cannot carry that.
	var noBody *agent.NoBody
	if !errors.As(err, &noBody) {
		t.Fatalf("error %q is %T, want *agent.NoBody", err, err)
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
	// M60-B9: expand joined the set — Claude Code's transcript cuts a tool body
	// at 4000 runes, so its read can be asked for the whole one. M131-R25:
	// search joined it too, as a scan of the same read-only files. Still no send.
	if caps != agent.CapList|agent.CapRead|agent.CapExpand|agent.CapSearch {
		t.Fatalf("capabilities must be list|read|expand|search, got %v", caps)
	}
	if caps&(agent.CapSend|agent.CapNew|agent.CapResume) != 0 {
		t.Fatalf("claude claims a write capability it has no channel for: %v", caps)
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

// projectTurn renders one line of a projects/<slug>/<uuid>.jsonl file, which is
// how Claude Code 2.x nests a turn: the role and content live under "message",
// the working directory rides on every record, and a sub-agent turn is marked
// isSidechain.
func projectTurn(t *testing.T, typ, role string, content any, cwd string, sidechain bool) string {
	t.Helper()
	rec := map[string]any{
		"type":      typ,
		"timestamp": "2026-11-15T10:00:00Z",
		"isSidechain": sidechain,
		"message":     map[string]any{"role": role, "content": content},
	}
	if cwd != "" {
		rec["cwd"] = cwd
	}
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

// projectsFixture writes projects/<slug>/<id>.jsonl under a fresh root.
func projectsFixture(t *testing.T, slug, id string, lines []string) (*Adapter, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "projects", slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	write(t, filepath.Join(dir, id+".jsonl"), lines)
	a, err := Open(root)
	if err != nil {
		t.Fatalf("Open(%s): %v", root, err)
	}
	return a, root
}

func TestProjectsOnlyRootIsReadable(t *testing.T) {
	// projects/ alone is a real listing source: no history.jsonl, no transcripts/.
	a, root := projectsFixture(t, "-home-tar-workspace-roost", "6f1c-uuid", []string{
		projectTurn(t, "user", "user", "where does this session live?", "/home/tar/workspace/roost", false),
	})
	if a.history != filepath.Join(root, "history.jsonl") || a.projects != filepath.Join(root, "projects") {
		t.Fatalf("paths = %q / %q", a.history, a.projects)
	}

	got, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("want 1 session from projects/, got %d: %+v", len(got), got)
	}
	s := got[0]
	if s.ID != "6f1c-uuid" || s.Source != "projects" {
		t.Fatalf("row = %+v", s)
	}
	if s.Title != "where does this session live?" {
		t.Fatalf("title should come from the first user turn, got %q", s.Title)
	}
	if s.Cwd != "/home/tar/workspace/roost" {
		t.Fatalf("cwd should come from the record's own cwd field, got %q", s.Cwd)
	}
	if s.MessageCount != 1 || s.Status != proto.StatusUnknown {
		t.Fatalf("row = %+v", s)
	}
}

func TestProjectsTranscriptReadsNestedMessage(t *testing.T) {
	a, _ := projectsFixture(t, "-home-tar", "abc", []string{
		projectTurn(t, "user", "user", "run the tests", "/home/tar", false),
		projectTurn(t, "assistant", "assistant", []any{
			map[string]any{"type": "text", "text": "running them"},
			map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": "go test ./..."}},
		}, "/home/tar", false),
		projectTurn(t, "assistant", "assistant", "sub-agent chatter", "/home/tar", true),
	})

	evs, cur, err := a.Transcript(context.Background(), "abc", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(evs) != 3 {
		t.Fatalf("want 3 events (user + text + tool call, sidechain dropped), got %d: %+v", len(evs), evs)
	}
	if evs[0].Type != proto.EventUserMessage || evs[0].Text != "run the tests" || evs[0].Role != "user" {
		t.Fatalf("user event = %+v", evs[0])
	}
	if evs[1].Type != proto.EventAssistantText || evs[1].Text != "running them" || evs[1].ID != 2 {
		t.Fatalf("assistant text = %+v", evs[1])
	}
	if evs[2].Type != proto.EventToolCall || evs[2].ToolName != "Bash" || !strings.Contains(evs[2].Text, "go test") {
		t.Fatalf("tool call = %+v", evs[2])
	}
	for _, e := range evs {
		if strings.Contains(e.Text, "sub-agent chatter") {
			t.Fatalf("an isSidechain turn must not be shown as the conversation: %+v", e)
		}
	}
	// The cursor is the last line that produced an event: a skipped sidechain
	// line (and any unknown record) does not move it, so a resume re-reads the
	// line and skips it again rather than claiming to be past it.
	if cur.SinceID != 2 {
		t.Fatalf("cursor should be the last line with an event, got %d", cur.SinceID)
	}

	// The counts the sidebar shows agree with the conversation, sidechain aside.
	got, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil || len(got) != 1 {
		t.Fatalf("List: %v %+v", err, got)
	}
	if got[0].MessageCount != 2 || got[0].ToolCallCount != 1 {
		t.Fatalf("counts = %+v, want 2 messages and 1 tool call (sidechain excluded)", got[0])
	}
}

func TestProjectsAndHistoryJoinOneRow(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "projects", "-home-tar"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "history.jsonl"), []string{
		hist("same-uuid", "  what   changed?  ", "/home/tar", 1000),
	})
	write(t, filepath.Join(root, "projects", "-home-tar", "same-uuid.jsonl"), []string{
		projectTurn(t, "user", "user", "what changed?", "/home/tar", false),
		projectTurn(t, "assistant", "assistant", "two files", "/home/tar", false),
	})
	a, err := Open(root)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	got, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("the same uuid from history and projects/ is one row, got %d: %+v", len(got), got)
	}
	if got[0].Source != "history+projects" {
		t.Fatalf("source = %q, want history+projects", got[0].Source)
	}
	if got[0].MessageCount != 2 || got[0].ToolCallCount != 0 {
		t.Fatalf("counts should come from the file, got %+v", got[0])
	}
	if got[0].Cwd != "/home/tar" || got[0].Title != "what changed?" {
		t.Fatalf("row = %+v", got[0])
	}

	// And the history-listed session is readable by id, which was the gap.
	evs, _, err := a.Transcript(context.Background(), "same-uuid", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript of a history row with a projects file: %v", err)
	}
	if len(evs) != 2 {
		t.Fatalf("want 2 events, got %d: %+v", len(evs), evs)
	}
}

func TestProjectsDuplicateIdReadsOneRow(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "transcripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "projects", "-home-tar"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := []string{`{"type":"user","timestamp":"2026-11-15T09:00:00Z","content":"old layout"}`}
	write(t, filepath.Join(root, "transcripts", "dup.jsonl"), old)
	write(t, filepath.Join(root, "projects", "-home-tar", "dup.jsonl"), []string{
		projectTurn(t, "user", "user", "new layout", "/home/tar", false),
	})
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(root, "transcripts", "dup.jsonl"), past, past); err != nil {
		t.Fatal(err)
	}
	a, err := Open(root)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	got, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("one file name is one session even when both layouts have it, got %d: %+v", len(got), got)
	}
	if got[0].Source != "projects" || got[0].Title != "new layout" {
		t.Fatalf("the newest file should win: %+v", got[0])
	}
}

func TestProjectsRejectsPathTraversal(t *testing.T) {
	a, _ := projectsFixture(t, "-home-tar", "ok-id", []string{
		projectTurn(t, "user", "user", "hi", "/home/tar", false),
	})
	for _, id := range []string{"", "..", "../../etc/passwd", "a/b", "-"} {
		if _, _, err := a.Transcript(context.Background(), id, agent.Cursor{}, 0); err == nil {
			t.Fatalf("Transcript(%q) should be refused", id)
		}
	}
	// A hyphen is a legal file-name character and must still resolve.
	if _, _, err := a.Transcript(context.Background(), "ok-id", agent.Cursor{}, 0); err != nil {
		t.Fatalf("Transcript(ok-id): %v", err)
	}
}

func TestNoTranscriptNamesBothLayouts(t *testing.T) {
	a, _ := projectsFixture(t, "-home-tar", "present", []string{
		projectTurn(t, "user", "user", "hi", "/home/tar", false),
	})
	_, _, err := a.Transcript(context.Background(), "absent", agent.Cursor{}, 0)
	if err == nil {
		t.Fatal("an id with no file must be refused")
	}
	if !strings.Contains(err.Error(), "projects") {
		t.Fatalf("the error should name the projects/ tree too, got %v", err)
	}
}

func TestProjectsSummaryLineBecomesTheMetaRow(t *testing.T) {
	a, _ := projectsFixture(t, "-home-tar", "sum", []string{
		`{"type":"summary","summary":"Fix the flaky hub test","leafUuid":"x"}`,
		projectTurn(t, "user", "user", "fix it", "/home/tar", false),
	})
	evs, _, err := a.Transcript(context.Background(), "sum", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(evs) != 2 {
		t.Fatalf("want 2 events, got %d: %+v", len(evs), evs)
	}
	if evs[0].Type != proto.EventSessionMeta || evs[0].Text != "Fix the flaky hub test" {
		t.Fatalf("the summary line should carry its own text, got %+v", evs[0])
	}
}
