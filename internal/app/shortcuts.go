package app

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// Primary modifier names stored in settings. The empty value follows the
// platform: Ctrl on Windows and Linux, Command (Super) on macOS.
const (
	primaryCtrl  = "ctrl"
	primarySuper = "super"
	primaryAlt   = "alt"
)

func defaultPrimaryName(goos string) string {
	if goos == "darwin" {
		return primarySuper
	}
	return primaryCtrl
}

// resolvePrimaryModifier reads a stored primary modifier name, falling back
// to the platform default. The goos argument keeps the rule testable away
// from the host platform.
func resolvePrimaryModifier(stored, goos string) ui.Modifiers {
	switch strings.ToLower(strings.TrimSpace(stored)) {
	case "ctrl", "control":
		return ui.Ctrl
	case "super", "cmd", "command", "meta", "win":
		return ui.Super
	case "alt", "option":
		return ui.Alt
	}
	if defaultPrimaryName(goos) == primarySuper {
		return ui.Super
	}
	return ui.Ctrl
}

func resolvePrimaryName(stored, goos string) string {
	switch strings.ToLower(strings.TrimSpace(stored)) {
	case "ctrl", "control":
		return primaryCtrl
	case "super", "cmd", "command", "meta", "win":
		return primarySuper
	case "alt", "option":
		return primaryAlt
	}
	return defaultPrimaryName(goos)
}

func primaryModifierIndex(stored, goos string) int {
	switch resolvePrimaryName(stored, goos) {
	case primarySuper:
		return 1
	case primaryAlt:
		return 2
	default:
		return 0
	}
}

func primaryModifierSuperLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return S("shortcuts.modCommand")
	case "windows":
		return S("shortcuts.modWin")
	default:
		return S("shortcuts.modSuper")
	}
}

func primaryModifierOptionLabels() []string {
	return []string{"Ctrl", primaryModifierSuperLabel(), "Alt"}
}

// shortcutActionDef is one desktop command whose key chord the person can set
// in Settings. ids are stable because they key the saved overrides; labels
// and hints are i18n keys. run reads the state when the key is pressed.
type shortcutActionDef struct {
	id    string
	group string
	label string
	hint  string
	slot  int
	def   func(goos string, primary ui.Modifiers) ui.KeyShortcut
	run   func(*App)
}

func primaryChord(key ui.Key, extra ui.Modifiers) func(string, ui.Modifiers) ui.KeyShortcut {
	return func(_ string, primary ui.Modifiers) ui.KeyShortcut {
		return ui.KeyShortcut{Mods: primary | extra, Key: key}
	}
}

func fixedChord(mods ui.Modifiers, key ui.Key) func(string, ui.Modifiers) ui.KeyShortcut {
	return func(string, ui.Modifiers) ui.KeyShortcut {
		return ui.KeyShortcut{Mods: mods, Key: key}
	}
}

func backChord(goos string, primary ui.Modifiers) ui.KeyShortcut {
	if goos == "darwin" {
		// Command+[ is the Mac's back chord; Command+Left is line start in
		// every text field, so binding back there would steal editing.
		return ui.KeyShortcut{Mods: primary, Key: ui.KeyBracketLeft}
	}
	return ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyLeft}
}

func forwardChord(goos string, primary ui.Modifiers) ui.KeyShortcut {
	if goos == "darwin" {
		return ui.KeyShortcut{Mods: primary, Key: ui.KeyBracketRight}
	}
	return ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyRight}
}

var shortcutActionGroups = []string{"essentials", "sessions", "panels"}

func sessionSlotActionDef(n int) shortcutActionDef {
	return shortcutActionDef{
		id:    fmt.Sprintf("session%d", n),
		group: "sessions",
		label: "shortcuts.sessionSlot",
		hint:  "shortcuts.sessionSlotHint",
		slot:  n,
		def:   primaryChord(ui.Key(int(ui.Key1)+n-1), 0),
		run:   func(a *App) { a.shortcutOpenSessionSlot(n) },
	}
}

