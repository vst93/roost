package app

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
	"net"
	"net/url"
	"strings"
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
	if a.phone() && section == settingsLocal {
		section = settingsRemote
	}
	a.settingsRoot = false
	a.settingsSources = false
	a.settingsPage = settingsSourcePage
	a.cancelFormTest()
	a.confirm = confirmState{}
	a.resetSettingsForm()
	a.settingsSection = section
	if section == settingsLocal {
		a.discoverLocal()
	} else {
		a.stopDiscovery()
	}
	a.refresh()
}
func (a *App) addManualSource() {
	add := func() {
		a.editSource(core.Source{Kind: core.KindHermes, Remote: a.settingsSection == settingsRemote})
	}
	if a.form.editing != nil && a.formChanged() {
		current := *a.form.editing
		a.confirm = confirmState{
			open: true, title: S("remote.discardTitle"), action: S("remote.discardAction"),
			body:  fmt.Sprintf(S("remote.discardBody"), view.SourceLabel(current)),
			onYes: add,
		}
		a.refresh()
		return
	}
	add()
}
func (a *App) sourcesColumn() {
	compact := compactSettings()
	wideRemote := remoteSourcesWide()
	pane := ui.Column().Key("settings-sources").Hidden(func() bool {
		a.rev.Get()
		return compact && !a.settingsSources
	}).Style(style.Height(style.Fill))
	if compact {
		pane.Style(style.Grow(1))
	} else {
		// The navigation rail is a full-height pane against the window's left
		// edge, one step below the content canvas and separated by a hairline.
		pane.Style(
			style.Width(settingsSidebarWidth), style.NoShrink(true),
			style.Background(a.pal.Bg),
			style.BorderWidth(0, 1, 0, 0), style.BorderColor(a.pal.Stroke),
		)
	}
	pane.Children(func() {
		ui.ScrollView().Key("settings-sidebar-scroll").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			listTop := float32(Space16)
			if a.phone() {
				listTop = a.phoneSettingsScrollTop()
			}
			ui.Column().Style(style.Width(style.Fill), style.Padding(listTop, Space16, Space24, Space16), style.Gap(Space8)).Children(func() {
				// A phone reaches the sources list from the settings index and
				// walks back with the header key: the desktop navigation rail above
				// the list only repeated the one destination a phone can reach.
				if !a.phone() {
					ui.DynamicOn(func() string {
						a.rev.Get()
						// The selected destination is bound inside each button: the
						// nav stays mounted while the page changes so its highlight
						// cross-fades instead of rebuilding under the pointer. Motion
						// preference is part of the key because a button built with a
						// transition keeps animating colours under Reduce Motion until
						// it is made without one.
						return fmt.Sprintf("%v/%v/%v", compact, a.phone(), ui.Current().Preferences().ReduceMotion)
					}, func(_ string) {
						pageGroup := func(group settingsPageGroup) {
							if group.titleKey != "" {
								a.settingsNavGroup(S(group.titleKey))
							} else {
								ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(a.pal.Stroke), style.Margin(Space8, 0, Space8, 0))
							}
							for _, page := range group.pages {
								page := page
								a.settingsNavButton(page.title(), page.icon(), func() bool { return a.settingsPage == page }).Style(style.Width(style.Fill)).OnClick(func() {
									a.showPreferences(page)
								})
							}
						}
						if !compact {
							pageGroup(settingsPreferenceGroups[0])
						}
						sections := []settingsSection{settingsLocal, settingsRemote}
						if a.phone() {
							sections = []settingsSection{settingsRemote}
						}
						if !compact {
							a.settingsNavGroup(S("settings.sources"))
						}
						for _, section := range sections {
							selected := func() bool { return a.settingsPage == settingsSourcePage && a.settingsSection == section }
							a.settingsNavButton(section.title(), "sessions", selected).Style(style.Width(style.Fill)).OnClick(func() {
								if a.settingsSection == section {
									a.settingsSources = false
									a.settingsPage = settingsSourcePage
									a.refresh()
								} else {
									a.chooseSettingsSection(section)
									if compact {
										cur := a.settings.Get()
										a.settingsSources = false
										for _, src := range cur.Sources {
											a.settingsSources = a.settingsSources || sourceSection(cur, src) == section
										}
										a.refresh()
									}
								}
							})
						}
						if !compact {
							for _, group := range settingsPreferenceGroups[1:] {
								pageGroup(group)
							}
						}
					})
				}
				ui.DynamicOn(func() string {
					a.rev.Get()
					return a.sourcesPanelKey(a.settings.Get(), compact)
				}, func(_ string) {
					if a.settingsPage != settingsSourcePage {
						return
					}
					showList := compact && a.settingsSources || !compact && a.settingsSection == settingsRemote && !wideRemote
					if !showList {
						return
					}
					s := a.settings.Get()
					var sources []core.Source
					for _, src := range s.Sources {
						if sourceSection(s, src) == a.settingsSection {
							sources = append(sources, src)
						}
					}
					groups := groupSources(sources)
					if a.phone() {
						// The count tells a phone how many connections the list holds
						// without making them count the rows.
						ui.Row().Style(style.Padding(Space16, Space12, Space4, Space12), style.Align(style.Center), style.Gap(Space8)).Children(func() {
							a.label(S("settings.savedSources"), a.pal.Text2).Style(style.Grow(1))
							ui.Text(fmt.Sprint(len(groups))).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
						})
					} else {
						a.label(S("settings.savedSources"), a.pal.Text2).Style(style.Padding(Space16, Space12, Space4, Space12))
					}
					if len(groups) == 0 {
						ui.Text(S("remote.noSaved")).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.Padding(0, Space12, 0, Space12))
					}
					for _, group := range groups {
						a.configuredSourceRow(group, groupEnabled(s, group))
					}
					label := S("remote.add")
					if a.settingsSection == settingsLocal {
						label = S("local.advanced")
					}
					add := wordedIconButton("plus", label, 13).Style(style.MinHeight(settingsControlHeight()))
					if a.phone() {
						// The add action is a liquid-glass key on a phone's sources
						// page, matching the other lifted controls on the canvas.
						add.Style(style.Width(style.Fill), style.Justify(style.Center), style.Radius(RadiusPill), style.BorderWidth(0)).
							Material(a.pal.glassSurface(.40, .34))
					}
					add.OnClick(func() {
						a.addManualSource()
					})
				})
			})
		})
	})
}

