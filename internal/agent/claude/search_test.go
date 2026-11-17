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
)

// searchFixture is a Claude Code root with one line per file kind that matches
// "deploy", and one that does not. It is written so a query can be answered from
// each of the three places roost reads (history, transcripts, projects).
func searchFixture(t *testing.T) (*Adapter, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "transcripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "projects", "-home-tar-demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "history.jsonl"), []string{
		hist("s-hist", "please deploy the staging branch", "/home/tar", 1_700_000_000_000),
		hist("s-hist", "an unrelated prompt", "/home/tar", 1_700_000_100_000),
	})
	write(t, filepath.Join(root, "transcripts", "ses_aa.jsonl"), []string{
		`{"type":"user","timestamp":"2026-01-02T03:04:05Z","content":"deploy is broken on arm64"}`,
		`{"type":"assistant","timestamp":"2026-01-02T03:04:06Z","content":[{"type":"thinking","thinking":"the deploy script shells out"},{"type":"text","text":"nothing to see"}]}`,
		`{"type":"assistant","timestamp":"2026-01-02T03:04:07Z","content":[{"type":"tool_use","name":"Bash","input":{"command":"deploy --dry-run"}}]}`,
	})
	write(t, filepath.Join(root, "projects", "-home-tar-demo", "s-proj.jsonl"), []string{
		`{"type":"user","isSidechain":false,"timestamp":"2026-01-03T00:00:00Z","message":{"role":"user","content":"how do I deploy this"}}`,
		`{"type":"user","isSidechain":true,"timestamp":"2026-01-03T00:00:01Z","message":{"role":"user","content":"deploy deploy deploy (sub-agent turn)"}}`,
	})
	a, err := Open(root)
	if err != nil {
		t.Fatalf("Open(%s): %v", root, err)
	}
	return a, root
}

