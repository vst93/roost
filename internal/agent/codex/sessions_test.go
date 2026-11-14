package codex

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
)

// writeRollout writes one rollout file in the dated tree List expects and sets
// its mtime, which is the ordering key.
func writeRollout(t *testing.T, root string, when time.Time, id string, lines []string) string {
	t.Helper()
	dir := filepath.Join(root, when.Format("2006"), when.Format("01"), when.Format("02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	path := filepath.Join(dir, "rollout-"+when.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
	body := ""
	if len(lines) > 0 {
		body = strings.Join(lines, "\n") + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
	return path
}

// metaLine is the first line of every rollout.
func metaLine(id, cwd, originator, threadSource string, ts time.Time) string {
	return fmt.Sprintf(
		`{"timestamp":%q,"ordinal":0,"type":"session_meta","payload":{"session_id":%q,"id":%q,"timestamp":%q,"cwd":%q,"originator":%q,"cli_version":"0.154.0","source":"cli","thread_source":%q,"model_provider":"custom"}}`,
		ts.Format(time.RFC3339Nano), id, id, ts.Format(time.RFC3339Nano), cwd, originator, threadSource)
}

func userMessage(text string, ts time.Time) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":%q}]}}`,
		ts.Format(time.RFC3339Nano), text)
}

func assistantMessage(text string, ts time.Time) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}}`,
		ts.Format(time.RFC3339Nano), text)
}

func developerMessage(text string, ts time.Time) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":%q}]}}`,
		ts.Format(time.RFC3339Nano), text)
}

func eventMsg(payload string, ts time.Time) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":%s}`,
		ts.Format(time.RFC3339Nano), payload)
}

func taskStarted(ts time.Time) string {
	return eventMsg(fmt.Sprintf(`{"type":"task_started","started_at":%d}`, ts.Unix()), ts)
}

func taskComplete(ts time.Time) string {
	return eventMsg(fmt.Sprintf(`{"type":"task_complete","started_at":%d,"completed_at":%d,"duration_ms":1200,"last_agent_message":"ok"}`,
		ts.Add(-time.Second).Unix(), ts.Unix()), ts)
}

// newTestAdapter opens an adapter over an empty temp sessions root.
func newTestAdapter(t *testing.T) (*Adapter, string) {
	t.Helper()
	root := t.TempDir()
	a, err := Open(root)
	if err != nil {
		t.Fatalf("Open(%s): %v", root, err)
	}
	return a, root
}

func TestListOrdersByMTimeAndFillsFields(t *testing.T) {
	a, root := newTestAdapter(t)
	now := time.Now()

	old := now.Add(-3 * time.Hour)
	mid := now.Add(-2 * time.Hour)
	newest := now.Add(-1 * time.Hour)

	writeRollout(t, root, old, "aaaaaaaa-0000-0000-0000-000000000001", []string{
		metaLine("aaaaaaaa-0000-0000-0000-000000000001", "/home/tar/old", "codex-tui", "user", old),
		userMessage("<environment_context>\n  <cwd>/home/tar/old</cwd>\n</environment_context>", old),
		userMessage("old question", old),
		assistantMessage("old answer", old),
	})
	writeRollout(t, root, mid, "aaaaaaaa-0000-0000-0000-000000000002", []string{
		metaLine("aaaaaaaa-0000-0000-0000-000000000002", "/home/tar/mid", "codex_exec", "user", mid),
		userMessage("  mid\n\n question  ", mid),
		taskComplete(mid),
	})
	writeRollout(t, root, newest, "aaaaaaaa-0000-0000-0000-000000000003", []string{
		metaLine("aaaaaaaa-0000-0000-0000-000000000003", "/home/tar/new", "codex-tui", "user", newest),
		userMessage("newest question", newest),
		taskStarted(newest),
	})

	got, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("List returned %d sessions, want 3", len(got))
	}
	wantIDs := []string{
		"aaaaaaaa-0000-0000-0000-000000000003",
		"aaaaaaaa-0000-0000-0000-000000000002",
		"aaaaaaaa-0000-0000-0000-000000000001",
	}
	for i, id := range wantIDs {
		if got[i].ID != id {
			t.Fatalf("session %d id = %q, want %q", i, got[i].ID, id)
		}
	}

	oldest := got[2]
	if oldest.Agent != AgentName {
		t.Errorf("agent = %q, want %q", oldest.Agent, AgentName)
	}
	if oldest.Title != "old question" {
		t.Errorf("title = %q, want %q (environment_context must be skipped)", oldest.Title, "old question")
	}
	if oldest.MessageCount != 2 {
		t.Errorf("message_count = %d, want 2 (user+assistant)", oldest.MessageCount)
	}
	if oldest.Cwd != "/home/tar/old" || oldest.Source != "codex-tui" {
		t.Errorf("cwd/source = %q/%q", oldest.Cwd, oldest.Source)
	}
	if oldest.UpdatedAt == nil || !oldest.UpdatedAt.Equal(old) {
		t.Errorf("updated_at = %v, want %v", oldest.UpdatedAt, old)
	}

	if got[1].Title != "mid question" {
		t.Errorf("title = %q, want whitespace-collapsed %q", got[1].Title, "mid question")
	}
	// The mid session completed 2 h ago -> done; the newest one only started
	// (1 h ago) -> unknown, because a stale start may be a killed process.
	// Fresh boundaries are covered by TestDeriveStatus.
	if got[1].Status != "done" {
		t.Errorf("old task_complete status = %q, want done", got[1].Status)
	}
	if got[0].Status != "unknown" {
		t.Errorf("stale task_started status = %q, want unknown", got[0].Status)
	}
}

