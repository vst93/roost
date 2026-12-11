package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

type settingsPage int

const (
	settingsSourcePage settingsPage = iota
	settingsAppearancePage
	settingsTerminalPage
	settingsRelayPage
)

var settingsPreferencePages = [...]settingsPage{settingsAppearancePage, settingsTerminalPage, settingsRelayPage}

func (p settingsPage) title() string {
	switch p {
	case settingsTerminalPage:
		return S("tab.terminal")
	case settingsRelayPage:
		return "Roost Relay"
	default:
		return S("settings.appearance")
	}
}

func (p settingsPage) icon() string {
	switch p {
	case settingsTerminalPage:
		return "terminal"
	case settingsRelayPage:
		return "sessions"
	default:
		return "gear"
	}
}

func (a *App) showPreferences(page settingsPage) {
	a.settingsPage, a.settingsSources = page, false
}

func (a *App) preferenceFields(c *ui.Context, page settingsPage) {
	s := a.settings.Get()
	switch page {
	case settingsAppearancePage:
		a.appearanceFields(c, s)
	case settingsTerminalPage:
		a.terminalPreferenceFields(c, s)
	case settingsRelayPage:
		a.relayPreferenceFields(c, s)
	}
}

func (a *App) preferenceChoice(c *ui.Context, label string, index int, options []string, change func(int)) {
	w, _ := c.Size()
	if !compactSettings(c) {
		w = min(w, settingsWorkspaceWidth) - settingsSidebarWidth
	}
	layout := ui.Row(c).AlignItems(ui.Center).Gap(Space16)
	if w < 540 {
		layout = ui.Column(c).Gap(Space8)
	}
	layout.Padding(Space12, 0).Children(func() {
		ui.Text(c, label).FontSize(13).TextColor(a.pal.Text).Grow(1).Wrap()
		// The same control as the filter panel and the quick settings: a flat trough with a
		// travelling lens, because this row is already inside a dialog of the material. See
		// lensControl.
		row := lensRow{key: "pref-" + label, selected: index}
		for i, name := range options {
			row.options = append(row.options, lensOption{key: itoa(i), label: name})
		}
		width := min(float32(340), max(float32(220), w-2*Space16))
		ui.Row(c).Width(width).MinWidth(width).
			MinHeight(max(a.segmentedHeight(), settingsControlHeight(c)+2*Space4)).
			Children(func() {
				before := index
				a.lensControl(c, []lensRow{row}, func(_, option int) { index = option })
				if index != before {
					change(index)
				}
			})
	})
}

// preferenceStepper is a number between lo and hi, as a pill of a minus, the
// number and a plus: a list's length has a range, not a few named choices, so the
// segmented control above would have to grow a segment for every value.
func (a *App) preferenceStepper(c *ui.Context, label string, value, lo, hi int, fewer, more string, change func(int)) {
	ui.Row(c).MinHeight(52).Padding(Space8, 0).Gap(Space16).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(13).TextColor(a.pal.Text).Grow(1).Wrap()
		size := max(a.actionSize(), settingsControlHeight(c))
		// The same trough as the segmented control above: this row sits inside the
		// settings dialog, and a nested control is a flat trough there rather than
		// another sheet of glass on glass.
		ui.Row(c).Shrink(0).Height(size).AlignItems(ui.Center).Radius(RadiusPill).
			Background(a.pal.lensTrough()).Children(func() {
			minus := bareIconSquare(c, "minus", fewer, size)
			minus.Disabled(value <= lo)
			if minus.Clicked() && value > lo {
				change(value - 1)
			}
			ui.Text(c, itoa(value)).FontSize(FontLabel).TextColor(a.pal.Text).
				MinWidth(Space16).TextAlign(ui.Center)
			plus := bareIconSquare(c, "plus", more, size)
			plus.Disabled(value >= hi)
			if plus.Clicked() && value < hi {
				change(value + 1)
			}
		})
	})
}

func (a *App) preferenceSwitch(c *ui.Context, label string, value bool, change func(bool)) {
	a.settingsSwitch(c, label, value, false, change)
}

func (a *App) settingsSwitch(c *ui.Context, label string, value, disabled bool, change func(bool)) {
	ui.Row(c).MinHeight(52).Padding(Space8, 0).Gap(Space16).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(Space4).Children(func() {
			ui.Text(c, label).FontSize(13).TextColor(a.pal.Text).Wrap()
			if disabled {
				ui.Text(c, S("history.notInstalled")).FontSize(12).TextColor(a.pal.Text2).Wrap()
			}
		})
		touch := max(a.tapMin(), settingsControlHeight(c))
		sw := ui.SwitchBase(c, &value).Label(label).Size(max(36, touch), max(20, touch)).Shrink(0).Disabled(disabled)
		position := float32(0)
		if value {
			position = 1
		}
		if !c.Preferences().ReduceMotion {
			position = sw.Animate("knob", position, MotionQuick)
		}
		sw.Draw(func(p *ui.Painter, bounds ui.Rect) {
			const width, height = 36, 20
			track := ui.Rect{X: bounds.X + (bounds.W-width)/2, Y: bounds.Y + (bounds.H-height)/2, W: width, H: height}
			// The track and the knob are glass, like everything else that sits on this
			// window's surfaces. Two flat fills on a panel of real material was the one
			// place the light stopped.
			//
			// The knob's glass is drawn first and its rim second, so the knob reads as
			// a thing on the track rather than a hole in it.
			a.pal.switchTrack(value).PaintMaterial(p, track, [4]float32{height / 2, height / 2, height / 2, height / 2})
			knob := ui.Rect{X: track.X + 2 + (width-height)*position, Y: track.Y + 2, W: 16, H: 16}
			if disabled {
				p.Fill(knob, a.pal.Text3.Alpha(.45), 8)
				return
			}
			a.pal.switchKnob().PaintMaterial(p, knob, [4]float32{8, 8, 8, 8})
		})
		if sw.Changed() {
			change(value)
		}
	})
}

