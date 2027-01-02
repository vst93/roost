package app

import (
	"fmt"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

// mobileTerminalKeyGroup is one set of extra keys the phone terminal dock
// offers, split into one or more swipe pages of two rows each. A soft keyboard
// has no Esc, Tab, arrows, paging keys, function keys or many punctuation
// symbols, so the dock sends them into the same VT emulator as typed text.
// Grouping by what a key does keeps plain arrows on their own page, with Up
// above Down and Left/Right beside them, and Ctrl+arrows on a separate page
// instead of mixing the two, rather than a flat list.
type mobileTerminalKeyGroup struct {
	nameKey string
	boards  [][2][]mobileTerminalKey
}

// mobileTerminalKeyHeight keeps the dock's three rows compact while leaving
// each key a wide, flat bar rather than a square tile.
const (
	mobileTerminalKeyHeight float32 = 36
	mobileTerminalKeyGap    float32 = Space4
)

func mobileNamedKey(label, tooltip string, key uv.Key) mobileTerminalKey {
	return mobileTerminalKey{label: label, tooltip: tooltip, key: key}
}

func mobileArrowKey(labelKey, glyph string, code rune) mobileTerminalKey {
	label := S(labelKey)
	return mobileTerminalKey{label: label, tooltip: label, glyph: glyph, key: uv.Key{Code: code}}
}

func mobileSymbolKey(symbol string) mobileTerminalKey {
	code := []rune(symbol)[0]
	return mobileTerminalKey{label: symbol, tooltip: symbol, key: uv.Key{Code: code, Text: symbol}}
}

var mobileTerminalKeyGroups = []mobileTerminalKeyGroup{
	{nameKey: "terminal.keyGroupKeys", boards: [][2][]mobileTerminalKey{
		{
			{
				mobileNamedKey("Esc", "Esc", uv.Key{Code: uv.KeyEscape}),
				mobileNamedKey("Tab", "Tab", uv.Key{Code: uv.KeyTab}),
				mobileNamedKey("S-Tab", "Shift+Tab", uv.Key{Code: uv.KeyTab, Mod: uv.ModShift}),
				mobileNamedKey("Bksp", "Backspace", uv.Key{Code: uv.KeyBackspace}),
				mobileNamedKey("Del", "Delete", uv.Key{Code: uv.KeyDelete}),
				mobileNamedKey("Enter", "Enter", uv.Key{Code: uv.KeyEnter}),
			},
			{
				mobileNamedKey("Ins", "Insert", uv.Key{Code: uv.KeyInsert}),
				mobileNamedKey("Ctrl+C", "Ctrl+C", uv.Key{Code: 'c', Mod: uv.ModCtrl}),
				mobileNamedKey("Ctrl+D", "Ctrl+D", uv.Key{Code: 'd', Mod: uv.ModCtrl}),
				mobileNamedKey("Ctrl+Z", "Ctrl+Z", uv.Key{Code: 'z', Mod: uv.ModCtrl}),
				mobileNamedKey("Ctrl+L", "Ctrl+L", uv.Key{Code: 'l', Mod: uv.ModCtrl}),
				mobileNamedKey("Ctrl+R", "Ctrl+R", uv.Key{Code: 'r', Mod: uv.ModCtrl}),
			},
		},
		{
			{
				mobileNamedKey("Ctrl+A", "Ctrl+A", uv.Key{Code: 'a', Mod: uv.ModCtrl}),
				mobileNamedKey("Ctrl+E", "Ctrl+E", uv.Key{Code: 'e', Mod: uv.ModCtrl}),
				mobileNamedKey("Ctrl+U", "Ctrl+U", uv.Key{Code: 'u', Mod: uv.ModCtrl}),
				mobileNamedKey("Ctrl+K", "Ctrl+K", uv.Key{Code: 'k', Mod: uv.ModCtrl}),
				mobileNamedKey("Ctrl+W", "Ctrl+W", uv.Key{Code: 'w', Mod: uv.ModCtrl}),
				mobileNamedKey("Ctrl+Y", "Ctrl+Y", uv.Key{Code: 'y', Mod: uv.ModCtrl}),
			},
			{
				mobileNamedKey("M-B", "Alt+B", uv.Key{Code: 'b', Mod: uv.ModAlt}),
				mobileNamedKey("M-F", "Alt+F", uv.Key{Code: 'f', Mod: uv.ModAlt}),
				mobileNamedKey("M-D", "Alt+D", uv.Key{Code: 'd', Mod: uv.ModAlt}),
				mobileNamedKey("M-Bksp", "Alt+Backspace", uv.Key{Code: uv.KeyBackspace, Mod: uv.ModAlt}),
				mobileNamedKey("Ctrl+O", "Ctrl+O", uv.Key{Code: 'o', Mod: uv.ModCtrl}),
				mobileNamedKey("Ctrl+X", "Ctrl+X", uv.Key{Code: 'x', Mod: uv.ModCtrl}),
			},
		},
	}},
	{nameKey: "terminal.keyGroupNav", boards: [][2][]mobileTerminalKey{
		{
			{
				mobileNamedKey("Home", "Home", uv.Key{Code: uv.KeyHome}),
				mobileArrowKey("terminal.keyUp", "arrow-up", uv.KeyUp),
				mobileNamedKey("End", "End", uv.Key{Code: uv.KeyEnd}),
				mobileNamedKey("PgUp", "Page Up", uv.Key{Code: uv.KeyPgUp}),
			},
			{
				mobileArrowKey("terminal.keyLeft", "arrow-left", uv.KeyLeft),
				mobileArrowKey("terminal.keyDown", "arrow-down", uv.KeyDown),
				mobileArrowKey("terminal.keyRight", "arrow-right", uv.KeyRight),
				mobileNamedKey("PgDn", "Page Down", uv.Key{Code: uv.KeyPgDown}),
			},
		},
	}},
	{nameKey: "terminal.keyGroupCtrlNav", boards: [][2][]mobileTerminalKey{
		{
			{
				mobileNamedKey("C-Home", "Ctrl+Home", uv.Key{Code: uv.KeyHome, Mod: uv.ModCtrl}),
				mobileNamedKey("C-↑", "Ctrl+Up", uv.Key{Code: uv.KeyUp, Mod: uv.ModCtrl}),
				mobileNamedKey("C-End", "Ctrl+End", uv.Key{Code: uv.KeyEnd, Mod: uv.ModCtrl}),
			},
			{
				mobileNamedKey("C-←", "Ctrl+Left", uv.Key{Code: uv.KeyLeft, Mod: uv.ModCtrl}),
				mobileNamedKey("C-↓", "Ctrl+Down", uv.Key{Code: uv.KeyDown, Mod: uv.ModCtrl}),
				mobileNamedKey("C-→", "Ctrl+Right", uv.Key{Code: uv.KeyRight, Mod: uv.ModCtrl}),
			},
		},
	}},
	{nameKey: "terminal.keyGroupSymbols", boards: [][2][]mobileTerminalKey{
		{
			{
				mobileSymbolKey("/"), mobileSymbolKey("-"), mobileSymbolKey("_"),
				mobileSymbolKey("|"), mobileSymbolKey("~"), mobileSymbolKey("\\"),
			},
			{
				mobileSymbolKey("$"), mobileSymbolKey("#"), mobileSymbolKey("&"),
				mobileSymbolKey(";"), mobileSymbolKey(":"), mobileSymbolKey("*"),
			},
		},
		{
			{
				mobileSymbolKey("\""), mobileSymbolKey("'"), mobileSymbolKey("("),
				mobileSymbolKey(")"), mobileSymbolKey("["), mobileSymbolKey("]"),
			},
			{
				mobileSymbolKey("{"), mobileSymbolKey("}"), mobileSymbolKey("<"),
				mobileSymbolKey(">"), mobileSymbolKey("="), mobileSymbolKey("+"),
			},
		},
		{
			{
				mobileSymbolKey("!"), mobileSymbolKey("@"), mobileSymbolKey("%"),
			},
			{
				mobileSymbolKey("^"), mobileSymbolKey("`"), mobileSymbolKey("?"),
			},
		},
	}},
	{nameKey: "terminal.keyGroupFn", boards: [][2][]mobileTerminalKey{
		{
			{
				mobileNamedKey("F1", "F1", uv.Key{Code: uv.KeyF1}),
				mobileNamedKey("F2", "F2", uv.Key{Code: uv.KeyF2}),
				mobileNamedKey("F3", "F3", uv.Key{Code: uv.KeyF3}),
				mobileNamedKey("F4", "F4", uv.Key{Code: uv.KeyF4}),
				mobileNamedKey("F5", "F5", uv.Key{Code: uv.KeyF5}),
				mobileNamedKey("F6", "F6", uv.Key{Code: uv.KeyF6}),
			},
			{
				mobileNamedKey("F7", "F7", uv.Key{Code: uv.KeyF7}),
				mobileNamedKey("F8", "F8", uv.Key{Code: uv.KeyF8}),
				mobileNamedKey("F9", "F9", uv.Key{Code: uv.KeyF9}),
				mobileNamedKey("F10", "F10", uv.Key{Code: uv.KeyF10}),
				mobileNamedKey("F11", "F11", uv.Key{Code: uv.KeyF11}),
				mobileNamedKey("F12", "F12", uv.Key{Code: uv.KeyF12}),
			},
		},
	}},
}

// mobileTerminalKeysAll is every key of every board, in dock order.
func mobileTerminalKeysAll() []mobileTerminalKey {
	var out []mobileTerminalKey
	for _, b := range mobileTerminalKeyBoards() {
		for _, row := range b.rows {
			out = append(out, row...)
		}
	}
	return out
}

// mobileTerminalKeyBoard is one page of the dock's swipe: two rows of keys
// belonging to one group.
type mobileTerminalKeyBoard struct {
	group int
	id    int
	rows  [2][]mobileTerminalKey
}

func mobileTerminalKeyBoards() []mobileTerminalKeyBoard {
	var out []mobileTerminalKeyBoard
	for gi, g := range mobileTerminalKeyGroups {
		for id, rows := range g.boards {
			out = append(out, mobileTerminalKeyBoard{group: gi, id: id, rows: rows})
		}
	}
	if len(out) == 0 {
		out = append(out, mobileTerminalKeyBoard{})
	}
	return out
}

// mobileTerminalKeyLayout works out the dock's page width for a phone width
// and how many swipe pages it holds.
func mobileTerminalKeyLayout(winW, safeLeft, safeRight float32) (pageW float32, pages int) {
	pageW = max(float32(220), winW-safeLeft-safeRight-2*Space8-2*Space4)
	pages = len(mobileTerminalKeyBoards())
	return pageW, pages
}

// mobileTerminalKeys docks the phone terminal's extra-key toolbar at the
// bottom of the page. It sits in the layout below the terminal rather than
// floating over its corner: when it opens, the terminal card gives up the
// height instead of having its last rows covered. Each board is a named group
// of keys (arrows together, Ctrl chords together): swipe left/right to move
// between them, with the group's name and a dot per board above. The hide key
// rides in that header row so it is reachable from every board, not only the
// first. Collapsed, it leaves only a thumb-sized keyboard button and remembers
// that choice across visits and launches.
func (a *App) mobileTerminalKeys(t *termPane) {
	if t == nil || !a.phone() {
		return
	}
	collapsed := func() bool {
		if a.terminalKeysCollapsed == nil {
			return false
		}
		return a.terminalKeysCollapsed.Get()
	}
	scroll := ui.NewScrollState()
	winW, _ := windowSize()
	safe := ui.Current().SafeArea().Peek()
	pageW, pages := mobileTerminalKeyLayout(winW, safe.Left, safe.Right)
	boards := mobileTerminalKeyBoards()
	keyH := mobileTerminalKeyHeight
	pageIndex := func() int {
		if pageW <= 0 {
			return 0
		}
		i := int((scroll.X() / pageW) + .5)
		if i < 0 {
			i = 0
		}
		if i >= pages {
			i = pages - 1
		}
		return i
	}
	ui.Column().Key("phone-terminal-keys").Style(
		style.Width(style.Fill), style.NoShrink(true), style.Padding(Space4, Space8),
		style.Gap(Space4), style.Background(a.pal.conversationCanvas()), style.ZIndex(3),
	).Children(func() {
		ui.Show(func() bool { return !collapsed() }, func() {
			panel := ui.Column().Style(
				style.Width(style.Fill), style.Padding(Space4), style.Gap(Space4),
				style.Background(a.pal.Panel), style.Radius(RadiusCard),
			)
			panel.Children(func() {
				// The dock's header: sticky modifier keys (tap to arm for the
				// next key, long press to lock), the current group's name and
				// dots, and the hide key at the trailing edge.
				ui.Row().Key("phone-terminal-key-header").Style(
					style.Width(style.Fill), style.Height(keyH), style.Padding(0, Space4, 0, Space8),
					style.Gap(Space4), style.Align(style.Center),
				).Children(func() {
					for _, m := range []struct {
						label string
						mod   ui.Modifiers
					}{{"Ctrl", ui.Ctrl}, {"Alt", ui.Alt}, {"Shift", ui.Shift}} {
						m := m
						a.mobileTerminalModKey(t, m.label, m.mod)
					}
					ui.Text(func() string {
						a.rev.Get()
						i := pageIndex()
						if i < 0 || i >= len(boards) {
							return ""
						}
						return S(mobileTerminalKeyGroups[boards[i].group].nameKey)
					}).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.TextColor(a.pal.Text2), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…")).AccessHidden(true)
					a.mobileTerminalKeysHide(collapsed)
				})
				boardsRow := ui.Row().Key("phone-terminal-key-pages").ScrollSnap(style.SnapPaged).TrackScroll(scroll).Scrollbars(false).Style(
					style.Width(style.Fill), style.Height(2*keyH+mobileTerminalKeyGap), style.Overflow(style.ScrollX), style.Gap(0),
				)
				boardsRow.Children(func() {
					for i, b := range boards {
						i, b := i, b
						page := ui.Column().Key("phone-terminal-key-page-"+itoa(i)).Style(
							style.Width(pageW), style.Height(2*keyH+mobileTerminalKeyGap), style.NoShrink(true),
							style.Gap(mobileTerminalKeyGap), style.SnapAlign(style.Start),
						)
						page.Children(func() {
							for row := 0; row < 2; row++ {
								rowKeys := b.rows[row]
								ui.Row().Style(style.Width(style.Fill), style.Gap(mobileTerminalKeyGap), style.Align(style.Center), style.Justify(style.Start)).Children(func() {
									for _, k := range rowKeys {
										a.mobileTerminalKeyButton(t, k)
									}
								})
							}
						})
					}
				})
			})
		})
		ui.Show(collapsed, func() {
			ui.Row().Key("phone-terminal-keys-collapsed").Style(
				style.Width(style.Fill), style.Height(TouchTarget),
				style.Position(style.Relative), style.Align(style.Center), style.Justify(style.Center),
			).Children(func() {
				if a.phone() && a.term != nil && len(a.mobileDeckPanes()) > 1 {
					a.mobileDeckPositionIndicator()
				}
				a.mobileTerminalKeysToggle(collapsed)
			})
		})
	})
}

// mobileTerminalKeysHide is the dock's close key in the header row: a small
// glass key with a downward chevron that folds the dock away from any board.
// mobileTerminalModKey is one sticky modifier key in the dock's header. A tap
// arms it for the next key or typed character; a long press locks it on until
// it is tapped off again.
func (a *App) mobileTerminalModKey(t *termPane, label string, mod ui.Modifiers) {
	b := withTip(ui.ButtonBase().Style(
		style.Height(mobileTerminalKeyHeight), style.MinWidth(TouchTarget), style.NoShrink(true),
		style.Padding(0, Space8), style.Radius(RadiusControl),
		style.Align(style.Center), style.Justify(style.Center),
		style.Pressed(style.Scale(.94)), ui.Animate(colourTransition()),
	).Label(label), label).KeepFocus()
	b.Style(style.Dynamic(func() style.Attr {
		a.rev.Get()
		active, locked := false, false
		if t != nil && t.mobile != nil {
			t.mobile.modSig.Get()
			active, locked = t.mobile.stickyActive(mod), t.mobile.stickyLockedOn(mod)
		}
		ink := a.pal.Text
		if active {
			ink = a.pal.AccentText
		}
		attrs := []style.Attr{
			style.Background(a.pal.Elevated.Alpha(.55)),
			style.TextColor(ink),
		}
		if active {
			attrs = append(attrs, style.Background(a.pal.AccentTint), style.BorderWidth(1), style.BorderColor(a.pal.Accent.Alpha(.55)))
		}
		if locked {
			attrs = append(attrs, style.BorderWidth(2))
		}
		return style.Of(attrs...)
	}))
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(FontLabel), style.FontWeight(style.Semibold))
	})
	b.OnClick(func() {
		a.tapHaptic()
		if t != nil && t.mobile != nil {
			t.mobile.toggleSticky(mod, false)
		}
	})
	b.OnLongPress(func() {
		a.impactHaptic()
		if t != nil && t.mobile != nil {
			t.mobile.toggleSticky(mod, true)
		}
	})
}

