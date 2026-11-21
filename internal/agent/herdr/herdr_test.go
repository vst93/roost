package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// newTestAdapter points the adapter at testdata/fake-herdr.sh. Nothing here
// touches a real herdr: the fake answers `agent list` / `agent read` from files
// and refuses every other subcommand.
//
// $HERDR_SOCKET_PATH is pinned to a path that does not exist, so these tests
// exercise the CLI channel deterministically even on a machine whose herdr
// server is running (the socket tests live in socket_test.go).
func newTestAdapter(t *testing.T) *Adapter {
	t.Helper()
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(t.TempDir(), "no-such-herdr.sock"))
	bin, err := filepath.Abs("testdata/fake-herdr.sh")
	if err != nil {
		t.Fatalf("abs fake-herdr: %v", err)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatalf("chmod fake-herdr: %v", err)
	}
	return &Adapter{BinPath: bin}
}

// writeFile drops content into a temp file and returns its path.
func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// agentJSON builds one result.agents element. The field set mirrors what herdr
// 0.9.5 emits (docs/M6-H1.md §2).
func agentJSON(agent, status, pane, cwd, title, source, kind, value string, seq int) string {
	return fmt.Sprintf(`{"agent":%q,"agent_session":{"agent":%q,"kind":%q,"source":%q,"value":%q},`+
		`"agent_status":%q,"completion_seq":%d,"cwd":%q,"focused":false,"foreground_cwd":%q,`+
		`"pane_id":%q,"revision":5,"screen_detection_skipped":true,"state_change_seq":%d,`+
		`"tab_id":"w3B:t1","terminal_id":"term_66026e0a670983","terminal_title":%q,`+
		`"terminal_title_stripped":%q,"workspace_id":"w3B"}`,
		agent, agent, kind, source, value, status, seq, cwd, cwd, pane, seq, title, title)
}

func listJSON(entries ...string) string {
	return `{"id":"cli:agent:list","result":{"agents":[` + strings.Join(entries, ",") + `],"type":"agent_list"}}`
}

// pointList makes the fake `agent list` print list.
func pointList(t *testing.T, list string) {
	t.Helper()
	t.Setenv("FAKE_HERDR_LIST", writeFile(t, "list.json", list))
	t.Setenv("FAKE_HERDR_LIST_MODE", "file")
}

// realPiEntry is the pane this machine actually has (verbatim from
// `herdr agent list`, docs/M6-H1.md §2), so the mapping is tested against real
// data rather than against an invented shape.
const realPiEntry = `{"agent":"pi","agent_session":{"agent":"pi","kind":"path","source":"herdr:pi",` +
	`"value":"/home/tar/.pi/agent/sessions/--home-tar-workspace-qy-oa-backend--/2026-11-13T11-51-55-435Z_01a1d4c0-012a-732c-a972-0ebdfd01204d.jsonl"},` +
	`"agent_status":"done","completion_seq":74,"cwd":"/home/tar/workspace/qy-oa-backend","focused":true,` +
	`"foreground_cwd":"/home/tar/workspace/qy-oa-backend","pane_id":"w3B:p1","revision":5,` +
	`"screen_detection_skipped":true,"state_change_seq":74,"tab_id":"w3B:t1",` +
	`"terminal_id":"term_66026e0a670983","terminal_title":"π - qy-oa-backend",` +
	`"terminal_title_stripped":"π - qy-oa-backend","workspace_id":"w3B"}`

// --- ① list parsing ------------------------------------------------------

