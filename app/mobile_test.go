package main

// The phone rules (U3 of the UI contract, refactor-roost-ui.md §2.3), measured
// on the fake host's frames in points.
//
// The desktop's numbers are right under a mouse and wrong under a thumb: a
// 32-point send circle, a 25-point ghost button, a 22-point agent row. And a
// phone has no hover — a hover fill that sticks after a tap reads as "selected"
// when nothing is selected. These tests hold both, and they hold the reverse
// too: the desktop must keep its own steps, or this round would have made every
// window a phone.

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/asuka/ops"
	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
)

// phoneSource is a channel with a transcript, so the composer has a target and
// the send circle is armed (a disabled circle carries no fill at all).
func phoneSource() fakeSource {
	at := time.Now().Add(-time.Minute)
	return fakeSource{
		sessions: []proto.Session{statusSession("one", proto.StatusDone, at)},
		transcript: map[string][]proto.Event{
			"one": {
				{ID: 1, Type: proto.EventUserMessage, Text: "hello", Timestamp: at},
				{ID: 2, Type: proto.EventAssistantText, Text: "hi there", Timestamp: at},
			},
		},
	}
}

// mountPhone mounts the app at the emulator's viewport (393×852, M77-D9) with a
// session picked and its transcript read.
func mountPhone(t *testing.T) *uitest.App {
	t.Helper()
	a := uitest.Mount(t, func() ui.Node { return AppWith(phoneSource()) },
		uitest.Size(phoneWidth, phoneHeight))
	// The column opens put away on a phone (M78-B15), so the row is behind the
	// header's button — the first press a reader makes.
	a.WaitFor(pickText)
	a.Tap(sidebarLabel)
	a.WaitFor("one")
	a.Tap("one")
	a.WaitFor("hi there")
	return a
}

// TestPhonePressTargetsAreAtLeast48: every pressable on the phone screen is at
// least 48 points on both edges — the send circle, the composer's Cancel, and
// every quiet button on the screen (Sessions in the header, Settings in the
// column). The desktop keeps its own steps.
func TestPhonePressTargetsAreAtLeast48(t *testing.T) {
	a := mountPhone(t)
	// The column is away once a row is picked (the press that reads a transcript
	// is also the press that is done with the list); open it again so its
	// controls are laid out and measured.
	a.Tap(sidebarLabel)
	a.WaitFor("one")

	small := []string{}
	for _, v := range a.All(ops.KindView) {
		if !v.Listens[ops.EventPress] {
			continue
		}
		w, h := v.Frame[2], v.Frame[3]
		if w <= 0 || h <= 0 {
			continue // not laid out: a row behind a scroll, or a hidden branch
		}
		if w < touchMin || h < touchMin {
			small = append(small, fmt.Sprintf("%q %vx%v", v.Label(), w, h))
		}
	}
	if len(small) > 0 {
		t.Errorf("on a 393-point phone these press targets are under 48 points: %v", small)
	}

	// The reverse: the same window is not a phone at 1100, and the design's
	// steps are what a desktop gets — a 32-point circle, not a 48-point one.
	wide := uitest.Mount(t, func() ui.Node { return AppWith(phoneSource()) },
		uitest.Size(1100, 800))
	wide.WaitFor("one")
	wide.Tap("one")
	wide.WaitFor("hi there")
	if got := wide.Get(sendLabel).Frame[2]; got != sendButtonSize {
		t.Errorf("the desktop's send circle is %v points wide, want the design's %v", got, sendButtonSize)
	}
}

// TestPhoneHasNoHoverFill: nothing on a phone listens for hover — a hover fill
// that sticks after a tap reads as "this row is selected" when nothing is
// selected. The desktop's rows and controls do listen, from the same tokens.
func TestPhoneHasNoHoverFill(t *testing.T) {
	hovering := func(a *uitest.App) []string {
		out := []string{}
		for _, v := range a.All(ops.KindView) {
			if v.Listens[ops.EventHover] {
				out = append(out, v.Label())
			}
		}
		return out
	}

	a := mountPhone(t)
	if got := hovering(a); len(got) > 0 {
		t.Errorf("a phone listens for hover on %d view(s): %v", len(got), got)
	}

	wide := uitest.Mount(t, func() ui.Node { return AppWith(phoneSource()) },
		uitest.Size(1100, 800))
	wide.WaitFor("one")
	if got := hovering(wide); len(got) == 0 {
		t.Error("the desktop listens for hover on nothing — the token is there for a reason")
	}
}