func buildShortcutActionList() []shortcutActionDef {
	list := []shortcutActionDef{
		// Frequently used commands come first.
		{id: "search", group: "essentials", label: "shortcuts.search", hint: "help.search", def: primaryChord(ui.KeyK, 0), run: (*App).shortcutSearch},
		{id: "find", group: "essentials", label: "shortcuts.find", hint: "help.find", def: primaryChord(ui.KeyF, 0), run: (*App).shortcutFind},
		{id: "newChat", group: "essentials", label: "header.new", hint: "shortcuts.newChatHint", def: primaryChord(ui.KeyN, 0), run: (*App).shortcutNewChat},
		{id: "close", group: "essentials", label: "shortcuts.close", hint: "shortcuts.closeHint", def: primaryChord(ui.KeyW, 0), run: (*App).shortcutClose},
		{id: "closeWindow", group: "essentials", label: "shortcuts.closeWindow", hint: "shortcuts.closeWindowHint", def: primaryChord(ui.KeyW, ui.Shift), run: (*App).shortcutCloseWindow},
		{id: "settings", group: "essentials", label: "settings.title", hint: "help.settings", def: primaryChord(ui.KeyComma, 0), run: (*App).shortcutOpenSettings},
		{id: "guide", group: "essentials", label: "help.title", hint: "help.guideHint", def: fixedChord(0, ui.KeyF1), run: (*App).shortcutOpenGuide},
		// Session switching and navigation.
		{id: "prevSession", group: "sessions", label: "shortcuts.prevSession", hint: "shortcuts.sessionHint", def: primaryChord(ui.KeyPageUp, 0), run: func(a *App) { a.shortcutStepSession(-1) }},
		{id: "nextSession", group: "sessions", label: "shortcuts.nextSession", hint: "shortcuts.sessionHint", def: primaryChord(ui.KeyPageDown, 0), run: func(a *App) { a.shortcutStepSession(1) }},
	}
	for n := 1; n <= 9; n++ {
		list = append(list, sessionSlotActionDef(n))
	}
	list = append(list,
		shortcutActionDef{id: "back", group: "sessions", label: "nav.back", hint: "help.trail", def: backChord, run: (*App).shortcutBack},
		shortcutActionDef{id: "forward", group: "sessions", label: "nav.forward", hint: "help.trail", def: forwardChord, run: (*App).shortcutForward},
		shortcutActionDef{id: "needs", group: "sessions", label: "sidebar.nextNeedsLabel", hint: "help.needs", def: primaryChord(ui.KeyJ, ui.Shift), run: (*App).shortcutNeeds},
		shortcutActionDef{id: "inventory", group: "sessions", label: "help.inventory", hint: "help.inventoryHint", def: primaryChord(ui.KeyH, ui.Shift), run: (*App).shortcutCycleInventory},
		shortcutActionDef{id: "terminal", group: "sessions", label: "help.terminal", hint: "help.terminalHint", def: primaryChord(ui.KeyT, ui.Shift), run: (*App).shortcutToggleTerminal},
		shortcutActionDef{id: "refresh", group: "sessions", label: "header.refresh", hint: "shortcuts.refreshHint", def: primaryChord(ui.KeyR, 0), run: (*App).shortcutRefresh},
		// Lower-frequency panels and local data.
		shortcutActionDef{id: "drafts", group: "panels", label: "drafts.title", hint: "help.drafts", def: primaryChord(ui.KeyD, ui.Shift), run: (*App).shortcutDrafts},
		shortcutActionDef{id: "queues", group: "panels", label: "queues.title", hint: "help.queues", def: primaryChord(ui.KeyO, ui.Shift), run: (*App).shortcutQueues},
	)
	return list
}

var shortcutActionList []shortcutActionDef

func init() { shortcutActionList = buildShortcutActionList() }

