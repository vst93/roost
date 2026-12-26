package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// Selecting an input on a phone brings the on-screen keyboard up, and the
// back key closes it first instead of navigating away. The first back closes
// the keyboard and keeps the conversation; the next one returns to the list.
func TestPhoneInputFocusShowsKeyboardAndBackDismissesIt(t *testing.T) {
	a := phoneApp(t, "ios")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if tt.TextInputState().Active {
		t.Fatal("opening a conversation focused an input before the person touched it")
	}
	if err := tt.Click(S("composer.label")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	first := tt.TextInputState()
	if !first.Active || first.ShowKeyboard == 0 {
		t.Fatalf("tapping the composer did not ask for the keyboard: active=%v show=%d", first.Active, first.ShowKeyboard)
	}
	selected := a.selected.Get()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if got := tt.TextInputState(); got.Active {
		t.Fatal("back did not close the keyboard while an input had focus")
	}
	if !a.hasSel.Get() || a.selected.Get() != selected {
		t.Fatal("the first back left the conversation instead of closing the keyboard")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.hasSel.Get() {
		t.Fatal("the second back did not return to the session list")
	}
}

// Settings fields take the keyboard when tapped, the keyboard closes on the
// field's Done key, and back closes the keyboard before it walks the settings
// stack. Tapping the same field again asks for the keyboard again.
func TestPhoneSettingsFieldEndsEditingAndBackClosesKeyboard(t *testing.T) {
	a := newTestNoSource(t)
	a.platform = "ios"
	a.openSettings()
	a.settingsRoot = false
	a.settingsSources = false
	a.settingsPage = settingsSourcePage
	a.settingsSection = settingsRemote
	a.form = newSettingsForm()
	a.form.editing = &core.Source{Kind: core.KindHermes, Remote: true}
	a.form.name.Set("Original name")
	a.refresh()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	field, ok := tt.AccessByRole(ui.RoleTextField, S("settings.name"))
	if !ok {
		t.Fatal("settings name field missing")
	}
	center := ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2}
	tt.ClickAt(center)
	tt.Frame()
	first := tt.TextInputState()
	if !first.Active || first.ShowKeyboard == 0 {
		t.Fatalf("tapping a settings field did not ask for the keyboard: active=%v show=%d", first.Active, first.ShowKeyboard)
	}
	// Back closes the keyboard and does not navigate the settings stack.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.TextInputState().Active {
		t.Fatal("back left the settings field's keyboard open")
	}
	if a.settingsSources || a.form.editing == nil || a.screen.Get() != ScreenSettings {
		t.Fatalf("back navigated settings even though it was closing the keyboard: sources=%v editing=%v screen=%v", a.settingsSources, a.form.editing != nil, a.screen.Get())
	}
	// Tapping the same field again asks for the keyboard again.
	tt.ClickAt(center)
	tt.Frame()
	second := tt.TextInputState()
	if !second.Active || second.ShowKeyboard <= first.ShowKeyboard {
		t.Fatalf("re-tapping the field did not ask for the keyboard again: %d -> %d", first.ShowKeyboard, second.ShowKeyboard)
	}
	// The keyboard's Done key closes the keyboard and keeps the field.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if tt.TextInputState().Active {
		t.Fatal("Done on a settings field did not dismiss the keyboard")
	}
	if a.settingsSources || a.form.editing == nil {
		t.Fatal("Done navigated away from the settings field")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !a.settingsSources {
		t.Fatal("back after the keyboard was closed did not walk the settings stack")
	}
}

// A selected conversation from the drawer keeps the rail on the right edge
// and does not pop the keyboard; the drawer hides the title bar's turn picker
// and slides away after the row's selection highlight moves.
func TestPhoneDrawerSwitchKeepsKeyboardClosedAndRailOnTheRight(t *testing.T) {
	a := phoneApp(t, "ios")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("header.sidebar")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if !a.mobileDrawerOpen() {
		t.Fatal("sidebar button did not open the drawer")
	}
	var target core.SessionKey
	for _, it := range a.sidebarItems() {
		if !it.header && it.row.Session.ID != "" && it.row.Session.Key() != a.selected.Get() {
			target = it.row.Session.Key()
			break
		}
	}
	if target.ID == "" {
		t.Fatal("fixture has no second session for the drawer")
	}
	b := a.sidebarRows[target].Bounds()
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	if tt.TextInputState().Active {
		t.Fatal("switching sessions from the drawer opened the keyboard")
	}
	if !tt.Animating() {
		t.Fatal("picking a drawer row did not animate the selection transition")
	}
	tt.Advance(MotionDuration)
	tt.Frame()
	if a.mobileDrawerOpen() {
		t.Fatal("drawer did not close after its selection transition")
	}
	if !tt.Animating() {
		t.Fatal("closing the drawer snapped shut without its slide-out transition")
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("drawer slide-out never settled")
	}
	if a.selected.Get() != target {
		t.Fatalf("drawer picked %v, want %v", a.selected.Get(), target)
	}
}

