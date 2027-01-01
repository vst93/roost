package app

import (
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

type settingsPage int

const (
	settingsSourcePage settingsPage = iota
	settingsGeneralPage
	settingsShortcutsPage
	settingsAppearancePage
	settingsChatPage
	settingsTerminalPage
	settingsRelayPage
	settingsAboutPage
)

// settingsPageGroup is one group in the settings navigation. The desktop
// sidebar labels each group, and the phone index renders each as its own glass
// card, so both layouts share the same information architecture.
type settingsPageGroup struct {
	titleKey string
	pages    []settingsPage
}

// settingsPageHiddenOnPhone reports whether a preference page only makes
// sense with a local environment. A phone has no local sources and never runs
// the built-in relay server, so the shortcut help sheet and the relay page are
// dropped from its settings index; the desktop navigation keeps both.
func settingsPageHiddenOnPhone(page settingsPage) bool {
	return page == settingsShortcutsPage || page == settingsRelayPage
}

var settingsPreferenceGroups = []settingsPageGroup{
	{titleKey: "settings.groupPreferences", pages: []settingsPage{settingsGeneralPage, settingsShortcutsPage, settingsAppearancePage, settingsChatPage, settingsTerminalPage}},
	{titleKey: "settings.groupSharing", pages: []settingsPage{settingsRelayPage}},
	{titleKey: "", pages: []settingsPage{settingsAboutPage}},
}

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
	settingsGeneralPage, settingsShortcutsPage, settingsAppearancePage, settingsChatPage, settingsTerminalPage, settingsRelayPage, settingsAboutPage}

func (p settingsPage) title() string {
	switch p {
	case settingsGeneralPage:
		return S("settings.general")
	case settingsShortcutsPage:
		return S("settings.shortcuts")
	case settingsChatPage:
		return S("settings.chat")
	case settingsTerminalPage:
		return S("tab.terminal")
	case settingsRelayPage:
		return S("settings.relayTitle")
	case settingsAboutPage:
		return S("settings.about")
	default:
		return S("settings.appearance")
	}
}

func (p settingsPage) navTitle() string {
	switch p {
	case settingsRelayPage:
		return S("settings.relayShort")
	case settingsShortcutsPage:
		return S("settings.shortcutsShort")
	}
	return p.title()
}

func (p settingsPage) description(phone bool) string {
	switch p {
	case settingsGeneralPage:
		return S("settings.generalDesc")
	case settingsShortcutsPage:
		return S("settings.shortcutsDesc")
	case settingsAppearancePage:
		if phone {
			return S("settings.appearanceDescPhone")
		}
		return S("settings.appearanceDesc")
	case settingsChatPage:
		return S("settings.chatDesc")
	case settingsTerminalPage:
		if phone {
			return S("settings.terminalDescPhone")
		}
		return S("settings.terminalDesc")
	case settingsRelayPage:
		return S("settings.relayIntro")
	}
	return ""
}

func (p settingsPage) icon() string {
	switch p {
	case settingsGeneralPage:
		return "monitor"
	case settingsShortcutsPage:
		return "keyboard"
	case settingsAppearancePage:
		return "sun"
	case settingsChatPage:
		return "chat"
	case settingsTerminalPage:
		return "terminal"
	case settingsRelayPage:
		return "remote"
	case settingsAboutPage:
		return "info"
	default:
		return "gear"
	}
}

func (a *App) showPreferences(page settingsPage) {
	a.settingsRoot = false
	a.settingsPage = page
	a.settingsSources = false
	if page == settingsGeneralPage {
		a.loadTaskRuntime()
	}
	// The page the settings view is on is what its key is made of, and the
	// key is only re-read as the revision moves.
	a.refresh()
}

func (a *App) preferenceFields(page settingsPage) {
	if page == settingsAboutPage {
		a.aboutFields()
		return
	}
	s := a.settings.Get()
	gap := float32(Space12)
	if a.phone() {
		gap = Space16
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(gap)).Children(func() {
		if desc := page.description(a.phone()); desc != "" {
			st := []style.Attr{style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.5)}
			if a.phone() {
				st = append(st, style.Padding(0, Space12))
			}
			ui.Text(desc).Style(st...)
		}
		switch page {
		case settingsGeneralPage:
			a.generalFields(s)
		case settingsShortcutsPage:
			a.shortcutFields(s)
		case settingsAppearancePage:
			a.appearanceFields(s)
		case settingsChatPage:
			a.chatFields(s)
		case settingsTerminalPage:
			a.terminalPreferenceFields(s)
		case settingsRelayPage:
			a.relayPreferenceFields(s)
		}
	})
}

