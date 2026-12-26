package app

import (
	"fmt"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

// mobileTerminalKeyGroup is one set of extra keys the phone terminal dock
// offers: a named board of keys that belong together. A soft keyboard has no
// Esc, Tab, arrows, function keys or Ctrl/Alt chords, so the dock sends them
// into the same VT emulator as typed text. Grouping by what a key does rather
// than by a flat list keeps the arrows on one board: an arrow-key phone that
// puts Up on one page and Left on another is not a usable arrow key.
type mobileTerminalKeyGroup struct {
	nameKey string
	keys    []mobileTerminalKey
}

var mobileTerminalKeyGroups = []mobileTerminalKeyGroup{
	{nameKey: "terminal.keyGroupKeys", keys: []mobileTerminalKey{
		{label: "Esc", tooltip: "Esc", key: uv.Key{Code: uv.KeyEscape}},
		{label: "Tab", tooltip: "Tab", key: uv.Key{Code: uv.KeyTab}},
		{label: "S-Tab", tooltip: "Shift+Tab", key: uv.Key{Code: uv.KeyTab, Mod: uv.ModShift}},
		{label: "Ctrl+C", tooltip: "Ctrl+C", key: uv.Key{Code: 'c', Mod: uv.ModCtrl}},
		{label: "Ctrl+D", tooltip: "Ctrl+D", key: uv.Key{Code: 'd', Mod: uv.ModCtrl}},
		{label: "Ctrl+Z", tooltip: "Ctrl+Z", key: uv.Key{Code: 'z', Mod: uv.ModCtrl}},
		{label: "Bksp", tooltip: "Backspace", key: uv.Key{Code: uv.KeyBackspace}},
		{label: "Enter", tooltip: "Enter", key: uv.Key{Code: uv.KeyEnter}},
		{label: "Del", tooltip: "Delete", key: uv.Key{Code: uv.KeyDelete}},
		{label: "Ins", tooltip: "Insert", key: uv.Key{Code: uv.KeyInsert}},
	}},
	{nameKey: "terminal.keyGroupNav", keys: []mobileTerminalKey{
		{label: S("terminal.keyLeft"), tooltip: S("terminal.keyLeft"), glyph: "arrow-left", key: uv.Key{Code: uv.KeyLeft}},
		{label: S("terminal.keyUp"), tooltip: S("terminal.keyUp"), glyph: "arrow-up", key: uv.Key{Code: uv.KeyUp}},
		{label: S("terminal.keyDown"), tooltip: S("terminal.keyDown"), glyph: "arrow-down", key: uv.Key{Code: uv.KeyDown}},
		{label: S("terminal.keyRight"), tooltip: S("terminal.keyRight"), glyph: "arrow-right", key: uv.Key{Code: uv.KeyRight}},
		{label: "C-←", tooltip: "Ctrl+Left", key: uv.Key{Code: uv.KeyLeft, Mod: uv.ModCtrl}},
		{label: "C-↑", tooltip: "Ctrl+Up", key: uv.Key{Code: uv.KeyUp, Mod: uv.ModCtrl}},
		{label: "C-↓", tooltip: "Ctrl+Down", key: uv.Key{Code: uv.KeyDown, Mod: uv.ModCtrl}},
		{label: "C-→", tooltip: "Ctrl+Right", key: uv.Key{Code: uv.KeyRight, Mod: uv.ModCtrl}},
		{label: "PgUp", tooltip: "Page Up", key: uv.Key{Code: uv.KeyPgUp}},
		{label: "PgDn", tooltip: "Page Down", key: uv.Key{Code: uv.KeyPgDown}},
		{label: "Home", tooltip: "Home", key: uv.Key{Code: uv.KeyHome}},
		{label: "End", tooltip: "End", key: uv.Key{Code: uv.KeyEnd}},
	}},
	{nameKey: "terminal.keyGroupCtrl", keys: []mobileTerminalKey{
		{label: "Ctrl+A", tooltip: "Ctrl+A", key: uv.Key{Code: 'a', Mod: uv.ModCtrl}},
		{label: "Ctrl+E", tooltip: "Ctrl+E", key: uv.Key{Code: 'e', Mod: uv.ModCtrl}},
		{label: "Ctrl+U", tooltip: "Ctrl+U", key: uv.Key{Code: 'u', Mod: uv.ModCtrl}},
		{label: "Ctrl+K", tooltip: "Ctrl+K", key: uv.Key{Code: 'k', Mod: uv.ModCtrl}},
		{label: "Ctrl+W", tooltip: "Ctrl+W", key: uv.Key{Code: 'w', Mod: uv.ModCtrl}},
		{label: "Ctrl+L", tooltip: "Ctrl+L", key: uv.Key{Code: 'l', Mod: uv.ModCtrl}},
		{label: "Ctrl+R", tooltip: "Ctrl+R", key: uv.Key{Code: 'r', Mod: uv.ModCtrl}},
		{label: "Ctrl+P", tooltip: "Ctrl+P", key: uv.Key{Code: 'p', Mod: uv.ModCtrl}},
		{label: "Ctrl+N", tooltip: "Ctrl+N", key: uv.Key{Code: 'n', Mod: uv.ModCtrl}},
		{label: "Ctrl+O", tooltip: "Ctrl+O", key: uv.Key{Code: 'o', Mod: uv.ModCtrl}},
		{label: "Ctrl+T", tooltip: "Ctrl+T", key: uv.Key{Code: 't', Mod: uv.ModCtrl}},
		{label: "Ctrl+S", tooltip: "Ctrl+S", key: uv.Key{Code: 's', Mod: uv.ModCtrl}},
	}},
	{nameKey: "terminal.keyGroupCtrlAlt", keys: []mobileTerminalKey{
		{label: "Ctrl+B", tooltip: "Ctrl+B", key: uv.Key{Code: 'b', Mod: uv.ModCtrl}},
		{label: "Ctrl+F", tooltip: "Ctrl+F", key: uv.Key{Code: 'f', Mod: uv.ModCtrl}},
		{label: "Ctrl+G", tooltip: "Ctrl+G", key: uv.Key{Code: 'g', Mod: uv.ModCtrl}},
		{label: "Ctrl+X", tooltip: "Ctrl+X", key: uv.Key{Code: 'x', Mod: uv.ModCtrl}},
		{label: "Ctrl+V", tooltip: "Ctrl+V", key: uv.Key{Code: 'v', Mod: uv.ModCtrl}},
		{label: "Ctrl+Q", tooltip: "Ctrl+Q", key: uv.Key{Code: 'q', Mod: uv.ModCtrl}},
		{label: "C-S-C", tooltip: "Ctrl+Shift+C", key: uv.Key{Code: 'c', Mod: uv.ModCtrl | uv.ModShift}},
		{label: "C-S-V", tooltip: "Ctrl+Shift+V", key: uv.Key{Code: 'v', Mod: uv.ModCtrl | uv.ModShift}},
		{label: "M-B", tooltip: "Alt+B", key: uv.Key{Code: 'b', Mod: uv.ModAlt}},
		{label: "M-F", tooltip: "Alt+F", key: uv.Key{Code: 'f', Mod: uv.ModAlt}},
		{label: "M-D", tooltip: "Alt+D", key: uv.Key{Code: 'd', Mod: uv.ModAlt}},
		{label: "M-Bksp", tooltip: "Alt+Backspace", key: uv.Key{Code: uv.KeyBackspace, Mod: uv.ModAlt}},
	}},
	{nameKey: "terminal.keyGroupFn", keys: []mobileTerminalKey{
		{label: "F1", tooltip: "F1", key: uv.Key{Code: uv.KeyF1}},
		{label: "F2", tooltip: "F2", key: uv.Key{Code: uv.KeyF2}},
		{label: "F3", tooltip: "F3", key: uv.Key{Code: uv.KeyF3}},
		{label: "F4", tooltip: "F4", key: uv.Key{Code: uv.KeyF4}},
		{label: "F5", tooltip: "F5", key: uv.Key{Code: uv.KeyF5}},
		{label: "F6", tooltip: "F6", key: uv.Key{Code: uv.KeyF6}},
		{label: "F7", tooltip: "F7", key: uv.Key{Code: uv.KeyF7}},
		{label: "F8", tooltip: "F8", key: uv.Key{Code: uv.KeyF8}},
		{label: "F9", tooltip: "F9", key: uv.Key{Code: uv.KeyF9}},
		{label: "F10", tooltip: "F10", key: uv.Key{Code: uv.KeyF10}},
		{label: "F11", tooltip: "F11", key: uv.Key{Code: uv.KeyF11}},
		{label: "F12", tooltip: "F12", key: uv.Key{Code: uv.KeyF12}},
	}},
}

// mobileTerminalKeysAll is every key of every group, in dock order: the tests
// and the geometry use it to check that no key is dropped between the groups
// and the boards.
func mobileTerminalKeysAll() []mobileTerminalKey {
	var out []mobileTerminalKey
	for _, g := range mobileTerminalKeyGroups {
		out = append(out, g.keys...)
	}
	return out
}

// mobileTerminalKeyBoard is one page of the dock's swipe: keys of one group,
// split across pages only when that group is longer than a phone's two rows.
type mobileTerminalKeyBoard struct {
	group int
	id    int
	keys  []mobileTerminalKey
}

// mobileTerminalKeyBoards splits every group into boards holding the keys two
// rows of cols hold. Each board is one page of the swipe, so a group longer
// than a phone's width continues on the next page instead of pushing the next
// group's keys around.
func mobileTerminalKeyBoards(cols int) []mobileTerminalKeyBoard {
	if cols < 1 {
		cols = 1
	}
	per := 2 * cols
	var out []mobileTerminalKeyBoard
	for gi, g := range mobileTerminalKeyGroups {
		keys := g.keys
		id := 0
		for len(keys) > 0 {
			n := min(per, len(keys))
			out = append(out, mobileTerminalKeyBoard{group: gi, id: id, keys: keys[:n]})
			keys = keys[n:]
			id++
		}
	}
	if len(out) == 0 {
		out = append(out, mobileTerminalKeyBoard{})
	}
	return out
}

// mobileTerminalKeyLayout works out the dock's geometry for a phone width:
// the page width the swipe snaps to, how many thumb-sized keys fit in a row,
// and how many boards the swipe holds.
func mobileTerminalKeyLayout(winW, safeLeft, safeRight float32) (pageW float32, cols, pages int) {
	pageW = max(float32(220), winW-safeLeft-safeRight-2*Space8-2*Space4)
	cols = max(4, int((pageW+Space4)/(TouchTarget+Space4)))
	pages = len(mobileTerminalKeyBoards(cols))
	return pageW, cols, pages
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
	pageW, cols, pages := mobileTerminalKeyLayout(winW, safe.Left, safe.Right)
	boards := mobileTerminalKeyBoards(cols)
	// A board's keys show in two rows of at most cols, in the group's order.
	boardRow := func(b mobileTerminalKeyBoard, row int) []mobileTerminalKey {
		lo := row * cols
		if lo >= len(b.keys) {
			return nil
		}
		return b.keys[lo:min(lo+cols, len(b.keys))]
	}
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
		style.Width(style.Fill), style.NoShrink(true), style.Padding(Space4, Space8, Space8, Space8),
		style.Gap(Space4), style.Background(a.pal.conversationCanvas()), style.ZIndex(3),
	).Children(func() {
		ui.Show(func() bool { return !collapsed() }, func() {
			panel := ui.Column().Style(
				style.Width(style.Fill), style.Padding(Space8, Space4), style.Gap(Space4),
				style.Background(a.pal.Panel), style.Radius(RadiusCard),
			)
			panel.Children(func() {
				// The dock's header: the current group's name, a dot per board,
				// and the hide key at the trailing edge where a right thumb
				// finds it from every board.
				ui.Row().Key("phone-terminal-key-header").Style(
					style.Width(style.Fill), style.Height(TouchTarget), style.Padding(0, Space4, 0, Space8),
					style.Gap(Space8), style.Align(style.Center),
				).Children(func() {
					ui.Text(func() string {
						a.rev.Get()
						i := pageIndex()
						if i < 0 || i >= len(boards) {
							return ""
						}
						return S(mobileTerminalKeyGroups[boards[i].group].nameKey)
					}).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.TextColor(a.pal.Text2), style.NoShrink(true)).AccessHidden(true)
					ui.Row().Key("phone-terminal-key-indicator").Style(
						style.Grow(1), style.Gap(Space4), style.Align(style.Center), style.Justify(style.Start),
					).IgnoreInput(true).AccessHidden(true).Children(func() {
						for i := 0; i < pages; i++ {
							i := i
							ui.Box().Key("phone-terminal-key-dot-"+itoa(i)).Style(
								style.Height(5), style.Radius(RadiusPill),
								style.Dynamic(func() style.Attr {
									if pageIndex() == i {
										return style.Of(style.Width(18), style.Background(a.pal.Text))
									}
									return style.Of(style.Width(5), style.Background(a.pal.Text3.Alpha(.38)))
								}),
								ui.Animate(colourTransition()),
							)
						}
					})
					a.mobileTerminalKeysHide(collapsed)
				})
				boardsRow := ui.Row().Key("phone-terminal-key-pages").ScrollSnap(style.SnapPaged).TrackScroll(scroll).Scrollbars(false).Style(
					style.Width(style.Fill), style.Height(2*TouchTarget+Space4), style.Overflow(style.ScrollX), style.Gap(0),
				)
				boardsRow.Children(func() {
					for i, b := range boards {
						i, b := i, b
						page := ui.Column().Key("phone-terminal-key-page-"+itoa(i)).Style(
							style.Width(pageW), style.Height(2*TouchTarget+Space4), style.NoShrink(true),
							style.Gap(Space4), style.SnapAlign(style.Start),
						)
						page.Children(func() {
							for row := 0; row < 2; row++ {
								rowKeys := boardRow(b, row)
								ui.Row().Style(style.Width(style.Fill), style.Gap(Space4), style.Align(style.Center), style.Justify(style.Start)).Children(func() {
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
func (a *App) mobileTerminalKeysHide(collapsed func() bool) {
	b := ui.ButtonBase().Style(
		style.Width(TouchTarget), style.Height(TouchTarget), style.NoShrink(true),
		style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center),
		style.Pressed(style.Scale(.94)), ui.Animate(colourTransition()),
	).Label(S("terminal.keys")).Tooltip(S("terminal.keysHide")).KeepFocus()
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
	cap := ui.Row().Key("phone-terminal-deck-indicator").Style(
		style.Position(style.Absolute), style.Left(0), style.Top((TouchTarget-28)/2),
		style.Height(28), style.Padding(0, Space8), style.Gap(Space4),
		style.Radius(RadiusPill), style.Background(a.pal.Elevated.Alpha(.55)),
		style.Align(style.Center),
	).IgnoreInput(true).Role(ui.RoleStatus).Label(pos).Tooltip(pos)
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
	toggle := ui.ButtonBase().Style(
		style.Grow(1), style.MinWidth(TouchTarget), style.MaxWidth(TouchTarget+Space16),
		style.Height(TouchTarget), style.NoShrink(true), style.Radius(RadiusControl),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(a.pal.Elevated.Alpha(.55)),
		style.Hover(style.Background(a.pal.Hover)), style.Pressed(style.Background(a.pal.Selected), style.Scale(.94)),
		ui.Animate(colourTransition()),
	).Label(S("terminal.keys")).Tooltip(S("terminal.keys")).KeepFocus()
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
	b := ui.ButtonBase().Style(
		style.Grow(1), style.MinWidth(TouchTarget), style.MaxWidth(TouchTarget+Space16),
		style.Height(TouchTarget), style.NoShrink(true),
		style.Padding(0), style.Radius(RadiusControl),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(a.pal.Elevated.Alpha(.55)),
		style.Hover(style.Background(a.pal.Hover)),
		style.Pressed(style.Background(a.pal.Selected), style.Scale(.94)),
		ui.Animate(colourTransition()),
	).Label(k.label).Tooltip(k.tooltip).KeepFocus()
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