// sourcesPanelKey is the saved-source list's identity: it changes when a
// connection, its type set, selection, enabled state or connection state
// changes, so the list rebuilds without remaking the whole settings view.
func (a *App) sourcesPanelKey(s store.Settings, compact bool) string {
	var b strings.Builder
	// settingsSources decides whether the list is on screen at all on a
	// phone: without it the key stayed equal across "editor -> list" and the
	// list's DynamicOn never ran again, leaving the page empty.
	fmt.Fprintf(&b, "%d/%d/%v/%v", a.settingsPage, a.settingsSection, compact, a.settingsSources)
	if a.form.editing != nil {
		fmt.Fprintf(&b, "|e=%s:%s", a.form.editing.ID, secretOwner(*a.form.editing))
	} else {
		b.WriteString("|e=")
	}
	for _, src := range s.Sources {
		if sourceSection(s, src) != a.settingsSection {
			continue
		}
		fmt.Fprintf(&b, "|g=%s|c=%s|%s:%s:%s:%s:%s:%v:%v:%s", secretOwner(src), src.ConnectionID, src.ID, src.Kind, src.Name, src.Addr, string(src.Kind), src.Remote, s.Enabled(src.ID), a.latencyValueText(src.ID))
		if conn, ok := a.client.Conn(src.ID); ok {
			fmt.Fprintf(&b, ":%v", conn.State)
		}
	}
	return b.String()
}

type sourceGroup struct {
	ID      core.SourceID
	Sources []core.Source
}