func shortcutDefByID(id string) (shortcutActionDef, bool) {
	for _, def := range shortcutActionList {
		if def.id == id {
			return def, true
		}
	}
	return shortcutActionDef{}, false
}

func shortcutActionLabel(def shortcutActionDef) string {
	label := S(def.label)
	if def.slot > 0 {
		return fmt.Sprintf(label, def.slot)
	}
	return label
}

func shortcutActionHint(def shortcutActionDef) string {
	return S(def.hint)
}

func effectiveShortcutFor(s store.Settings, goos, id string) ui.KeyShortcut {
	def, ok := shortcutDefByID(id)
	if !ok {
		return ui.KeyShortcut{}
	}
	primary := resolvePrimaryModifier(s.PrimaryModifier, goos)
	chord := def.def(goos, primary)
	if raw, ok := s.Shortcuts[id]; ok {
		if raw == "" {
			return ui.KeyShortcut{}
		}
		if parsed, err := ui.ParseKeyShortcut(raw); err == nil {
			return parsed
		}
	}
	return chord
}

func (a *App) shortcutSettings() store.Settings {
	if a == nil || a.settings == nil {
		return store.Settings{}
	}
	return a.settings.Get()
}

// shortcutChord is the chord currently bound to id on this platform.
func (a *App) shortcutChord(id string) ui.KeyShortcut {
	return effectiveShortcutFor(a.shortcutSettings(), runtime.GOOS, id)
}

func shortcutHasOverride(s store.Settings, id string) bool {
	_, ok := s.Shortcuts[id]
	return ok
}

func shortcutCustomized(s store.Settings, goos string) bool {
	if len(s.Shortcuts) != 0 {
		return true
	}
	return resolvePrimaryName(s.PrimaryModifier, goos) != defaultPrimaryName(goos)
}

func shortcutSettingsChanged(before, after store.Settings) bool {
	if before.PrimaryModifier != after.PrimaryModifier || len(before.Shortcuts) != len(after.Shortcuts) {
		return true
	}
	for k, v := range before.Shortcuts {
		if after.Shortcuts[k] != v {
			return true
		}
		if _, ok := after.Shortcuts[k]; !ok {
			return true
		}
	}
	return false
}

// shortcutDisplay writes a chord in the guide's compact style, platform
// specific but using words instead of macOS symbols: "Ctrl+Shift+D" on Linux
// and "Cmd+Shift+D" on macOS.
func shortcutModsDisplay(goos string, mods ui.Modifiers) string {
	var parts []string
	if mods&ui.Super != 0 {
		switch goos {
		case "darwin":
			parts = append(parts, "Cmd")
		case "windows":
			parts = append(parts, "Win")
		default:
			parts = append(parts, "Super")
		}
	}
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	return strings.Join(parts, "+")
}

func shortcutDisplay(goos string, chord ui.KeyShortcut) string {
	if chord.IsZero() {
		return ""
	}
	mods := shortcutModsDisplay(goos, chord.Mods)
	key := shortcutKeyDisplay(chord.Key)
	switch {
	case mods == "":
		return key
	case key == "":
		return mods
	default:
		return mods + "+" + key
	}
}

func shortcutKeyDisplay(k ui.Key) string {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		return string(rune('0' + k - ui.Key0))
	case k >= ui.KeyF1 && k <= ui.KeyF12:
		return fmt.Sprintf("F%d", int(k-ui.KeyF1)+1)
	}
	switch k {
	case ui.KeyEnter:
		return "Enter"
	case ui.KeyEscape:
		return "Escape"
	case ui.KeyBackspace:
		return "Backspace"
	case ui.KeyTab:
		return "Tab"
	case ui.KeySpace:
		return "Space"
	case ui.KeyDelete:
		return "Delete"
	case ui.KeyHome:
		return "Home"
	case ui.KeyEnd:
		return "End"
	case ui.KeyPageUp:
		return "PageUp"
	case ui.KeyPageDown:
		return "PageDown"
	case ui.KeyLeft:
		return "←"
	case ui.KeyRight:
		return "→"
	case ui.KeyUp:
		return "Up"
	case ui.KeyDown:
		return "Down"
	case ui.KeyMinus:
		return "-"
	case ui.KeyEqual:
		return "="
	case ui.KeyComma:
		return ","
	case ui.KeyPeriod:
		return "."
	case ui.KeySlash:
		return "/"
	case ui.KeyBracketLeft:
		return "["
	case ui.KeyBracketRight:
		return "]"
	}
	return ""
}

