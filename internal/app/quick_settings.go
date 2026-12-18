package app

import (
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
)

// quickHoverOpenDelay is how long the pointer rests on the gear before the
// quick panel opens: a pointer passing over it, or one that clicks straight
// away, must not see a popup it never asked for.
const quickHoverOpenDelay = 180 * time.Millisecond

func (a *App) sidebarSettings() {
	// The gear floats over the sidebar list on its own pane of liquid glass.
	// The glass sits under the button rather than in its material so the
	// pointer wash still reads as a control lighting up on that pane.
	surface := ui.Box().Style(style.Width(a.actionSize()), style.Height(a.actionSize()), style.Radius(RadiusPill)).Material(a.pal.glassSurface(.62, .58))
	surface = a.pal.Elevation(surface)
	var trigger ui.Element
	surface.Children(func() {
		trigger = ui.ButtonBase().Style(
			style.Width(a.actionSize()),
			style.Height(a.actionSize()),
			style.Radius(RadiusPill),
			style.Hover(style.Background(a.pal.hoverWash())),
			style.Pressed(style.Background(a.pal.pressWash())),
			ui.Animate(colourTransition()),
		).Label(S("header.settings")).Tooltip(S("header.settings"))
		trigger.FocusRing(true)
		trigger.Children(func() {
			ui.Icon(icon("gear")).Style(style.Width(Space16), style.Height(Space16))
		})
		trigger.OnClick(func() {
			a.openQuickSettingsPage()
		})
	})

	if a.phone() {
		return
	}
	if a.navigationBlocked() || peekSignal(a.sidebarNav.panel) {
		return
	}
	// The panel's open state outlives the page: a theme switch rebuilds the
	// page, and the panel has to stay open over the new colours.
	open := a.quickOpen
	keyOpen := ui.NewSignal(false)
	hovered := ui.NewSignal(false)
	inside := ui.NewSignal(false)
	// A hover open waits for the pointer to rest on the gear; leaving it, or
	// clicking it, cancels the wait so a click into settings never shows a
	// panel on the way out.
	var hoverTimer func()
	cancelHoverOpen := func() {
		if hoverTimer != nil {
			hoverTimer()
			hoverTimer = nil
		}
	}
	ui.OnCleanup(cancelHoverOpen)
	// scheduleHoverOpen waits for the pointer to rest on the gear before the
	// panel opens: a pointer passing over it, or one that clicks straight away,
	// must not see a popup it never asked for.
	scheduleHoverOpen := func() {
		if a.quickHoverSuppressed || open.Peek() || hoverTimer != nil || !hovered.Peek() {
			return
		}
		c := ui.Current()
		hoverTimer = c.After(quickHoverOpenDelay, func() {
			hoverTimer = nil
			if hovered.Peek() && !a.quickHoverSuppressed && a.screen.Peek() == ScreenChat {
				open.Set(true)
			}
		})
	}
	// Down, Enter and Space from the trigger open the panel and hand the
	// keyboard to its first row, so the panel is reachable from the keyboard
	// as it is from the pointer.
	trigger.OnKey(func(k ui.KeyEvent) bool {
		switch k.Key {
		case ui.KeyDown, ui.KeySpace:
			cancelHoverOpen()
			keyOpen.Set(true)
			open.Set(true)
			return true
		case ui.KeyEnter:
			// Enter with the panel open stays in it; with it closed it is
			// the button's own key, which opens the full settings page.
			return open.Peek()
		}
		return false
	})
	trigger.OnHover(func(in bool) {
		hovered.Set(in)
		if !in {
			cancelHoverOpen()
			return
		}
		scheduleHoverOpen()
	})
	// A pointer that moves while resting on the gear after a click into
	// settings is a fresh hover: moving anywhere in the sidebar re-arms it.
	trigger.OnPointerMove(func(float32, float32) {
		a.quickHoverSuppressed = false
		scheduleHoverOpen()
	})
	trigger.HasPopup(ui.PopupDialog).Expanded(open)
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Style(style.Radius(RadiusPanel), style.Margin(Space4, 0, 0, 0), style.Origin(.92, 0))
		panel.OnHover(func(in bool) {
			inside.Set(in)
			if in {
				cancelHoverOpen()
				open.Set(true)
			}
		})
		panel.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape {
				open.Set(false)
				trigger.Focus()
				return true
			}
			return false
		})
		a.popoverSurface(panel).Label(S("settings.appearance"))
		a.quickSettingsChoices(keyOpen.Peek())
	}, ui.Placement{Side: ui.SideTop, Align: style.Start, Offset: Space4})
	ui.Watch(func() bool { return hovered.Get() || inside.Get() }, func(over, prev bool) {
		// The first run after a rebuild reads two fresh signals; only a
		// pointer that was inside and left closes the panel.
		if over || !prev {
			return
		}
		c := ui.Current()
		c.After(220*time.Millisecond, func() {
			if !hovered.Peek() && !inside.Peek() {
				open.Set(false)
			}
		})
	})
}

