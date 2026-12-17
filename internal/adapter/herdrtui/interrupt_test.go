package herdrtui

import (
	"context"
	"encoding/json"
	"testing"
)

// Interrupt sends Escape: pi, Claude Code and Codex abort the turn on Escape,
// while Ctrl+C clears input or exits in some of them.
func TestInterruptSendsEscape(t *testing.T) {
	got := make(chan []string, 1)
	path := fakeHerdrSocket(t, func(method string, params json.RawMessage) any {
		if method == "pane.send_input" {
			var p struct {
				Keys []string `json:"keys"`
			}
			_ = json.Unmarshal(params, &p)
			got <- p.Keys
			return map[string]any{"type": "ok"}
		}
		return nil
	})
	a := New(Config{Socket: path, SourceID: "tui"})
	t.Cleanup(func() { a.Close() })
	if err := a.Interrupt(context.Background(), "w1:p1"); err != nil {
		t.Fatal(err)
	}
	keys := <-got
	if len(keys) != 1 || keys[0] != "esc" {
		t.Errorf("interrupt keys = %v, want [esc]", keys)
	}
}