func (a *App) preferenceSectionHeading(title string) {
	// Align the heading with the text inside the grouped card below it.
	ui.Text(title).Role(ui.RoleHeading).Level(2).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.TextColor(a.pal.Text2), style.Padding(Space4, Space12))
}

// preferenceSection is one labelled group of settings: a section heading above
// its own card. Every group on every page wears the same shape, so a page reads
// as a list of named groups instead of rows floating on the canvas.
func (a *App) preferenceSection(title string, body func()) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
		a.preferenceSectionHeading(title)
		a.preferenceGroup(body)
	})
}

func (a *App) preferenceChoice(key, label string, index int, options []string, change func(int)) {
	w, _ := windowSize()
	if !compactSettings() {
		w = min(w-settingsSidebarWidth, settingsContentWidth)
	}
	// The row is made once, in the direction it lays out: a Row made and
	// then replaced by a Column stayed in the parent as an empty child, and
	// the parent's dividers drew a stray line where it sat.
	body := func() {
		ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.Grow(1))
		row := lensRow{key: "pref-" + key, selected: index}
		for i, name := range options {
			row.options = append(row.options, lensOption{key: itoa(i), label: name})
		}
		width := min(float32(340), max(float32(220), w-2*Space16))
		trough := []style.Attr{
			style.Width(width), style.MinWidth(width),
			style.MinHeight(max(a.segmentedHeight(), settingsControlHeight()+2*Space4)),
		}
		if a.phone() {
			// The preference rows live inside a padded card on a phone: the
			// trough fills the row's width instead of a fixed width that
			// overran the card's inner padding on a narrow phone.
			trough = []style.Attr{
				style.Width(style.Fill), style.MinWidth(0),
				style.MinHeight(max(a.segmentedHeight(), settingsControlHeight()+2*Space4)),
			}
		}
		ui.Row().Style(trough...).Children(func() {
			a.lensControl([]lensRow{row}, func(_, option int) {
				index = option
				change(option)
			})
		})
	}
	if w < 540 {
		ui.Column().Style(style.Padding(Space12, 0), style.Gap(Space8)).Children(body)
		return
	}
	ui.Row().Style(style.Padding(Space12, 0), style.Align(style.Center), style.Gap(Space16)).Children(body)
}

func (a *App) preferenceSlider(label string, value, lo, hi int, change func(int)) {
	a.preferenceSliderValue(label, value, lo, hi, func(v int) string { return fmt.Sprint(v) }, change)
}

// preferenceSliderValue is preferenceSlider with the current value written by
// show: a number of rows is just its number, while a terminal text size or
// padding pair reads as the size it sets.
func (a *App) preferenceSliderValue(label string, value, lo, hi int, show func(int) string, change func(int)) {
	w, _ := windowSize()
	if !compactSettings() {
		w = min(w-settingsSidebarWidth, settingsContentWidth)
	}
	body := func() {
		ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.Grow(1))
		width := min(float32(340), max(float32(220), w-2*Space16))
		attrs := []style.Attr{
			style.Width(width), style.MinWidth(width), style.Gap(Space12), style.Align(style.Center),
			style.MinHeight(max(a.segmentedHeight(), settingsControlHeight()+2*Space4)),
		}
		if a.phone() {
			attrs = []style.Attr{
				style.Width(style.Fill), style.MinWidth(0), style.Gap(Space12), style.Align(style.Center),
				style.MinHeight(max(a.segmentedHeight(), settingsControlHeight()+2*Space4)),
			}
		}
		ui.Row().Style(attrs...).Children(func() {
			v := ui.NewSignal(float64(value))
			ui.Text(func() string { return show(int(v.Get())) }).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text), style.MinWidth(Space16), style.TextAlign(style.End))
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
	}
	if w < 540 {
		ui.Column().Style(style.Padding(Space12, 0), style.Gap(Space8)).Children(body)
		return
	}
	ui.Row().Style(style.Padding(Space12, 0), style.Align(style.Center), style.Gap(Space16)).Children(body)
}