// A phone's conversation progress lives in a slim rail on the right edge, the
// same navigation the desktop and terminal use, instead of crowding the title
// bar. Its tick targets stay thumb-sized.
func TestPhoneConversationProgressLivesOnTheRightRail(t *testing.T) {
	a := newTest(t)
	a.platform = "ios"
	waitSessions(t, a)
	a.client.Close()
	a.drainPending()
	a.selected.Set(core.SessionKey{Source: "demo", ID: "s4"})
	a.hasSel.Set(true)
	a.following.Set(true)
	for i := 1; i <= 4; i++ {
		a.transcript.Set(append(a.transcript.Get(),
			core.Event{ID: fmt.Sprint(i), Kind: core.EventMessage, Role: core.RoleUser, Text: fmt.Sprintf("Question %d", i)},
			core.Event{ID: fmt.Sprintf("r%d", i), Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat("A paragraph of the reply.\n\n", 20)},
		))
	}
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	trigger, ok := tt.AccessNamed(S("turn.title"))
	if !ok {
		t.Fatal("phone conversation has no turn navigator")
	}
	if trigger.Bounds.X < 300 || trigger.Bounds.X+trigger.Bounds.W > 390.5 {
		t.Errorf("turn navigator is at %+v, want it on the right edge", trigger.Bounds)
	}
	for i := 1; i <= 4; i++ {
		n, ok := tt.AccessNamed(fmt.Sprintf(S("turn.position"), i, 4))
		if !ok {
			t.Fatalf("turn %d tick missing", i)
		}
		if n.Bounds.W < TouchTarget || n.Bounds.H < TouchTarget {
			t.Errorf("turn %d tick is %g×%g, want a thumb target", i, n.Bounds.W, n.Bounds.H)
		}
		if n.Bounds.X < 300 {
			t.Errorf("turn %d tick is at x=%g, want the right rail", i, n.Bounds.X)
		}
	}
	// Jumping through a tick works on the phone too.
	if err := tt.Click(fmt.Sprintf(S("turn.position"), 2, 4)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(64 * 2000 * 1000)
	tt.Frame()
	trigger, _ = tt.AccessNamed(S("turn.title"))
	if trigger.Description != fmt.Sprintf(S("turn.position"), 2, 4) {
		t.Errorf("turn navigator says %q after picking turn 2, want 2/4", trigger.Description)
	}
}

// The phone conversation header keeps the identity in one compact pill and the
// terminal switch plus overflow in one compact pill, leaving the title
// readable even at 320 points with the chat/terminal switch present.
func TestPhoneConversationHeaderStaysCompactAt320(t *testing.T) {
	for _, width := range []float32{320, 360, 390} {
		a := newTestNoSource(t)
		a.platform = "ios"
		attachPhoneHeaderFixture(t, a)
		k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
		a.open(k)
		waitLoad(t, a)
		tt := ui.NewTester(a.View, width, 844)
		tt.Frame()
		title, ok := tt.AccessNamed("Review the build")
		if !ok {
			t.Fatalf("%g: session title missing", width)
		}
		if title.Bounds.W < 60 {
			t.Errorf("%g: title is %g wide, want readable", width, title.Bounds.W)
		}
		n, ok := tt.AccessNamed(S("header.sidebar"))
		if !ok || n.Bounds.W < TouchTarget || n.Bounds.H < TouchTarget || !rectInside(n.Bounds, width, 70) {
			t.Errorf("%g: sidebar opener is %+v", width, n.Bounds)
		}
		more, ok := tt.AccessNamed(S("header.more"))
		if !ok || more.Bounds.W < TouchTarget || more.Bounds.H < TouchTarget || !rectInside(more.Bounds, width, 70) {
			t.Errorf("%g: window overflow is %+v (%v)", width, more.Bounds, ok)
		}
		for _, name := range []string{S("tab.chat"), S("tab.terminal")} {
			n, ok := tt.AccessByRole(ui.RoleRadio, name)
			if !ok || n.Bounds.W < TouchTarget || n.Bounds.H < TouchTarget || !rectInside(n.Bounds, width, 70) {
				t.Errorf("%g: pane switch %q is %+v", width, name, n.Bounds)
			}
		}
		// The title pill and the switch leave no title clipped under the
		// right cluster.
		firstSwitch, _ := tt.AccessByRole(ui.RoleRadio, S("tab.chat"))
		if title.Bounds.X+title.Bounds.W > firstSwitch.Bounds.X+0.5 {
			t.Errorf("%g: title %+v overlaps the switch at x=%g", width, title.Bounds, firstSwitch.Bounds.X)
		}
	}
}

// The phone header's compact chat/terminal switch opens the terminal and
// comes back to chat, tracking the terminal state both ways.
func TestPhoneHeaderSwitchTogglesChatAndTerminal(t *testing.T) {
	a := newTestNoSource(t)
	a.platform = "ios"
	attachPhoneHeaderFixture(t, a)
	k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	term, ok := tt.AccessByRole(ui.RoleRadio, S("tab.terminal"))
	if !ok {
		t.Fatal("phone header has no terminal switch")
	}
	tt.ClickAt(ui.Point{X: term.Bounds.X + term.Bounds.W/2, Y: term.Bounds.Y + term.Bounds.H/2})
	tt.Frame()
	waitTerminal(t, a)
	if !a.termOpen.Get() {
		t.Fatal("the phone header switch did not open the terminal")
	}
	tt.Frame()
	chat, ok := tt.AccessByRole(ui.RoleRadio, S("tab.chat"))
	if !ok {
		t.Fatal("phone terminal header lost its chat switch")
	}
	tt.ClickAt(ui.Point{X: chat.Bounds.X + chat.Bounds.W/2, Y: chat.Bounds.Y + chat.Bounds.H/2})
	tt.Frame()
	if a.termOpen.Get() {
		t.Fatal("the phone header switch did not return to chat")
	}
}