func TestListParsing(t *testing.T) {
	a := newTestAdapter(t)
	pointList(t, `{"id":"cli:agent:list","result":{"agents":[`+realPiEntry+`],"type":"agent_list"}}`)

	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("want 1 session, got %d", len(sessions))
	}
	got := sessions[0]
	want := proto.Session{
		ID:           "w3B:p1",
		Agent:        "herdr",
		Title:        "π - qy-oa-backend",
		Source:       "herdr:pi",
		Cwd:          "/home/tar/workspace/qy-oa-backend",
		MessageCount: 74,
		Status:       proto.StatusDone,
	}
	if got.ID != want.ID || got.Agent != want.Agent || got.Title != want.Title ||
		got.Source != want.Source || got.Cwd != want.Cwd ||
		got.MessageCount != want.MessageCount || got.Status != want.Status {
		t.Fatalf("mapping mismatch\n got: %+v\nwant: %+v", got, want)
	}
	// herdr carries no timestamp: UpdatedAt must be null, not a zero time.
	if got.UpdatedAt != nil {
		t.Fatalf("UpdatedAt must be nil (herdr reports no timestamp), got %v", *got.UpdatedAt)
	}
}

func TestListEmpty(t *testing.T) {
	a := newTestAdapter(t)
	pointList(t, `{"id":"cli:agent:list","result":{"agents":[],"type":"agent_list"}}`)

	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if sessions == nil {
		t.Fatal("List must return a non-nil slice (it encodes as [] not null)")
	}
	if len(sessions) != 0 {
		t.Fatalf("want 0 sessions, got %d", len(sessions))
	}
}

func TestListBadJSON(t *testing.T) {
	a := newTestAdapter(t)
	t.Setenv("FAKE_HERDR_LIST_MODE", "badjson")

	if _, err := a.List(context.Background(), agent.ListOptions{}); err == nil {
		t.Fatal("want an error for unparseable output")
	} else if !strings.Contains(err.Error(), "unparseable output") {
		t.Fatalf("error should name the problem, got %v", err)
	}
}

func TestListWrongEnvelope(t *testing.T) {
	a := newTestAdapter(t)
	t.Setenv("FAKE_HERDR_LIST_MODE", "wrongid")

	if _, err := a.List(context.Background(), agent.ListOptions{}); err == nil {
		t.Fatal("want an error for an unexpected envelope id")
	} else if !strings.Contains(err.Error(), "cli:agent:list") {
		t.Fatalf("error should name the expected envelope id, got %v", err)
	}
}

func TestListLimit(t *testing.T) {
	a := newTestAdapter(t)
	pointList(t, listJSON(
		agentJSON("pi", "idle", "w1:p1", "/tmp/a", "a", "herdr:pi", "path", "/tmp/a.jsonl", 1),
		agentJSON("pi", "idle", "w1:p2", "/tmp/b", "b", "herdr:pi", "path", "/tmp/b.jsonl", 2),
	))
	sessions, err := a.List(context.Background(), agent.ListOptions{Limit: 1})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 1 || sessions[0].ID != "w1:p1" {
		t.Fatalf("limit ignored: %+v", sessions)
	}
}

// --- ② status mapping ----------------------------------------------------

