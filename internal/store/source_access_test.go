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
