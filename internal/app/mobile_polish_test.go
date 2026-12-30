package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// The phone list's module switch is a bottom dock of liquid-glass segments,
// left of the create key, instead of a menu on the top bar: the top bar keeps
// only the page title, Settings and the list overflow, and the search row is a
// wide glass capsule with only the filter/alert actions beside it.
func TestPhoneListHasModuleDockAndSearchPill(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return workspaceFixture{sent: make(chan string, 4)}, nil
	})
	waitForApp(t, a, func() bool {
		conn, ok := a.client.Conn("herdr")
		return ok && conn.State == client.StateConnected
	})
	a.hasSel.Set(false)
	a.setInventory(inventoryHermes)
	a.refresh()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if !tt.HasText(S("tab.sessions")) {
		t.Fatalf("phone list has no Sessions title: %v", tt.Texts())
	}
	// The module switch is no longer in the top bar.
	for _, info := range tt.AccessAll() {
		if info.Name == inventoryLabel(inventoryHermes) && info.Bounds.W > 0 && info.Bounds.Y < 120 {
			t.Fatalf("the module switch is back in the list header: %+v", info.Bounds)
		}
	}
	// It is a bottom dock, beside the create key, with a segment per module.
	dock, ok := tt.AccessByRole(ui.RoleTabList, S("sidebar.moduleMenu"))
	if !ok {
		t.Fatalf("phone list has no module dock: %v", tt.Texts())
	}
	if dock.Bounds.Y < 600 {
		t.Errorf("module dock is at y=%g, want it at the bottom of the phone", dock.Bounds.Y)
	}
	var hermes ui.Rect
	for _, info := range tt.AccessAll() {
		if info.Name == inventoryLabel(inventoryHermes) && info.Bounds.W > 0 && info.Bounds.Y > 600 {
			if info.Bounds.W < TouchTarget || info.Bounds.H < TouchTarget {
				t.Errorf("module dock segment is %+v, want a thumb target", info.Bounds)
			}
			hermes = info.Bounds
		}
	}
	if hermes.W <= 0 {
		t.Fatalf("module dock has no Hermes segment: %v", tt.Texts())
	}
	if err := tt.Click(inventoryLabel(inventoryHerdr)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.inventory.Peek() != inventoryHerdr {
		t.Fatalf("module dock did not switch inventory: %v", a.inventory.Peek())
	}
	field, ok := tt.AccessByRole(ui.RoleTextField, S("header.search"))
	if !ok {
		t.Fatal("phone search field missing")
	}
	if field.Bounds.W < 170 {
		t.Errorf("phone search field is %g wide, want the row's width beside the filter", field.Bounds.W)
	}
	more, ok := tt.AccessNamed(S("header.more"))
	if !ok {
		t.Fatal("list header overflow missing")
	}
	if more.Bounds.Y > field.Bounds.Y+field.Bounds.H {
		t.Errorf("overflow %+v is below the search row %+v, want it in the header above", more.Bounds, field.Bounds)
	}
}

// With a single visible module the bottom dock is left out entirely: a switch
// that cannot switch anything is noise. The create key keeps its place.
func TestPhoneListModuleDockHiddenWithOneModule(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.hasSel.Set(false)
	a.setSettings(func(s *store.Settings) {
		s.InventoryHidden = []string{"herdr", "history"}
	})
	a.refresh()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTabList, S("sidebar.moduleMenu")); ok {
		t.Error("a single visible module still draws the module dock")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("header.new")); !ok {
		t.Error("the create key left with the dock")
	}
	// The desktop top bar keeps hiding its switch with one module, as before.
	d := newTest(t)
	t.Cleanup(d.client.Close)
	waitSessions(t, d)
	d.hasSel.Set(false)
	d.setSettings(func(s *store.Settings) {
		s.InventoryHidden = []string{"herdr", "history"}
	})
	dtt := ui.NewTester(d.View, 1240, 820)
	dtt.Frame()
	if _, ok := dtt.AccessByRole(ui.RoleTabList, "Options"); ok {
		t.Error("desktop still draws a module selector with one module")
	}
}

