package app

import (
	"slices"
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
	focusChoices := focused && trigger.Shortcut(0, ui.KeyDown)
	var keyboardWithin bool
	panel := ui.PopoverBase(c, trigger, &state.open, func(panel ui.Element) {
		a.popoverSurface(panel.AttachTo(trigger, ui.AnchorBottomEnd, ui.AnchorTopEnd).
			MarginTop(Space4).Radius(RadiusPanel)).Label(S("settings.appearance")).TransformOrigin(.92, 0)
		entered := ui.Local(panel, "entered", func() bool { return false })
		if !*entered && !c.Preferences().ReduceMotion {
			*entered = true
			panel.AnimatePose(ui.Pose{Y: -Space4, Scale: .94, Fade: .36}, ui.Snappy)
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
	themes := []string{"system", "light", "dark"}
	currentTheme := max(0, slices.Index(themes, s.Theme))
	languages := []string{"en", "zh-Hans"}
	currentLanguage := 0
	if i18n.Get() == i18n.ZH {
		currentLanguage = 1
	}
	theme, language := currentTheme, currentLanguage
	ui.Column(c).Width(216).Padding(Space8, Space12).Gap(Space4).Children(func() {
		themeFocused := a.quickSettingRow(c.Key("theme"), S("settings.theme"), &theme, focusFirst,
			[]string{S("settings.themeSystem"), S("settings.themeLight"), S("settings.themeDark")},
			"monitor", "sun", "moon")
		languageFocused := a.quickSettingRow(c.Key("language"), S("settings.language"), &language, false,
			[]string{"English", "中文"})
		keyboardWithin = themeFocused || languageFocused
	})
	if theme != currentTheme || language != currentLanguage {
		a.setSettings(func(s *store.Settings) {
			if theme != currentTheme {
				s.Theme = themes[theme]
			}
			if language != currentLanguage {
				s.Lang = languages[language]
			}
		})
	}
	return keyboardWithin
}

func (a *App) quickSettingRow(c *ui.Context, label string, index *int, focusSelected bool, labels []string, glyphs ...string) (keyboardWithin bool) {
	selected := *index
	ui.Row(c).AlignItems(ui.Center).Gap(Space12).Children(func() {
		ui.Text(c, label).FontSize(FontLabel).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
		parts := ui.SegmentedBase(c, index, len(labels))
		track := a.glassSegmentTrack(c, parts.Track, selected, len(labels)).
			FocusGroup(ui.Horizontal).Width(120).Label(label)
		track.Children(func() {
			for i, name := range labels {
				segment := parts.Segment(i).Grow(1).Basis(0).MinHeight(a.actionSize()).
					Radius(RadiusPill).Label(name).Background(ui.Transparent)
				ink := a.pal.Text2
				if i == selected {
					ink = a.pal.AccentText
					if focusSelected {
						segment.Focus()
					}
				} else if segment.Hovered() || segment.Pressed() {
					segment.Background(a.pal.hoverWash())
					ink = a.pal.Text
				}
				if segment.FocusVisible() {
					segment.FocusRing(true)
					keyboardWithin = true
				}
				if i < len(glyphs) {
					segment.Tooltip(name)
				}
				segment.Children(func() {
					if i < len(glyphs) {
						ui.Icon(c, icon(glyphs[i])).Size(Space16, Space16).TextColor(ink)
					} else {
						ui.Text(c, name).FontSize(FontLabel).TextColor(ink).MaxLines(1)
					}
				})
			}
		})
	})
	return keyboardWithin
}