func (a *App) preferenceSwitch(label string, value bool, change func(bool)) {
	a.settingsSwitch(label, "", value, false, change)
}

func (a *App) preferenceSwitchHint(label, hint string, value bool, change func(bool)) {
	a.settingsSwitch(label, hint, value, false, change)
}

func (a *App) settingsSwitch(label, hint string, value, disabled bool, change func(bool)) {
	ui.Row().Style(style.MinHeight(52), style.Padding(Space8, 0), style.Gap(Space16), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(func() {
			ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text))
			if hint != "" {
				ui.Text(hint).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.4))
			} else if disabled {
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

func (a *App) generalFields(s store.Settings) {
	lang := 0
	if s.Lang == "zh-Hans" {
		lang = 1
	}
	a.preferenceSection(S("settings.sectionBasics"), func() {
		ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
			a.preferenceChoice("language", S("settings.language"), lang, []string{"English", "中文"}, func(i int) {
				a.setSettings(func(s *store.Settings) {
					s.Lang = []string{"en", "zh-Hans"}[i]
				})
			})
			a.preferenceSwitchHint(S("settings.notifications"), S("settings.notificationsHint"), s.Notify, func(on bool) {
				a.setSettings(func(s *store.Settings) {
					s.Notify = on
				})
			})
			a.preferenceSwitchHint(S("settings.confirmClose"), S("settings.confirmCloseHint"), s.ConfirmClose, func(on bool) {
				a.setSettings(func(s *store.Settings) {
					s.ConfirmClose = on
				})
			})
		})
	})
	a.preferenceSection(S("settings.tasks"), func() {
		ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
			a.preferenceSwitchHint(S("settings.tasks"), S("settings.tasksHint"), !s.TasksOff, func(on bool) {
				a.setTasksEnabled(on)
			})
			a.preferenceSwitchHint(S("settings.tasksBackground"), S("settings.tasksBackgroundHint"), s.TasksBackground, func(on bool) {
				a.setSettings(func(st *store.Settings) {
					st.TasksBackground = on
				})
			})
			a.tasksRuntimeRows()
		})
	})
	a.preferenceSection(S("herdr.guideSettingsTitle"), func() {
		ui.Row().Style(style.MinHeight(52), style.Padding(Space8, 0), style.Gap(Space16), style.Align(style.Center)).Children(func() {
			ui.Text(S("herdr.guideSettingsHint")).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.4), style.Grow(1), style.MinWidth(0))
			a.settingsButton(S("herdr.guideOpen")).Style(style.NoShrink(true)).OnClick(func() {
				a.openHerdrGuide()
			})
		})
	})
	a.preferenceSection(S("settings.tokenPricing"), func() {
		a.preferenceGroup(func() {
			a.tokenPricingFields(s.TokenPricing)
		})
	})
	a.preferenceSection(S("about.updates"), func() {
		ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
			a.preferenceSwitchHint(S("update.autoCheck"), S("update.autoCheckHint"), s.UpdateAutoCheck, func(on bool) {
				a.setSettings(func(st *store.Settings) {
					st.UpdateAutoCheck = on
				})
				if on {
					a.StartUpdateCheck(false)
				}
			})
			a.preferenceSwitchHint(S("update.mirror"), S("update.mirrorHint"), s.UpdateMirror, func(on bool) {
				a.setSettings(func(st *store.Settings) {
					st.UpdateMirror = on
				})
				a.resetUpdateRoute()
				a.configureUpdates()
			})
			channel := 0
			switch s.UpdateChannel {
			case "stable":
				channel = 1
			case "preview":
				channel = 2
			}
			a.preferenceChoice("update-channel", S("update.channel"), channel, []string{S("update.channelAuto"), S("update.channelStable"), S("update.channelPreview")}, func(i int) {
				a.setSettings(func(st *store.Settings) {
					st.UpdateChannel = []string{"", "stable", "preview"}[i]
				})
				a.configureUpdates()
			})
			ui.Text(S("update.channelHint")).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.4), style.Padding(0, 0, Space8, 0))
		})
	})
}

