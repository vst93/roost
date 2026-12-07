package app

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

type settingsSection int

const (
	settingsLocal settingsSection = iota
	settingsRemote
	settingsAdvanced
)

func (s settingsSection) title() string {
	switch s {
	case settingsRemote:
		return S("remote.title")
	case settingsAdvanced:
		return S("remote.advanced")
	default:
		return S("local.title")
	}
}

// This is a display classification only. Never rewrite legacy Remote flags or
// move a configured source as a side effect of discovering nearby services.
func sourceSection(s store.Settings, src core.Source) settingsSection {
	if s.Access[src.ID].Local {
		return settingsLocal
	}
	if src.Remote || src.ViaHub != "" || src.Transport != "" {
		return settingsRemote
	}
	if src.Kind == core.KindHermes && src.Addr != "" {
		u, err := url.Parse(src.Addr)
		if err == nil && u.Hostname() != "" {
			host := strings.ToLower(u.Hostname())
			ip := net.ParseIP(host)
			if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
				return settingsRemote
			}
		}
	}
	return settingsLocal
}

func (a *App) chooseSettingsSection(section settingsSection) {
	a.settingsSources, a.settingsPage = false, settingsSourcePage
	a.cancelFormTest()
	a.confirm = confirmState{}
	a.form = settingsForm{}
	a.settingsSection = section
	if section == settingsLocal {
		a.discoverLocal()
	} else {
		a.stopDiscovery()
	}
	a.refresh()
}

func (a *App) addManualSource() {
	a.editSource(core.Source{Kind: core.KindHermes, Remote: a.settingsSection == settingsRemote})
}

func (a *App) sourcesColumn(c *ui.Context) {
	s := a.settings.Get()
	var sources []core.Source
	for _, src := range s.Sources {
		if sourceSection(s, src) == a.settingsSection {
			sources = append(sources, src)
		}
	}
	compact := compactSettings(c)
	pane := ui.Column(c.Key("settings-sources")).Hidden(compact && !a.settingsSources).FillHeight()
	if compact {
		pane.Grow(1)
	} else {
		pane.Width(settingsSidebarWidth).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(a.pal.Stroke)
	}
	pane.Children(func() {
		ui.Scroll(c.Key("settings-sidebar-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().MaxWidth(settingsContentWidth).AlignSelf(ui.Center).
				Padding(Space16, Space12, Space24, Space12).Gap(Space8).Children(func() {
				if !compact {
					for _, page := range settingsPreferencePages {
						if a.settingsNavButton(c.Key(page), page.title(), page.icon(), a.settingsPage == page).FillWidth().Clicked() {
							a.showPreferences(page)
						}
					}
					ui.Box(c).FillWidth().Height(1).Background(a.pal.Stroke).MarginY(Space8)
				}
				for _, section := range []settingsSection{settingsLocal, settingsRemote} {
					selected := a.settingsPage == settingsSourcePage && a.settingsSection == section
					if a.settingsNavButton(c.Key(section), section.title(), "sessions", selected).FillWidth().Clicked() {
						if a.settingsSection == section {
							a.settingsSources, a.settingsPage = false, settingsSourcePage
						} else {
							a.chooseSettingsSection(section)
							if compact {
								for _, src := range s.Sources {
									a.settingsSources = a.settingsSources || sourceSection(s, src) == section
								}
							}
						}
					}
				}
				if a.settingsPage != settingsSourcePage {
					return
				}
				if len(sources) > 0 || compact {
					a.label(c, S("settings.savedSources"), a.pal.Text2).Padding(Space16, Space12, Space4, Space12)
					if len(sources) == 0 {
						ui.Text(c, S("remote.noSaved")).FontSize(12).TextColor(a.pal.Text3).PaddingX(Space12).Wrap()
					}
					for _, src := range sources {
						a.configuredSourceRow(c, src, s.Enabled(src.ID))
					}
				}
				if compact || a.form.editing != nil {
					label := S("remote.add")
					if a.settingsSection == settingsLocal {
						label = S("local.advanced")
					}
					if b := wordedIconButton(c, "plus", label, 13); b.MinHeight(settingsControlHeight(c)).Clicked() {
						a.addManualSource()
					}
				}
			})
		})
	})
}

func (a *App) configuredSourceRow(c *ui.Context, src core.Source, enabled bool) {
	sel := a.form.editing != nil && a.form.editing.ID == src.ID
	row := ui.Column(c.Key(src.ID)).Label(view.SourceLabel(src)+" · "+string(src.ID)).Role(ui.RoleButton).Focusable().Padding(Space12, Space12).Radius(RadiusControl).Gap(Space4)
	if compactSettings(c) {
		row.MinHeight(56)
	}
	if sel {
		row.Background(a.pal.Selected)
	} else if row.Hovered() {
		row.Background(a.pal.Hover)
	}
	row.Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, view.SourceLabel(src)).FontSize(13).TextColor(a.pal.Text).MaxLines(1).Grow(1)
			col := a.pal.Unknown
			if conn, ok := a.client.Conn(src.ID); ok {
				switch conn.State {
				case client.StateConnected:
					col = a.pal.Done
				case client.StateError, client.StateOffline:
					col = a.pal.Blocked
				case client.StateConnecting, client.StateReconnecting:
					col = a.pal.Working
				}
			}
			ui.Box(c).Size(6, 6).Radius(3).Background(col)
		})
		ui.Text(c, view.KindLabel(src.Kind)+" · "+string(src.ID)).FontSize(11).TextColor(a.pal.Text3).MaxLines(1)
		if !enabled {
			ui.Text(c, S("local.disabled")).FontSize(11).TextColor(a.pal.Text3)
		} else if src.Kind.ReadOnly() {
			ui.Text(c, S("settings.readonly")).FontSize(11).TextColor(a.pal.Text3)
		}
	})
	if row.Clicked() {
		if sel {
			a.settingsSources, a.settingsPage = false, settingsSourcePage
		} else {
			a.editSource(src)
		}
	}
}

func (a *App) manualSourcesIntro(c *ui.Context) {
	a.settingsHeading(c, a.settingsSection.title())
	hint, add := S("remote.intro"), S("remote.add")
	if a.settingsSection == settingsAdvanced {
		hint, add = S("remote.advancedHint"), S("remote.addAdvanced")
	}
	ui.Text(c, hint).FontSize(13).TextColor(a.pal.Text2).Wrap()
	ui.Row(c).Children(func() {
		if a.settingsPrimaryButton(c, add).Clicked() {
			a.addManualSource()
		}
	})
}

// Validate the explicit remote HTTP entry; never silently turn an empty remote
// address into the local default, or save credentials embedded in a URL.
func validateRemoteSource(src core.Source) error {
	if src.Transport == "ssh" {
		if strings.TrimSpace(src.SSHHost) == "" {
			return fmt.Errorf("%s", S("remote.invalidAddress"))
		}
		return nil
	}
	if src.Kind != core.KindHermes && src.Transport != "relay-http" {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(src.Addr))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s", S("remote.invalidAddress"))
	}
	return nil
}
