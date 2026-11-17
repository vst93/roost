package main

// The narrow-window rules (M78-B15): below 700 points the session column is the
// reader's to open, and it starts away — a 393-point phone gave 264 of those
// points to a list nobody had asked for (docs/M77-D9.md §5.4, measured in the
// emulator). The empty state must then name the place the list actually is,
// which is the header's button, not "the left".
//
// The existing uitests all mount at the fake host's default 800×600, which is
// above phoneWindow — that is why this rule had no coverage until now.

import (
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
)

// phoneSize is the emulator's viewport in points (M77-D9: 393pt wide).
const phoneWidth, phoneHeight = 393, 852

func narrowSource() fakeSource {
	at := time.Now().Add(-time.Minute)
	return fakeSource{
		sessions: []proto.Session{
			statusSession("one", proto.StatusDone, at),
			statusSession("two", proto.StatusWorking, at),
			statusSession("three", proto.StatusIdle, at),
		},
		transcript: map[string][]proto.Event{
			"one": {{ID: 1, Type: proto.EventUserMessage, Text: "the first turn", Timestamp: at}},
		},
	}
}

// TestAppPickingASessionPutsTheListAway: in a narrow window the press that opens
// a transcript is also the press that is done with the list — the reader asked
// for that session, not for a 129-point reading column. A wide window keeps
// both panes, so the same press leaves the list alone there.
func TestAppPickingASessionPutsTheListAway(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(narrowSource()) },
		uitest.Size(phoneWidth, phoneHeight))
	a.WaitFor(pickText)

	a.Tap(sidebarLabel)
	a.WaitFor("one")
	a.Tap("one")
	a.WaitFor("the first turn")
	a.ExpectNo("two", "three")
	a.Expect(sidebarLabel)

	wide := uitest.Mount(t, func() ui.Node { return AppWith(narrowSource()) },
		uitest.Size(1100, 800))
	wide.WaitFor("one")
	wide.Tap("one")
	wide.WaitFor("the first turn")
	wide.Expect("two", "three")
}

// TestAppAPhoneOpensOnTheTranscript: the first screen of a narrow window is the
// transcript — the count and the rows are behind the header's button — and that
// button both opens the column and puts it away again.
func TestAppAPhoneOpensOnTheTranscript(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(narrowSource()) },
		uitest.Size(phoneWidth, phoneHeight))
	a.WaitFor(pickText)

	// The column is away: no rows, no groups — and the hint says where it is.
	// (The count stays: it is the header's, not the column's.)
	a.ExpectNo("one", "two", "three", "Done", "Working", "Idle")
	a.Expect(sidebarLabel, pickText, pickHintNarrow)
	a.ExpectNo(pickHint)

	a.Tap(sidebarLabel)
	a.WaitFor("one")
	a.Expect("two", "three", "Done", "Working", "Idle")

	a.Tap(sidebarLabel)
	a.Settle()
	a.ExpectNo("one", "two", "three", "Done")
}

// TestAppAWideWindowIgnoresTheToggle: above 700 points both panes fit, so the
// column is on screen whatever the reader did in a narrow window — and there is
// no toggle to press, because there is nothing to toggle.
func TestAppAWideWindowIgnoresTheToggle(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(narrowSource()) },
		uitest.Size(1100, 800))
	a.WaitFor("one")

	a.Expect("two", "three", "Done")
	a.ExpectNo(sidebarLabel)
}

// TestAppTheSidebarChoiceSurvivesAResize: opening the column is a decision, so
// it stays made across a resize; a window the reader never opened it in keeps it
// away when it narrows again.
func TestAppTheSidebarChoiceSurvivesAResize(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(narrowSource()) },
		uitest.Size(phoneWidth, phoneHeight))
	a.WaitFor(pickText)

	// Chosen: open on the phone, then the window grows and shrinks again.
	a.Tap(sidebarLabel)
	a.WaitFor("one")
	a.SetEnvironment(func(e *ui.Environment) { e.Width, e.Height = 1100, 800 })
	a.WaitFor("one")
	a.SetEnvironment(func(e *ui.Environment) { e.Width, e.Height = phoneWidth, phoneHeight })
	a.WaitFor("one")
	a.Expect("two", "three")

	// Never chosen: the wide rule shows it, and narrowing puts it away again.
	b := uitest.Mount(t, func() ui.Node { return AppWith(narrowSource()) },
		uitest.Size(1100, 800))
	b.WaitFor("one")
	b.SetEnvironment(func(e *ui.Environment) { e.Width, e.Height = phoneWidth, phoneHeight })
	b.Settle()
	b.ExpectNo("one", "two", "three", "Done")
	b.Expect(pickHintNarrow)
}

// TestAppAPhoneWithNoHubHasADoorToSettings: M147-F5. A first run on a phone has
// no hub and no session column — the column opens put away (M78-B15) — so the
// sidebar's Settings entry is off-screen. Before this round the notice was the
// whole screen: "Set a hub to continue", a line of advice, and nothing that
// could reach the only panel that sets one. The emulator probe
// (scripts/android-smoke.mjs) found it; this is the rule it now pins.
func TestAppAPhoneWithNoHubHasADoorToSettings(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{}) },
		uitest.Size(phoneWidth, phoneHeight))
	a.WaitFor(hubNeededText)

	a.ExpectNo(settingsLabel) // the sidebar, and with it its entry, is away
	a.Expect(openSettingsLabel)

	a.Tap(openSettingsLabel)
	// The panel is what opened; the notice behind it is still mounted (the sheet
	// is the window's, not a pane's — views.go: view), so the criterion is the
	// panel's own fields, not the notice's absence.
	a.WaitFor(hubURLLabel)
	a.Expect(hubTokenLabel, saveLabel)
}

// TestAppAPhoneWithNoSessionStillReachesTheList: the same defect one state over.
// With a hub but no session picked, a phone showed "Pick a session" and a hint
// naming the header's button — which is on screen, so that state was fine; the
// assertion here is that adding a door to the hub notice did not turn this one
// into a second copy of the same button, or take its hint away.
func TestAppAPhoneWithNoSessionKeepsItsHint(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(narrowSource()) },
		uitest.Size(phoneWidth, phoneHeight))
	a.WaitFor(pickText)

	a.Expect(pickHintNarrow, sidebarLabel)
	a.ExpectNo(openSettingsLabel)
}