// The dock's selection is a travelling glass lens, not a static fill, and the
// source modules wear their vendors' own marks. The lens must animate between
// segments and settle without leaving a signal read outside a binding.
func TestPhoneModuleDockUsesVendorMarksAndTravellingLens(t *testing.T) {
	if got := phoneModuleGlyph(inventoryHermes); got != "hermes-logo" {
		t.Errorf("Hermes dock glyph = %q, want the vendor mark", got)
	}
	if got := phoneModuleGlyph(inventoryHerdr); got != "herdr-logo" {
		t.Errorf("Herdr dock glyph = %q, want the vendor mark", got)
	}
	if got := phoneModuleGlyph(inventoryHistory); got != "history" {
		t.Errorf("History dock glyph = %q, want the history clock", got)
	}
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.hasSel.Set(false)
	a.setInventory(inventoryHermes)
	a.refresh()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(inventoryLabel(inventoryHerdr)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching module dock segments did not start the glass lens")
	}
	tt.Advance(time.Second)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the dock's glass lens never settled")
	}
	if a.inventory.Peek() != inventoryHerdr {
		t.Fatalf("module dock did not switch inventory: %v", a.inventory.Peek())
	}
}

// Opening a phone conversation starts a short page fade instead of swapping
// the whole screen in one frame.
func TestPhonePageNavigationFadesIn(t *testing.T) {
	a := phoneApp(t, "ios")
	a.showSessionList()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	row := sidebarSessionRows(a.sidebarFeed.Peek())[0].Session.Key()
	tt.ClickAt(rowCenter(a, row))
	tt.Frame()
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("opening a conversation on a phone did not start a page transition")
	}
	first := cloneImage(tt.Image())
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the phone page transition never settled")
	}
	if changedRatio(first, tt.Image(), 4) == 0 {
		t.Fatal("the opened conversation looked the same on its first frame and after settling")
	}
}

// A phone dialog rises from the bottom edge instead of scaling from the middle
// of the screen, and carries a visible sheet grabber.
func TestPhoneSheetSlidesUpFromTheBottom(t *testing.T) {
	a := newTest(t)
	a.platform = "ios"
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	a.openShortcutHelp()
	tt.Frame()
	if _, ok := tt.AccessNamed(S("help.title")); !ok {
		t.Fatal("sheet did not open")
	}
	if !tt.Animating() {
		t.Fatal("opening a phone sheet did not start its arrival")
	}
	tt.Frame()
	first := cloneImage(tt.Image())
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the phone sheet arrival never settled")
	}
	if changedRatio(first, tt.Image(), 4) == 0 {
		t.Fatal("the phone sheet looked identical on arrival and at rest")
	}
	settled, _ := tt.AccessNamed(S("help.title"))
	if settled.Bounds.W != 390 {
		t.Errorf("phone sheet width = %g, want the full window", settled.Bounds.W)
	}
}

