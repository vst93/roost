package app

import (
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/discovery"
	"github.com/vst93/roost/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestMatchingLocalSourcesUsesEndpointNotName(t *testing.T) {
	s := store.Settings{Sources: []core. // Fail the settings rename after the draft/queue safety write.
		// Now fail the local draft write itself; no settings/access write may occur.
		Source{{ID: "one", Kind: core.KindHermes, Name: "Same", Addr: "http://127.0.0.1:1234"}, {ID: "two", Kind: core.KindHermes, Name: "Same", Addr: "http://127.0.0.1:1235"}, {ID: "three", Kind: core.KindHermes, Name: "Different", Addr: "http://127.0.0.1:1234/"}, {ID: "remote", Kind: core.KindHermes, Name: "Same", Addr: "http://127.0.0.1:1234", Remote: true}, {ID: "hub", Kind: core.KindHermes, Addr: "http://127.0.0.1:1234", ViaHub: "hub"}, {ID: "alias", Kind: core.KindHermes, Addr: "http://localhost:1234"}}}
	got := matchingSources(s, discovery.Endpoint{Kind: core.KindHermes, Addr: "http://127.0.0.1:1234"})
	if len(got) != 2 || got[0].ID != "one" || got[1].ID != "three" {
		t.Fatalf("unsafe matches %v", got)
	}
}
func TestLocalAccessFailedSaveKeepsConnectionAndDraft(t *testing.T) {
	a := newTestNoSource(t)
	src := core.Source{ID: "local", Kind: core.KindHermes, Addr: "http://127.0.0.1:1"}
	s := a.settings.Get()
	s.Sources = []core.Source{src}
	s.Access = map[core.SourceID]store.SourceAccess{"local": {Local: true}}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	a.selected.Set(core.SessionKey{Source: "local", ID: "one"})
	a.hasSel.Set(true)
	a.composer.Set("KEEP UNSAVED COMPOSER")
	if err := a.local.Update(a.selected.Get(), func(st *store.SessionLocal) {
		st.Queue = []string{"UNKNOWN"}
		st.QueueSending = true
	}); err != nil {
		t.Fatal(err)
	}
	before := a.client
	path := a.settings.Path()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	a.setLocalAccess(src, false)
	if !a.settings.Get().Enabled(src.ID) || a.client != before {
		t.Fatal("failed save changed access/client")
	}
	st := a.local.Get(a.selected.Get())
	if st.Draft != a.composer.Get() || !st.QueueSending || !st.QueuePaused || len(st.Queue) != 1 {
		t.Fatalf("unsafe local state %+v", st)
	}
	lp := filepath.Join(filepath.Dir(path), "local.json")
	os.Remove(lp)
	os.Mkdir(lp, 0700)
	a.composer.Set("NEW UNSAVED DRAFT")
	a.setLocalAccess(src, false)
	if a.composer.Get() != "NEW UNSAVED DRAFT" || a.client != before || !a.settings.Get().Enabled(src.ID) {
		t.Fatal("failed draft persistence changed access")
	}
}