func groupSources(sources []core.Source) []sourceGroup {
	index := map[core.SourceID]int{}
	var out []sourceGroup
	for _, src := range sources {
		id := secretOwner(src)
		if i, ok := index[id]; ok {
			out[i].Sources = append(out[i].Sources, src)
			continue
		}
		index[id] = len(out)
		out = append(out, sourceGroup{ID: id, Sources: []core.Source{src}})
	}
	return out
}
func groupEnabled(s store.Settings, group sourceGroup) bool {
	for _, src := range group.Sources {
		if !s.Enabled(src.ID) {
			return false
		}
	}
	return true
}
func (a *App) groupSourcesFor(s store.Settings, src core.Source) sourceGroup {
	owner := secretOwner(src)
	group := sourceGroup{ID: owner}
	for _, cand := range s.Sources {
		if secretOwner(cand) == owner {
			group.Sources = append(group.Sources, cand)
		}
	}
	return group
}

func (a *App) setSourceEnabled(src core.Source, enabled bool) {
	if src.ID == "" {
		return
	}
	s := a.settings.Get()
	group := a.groupSourcesFor(s, src)
	if len(group.Sources) == 0 {
		return
	}
	allMatch := true
	for _, member := range group.Sources {
		if s.Enabled(member.ID) != enabled {
			allMatch = false
			break
		}
	}
	if allMatch {
		return
	}
	if !a.prepareReconnect() {
		return
	}
	if s.Access == nil {
		s.Access = map[core.SourceID]store.SourceAccess{}
	}
	for _, member := range group.Sources {
		access := s.Access[member.ID]
		access.Disabled = !enabled
		s.Access[member.ID] = access
	}
	if err := a.settings.Save(s); err != nil {
		a.toastErr(S("local.saveFailed"))
		return
	}
	if !enabled && a.hasSel.Get() {
		if group := a.groupSourcesFor(s, src); len(group.Sources) > 0 {
			for _, member := range group.Sources {
				if a.selected.Get().Source == member.ID {
					a.showSessionList()
					break
				}
			}
		}
	}
	a.replaceConnections()
}

func (a *App) configuredSourceRow(group sourceGroup, enabled bool) {
	if len(group.Sources) == 0 {
		return
	}
	src := group.Sources[0]
	sel := a.form.editing != nil && secretOwner(*a.form.editing) == group.ID
	row := ui.Row().Key(group.ID).Style(style.Width(style.Fill), style.Padding(Space12, Space12), style.Radius(RadiusControl), style.Gap(Space8), style.Align(style.Center), ui.Animate(colourTransition()))
	if compactSettings() {
		row.Style(style.MinHeight(56), style.Radius(RadiusCard), style.Background(a.pal.Elevated.Alpha(.30)), style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.985)))
	}
	row.Style(style.Hover(style.Background(a.pal.Hover)))
	if sel {
		row.Style(style.Background(a.pal.Selected))
	}
	if a.phone() {
		row.Style(style.Padding(Space12, Space16))
	}
	row.Children(func() {
		info := ui.Column().Label(view.SourceLabel(src)+" · "+string(group.ID)).Role(ui.RoleButton).Focusable().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4), style.Pressed(style.Scale(.985)))
		info.Children(func() {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
				ui.Text(view.SourceLabel(src)).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				col := a.pal.Unknown
				for _, member := range group.Sources {
					if conn, ok := a.client.Conn(member.ID); ok {
						switch conn.State {
						case client.StateConnected:
							col = a.pal.Done
						case client.StateError, client.StateOffline:
							col = a.pal.Blocked
						case client.StateConnecting, client.StateReconnecting:
							if col != a.pal.Blocked {
								col = a.pal.Working
							}
						}
						if col == a.pal.Done {
							break
						}
					}
				}
				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(col))
			})
			badges := make([]string, 0, len(group.Sources))
			for _, member := range group.Sources {
				badges = append(badges, sourceKindBadge(member.Kind))
			}
			ui.Text(sourceTransportLabel(src)+" · "+strings.Join(badges, " · ")).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			ui.Text(a.latencyValueText(src.ID)).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			if !enabled {
				ui.Text(S("source.disabled")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			} else if src.Kind.ReadOnly() {
				ui.Text(S("settings.readonly")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
		})
		info.OnClick(func() {
			a.tapHaptic()
			if sel {
				a.settingsSources = false
				a.settingsPage = settingsSourcePage
				// Both decide which panes show, which is a remaking.
				a.refresh()
				return
			}
			if a.form.editing != nil && a.formChanged() {
				current, next := *a.form.editing, src
				a.confirm = confirmState{
					open: true, title: S("remote.discardTitle"), action: S("remote.discardAction"),
					body:  fmt.Sprintf(S("remote.discardBody"), view.SourceLabel(current)),
					onYes: func() { a.editSource(next) },
				}
				a.refresh()
				return
			}
			a.editSource(src)
		})
		toggleLabel := fmt.Sprintf(S("source.accessLabel"), view.SourceLabel(src))
		withTip(a.settingsSwitchControl(toggleLabel, enabled, false, func(on bool) {
			a.tapHaptic()
			a.setSourceEnabled(src, on)
		}).Style(style.Width(TouchTarget), style.Height(TouchTarget)), toggleLabel)
	})
}