func (a *App) appearanceFields(s store.Settings) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(Space24)).Children(func() {
		a.preferenceSection(S("settings.sectionDisplay"), func() {
			ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
				theme := 0
				switch s.Theme {
				case "light":
					theme = 1
				case "dark":
					theme = 2
				}
				// Same order as the quick-settings panel: System, Light, Dark.
				a.preferenceChoice("theme", S("settings.theme"), theme, []string{S("settings.themeSystem"), S("settings.themeLight"), S("settings.themeDark")}, func(i int) {
					a.setSettings(func(s *store.Settings) {
						s.Theme = []string{"system", "light", "dark"}[i]
					})
				})
				// A phone's conversation always fills the screen, and it has no
				// sidebar logo tile: the desktop-only rows stay off its page.
				if !a.phone() {
					width := 0
					if s.WideChat {
						width = 1
					}
					a.preferenceChoice("reading-width", S("settings.readingWidth"), width, []string{S("settings.widthStandard"), S("settings.widthWide")}, func(i int) {
						a.setSettings(func(s *store.Settings) {
							s.WideChat = i == 1
						})
					})
					a.preferenceSwitchHint(S("settings.hideLogo"), S("settings.hideLogoHint"), s.HideLogo, func(on bool) {
						a.setSettings(func(s *store.Settings) {
							s.HideLogo = on
						})
					})
				}
			})
		})
		if !a.phone() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
				a.preferenceSectionHeading(S("settings.sidebar"))
				a.sidebarPreferenceFields(s)
			})
		}
	})
}

func (a *App) chatFields(s store.Settings) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(Space24)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
			a.preferenceSectionHeading(S("settings.sectionReplies"))
			a.preferenceGroup(func() {
				ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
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
					a.preferenceSwitchHint(S("settings.enterSends"), S("settings.enterSendsHint"), s.EnterSends, func(on bool) {
						a.setSettings(func(s *store.Settings) {
							s.EnterSends = on
						})
					})
				})
			})
		})
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
			a.preferenceSectionHeading(S("settings.sectionComposerHistory"))
			a.preferenceGroup(func() {
				ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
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
				})
			})
		})
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
			a.preferenceSectionHeading(S("settings.sectionChanges"))
			a.preferenceGroup(func() {
				ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
					a.preferenceSwitchHint(S("settings.chatChanges"), S("settings.chatChangesHint"), s.ChatChanges, func(on bool) {
						a.setSettings(func(st *store.Settings) {
							st.ChatChanges = on
						})
						if !on {
							a.resetChatChanges()
							a.bump()
						} else {
							a.syncChatChangesSession(core.Session{}, false)
							if session, ok := a.session(); ok {
								a.syncChatChangesSession(session, true)
							}
						}
					})
				})
			})
		})
	})
}

func (a *App) terminalPreferenceFields(s store.Settings) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(Space16)).Children(func() {
		a.terminalDisplayPreview()
		a.preferenceGroup(func() {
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
				// A phone's split screen is a card deck with its own focus look,
				// so the desktop split focus style choice is not shown there.
				if !a.phone() {
					splitFocus := 0
					if s.SplitPaneFocus == store.SplitPaneFocusBorder {
						splitFocus = 1
					}
					a.preferenceChoice("split-pane-focus", S("settings.splitPaneFocus"), splitFocus, []string{S("settings.splitPaneGlass"), S("settings.splitPaneBorder")}, func(i int) {
						a.setSettings(func(s *store.Settings) {
							s.SplitPaneFocus = []string{store.SplitPaneFocusGlass, store.SplitPaneFocusBorder}[i]
						})
					})
				}
				a.preferenceSliderValue(S("settings.terminalFontSize"), int(mobileTermFontSize(s.TerminalFontSize)), mobileTermMinFont, mobileTermMaxFont, terminalFontSizeValue, func(v int) {
					a.setSettings(func(s *store.Settings) {
						s.TerminalFontSize = float32(v)
					})
				})
				a.preferenceSliderValue(S("settings.terminalPadding"), terminalPaddingPresetIndex(s.TerminalPaddingX, s.TerminalPaddingY), 0, len(terminalPaddingPresets)-1, terminalPaddingPresetValue, func(i int) {
					a.setSettings(func(s *store.Settings) {
						s.TerminalPaddingX, s.TerminalPaddingY = terminalPaddingPresets[i].x, terminalPaddingPresets[i].y
					})
				})
				a.preferenceSwitchHint(S("settings.terminalCopyOnSelect"), S("settings.terminalCopyOnSelectHint"), s.TerminalCopyOnSelect, func(on bool) {
					a.setSettings(func(s *store.Settings) {
						s.TerminalCopyOnSelect = on
					})
				})
			})
		})
	})
}

