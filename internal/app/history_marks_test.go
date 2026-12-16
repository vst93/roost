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
