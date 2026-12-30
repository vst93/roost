package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The floating Tasks window is nine tenths of an ordinary desktop window in
// each direction, so the board keeps generous, proportional margins.
func TestTasksWindowSizeKeepsNinetyPercentOnDesktop(t *testing.T) {
	for _, tc := range []struct {
		w, h         float32
		wantW, wantH float32
	}{
		{1240, 820, 1240 * 0.9, 820 * 0.9},
		{720, 820, 720 * 0.9, 820 * 0.9},
		{1920, 1080, 1920 * 0.9, 1080 * 0.9},
	} {
		pw, ph := tasksWindowSize(tc.w, tc.h)
		if abs32(pw-tc.wantW) > 0.5 || abs32(ph-tc.wantH) > 0.5 {
			t.Errorf("size(%g, %g) = %g x %g, want %g x %g", tc.w, tc.h, pw, ph, tc.wantW, tc.wantH)
		}
	}
}

// On very large displays the floating window stops growing so the board and
// its glass shell stay a readable pane instead of filling a 4K screen.
func TestTasksWindowSizeCapsLargeDisplays(t *testing.T) {
	pw, ph := tasksWindowSize(2560, 1440)
	if pw != tasksWindowMaxWidth || ph != tasksWindowMaxHeight {
		t.Fatalf("size(2560, 1440) = %g x %g, want the %g x %g cap", pw, ph, tasksWindowMaxWidth, tasksWindowMaxHeight)
	}
	// The cap is only a ceiling: below it the ninety-percent ratio still wins.
	if pw, _ := tasksWindowSize(tasksWindowMaxWidth/tasksWindowWidthRatio-1, 900); pw >= tasksWindowMaxWidth {
		t.Fatalf("width just below the cap = %g, should still shrink with the window", pw)
	}
}

// The rendered dialog uses the shared size rule and stays centred on a large
// display, so the cap cannot drift from the actual floating window or its
// dismiss strips.
func TestTasksWindowCapPositionsTheDialogCentred(t *testing.T) {
	a := desktopTasksZoomApp(t)
	a.tasks.open = true
	a.screen.Set(ScreenChat)
	const w, h = 2560, 1440
	tt := ui.NewTester(a.View, w, h)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	dialog, ok := tt.AccessByRole(ui.RoleDialog, S("tasks.title"))
	if !ok {
		t.Fatal("tasks window missing as a dialog")
	}
	if abs32(dialog.Bounds.W-tasksWindowMaxWidth) > 4 || abs32(dialog.Bounds.H-tasksWindowMaxHeight) > 4 {
		t.Fatalf("dialog size = %g x %g, want capped %g x %g", dialog.Bounds.W, dialog.Bounds.H, tasksWindowMaxWidth, tasksWindowMaxHeight)
	}
	if cx := dialog.Bounds.X + dialog.Bounds.W/2; abs32(cx-float32(w)/2) > 1 {
		t.Fatalf("dialog centre x = %g, want %g", cx, float32(w)/2)
	}
	if cy := dialog.Bounds.Y + dialog.Bounds.H/2; abs32(cy-float32(h)/2) > 1 {
		t.Fatalf("dialog centre y = %g, want %g", cy, float32(h)/2)
	}
}