func TestStatusMapping(t *testing.T) {
	cases := map[string]proto.Status{
		"idle":    proto.StatusIdle,
		"working": proto.StatusWorking,
		"blocked": proto.StatusBlocked,
		"done":    proto.StatusDone,
		"unknown": proto.StatusUnknown,
		// Not in herdr's vocabulary: never guess, always unknown.
		"starting": proto.StatusUnknown,
		"":         proto.StatusUnknown,
	}
	for in, want := range cases {
		if got := mapStatus(in); got != want {
			t.Errorf("mapStatus(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListStatusesThroughCLI(t *testing.T) {
	a := newTestAdapter(t)
	var entries []string
	for i, s := range []string{"idle", "working", "blocked", "done", "unknown"} {
		entries = append(entries, agentJSON("pi", s, fmt.Sprintf("w1:p%d", i+1), "/tmp", s, "herdr:pi", "path", "/tmp/x.jsonl", i))
	}
	pointList(t, listJSON(entries...))

	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	want := []proto.Status{proto.StatusIdle, proto.StatusWorking, proto.StatusBlocked, proto.StatusDone, proto.StatusUnknown}
	if len(sessions) != len(want) {
		t.Fatalf("want %d sessions, got %d", len(want), len(sessions))
	}
	for i := range want {
		if sessions[i].Status != want[i] {
			t.Errorf("session %d: status %q, want %q", i, sessions[i].Status, want[i])
		}
	}
}

// --- ③ pi jsonl routing --------------------------------------------------

// piSession is a pi session file with one line per type this adapter meets on
// this machine (docs/M6-H1.md §3), including the ones it must skip.
func piSession(ts time.Time) string {
	t := ts.Format(time.RFC3339Nano)
	return strings.Join([]string{
		`{"type":"session","version":3,"id":"01a1d4c0","timestamp":"` + t + `","cwd":"/home/tar/workspace/qy-oa-backend"}`,
		`{"type":"model_change","id":"b1","parentId":null,"timestamp":"` + t + `","provider":"magpie","modelId":"group/dsv41"}`,
		`{"type":"thinking_level_change","id":"b2","parentId":"b1","timestamp":"` + t + `","thinkingLevel":"high"}`,
		`{"type":"message","id":"m1","timestamp":"` + t + `","message":{"role":"system","content":"You are a coding assistant running inside pi.","sections":{"preamble":"…"}}}`,
		`{"type":"message","id":"m2","timestamp":"` + t + `","message":{"role":"user","content":[{"type":"text","text":"explore the project"}],"timestamp":1794570785675}}`,
		`{"type":"message","id":"m3","timestamp":"` + t + `","message":{"role":"user","content":"a plain string user turn"}}`,
		`{"type":"message","id":"m4","timestamp":"` + t + `","message":{"role":"assistant","content":[{"type":"thinking","text":"internal reasoning","textSignature":"{}"},{"type":"text","text":"on it"},{"type":"toolCall","id":"call_1","name":"bash","arguments":{"command":"ls"}}],"stopReason":"toolUse"}}`,
		`{"type":"message","id":"m5","timestamp":"` + t + `","message":{"role":"toolResult","toolCallId":"call_1","toolName":"bash","content":[{"type":"text","text":"a.txt\nb.txt"}],"isError":false}}`,
		`{"type":"custom","customType":"tps","data":{"tps":51.2},"id":"m6","timestamp":"` + t + `"}`,
		`{"type":"custom_message","customType":"pi-goal-event","content":"<pi_goal_continuation/>","display":false,"id":"m7","timestamp":"` + t + `"}`,
		`{"type":"compaction","id":"m8","timestamp":"` + t + `","summary":"## Goal\n…"}`,
	}, "\n") + "\n"
}

func TestTranscriptPi(t *testing.T) {
	a := newTestAdapter(t)
	path := writeFile(t, "pi.jsonl", piSession(time.Now()))
	pointList(t, listJSON(agentJSON("pi", "done", "w3B:p1", "/home/tar/workspace/qy-oa-backend", "π - qy-oa-backend", "herdr:pi", "path", path, 74)))

	events, next, err := a.Transcript(context.Background(), "w3B:p1", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 4 {
		t.Fatalf("want 4 events (user, user, assistant, tool_result), got %d: %+v", len(events), events)
	}
	want := []struct {
		role string
		typ  proto.EventType
		text string
		tool string
	}{
		{"user", proto.EventUserMessage, "explore the project", ""},
		{"user", proto.EventUserMessage, "a plain string user turn", ""},
		{"assistant", proto.EventAssistantText, "on it", ""},
		{"tool", proto.EventToolResult, "a.txt\nb.txt", "bash"},
	}
	for i, w := range want {
		got := events[i]
		if got.Role != w.role || got.Type != w.typ || got.Text != w.text || got.ToolName != w.tool {
			t.Errorf("event %d = %+v, want %+v", i, got, w)
		}
		if got.Timestamp.IsZero() {
			t.Errorf("event %d has no timestamp", i)
		}
	}
	// The cursor is the last file line, so a resume starts after it.
	if next.SinceID != 11 {
		t.Fatalf("cursor = %d, want 11 (the last line of the fixture)", next.SinceID)
	}
	// system / custom / custom_message / compaction / model_change /
	// thinking_level_change / session must not leak into the transcript, and
	// thinking must not become assistant text.
	for _, ev := range events {
		if strings.Contains(ev.Text, "You are a coding assistant") ||
			strings.Contains(ev.Text, "internal reasoning") ||
			strings.Contains(ev.Text, "pi_goal_continuation") ||
			strings.Contains(ev.Text, "## Goal") {
			t.Fatalf("skipped line leaked into the transcript: %+v", ev)
		}
	}
}

func TestTranscriptPiCursorAndLimit(t *testing.T) {
	a := newTestAdapter(t)
	path := writeFile(t, "pi.jsonl", piSession(time.Now()))
	pointList(t, listJSON(agentJSON("pi", "done", "w3B:p1", "/tmp", "π", "herdr:pi", "path", path, 1)))

	events, next, err := a.Transcript(context.Background(), "w3B:p1", agent.Cursor{}, 2)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("limit 2: got %d events", len(events))
	}
	rest, _, err := a.Transcript(context.Background(), "w3B:p1", next, 0)
	if err != nil {
		t.Fatalf("Transcript (resume): %v", err)
	}
	if len(rest) != 2 {
		t.Fatalf("resume should return the remaining 2 events, got %d", len(rest))
	}
	if rest[0].Text != "on it" {
		t.Fatalf("resume returned the wrong tail: %+v", rest[0])
	}
}

// TestTranscriptPiMissingFileFallsBackToTheScreen is M152-C4: an agent that has
// just started has a session path and no file (pi writes it on the first turn).
// Opening that pane used to be an error the window showed as a 502 naming a
// missing file — "roost is broken" about a pane that is only still starting. The
// pane exists and its screen is the truth, so the read falls through to it and
// says where the text came from.
func TestTranscriptPiMissingFileFallsBackToTheScreen(t *testing.T) {
	a := newTestAdapter(t)
	pointList(t, listJSON(agentJSON("pi", "idle", "w3B:p1", "/tmp", "π", "herdr:pi", "path", "/nonexistent/pi.jsonl", 1)))
	t.Setenv("FAKE_HERDR_READ", writeFile(t, "screen.txt", "the pane screen\n"))

	events, next, err := a.Transcript(context.Background(), "w3B:p1", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("a pane whose session file does not exist yet: %v", err)
	}
	if len(events) != 1 || !strings.HasPrefix(events[0].Text, pendingScreenPrefix) {
		t.Fatalf("events = %+v, want one pending-screen event", events)
	}
	if !strings.Contains(events[0].Text, "the pane screen") {
		t.Fatalf("the screen text is missing: %q", events[0].Text)
	}
	// The cursor must NOT advance: the session file is coming, and a saturated
	// cursor would keep this pane on its startup screen for good.
	if next.SinceID != 0 {
		t.Fatalf("cursor = %+v, want it left alone until the file exists", next)
	}

	// Once pi writes the file, the same read is the real transcript — the pane
	// is not stuck on its startup screen.
	path := writeFile(t, "pi.jsonl", piSession(time.Now()))
	pointList(t, listJSON(agentJSON("pi", "idle", "w3B:p1", "/tmp", "π", "herdr:pi", "path", path, 1)))
	real, _, err := a.Transcript(context.Background(), "w3B:p1", next, 0)
	if err != nil {
		t.Fatalf("Transcript after the file appeared: %v", err)
	}
	if len(real) == 0 || strings.HasPrefix(real[0].Text, pendingScreenPrefix) {
		t.Fatalf("events = %+v, want the session file's messages", real)
	}

	// A file that exists and cannot be read is a real failure, not a fallback:
	// the screen would hide a broken session behind "looks fine".
	dir := t.TempDir()
	pointList(t, listJSON(agentJSON("pi", "idle", "w3B:p1", "/tmp", "π", "herdr:pi", "path", dir, 1)))
	if _, _, err := a.Transcript(context.Background(), "w3B:p1", agent.Cursor{}, 0); err == nil {
		t.Fatal("a directory where a session file should be must still be an error")
	}
}

// --- ④ codex path routing ------------------------------------------------

func codexRollout(ts time.Time) string {
	t := ts.Format(time.RFC3339Nano)
	return strings.Join([]string{
		`{"timestamp":"` + t + `","ordinal":0,"type":"session_meta","payload":{"session_id":"dddddddd-0000-0000-0000-000000000001","cwd":"/tmp/roost-probe","originator":"codex_exec"}}`,
		`{"timestamp":"` + t + `","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"list the directory"}]}}`,
		`{"timestamp":"` + t + `","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"here you go"}]}}`,
		`{"timestamp":"` + t + `","type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"exec-1","command":["bash","-lc","ls"],"aggregated_output":"a.txt\nb.txt","exit_code":0,"status":"completed"}}}`,
	}, "\n") + "\n"
}

func TestTranscriptCodexPath(t *testing.T) {
	a := newTestAdapter(t)
	path := writeFile(t, "rollout.jsonl", codexRollout(time.Now()))
	pointList(t, listJSON(agentJSON("codex", "working", "w3B:p2", "/tmp/roost-probe", "codex", "herdr:codex", "path", path, 3)))

	events, next, err := a.Transcript(context.Background(), "w3B:p2", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("want 3 events from the codex rollout, got %d: %+v", len(events), events)
	}
	if events[0].Type != proto.EventUserMessage || events[0].Text != "list the directory" {
		t.Errorf("event 0 = %+v", events[0])
	}
	if events[1].Type != proto.EventAssistantText || events[1].Text != "here you go" {
		t.Errorf("event 1 = %+v", events[1])
	}
	if events[2].Type != proto.EventToolResult || events[2].ToolName != "command_execution" {
		t.Errorf("event 2 = %+v", events[2])
	}
	if next.SinceID != 4 {
		t.Fatalf("cursor = %d, want 4", next.SinceID)
	}
}

// --- ⑤ unknown agent -> screen fallback ----------------------------------

func TestTranscriptFallbackScreen(t *testing.T) {
	a := newTestAdapter(t)
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("FAKE_HERDR_CALLS", calls)
	pointList(t, listJSON(agentJSON("claude", "working", "w3B:p3", "/tmp", "claude", "herdr:claude", "path", "/home/tar/.claude/transcripts/ses_1.jsonl", 9)))
	t.Setenv("FAKE_HERDR_READ", writeFile(t, "screen.txt", "│ hello from the pane │\n│ second row           │\n"))

	events, next, err := a.Transcript(context.Background(), "w3B:p3", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("screen scrape must be exactly one event, got %d", len(events))
	}
	ev := events[0]
	if ev.Type != proto.EventAssistantText {
		t.Fatalf("type = %q, want assistant_text", ev.Type)
	}
	if !strings.HasPrefix(ev.Text, "[pane] ") {
		t.Fatalf("scraped text must be prefixed with %q, got %q", "[pane] ", ev.Text)
	}
	if !strings.Contains(ev.Text, "hello from the pane") {
		t.Fatalf("scraped text lost: %q", ev.Text)
	}
	// Not incremental: the snapshot is delivered once.
	again, next2, err := a.Transcript(context.Background(), "w3B:p3", next, 0)
	if err != nil {
		t.Fatalf("Transcript (second): %v", err)
	}
	if len(again) != 0 || next2 != next {
		t.Fatalf("screen scrape must not repeat: %d events, cursor %v", len(again), next2)
	}

	raw, err := os.ReadFile(calls)
	if err != nil {
		t.Fatalf("read call log: %v", err)
	}
	log := string(raw)
	if !strings.Contains(log, "agent list") {
		t.Fatalf("call log missing `agent list`:\n%s", log)
	}
	wantRead := "agent read w3B:p3 --source recent --lines 200 --format text"
	if !strings.Contains(log, wantRead) {
		t.Fatalf("call log missing %q:\n%s", wantRead, log)
	}
}

// A non-path session ref (herdr reports kind=id for some agents) also falls
// back to the screen: there is no file to read.
func TestTranscriptFallbackNonPath(t *testing.T) {
	a := newTestAdapter(t)
	pointList(t, listJSON(agentJSON("opencode", "idle", "w3B:p4", "/tmp", "opencode", "herdr:opencode", "id", "ses_123", 1)))
	t.Setenv("FAKE_HERDR_READ", writeFile(t, "screen.txt", "│ pane text │\n"))

	events, _, err := a.Transcript(context.Background(), "w3B:p4", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(events) != 1 || !strings.HasPrefix(events[0].Text, "[pane] ") {
		t.Fatalf("want one scraped event, got %+v", events)
	}
}

func TestTranscriptUnknownPane(t *testing.T) {
	a := newTestAdapter(t)
	pointList(t, listJSON(realPiEntry))
	_, _, err := a.Transcript(context.Background(), "w9:p9", agent.Cursor{}, 0)
	if err == nil {
		t.Fatal("want an error for an unknown pane")
	}
	// The hub keys on the type, so a reworded sentence still answers 404
	// (M93-S10); the words themselves are still the adapter's.
	var noSess *agent.NoSession
	if !errors.As(err, &noSess) {
		t.Fatalf("Transcript returned %T %v, want *agent.NoSession", err, err)
	}
	if want := "herdr: unknown session \"w9:p9\" (no pane with that id in `herdr agent list`)"; err.Error() != want {
		t.Fatalf("message = %q, want %q", err.Error(), want)
	}
}

// --- the terminal as a terminal (agent.Screen) ---------------------------

// Screen reads the pane even when a session file exists. That is the whole
// point of the fourth experience-axis item: the transcript for this pane would
// be the pi session jsonl (a conversation), while the terminal is what the
// program drew. A Screen that reused the transcript's route would answer with
// the wrong document and this test would see "hello from the pane" missing.
func TestScreenReadsThePaneEvenWhenASessionFileExists(t *testing.T) {
	a := newTestAdapter(t)
	session := writeFile(t, "session.jsonl", `{"type":"session","id":"x"}`+"\n")
	pointList(t, listJSON(agentJSON("pi", "working", "w3B:p1", "/w", "π", "herdr:pi", "path", session, 7)))
	t.Setenv("FAKE_HERDR_READ", writeFile(t, "screen.txt", "│ hello from the pane │\n│ second row           │\n\n"))

	screen, err := a.Screen(context.Background(), "w3B:p1", 0)
	if err != nil {
		t.Fatalf("Screen: %v", err)
	}
	if !strings.Contains(screen.Text, "hello from the pane") {
		t.Fatalf("screen lost the pane text: %q", screen.Text)
	}
	// The pane's own drawing, borders included — not a conversation rendering.
	if !strings.Contains(screen.Text, "│") {
		t.Fatalf("screen must be the terminal's text, borders and all: %q", screen.Text)
	}
	// Trailing blank lines are trimmed once, by the adapter.
	if strings.HasSuffix(screen.Text, "\n") {
		t.Fatalf("screen text must not end with a newline: %q", screen.Text)
	}
	// 0 lines means the adapter's own default (screenLines), and it says so.
	if screen.Lines != 200 {
		t.Fatalf("lines = %d, want the adapter default 200", screen.Lines)
	}
	// herdr's TUI has no "how was this produced" word: the zero value is the
	// honest answer, and a client draws no provenance line for it.
	if screen.How != "" || screen.Complete != nil || screen.Why != "" {
		t.Fatalf("herdr has no provenance to report, got how=%q complete=%v why=%q", screen.How, screen.Complete, screen.Why)
	}
}

// A named line count travels to the runtime instead of being applied here: the
// adapter asks the pane for that many lines, so the text and the caption agree.
func TestScreenAsksForTheRequestedLines(t *testing.T) {
	a := newTestAdapter(t)
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("FAKE_HERDR_CALLS", calls)
	pointList(t, listJSON(realPiEntry))
	t.Setenv("FAKE_HERDR_READ", writeFile(t, "screen.txt", "│ x │\n"))

	screen, err := a.Screen(context.Background(), "w3B:p1", 40)
	if err != nil {
		t.Fatalf("Screen: %v", err)
	}
	if screen.Lines != 40 {
		t.Fatalf("lines = %d, want 40", screen.Lines)
	}
	raw, err := os.ReadFile(calls)
	if err != nil {
		t.Fatalf("read call log: %v", err)
	}
	if want := "agent read w3B:p1 --source recent --lines 40 --format text"; !strings.Contains(string(raw), want) {
		t.Fatalf("call log missing %q:\n%s", want, raw)
	}
	// A read only: nothing was typed into the pane (D0 rule 6).
	for _, forbidden := range []string{"prompt", "send-keys", "send_keys"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("Screen must not write to the pane, found %q:\n%s", forbidden, raw)
		}
	}
}

// A pane herdr does not list is a missing session (404), not a broken read, and
// the sentence names what was searched — the same contract Transcript keeps.
func TestScreenUnknownPane(t *testing.T) {
	a := newTestAdapter(t)
	pointList(t, listJSON(realPiEntry))
	_, err := a.Screen(context.Background(), "w9:p9", 0)
	if err == nil {
		t.Fatal("want an error for an unknown pane")
	}
	var noSess *agent.NoSession
	if !errors.As(err, &noSess) {
		t.Fatalf("Screen returned %T %v, want *agent.NoSession", err, err)
	}
}

// An empty id is refused before any command runs: there is no pane to read.
func TestScreenRefusesEmptyID(t *testing.T) {
	a := newTestAdapter(t)
	if _, err := a.Screen(context.Background(), "   ", 0); err == nil {
		t.Fatal("want a refusal for an empty pane id")
	}
}

// --- ⑥ send is refused before any command runs ---------------------------

// Without --probe-workspace there is no workspace roost may type into, so Send
// refuses before running anything at all.
func TestSendRefusedWithoutProbeWorkspace(t *testing.T) {
	a := newTestAdapter(t)
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("FAKE_HERDR_CALLS", calls)

	res, err := a.Send(context.Background(), agent.SendRequest{SessionID: "w3B:p1", Text: "hello"})
	if err == nil {
		t.Fatal("Send must be refused without a probe workspace")
	}
	if res != nil {
		t.Fatalf("Send must not return a result, got %+v", res)
	}
	if !strings.Contains(err.Error(), "probe workspace") {
		t.Fatalf("error should name the missing probe workspace, got %v", err)
	}
	if _, statErr := os.Stat(calls); statErr == nil {
		raw, _ := os.ReadFile(calls)
		t.Fatalf("Send executed a herdr command:\n%s", raw)
	}
}

// A pane outside the probe workspace is refused even when the caller names a
// probe workspace: the check is against herdr's own workspace_id.
func TestSendRefusesForeignWorkspace(t *testing.T) {
	a := newTestAdapter(t)
	a.ProbeWorkspace = "wPROBE"
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("FAKE_HERDR_CALLS", calls)
	pointList(t, listJSON(realPiEntry)) // w3B:p1 lives in workspace w3B

	_, err := a.Send(context.Background(), agent.SendRequest{SessionID: "w3B:p1", Text: "hello"})
	if err == nil {
		t.Fatal("Send must refuse a pane outside the probe workspace")
	}
	if !strings.Contains(err.Error(), "w3B") || !strings.Contains(err.Error(), "wPROBE") {
		t.Fatalf("error should name both workspaces, got %v", err)
	}
	// It read the agent list (to learn the pane's workspace) and stopped there:
	// no prompt, no keystroke.
	raw, err := os.ReadFile(calls)
	if err != nil {
		t.Fatalf("read call log: %v", err)
	}
	if strings.Contains(string(raw), "prompt") {
		t.Fatalf("a prompt reached the CLI:\n%s", raw)
	}
}

func TestCapabilities(t *testing.T) {
	a := newTestAdapter(t)
	caps := a.Capabilities()
	// CapTerminal is the pane screen (read.go's Screen): the experience axis'
	// fourth item, "the terminal is still there". It is a read, so it belongs
	// with list/read/send in the declared set.
	for _, bit := range []agent.Cap{agent.CapList, agent.CapRead, agent.CapSend, agent.CapTerminal} {
		if caps&bit == 0 {
			t.Fatalf("herdr must declare %s, got %s", bit, caps)
		}
	}
	// Send is the only write; starting/resuming sessions is not something roost
	// does to a TUI (it would create panes in the user's workspace).
	for _, bit := range []agent.Cap{agent.CapNew, agent.CapResume, agent.CapKill, agent.CapInterrupt} {
		if caps&bit != 0 {
			t.Fatalf("herdr must not declare %s, got %s", bit, caps)
		}
	}
	if _, err := a.Search(context.Background(), "x", agent.SearchOptions{}); err == nil {
		t.Fatal("Search must be refused")
	}
}

// --- envelope / wiring ---------------------------------------------------

func TestOpenResolvesEnvBin(t *testing.T) {
	bin, err := filepath.Abs("testdata/fake-herdr.sh")
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Setenv("HERDR_BIN", bin)
	a, err := Open("")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if a.BinPath != bin {
		t.Fatalf("BinPath = %q, want %q", a.BinPath, bin)
	}
	if a.Name() != AgentName {
		t.Fatalf("Name = %q, want %q", a.Name(), AgentName)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOpenMissingBin(t *testing.T) {
	t.Setenv("HERDR_BIN", filepath.Join(t.TempDir(), "no-such-herdr"))
	if _, err := Open(""); err == nil {
		t.Fatal("want an error when the herdr binary does not exist")
	}
}

func TestListJSONEncodes(t *testing.T) {
	// A nil UpdatedAt must encode as null, which is what the CLI prints and
	// what a client renders as "no timestamp".
	a := newTestAdapter(t)
	pointList(t, listJSON(realPiEntry))
	sessions, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	raw, err := json.Marshal(sessions)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"updated_at":null`) {
		t.Fatalf("updated_at must be null: %s", raw)
	}
}

// --- ③b pi jsonl + --expand ----------------------------------------------

// TestTranscriptPiExpand checks that agent.Cursor.Expand (the CLI's
// `transcript --expand`) reaches the pi route. Before M45-H17 it did not: the
// same flag lifted the display bound on a herdr pane running codex and did
// nothing on one running pi, because mapPiLine truncated unconditionally.
func TestTranscriptPiExpand(t *testing.T) {
	body := strings.Repeat("x", maxToolText+1200)
	ts := time.Now().Format(time.RFC3339Nano)
	session := `{"type":"message","id":"m1","timestamp":"` + ts +
		`","message":{"role":"toolResult","toolCallId":"call_1","toolName":"bash","content":[{"type":"text","text":"` + body + `"}]}}` + "\n"

	a := newTestAdapter(t)
	path := writeFile(t, "pi-long.jsonl", session)
	pointList(t, listJSON(agentJSON("pi", "done", "w4:p1", "/tmp", "π", "herdr:pi", "path", path, 1)))

	cut, _, err := a.Transcript(context.Background(), "w4:p1", agent.Cursor{}, 0)
	if err != nil {
		t.Fatalf("Transcript: %v", err)
	}
	if len(cut) != 1 || cut[0].Type != proto.EventToolResult {
		t.Fatalf("want one tool_result, got %+v", cut)
	}
	wantCut := body[:maxToolText] + "…"
	if cut[0].Text != wantCut {
		t.Fatalf("default body = %d runes, want the %d-rune display prefix plus a cut mark (%d runes)",
			len([]rune(cut[0].Text)), maxToolText, len([]rune(wantCut)))
	}

	full, _, err := a.Transcript(context.Background(), "w4:p1", agent.Cursor{Expand: true}, 0)
	if err != nil {
		t.Fatalf("Transcript(expand): %v", err)
	}
	if len(full) != 1 {
		t.Fatalf("expand: want one tool_result, got %d", len(full))
	}
	if full[0].Text != body {
		t.Fatalf("expand body = %d runes, want the whole %d-rune result", len([]rune(full[0].Text)), len([]rune(body)))
	}
	if strings.Contains(full[0].Text, "…") {
		t.Fatal("expand still carries a cut mark")
	}
}
