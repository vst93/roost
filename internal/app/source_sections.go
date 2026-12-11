package app

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/egoist/mygo/style"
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

func (a *App) sourcesColumn() {
	s := a.settings.Get()
	var sources []core.Source
	for _, src := range s.Sources {
		if sourceSection(s, src) == a.settingsSection {
			sources = append(sources, src)
		}
	}
	compact := compactSettings()
	pane := ui.Column().Key("settings-sources").Hidden(compact && !a.settingsSources).Style(style.Height(style.Fill))
	if compact {
		pane.Style(style.Grow(1))
	} else {
		pane.Style(style.Width(settingsSidebarWidth), style.NoShrink(true), style.BorderWidth(0, 1, 0, 0), style.BorderColor(a.pal.Stroke))
	}
	pane.Children(func() {
		ui.ScrollView().Key("settings-sidebar-scroll").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentWidth), style.AlignSelf(style.Center), style.Padding(Space16, Space12, Space24, Space12), style.Gap(Space8)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !compact {
					for _, page := range settingsPreferencePages {
						// TODO(mygo 1.0): settingsNavButton no longer takes a context: give the key to the element it makes with .Key
						a.settingsNavButton(page.title(), page.icon(), a.settingsPage == page).Style(style.Width(style.Fill)).OnClick(func() {
							a.showPreferences(page)
						})
					}
					// TODO(mygo 1.0): .Background(a.pal.Stroke) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(a.pal.Stroke), style.Margin(Space8, 0, Space8, 0))
				}
				for _, section := range []settingsSection{settingsLocal, settingsRemote} {
					selected := a.settingsPage == settingsSourcePage && a.settingsSection == section
					// TODO(mygo 1.0): this handler changes a.settingsSources, a.settingsPage, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					// TODO(mygo 1.0): settingsNavButton no longer takes a context: give the key to the element it makes with .Key
					a.settingsNavButton(section.title(), "sessions", selected).Style(style.Width(style.Fill)).OnClick(func() {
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
					})
				}
				if a.settingsPage != settingsSourcePage {
					return
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(sources) > 0 || compact {
					a.label(S("settings.savedSources"), a.pal.Text2).Style(style.Padding(Space16, Space12, Space4, Space12))
					if len(sources) == 0 {
						// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(S("remote.noSaved")).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.Padding(0, Space12, 0, Space12))
					}
					for _, src := range sources {
						a.configuredSourceRow(src, s.Enabled(src.ID))
					}
				}
				if compact || a.form.editing != nil {
					label := S("remote.add")
					if a.settingsSection == settingsLocal {
						label = S("local.advanced")
					}
					wordedIconButton("plus", label, 13).Style(style.MinHeight(settingsControlHeight())).OnClick(func() {
						a.addManualSource()
					})
				}
			})
		})
	})
}

func (a *App) configuredSourceRow(src core.Source, enabled bool) {
	sel := a.form.editing != nil && a.form.editing.ID == src.ID
	row := ui.Column().Key(src.ID).Label(view.SourceLabel(src)+" · "+string(src.ID)).Role(ui.RoleButton).Focusable().Style(style.Padding(Space12, Space12), style.Radius(RadiusControl), style.Gap(Space4))
	if compactSettings() {
		row.Style(style.MinHeight(56))
	}
	row.Style(style.Hover(style.Background(a.pal.Hover)))
	if sel {
		row.Style(style.Background(a.pal.Selected))
	}
	row.Children(func() {
		ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(view.SourceLabel(src)).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.MaxLines(1), style.Grow(1))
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
			// TODO(mygo 1.0): .Background(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(col))
		})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(view.KindLabel(src.Kind)+" · "+string(src.ID)).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(1))
		if !enabled {
			// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("local.disabled")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		} else if src.Kind.ReadOnly() {
			// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("settings.readonly")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		}
	})
	// TODO(mygo 1.0): this handler changes a.settingsSources, a.settingsPage, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	row.OnClick(func() {
		if sel {
			a.settingsSources, a.settingsPage = false, settingsSourcePage
		} else {
			a.editSource(src)
		}
	})
}

func (a *App) manualSourcesIntro() {
	a.settingsHeading(a.settingsSection.title())
	hint, add := S("remote.intro"), S("remote.add")
	if a.settingsSection == settingsAdvanced {
		hint, add = S("remote.advancedHint"), S("remote.addAdvanced")
	}
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(hint).Style(style.FontSize(13), style.TextColor(a.pal.Text2))
	ui.Row().Children(func() {
		a.settingsPrimaryButton(add).OnClick(func() {
			a.addManualSource()
		})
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
