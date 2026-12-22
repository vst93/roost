package herdrtui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/vst93/roost/internal/core"
)

// Revisiting a pane inside a few seconds reuses its last rendered screen instead
// of paying for another pane.read round trip; the live stream or a later read
// still refreshes it after the window.
func TestReadScreenCachesABriefRevisit(t *testing.T) {
	prev := screenCacheTTL
	t.Cleanup(func() { screenCacheTTL = prev })
	var reads atomic.Int32
	sock := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		if method == "pane.read" {
			reads.Add(1)
			return map[string]any{"read": map[string]any{
				"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1",
				"format": "text", "text": "prompt " + string(rune('0'+reads.Load())),
			}}
		}
		return nil
	})
	a := New(Config{Socket: sock, SourceID: "src"})
	defer a.Close()
	first, err := a.ReadScreen(context.Background(), "w1:p1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.ReadScreen(context.Background(), "w1:p1")
	if err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 1 || first.Text != second.Text {
		t.Fatalf("screen reads = %d, want one cached read; %q vs %q", reads.Load(), first.Text, second.Text)
	}
	screenCacheTTL = 0
	third, err := a.ReadScreen(context.Background(), "w1:p1")
	if err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 2 || third.Text == second.Text {
		t.Fatalf("expired screen cache kept %q (reads=%d)", third.Text, reads.Load())
	}
}

