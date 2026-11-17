package claude

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
)

// The caps are pinned as literals: a test that reads the constant it is meant to
// bound would pass after the constant changed, which is exactly the mistake this
// file was written to catch.
const (
	pinnedFilesCap = 200
	pinnedHitsCap  = 2000
)

// The two caps in search.go (maxSearchFiles, maxSearchHits) exist so that one
// common word cannot turn a query into minutes of I/O. Until this file they had
// no test, which mattered: the documented behaviour is "the newest files win and
// the answer is truncated", not "the answer is whatever the walk happened to
// produce". These cases pin both halves — that the cap holds, and that what
// survives it is chosen by recency rather than by directory order.

// growTranscripts writes n transcript files, each with one matching user turn,
// and gives file i the mtime base+i seconds so "newest" is unambiguous.
func growTranscripts(t *testing.T, root string, n int) []string {
	t.Helper()
	dir := filepath.Join(root, "transcripts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	ids := make([]string, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("ses_cap_%03d", i)
		ids[i] = id
		path := filepath.Join(dir, id+".jsonl")
		write(t, path, []string{
			fmt.Sprintf(`{"type":"user","timestamp":%q,"content":"deploy note %d"}`,
				base.Add(time.Duration(i)*time.Minute).Format(time.RFC3339), i),
		})
		mod := base.Add(time.Duration(i) * time.Second)
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

func TestSearchReadsAtMostMaxSearchFilesNewestFirst(t *testing.T) {
	if maxSearchFiles != pinnedFilesCap {
		t.Fatalf("maxSearchFiles = %d, want the documented %d (if the cap really changed, change the literal here and say so in the report)", maxSearchFiles, pinnedFilesCap)
	}
	root := t.TempDir()
	ids := growTranscripts(t, root, pinnedFilesCap+5)
	a, err := Open(root)
	if err != nil {
		t.Fatalf("Open(%s): %v", root, err)
	}

	hits, err := a.Search(context.Background(), "deploy", agent.SearchOptions{Limit: 5000})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != pinnedFilesCap {
		t.Fatalf("hits = %d, want %d (one per file, and the walk is capped)", len(hits), pinnedFilesCap)
	}

	// The five oldest files are the ones the cap must drop: they are real
	// sessions (List sees them), they are just not read by a capped search.
	seen := map[string]bool{}
	for _, h := range hits {
		seen[h.SessionID] = true
	}
	for i, id := range ids {
		if i < len(ids)-pinnedFilesCap && seen[id] {
			t.Fatalf("oldest file %s was searched: the cap must keep the newest %d", id, pinnedFilesCap)
		}
		if i >= len(ids)-pinnedFilesCap && !seen[id] {
			t.Fatalf("file %s is among the newest %d but produced no hit", id, pinnedFilesCap)
		}
	}
	// A capped search is a truncated answer, not a failed one: it still says
	// where it looked, and the newest match is first.
	if hits[0].SessionID != ids[len(ids)-1] {
		t.Fatalf("first hit is %s, want the newest session %s", hits[0].SessionID, ids[len(ids)-1])
	}
}

func TestSearchCollectsAtMostMaxSearchHitsAndStopsReading(t *testing.T) {
	if maxSearchHits != pinnedHitsCap {
		t.Fatalf("maxSearchHits = %d, want the documented %d (change the literal only with a reason in the report)", maxSearchHits, pinnedHitsCap)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "transcripts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	lines := make([]string, pinnedHitsCap+100)
	for i := range lines {
		lines[i] = fmt.Sprintf(`{"type":"user","timestamp":%q,"content":"deploy %d"}`,
			base.Add(time.Duration(i)*time.Second).Format(time.RFC3339), i)
	}
	newest := filepath.Join(dir, "ses_big.jsonl")
	write(t, newest, lines)
	if err := os.Chtimes(newest, base.Add(time.Hour), base.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	// An older file that would otherwise match: the cap is reached by the newer
	// one, so this file must not be read at all.
	older := filepath.Join(dir, "ses_old.jsonl")
	write(t, older, []string{
		fmt.Sprintf(`{"type":"user","timestamp":%q,"content":"deploy from the older session"}`,
			base.Add(-time.Hour).Format(time.RFC3339)),
	})
	if err := os.Chtimes(older, base.Add(-time.Hour), base.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	a, err := Open(root)
	if err != nil {
		t.Fatalf("Open(%s): %v", root, err)
	}
	hits, err := a.Search(context.Background(), "deploy", agent.SearchOptions{Limit: 5000})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != pinnedHitsCap {
		t.Fatalf("hits = %d, want %d", len(hits), pinnedHitsCap)
	}
	if len(hits) > 0 && hits[0].SessionID != "ses_big" {
		t.Fatalf("first hit is %s, want the newest session", hits[0].SessionID)
	}
	for _, h := range hits {
		if h.SessionID == "ses_old" {
			t.Fatalf("the older file was read after the hit cap was reached: %+v", h)
		}
	}
	// The cap cuts at a row boundary: rows 1..maxSearchHits are kept (in newest-
	// first order on the way out), and every returned row id is one Transcript
	// can seek to.
	lo, hi := hits[0].MessageID, hits[0].MessageID
	for _, h := range hits {
		if h.MessageID < lo {
			lo = h.MessageID
		}
		if h.MessageID > hi {
			hi = h.MessageID
		}
	}
	if lo != 1 || hi != int64(pinnedHitsCap) {
		t.Fatalf("returned rows span %d..%d, want 1..%d", lo, hi, pinnedHitsCap)
	}
}

func TestSearchCapsDoNotDependOnTheCallerLimit(t *testing.T) {
	// A caller asking for more than the cap gets the cap, not an error and not a
	// second pass: "truncated" must be visible in the count, not in a log line.
	root := t.TempDir()
	ids := growTranscripts(t, root, 3)
	a, err := Open(root)
	if err != nil {
		t.Fatalf("Open(%s): %v", root, err)
	}
	for _, limit := range []int{0, 1, 3, pinnedHitsCap * 2} {
		hits, err := a.Search(context.Background(), "deploy", agent.SearchOptions{Limit: limit})
		if err != nil {
			t.Fatalf("Search(limit=%d): %v", limit, err)
		}
		want := limit
		if want <= 0 {
			want = DefaultSearchLimit
		}
		if want > len(ids) {
			want = len(ids)
		}
		if len(hits) != want {
			t.Fatalf("Search(limit=%d) = %d hits, want %d", limit, len(hits), want)
		}
	}
}
