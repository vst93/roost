//go:build darwin

package hermes

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDefaultSettingsPathDarwin pins the half of the pair that lives on this
// side: on macOS the CLI must read $HOME/Library/Application Support/roost/
// settings.json — what os.UserConfigDir() answers here — and not the Linux
// ~/.config path. The desktop (app/store/desktop/store.c, settings_path())
// writes the same document; until it grew its own __APPLE__ branch it wrote
// ~/.config, so the window's Save failed on a sandboxed Mac and roostd read a
// file nobody had written. docs/M227-D1.md has the other half's evidence
// (scripts/smoke/store-path.py).
func TestDefaultSettingsPathDarwin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	path, err := DefaultSettingsPath()
	if err != nil {
		t.Fatalf("DefaultSettingsPath: %v", err)
	}
	want := filepath.Join(home, "Library", "Application Support", "roost", "settings.json")
	if path != want {
		t.Errorf("DefaultSettingsPath = %q, want %q", path, want)
	}
	// The rule, not just this machine's answer: whatever os.UserConfigDir()
	// says, the file is roost/settings.json inside it.
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("os.UserConfigDir: %v", err)
	}
	if path != filepath.Join(dir, "roost", "settings.json") {
		t.Errorf("DefaultSettingsPath = %q, want %q under %q", path, "roost/settings.json", dir)
	}
}