func (a *App) relayPreferenceFields(s store.Settings) {
	listen := ui.NewSignal(relayListenValue(s.RelayListen))
	ui.Column().Style(style.Gap(Space12)).Children(func() {
		a.preferenceGroup(func() {
			a.preferenceSwitch(S("settings.relayServer"), s.RelayEnabled, func(on bool) {
				a.setSettings(func(s *store.Settings) {
					s.RelayEnabled = on
					if on && strings.TrimSpace(s.RelayListen) == "" {
						s.RelayListen = "127.0.0.1:9443"
					}
				})
			})
			fieldCol := ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth))
			if a.phone() {
				fieldCol.Style(style.Padding(Space8, 0))
			}
			fieldCol.Children(func() {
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
		})
		ui.DynamicOn(func() string {
			a.rev.Get()
			cur := a.settings.Get()
			if !cur.RelayEnabled {
				return ""
			}
			tok := a.relayToken
			if tok == "" {
				tok = a.secret("roost-relay", "token")
			}
			var b strings.Builder
			fmt.Fprintf(&b, "%v/%s/%s|", a.relayErr, relayListenValue(cur.RelayListen), tok)
			for _, t := range a.relayTargets(cur) {
				fmt.Fprintf(&b, "%s:%s:%s|", t.ID, t.Kind, t.Addr)
			}
			return b.String()
		}, func(key string) {
			if key == "" {
				return
			}
			cur := a.settings.Get()
			body := func() {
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
			}
			if a.phone() {
				a.phoneSettingsCard(Space12, Space12, func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(Space12)).Children(body)
				})
				return
			}
			body()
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

func priceFieldValue(v float64) string {
	if v <= 0 {
		return ""
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func parsePriceField(raw string) (float64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, true
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// tokenPricingFields edits the optional per-million-token prices used to
// estimate task costs. Prices stay local to the window; task services only
// report token counts.
func (a *App) tokenPricingFields(p store.TokenPricing) {
	fields := []struct {
		labelKey string
		sig      *ui.Signal[string]
	}{
		{"settings.tokenPricingInput", ui.NewSignal(priceFieldValue(p.Input))},
		{"settings.tokenPricingOutput", ui.NewSignal(priceFieldValue(p.Output))},
		{"settings.tokenPricingCacheRead", ui.NewSignal(priceFieldValue(p.CacheRead))},
		{"settings.tokenPricingCacheWrite", ui.NewSignal(priceFieldValue(p.CacheWrite))},
	}
	ui.Column().Style(style.Width(style.Fill), style.Padding(Space8, 0), style.Gap(Space8)).Children(func() {
		for _, f := range fields {
			label := S(f.labelKey)
			ui.Row().Style(style.MinHeight(44), style.Align(style.Center), style.Gap(Space12)).Children(func() {
				ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(0))
				in := a.phoneFieldInput(a.textInput(f.sig))
				in.Placeholder("0")
				in.Element = in.Element.Style(style.Width(120), style.NoShrink(true), style.Height(TouchTarget), style.Padding(0, Space12), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()), style.Radius(RadiusCard))
				in.Label(label)
			})
		}
		ui.Text(S("settings.tokenPricingHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.LineHeight(1.4))
		a.settingsButton(S("settings.tokenPricingSave")).OnClick(func() {
			var prices [4]float64
			for i, f := range fields {
				v, ok := parsePriceField(f.sig.Get())
				if !ok {
					a.toastErr(S("settings.tokenPricingInvalid"))
					return
				}
				prices[i] = v
			}
			a.setSettings(func(st *store.Settings) {
				st.TokenPricing = store.TokenPricing{
					Input: prices[0], Output: prices[1], CacheRead: prices[2], CacheWrite: prices[3],
				}
			})
		})
	})
}
