package app

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

type settingsPage int

const (
	settingsSourcePage settingsPage = iota
	settingsAppearancePage
	settingsSidebarPage
	settingsTerminalPage
	settingsRelayPage
)

var settingsPreferencePages = [...]settingsPage{
	// The same control as the filter panel and the quick settings: a flat trough with a
	// travelling lens, because this row is already inside a dialog of the material. See
	// lensControl.
	// preferenceSlider is a number between lo and hi, as a slider with a tick at each
	// step and the number in words beside it: a list's length is a range rather than a
	// few named choices, so the segmented control above would have to grow a segment for
	// every value, and a pair of arrows asks a person to click their way across.
	// The track and the knob are glass, like everything else that sits on this
	// window's surfaces. Two flat fills on a panel of real material was the one
	// place the light stopped.
	//
	// The knob's glass is drawn first and its rim second, so the knob reads as
	// a thing on the track rather than a hole in it.
	// The composer's history list: how many recent prompts it offers, and which
	// end of them is nearest the editor. Both are its own setting rather than a
	// constant because the right answer is the person's window: a short one has
	// room for a handful, and a tall one for more.
	settingsAppearancePage, settingsSidebarPage, settingsTerminalPage, settingsRelayPage}

func (p settingsPage) title() string {
	switch p {
	case settingsTerminalPage:
		return S("tab.terminal")
	case settingsRelayPage:
		return "Roost Relay"
	case settingsSidebarPage:
		return S("settings.sidebar")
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
	case settingsSidebarPage:
		return "filter"
	default:
		return "gear"
	}
}
func (a *App) showPreferences(page settingsPage) {
	a.settingsRoot = false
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
	case settingsSidebarPage:
		a.sidebarPreferenceFields(s)
	case settingsTerminalPage:
		a.terminalPreferenceFields(s)
	case settingsRelayPage:
		a.relayPreferenceFields(s)
	}
}
func (a *App) preferenceChoice(key, label string, index int, options []string, change func(int)) {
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
		row := lensRow{key: "pref-" + key, selected: index}
		for i, name := range options {
			row.options = append(row.options, lensOption{key: itoa(i), label: name})
		}
		width := min(float32(340), max(float32(220), w-2*Space16))
		if a.phone() {
			// The preference rows live inside a padded glass card on a phone.
			width = max(float32(160), w-2*Space12-2*Space12)
		}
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
		if a.phone() {
			width = max(float32(160), w-2*Space12-2*Space12)
		}
		ui.Row().Style(style.Width(width), style.MinWidth(width), style.Gap(Space12), style.Align(style.Center), style.MinHeight(max(a.segmentedHeight(), settingsControlHeight()+2*Space4))).Children(func() {
			v := ui.NewSignal(float64(value))
			ui.Text(func() string { return fmt.Sprint(int(v.Get())) }).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text), style.MinWidth(Space16), style.TextAlign(style.End))
			ui.StepSlider(v, float64(lo), float64(hi), 1).Style(style.Grow(1), style.MinHeight(max(a.tapMin(), settingsControlHeight()))).Label(label)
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
	ui.Row().Style(style.MinHeight(52), style.Padding(Space8, 0), style.Gap(Space16), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(func() {
			ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text))
			if disabled {
				ui.Text(S("history.notInstalled")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			}
		})
		a.settingsSwitchControl(label, value, disabled, change)
	})
}

