package app

import (
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

// mobileTerminalKeys floats the phone terminal's extra-key toolbar above the
// grid. A soft keyboard has no Esc, Tab, arrows or Ctrl chords, so the toolbar
// sends them into the same VT emulator as typed text. It collapses to one
// keyboard button and remembers that choice across visits and launches.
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
	ui.Column().Style(
		style.Position(style.Absolute), style.Right(Space8), style.Top(Space8),
		style.Align(style.End), style.ZIndex(3),
	).PassThrough(true).Children(func() {
		ui.Show(func() bool { return !collapsed() }, func() {
			panel := ui.Column().Style(
				style.Width(300), style.Padding(Space8), style.Gap(Space4),
				style.Background(a.pal.Panel), style.BorderWidth(1), style.BorderColor(a.pal.Stroke),
				style.Radius(RadiusPanel),
			)
			panel.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(Space4), style.Align(style.Center)).Children(func() {
					for _, k := range []mobileTerminalKey{
						{label: "Esc", tooltip: "Esc", key: uv.Key{Code: uv.KeyEscape}},
						{label: "Tab", tooltip: "Tab", key: uv.Key{Code: uv.KeyTab}},
						{label: "Ctrl+C", tooltip: "Ctrl+C", key: uv.Key{Code: 'c', Mod: uv.ModCtrl}},
						{label: "Ctrl+D", tooltip: "Ctrl+D", key: uv.Key{Code: 'd', Mod: uv.ModCtrl}},
						{label: "Ctrl+Z", tooltip: "Ctrl+Z", key: uv.Key{Code: 'z', Mod: uv.ModCtrl}},
					} {
						a.mobileTerminalKeyButton(t, k)
					}
					a.mobileTerminalKeysToggle(collapsed)
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(Space4), style.Align(style.Center)).Children(func() {
					for _, k := range []mobileTerminalKey{
						{label: S("terminal.keyLeft"), tooltip: S("terminal.keyLeft"), glyph: "arrow-left", key: uv.Key{Code: uv.KeyLeft}},
						{label: S("terminal.keyUp"), tooltip: S("terminal.keyUp"), glyph: "arrow-up", key: uv.Key{Code: uv.KeyUp}},
						{label: S("terminal.keyDown"), tooltip: S("terminal.keyDown"), glyph: "arrow-down", key: uv.Key{Code: uv.KeyDown}},
						{label: S("terminal.keyRight"), tooltip: S("terminal.keyRight"), glyph: "arrow-right", key: uv.Key{Code: uv.KeyRight}},
						{label: "PgUp", tooltip: "Page Up", key: uv.Key{Code: uv.KeyPgUp}},
						{label: "PgDn", tooltip: "Page Down", key: uv.Key{Code: uv.KeyPgDown}},
					} {
						a.mobileTerminalKeyButton(t, k)
					}
				})
			})
		})
		ui.Show(collapsed, func() {
			a.mobileTerminalKeysToggle(collapsed)
		})
	})
}

func (a *App) mobileTerminalKeysToggle(collapsed func() bool) {
	toggle := ui.ButtonBase().Style(
		style.Width(TouchTarget), style.Height(TouchTarget), style.NoShrink(true), style.Radius(RadiusControl),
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
		style.Width(TouchTarget), style.Height(TouchTarget), style.NoShrink(true),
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
		if len([]rune(k.label)) > 2 {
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
