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
	settings := f.Get()
	if settings.Theme != "dark" {
		t.Errorf("default theme = %q, want dark", settings.Theme)
	}
	if !settings.TerminalCopyOnSelect || settings.TerminalPaddingX != 16 || settings.TerminalPaddingY != 12 {
		t.Errorf("terminal defaults = copy:%v padding:%g×%g, want true and 16×12", settings.TerminalCopyOnSelect, settings.TerminalPaddingX, settings.TerminalPaddingY)
	}
	if !settings.ConfirmClose {
		t.Error("close confirmation defaults off; it must ask by default")
	}
	if settings.EnterSends {
		t.Error("Enter-to-send defaults on; Enter must make a new line by default")
	}
	if settings.SplitPaneFocus != SplitPaneFocusGlass {
		t.Errorf("split focus default = %q, want glass", settings.SplitPaneFocus)
	}
}

func TestTerminalSettingsLegacyDefaultsAndExplicitDisable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"theme":"light"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := legacy.Get(); !got.TerminalCopyOnSelect || got.TerminalPaddingX != 16 || got.TerminalPaddingY != 12 || !got.ConfirmClose || got.SplitPaneFocus != SplitPaneFocusGlass {
		t.Fatalf("legacy terminal settings = copy:%v padding:%g×%g confirm:%v splitfocus:%q", got.TerminalCopyOnSelect, got.TerminalPaddingX, got.TerminalPaddingY, got.ConfirmClose, got.SplitPaneFocus)
	}
	settings := legacy.Get()
	settings.TerminalCopyOnSelect = false
	settings.ConfirmClose = false
	settings.TerminalPaddingX, settings.TerminalPaddingY = 12, 8
	settings.SplitPaneFocus = SplitPaneFocusBorder
	if err := legacy.Save(settings); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get(); got.TerminalCopyOnSelect || got.ConfirmClose || got.TerminalPaddingX != 12 || got.TerminalPaddingY != 8 || got.SplitPaneFocus != SplitPaneFocusBorder {
		t.Fatalf("saved terminal settings = copy:%v confirm:%v padding:%g×%g splitfocus:%q", got.TerminalCopyOnSelect, got.ConfirmClose, got.TerminalPaddingX, got.TerminalPaddingY, got.SplitPaneFocus)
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

func TestShortcutPreferencesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Get(); got.PrimaryModifier != "" || len(got.Shortcuts) != 0 {
		t.Fatalf("fresh shortcut settings = %q %v, want platform defaults", got.PrimaryModifier, got.Shortcuts)
	}
	if err := f.Update(func(s *Settings) {
		s.PrimaryModifier = "alt"
		s.Shortcuts = map[string]string{"close": "Alt+W", "search": ""}
	}); err != nil {
		t.Fatal(err)
	}
	got := f.Get()
	got.Shortcuts["close"] = "changed"
	if again := f.Get(); again.Shortcuts["close"] != "Alt+W" {
		t.Fatal("Get returned the map without cloning it")
	}
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved := reloaded.Get()
	if saved.PrimaryModifier != "alt" || saved.Shortcuts["close"] != "Alt+W" || saved.Shortcuts["search"] != "" {
		t.Fatalf("shortcut settings after reopen = %q %v", saved.PrimaryModifier, saved.Shortcuts)
	}
}

func TestUpdateSettingsDefaultOnAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !legacy.Get().UpdateAutoCheck {
		t.Fatal("automatic update checks must default on for older settings files")
	}
	if err := legacy.Update(func(s *Settings) {
		s.UpdateAutoCheck = false
		s.UpdateMirror = true
		s.UpdateChannel = "preview"
		s.UpdateCheckedOn = "2026-12-24"
		s.UpdateNotifiedVersion = "0.4.0"
	}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := reloaded.Get()
	if got.UpdateAutoCheck || !got.UpdateMirror || got.UpdateChannel != "preview" || got.UpdateCheckedOn != "2026-12-24" || got.UpdateNotifiedVersion != "0.4.0" {
		t.Fatalf("update settings after reopen = %+v", got)
	}
}

func TestTerminalZeroPaddingRoundTrips(t *testing.T) {
	dir := t.TempDir()
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	settings := f.Get()
	settings.TerminalPaddingX, settings.TerminalPaddingY = 0, 0
	if err := f.Save(settings); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get(); got.TerminalPaddingX != 0 || got.TerminalPaddingY != 0 {
		t.Fatalf("saved zero padding reloaded as %g×%g", got.TerminalPaddingX, got.TerminalPaddingY)
	}
}
