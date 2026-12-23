package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func r25Settings(t *testing.T) *App {
	t.Helper()
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	return a
}

func TestAppearanceKeepsTheSourceEditor(t *testing.T) {
	a := mobileSettingsApp(t)
	owner := a.form.editing
	tt := ui.NewTester(a.View, 640, 820)
	tt.Frame()
	settingsClickField(t, tt, S("settings.name"))
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Unsaved name")
	if err := tt.Click(S("settings.appearance")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessNamed(S("settings.name")); ok || a.settingsPage != settingsAppearancePage {
		t.Fatal("source form still visible in Appearance")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.form.editing != owner || a.form.name.Get() != "Unsaved name" {
		t.Fatal("Appearance discarded the source form")
	}
	settingsClickField(t, tt, S("settings.name"))
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if a.form.name.Get() != "Original name" {
		t.Fatalf("editor lost its Undo history: %q", a.form.name.Get())
	}
}

// r25Segmented finds a segmented control by its option labels: the group itself
// carries no accessible name, but each option does, and they share a row.
func r25Segmented(t *testing.T, tt *ui.Tester, first string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(first)
	if !ok {
		t.Fatalf("R25 %q is not on screen", first)
	}
	return r
}

func TestAppearanceIsReachableByKeyboard(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{"1240x820", 1240, 820},
		{"520x460", 520, 460},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := r25Settings(t)
			tt := ui.NewTester(a.View, float32(tc.w), float32(tc.h))
			tt.Frame()
			if !r17TabTo(t, tt, S("settings.appearance"), ui.Rect{}) {
				t.Fatal("Tab did not reach Appearance")
			}
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if !r17TabTo(t, tt, S("settings.themeDark"), ui.Rect{}) {
				t.Fatal("Tab did not reach the theme control")
			}
			if r := r25Segmented(t, tt, S("settings.themeDark")); !rectInside(r, float32(tc.w), float32(tc.h)) {
				t.Fatalf("theme control is clipped: %+v", r)
			}
		})
	}
}

// TestAppearanceControlsAllArrive is G2: the whole section — the heading, the
// theme options and the reading width — ends up fully inside the smallest
// window as the keyboard walks through it.
func TestAppearanceControlsAllArrive(t *testing.T) {
	a := r25Settings(t)
	a.showPreferences(settingsAppearancePage)
	const w, h = 520, 460
	tt := ui.NewTester(a.View, float32(w), float32(h))
	tt.Frame()
	seen := map[string]bool{}
	note := func(name string, r ui.Rect) {
		if name == "" || r.W <= 0 {
			return
		}
		if r.Y >= 0 && r.Y+r.H <= h && r.X >= 0 && r.X+r.W <= w {
			seen[name] = true
		}
	}
	for i := 0; i < 60; i++ {
		// The labels are drawn text, not focus stops, so they are read from the
		// accessibility tree each frame: the point is where they are, not where
		// the focus is.
		for _, name := range []string{S("settings.appearance"), S("settings.theme"), S("settings.readingWidth")} {
			if r, ok := tt.Find(name); ok {
				note(name, r)
			}
		}
		if st, ok := r17Focus(tt); ok {
			note(st.Name, st.Rect)
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	for _, want := range []string{S("settings.appearance"), S("settings.theme"), S("settings.readingWidth")} {
		if !seen[want] {
			t.Errorf("G2 %dx%d the keyboard never showed %q fully inside the window", w, h, want)
		}
	}
}
