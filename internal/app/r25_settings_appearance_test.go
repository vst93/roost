package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// R25 settles R4-P1, which had been sitting in the ledger as "pending" since
// R4: at 1240×820 the Appearance section starts below the fold (its heading was
// measured at y=876 in an 820-high window). The question was whether it must be
// pulled into the first screen, or whether scrolling to it is acceptable.
//
// The decision is: scrolling is acceptable, and it is now a pinned fact rather
// than an open question. A settings page whose length depends on how many
// fields a source has cannot promise that every section sits above the fold;
// what it must promise is that nothing is unreachable. These gates hold that:
// the Appearance controls are below the fold at 1240×820 (so the ledger entry
// was accurate), and they are reachable by the keyboard at both 1240×820 and
// the smallest window, with the scroller actually moving them into view.

// r25Settings is the settings screen with a source open, which is the tallest
// form and therefore the worst case for the section below it.
func r25Settings(t *testing.T) *App {
	t.Helper()
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	return a
}

// TestAppearanceStartsBelowTheFoldAt1240 is G0: the R4-P1 measurement is still
// true in a fresh frame, so this round's "scroll is fine" decision is about the
// real layout and not about a section that quietly moved up.
func TestAppearanceStartsBelowTheFoldAt1240(t *testing.T) {
	a := r25Settings(t)
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{"1240x820", 1240, 820},
		{"520x460", 520, 460},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(a.View, tc.w, tc.h)
			tt.Frame()
			r, ok := tt.Find(S("settings.appearance"))
			if !ok {
				t.Fatalf("G0 %s the Appearance heading is not drawn at all", tc.name)
			}
			t.Logf("G0 %s appearance heading y=%g window height=%d belowFold=%v", tc.name, r.Y, tc.h, r.Y >= float32(tc.h))
			if r.Y < float32(tc.h) {
				// Not a defect: it means the first screen got shorter and the section
				// now fits. The ledger entry and this round's decision record the
				// opposite, so both have to be updated rather than silently kept.
				t.Errorf("G0 %s the Appearance heading is at y=%g, inside a %d-high window: the section moved into the first screen, so the ledger's R4-P1 record is stale",
					tc.name, r.Y, tc.h)
			}
		})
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

// TestAppearanceIsReachableByKeyboard is G1: below the fold is only acceptable
// because the keyboard reaches the controls and the scroller brings them into
// view. Measured on a segmented control (Dark), which is what a person actually
// operates.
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
			tt := ui.NewTester(a.View, tc.w, tc.h)
			tt.Frame()
			before := r25Segmented(t, tt, S("settings.themeDark"))
			if before.Y+before.H <= float32(tc.h) {
				t.Fatalf("G1 %s the theme control is already on screen at %+v; this gate is meant to prove the scroller brought it in", tc.name, before)
			}
			if !r17TabTo(t, tt, S("settings.themeDark"), ui.Rect{}) {
				t.Fatalf("G1 %s Tab never reached the theme control, so the section below the fold is unreachable", tc.name)
			}
			st, ok := r17Focus(tt)
			if !ok {
				t.Fatalf("G1 %s the theme control has no focus after Tab reached it", tc.name)
			}
			after := r25Segmented(t, tt, S("settings.themeDark"))
			t.Logf("G1 %s theme control %+v -> %+v in %dx%d", tc.name, before, after, tc.w, tc.h)
			if after.Y < 0 || after.Y+after.H > float32(tc.h) {
				t.Errorf("G1 %s the focused theme control is at y=%.1f..%.1f, outside the %d-high window: the scroller did not bring it into view",
					tc.name, after.Y, after.Y+after.H, tc.h)
			}
			if after.Y >= before.Y {
				t.Errorf("G1 %s the theme control did not move up (%g -> %g): reaching it did not scroll", tc.name, before.Y, after.Y)
			}
			if st.Rect.X < 0 || st.Rect.X+st.Rect.W > float32(tc.w) {
				t.Errorf("G1 %s the focused theme control spans x=%.1f..%.1f, outside the %d-wide window",
					tc.name, st.Rect.X, st.Rect.X+st.Rect.W, tc.w)
			}
		})
	}
}

// TestAppearanceControlsAllArrive is G2: the whole section — the heading, the
// theme options and the language options — ends up fully inside the smallest
// window as the keyboard walks through it.
func TestAppearanceControlsAllArrive(t *testing.T) {
	a := r25Settings(t)
	const w, h = 520, 460
	tt := ui.NewTester(a.View, w, h)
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
		for _, name := range []string{S("settings.appearance"), S("settings.theme"), S("settings.language")} {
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
	for _, want := range []string{S("settings.appearance"), S("settings.theme"), S("settings.language")} {
		if !seen[want] {
			t.Errorf("G2 %dx%d the keyboard never showed %q fully inside the window", w, h, want)
		}
	}
}