// settingsSwitchControl is the switch itself, without a label column, for rows
// that lay out their own label and actions around it.
func (a *App) settingsSwitchControl(label string, value, disabled bool, change func(bool)) ui.Element {
	touch := max(a.tapMin(), settingsControlHeight())
	sig := ui.NewSignal(value)
	sw := ui.SwitchBase(sig).Label(label).Style(style.Width(max(36, touch)), style.Height(max(20, touch)), style.NoShrink(true)).Disabled(disabled)
	sw.Draw(func(p *ui.Painter, bounds ui.Rect) {
		const width, height = 36, 20
		on := sig.Peek()
		position := float32(0)
		if on {
			position = 1
		}
		track := ui.Rect{X: bounds.X + (bounds.W-width)/2, Y: bounds.Y + (bounds.H-height)/2, W: width, H: height}
		a.pal.switchTrack(on).PaintMaterial(p, track, [4]float32{height / 2, height / 2, height / 2, height / 2})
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
		sw.Repaint()
		if !*primed {
			*primed = true
			return
		}
		change(v)
	})
	return sw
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
		a.preferenceChoice("theme", S("settings.theme"), theme, []string{S("settings.themeSystem"), S("settings.themeDark"), S("settings.themeLight")}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.Theme = []string{"system", "dark", "light"}[i]
			})
		})
		lang := 0
		if s.Lang == "zh-Hans" {
			lang = 1
		}
		a.preferenceChoice("language", S("settings.language"), lang, []string{"English", "中文"}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.Lang = []string{"en", "zh-Hans"}[i]
			})
		})
		width := 0
		if s.WideChat {
			width = 1
		}
		a.preferenceChoice("reading-width", S("settings.readingWidth"), width, []string{S("settings.widthStandard"), S("settings.widthWide")}, func(i int) {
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
		a.preferenceChoice("history-order", S("settings.historyOrder"), order, []string{S("settings.historyOldestFirst"), S("settings.historyNewestFirst")}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.HistoryNewestFirst = i == 1
			})
		})
		a.preferenceSwitch(S("settings.notifications"), s.Notify, func(on bool) {
			a.setSettings(func(s *store.Settings) {
				s.Notify = on
			})
		})
		thinking := 0
		switch s.ThinkingDisplay {
		case "hidden":
			thinking = 1
		case "unified":
			thinking = 2
		}
		a.preferenceChoice("thinking", S("settings.thinking"), thinking, []string{S("settings.thinkingInline"), S("settings.thinkingHidden"), S("settings.thinkingUnified")}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.ThinkingDisplay = []string{"", "hidden", "unified"}[i]
			})
		})
		a.preferenceSwitch(S("settings.confirmClose"), s.ConfirmClose, func(on bool) {
			a.setSettings(func(s *store.Settings) {
				s.ConfirmClose = on
			})
		})
		a.preferenceSwitch(S("settings.enterSends"), s.EnterSends, func(on bool) {
			a.setSettings(func(s *store.Settings) {
				s.EnterSends = on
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
		a.preferenceChoice("terminal-cursor", S("settings.terminalCursor"), cursor, []string{S("settings.cursorBar"), S("settings.cursorUnderline"), S("settings.cursorBlock")}, func(i int) {
			a.setSettings(func(s *store.Settings) {
				s.TerminalCursor = []string{"bar", "underline", "block"}[i]
			})
		})
		fontSize := int(s.TerminalFontSize)
		if fontSize == 0 {
			fontSize = int(FontCode)
		}
		a.preferenceSlider(S("settings.terminalFontSize"), fontSize, phoneTermMinFont, phoneTermMaxFont, func(n int) {
			a.setSettings(func(s *store.Settings) {
				s.TerminalFontSize = float32(n)
			})
		})
		if a.phone() {
			widths := [...]int{0, 32, 40, 52, 64}
			widthIdx := 0
			for i, w := range widths {
				if s.TerminalWidth == w {
					widthIdx = i
					break
				}
			}
			a.preferenceChoice("terminal-width", S("settings.terminalWidth"), widthIdx, []string{S("settings.terminalWidthAuto"), "32", "40", "52", "64"}, func(i int) {
				a.setSettings(func(s *store.Settings) {
					s.TerminalWidth = widths[i]
				})
			})
		}
		presets := [...]struct{ x, y float32 }{{8, 6}, {12, 8}, {16, 12}, {20, 16}, {24, 20}}
		labels := []string{"8 × 6", "12 × 8", "16 × 12", "20 × 16", "24 × 20"}
		padding := 2
		for i, preset := range presets {
			if s.TerminalPaddingX == preset.x && s.TerminalPaddingY == preset.y {
				padding = i
				break
			}
		}
		a.preferenceChoice("terminal-padding", S("settings.terminalPadding"), padding, labels, func(i int) {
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
	listen := ui.NewSignal(relayListenValue(s.RelayListen))
	ui.Column().Style(style.Gap(Space12)).Children(func() {
		ui.Text(S("settings.relayIntro")).Style(style.FontSize(13), style.TextColor(a.pal.Text2))
		a.preferenceSwitch(S("settings.relayServer"), s.RelayEnabled, func(on bool) {
			a.setSettings(func(s *store.Settings) {
				s.RelayEnabled = on
				if on && strings.TrimSpace(s.RelayListen) == "" {
					s.RelayListen = "127.0.0.1:9443"
				}
			})
		})
		ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
			ui.Text(S("settings.relayListen")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			in := a.phoneFieldInput(a.textInput(listen))
			in.Placeholder("127.0.0.1:9443")
			in.Element = in.Element.Style(style.Grow(1), style.Height(TouchTarget), style.Padding(0, Space12), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()), style.Radius(RadiusCard))
			in.Label(S("settings.relayListen"))
			ui.Text(S("settings.relayListenHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			a.settingsButton(S("settings.relayApply")).OnClick(func() {
				addr := strings.TrimSpace(listen.Get())
				if !validRelayListen(addr) {
					a.toastErr(S("settings.relayInvalidListen"))
					return
				}
				if addr == "" {
					addr = "127.0.0.1:9443"
				}
				listen.Set(addr)
				a.setSettings(func(st *store.Settings) {
					st.RelayListen = addr
				})
			})
		})
		ui.Dynamic(func() {
			a.rev.Get()
			cur := a.settings.Get()
			if !cur.RelayEnabled {
				return
			}
			if a.relayErr != nil {
				ui.Text(a.relayErr.Error()).Style(style.FontSize(12), style.TextColor(a.pal.Blocked))
			} else {
				ui.Textf(S("settings.relayListening"), relayListenValue(cur.RelayListen)).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			}
			tok := a.relayToken
			if tok == "" {
				tok = a.secret("roost-relay", "token")
			}
			if tok != "" {
				ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
					ui.Text(S("settings.relayToken")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
					ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
						ui.Text(maskRelayToken(tok)).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.Grow(1))
						a.settingsButton(S("settings.relayCopyToken")).OnClick(func() {
							if err := a.writeClipboard(tok); err != nil {
								a.toastErr(err.Error())
								return
							}
							a.toast(S("settings.relayTokenCopied"))
						})
					})
					ui.Text(S("settings.relayTokenHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
				})
			}
			ui.Column().Style(style.Gap(Space4), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
				ui.Text(S("settings.relayTargets")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
				targets := a.relayTargets(cur)
				if len(targets) == 0 {
					ui.Text(S("settings.relayNoTargets")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
					return
				}
				for _, t := range targets {
					ui.Text(t.ID+" · "+t.Kind+" · "+t.Addr).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(1))
				}
			})
		})
	})
}

func relayListenValue(addr string) string {
	if s := strings.TrimSpace(addr); s != "" {
		return s
	}
	return "127.0.0.1:9443"
}

func validRelayListen(addr string) bool {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return true
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	p, err := strconv.Atoi(port)
	return err == nil && p >= 0 && p <= 65535
}

func maskRelayToken(tok string) string {
	if len(tok) > 4 {
		return "••••••••" + tok[len(tok)-4:]
	}
	return "••••••••"
}