type shortcutBinding struct {
	id    string
	chord ui.KeyShortcut
}

// registeredShortcuts returns the effective, de-duplicated bindings in action
// order: an earlier action keeps a chord if a hand-edited settings file gave
// two actions the same keys.
func (a *App) registeredShortcuts() []shortcutBinding {
	s := a.shortcutSettings()
	seen := map[ui.KeyShortcut]bool{}
	var out []shortcutBinding
	for _, def := range shortcutActionList {
		chord := effectiveShortcutFor(s, runtime.GOOS, def.id)
		if chord.IsZero() || seen[chord] {
			continue
		}
		seen[chord] = true
		out = append(out, shortcutBinding{id: def.id, chord: chord})
	}
	return out
}

func (a *App) shortcutRegistrationKey() string {
	var b strings.Builder
	for _, binding := range a.registeredShortcuts() {
		fmt.Fprintf(&b, "%s=%s;", binding.id, binding.chord.Accelerator())
	}
	return b.String()
}

func (a *App) performShortcut(id string) {
	def, ok := shortcutDefByID(id)
	if !ok || def.run == nil {
		return
	}
	def.run(a)
}

// shortcutIDFor reports the action a chord currently runs, if any. It reads
// the same de-duplicated bindings registered with the window, so a hand-edited
// duplicate keeps the earlier action there too.
func (a *App) shortcutIDFor(mods ui.Modifiers, key ui.Key) string {
	for _, binding := range a.registeredShortcuts() {
		if binding.chord.Mods == mods && binding.chord.Key == key {
			return binding.id
		}
	}
	return ""
}

// handleShortcutKey runs a configurable shortcut before a focused text field
// or terminal consumes the chord for its own editing. On Linux and Windows
// text fields take Ctrl+A/C/V/X/Z and terminal grids take nearly every
// Control chord; checking here makes an explicitly configured app command win
// on every platform. Elements call this from OnTextKey or OnKey and return
// true when it handled the key.
func (a *App) handleShortcutKey(mods ui.Modifiers, key ui.Key) bool {
	if key == ui.KeyUnknown {
		return false
	}
	// A dialog, menu or panel overlay holds the window's shortcuts while it
	// is open; the engine does that for ui.Shortcut, and this direct path
	// must not run the background command behind them.
	if c := ui.Current(); c != nil && c.FocusInOverlay() {
		return false
	}
	id := a.shortcutIDFor(mods, key)
	if id == "" {
		return false
	}
	a.performShortcut(id)
	return true
}

// shortcutSearch keeps the old platform rule: on platforms where the terminal
// grid does not pass Ctrl to the window, Ctrl+K stays with the terminal.
func (a *App) shortcutSearch() {
	if runtime.GOOS != "darwin" && a.terminalHasKeyboardFocus() {
		return
	}
	a.focusSidebarSearch()
}

func (a *App) shortcutDrafts() {
	if a.screen.Get() != ScreenChat || a.newChat.open || a.confirm.open {
		return
	}
	a.openDrafts()
}

func (a *App) shortcutQueues() {
	if a.screen.Get() != ScreenChat || a.newChat.open || a.confirm.open {
		return
	}
	a.openQueues()
}

func (a *App) shortcutNeeds() {
	if a.newChat.open || a.confirm.open {
		return
	}
	a.nextNeeds()
}

