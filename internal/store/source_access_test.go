package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestSourceAccessLegacyCopyRestartAndFailedSave(t *testing.T) {
	dir := t.TempDir()
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := f.Get()
	s.Sources = []core.Source{{ID: "manual"}, {ID: "local"}}
	if !s.Enabled("manual") {
		t.Fatal("legacy source disabled")
	}
	s.Access = map[core.SourceID]SourceAccess{"local": {Local: true, Disabled: true}}
	if err := f.Save(s); err != nil {
		t.Fatal(err)
	}
	s.Access["local"] = SourceAccess{}
	copy := f.Get()
	copy.Access["local"] = SourceAccess{}
	if f.Get().Enabled("local") {
		t.Fatal("caller mutated saved access")
	}
	reopened, err := Open(dir)
	if err != nil || reopened.Get().Enabled("local") || !reopened.Get().Enabled("manual") {
		t.Fatal("restart lost access")
	}
	// Force rename failure without depending on Unix permission/root behavior.
	path := filepath.Join(dir, "settings.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	next := f.Get()
	next.Access["local"] = SourceAccess{Local: true}
	if err := f.Save(next); err == nil {
		t.Fatal("expected write failure")
	}
	if f.Get().Enabled("local") {
		t.Fatal("failed save changed active access")
	}
}

// Disabled access round-trips for a local source, a remote source and a
// read-only history source, preserving the local-discovery flag.
func TestSourceAccessDisabledRoundtripsForEverySourceKind(t *testing.T) {
	dir := t.TempDir()
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := f.Get()
	s.Sources = []core.Source{
		{ID: "local", Kind: core.KindHermes, Addr: "http://127.0.0.1:9119"},
		{ID: "remote", Kind: core.KindHermes, Remote: true, Addr: "https://fixture.invalid"},
		{ID: "history", Kind: core.KindPi, Addr: "/tmp/history"},
	}
	s.Access = map[core.SourceID]SourceAccess{
		"local":   {Local: true, Disabled: true},
		"remote":  {Disabled: true},
		"history": {Disabled: true},
	}
	if err := f.Save(s); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []core.SourceID{"local", "remote", "history"} {
		if reopened.Get().Enabled(id) {
			t.Fatalf("%s stayed enabled after reopen", id)
		}
	}
	next := reopened.Get()
	access := next.Access["local"]
	access.Disabled = false
	next.Access["local"] = access
	if err := reopened.Save(next); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := again.Get()
	if !got.Enabled("local") || !got.Access["local"].Local {
		t.Fatalf("local access lost after re-enable: %+v", got.Access["local"])
	}
	if got.Enabled("remote") || got.Enabled("history") {
		t.Fatalf("other sources changed on re-enable: %+v", got.Access)
	}
}
