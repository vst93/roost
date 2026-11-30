package app

import (
	"errors"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
)

func formRequest(a *App) core.Ask {
	ask := fixtureRequest(a.selected.Source, a.selected.ID, "form")
	ask.Questions[0].Options = nil
	return ask
}
func TestAnswerFormsChangedRetainReadOnlyInputsAndRequireNewIntent(t *testing.T) {
	a := focusTestApp(t)
	ask := formRequest(a)
	seedRequest(a, ask)
	f := a.bindAnswerForm(ask)
	field := askFieldKey(ask.Key(), "branch")
	*a.askField(field) = "OLD UNSENT ANSWER"
	a.syncAskDrafts()
	before := a.local.All()
	newer := copyRequest(ask)
	newer.Questions[0].Question = "A different question?"
	seedRequest(a, newer)
	if !f.stale || *a.askField(field) != "OLD UNSENT ANSWER" {
		t.Fatal("notice rebound old answer")
	}
	a.answerAsk(ask, "", map[string]string{"branch": "old"}, "")
	a.answerAsk(newer, "", map[string]string{"branch": "old"}, "")
	if len(a.answers) != 0 {
		t.Fatal("stale action entered transport")
	}
	tt := ui.NewTester(func(c *ui.Context) { a.askCard(c, newer) }, 520, 460)
	tt.Frame()
	if !tt.HasText(S("ask.changed")) || !tt.HasText("Which branch?") {
		t.Fatal("old form not labelled")
	}
	if err := tt.Click("Which branch?"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("REPLACED")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if *a.askField(field) != "OLD UNSENT ANSWER" || len(a.answers) != 0 {
		t.Fatal("stale input editable/submitted")
	}
	seedRequest(a, ask)
	a.bindAnswerForm(ask)
	if !f.stale {
		t.Fatal("same content rearmed old form")
	}
	seedRequest(a, newer)
	a.renewAnswerForm(f, newer)
	if a.answerForms[ask.Key()] != f {
		t.Fatal("unconfirmed discard")
	}
	f.confirm = true
	st := &answerState{busy: true}
	a.answers = map[core.AskKey]*answerState{ask.Key(): st}
	a.renewAnswerForm(f, newer)
	if a.answerForms[ask.Key()] != f {
		t.Fatal("busy form replaced")
	}
	st.busy = false
	a.renewAnswerForm(f, newer)
	if a.answerForms[ask.Key()] == f || a.answerForms[ask.Key()].stale || *a.askField(field) != "" || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("renewal reused input or changed local state")
	}
	a.renewAnswerForm(f, newer)
	if *a.askField(field) != "" {
		t.Fatal("old confirmation acted")
	}
}
func TestAnswerFormsLateResultsCannotRetireOrAnnotateReplacement(t *testing.T) {
	a := focusTestApp(t)
	ask := formRequest(a)
	seedRequest(a, ask)
	f := a.bindAnswerForm(ask)
	st := &answerState{busy: true}
	a.answers = map[core.AskKey]*answerState{ask.Key(): st}
	newer := copyRequest(ask)
	newer.Title = "Revised"
	seedRequest(a, newer)
	a.finishAnswer(a.client, f, st, ask, nil)
	if !a.client.AskMatches(newer) || !f.stale || st.busy {
		t.Fatal("late success damaged replacement")
	}
	seedRequest(a, ask) // an observed change cannot be undone by identical content
	a.finishAnswer(a.client, f, st, ask, nil)
	if !a.client.AskMatches(ask) {
		t.Fatal("late success retired same-text replacement")
	}
	seedRequest(a, newer)
	f.confirm = true
	a.renewAnswerForm(f, newer)
	replacement := a.answerForms[ask.Key()]
	field := askFieldKey(ask.Key(), "branch")
	*a.askField(field) = "NEW INPUT"
	a.finishAnswer(a.client, f, st, ask, errors.New("PRIVATE OLD ERROR"))
	if a.answerForms[ask.Key()] != replacement || *a.askField(field) != "NEW INPUT" || a.answers[ask.Key()] != nil {
		t.Fatal("late error labelled new form")
	}
	// A delayed UI AskDone callback cannot clear an already-present replacement.
	// This is the UI half only — the client still holds the replacement — so it
	// goes through onNotice (queued for the frame's goroutine, as behind a
	// window) rather than through Apply, which would retire it at the source.
	a.onNotice(core.Notice{Source: ask.Source, Session: ask.Session, AskDone: ask.ID})
	a.drainPending()
	if a.answerForms[ask.Key()] != replacement || *a.askField(field) != "NEW INPUT" || !replacement.stale {
		t.Fatal("queued old notice cleared or rearmed replacement")
	}
	replacement.confirm = true
	a.renewAnswerForm(replacement, newer)
	replacement = a.answerForms[ask.Key()]
	newState := &answerState{busy: true}
	a.answers[ask.Key()] = newState
	a.finishAnswer(a.client, replacement, newState, newer, nil)
	if a.client.AskMatches(newer) || a.answerForms[ask.Key()] != nil || a.askHolders[field] != nil {
		t.Fatal("matching success not cleared")
	}
}
func TestAnswerFormsSecretsCrossSessionAndModalIsolation(t *testing.T) {
	a := focusTestApp(t)
	ask := formRequest(a)
	ask.Kind = core.AskSecret
	ask.Secret = true
	ask.Questions = nil
	seedRequest(a, ask)
	f := a.bindAnswerForm(ask)
	field := askFieldKey(ask.Key(), "secret")
	*a.askField(field) = "ISOLATED SECRET INPUT"
	j := copyRequest(ask)
	j.Source = "J"
	seedRequest(a, j)
	jf := a.bindAnswerForm(j)
	jfield := askFieldKey(j.Key(), "secret")
	*a.askField(jfield) = "OTHER INPUT"
	newer := copyRequest(ask)
	newer.Session = "pin"
	seedRequest(a, newer)
	a.bindAnswerForm(newer)
	if !f.stale || jf.stale || *a.askField(field) != "ISOLATED SECRET INPUT" {
		t.Fatal("source/session isolation")
	}
	f.confirm = true
	a.renewAnswerForm(f, newer)
	if a.answerForms[ask.Key()] != f {
		t.Fatal("wrong selected target renewed")
	}
	a.selected = requestSession(newer)
	a.readingFocus = true
	a.renewAnswerForm(f, newer)
	a.readingFocus = false
	a.requestPanel = &requestPanel{}
	a.renewAnswerForm(f, newer)
	a.requestPanel = nil
	if a.answerForms[ask.Key()] != f {
		t.Fatal("hidden/modal renewed")
	}
	a.renewAnswerForm(f, newer)
	if *a.askField(field) != "" || *a.askField(jfield) != "OTHER INPUT" {
		t.Fatal("secret reused or other source cleared")
	}
	a.clearAsk(ask.Key())
	if a.answerForms[j.Key()] != jf {
		t.Fatal("clear crossed sources")
	}
}
func TestAnswerFormsSafeErrorAndSnapshotCopy(t *testing.T) {
	a := focusTestApp(t)
	ask := formRequest(a)
	seedRequest(a, ask)
	f := a.bindAnswerForm(ask)
	x := copyRequest(ask)
	x.Questions[0].Question = "External change"
	if f.ask.Questions[0].Question == x.Questions[0].Question {
		t.Fatal("aliased snapshot")
	}
	st := &answerState{busy: true}
	a.answers = map[core.AskKey]*answerState{ask.Key(): st}
	field := askFieldKey(ask.Key(), "branch")
	*a.askField(field) = "KEEP RETRY INPUT"
	a.finishAnswer(a.client, f, st, ask, errors.New("PRIVATE PROVIDER URL TOKEN"))
	if f.stale || st.busy || *a.askField(field) != "KEEP RETRY INPUT" {
		t.Fatal("failure lost matching form")
	}
	tt := ui.NewTester(func(c *ui.Context) { a.askCard(c, ask) }, 520, 460)
	tt.Frame()
	if tt.HasText("PRIVATE PROVIDER URL TOKEN") || !tt.HasText(S("ask.failed")) {
		t.Fatal("unsafe error text")
	}
	other := client.New()
	defer other.Close()
	a.finishAnswer(other, f, st, ask, nil)
	if !a.client.AskMatches(ask) {
		t.Fatal("old client result acted")
	}
	defer i18n.Set(i18n.EN)
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		for _, k := range []string{"ask.changed", "ask.previous", "ask.changedBusy", "ask.replaceConfirm", "ask.replace", "ask.reviewCurrent", "ask.failed"} {
			if S(k) == k {
				t.Fatal("missing translation", k)
			}
		}
	}
}

func TestAnswerFormsConfirmedUIReplacementDoesNotRecreateOldHolders(t *testing.T) {
	a := focusTestApp(t)
	ask := formRequest(a)
	seedRequest(a, ask)
	f := a.bindAnswerForm(ask)
	field := askFieldKey(ask.Key(), "branch")
	*a.askField(field) = "OLD MEMORY"
	newer := copyRequest(ask)
	newer.Title = "New prompt"
	seedRequest(a, newer)
	tt := ui.NewTester(func(c *ui.Context) { a.askCard(c, newer) }, 520, 460)
	tt.Frame()
	if err := tt.Click(S("ask.reviewCurrent")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(S("ask.replace")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.answerForms[ask.Key()] == f || *a.askField(field) != "" || a.requestReveal == nil || !reflect.DeepEqual(*a.requestReveal, newer) || len(a.answers) != 0 {
		t.Fatal("confirmation recreated old holders, omitted prompt reveal or answered")
	}
}