func (a *App) mobileTerminalKeysHide(collapsed func() bool) {
	b := withTip(ui.ButtonBase().Style(
		style.Width(TouchTarget), style.Height(mobileTerminalKeyHeight), style.NoShrink(true),
		style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center),
		style.Pressed(style.Scale(.94)), ui.Animate(colourTransition()),
	).Label(S("terminal.keys")), S("terminal.keysHide")).KeepFocus()
	b.Material(a.pal.controlGlass())
	b.FocusRing(true)
	b.Children(func() {
		ui.Icon(icon("chevron-down")).Style(style.Width(18), style.Height(18), style.TextColor(a.pal.Text2))
	})
	b.OnClick(func() {
		a.tapHaptic()
		a.setTerminalKeysCollapsed(!collapsed())
	})
}

// mobileDeckPositionIndicator draws the glass capsule showing which card of
// the phone terminal deck is focused. Its label and dots read a.rev, so
// switching cards moves the active capsule without new state.
func (a *App) mobileDeckPositionIndicator() {
	deck := func() (idx, n int) {
		a.rev.Get()
		panes := a.mobileDeckPanes()
		n = len(panes)
		idx = mobileDeckIndex(panes, a.term)
		if idx < 0 {
			idx = 0
		}
		return idx, n
	}
	pos := func() string {
		idx, n := deck()
		return fmt.Sprintf("%d / %d", idx+1, n)
	}
	_, n := deck()
	cap := withTip(ui.Row().Key("phone-terminal-deck-indicator").Style(
		style.Position(style.Absolute), style.Left(0), style.Top((TouchTarget-28)/2),
		style.Height(28), style.Padding(0, Space8), style.Gap(Space4),
		style.Radius(RadiusPill), style.Background(a.pal.Elevated.Alpha(.55)),
		style.Align(style.Center),
	).IgnoreInput(true).Role(ui.RoleStatus).Label(pos), pos)
	cap.Children(func() {
		for i := 0; i < n; i++ {
			i := i
			ui.Box().Key("phone-terminal-deck-dot-"+itoa(i)).Style(
				style.Height(5), style.Radius(RadiusPill),
				style.Dynamic(func() style.Attr {
					idx, _ := deck()
					if idx == i {
						return style.Of(style.Width(18), style.Background(a.pal.Accent))
					}
					return style.Of(style.Width(5), style.Background(a.pal.Text3.Alpha(.38)))
				}),
				ui.Animate(colourTransition()),
			).AccessHidden(true)
		}
	})
}

