package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	roostversion "github.com/vst93/roost/internal/version"
	"github.com/vst93/roost/internal/view"
)

// phoneSettingsCard is one semantic group on a phone settings page: a rounded
// surface around only the rows that belong to that group, with the heading
// outside it so the group is named rather than boxed in with its content.
func (a *App) phoneSettingsCard(padY, padX float32, children func()) ui.Element {
	return ui.Column().Style(
		style.Width(style.Fill),
		style.Padding(padY, padX),
		style.Radius(RadiusPanel),
		style.Overflow(style.Clip),
	).Material(a.pal.glassSurface(.82, .52)).Children(children)
}

// preferenceGroup wraps a group of preference rows in its own card on a
// phone. On a desktop the same card groups the rows under their section
// heading: the heading names the group, the card holds it, and the gap between
// two cards is the panel itself. The title bar, navigation rail and grouped
// cards give the desktop page the structure of a settings window.
func (a *App) preferenceGroup(children func()) {
	if a.phone() {
		a.phoneSettingsCard(Space4, Space12, children)
		return
	}
	a.desktopSettingsCard(Space4, Space12, children)
}

// desktopSettingsCard is the desktop counterpart of phoneSettingsCard: one
// surface per group of settings, a single step off the page, with its heading
// above it.
func (a *App) desktopSettingsCard(padY, padX float32, children func()) ui.Element {
	return ui.Column().Style(
		style.Width(style.Fill),
		style.Padding(padY, padX),
		style.Radius(RadiusCard),
		style.BorderWidth(1),
		style.BorderColor(a.pal.Stroke),
		style.Background(a.pal.foldedSurface()),
		style.Overflow(style.Clip),
	).Children(children)
}

// phoneSettingsPageBody is the padded column under a phone settings header.
func (a *App) phoneSettingsPageBody(children func()) {
	ui.Column().Style(
		style.Width(style.Fill),
		style.Padding(a.phoneSettingsScrollTop(), Space16, PhoneDockRoom, Space16),
		style.Gap(Space16),
	).Children(children)
}

// phoneSettingsHeaderHeight is the height of the phone settings title row,
// measured from the top of the safe area down to the bottom of the row.
func (a *App) phoneSettingsHeaderHeight() float32 {
	c := ui.Current()
	bar := c.TitleBar().Peek()
	return a.headerTop(bar) + ToolbarHeight
}

// phoneSettingsContentTop is where a phone settings page's content starts:
// below the status bar, the blended title row and one step of breathing room.
func (a *App) phoneSettingsContentTop() float32 {
	c := ui.Current()
	return c.SafeArea().Peek().Top + a.phoneSettingsHeaderHeight() + Space16
}

// phoneSettingsScrollTop is the top padding a scrolling settings page needs:
// clear of the header normally, and only one step when the storage banner is
// already holding the page down under it.
func (a *App) phoneSettingsScrollTop() float32 {
	if a.local.Err() != nil {
		return Space16
	}
	return a.phoneSettingsContentTop()
}

// phoneSettingsBackdrop lays the phone settings page's blended top: the same
// progressive blur and canvas fade the conversation header uses, covering the
// status bar and title row so the page scrolls through one continuous surface.
func (a *App) phoneSettingsBackdrop() {
	c := ui.Current()
	safeTop := c.SafeArea().Peek().Top
	ui.Box().Key("phone-settings-backdrop").Style(
		style.Position(style.Absolute), style.Top(-safeTop), style.Left(0), style.Right(0),
		style.Height(a.phoneSettingsContentTop()), style.ZIndex(1),
	).Material(mobileTopFade{bg: a.pal.conversationCanvas(), blur: 18}).IgnoreInput(true)
}

// phoneSettingsContent holds the phone's settings stack under the blended top.
// The stack starts at the window's top edge so its scrolling content passes
// under the status bar and title row, where the backdrop blurs it.
func (a *App) phoneSettingsContent() {
	c := ui.Current()
	safeTop := c.SafeArea().Peek().Top
	ui.Column().Key("phone-settings-content").Style(
		style.Position(style.Absolute), style.Top(-safeTop), style.Left(0), style.Right(0), style.Bottom(0),
	).Children(func() {
		ui.Show(func() bool {
			a.rev.Get()
			return a.local.Err() != nil
		}, func() {
			ui.Column().Style(style.PaddingTop(a.phoneSettingsContentTop())).Children(func() {
				a.localStorageBanner()
			})
		})
		ui.DynamicOn(func() bool {
			a.rev.Get()
			return a.settingsRoot
		}, func(root bool) {
			if root {
				pageSwitchFade(a.phoneSettingsRoot())
				return
			}
			row := ui.Row().Key("settings-panes").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Align(style.Stretch))
			row.Children(func() {
				a.sourcesColumn()
				a.settingsForm()
			})
			pageSwitchFade(row)
		})
	})
}

// phoneSettingsPaneHeader is the phone settings page's title row: the same
// liquid-glass key and blended backdrop as the conversation header, with the
// pane's name and version reading straight on the page's top.
func (a *App) phoneSettingsPaneHeader() {
	c := ui.Current()
	bar := c.TitleBar().Peek()
	compact := compactSettings()
	backLabel := func() string {
		a.rev.Get()
		if a.settingsRoot {
			return S("settings.backToChat")
		}
		return S("settings.returnContent")
	}
	title := func() string {
		a.rev.Get()
		if a.settingsRoot {
			return S("settings.title")
		}
		if a.settingsPage == settingsSourcePage {
			if a.settingsSources {
				return S("settings.sources")
			}
			if a.form.editing != nil {
				// Follow what is typed, so the header names the source being
				// created instead of showing the generic form title.
				if name := strings.TrimSpace(a.form.name.Get()); name != "" {
					return name
				}
				if a.form.editing.ID != "" {
					if name := view.SourceLabel(*a.form.editing); name != "" {
						return name
					}
				}
				return S("remote.add")
			}
			return S("settings.sources")
		}
		return a.settingsPage.title()
	}
	version := "v" + roostversion.Current()
	versionTip := fmt.Sprintf(S("about.version"), roostversion.Current())
	ui.Row().Key("phone-settings-header").Style(
		style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(a.headerTop(bar)),
		style.Height(ToolbarHeight), style.Padding(0, Space12), style.Gap(Space8), style.Align(style.Center), style.ZIndex(2),
	).PassThrough(true).Children(func() {
		back := a.mobileLiquidGlassIcon("chevron-left", S("settings.backToChat"), a.actionSize())
		withTip(back.Label(backLabel), backLabel).OnClick(func() {
			a.backSettings(compact)
		})
		ui.Text(title).Style(style.FontSize(18), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
		withTip(ui.Text(version).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.NoShrink(true)), versionTip)
	})
}