// A split-tab layout is reused across rapid visits, and a structural mutation
// drops the cache so the next read reflects the runtime's new geometry.
func TestLayoutCachesUntilTheScreenChanges(t *testing.T) {
	prev := layoutCacheTTL
	t.Cleanup(func() { layoutCacheTTL = prev })
	var layouts atomic.Int32
	split := atomic.Bool{}
	sock := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		switch method {
		case "pane.layout":
			layouts.Add(1)
			panes := []map[string]any{
				{"pane_id": "w1:p1", "focused": true, "rect": map[string]any{"x": 0, "y": 0, "width": 100, "height": 40}},
			}
			splits := []map[string]any{}
			if split.Load() {
				panes = []map[string]any{
					{"pane_id": "w1:p1", "focused": true, "rect": map[string]any{"x": 0, "y": 0, "width": 50, "height": 40}},
					{"pane_id": "w1:p2", "focused": false, "rect": map[string]any{"x": 50, "y": 0, "width": 50, "height": 40}},
				}
				splits = []map[string]any{{"id": "s1", "direction": "right", "ratio": 0.5, "rect": map[string]any{"x": 0, "y": 0, "width": 100, "height": 40}}}
			}
			return map[string]any{"layout": map[string]any{
				"workspace_id": "w1", "tab_id": "w1:t1", "focused_pane_id": "w1:p1",
				"area":  map[string]any{"x": 0, "y": 0, "width": 100, "height": 40},
				"panes": panes, "splits": splits,
			}}
		case "pane.split":
			split.Store(true)
			return map[string]any{"pane": map[string]any{"pane_id": "w1:p2"}}
		}
		return nil
	})
	a := New(Config{Socket: sock, SourceID: "src"})
	defer a.Close()
	s := core.Session{ID: "w1:p1", Workspace: "w1", Tab: "w1:t1"}
	if _, err := a.Layout(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Layout(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if layouts.Load() != 1 {
		t.Fatalf("layout reads = %d in the cache window, want 1", layouts.Load())
	}
	if _, err := a.SplitPane(context.Background(), s, 0); err != nil {
		t.Fatal(err)
	}
	got, err := a.Layout(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if layouts.Load() != 2 || len(got.Splits) != 1 || len(got.Panes) != 2 {
		t.Fatalf("after split: reads=%d layout=%+v", layouts.Load(), got)
	}
}

// With metadata-aware fetches, a remote transcript mirror is not re-read over
// SSH on every rapid switch, and a later check passes the known mtime so an
// unchanged large file does not need hashing again.
func TestRemoteMirrorCoalescesRapidRevisitsAndPassesKnownMtime(t *testing.T) {
	prev := remoteMirrorFreshFor
	t.Cleanup(func() { remoteMirrorFreshFor = prev })
	const remotePath = "/home/remote/.pi/agent/sessions/work/s.jsonl"
	line1 := `{"type":"session","version":3,"id":"s","timestamp":"2026-01-02T10:00:00Z","cwd":"/work"}` + "\n"
	line2 := `{"type":"message","id":"u1","parentId":null,"timestamp":"2026-01-02T10:00:01Z","message":{"role":"user","content":"one"}}` + "\n"
	content := []byte(line1 + line2)
	var mu sync.Mutex
	mod := int64(100)
	fetches := 0
	var knownMods []int64
	sock := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		if method == "pane.list" {
			return map[string]any{"panes": []map[string]any{{
				"pane_id": "w1:p1", "agent": "pi", "workspace_id": "w1",
				"agent_session": map[string]any{"source": "herdr:pi", "agent": "pi", "kind": "path", "value": remotePath},
			}}}
		}
		return nil
	})
	a := New(Config{
		SourceID: "remote",
		Dial:     func(ctx context.Context) (net.Conn, error) { return net.Dial("unix", sock) },
		FetchFileMeta: func(_ context.Context, path string, offset int64, prefixHash string, known int64, dst io.Writer) (int64, int64, string, error) {
			mu.Lock()
			defer mu.Unlock()
			fetches++
			knownMods = append(knownMods, known)
			if offset < int64(len(content)) {
				if _, err := dst.Write(content[offset:]); err != nil {
					return 0, 0, "", err
				}
			}
			prefix := "-"
			if offset > 0 && offset <= int64(len(content)) {
				sum := sha256.Sum256(content[:offset])
				prefix = hex.EncodeToString(sum[:])
			}
			return int64(len(content)), mod, prefix, nil
		},
	})
	defer a.Close()
	evs, err := a.Transcript(context.Background(), "w1:p1", 0)
	if err != nil || len(evs) != 1 || evs[0].Text != "one" {
		t.Fatalf("first transcript = %+v, err=%v", evs, err)
	}
	// A quick revisit is served from the mirror without another SSH fetch.
	if _, err := a.Transcript(context.Background(), "w1:p1", 0); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if fetches != 1 {
		t.Fatalf("rapid revisit fetched %d times, want 1", fetches)
	}
	// Past the freshness window a changed file is fetched, passing the last
	// mtime and resuming from the copied size.
	remoteMirrorFreshFor = 0
	content = append(content, []byte(`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-01-02T10:00:02Z","message":{"role":"assistant","content":"answer"}}`+"\n")...)
	mod++
	mu.Unlock()
	evs, err = a.Transcript(context.Background(), "w1:p1", 0)
	if err != nil || len(evs) != 2 || evs[1].Text != "answer" {
		t.Fatalf("appended transcript = %+v, err=%v", evs, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if fetches != 2 || len(knownMods) != 2 || knownMods[0] != -1 || knownMods[1] != 100 {
		t.Fatalf("fetch metadata = %v (fetches=%d), want first -1 then known mtime 100", knownMods, fetches)
	}
}

// A screen-backed transcript read (used over a relay, or when no session file
// is available) is cached like the styled terminal screen, so flipping back to
// an agent does not re-fetch the same pane text. A status or topology change
// drops the pane's entry.
func TestPlainScreenSnapshotIsCachedBriefly(t *testing.T) {
	prev := screenCacheTTL
	t.Cleanup(func() { screenCacheTTL = prev })
	var reads atomic.Int32
	sock := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		if method == "pane.read" {
			reads.Add(1)
			return map[string]any{"read": map[string]any{
				"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1",
				"format": "text", "text": "prompt " + string(rune('0'+reads.Load())),
			}}
		}
		return nil
	})
	a := New(Config{Socket: sock, SourceID: "src"})
	defer a.Close()
	first, _, err := a.readPane(context.Background(), "w1:p1")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := a.readPane(context.Background(), "w1:p1")
	if err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 1 || first != second {
		t.Fatalf("plain reads = %d, want one cached read; %q vs %q", reads.Load(), first, second)
	}
	a.forgetScreen("w1:p1")
	third, _, err := a.readPane(context.Background(), "w1:p1")
	if err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 2 || third == second {
		t.Fatalf("forgotten screen stayed cached: %q (reads=%d)", third, reads.Load())
	}
}
