package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// Saved history rows are read-only archives already; they carry no lock mark
// on every row.
func TestHistoryRowsHaveNoReadOnlyLock(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	body := `{"type":"session","id":"s","version":3}
{"type":"message","id":"a","parentId":"","message":{"role":"user","content":"hello"}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	src := core.Source{ID: "pi-local", Kind: core.KindPi, Name: "Pi"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) {
		return history.New(history.Config{Kind: history.Pi, Root: dir, SourceID: src.ID}), nil
	})
	waitConnState(t, a, src.ID, client.StateConnected)
	waitSessions(t, a)
	a.setInventory(inventoryHistory)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	found := false
	for _, n := range tt.AccessAll() {
		if n.Name == S("settings.readonly") {
			t.Fatalf("a history row drew the read-only lock: %+v", n)
		}
		if n.Role == ui.RoleButton && strings.Contains(n.Name, "hello") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the history row is missing: %v", tt.Texts())
	}
}

// The History inventory reads DSH's session store through the same adapter
// registry as Pi, Codex and Claude.
func TestDSHHistorySourceListsAndOpens(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	root := t.TempDir()
	dir := filepath.Join(root, "sessions", "--work-app--", "sess-dsh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "session.v2.jsonl")
	body := `{"type":"session","version":2,"id":"sess-dsh","cwd":"/work/app"}
{"type":"session/title","data":{"title":"DSH history row"}}
{"type":"user/message","data":{"source":{"kind":"user"},"content":"hello dsh"}}
{"type":"assistant/message","data":{"message":{"source":{"provider":"deepseek","model":"deepseek-chat"},"content":[{"type":"output_text","text":"hi"}]}}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	src := core.Source{ID: "dsh-local", Kind: core.KindDSH, Name: "DSH"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) {
		return history.New(history.Config{Kind: history.DSH, Root: root, SourceID: src.ID}), nil
	})
	waitConnState(t, a, src.ID, client.StateConnected)
	waitSessions(t, a)
	a.setInventory(inventoryHistory)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("DSH history row") {
		t.Fatalf("DSH history row missing: %v", tt.Texts())
	}
	a.open(core.SessionKey{Source: src.ID, ID: path})
	waitLoad(t, a)
	tt.Frame()
	if !tt.HasText("hello dsh") || !tt.HasText("hi") {
		t.Fatalf("DSH transcript missing: %v", tt.Texts())
	}
}
