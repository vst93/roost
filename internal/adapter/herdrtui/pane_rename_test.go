package herdrtui

import (
	"encoding/json"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestRenamePaneUsesHerdrLabelAndClear(t *testing.T) {
	var calls []map[string]any
	sock := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		if method == "pane.rename" {
			var p map[string]any
			if err := json.Unmarshal(params, &p); err != nil {
				t.Error(err)
			}
			calls = append(calls, p)
		}
		return struct{}{}
	})
	a := New(Config{Socket: sock, SourceID: "src"})
	defer a.Close()
	s := core.Session{ID: "w1:p1", Workspace: "w1", Tab: "w1:t1"}
	label := "  Build server  "
	if err := a.RenamePane(t.Context(), s, &label); err != nil {
		t.Fatal(err)
	}
	if err := a.RenamePane(t.Context(), s, nil); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("pane.rename calls = %d, want 2", len(calls))
	}
	if calls[0]["pane_id"] != "w1:p1" || calls[0]["label"] != "Build server" {
		t.Fatalf("rename params = %v", calls[0])
	}
	value, present := calls[1]["label"]
	if !present || value != nil {
		t.Fatalf("clear params = %v, want explicit null label", calls[1])
	}
	if _, ok := calls[1]["pane_id"]; !ok {
		t.Fatalf("clear lost pane id: %v", calls[1])
	}
	if err := a.RenamePane(t.Context(), core.Session{}, nil); err == nil {
		t.Fatal("empty pane id was accepted")
	}
}