func TestSearchFindsEveryPlaceRoostReads(t *testing.T) {
	a, _ := searchFixture(t)
	hits, err := a.Search(context.Background(), "deploy", agent.SearchOptions{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	bySource := map[string]int{}
	for _, h := range hits {
		bySource[h.Source]++
		if !strings.Contains(strings.ToLower(h.Snippet), "deploy") {
			t.Fatalf("hit %+v: snippet does not show the match", h)
		}
		if h.SessionID == "" || h.MessageID == 0 {
			t.Fatalf("hit %+v has no session id / row id, so it cannot be opened", h)
		}
	}
	// history: 1 match (the other prompt says nothing about deploy)
	// transcripts: 2 (user text + thinking; the tool_use body is not searched)
	// projects: 1 (the sidechain turn is not part of the conversation)
	want := map[string]int{"history": 1, "transcript": 2, "projects": 1}
	for source, n := range want {
		if bySource[source] != n {
			t.Fatalf("hits from %s = %d, want %d (all hits: %+v)", source, bySource[source], n, hits)
		}
	}
}

func TestSearchSaysWhereItDidNotLook(t *testing.T) {
	a, _ := searchFixture(t)
	// A hit inside a tool body would be a hit the transcript collapses: the row
	// is there but the text is not. Refusing to report it is the honest answer,
	// and this pins that the decision is real rather than accidental.
	hits, err := a.Search(context.Background(), "--dry-run", agent.SearchOptions{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("tool arguments must not be searched, got %+v", hits)
	}
}

func TestSearchFiltersBySource(t *testing.T) {
	a, _ := searchFixture(t)
	hits, err := a.Search(context.Background(), "deploy", agent.SearchOptions{Source: "projects"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 || hits[0].Source != "projects" {
		t.Fatalf("source filter returned %+v, want exactly the projects hit", hits)
	}
	// The filter compares the label the hit carries, case-insensitively.
	hits, err = a.Search(context.Background(), "deploy", agent.SearchOptions{Source: "HISTORY"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 || hits[0].Source != "history" {
		t.Fatalf("case-insensitive source filter returned %+v", hits)
	}
	// A label nothing carries filters everything out — it must not be ignored.
	hits, err = a.Search(context.Background(), "deploy", agent.SearchOptions{Source: "feishu"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("unknown source label returned %+v, want none", hits)
	}
}

func TestSearchCutsToLimitAndOrdersNewestFirst(t *testing.T) {
	a, _ := searchFixture(t)
	hits, err := a.Search(context.Background(), "deploy", agent.SearchOptions{Limit: 2})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("limit 2 returned %d hits", len(hits))
	}
	if hits[0].Timestamp.Before(hits[1].Timestamp) {
		t.Fatalf("hits are oldest first: %v then %v", hits[0].Timestamp, hits[1].Timestamp)
	}
	// The same query twice must return the same list: a result view that
	// reshuffles on every read is unreadable.
	again, err := a.Search(context.Background(), "deploy", agent.SearchOptions{Limit: 2})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(again) != len(hits) || again[0] != hits[0] || again[1] != hits[1] {
		t.Fatalf("two identical queries disagree: %+v vs %+v", hits, again)
	}
}

func TestSearchWithNoQueryIsNoHits(t *testing.T) {
	a, _ := searchFixture(t)
	for _, q := range []string{"", "   "} {
		hits, err := a.Search(context.Background(), q, agent.SearchOptions{})
		if err != nil {
			t.Fatalf("Search(%q): %v", q, err)
		}
		if len(hits) != 0 {
			t.Fatalf("Search(%q) returned %d hits", q, len(hits))
		}
	}
}

func TestSearchIsReadOnly(t *testing.T) {
	a, root := searchFixture(t)
	files := []string{
		filepath.Join(root, "history.jsonl"),
		filepath.Join(root, "transcripts", "ses_aa.jsonl"),
		filepath.Join(root, "projects", "-home-tar-demo", "s-proj.jsonl"),
	}
	before := make(map[string]time.Time, len(files))
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		before[f] = info.ModTime()
	}
	if _, err := a.Search(context.Background(), "deploy", agent.SearchOptions{Limit: 10}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(before[f]) {
			t.Fatalf("%s mtime moved: %v → %v", f, before[f], info.ModTime())
		}
	}
}

func TestSearchDeclaresItsCapability(t *testing.T) {
	a, _ := searchFixture(t)
	caps := a.Capabilities()
	if caps&agent.CapSearch == 0 {
		t.Fatalf("claude refuses search in the CLI but declares no CapSearch")
	}
	if caps&(agent.CapSend|agent.CapNew|agent.CapResume) != 0 {
		t.Fatalf("claude still claims a write capability: %v", caps)
	}
}

func TestSnippetKeepsTheMatchVisible(t *testing.T) {
	long := strings.Repeat("padding ", 100) + "NEEDLE" + strings.Repeat(" tail", 100)
	s := snippetAround(long, "needle", 60)
	if !strings.Contains(strings.ToLower(s), "needle") {
		t.Fatalf("snippet dropped the match: %q", s)
	}
	if r := []rune(s); len(r) > 62 {
		t.Fatalf("snippet is %d runes, want ≤62: %q", len(r), s)
	}
	if !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "…") {
		t.Fatalf("a cut snippet must say it was cut: %q", s)
	}
	// Short text is quoted whole, without decoration.
	if got := snippetAround("deploy now", "deploy", 60); got != "deploy now" {
		t.Fatalf("short snippet = %q", got)
	}
}

// TestSearchHitsAreTheTranscriptRows is the cross-check that makes MessageID
// meaningful: the row a hit names is the row Transcript returns with that id.
func TestSearchHitsAreTheTranscriptRows(t *testing.T) {
	a, _ := searchFixture(t)
	hits, err := a.Search(context.Background(), "broken", agent.SearchOptions{Source: "transcript"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("want one transcript hit, got %+v", hits)
	}
	evs, _, err := a.Transcript(context.Background(), hits[0].SessionID, agent.Cursor{SinceID: hits[0].MessageID - 1}, 1)
	if err != nil {
		t.Fatalf("Transcript(%s): %v", hits[0].SessionID, err)
	}
	if len(evs) != 1 {
		t.Fatalf("Transcript at row %d returned %d events", hits[0].MessageID, len(evs))
	}
	if !strings.Contains(evs[0].Text, "broken") {
		t.Fatalf("row %d is %q, not the hit %q", hits[0].MessageID, evs[0].Text, hits[0].Snippet)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"type":"user","content":"deploy"}`), &raw); err != nil {
		t.Fatal(err)
	}
}