// The phone's settings index uses grouped cards with taller rows and an icon
// tile, while keeping the page navigation and 44-point targets intact.
func TestPhoneSettingsIndexUsesGroupedCards(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.openSettings()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	sources, ok := tt.AccessByRole(ui.RoleButton, S("settings.sources"))
	if !ok {
		t.Fatal("settings index has no sources row")
	}
	if sources.Bounds.H < 56 {
		t.Errorf("sources row is %g high, want a roomy settings row", sources.Bounds.H)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("settings.appearance")); !ok {
		t.Fatal("settings index has no appearance row")
	}
	// Selecting a row still pushes the page.
	if err := tt.Click(S("settings.appearance")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settingsRoot || a.settingsPage != settingsAppearancePage {
		t.Fatalf("settings row did not open its page: root=%v page=%v", a.settingsRoot, a.settingsPage)
	}
}

func rowCenter(a *App, k core.SessionKey) ui.Point {
	b := a.sidebarRows[k].Bounds()
	return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
}

// A phone's preference page does not repeat the header title as a desktop
// heading and keeps its controls inside a glass card at 320 points.
func TestPhonePreferencePageDropsTheDuplicateHeading(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	waitSessions(t, a)
	a.openSettings()
	tt := ui.NewTester(a.View, 320, 740)
	tt.Frame()
	if err := tt.Click(S("settings.appearance")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	count := 0
	for _, text := range tt.Texts() {
		if text == S("settings.appearance") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("appearance title appears %d times on a phone page, want only the header: %v", count, tt.Texts())
	}
	if !tt.HasText(S("settings.theme")) {
		t.Fatalf("theme preference missing: %v", tt.Texts())
	}
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleText || n.Role == ui.RoleGroup || n.Role == ui.RoleDialog {
			continue
		}
		if n.Bounds.W <= 0 || n.Bounds.H <= 0 {
			continue
		}
		if n.Bounds.X < -0.5 || n.Bounds.X+n.Bounds.W > 320.5 {
			t.Errorf("control %q overflows the 320-point phone: %+v", n.Name, n.Bounds)
		}
	}
}

// The phone terminal is the terminal itself: tapping the page focuses it,
// the keyboard types straight into the pane, and there is no extra line input
// or send button over the terminal.
func TestPhoneTerminalIsDirectTerminalInput(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	f := attachKeyboardFixture(t, a)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if a.term.mobile == nil {
		t.Fatal("phone terminal did not mount its terminal view")
	}
	for _, label := range []string{S("terminal.input"), S("terminal.submit")} {
		if _, ok := tt.AccessNamed(label); ok {
			t.Fatalf("phone terminal still shows the special input control %q", label)
		}
	}
	// The phone's floating key toolbar supplies the keys a soft keyboard lacks.
	for _, label := range []string{"Esc", "Tab", "Ctrl+C"} {
		if _, ok := tt.AccessNamed(label); !ok {
			t.Fatalf("phone terminal key toolbar is missing %q", label)
		}
	}
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok || grid.Bounds.W <= 0 || grid.Bounds.H <= 0 {
		t.Fatalf("phone terminal grid missing: %+v", grid)
	}
	at := ui.Point{X: grid.Bounds.X + grid.Bounds.W/2, Y: grid.Bounds.Y + grid.Bounds.H/2}
	// A single tap only reads/selects the page; the keyboard waits for a double tap.
	tt.ClickAt(at)
	tt.Frame()
	if st := tt.TextInputState(); st.Active {
		t.Fatalf("a single tap focused the terminal for the keyboard: %+v", st)
	}
	tt.ClickAt(at)
	tt.Frame()
	first := tt.TextInputState()
	if !first.Active || first.ShowKeyboard == 0 {
		t.Fatalf("double tapping the terminal did not focus it for the keyboard: %+v", first)
	}
	tt.Type("echo hi")
	deadline := time.After(2 * time.Second)
	select {
	case got := <-f.sent:
		if got != "w1:p1:echo hi:" {
			t.Fatalf("phone terminal sent %q, want direct text input", got)
		}
	case <-deadline:
		t.Fatal("typed text did not reach the terminal")
	}
	tt.Key(0, ui.KeyEnter)
	deadline = time.After(2 * time.Second)
	select {
	case got := <-f.sent:
		if got != "w1:p1::Enter" {
			t.Fatalf("phone terminal sent %q, want Enter", got)
		}
	case <-deadline:
		t.Fatal("Enter did not reach the terminal")
	}
	// One tap on the focused terminal leaves the keyboard alone; a double tap
	// dismisses it, and another double tap brings it back.
	tt.Advance(500 * time.Millisecond)
	tt.ClickAt(at)
	tt.Frame()
	if st := tt.TextInputState(); !st.Active || st.ShowKeyboard != first.ShowKeyboard {
		t.Fatalf("a single tap changed the focused terminal keyboard: %d -> %+v", first.ShowKeyboard, st)
	}
	tt.Advance(500 * time.Millisecond)
	tt.ClickAt(at)
	tt.Frame()
	tt.ClickAt(at)
	tt.Frame()
	if st := tt.TextInputState(); st.Active {
		t.Fatal("double tapping the focused terminal did not dismiss the keyboard")
	}
	tt.Advance(500 * time.Millisecond)
	tt.ClickAt(at)
	tt.Frame()
	tt.ClickAt(at)
	tt.Frame()
	if second := tt.TextInputState(); !second.Active || second.ShowKeyboard == 0 {
		t.Fatalf("double tapping the hidden terminal did not reopen the keyboard: %+v", second)
	}
}

// A phone's split terminal has no sidebar on screen, so each tile carries a
// small label that names its pane.
// WeChat input method's voice input sets the selection it already has between
// partial results on Android. The composer keeps the composition, so every
// partial replaces the last instead of being appended.
func TestPhoneComposerVoiceInputDoesNotDuplicatePartials(t *testing.T) {
	a := phoneApp(t, "android")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("composer.label")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	client := tt.TextInputState().Client
	if client == nil {
		t.Fatal("composer has no text input client")
	}
	setter, ok := client.(interface{ SetTextSelection(ui.TextInputRange) })
	if !ok {
		t.Fatal("composer client cannot set the selection")
	}
	for _, partial := range []string{"语", "语音", "语音输", "语音输入", "语音输入。"} {
		n := ui.UTF16Len(partial)
		client.SetMarkedText(nil, partial, ui.TextInputRange{Start: n, End: n})
		setter.SetTextSelection(client.Selection().Range)
		tt.Frame()
	}
	client.ReplaceText(nil, "语音输入。")
	tt.Frame()
	if got := a.composer.Get(); got != "语音输入。" {
		t.Fatalf("voice input wrote %q, want %q", got, "语音输入。")
	}
}

func TestPhoneSplitScreenLabelsEachPane(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachSplitScreenFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	s, _ := a.client.Session(k)
	a.splitPane(s, adapter.SplitDown)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	for _, title := range []string{"first shell", "second shell"} {
		if !tt.HasText(title) {
			t.Errorf("phone split screen has no label for %q: %v", title, tt.Texts())
		}
	}
}

// A phone terminal is a full-bleed flat panel with no desktop glass inset,
// and a split screen stacks its panes as full-width cards instead of
// squeezing them side by side.
func TestPhoneTerminalDeckEmphasizesActiveBoard(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachSplitScreenFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	grid, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok {
		t.Fatal("phone single terminal grid missing")
	}
	if grid.Bounds.X > 0.5 || grid.Bounds.X+grid.Bounds.W < 389.5 {
		t.Errorf("phone terminal grid %+v does not fill the width", grid.Bounds)
	}
	openPhoneTerminalMenu(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleButton, S("terminal.panes")); !ok {
		t.Fatal("phone terminal overflow has no pane switcher")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	s, _ := a.client.Session(k)
	a.splitPane(s, adapter.SplitRight)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	tt.Frame()
	tt.Frame()
	var grids []ui.Rect
	for _, n := range tt.AccessAll() {
		if n.Name == S("terminal.grid") {
			grids = append(grids, n.Bounds)
		}
	}
	if len(grids) != 2 {
		t.Fatalf("phone deck has %d terminal grids, want 2: %+v", len(grids), grids)
	}
	active, peek := ui.Rect{}, ui.Rect{}
	for _, b := range grids {
		if b.W >= 300 {
			active = b
		} else if b.W > 0 {
			peek = b
		}
	}
	if active.W < 300 || active.H < 300 {
		t.Fatalf("active board is not prominent: %+v (all %+v)", active, grids)
	}
	if peek.W == 0 || peek.W >= active.W/2 {
		t.Fatalf("other pane is not a peeking side card: %+v (active %+v)", peek, active)
	}
	if _, ok := tt.AccessNamed(S("pane.resizeHandle")); ok {
		t.Error("phone split still draws a desktop split divider")
	}
	openPhoneTerminalStage(t, tt)
	firstCard, ok := tt.AccessByRole(ui.RoleButton, "first shell")
	if !ok {
		t.Fatalf("switcher has no card for the first pane: %v", tt.Texts())
	}
	if secondCard, ok := tt.AccessByRole(ui.RoleButton, "second shell"); !ok || secondCard.Bounds.Y <= firstCard.Bounds.Y {
		t.Fatalf("switcher cards are missing or not listed: %+v (%v)", secondCard.Bounds, ok)
	}
	tt.ClickAt(ui.Point{X: firstCard.Bounds.X + firstCard.Bounds.W/2, Y: firstCard.Bounds.Y + firstCard.Bounds.H/2})
	tt.Frame()
	if a.term == nil || a.term.key.ID != "w1:p1" {
		t.Fatalf("switcher did not select the first pane: %+v", a.term)
	}
	if a.mobileDeckStageOpen() {
		t.Fatal("selecting a card left the switcher open")
	}
	if !tt.Animating() {
		t.Fatal("switching boards did not animate the deck")
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("deck switch animation never settled")
	}
}

// A horizontal swipe on the active board moves to the neighbouring pane and
// plays the same deck transition.
func TestPhoneTerminalDeckSwipeSwitchesPanes(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachSplitScreenFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	s, _ := a.client.Session(k)
	a.splitPane(s, adapter.SplitRight)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	tt.Frame()
	tt.Frame()
	if a.term == nil || a.term.key.ID != "w1:p2" {
		t.Fatalf("focused pane after split = %+v", a.term)
	}
	grid := a.term.mobile.grid.Bounds()
	at := ui.Point{X: grid.X + grid.W/2, Y: grid.Y + grid.H/2}
	tt.FingerDown(at)
	tt.FingerMove(ui.Point{X: at.X + 70, Y: at.Y})
	tt.Frame()
	tt.FingerMove(ui.Point{X: at.X + 110, Y: at.Y})
	tt.Frame()
	tt.FingerUp(ui.Point{X: at.X + 110, Y: at.Y})
	tt.Frame()
	if a.term == nil || a.term.key.ID != "w1:p1" {
		t.Fatalf("right swipe did not move to the previous board: %+v", a.term)
	}
	if !tt.Animating() {
		t.Fatal("swipe switch did not animate the deck")
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("swipe transition never settled")
	}
}

// The switcher glass key belongs only to pure terminal pages; an agent pane
// with the chat/terminal toggle does not invite splitting.
func TestPhoneTerminalSwitcherOnlyOnPureTerminalPages(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachPhoneHeaderFixture(t, a)
	k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("terminal.panes")); ok {
		t.Fatal("an agent terminal page exposed the pane switcher")
	}
}

// The switcher overlay can open a new split and the deck/overlay list the new
// pane without leaving the stage view.
func TestPhoneTerminalStageOpensNewSplit(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachSplitRightFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	openPhoneTerminalStage(t, tt)
	split, ok := tt.AccessByRole(ui.RoleButton, S("pane.splitRight"))
	if !ok {
		t.Fatalf("stage has no split right action: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: split.Bounds.X + split.Bounds.W/2, Y: split.Bounds.Y + split.Bounds.H/2})
	tt.Frame()
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	tt.Frame()
	tt.Frame()
	if !a.mobileDeckStageOpen() {
		t.Fatal("creating a split closed the stage overlay")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "second shell"); !ok {
		t.Fatalf("stage did not list the new pane: %v", tt.Texts())
	}
}

// Swiping a stage card left or right past the threshold closes that pane and
// keeps the stage on the remaining board.
func TestPhoneTerminalStageSwipeClosesPane(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	f := attachSplitRightFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	s, _ := a.client.Session(k)
	a.splitPane(s, adapter.SplitRight)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	tt.Frame()
	tt.Frame()
	openPhoneTerminalStage(t, tt)
	card, ok := tt.AccessByRole(ui.RoleButton, "first shell")
	if !ok {
		t.Fatalf("stage has no first pane card: %v", tt.Texts())
	}
	start := ui.Point{X: card.Bounds.X + card.Bounds.W/2, Y: card.Bounds.Y + card.Bounds.H/2}
	tt.FingerDown(start)
	tt.FingerMove(ui.Point{X: start.X - 60, Y: start.Y})
	tt.Frame()
	tt.FingerMove(ui.Point{X: start.X - 130, Y: start.Y})
	tt.Frame()
	tt.FingerUp(ui.Point{X: start.X - 130, Y: start.Y})
	tt.Frame()
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.closed == "w1:p1"
	})
	waitForApp(t, a, func() bool { return len(a.terms) == 1 })
	tt.Frame()
	tt.Frame()
	if a.term == nil || a.term.key.ID != "w1:p2" {
		t.Fatalf("after closing the first pane the remaining pane is %+v", a.term)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "first shell"); ok {
		t.Fatal("closed pane still has a stage card")
	}
}

// Every stage card closes from a small liquid-glass key floating in its
// top-right corner, and only one split direction is offered on a phone.
func TestPhoneTerminalStageHasCornerCloseAndOneSplitDirection(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	attachSplitRightFixture(t, a)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(k)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	s, _ := a.client.Session(k)
	a.splitPane(s, adapter.SplitRight)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	tt.Frame()
	tt.Frame()
	openPhoneTerminalStage(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleButton, S("pane.splitDown")); ok {
		t.Fatal("phone stage still offers split down")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("pane.splitRight")); !ok {
		t.Fatal("phone stage lost its split right action")
	}
	card, ok := tt.AccessByRole(ui.RoleButton, "first shell")
	if !ok {
		t.Fatalf("stage has no first pane card: %v", tt.Texts())
	}
	close, ok := tt.AccessByRole(ui.RoleButton, S("pane.close"))
	if !ok {
		t.Fatalf("stage has no close key: %v", tt.Texts())
	}
	if close.Bounds.W > 36 || close.Bounds.H > 36 {
		t.Errorf("stage close key is %g×%g, want a small corner control", close.Bounds.W, close.Bounds.H)
	}
	if close.Bounds.W > card.Bounds.W/3 {
		t.Errorf("close key width %g is close to the card width %g", close.Bounds.W, card.Bounds.W)
	}
	if close.Bounds.X < card.Bounds.X+card.Bounds.W*.7 || close.Bounds.Y > card.Bounds.Y+card.Bounds.H*.35 {
		t.Errorf("close key %+v is not in the card's top-right corner %+v", close.Bounds, card.Bounds)
	}
	before := a.term.key
	tt.ClickAt(ui.Point{X: close.Bounds.X + close.Bounds.W/2, Y: close.Bounds.Y + close.Bounds.H/2})
	tt.Frame()
	if !a.confirm.open {
		t.Fatal("corner close key did not ask to close the pane")
	}
	if !a.mobileDeckStageOpen() || a.term.key != before {
		t.Fatalf("corner close key also activated the card: stage=%v term=%s", a.mobileDeckStageOpen(), a.term.key.ID)
	}
}

// The expanded terminal key dock pages horizontally between boards with a
// native paged swipe, keeping the two-row layout and leaving a dot indicator.
func TestPhoneTerminalKeyDockPagesBySwipe(t *testing.T) {
	a, tt, f := openPhoneTerminalApp(t)
	first, ok := tt.AccessNamed("Esc")
	if !ok {
		t.Fatal("first key page has no Esc key")
	}
	home, ok := tt.AccessNamed("Home")
	if ok && home.Bounds.W > 0 && home.Bounds.H > 0 {
		t.Fatalf("second key page is visible before swiping: %+v", home.Bounds)
	}
	start := ui.Point{X: first.Bounds.X + first.Bounds.W/2, Y: first.Bounds.Y + first.Bounds.H/2}
	tt.FingerDown(start)
	tt.FingerMove(ui.Point{X: start.X - 80, Y: start.Y})
	tt.Frame()
	tt.FingerMove(ui.Point{X: start.X - 170, Y: start.Y})
	tt.Frame()
	tt.FingerUp(ui.Point{X: start.X - 170, Y: start.Y})
	for i := 0; i < 200 && tt.Animating(); i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	home, ok = tt.AccessNamed("Home")
	if !ok {
		t.Fatal("second key page has no Home key")
	}
	if home.Bounds.X < 0 || home.Bounds.X+home.Bounds.W > 390 {
		t.Fatalf("swiping the key dock did not bring the next board on screen: %+v", home.Bounds)
	}
	if f.sentText() != "" {
		t.Fatalf("swiping across the key dock sent terminal input %q", f.sentText())
	}
	_ = a
}

// Opening the session drawer from a conversation keeps the conversation
// selected underneath; picking another row switches to it and closes the
// drawer, and Escape closes the drawer without changing the selection.
func TestPhoneSessionDrawerSwitchesSessionsWithoutLeavingDetail(t *testing.T) {
	a := phoneApp(t, "ios")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("header.sidebar")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("opening the session drawer did not start its slide-in transition")
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("the session drawer slide-in never settled")
	}
	if !a.mobileDrawerOpen() || !a.hasSel.Get() {
		t.Fatal("opening the drawer changed the selected session or did not open")
	}
	items := a.sidebarItems()
	var target core.SessionKey
	for _, it := range items {
		if !it.header && it.row.Session.ID != "" && it.row.Session.Key() != a.selected.Get() {
			target = it.row.Session.Key()
			break
		}
	}
	if target.ID == "" {
		t.Fatal("fixture has no second session for the drawer")
	}
	row, ok := a.sidebarRows[target]
	if !ok {
		t.Fatalf("drawer did not mount row %v", target)
	}
	b := row.Bounds()
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	if !a.mobileDrawerOpen() {
		t.Fatal("the drawer closed before the selection animation could play")
	}
	if a.selected.Get() != target {
		t.Fatalf("drawer picked %v, want %v", a.selected.Get(), target)
	}
	tt.Advance(MotionDuration)
	tt.Frame()
	if a.mobileDrawerOpen() {
		t.Fatal("picking a session did not close the drawer")
	}
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	// Escape closes the drawer while keeping the open session.
	tt.Click(S("header.sidebar"))
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	if !a.mobileDrawerOpen() {
		t.Fatal("drawer did not reopen")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.mobileDrawerOpen() || !a.hasSel.Get() || a.selected.Get() != target {
		t.Fatal("Escape should close the drawer and keep the conversation")
	}
	// Tapping the scrim closes the drawer as well.
	tt.Click(S("header.sidebar"))
	tt.Advance(MotionOverlay * 2)
	tt.Frame()
	tt.Press(ui.Point{X: 375, Y: 400}, 0)
	tt.Frame()
	tt.Release(ui.Point{X: 375, Y: 400})
	tt.Frame()
	if a.mobileDrawerOpen() || a.selected.Get() != target {
		t.Fatal("tapping the scrim did not close the drawer")
	}
}

// The phone composer keeps one copy of an input-method composition and a run
// of backspaces clears the whole draft, matching a native text field.
func TestPhoneComposerHandlesCompositionAndBackspace(t *testing.T) {
	a := phoneApp(t, "ios")
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("composer.label")); err != nil {
		t.Fatal(err)
	}
	tt.Compose("你好", 2)
	tt.Compose("你好世界", 4)
	tt.Type("你好世界")
	if got := a.composer.Get(); got != "你好世界" {
		t.Fatalf("composition committed %q, want one copy", got)
	}
	for range len([]rune("你好世界")) {
		tt.Key(0, ui.KeyBackspace)
	}
	if got := a.composer.Get(); got != "" {
		t.Fatalf("holding backspace left %q, want an empty draft", got)
	}
}
