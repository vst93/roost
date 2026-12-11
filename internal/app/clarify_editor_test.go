package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"reflect"
	"testing"
)

func TestClarifySubmitOnlyExplicitChords(t *testing.T) {
	for _, tc := range // first focusable widget is the free-text answer, not its label
	// Incomplete multi-question shortcut keeps the exact current text, no send.
	[]struct {
		mods ui.Modifiers
		want bool
	}{{0, false}, {ui.Shift, false}, {ui.Ctrl, true}, {ui.Cmd, true}, {ui.Alt, false}, {ui.Ctrl | ui.Shift, false}, {ui.Cmd | ui.Shift, false}, {ui.Ctrl | ui.Alt, false}, {ui.Ctrl | ui.Cmd, ui.Ctrl == ui.Cmd}} {
		if clarifySubmit(ui.KeyEnter, tc.mods) != tc.want || clarifySubmit(ui.KeyEscape, tc.mods) {
			t.Fatal("chord", tc.mods)
		}
	}
}
func TestClarifyEditorNewlinesExactTextAndNoPlainEnterSend(t *testing.T) {
	a := focusTestApp(t)
	ask := formRequest(a)
	seedRequest(a, ask)
	f := a.bindAnswerForm(ask)
	field := askFieldKey(ask.Key(), "branch")
	a.askField(field).Set("  first line")
	before := a.local.All()
	tt := ui.NewTester(func() {
		a.askCard(ask)
	}, 520, 460)
	tt.Frame()
	if err := tt.Click("Which branch?"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyEnd)
	tt.Key(0, ui.KeyEnter)
	tt.Type("  second line")
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type("third")
	tt.Frame()
	if a.askField(field).Get() != "  first line\n  second line\nthird" || len(a.answers) != 0 || a.answerForms[ask.Key()] != f || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("newline sent/trimmed/state changed", a.askField(field).Get())
	}
	multi := copyRequest(ask)
	multi.Questions = append(multi.Questions, core.AskQ{ID: "other", Question: "Other?"})
	seedRequest(a, multi)
	f.confirm = true
	a.renewAnswerForm(f, multi)
	f = a.answerForms[ask.Key()]
	a.submitClarify(multi, f, "branch", "  preserved\n\n  indent\n")
	if a.askField(field).Get() != "  preserved\n\n  indent\n" || len(a.answers) != 0 {
		t.Fatal("incomplete submitted or trimmed")
	}
}
func TestClarifyEditorStaleModalWrongTargetAndBusyGuards(t *testing.T) {
	a := focusTestApp(t)
	ask := formRequest(a)
	seedRequest(a, ask)
	f := a.bindAnswerForm(ask)
	field := askFieldKey(ask.Key(), "branch")
	a.askField(field).Set("KEEP")
	for _, block := range []func(){func() {
		f.stale = true
	}, func() {
		a.requestPanel = &requestPanel{}
	}, func() {
		a.hasSel.Set(false)
	}, func() {
		a.answers = map[core.AskKey]*answerState{ask.Key(): {busy: true}}
	}} {
		block()
		a.submitClarify(ask, f, "branch", "BAD")
		if a.askField(field).Get() != "KEEP" {
			t.Fatal("guard let input mutate")
		}
		f.stale = false
		a.requestPanel = nil
		a.hasSel.Set(true)
		a.answers = nil
	}
	a.submitClarify(ask, &answerForm{ask: ask}, "branch", "BAD")
	a.submitClarify(ask, f, "missing", "BAD")
	other := copyRequest(ask)
	other.Source = "J"
	a.submitClarify(other, f, "branch", "BAD")
	if a.askField(field).Get() != "KEEP" || len(a.answers) != 0 {
		t.Fatal("stale owner/unknown field/cross-source escaped")
	}
	changed := copyRequest(ask)
	changed.Title = "new"
	seedRequest(a, changed)
	a.submitClarify(ask, f, "branch", "BAD")
	if a.askField(field).Get() != "KEEP" || len(a.answers) != 0 {
		t.Fatal("changed request escaped")
	}
}