// TestPhoneKeepsClearOfTheSystemBar: the clearance is the root's bottom padding
// (§2.3's 96 points, less what the host already padded by, never under space5) —
// not the composer's margin, which a short column is free to compress (measured
// in Chromium: a 96-point margin landed the card 52 points from the edge). A
// desktop pads nothing extra.
func TestPhoneKeepsClearOfTheSystemBar(t *testing.T) {
	phone := ui.Environment{Width: phoneWidth, Height: phoneHeight, SafeBottom: 34, Scale: 1}
	if got, want := clearance(phone), float32(bottomClearance-34); got != want {
		t.Errorf("a phone with a 34-point home indicator pads %v, want %v", got, want)
	}
	if got := clearance(phone); got < space5 {
		t.Errorf("the phone's clearance fell to %v, under the space5 floor", got)
	}
	// A host that reports no inset (the web, the fake host) gets the whole
	// clearance — the contract's number is a least, not a sum.
	bare := ui.Environment{Width: phoneWidth, Height: phoneHeight, Scale: 1}
	if got := clearance(bare); got != float32(bottomClearance) {
		t.Errorf("a phone that reports no inset pads %v, want %v", got, bottomClearance)
	}
	// And the floor: a phone whose system bar is deeper than the clearance still
	// keeps space5.
	deep := ui.Environment{Width: phoneWidth, Height: phoneHeight, SafeBottom: 120, Scale: 1}
	if got := clearance(deep); got != space5 {
		t.Errorf("a phone with a 120-point system bar pads %v, want the space5 floor", got)
	}
	if got := clearance(desktopEnv); got != 0 {
		t.Errorf("a desktop keeps %v under the window, want nothing", got)
	}
	// The composer's own margin is a step tighter on a phone (the root already
	// holds the clearance) and the design's space4 on a desktop.
	if got := composerMargin(phone); got != ui.All(space3) {
		t.Errorf("a phone's composer margin is %v, want space3 on every side", got)
	}
	if got := composerMargin(desktopEnv); got != ui.All(space4) {
		t.Errorf("a desktop's composer margin is %v, want space4 on every side", got)
	}
}

// TestPhoneBackgroundIsNotBlack: the window's backdrop on a phone is the panel
// step, and it is lighter than the contract's floor (#0a0a0a). The desktop keeps
// the background step.
func TestPhoneBackgroundIsNotBlack(t *testing.T) {
	phone := ui.Environment{Width: phoneWidth, Height: phoneHeight, Scale: 1}
	for _, p := range palettes {
		theme = p.palette
		got := windowBackground(phone)
		if got == p.palette.Bg && p.palette.Bg == blackPalette.Bg {
			t.Errorf("%s: the phone's backdrop is still the background step", p.id)
		}
		// The contract's line: brighter than #0a0a0a. Luminance, not the hex,
		// because a palette is free to pick any hue at that lightness.
		if relativeLuminance(got) <= relativeLuminance(hex("#0a0a0a")) {
			t.Errorf("%s: the phone's backdrop is %v, not brighter than #0a0a0a", p.id, got)
		}
	}
	theme = blackPalette
	if got := windowBackground(desktopEnv); got != blackPalette.Bg {
		t.Errorf("the desktop's backdrop is %v, want the background step", got)
	}
}

// TestPhoneShowsThreeTones: the strip, the transcript and the composer card are
// three distinct fills on a phone (§2.3's "功能区之间要有色调区分"), and the header
// band is absent on a desktop (there the reading column is the whole pane).
func TestPhoneShowsThreeTones(t *testing.T) {
	phone := ui.Environment{Width: phoneWidth, Height: phoneHeight, Scale: 1}
	band := headerSurface(phone)
	if band.Background == 0 {
		t.Fatal("the phone's header strip has no fill of its own")
	}
	composer := cardGlass(theme.Elevated, radiusComposer)
	if band.Background == composer.Background {
		t.Error("the header strip and the composer card are the same fill — one field, not three regions")
	}
	if band.Background == windowBackground(phone) {
		t.Error("the header strip is the window's own backdrop — the band is invisible")
	}
	if got := headerSurface(desktopEnv); got.Background != 0 || got.Gradient != nil {
		t.Errorf("the desktop's header strip has a fill of its own: %+v", got)
	}
}

// TestPhoneTouchTargetIsAFloorNotASize: a label that needs more than 48 points
// still gets them, and the desktop's steps are returned unchanged.
func TestPhoneTouchTargetIsAFloorNotASize(t *testing.T) {
	phone := ui.Environment{Width: phoneWidth, Height: phoneHeight, Scale: 1}
	if got := tapTarget(phone, sendButtonSize); got != touchMin {
		t.Errorf("a 32-point circle on a phone is %v, want %v", got, touchMin)
	}
	if got := tapTarget(phone, 72); got != 72 {
		t.Errorf("a 72-point control on a phone is %v, want 72 (a floor, not a size)", got)
	}
	if got := tapTarget(desktopEnv, sendButtonSize); got != sendButtonSize {
		t.Errorf("a 32-point circle on a desktop is %v, want %v", got, sendButtonSize)
	}
	// A session row stays 52 on both ends: the design's step is already over the
	// target, and 48 would make the list denser on the screen that needs it
	// least.
	if got := rowHeightFor(phone, sessionRowHeight); got != sessionRowHeight {
		t.Errorf("a session row on a phone is %v, want %v", got, sessionRowHeight)
	}
	if got := rowHeightFor(phone, agentRowHeight); got != touchMin {
		t.Errorf("a 22-point agent row on a phone is %v, want %v", got, touchMin)
	}
}
