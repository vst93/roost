package history

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func TestHostHandlerListsReadsAndValidatesRemoteHistory(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "saved.jsonl")
	body := `{"type":"session","id":"fixture"}
{"type":"message","message":{"role":"user","content":"remote question"}}
{"type":"message","message":{"role":"assistant","content":"remote answer"}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	h := NewHostHandler(HostHandlerConfig{Kinds: func() []Kind { return []Kind{Pi} }, Roots: map[Kind]string{Pi: root}})

	req := httptest.NewRequest(http.MethodGet, "/v1/history/list", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", w.Code, w.Body.String())
	}
	var listed struct{ Sessions []core.Session }
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || len(listed.Sessions) != 1 {
		t.Fatalf("list = %s (%v)", w.Body.String(), err)
	}
	s := listed.Sessions[0]
	if s.Agent != "pi" || s.Title != "remote question" || !s.ReadOnly {
		t.Fatalf("session = %+v", s)
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/history/transcript?agent=pi&id="+strings.ReplaceAll(path, "/", "%2F"), nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("transcript status = %d: %s", w.Code, w.Body.String())
	}
	var page adapter.TranscriptPage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Events) != 2 {
		t.Fatalf("page = %+v (%v)", page, err)
	}
	if page.Events[0].Text != "remote question" || page.Events[1].Text != "remote answer" {
		t.Fatalf("events = %+v", page.Events)
	}

	// A file outside the configured roots is refused even with a valid token.
	other := filepath.Join(t.TempDir(), "secret.jsonl")
	_ = os.WriteFile(other, []byte(`{"type":"session","id":"x"}`), 0o644)
	req = httptest.NewRequest(http.MethodGet, "/v1/history/transcript?agent=pi&id="+strings.ReplaceAll(other, "/", "%2F"), nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("outside root status = %d, want forbidden", w.Code)
	}
}

func TestProbeFileBuildsRemoteRowFromHeadAndTail(t *testing.T) {
	head := []byte(`{"type":"session_meta","payload":{"id":"11111111-1111-1111-1111-111111111111","cwd":"/work/app"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"remote codex"}]}}
`)
	tail := []byte(`{"type":"turn_context","payload":{"model":"gpt-5","effort":"high"}}
`)
	s, ok := ProbeFile(t.Context(), Codex, "/home/u/.codex/sessions/rollout-test.jsonl", time.Unix(10, 0), head, tail)
	if !ok {
		t.Fatal("probe rejected a valid codex rollout")
	}
	if s.Title != "remote codex" || s.Cwd != "/work/app" || s.Agent != "codex" || s.ThinkingEffort != "high" {
		t.Fatalf("session = %+v", s)
	}
	if _, ok := ProbeFile(t.Context(), Codex, "/x.jsonl", time.Unix(10, 0), []byte(`{"type":"session_meta","payload":{"thread_source":"subagent"}}`+"\n"), nil); ok {
		t.Fatal("probe kept a codex subagent rollout")
	}
}

func TestHostHandlerListLimitAndTotal(t *testing.T) {
	root := t.TempDir()
	mk := func(name, title string, mod int64) {
		p := filepath.Join(root, name)
		body := `{"type":"message","message":{"role":"user","content":"` + title + `"}}` + "\n"
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := time.Unix(mod, 0)
		if err := os.Chtimes(p, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	mk("a.jsonl", "first", 100)
	mk("b.jsonl", "second", 200)
	mk("c.jsonl", "third", 300)
	h := NewHostHandler(HostHandlerConfig{Kinds: func() []Kind { return []Kind{Pi} }, Roots: map[Kind]string{Pi: root}})

	req := httptest.NewRequest(http.MethodGet, "/v1/history/list?limit=2", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", w.Code, w.Body.String())
	}
	var listed struct {
		Sessions []core.Session `json:"sessions"`
		Total    int            `json:"total"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Sessions) != 2 || listed.Total != 3 {
		t.Fatalf("page = %d total = %d", len(listed.Sessions), listed.Total)
	}
	if listed.Sessions[0].Title != "third" || listed.Sessions[1].Title != "second" {
		t.Fatalf("sessions not newest first: %+v", listed.Sessions)
	}

	// Without a limit the whole listing is still returned, as older clients expect.
	req = httptest.NewRequest(http.MethodGet, "/v1/history/list", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	listed.Sessions, listed.Total = nil, 0
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Sessions) != 3 || listed.Total != 3 {
		t.Fatalf("full list = %d total = %d", len(listed.Sessions), listed.Total)
	}
}
