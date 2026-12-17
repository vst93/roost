package app

import (
	"github.com/egoist/mygo/style"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"reflect"
	"strings"
	"testing"
)

func findFixtureEntries() []core.Event {
	return []core.Event{{ID: "1", Kind: core.EventMessage, Role: core.RoleUser, Text: "Needle needle NEEDLE"}, {ID: "2", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "needle, 中文 ÉCOLE"}, {ID: "3", Kind: core.EventThinking, Role: core.RoleAssistant, Text: "Needle reasoning"}, {ID: "4", Kind: core.EventTool, Role: core.RoleTool, Title: "Needle title", Text: "result", Tool: "ReadFile"}, {ID: "5", Kind: core.EventNotice, Role: core.RoleSystem, Text: "NEEDLE notice"}, {ID: "6", Kind: core.EventError, Text: "needle failure"}, {ID: "7", Kind: core.EventMessage, Role: core.RoleSystem, Text: "needle metadata"}, {ID: "8", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "[a.*] literal, no regex"}}
}
func TestFindSpansHighlightLiteralMatchesAndPreserveText(t *testing.T) {
	a := &App{}
	a.initSignals()
	a.searching.Set(true)
	a.initSignals()
	a.query.Set("needle")
	a.transcript.Set(findFixtureEntries())
	spans := a.findSpans("Needle needle 中文")
	var got strings.Builder
	matches := 0
	for _, span := range spans {
		got.WriteString(span.Text)
		r := style.Resolve(span.Style)
		if r.Background().A != 0 {
			matches++
			if r.Background() != style.Hex("#ffd60a") || r.TextColor() != style.Hex("#1c1c1e") {
				t.Fatalf("highlight colors = %v on %v", r.TextColor(), r.Background())
			}
		}
	}
	if got.String() != "Needle needle 中文" || matches != 2 {
		t.Fatalf("spans reconstructed %q with %d highlights", got.String(), matches)
	}
	a.findOptions.matchCase.Set(true)
	spans = a.findSpans("Needle needle")
	matches = 0
	for _, span := range spans {
		if style.Resolve(span.Style).Background().A != 0 {
			matches++
		}
	}
	if matches != 1 {
		t.Fatalf("case sensitive highlighting found %d matches, want 1", matches)
	}
	a.query.Set("i")
	a.findOptions.scope.Set(findAll)
	a.findOptions.matchCase.Set(false)
	spans = a.findSpans("İ i")
	got.Reset()
	matches = 0
	for _, span := range spans {
		got.WriteString(span.Text)
		if style.Resolve(span.Style).Background().A != 0 {
			matches++
		}
	}
	if got.String() != "İ i" || matches != 2 {
		t.Fatalf("unicode fold reconstructed %q with %d matches", got.String(), matches)
	}
}
func TestFindMarkdownHighlightPreservesFormattingAndSkipsCode(t *testing.T) {
	source := "# Needle\n\n**needle** and `needle`\n\n```go\nneedle\n```\n"
	got := markMarkdownText(source, "needle", false)
	if strings.Count(got, "<mark>") != 2 || !strings.Contains(got, "# <mark>Needle</mark>") || !strings.Contains(got, "**<mark>needle</mark>**") {
		t.Fatalf("Markdown highlights lost formatting or skipped text: %q", got)
	}
	if strings.Contains(got, "`<mark>") || strings.Contains(got, "```go\n<mark>") {
		t.Fatalf("search markup was inserted into code: %q", got)
	}
}
func TestFindOptionsScopeCaseAndLiteralCounts(t *testing.T) {
	a := &App{}
	a.initSignals()
	a.searching.Set(true)
	a.initSignals()
	a.query.Set(" needle ")
	a.transcript.Set(findFixtureEntries())
	cases := []struct {
		scope     findScope
		matchCase bool
		want      []int
	}{{findAll, false, []int{0, 1, 2, 3, 4, 5, 6}}, {findUser, false, []int{0}}, {findAssistant, false, []int{1}}, {findTools, false, []int{2, 3}}, {findAll, true, []int{0, 1, 5, 6}}, {findTools, true, nil}}
	for _, tc := range cases {
		a.findOptions.scope.Set(tc.scope)
		a.findOptions.matchCase.Set(tc.matchCase)
		a.reindexFind()
		if !reflect.DeepEqual(a.findMatches, tc.want) {
			t.Fatalf("%+v got %v", tc, a.findMatches)
		}
	}
	for _, tc := range []struct {
		q    string
		want []int
	}{{"école", []int{1}}, {"中文", []int{1}}, {"[a.*]", []int{7}}, {"ReadFile", []int{3}}, {"    ", nil}, {"NOT THERE", nil}} {
		a.query.Set(tc.q)
		a.findOptions.scope.Set(findAll)
		a.findOptions.matchCase.Set(false)
		a.reindexFind()
		if !reflect.DeepEqual(a.findMatches, tc.want) {
			t.Fatalf("literal %q got %v", tc.q, a.findMatches)
		}
	}
}
func TestFindOptionsNavigationSnapshotAndIsolation(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	k := core.SessionKey{Source: "H", ID: "same"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.composer.Set("UNSAVED EDITOR")
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "SAVED DRAFT"
		s.Queue = []string{"UNKNOWN"}
		s.QueuePaused = true
		s.QueueSending = true
		s.QueueWait = true
	}); err != nil {
		t.Fatal(err)
	}
	before := a.local.All()
	a.transcript.Set(findFixtureEntries())
	a.preview.Set(&core.Event{ID: "preview", Kind: core.EventMessage, Text: "PREVIEW ONLY needle", Streaming: true})
	a.openFind()
	a.query.Set("needle")
	a.reindexFind()
	a.stepFind(1)
	if a.findID != "1" || a.findIndex != 0 || a.following.Get() || a.list != nil {
		t.Fatal("first explicit match", a.findID)
	}
	list := a.list
	a.findTarget = &resultFind{key: k, query: "needle", event: "4"}
	a.setFindOptions(findTools, false)
	if a.findID != "" || a.findIndex != -1 || a.findTarget != nil || !reflect.DeepEqual(list, a.list) || len(a.folded) != 0 {
		t.Fatal("option change navigated")
	}
	a.finishResultFind()
	if a.findID != "" {
		t.Fatal("late jump survived")
	}
	a.stepFind(-1)
	if a.findID != "4" || !a.folded["4"] || a.findIndex != 1 {
		t.Fatal("tool navigation")
	}
	a.stepFind(1)
	if a.findID != "3" || !a.folded["3"] || a.findIndex != 0 {
		t.Fatal("reasoning wrap")
	}
	list = a.list
	a.transcript.Set(append([]core.Event{{ID: "new", Kind: core.EventTool, Text: "needle"}}, a.transcript.Get()...))
	a.reindexFind()
	if a.findID != "3" || a.findIndex != 1 || !reflect.DeepEqual(list, a.list) {
		t.Fatal("snapshot moved selection")
	}
	a.query.Set("PREVIEW ONLY")
	a.reindexFind()
	if len(a.findMatches) != 0 {
		t.Fatal("preview was searched")
	}
	if !reflect.DeepEqual(before, a.local.All()) || a.composer.Get() != "UNSAVED EDITOR" || a.selected.Get() != k {
		t.Fatal("local state/target changed")
	}
	a.closeFind()
	a.openFind()
	if a.findOptions.scope.Get() != findAll || a.findOptions.matchCase.Get() || a.query.Get() != "" || a.findTarget != nil {
		t.Fatal("options leaked across close")
	}
}
func TestFindOptionsResultDefaultsExactFallbackAndCancelledIntent(t *testing.T) {
	k := core.SessionKey{Source: "J", ID: "same"}
	a := &App{}
	a.initSignals()
	a.searching.Set(true)
	a.initSignals()
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.transcript.Set(findFixtureEntries())
	a.findOptions.scope.Set(findUser)
	a.findOptions.matchCase.Set(true)
	a.beginResultFind(k, "needle", "4")
	if a.findOptions.scope.Get() != findAll || a.findOptions.matchCase.Get() || a.findID != "4" || a.findIndex != 3 || !a.folded["4"] {
		t.Fatal("global result inherited options")
	}
	a.beginResultFind(k, "semantic", "4")
	if a.findID != "4" || a.findNotice != "search.exactResult" {
		t.Fatal("exact ID precedence lost")
	}
	a.beginResultFind(k, "needle", "missing")
	if a.findID != "1" || a.findNotice != "search.resultFallback" {
		t.Fatal("text fallback lost")
	}
	a.loading.Set(true)
	a.beginResultFind(k, "needle", "4")
	a.setFindOptions(findAssistant, false)
	a.loading.Set(false)
	a.finishResultFind()
	if a.findID != "" || a.findNotice != "" || !reflect.DeepEqual(a.findMatches, []int{1}) {
		t.Fatal("changed intent navigated")
	}
	a.closeFind()
	a.setFindOptions(findUser, true)
	if a.findOptions.scope.Get() != findAll || a.findOptions.matchCase.Get() {
		t.Fatal("closed action changed options")
	}
	a.openFind()
	a.setFindOptions(99, false)
	if a.findOptions.scope.Get() != findAll || a.findOptions.matchCase.Get() {
		t.Fatal("invalid scope broadened")
	}
}
func TestFindOptionsTranslations(t *testing.T) {
	defer i18n.Set(i18n.EN)
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		if findAll.String() != S("search.scopeAll") || findTools.String() != S("search.scopeTools") || findScope(99).String() != "" {
			t.Fatal("unlocalized scope value")
		}
		for _, key := range []string{"search.scope", "search.scopeAll", "search.scopeUser", "search.scopeAssistant", "search.scopeTools", "search.matchCase", "search.messages", "search.current"} {
			if S(key) == key {
				t.Fatal("missing", key)
			}
		}
	}
}
