package app

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// The close shortcut follows the pane close path: with confirmation on, the
// first press asks, and pressing the same chord again in the dialog closes
// immediately.
func TestCloseShortcutConfirmsThenRepeatsToClose(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	closed := make(chan core.Session, 2)
	attachClosableFixture(t, a, closed)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	primary := resolvePrimaryModifier(a.settings.Get().PrimaryModifier, runtime.GOOS)
	tt.Key(primary, ui.KeyW)
	tt.Frame()
	if !a.confirm.open || !a.confirm.closeShortcut {
		t.Fatal("primary+W did not show the close confirmation")
	}
	select {
	case s := <-closed:
		t.Fatalf("the first press closed %s instead of asking", s.ID)
	default:
	}
	tt.Key(primary, ui.KeyW)
	tt.Frame()
	select {
	case s := <-closed:
		if s.ID != "w1:p2" {
			t.Fatalf("closed %s, want w1:p2", s.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pressing the close shortcut again in the confirmation did not close")
	}
	if a.confirm.open {
		t.Fatal("the confirmation stayed open after the quick close")
	}
}

// The primary modifier is configurable: changing it moves the default close
// shortcut, and the old default no longer runs it.
func TestConfigurablePrimaryModifierRebindsDefaultShortcuts(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	closed := make(chan core.Session, 2)
	attachClosableFixture(t, a, closed)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	a.setSettings(func(st *store.Settings) { st.PrimaryModifier = primaryAlt })
	if got := a.shortcutChord("close"); got.Mods != ui.Alt || got.Key != ui.KeyW {
		t.Fatalf("close binding after primary change = %+v, want Alt+W", got)
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyW)
	tt.Frame()
	if a.confirm.open {
		t.Fatal("the old primary modifier still ran the close shortcut")
	}
	tt.Key(ui.Alt, ui.KeyW)
	tt.Frame()
	if !a.confirm.open || !a.confirm.closeShortcut {
		t.Fatal("Alt+W did not run the close shortcut after choosing Alt as primary")
	}
}

// The Settings page has its own shortcuts page: recording a new chord for a
// command persists an override, a conflicting chord is refused, and reset
// restores the default.
func TestShortcutsSettingsPageRecordsRefusesAndResets(t *testing.T) {
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsShortcutsPage)
	tt := ui.NewTester(a.View, 1000, 2400)
	tt.Frame()
	if !tt.HasText(S("shortcuts.primaryModifier")) || !tt.HasText(S("shortcuts.close")) {
		t.Fatalf("shortcuts page controls missing: %v", tt.Texts())
	}
	field, ok := tt.AccessByRole(ui.RoleButton, S("shortcuts.close"))
	if !ok {
		t.Fatalf("close shortcut recorder missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2})
	tt.Frame()
	if !tt.CapturingKeys() {
		t.Fatalf("clicking the recorder did not start recording: focused=%v", tt.Focused(S("shortcuts.close")))
	}
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyX)
	tt.Frame()
	stored := a.settings.Get().Shortcuts["close"]
	want := (ui.KeyShortcut{Mods: ui.Ctrl | ui.Alt, Key: ui.KeyX}).Accelerator()
	if stored != want {
		t.Fatalf("stored close override = %q, want %q", stored, want)
	}
	if got := a.shortcutChord("close"); got.Mods != ui.Ctrl|ui.Alt || got.Key != ui.KeyX {
		t.Fatalf("effective close shortcut = %+v", got)
	}
	// A chord already used by another command is refused and recorded as the
	// refusal, leaving the saved override unchanged.
	field, ok = tt.AccessByRole(ui.RoleButton, S("shortcuts.close"))
	if !ok {
		t.Fatal("close recorder disappeared")
	}
	tt.ClickAt(ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2})
	tt.Frame()
	search := a.shortcutChord("search")
	tt.Key(search.Mods, search.Key)
	tt.Frame()
	if got := a.settings.Get().Shortcuts["close"]; got != stored {
		t.Fatalf("conflicting chord changed the override to %q", got)
	}
	if want := fmt.Sprintf(S("shortcuts.conflict"), S("shortcuts.search")); !tt.HasText(want) {
		t.Fatalf("recording a conflicting chord did not show %q: %v", want, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click(S("shortcuts.reset")); err != nil {
		t.Fatalf("reset button: %v", err)
	}
	tt.Frame()
	if _, ok := a.settings.Get().Shortcuts["close"]; ok {
		t.Fatal("reset did not remove the override")
	}
	if got := a.shortcutChord("close"); got.Key != ui.KeyW {
		t.Fatalf("close after reset = %+v", got)
	}
}

// The guide uses the person's current bindings rather than hard-coded keys.
func TestShortcutGuideShowsCurrentBindings(t *testing.T) {
	a := newTestNoSource(t)
	a.setSettings(func(st *store.Settings) {
		st.Shortcuts = map[string]string{"search": (ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyK}).Accelerator()}
	})
	var found bool
	for _, e := range a.shortcutEntries() {
		if e.id == "search" {
			found = e.keys == "Alt+K"
		}
	}
	if !found {
		t.Fatal("the help catalog did not show the rebound search shortcut")
	}
}

// Each shortcut row is one compact line: the action name and recorder share
// the same band, and consecutive rows are close together.
func TestShortcutSettingsRowsStayOnOneLine(t *testing.T) {
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsShortcutsPage)
	tt := ui.NewTester(a.View, 1000, 2400)
	tt.Frame()
	label, ok := tt.AccessByRole(ui.RoleText, S("shortcuts.close"))
	if !ok {
		t.Fatalf("close label missing: %v", tt.Texts())
	}
	rec, ok := tt.AccessByRole(ui.RoleButton, S("shortcuts.close"))
	if !ok {
		t.Fatal("close recorder missing")
	}
	if label.Bounds.Y >= rec.Bounds.Y+rec.Bounds.H || label.Bounds.Y+label.Bounds.H <= rec.Bounds.Y {
		t.Fatalf("label and recorder are on separate lines: label=%+v recorder=%+v", label.Bounds, rec.Bounds)
	}
	if label.Bounds.X+label.Bounds.W > rec.Bounds.X {
		t.Fatalf("label overlaps recorder: label=%+v recorder=%+v", label.Bounds, rec.Bounds)
	}
	next, ok := tt.AccessByRole(ui.RoleButton, S("shortcuts.closeWindow"))
	if !ok {
		t.Fatal("close-window recorder missing")
	}
	if step := next.Bounds.Y - rec.Bounds.Y; step > 48 {
		t.Fatalf("shortcut rows are too tall: %.1f points apart", step)
	}
}

// Shortcut catalog order puts the most used commands first in both Settings
// and the guide, and names sidebar search separately from in-conversation find.
func TestShortcutCatalogEssentialsFirst(t *testing.T) {
	a := newTestNoSource(t)
	if got := shortcutActionGroups[0]; got != "essentials" {
		t.Fatalf("first settings group = %q, want essentials", got)
	}
	entries := a.shortcutEntries()
	if len(entries) < 7 {
		t.Fatalf("shortcut entries = %d", len(entries))
	}
	wantIDs := []string{"search", "find", "newChat", "close", "closeWindow", "settings", "guide"}
	for i, id := range wantIDs {
		if entries[i].id != id || entries[i].group != "essentials" {
			t.Fatalf("entry %d = %s/%s, want %s/essentials", i, entries[i].id, entries[i].group, id)
		}
	}
	if entries[0].label != "shortcuts.search" || entries[1].label != "shortcuts.find" {
		t.Fatalf("search labels = %q / %q", entries[0].label, entries[1].label)
	}
}

// Platform defaults keep the native chords: Alt+Left/Right on Linux and
// Windows, Command+[ / Command+] on macOS where Command+Left is line start.
func TestShortcutPlatformDefaults(t *testing.T) {
	for _, tc := range []struct {
		goos string
		back ui.KeyShortcut
		fwd  ui.KeyShortcut
		slot ui.KeyShortcut
	}{
		{"linux", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyLeft}, ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyRight}, ui.KeyShortcut{Mods: ui.Ctrl, Key: ui.Key1}},
		{"windows", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyLeft}, ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyRight}, ui.KeyShortcut{Mods: ui.Ctrl, Key: ui.Key1}},
		{"darwin", ui.KeyShortcut{Mods: ui.Super, Key: ui.KeyBracketLeft}, ui.KeyShortcut{Mods: ui.Super, Key: ui.KeyBracketRight}, ui.KeyShortcut{Mods: ui.Super, Key: ui.Key1}},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			if got := effectiveShortcutFor(store.Settings{}, tc.goos, "back"); got != tc.back {
				t.Errorf("back = %+v, want %+v", got, tc.back)
			}
			if got := effectiveShortcutFor(store.Settings{}, tc.goos, "forward"); got != tc.fwd {
				t.Errorf("forward = %+v, want %+v", got, tc.fwd)
			}
			if got := effectiveShortcutFor(store.Settings{}, tc.goos, "session1"); got != tc.slot {
				t.Errorf("session1 = %+v, want %+v", got, tc.slot)
			}
		})
	}
}

// A configured shortcut wins over the editing shortcut a focused text field
// would otherwise take for itself (Ctrl+A/C/V/X/Z on Linux and Windows), so
// rebinding an app command to one of those keys works from the composer.
func TestConfiguredShortcutBeatsTextFieldEditing(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.screen.Set(ScreenChat)
	a.setSettings(func(st *store.Settings) {
		st.Shortcuts = map[string]string{"search": (ui.KeyShortcut{Mods: ui.Ctrl, Key: ui.KeyA}).Accelerator()}
	})
	value := ui.NewSignal("editable")
	tt := ui.NewTester(func() {
		a.shortcuts()
		a.textInput(value).AutoFocus()
	}, 420, 300)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Frame()
	if !a.focusSidebarSearchPending {
		t.Fatal("the configured Ctrl+A shortcut was swallowed by the text field")
	}
}
