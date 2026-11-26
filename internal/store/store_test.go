package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestDefaultsAreDark(t *testing.T) {
	dir := t.TempDir()
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Get().Theme; got != "dark" {
		t.Errorf("default theme = %q, want dark", got)
	}
}

func TestCorruptFileIsNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	bad := []byte(`{"sources": [`)
	if err := os.WriteFile(path, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Open(dir)
	if err == nil {
		t.Fatal("a corrupt file must report an error")
	}
	// Saving must refuse: the person's file is not the app's to destroy.
	if err := f.Save(Settings{Theme: "light"}); err == nil {
		t.Error("Save overwrote a corrupt file")
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(bad) {
		t.Errorf("the file changed: %q", after)
	}
}

func TestSaveIsAtomicAndPrivate(t *testing.T) {
	dir := t.TempDir()
	f, _ := Open(dir)
	if err := f.Save(Settings{Theme: "light", Notify: true}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	g, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if g.Get().Theme != "light" {
		t.Errorf("theme = %q after reload", g.Get().Theme)
	}
}

func TestLocalStateIsKeyedBySource(t *testing.T) {
	dir := t.TempDir()
	l := OpenLocal(dir)
	a := core.SessionKey{Source: "a", ID: "same"}
	b := core.SessionKey{Source: "b", ID: "same"}
	l.Update(a, func(s *SessionLocal) { s.Draft = "typed in a" })
	if got := l.Get(b).Draft; got != "" {
		t.Errorf("b saw a's draft: %q", got)
	}
	if got := l.Get(a).Draft; got != "typed in a" {
		t.Errorf("a lost its draft: %q", got)
	}
	// And it survives a restart.
	l2 := OpenLocal(dir)
	if got := l2.Get(a).Draft; got != "typed in a" {
		t.Errorf("draft not persisted: %q", got)
	}
	if got := l2.Get(b).Draft; got != "" {
		t.Errorf("b saw a's draft after reload: %q", got)
	}
}

func TestLocalFollowsByDefault(t *testing.T) {
	l := OpenLocal(t.TempDir())
	if !l.Get(core.SessionKey{Source: "x", ID: "y"}).Follow {
		t.Error("a fresh session should follow its end")
	}
}