func (a *App) appearanceFields(c *ui.Context, s store.Settings) {
	ui.Column(c).Dividers(1, a.pal.Stroke).Children(func() {
		theme := 0
		switch s.Theme {
		case "dark":
			theme = 1
		case "light":
			theme = 2
		}
		a.preferenceChoice(c.Key("theme"), S("settings.theme"), theme,
			[]string{S("settings.themeSystem"), S("settings.themeDark"), S("settings.themeLight")}, func(i int) {
				a.setSettings(func(s *store.Settings) { s.Theme = []string{"system", "dark", "light"}[i] })
			})
		lang := 0
		if s.Lang == "zh-Hans" {
			lang = 1
		}
		a.preferenceChoice(c.Key("language"), S("settings.language"), lang, []string{"English", "中文"}, func(i int) {
			a.setSettings(func(s *store.Settings) { s.Lang = []string{"en", "zh-Hans"}[i] })
		})
		width := 0
		if s.WideChat {
			width = 1
		}
		a.preferenceChoice(c.Key("chat-width"), S("settings.readingWidth"), width,
			[]string{S("settings.widthStandard"), S("settings.widthWide")}, func(i int) {
				a.setSettings(func(s *store.Settings) { s.WideChat = i == 1 })
			})
		// The composer's history list: how many recent prompts it offers, and which
		// end of them is nearest the editor. Both are its own setting rather than a
		// constant because the right answer is the person's window: a short one has
		// room for a handful, and a tall one for more.
		a.preferenceStepper(c.Key("history-limit"), S("settings.historyLimit"), historyLimitOf(s.HistoryLimit),
			promptHistoryLimitMin, promptHistoryLimitMax,
			S("settings.historyFewer"), S("settings.historyMore"), func(n int) {
				a.setSettings(func(s *store.Settings) { s.HistoryLimit = n })
			})
		order := 0
		if s.HistoryNewestFirst {
			order = 1
		}
		a.preferenceChoice(c.Key("history-order"), S("settings.historyOrder"), order,
			[]string{S("settings.historyOldestFirst"), S("settings.historyNewestFirst")}, func(i int) {
				a.setSettings(func(s *store.Settings) { s.HistoryNewestFirst = i == 1 })
			})
		a.preferenceSwitch(c.Key("notifications"), S("settings.notifications"), s.Notify, func(on bool) {
			a.setSettings(func(s *store.Settings) { s.Notify = on })
		})
	})
}

func (a *App) terminalPreferenceFields(c *ui.Context, s store.Settings) {
	ui.Column(c).Dividers(1, a.pal.Stroke).Children(func() {
		cursor := 0
		switch s.TerminalCursor {
		case "underline":
			cursor = 1
		case "block":
			cursor = 2
		}
		a.preferenceChoice(c.Key("cursor"), S("settings.terminalCursor"), cursor,
			[]string{S("settings.cursorBar"), S("settings.cursorUnderline"), S("settings.cursorBlock")}, func(i int) {
				a.setSettings(func(s *store.Settings) { s.TerminalCursor = []string{"bar", "underline", "block"}[i] })
			})
		sizes := [...]float32{12, 13, 14, 15, 16}
		size := 1
		for i, px := range sizes {
			if s.TerminalFontSize == px {
				size = i
				break
			}
		}
		a.preferenceChoice(c.Key("font"), S("settings.terminalFontSize"), size, []string{"12", "13", "14", "15", "16"}, func(i int) {
			a.setSettings(func(s *store.Settings) { s.TerminalFontSize = sizes[i] })
		})
		presets := [...]struct{ x, y float32 }{{8, 6}, {12, 8}, {16, 12}, {20, 16}, {24, 20}}
		labels := []string{"8 × 6", "12 × 8", "16 × 12", "20 × 16", "24 × 20"}
		padding := 2
		for i, preset := range presets {
			if s.TerminalPaddingX == preset.x && s.TerminalPaddingY == preset.y {
				padding = i
				break
			}
		}
		a.preferenceChoice(c.Key("padding"), S("settings.terminalPadding"), padding, labels, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.TerminalPaddingX, s.TerminalPaddingY = presets[i].x, presets[i].y
			})
		})
		a.preferenceSwitch(c.Key("copy"), S("settings.terminalCopyOnSelect"), s.TerminalCopyOnSelect, func(on bool) {
			a.setSettings(func(s *store.Settings) { s.TerminalCopyOnSelect = on })
		})
	})
}

func (a *App) relayPreferenceFields(c *ui.Context, s store.Settings) {
	ui.Column(c).Gap(Space8).Children(func() {
		ui.Text(c, S("settings.relayIntro")).FontSize(13).TextColor(a.pal.Text2).Wrap()
		a.preferenceSwitch(c.Key("relay"), S("settings.relayServer"), s.RelayEnabled, func(on bool) {
			a.setSettings(func(s *store.Settings) {
				s.RelayEnabled = on
				if on && strings.TrimSpace(s.RelayListen) == "" {
					s.RelayListen = "127.0.0.1:9443"
				}
			})
		})
		if s.RelayEnabled && a.relayErr == nil {
			listen := s.RelayListen
			if listen == "" {
				listen = "127.0.0.1:9443"
			}
			ui.Text(c, fmt.Sprintf(S("settings.relayListening"), listen)).FontSize(12).TextColor(a.pal.Text2).Wrap()
		}
		if a.relayErr != nil {
			ui.Text(c, a.relayErr.Error()).FontSize(12).TextColor(a.pal.Blocked).Wrap()
		}
	})
}