func (a *App) manualSourcesIntro() {
	hint, add := S("remote.intro"), S("remote.add")
	if a.phone() {
		hint = S("remote.introPhone")
	}
	if a.settingsSection == settingsAdvanced {
		hint, add = S("remote.advancedHint"), S("remote.addAdvanced")
	}
	if a.phone() {
		// The header already names the page; a desktop-sized heading here just
		// repeated it above the one action this state offers.
		ui.Text(hint).Style(style.FontSize(13), style.TextColor(a.pal.Text2), style.LineHeight(1.5), style.Padding(Space4, Space4, 0, Space4))
		a.settingsPrimaryButton(add).Style(style.Width(style.Fill), style.Justify(style.Center)).OnClick(func() {
			a.addManualSource()
		})
		return
	}
	a.settingsHeading(a.settingsSection.title())
	ui.Text(hint).Style(style.FontSize(13), style.TextColor(a.pal.Text2))
	if compactSettings() {
		ui.Row().Children(func() {
			a.settingsPrimaryButton(add).OnClick(func() {
				a.addManualSource()
			})
		})
	}
}

func validRemoteURL(addr string) bool {
	u, err := url.Parse(strings.TrimSpace(addr))
	return err == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}
func validateRemoteSource(src core.Source) error {
	if src.Kind != core.KindHermes && src.Kind != core.KindHerdrTUI && src.Kind != core.KindHerdrCore {
		return fmt.Errorf("%s", S("remote.kindUnsupported"))
	}
	switch src.Transport {
	case "", "direct":
		if src.Kind != core.KindHermes {
			return fmt.Errorf("%s", S("remote.directHermesOnly"))
		}
		if !validRemoteURL(src.Addr) {
			return fmt.Errorf("%s", S("remote.invalidAddress"))
		}
		return nil
	case "ssh":
		if strings.TrimSpace(src.SSHHost) == "" {
			return fmt.Errorf("%s", S("remote.sshHostMissing"))
		}
		if !validSSHHost(src.SSHHost) {
			return fmt.Errorf("%s", S("remote.sshHostInvalid"))
		}
		if !validSSHUser(src.SSHUser) {
			return fmt.Errorf("%s", S("remote.sshUserInvalid"))
		}
		if src.SSHPort < 0 || src.SSHPort > 65535 {
			return fmt.Errorf("%s", S("remote.sshPortInvalid"))
		}
		// The remote socket path is optional: the host resolves the tool's
		// own default socket unless the person names another.
		switch src.SSHAuth {
		case "", "agent", "password":
		case "key":
			if !src.SSHKeyStored && strings.TrimSpace(src.SSHKeyPath) == "" {
				return fmt.Errorf("%s", S("remote.sshKeyMissing"))
			}
		default:
			return fmt.Errorf("%s", S("remote.sshAuthUnknown"))
		}
		return nil
	case "relay-http":
		if !validRemoteURL(src.Addr) {
			return fmt.Errorf("%s", S("remote.invalidAddress"))
		}
		return nil
	}
	return fmt.Errorf("%s", S("remote.transportUnsupported"))
}