func (a *App) shortcutBack() {
	if !a.navigationBlocked() {
		a.navigateConversation(-1)
	}
}

func (a *App) shortcutForward() {
	if !a.navigationBlocked() {
		a.navigateConversation(1)
	}
}

func (a *App) shortcutOpenSettings() {
	a.openSettings()
}

func (a *App) shortcutCycleInventory() {
	if a.navigationBlocked() {
		return
	}
	if wide() || !a.hasSel.Get() {
		a.cycleInventory()
		return
	}
	a.showSessionList()
	if !a.hasSel.Get() {
		a.cycleInventory()
	}
}

func (a *App) shortcutToggleTerminal() {
	a.toggleTerminalShortcut()
}

func (a *App) shortcutRefresh() {
	if a.screen.Get() != ScreenChat || a.shortcutHelpBlocked() || a.shortcutPanel != nil || a.attachmentPreview != nil {
		return
	}
	if a.hasSel.Get() {
		a.refreshSource(a.selected.Get().Source)
	}
}

func (a *App) shortcutNewChat() {
	if a.navigationBlocked() {
		return
	}
	a.openNewChat()
}

func (a *App) shortcutOpenGuide() {
	a.openShortcutHelp()
}

func (a *App) shortcutFind() {
	if a.screen.Get() != ScreenChat || a.termOpen.Get() || a.shortcutPanel != nil || a.herdrGuide != nil || a.requestPanel != nil || a.titlePanel != nil || a.paneLabelPanel != nil || a.confirm.open || a.drafts != nil || a.queues != nil || a.newChat.open || a.localRecovery || a.attachmentPreview != nil {
		return
	}
	a.openFind()
}

func (a *App) shortcutCloseWindow() {
	if a.confirm.open {
		return
	}
	a.closeDesktopWindow()
}

func (a *App) closeDesktopWindow() {
	if a.win != nil {
		a.win.Close()
	}
}

// shortcutClose is the window-level close: it closes the selected closable
// pane through the same confirmation path as the header's close button, and
// falls back to closing the window when there is no pane to close. While a
// close confirmation is showing, the same shortcut means "yes, close now".
func (a *App) shortcutClose() {
	if a.confirm.open {
		if a.confirm.closeShortcut {
			a.quickCloseConfirm()
		}
		return
	}
	if a.requestPanel != nil || a.titlePanel != nil || a.paneLabelPanel != nil || a.shortcutPanel != nil || a.herdrGuide != nil || a.attachmentPreview != nil || a.newChat.open || a.queueDetail != nil || a.queues != nil || a.drafts != nil || a.localRecovery {
		return
	}
	if a.screen.Get() == ScreenChat {
		if s, ok := a.session(); ok && a.closable(s) {
			a.requestCloseSession(s)
			return
		}
	}
	a.closeDesktopWindow()
}

func (a *App) shortcutStepSession(delta int) {
	if a.navigationBlocked() {
		return
	}
	var keys []core.SessionKey
	for _, it := range a.sidebarItems() {
		if it.header || it.row.Session.ID == "" {
			continue
		}
		keys = append(keys, it.row.Session.Key())
	}
	if len(keys) == 0 {
		return
	}
	at := -1
	for i, k := range keys {
		if a.hasSel.Get() && k == a.selected.Get() {
			at = i
			break
		}
	}
	next := 0
	if at >= 0 {
		next = (at + delta + len(keys)) % len(keys)
	} else if delta < 0 {
		next = len(keys) - 1
	}
	a.open(keys[next])
}

func (a *App) shortcutOpenSessionSlot(n int) {
	if a.navigationBlocked() || n < 1 {
		return
	}
	index := n - 1
	count := 0
	for _, it := range a.sidebarItems() {
		if it.header {
			continue
		}
		if count == index {
			a.open(it.row.Session.Key())
			return
		}
		count++
	}
}
