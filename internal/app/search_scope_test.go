package app

import (
	"context"
	"errors"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"reflect"
	"testing"
	"time"
)

type scopeSearchFixture struct{ testFixture }

func (scopeSearchFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSearch
}
func (scopeSearchFixture) Search(context.Context, string, int) ([]core. // Completion tests are synchronous: do not launch a real async query merely
	// to race an expected callback against the headless test's UI state.
	SearchHit, error) {
	panic("metadata-only scope must never call transcript search")
}
func searchScopeTestApp(t *testing.T) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	for _, id := range []core.SourceID{"A", "B"} {
		a.client.Add(t.Context(), core.Source{ID: id, Kind: core.KindHermes, Name: "Same name"}, func(core.Source) (adapter.Adapter, error) {
			return scopeSearchFixture{}, nil
		})
	}
	a.client.Add(t.Context(), core.Source{ID: "R", Kind: core.KindClaude}, func(core.Source) (adapter.Adapter, error) {
		return testFixture{}, nil
	})
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 9 && time.Now().Before(until) {
		waitTickOf(a)
	}
	if len(a.client.Sessions()) != 9 {
		t.Fatal("missing fixture")
	}
	s := a.settings.Get()
	for _, conn := range a.client.Conns() {
		s.Sources = append(s.Sources, conn.Source)
	}
	s.Sources = append(s.Sources, core.Source{ID: "disabled", Name: "Same name", Kind: core.KindHermes})
	s.Access = map[core.SourceID]store.SourceAccess{"disabled": {Disabled: true}}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	return a
}
func TestPaletteScopeMetadataDoesNotSearchOrChangeDraft(t *testing.T) {
	a := searchScopeTestApp(t)
	k := core.SessionKey{Source: "B", ID: "recent"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.composer.Set("CURRENT")
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "CURRENT"
		s.Queue = []string{"UNKNOWN"}
		s.QueueSending = true
		s.QueuePaused = true
	})
	before := a.local.All()
	a.openPalette()
	a.palette.query.Set("recent")
	a.setPaletteScope("A", true)
	if len(a.palette.hits) != 1 || a.palette.hits[0].session.Source != "A" || a.palette.hits[0].body || a.palette.searching {
		t.Fatal("local scope mismatch")
	}
	a.palette.query.Set("same name")
	a.setPaletteScope("", true)
	if len(a.palette.hits) != 6 {
		t.Fatal("source name metadata mismatch", len(a.palette.hits))
	}
	a.palette.query.Set("need")
	a.setPaletteScope("R", false)
	if len(a.palette.hits) != 1 || a.palette.searching {
		t.Fatal("read-only metadata fallback")
	}
	a.setPaletteScope("disabled", false)
	if len(a.palette.hits) != 0 || a.palette.searching {
		t.Fatal("disabled silently broadened")
	}
	a.setPaletteScope("removed", false)
	if len(a.palette.hits) != 0 {
		t.Fatal("missing scope broadened")
	}
	a.send()
	if a.selected.Get() != k || a.composer.Get() != "CURRENT" || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("search changed current target/draft")
	}
	a.closePalette()
	a.openPalette()
	if a.palette.source.Get() != "" || a.palette.metadataOnly.Get() {
		t.Fatal("scope hidden on next open")
	}
}
func TestPaletteScopeCoverageAndCancelledCompletion(t *testing.T) {
	a := searchScopeTestApp(t)
	a.openPalette()
	if available, total := a.paletteCoverage(); available != 2 || total != 4 {
		t.Fatal("coverage", available, total)
	}
	a.palette.source.Set("disabled")
	if available, total := a.paletteCoverage(); available != 0 || total != 1 {
		t.Fatal("disabled coverage")
	}
	a.palette.source.Set("A")
	a.palette.metadataOnly.Set(true)
	a.palette.query.Set("recent")
	a.searchAll(a.palette.query.Get())
	seq := a.palette.seq
	called := false
	a.palette.cancel = func() {
		called = true
	}
	a.setPaletteScope("B", true)
	if !called || a.palette.seq <= seq {
		t.Fatal("scope change did not cancel/version")
	}
	before := append([]paletteHit(nil), a.palette.hits...)
	hits := []core.SearchHit{{Session: "A\x00recent", Event: "4", Snippet: "late result"}}
	a.finishPaletteSearch(a.client, seq, "A", hits, nil)
	if !reflect.DeepEqual(before, a.palette.hits) {
		t.Fatal("late scope result merged")
	}
	a.palette.metadataOnly.Set(false)
	a.palette.source.Set("A")
	a.palette.hits = []paletteHit{{session: core.SessionKey{Source: "A", ID: "recent"}}}
	a.palette.choice = 0
	hits = append(hits, core.SearchHit{Session: "A\x00recent", Event: "10"}, core.SearchHit{Session: "A\x00recent", Event: "4"}, core.SearchHit{Session: "B\x00recent", Event: "4"})
	a.finishPaletteSearch(a.client, a.palette.seq, "A", hits, errors.New("PRIVATE PROVIDER URL TOKEN"))
	if len(a.palette.hits) != 3 || a.palette.choice != 0 || a.palette.err == nil || a.palette.hits[2].event != "10" {
		t.Fatal("dedupe/selection/partial error regression")
	}
	tt := ui.NewTester(a.paletteView, 520, 460)
	tt.Frame()
	if tt.HasText("PRIVATE PROVIDER URL TOKEN") || !tt.HasText(S("palette.failureHint")) {
		t.Fatal("raw search failure leaked or missing safe guidance")
	}
	a.closePalette()
	a.finishPaletteSearch(a.client, seq, "A", hits, nil)
	if a.palette.open || len(a.palette.hits) != 0 {
		t.Fatal("closed palette accepted results")
	}
}