func quickSettingsMinWidth() float32 { return 280 }

// openQuickSettingsPage is the way out of the hover panel into the full
// settings page. openSettings closes the panel itself, so a click is a
// destination rather than a stop on the way: coming back from settings must
// not show a popup the person already left. The gear is rebuilt when the page
// comes back, and a pointer still resting on it is reported as entering the
// fresh node, so hover stays disarmed until the pointer moves again
// (sidebar's pointer move re-arms it).
func (a *App) openQuickSettingsPage() {
	a.quickHoverSuppressed = true
	a.openSettings()
}

// quickSettingsFooter adds the one action that is not a quick choice: the door
// to the full settings page, for everything the panel does not carry.
func (a *App) quickSettingsFooter() {
	ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(a.pal.Stroke), style.Margin(Space4, 0, Space4, 0))
	b := ui.ButtonBase().Style(
		style.Width(style.Fill),
		style.MinHeight(a.actionSize()),
		style.Padding(0, Space8),
		style.Gap(Space8),
		style.Justify(style.Start),
		style.Align(style.Center),
		style.Radius(RadiusControl),
		style.Hover(style.Background(a.pal.hoverWash())),
		style.Pressed(style.Background(a.pal.pressWash())),
		ui.Animate(colourTransition()),
	).Label(S("quick.allSettings")).Tooltip(S("quick.allSettingsHint"))
	b.FocusRing(true)
	b.Children(func() {
		ui.Icon(icon("gear")).Style(style.Width(15), style.Height(15), style.TextColor(a.pal.Text2))
		ui.Text(S("quick.allSettings")).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text), style.Grow(1), style.MaxLines(1))
		ui.Icon(icon("chevron-right")).Style(style.Width(Space12), style.Height(Space12), style.TextColor(a.pal.Text3))
	})
	b.OnClick(func() {
		a.openQuickSettingsPage()
	})
}

func (a *App) quickSettingsChoices(focusFirst bool) (keyboardWithin bool) {
	s := a.settings.Get()
	themes := []string{"system", "light", "dark"}
	currentTheme := max(0, slices.Index(themes, s.Theme))
	languages := []string{"en", "zh-Hans"}
	currentLanguage := 0
	if i18n.Get() == i18n.ZH {
		currentLanguage = 1
	}
	ui.Column().Style(style.Width(quickSettingsMinWidth()), style.MinWidth(quickSettingsMinWidth()), style.Padding(Space8, Space12), style.Gap(Space4)).Children(func() {
		themeFocused := a.quickSettingRow("theme", S("settings.theme"), currentTheme, focusFirst,
			[]string{S("settings.themeSystem"), S("settings.themeLight"), S("settings.themeDark")},
			func(i int) {
				a.setSettings(func(s *store.Settings) { s.Theme = themes[i] })
			})
		languageFocused := a.quickSettingRow("language", S("settings.language"), currentLanguage, false,
			[]string{"English", "中文"},
			func(i int) {
				a.setSettings(func(s *store.Settings) { s.Lang = languages[i] })
			})
		a.quickSettingsFooter()
		keyboardWithin = themeFocused || languageFocused
	})
	return keyboardWithin
}

func (a *App) quickSettingRow(key, label string, selected int, focusSelected bool, labels []string, onPick func(int), glyphs ...string) (keyboardWithin bool) {
	ui.Row().Style(style.Align(style.Center), style.Gap(Space8)).Children(func() {
		// The label takes its natural width and the options take the rest, so
		// a short Chinese label does not leave a blank column while a longer
		// option (跟随系统) keeps its full text.
		ui.Text(label).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.NoShrink(true), style.MaxLines(1))
		// The same control the filter panel and the settings page use: a flat trough with a
		// travelling lens. See lensControl.
		row := lensRow{key: "quick-" + key, selected: selected, focusSelected: focusSelected}
		for i, name := range labels {
			option := lensOption{key: itoa(i), label: name}
			if i < len(glyphs) {
				option.glyph, option.tooltip = glyphs[i], name
			}
			row.options = append(row.options, option)
		}
		// The row reports whether the focus is inside it, which is what keeps the panel open
		// while a person is choosing and lets Escape hand it back to the trigger.
		ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			keyboardWithin = a.lensControl([]lensRow{row}, func(_, option int) {
				onPick(option)
			})
		})
	})
	return keyboardWithin
}