func (a *App) mobileTerminalKeysToggle(collapsed func() bool) {
	toggle := withTip(ui.ButtonBase().Style(
		style.Grow(1), style.MinWidth(TouchTarget), style.MaxWidth(TouchTarget+Space16),
		style.Height(TouchTarget), style.NoShrink(true), style.Radius(RadiusControl),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(a.pal.Elevated.Alpha(.55)),
		style.Hover(style.Background(a.pal.Hover)), style.Pressed(style.Background(a.pal.Selected), style.Scale(.94)),
		ui.Animate(colourTransition()),
	).Label(S("terminal.keys")), S("terminal.keys")).KeepFocus()
	toggle.Children(func() {
		ui.Icon(icon("keyboard")).Style(style.Width(18), style.Height(18), style.TextColor(a.pal.Text))
	})
	toggle.OnClick(func() {
		a.tapHaptic()
		a.setTerminalKeysCollapsed(!collapsed())
	})
}

type mobileTerminalKey struct {
	label   string
	tooltip string
	glyph   string
	key     uv.Key
}

func (a *App) mobileTerminalKeyButton(t *termPane, k mobileTerminalKey) {
	b := withTip(ui.ButtonBase().Style(
		style.Grow(1), style.Basis(0), style.MinWidth(0),
		style.Height(mobileTerminalKeyHeight), style.NoShrink(true),
		style.Padding(0), style.Radius(RadiusControl),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(a.pal.Elevated.Alpha(.55)),
		style.Hover(style.Background(a.pal.Hover)),
		style.Pressed(style.Background(a.pal.Selected), style.Scale(.94)),
		ui.Animate(colourTransition()),
	).Label(k.label), k.tooltip).KeepFocus()
	b.Children(func() {
		if k.glyph != "" {
			ui.Icon(icon(k.glyph)).Style(style.Width(16), style.Height(16), style.TextColor(a.pal.Text))
			return
		}
		size := float32(11)
		if len([]rune(k.label)) > 3 {
			size = 9.5
		}
		ui.Text(k.label).Style(style.FontSize(size), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true))
	})
	b.OnClick(func() {
		a.tapHaptic()
		if t != nil && t.mobile != nil {
			t.mobile.pressKey(k.key)
		}
	})
}

func (s *mobileTerminal) pressKey(ev uv.Key) {
	if s == nil || s.closed.Load() {
		return
	}
	ev.Mod |= mobileUVMods(s.takeSticky())
	s.emuMu.Lock()
	s.emu.SendKey(uv.KeyPressEvent(ev))
	s.emuMu.Unlock()
	s.scheduleRepaint()
}

func (a *App) setTerminalKeysCollapsed(collapsed bool) {
	if a.terminalKeysCollapsed != nil {
		a.terminalKeysCollapsed.Set(collapsed)
	}
	if a.settings != nil {
		if err := a.settings.Update(func(st *store.Settings) {
			st.TerminalKeysCollapsed = collapsed
		}); err != nil {
			a.toastErr(err.Error())
		}
	}
}
