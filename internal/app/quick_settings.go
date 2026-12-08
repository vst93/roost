package app

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
)

type quickSettingsState struct {
	open, dismissed bool
	showAt, hideAt  time.Time
}

func (a *App) sidebarSettings(c *ui.Context) {
	trigger := bareIconSquare(c, "gear", S("header.settings"), a.actionSize())
	if trigger.Clicked() {
		a.openSettings()
		return
	}
	if a.phone() {
		return
	}
	state := ui.Local(trigger, "quick-settings", func() quickSettingsState { return quickSettingsState{} })
	if a.navigationBlocked() || a.sidebarNav.panel {
		*state = quickSettingsState{}
		return
	}
	now := c.Now()
	focused := trigger.FocusVisible()
	hovered := trigger.Hovered()
	onTrigger := focused || hovered
	if !onTrigger {
		state.dismissed = false
		state.showAt = time.Time{}
	}
	if !state.open && !state.dismissed && onTrigger {
		if state.showAt.IsZero() {
			state.showAt = now.Add(180 * time.Millisecond)
		}
		if focused || !now.Before(state.showAt) {
			state.open = true
		} else {
			c.After(state.showAt.Sub(now))
		}
	}
	trigger.HasPopup(ui.PopupDialog).Expanded(state.open)
	if !state.open {
		return
	}
	focusChoices := focused && c.Shortcut(0, ui.KeyDown)
	var keyboardWithin bool
	panel := ui.PopoverBase(c, trigger, &state.open, func(panel ui.Element) {
		a.popoverSurface(panel.AttachTo(trigger, ui.AnchorBottomEnd, ui.AnchorTopEnd).
			MarginTop(Space4).Radius(RadiusPanel)).Label(S("settings.appearance"))
		entered := ui.Local(panel, "entered", func() bool { return false })
		if !*entered && !c.Preferences().ReduceMotion {
			*entered = true
			panel.AnimatePose(ui.Pose{Y: -Space4, Scale: .96, Fade: .45}, ui.Snappy)
			c.Invalidate()
		} else {
			panel.AnimatePose(ui.Pose{}, ui.Snappy)
		}
		keyboardWithin = a.quickSettingsChoices(c, focusChoices)
	})
	if panel.Dismissed() {
		state.dismissed, state.hideAt = true, time.Time{}
		if keyboardWithin {
			trigger.Focus(ui.FocusOptions{PreventScroll: true})
		}
		c.Invalidate()
		return
	}
	if onTrigger || panel.Hovered() || keyboardWithin {
		state.hideAt = time.Time{}
		return
	}
	if state.hideAt.IsZero() {
		state.hideAt = now.Add(220 * time.Millisecond)
	}
	if now.Before(state.hideAt) {
		c.After(state.hideAt.Sub(now))
		return
	}
	*state = quickSettingsState{}
	c.Invalidate()
}

func (a *App) quickSettingsChoices(c *ui.Context, focusFirst bool) (keyboardWithin bool) {
	s := a.settings.Get()
	theme := s.Theme
	if theme != "dark" && theme != "light" {
		theme = "system"
	}
	size := a.actionSize()
	ui.Column(c).Width(3*size + 4*Space4).Padding(Space4).Gap(Space4).Children(func() {
		ui.Row(c).Label(S("settings.theme")).Gap(Space4).Children(func() {
			for _, option := range []struct{ value, glyph, label string }{
				{"system", "monitor", "settings.themeSystem"},
				{"light", "sun", "settings.themeLight"},
				{"dark", "moon", "settings.themeDark"},
			} {
				b := bareIconSquare(c.Key(option.value), option.glyph, S(option.label), size)
				if theme == option.value {
					b.AccessSelected(true).Background(a.pal.Selected).TextColor(a.pal.AccentText)
				}
				if focusFirst && option.value == "system" {
					b.Focus()
				}
				keyboardWithin = keyboardWithin || b.FocusVisible()
				if b.Clicked() && theme != option.value {
					a.setSettings(func(s *store.Settings) { s.Theme = option.value })
				}
			}
		})
		ui.Box(c).Height(1).FillWidth().Background(a.pal.Stroke)
		ui.Row(c).Label(S("settings.language")).Gap(Space4).Children(func() {
			for _, option := range []struct {
				value, mark, label string
				lang               i18n.Lang
			}{
				{"en", "EN", "English", i18n.EN},
				{"zh-Hans", "中", "中文", i18n.ZH},
			} {
				b := ui.ButtonBase(c.Key(option.value)).Grow(1).Height(size).Center().Radius(RadiusPill).
					Label(option.label).Tooltip(option.label).AccessSelected(i18n.Get() == option.lang)
				ink := a.pal.Text2
				if i18n.Get() == option.lang {
					b.Background(a.pal.Selected)
					ink = a.pal.AccentText
				} else if b.Pressed() || b.Hovered() {
					b.Background(a.pal.Hover)
				}
				if b.FocusVisible() {
					b.FocusRing(true)
					keyboardWithin = true
				}
				b.Children(func() { ui.Text(c, option.mark).FontSize(FontLabel).Bold().TextColor(ink) })
				if b.Clicked() && s.Lang != option.value {
					a.setSettings(func(s *store.Settings) { s.Lang = option.value })
				}
			}
		})
	})
	return keyboardWithin
}
