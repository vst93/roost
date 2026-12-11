package app

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	"strings"
)

type settingsPage int

const (
	settingsSourcePage settingsPage = iota
	settingsAppearancePage
	settingsTerminalPage
	settingsRelayPage
)

var settingsPreferencePages = [...]settingsPage{ // TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// The same control as the filter panel and the quick settings: a flat trough with a
	// travelling lens, because this row is already inside a dialog of the material. See
	// lensControl.
	// TODO(mygo 1.0): .Width(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MinWidth(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MinHeight(max(a.segmentedHeight(), settingsControlHeight()+2*Space4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// preferenceSlider is a number between lo and hi, as a slider with a tick at each
	// step and the number in words beside it: a list's length is a range rather than a
	// few named choices, so the segmented control above would have to grow a segment for
	// every value, and a pair of arrows asks a person to click their way across.
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Width(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MinWidth(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// The track and the knob are glass, like everything else that sits on this
	// window's surfaces. Two flat fills on a panel of real material was the one
	// place the light stopped.
	//
	// The knob's glass is drawn first and its rim second, so the knob reads as
	// a thing on the track rather than a hole in it.
	// TODO(mygo 1.0): preferenceChoice no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): preferenceChoice no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): preferenceChoice no longer takes a context: give the key to the element it makes with .Key
	// The composer's history list: how many recent prompts it offers, and which
	// end of them is nearest the editor. Both are its own setting rather than a
	// constant because the right answer is the person's window: a short one has
	// room for a handful, and a tall one for more.
	// TODO(mygo 1.0): preferenceSlider no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): preferenceChoice no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): preferenceSwitch no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): preferenceChoice no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): preferenceChoice no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): preferenceChoice no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): preferenceSwitch no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): preferenceSwitch no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	settingsAppearancePage, settingsTerminalPage, settingsRelayPage}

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
	a.settingsPage = page
	a.settingsSources = false
	// The page the settings view is on is what its key is made of, and the
	// key is only re-read as the revision moves.
	a.refresh()
}
func (a *App) preferenceFields(page settingsPage) {
	s := a.settings.Get()
	switch page {
	case settingsAppearancePage:
		a.appearanceFields(s)
	case settingsTerminalPage:
		a.terminalPreferenceFields(s)
	case settingsRelayPage:
		a.relayPreferenceFields(s)
	}
}
func (a *App) preferenceChoice(label string, index int, options []string, change func(int)) {
	c := ui.Current()
	w, _ := windowSize(c)
	if !compactSettings() {
		w = min(w, settingsWorkspaceWidth) - settingsSidebarWidth
	}
	layout := ui.Row().Style(style.Align(style.Center), style.Gap(Space16))
	if w < 540 {
		layout = ui.Column().Style(style.Gap(Space8))
	}
	layout.Style(style.Padding(Space12, 0)).Children(func() {
		ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.Grow(1))
		row := lensRow{key: "pref-" + label, selected: index}
		for i, name := range options {
			row.options = append(row.options, lensOption{key: itoa(i), label: name})
		}
		width := min(float32(340), max(float32(220), w-2*Space16))
		ui.Row().Style(style.Width(width), style.MinWidth(width), style.MinHeight(max(a.segmentedHeight(), settingsControlHeight()+2*Space4))).Children(func() {
			a.lensControl([]lensRow{row}, func(_, option int) {
				index = option
				change(option)
			})
		})
	})
}

func (a *App) preferenceSlider(label string, value, lo, hi int, change func(int)) {
	c := ui.Current()
	w, _ := windowSize(c)
	if !compactSettings() {
		w = min(w, settingsWorkspaceWidth) - settingsSidebarWidth
	}
	layout := ui.Row().Style(style.Align(style.Center), style.Gap(Space16))
	if w < 540 {
		layout = ui.Column().Style(style.Gap(Space8))
	}
	layout.Style(style.Padding(Space12, 0)).Children(func() {
		ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.Grow(1))
		width := min(float32(340), max(float32(220), w-2*Space16))
		ui.Row().Style(style.Width(width), style.MinWidth(width), style.Gap(Space12), style.Align(style.Center)).Children(func() {
			ui.Text(fmt.Sprint(value)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text), style.MinWidth(Space16), style.TextAlign(style.End))
			v := ui.NewSignal(float64(value))
			ui.StepSlider(v, float64(lo), float64(hi), 1).Style(style.Grow(1)).Label(label)
			primed := newLocal(func() bool { return false })
			ui.Watch(func() float64 {
				return v.Get()
			}, func(nv, _ float64) {
				if !*primed {
					*primed = true
					return
				}
				change(int(nv))
			})
		})
	})
}
func (a *App) preferenceSwitch(label string, value bool, change func(bool)) {
	a.settingsSwitch(label, value, false, change)
}
func (a *App) settingsSwitch(label string, value, disabled bool, change func(bool)) {
	c := ui.Current()
	ui.Row().Style(style.MinHeight(52), style.Padding(Space8, 0), style.Gap(Space16), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(func() {
			ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text))
			if disabled {
				ui.Text(S("history.notInstalled")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			}
		})
		touch := max(a.tapMin(), settingsControlHeight())
		sig := ui.NewSignal(value)
		sw := ui.SwitchBase(sig).Label(label).Style(style.Width(max(36, touch)), style.Height(max(20, touch)), style.NoShrink(true)).Disabled(disabled)
		position := float32(0)
		if value {
			position = 1
		}
		_ = c
		sw.Draw(func(p *ui.Painter, bounds ui.Rect) {
			const width, height = 36, 20
			track := ui.Rect{X: bounds.X + (bounds.W-width)/2, Y: bounds.Y + (bounds.H-height)/2, W: width, H: height}
			a.pal.switchTrack(value).PaintMaterial(p, track, [4]float32{height / 2, height / 2, height / 2, height / 2})
			knob := ui.Rect{X: track.X + 2 + (width-height)*position, Y: track.Y + 2, W: 16, H: 16}
			if disabled {
				p.Fill(knob, a.pal.Text3.Alpha(.45), 8)
				return
			}
			a.pal.switchKnob().PaintMaterial(p, knob, [4]float32{8, 8, 8, 8})
		})
		primed := newLocal(func() bool { return false })
		ui.Watch(func() bool {
			return sig.Get()
		}, func(v, _ bool) {
			if !*primed {
				*primed = true
				return
			}
			change(v)
		})
	})
}
func (a *App) appearanceFields(s store.Settings) {
	ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
		theme := 0
		switch s.Theme {
		case "dark":
			theme = 1
		case "light":
			theme = 2
		}
		a.preferenceChoice(S("settings.theme"), theme, []string{S("settings.themeSystem"), S("settings.themeDark"), S("settings.themeLight")}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.Theme = []string{"system", "dark", "light"}[i]
			})
		})
		lang := 0
		if s.Lang == "zh-Hans" {
			lang = 1
		}
		a.preferenceChoice(S("settings.language"), lang, []string{"English", "中文"}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.Lang = []string{"en", "zh-Hans"}[i]
			})
		})
		width := 0
		if s.WideChat {
			width = 1
		}
		a.preferenceChoice(S("settings.readingWidth"), width, []string{S("settings.widthStandard"), S("settings.widthWide")}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.WideChat = i == 1
			})
		})
		a.preferenceSlider(S("settings.historyLimit"), historyLimitOf(s.HistoryLimit), promptHistoryLimitMin, promptHistoryLimitMax, func(n int) {
			a.setSettings(func(s *store.Settings) {
				s.HistoryLimit = n
			})
		})
		order := 0
		if s.HistoryNewestFirst {
			order = 1
		}
		a.preferenceChoice(S("settings.historyOrder"), order, []string{S("settings.historyOldestFirst"), S("settings.historyNewestFirst")}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.HistoryNewestFirst = i == 1
			})
		})
		a.preferenceSwitch(S("settings.notifications"), s.Notify, func(on bool) {
			a.setSettings(func(s *store.Settings) {
				s.Notify = on
			})
		})
	})
}
func (a *App) terminalPreferenceFields(s store.Settings) {
	ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
		cursor := 0
		switch s.TerminalCursor {
		case "underline":
			cursor = 1
		case "block":
			cursor = 2
		}
		a.preferenceChoice(S("settings.terminalCursor"), cursor, []string{S("settings.cursorBar"), S("settings.cursorUnderline"), S("settings.cursorBlock")}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.TerminalCursor = []string{"bar", "underline", "block"}[i]
			})
		})
		sizes := [...]float32{12, 13, 14, 15, 16}
		size := 1
		for i, px := range sizes {
			if s.TerminalFontSize == px {
				size = i
				break
			}
		}
		a.preferenceChoice(S("settings.terminalFontSize"), size, []string{"12", "13", "14", "15", "16"}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.TerminalFontSize = sizes[i]
			})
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
		a.preferenceChoice(S("settings.terminalPadding"), padding, labels, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.TerminalPaddingX, s.TerminalPaddingY = presets[i].x, presets[i].y
			})
		})
		a.preferenceSwitch(S("settings.terminalCopyOnSelect"), s.TerminalCopyOnSelect, func(on bool) {
			a.setSettings(func(s *store.Settings) {
				s.TerminalCopyOnSelect = on
			})
		})
	})
}
func (a *App) relayPreferenceFields(s store.Settings) {
	ui.Column().Style(style.Gap(Space8)).Children(func() {
		ui.Text(S("settings.relayIntro")).Style(style.FontSize(13), style.TextColor(a.pal.Text2))
		a.preferenceSwitch(S("settings.relayServer"), s.RelayEnabled, func(on bool) {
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
			ui.Textf(S("settings.relayListening"), listen).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
		}
		if a.relayErr != nil {
			ui.Text(a.relayErr.Error()).Style(style.FontSize(12), style.TextColor(a.pal.Blocked))
		}
	})
}
