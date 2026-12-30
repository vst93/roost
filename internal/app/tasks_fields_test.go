package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTaskSuggestionsKeyboard(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	branch := ui.NewSignal("")
	tt := ui.NewTester(func() {
		a.taskSuggestions(branch, func() []string {
			return []string{"main", "fix/Docs", "feature/docs"}
		}).Label("Branch")
	}, 400, 320)
	if err := tt.Focus("Branch"); err != nil {
		t.Fatal(err)
	}
	tt.Type("DO")
	if tt.HasText("main") || !tt.HasText("fix/Docs") || !tt.HasText("feature/docs") {
		t.Fatalf("typing DO shows %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if branch.Peek() != "DO" || tt.HasText("fix/Docs") || tt.HasText("feature/docs") {
		t.Fatalf("Escape: branch = %q, texts = %q", branch.Peek(), tt.Texts())
	}
	tt.Type("c")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	if branch.Peek() != "feature/docs" || tt.HasText("fix/Docs") {
		t.Fatalf("Enter: branch = %q, texts = %q", branch.Peek(), tt.Texts())
	}
	checkTaskFieldBindings(t, tt)
}

func TestTaskSelectKeyboard(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	value := ui.NewSignal("2")
	const label = "tasks.space.concurrency"
	tt := ui.NewTester(func() {
		a.taskSelect(label, value, func() []string { return []string{"1", "2", "3"} })
	}, 400, 320)
	if err := tt.Focus(S(label)); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyDown)
	if !tt.HasText("3") || value.Peek() != "2" {
		t.Fatalf("Down: value = %q, texts = %q", value.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if tt.HasText("3") || value.Peek() != "2" {
		t.Fatalf("Escape: value = %q, texts = %q", value.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	if value.Peek() != "3" || !tt.HasText("3") || tt.HasText("2") {
		t.Fatalf("Enter: value = %q, texts = %q", value.Peek(), tt.Texts())
	}
	checkTaskFieldBindings(t, tt)
}

func checkTaskFieldBindings(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if reads, effects := tt.Untracked(), tt.StaticEffects(); len(reads)+len(effects) != 0 {
		t.Errorf("untracked reads = %v, static effects = %v", reads, effects)
	}
}
