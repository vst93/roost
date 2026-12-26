package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// The phone window header's overflow holds the open window's actions, and the
// drawer's overflow holds only the list's: the two no longer share one menu.
func TestPhoneWindowOverflowHoldsWindowActionsOnly(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachPhoneHeaderFixture(t, a)
	k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	more, ok := tt.AccessNamed(S("header.more"))
	if !ok {
		t.Fatalf("window header has no overflow: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
	tt.Frame()
	for _, want := range []string{S("header.search"), S("pane.close"), S("header.settings")} {
		if !tt.HasText(want) {
			t.Errorf("window overflow is missing %q: %v", want, tt.Texts())
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// The drawer's overflow is the list's own: no window actions.
	if err := tt.Click(S("header.sidebar")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	drawerMore, ok := tt.AccessNamed(S("header.more"))
	if !ok {
		t.Fatalf("drawer has no overflow: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: drawerMore.Bounds.X + drawerMore.Bounds.W/2, Y: drawerMore.Bounds.Y + drawerMore.Bounds.H/2})
	tt.Frame()
	// "Search" is also the drawer's search field label, so check the actions
	// that only the window menu has.
	for _, banned := range []string{S("pane.close"), a.contentDisclosureMenuLabel()} {
		if tt.HasText(banned) {
			t.Errorf("drawer overflow still offers the window action %q: %v", banned, tt.Texts())
		}
	}
	for _, want := range []string{S("queues.title"), S("menu.refreshAll")} {
		if !tt.HasText(want) {
			t.Errorf("drawer overflow is missing the list action %q: %v", want, tt.Texts())
		}
	}
}

// A finger that lands on a settings field and drags scrolls the page without
// raising the keyboard: only a tap that lifts on the field focuses it and asks
// for the keyboard.
func TestPhoneSettingsFieldFocusesOnTapLiftOnly(t *testing.T) {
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
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	field, ok := tt.AccessByRole(ui.RoleTextField, S("settings.name"))
	if !ok {
		t.Fatal("name field missing")
	}
	p := ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2}
	tt.FingerDown(p)
	tt.Frame()
	if got := tt.TextInputState(); got.Active {
		t.Fatalf("a finger landing on a field raised the keyboard: %+v", got)
	}
	tt.FingerMove(ui.Point{X: p.X, Y: p.Y - 60})
	tt.Frame()
	tt.FingerMove(ui.Point{X: p.X, Y: p.Y - 120})
	tt.Frame()
	tt.FingerUp(ui.Point{X: p.X, Y: p.Y - 120})
	tt.Frame()
	if got := tt.TextInputState(); got.Active {
		t.Fatalf("a swipe from a field raised the keyboard: %+v", got)
	}
	// A tap on the field focuses it and asks for the keyboard.
	field, ok = tt.AccessByRole(ui.RoleTextField, S("settings.name"))
	if !ok {
		t.Fatal("name field missing after scroll")
	}
	if field.Bounds.Y < 90 || field.Bounds.Y+field.Bounds.H > 844-28 {
		t.Fatalf("field moved off screen: %+v", field.Bounds)
	}
	p = ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2}
	tt.FingerDown(p)
	tt.FingerUp(p)
	tt.Frame()
	if got := tt.TextInputState(); !got.Active || got.ShowKeyboard == 0 {
		t.Fatalf("a tap on a field did not ask for the keyboard: %+v", got)
	}
}

// Phone preference cards draw a divider only between their rows: no stray line
// above the first row, and the troughs fit inside the card's padding.
func TestPhonePreferenceCardDividersSitBetweenRowsOnly(t *testing.T) {
	a := phoneSettingsPageFixture(t, settingsGeneralPage)
	a.pal = Dark()
	a.theme = a.pal.Theme(true)
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	language, ok := tt.Find(S("settings.language"))
	if !ok {
		t.Fatal("language row missing")
	}
	// The first row's label starts inside its card, with the card's top
	// border above it and no rule between the border and the label.
	img := tt.Image()
	card := a.pal.conversationCanvas()
	delta := func(x, y int) int {
		p := img.RGBAAt(x, y)
		return absInt(int(p.R)-int(card.R)) + absInt(int(p.G)-int(card.G)) + absInt(int(p.B)-int(card.B))
	}
	cardTop := -1
	for y := int(language.Y) - 1; y > 100; y-- {
		if delta(195, y) <= 3 {
			cardTop = y + 1
			break
		}
	}
	if cardTop < 0 {
		t.Fatal("no card above the language row")
	}
	// Between the card's top edge and the label, the background is the card's
	// flat fill: a divider there would be a lighter (or darker) full-width rule.
	fill := img.RGBAAt(195, cardTop+3)
	for y := cardTop + 4; y < int(language.Y)-2; y++ {
		if got := img.RGBAAt(195, y); got != fill {
			t.Fatalf("stray line inside the card at y=%d: %v, want card fill %v", y, got, fill)
		}
	}
	// Every segmented control stays inside the card's inner width.
	cardLeft, cardRight := 0, 0
	for x := 0; x < 390; x++ {
		if delta(x, cardTop+20) > 3 {
			if cardLeft == 0 {
				cardLeft = x
			}
			cardRight = x
		}
	}
	if cardLeft == 0 || cardRight == 0 {
		t.Fatalf("no card edges found at y=%d", cardTop+20)
	}
	for _, name := range []string{"English", "中文"} {
		n, ok := tt.AccessByRole(ui.RoleRadio, name)
		if !ok {
			t.Fatalf("segmented option %q missing: %v", name, tt.Texts())
		}
		if n.Bounds.X < float32(cardLeft) || n.Bounds.X+n.Bounds.W > float32(cardRight)+0.5 {
			t.Errorf("segmented option %q at %+v overflows its card %d..%d", name, n.Bounds, cardLeft, cardRight)
		}
	}
	tt.Close()
}