func TestListSkipsBadAndEmptyFiles(t *testing.T) {
	a, root := newTestAdapter(t)
	now := time.Now()

	writeRollout(t, root, now.Add(-1*time.Minute), "bbbbbbbb-0000-0000-0000-000000000001", []string{
		`{"timestamp":"not json at all"`, // torn first line: no session_meta
	})
	writeRollout(t, root, now.Add(-2*time.Minute), "bbbbbbbb-0000-0000-0000-000000000002", nil) // empty file
	writeRollout(t, root, now.Add(-3*time.Minute), "bbbbbbbb-0000-0000-0000-000000000003", []string{
		metaLine("bbbbbbbb-0000-0000-0000-000000000003", "/home/tar/ok", "codex-tui", "user", now),
		`{"timestamp":"2026-11-14T00:00:00Z","type":"response_item","payload":{` + "\n" + // bad line mid-file
			userMessage("survives a bad line", now),
	})

	got, err := a.List(context.Background(), agent.ListOptions{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("List returned %d sessions, want 1 (bad/empty files skipped)", len(got))
	}
	if got[0].Title != "survives a bad line" {
		t.Errorf("title = %q", got[0].Title)
	}
}

func TestListLimitAndBackground(t *testing.T) {
	a, root := newTestAdapter(t)
	now := time.Now()
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("cccccccc-0000-0000-0000-00000000000%d", i)
		ts := now.Add(-time.Duration(i) * time.Minute)
		writeRollout(t, root, ts, id, []string{
			metaLine(id, "/home/tar/x", "codex_exec", "user", ts),
			userMessage("hi", ts),
		})
	}
	sub := "cccccccc-0000-0000-0000-000000000009"
	writeRollout(t, root, now, sub, []string{
		metaLine(sub, "/home/tar/x", "codex_exec", "subagent", now),
		userMessage("subagent work", now),
	})

	got, err := a.List(context.Background(), agent.ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("limit: got %d sessions, want 2", len(got))
	}
	for _, s := range got {
		if s.ID == sub {
			t.Fatalf("subagent session listed without IncludeBackground")
		}
	}

	withBg, err := a.List(context.Background(), agent.ListOptions{Limit: 10, IncludeBackground: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(withBg) != 4 {
		t.Fatalf("IncludeBackground: got %d sessions, want 4", len(withBg))
	}
	if withBg[0].ID != sub {
		t.Fatalf("IncludeBackground: newest = %q, want the subagent rollout", withBg[0].ID)
	}
}

func TestDeriveStatus(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		last string
		at   time.Time
		want string
	}{
		{"fresh task_complete", "task_complete", now.Add(-time.Minute), "working"},
		{"old task_complete", "task_complete", now.Add(-10 * time.Minute), "done"},
		{"fresh task_started", "task_started", now.Add(-time.Minute), "working"},
		{"stale task_started", "task_started", now.Add(-time.Hour), "unknown"},
		{"aborted", "turn_aborted", now.Add(-time.Minute), "unknown"},
		{"no turn", "", now, "unknown"},
	}
	for _, c := range cases {
		if got := string(deriveStatus(c.last, c.at, c.at, now)); got != c.want {
			t.Errorf("%s: status = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestStripInternalBlocks(t *testing.T) {
	in := "<environment_context>\n<cwd>/x</cwd>\n</environment_context>\n\nreal text\n<skills_instructions>noise</skills_instructions>"
	if got := strings.TrimSpace(stripInternalBlocks(in)); got != "real text" {
		t.Fatalf("stripInternalBlocks = %q, want %q", got, "real text")
	}
}
