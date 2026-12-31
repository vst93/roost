package app

import (
	"bytes"
	"context"
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/acp"
	"github.com/vst93/roost/internal/adapter/herdrcore"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/adapter/historyremote"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
	"github.com/vst93/roost/internal/store"
	roostversion "github.com/vst93/roost/internal/version"
	"github.com/vst93/roost/internal/view"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (a *App) cancelFormTest() {
	if a.form.testCancel != nil {
		a.form.testCancel()
		a.form.testCancel = nil
		a.form.testing = false
		a.form.testSeq++
	}
}
func (a *App) openSettings() {
	if a.blockQueueEditNavigation() {
		return
	}
	if a.mobileDrawer != nil {
		a.mobileDrawer.Set(false)
	}
	// The quick-settings panel is a stop on the chat page, not something to
	// carry into settings and back: clicking the gear navigates away, so the
	// panel closes and the way back shows no leftover popup.
	if a.quickOpen != nil {
		a.quickOpen.Set(false)
	}
	a.requestReveal = nil
	a.requestPanel = nil
	a.renamePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.cancelFormTest()
	a.queueDetail = nil
	a.closeChatChangesPanel()
	a.screen.Set(ScreenSettings)
	a.settingsSources = false
	a.settingsPage = settingsPreferenceGroups[0].pages[0]
	a.settingsRoot = false
	if a.phone() {
		// A phone opens settings on its index of pages, not on a preference
		// page: the index is the phone's navigation. Its connections are
		// remote ones: there is no local runtime inside the app sandbox.
		a.settingsRoot = true
		a.settingsPage = settingsSourcePage
		a.settingsSection = settingsRemote
	}
	a.cancelFormTest()
	a.stopDiscovery()
	a.confirm = confirmState{}
	a.resetSettingsForm()
	if a.settingsPage == settingsGeneralPage {
		a.loadTaskRuntime()
	}
	a.refresh()
}
func (a *App) closeSettings() {
	a.cancelFormTest()
	a.stopDiscovery()
	a.confirm = confirmState{}
	// The quick panel belongs to the chat page: coming back must not show a
	// popup the person already left, and a pointer still resting on the gear
	// waits until it actually moves (sidebar's pointer move re-arms hover).
	if a.quickOpen != nil {
		a.quickOpen.Set(false)
	}
	a.quickHoverSuppressed = true
	a.screen.Set(ScreenChat)
	a.settingsSources = false
	a.settingsPage = settingsSourcePage
	a.resetSettingsForm()
	a.refresh()
}
func (a *App) resetSettingsForm() {
	a.formGen++
	a.form = newSettingsForm()
}
func (a *App) formSnapshot() formValues {
	return formValues{
		name: a.form.name.Peek(), addr: a.form.addr.Peek(),
		kind: a.form.kind.Peek(), transport: a.form.transport.Peek(),
		kinds: a.kindsFormSignature(), kindFields: a.kindFieldsSignature(),
		sshHost: a.form.sshHost.Peek(), sshUser: a.form.sshUser.Peek(), sshPort: a.form.sshPort.Peek(),
		sshRemoteAddr: a.form.sshRemoteAddr.Peek(), relayTarget: a.form.relayTarget.Peek(),
		sshAuth: a.form.sshAuth.Peek(), sshKeyPath: a.form.sshKeyPath.Peek(),
		sshKeyLabel: a.form.sshKeyLabel.Peek(), sshKeySize: len(a.form.sshKeyData),
		sshKeyPass: a.form.sshKeyPass.Peek(), sshPassword: a.form.sshPassword.Peek(),
		token: a.form.token.Peek(), hermesToken: a.form.hermesToken.Peek(), hermesAuth: a.form.hermesAuth.Peek(), user: a.form.user.Peek(), pass: a.form.pass.Peek(),
	}
}
func (a *App) kindsFormSignature() string {
	kinds := a.form.kinds.Peek()
	var b strings.Builder
	for _, kind := range kinds {
		b.WriteString(string(kind))
		b.WriteByte(',')
	}
	return b.String()
}
func (a *App) kindFieldsSignature() string {
	var b strings.Builder
	for _, kind := range a.form.kinds.Peek() {
		draft := a.form.drafts[kind]
		if draft == nil {
			continue
		}
		fmt.Fprintf(&b, "%s:%s:%s|", kind, draft.sshRemoteAddr.Peek(), draft.relayTarget.Peek())
	}
	return b.String()
}
func (a *App) formChanged() bool {
	return a.form.editing != nil && a.formSnapshot() != a.form.base
}
func (a *App) settingsView() {
	compact := compactSettings()
	outer := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
	if a.phone() {
		outer.Style(style.Background(a.pal.conversationCanvas()))
	}
	outer.Children(func() {
		a.settingsPaneHeader()
		ui.Show(func() bool {
			a.rev.Get()
			return a.local.Err() != nil
		}, func() {
			a.localStorageBanner()
		})
		// A phone navigates settings as a list of pages, not as a row of tabs:
		// five tabs on a 390-point screen were 70 points each and clipped their
		// own names. The root list replaces the tab row, and each page is a
		// full screen with a back arrow.
		if a.phone() {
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
			return
		}
		if compact {
			ui.Show(func() bool {
				a.rev.Get()
				return !a.settingsSources
			}, func() {
				a.compactSettingsNavigation()
			})
		}
		// The desktop page is a full-window two-pane layout: the navigation
		// rail hugs the left edge of the window and the content pane fills the
		// rest, its scrollbar riding the window's right edge instead of a
		// centred, width-capped workspace. Each page keeps its own column
		// centred inside the pane so wide screens read as a settings window
		// rather than a narrow strip in the middle.
		ui.Row().Key("settings-panes").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Align(style.Stretch)).Children(func() {
			a.sourcesColumn()
			a.settingsForm()
		})
	})
}

// phoneSettingsRoot is the phone's settings index: one glass card for the
// connection list and one for the preference pages, with icon tiles and full
// width thumb rows instead of the desktop's compact sheet.
func (a *App) phoneSettingsRoot() ui.Element {
	scroll := ui.ScrollView().Key("phone-settings-root").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
	scroll.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(Space16, Space16, PhoneDockRoom, Space16), style.Gap(Space16)).Children(func() {
			card := func(children func()) {
				a.phoneSettingsCard(0, 0, children)
			}
			section := func(titleKey string, body func()) {
				ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
					if titleKey != "" {
						ui.Text(S(titleKey)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Padding(0, Space8))
					}
					body()
				})
			}
			row := func(key, label, glyph string, detail func() string, onTap func()) {
				row := ui.Row().Key("phone-settings-"+key).Role(ui.RoleButton).Focusable().Label(label).Style(
					style.Width(style.Fill), style.MinHeight(58), style.Padding(Space8, Space12), style.Gap(Space12), style.Align(style.Center),
					style.Hover(style.Background(a.pal.hoverWash())),
					style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.985)),
					ui.Animate(colourTransition()),
				)
				row.Children(func() {
					if glyph != "" {
						tile := ui.Box().Style(style.Width(36), style.Height(36), style.NoShrink(true), style.Radius(RadiusControl), style.Align(style.Center), style.Justify(style.Center), style.Background(a.pal.AccentTint))
						tile.Children(func() {
							ui.Icon(icon(glyph)).Style(style.Width(Space16), style.Height(Space16), style.TextColor(a.pal.AccentText))
						})
					}
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
						ui.Text(label).Style(style.FontSize(FontInput), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
						if detail != nil {
							ui.Text(detail()).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
					ui.Icon(icon("chevron-right")).Style(style.Width(Space12), style.Height(Space12), style.TextColor(a.pal.Text3), style.NoShrink(true))
				})
				row.OnClick(func() {
					a.tapHaptic()
					onTap()
				})
			}
			sep := func() {
				ui.Box().Style(style.Height(1), style.Background(a.pal.Stroke), style.Margin(0, Space12, 0, Space12))
			}
			sourcesDetail := func() string {
				s := a.settings.Get()
				var localSources, remoteSources []core.Source
				for _, src := range s.Sources {
					if sourceSection(s, src) == settingsLocal {
						localSources = append(localSources, src)
					} else {
						remoteSources = append(remoteSources, src)
					}
				}
				return fmt.Sprintf("%s %d · %s %d", S("local.title"), len(groupSources(localSources)), S("remote.title"), len(groupSources(remoteSources)))
			}
			pageCard := func(group settingsPageGroup) {
				// Phones have no local environment, so the desktop-only
				// shortcut help and built-in relay server pages have no
				// place in the index: the desktop sheet keeps those rows,
				// the phone list skips them so the card leads with the
				// visible rows and their dividers count only what is
				// there. A group whose pages are all hidden is skipped
				// whole so it leaves no heading and no empty card.
				pages := make([]settingsPage, 0, len(group.pages))
				for _, page := range group.pages {
					if a.phone() && settingsPageHiddenOnPhone(page) {
						continue
					}
					pages = append(pages, page)
				}
				if len(pages) == 0 {
					return
				}
				section(group.titleKey, func() {
					card(func() {
						for i, page := range pages {
							if i > 0 {
								sep()
							}
							page := page
							row("page-"+itoa(int(page)), page.title(), page.icon(), nil, func() {
								a.settingsRoot = false
								a.showPreferences(page)
							})
						}
					})
				})
			}
			pageCard(settingsPreferenceGroups[0])
			card(func() {
				row("sources", S("settings.sources"), "sessions", sourcesDetail, func() {
					a.settingsRoot = false
					a.settingsSources = true
					a.settingsPage = settingsSourcePage
					if a.phone() {
						// Phones connect to remote sources only; never land on the
						// local-services scan of their own loopback.
						a.settingsSection = settingsRemote
					} else {
						a.discoverLocal()
					}
					a.refresh()
				})
			})
			for _, group := range settingsPreferenceGroups[1:] {
				pageCard(group)
			}
		})
	})
	return scroll
}
func (a *App) settingsPaneHeader() {
	c := ui.Current()
	compact := compactSettings()
	bar := c.TitleBar().Peek()
	// The back arrow says where it goes, and where that is follows the panes:
	// its label is bound, so a revision updates the word without remaking the
	// control under the pointer.
	backLabel := func() string {
		a.rev.Get()
		if compact && (a.settingsPage != settingsSourcePage || a.settingsSources || a.phone() && !a.settingsRoot) {
			return S("settings.returnContent")
		}
		return S("settings.backToChat")
	}
	title := func() string {
		a.rev.Get()
		if a.phone() {
			if a.settingsRoot {
				return S("settings.title")
			}
			if a.form.editing != nil && a.settingsPage == settingsSourcePage {
				if name := view.SourceLabel(*a.form.editing); name != "" {
					return name
				}
			}
			if a.settingsSources || a.settingsPage == settingsSourcePage {
				return S("settings.sources")
			}
			return a.settingsPage.title()
		}
		return S("settings.title")
	}
	version := "v" + roostversion.Current()
	versionTip := fmt.Sprintf(S("about.version"), roostversion.Current())
	if a.phone() {
		// A phone's settings header is one floating capsule of liquid glass over
		// the canvas: the title and version stay in it, and the back arrow is a
		// plain control inside the glass instead of a second pane of it.
		ui.Column().Style(style.Width(style.Fill)).DragWindow().Children(func() {
			ui.Column().Style(
				style.Width(style.Fill),
				style.Padding(max(bar.Bottom, Space12), max(bar.Right, Space12), Space8, max(bar.Left, Space12)),
			).Children(func() {
				ui.Row().Style(
					style.Width(style.Fill),
					style.Height(a.actionSize()), style.Padding(0, Space12, 0, Space4), style.Gap(Space4), style.Align(style.Center),
					style.Radius(RadiusCard),
					style.BorderWidth(1), style.BorderColor(a.pal.glassRim()),
				).Material(a.pal.glassSurface(.62, .58)).Children(func() {
					back := bareIconSquare("chevron-left", S("settings.backToChat"), a.actionSize())
					back.Label(backLabel).Tooltip(backLabel).OnClick(func() {
						a.backSettings(compact)
					})
					ui.Text(title).Style(style.FontSize(18), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					ui.Text(version).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.NoShrink(true)).Tooltip(versionTip)
				})
			})
		})
		return
	}
	ui.Column().Style(style.Width(style.Fill)).DragWindow().Children(func() {
		side := max(bar.Right, Space16)
		left := max(bar.Left, Space16)
		// The title bar spans the window like every other settings window:
		// back on the left edge, version on the right, the rule running the
		// full width under it.
		ui.Row().Style(style.Width(style.Fill), style.Background(a.pal.Bg), style.Padding(max(bar.Bottom, Space8), side, Space8, left), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			size := max(a.actionSize(), settingsControlHeight())
			back := bareIconSquare("chevron-left", S("settings.backToChat"), size)
			back.Label(backLabel).Tooltip(backLabel).OnClick(func() {
				a.backSettings(compact)
			})
			ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text(version).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.NoShrink(true)).Tooltip(versionTip)
		})
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(a.pal.Stroke))
	})
}
func (a *App) compactSettingsNavigation() {
	// The compact layout has every destination in one strip. It scrolls
	// horizontally rather than squeezing labels when the window is narrow, and
	// each destination keeps its own natural width so a translated label never
	// gets cut in half.
	ui.Row().Key("settings-navigation").Style(style.Width(style.Fill), style.Overflow(style.ScrollX), style.Padding(Space8, Space12), style.Gap(Space4), style.Align(style.Center)).Children(func() {
		pageButton := func(page settingsPage) {
			a.settingsNavButton(page.navTitle(), "", func() bool { return a.settingsPage == page }).Style(style.NoShrink(true), style.Padding(0, Space8)).OnClick(func() {
				a.showPreferences(page)
			})
		}
		for _, page := range settingsPreferenceGroups[0].pages {
			pageButton(page)
		}
		a.settingsNavButton(S("settings.sources"), "", func() bool { return a.settingsPage == settingsSourcePage }).Style(style.NoShrink(true), style.Padding(0, Space8)).OnClick(func() {
			if a.settingsPage == settingsSourcePage {
				a.settingsSources = true
			}
			a.settingsPage = settingsSourcePage
			// Both are what the page is made of: showing the sources and
			// hiding the form is a remaking, not a property of an element.
			a.refresh()
		})
		for _, group := range settingsPreferenceGroups[1:] {
			for _, page := range group.pages {
				pageButton(page)
			}
		}
	})
}
func (a *App) settingsNavGroup(label string) {
	a.label(label, a.pal.Text3).Style(style.Padding(Space8, Space4, Space4, Space4))
}

func (a *App) settingsNavButton(label, glyph string, selected func() bool) ui.Element {
	// Read the revision so the bound selected state follows every page,
	// section and compact-layout change without remaking the button.
	isSelected := func() bool {
		a.rev.Get()
		return selected()
	}
	weight := func() style.Weight {
		if isSelected() {
			return style.Bold
		}
		return style.Regular
	}
	ink := func() style.Color {
		if isSelected() {
			return a.pal.AccentText
		}
		return a.pal.Text2
	}
	bg := func() style.Color {
		if isSelected() {
			return a.pal.Selected
		}
		return style.Transparent
	}
	st := []style.Attr{
		style.MinWidth(0), style.Radius(RadiusControl), style.MinHeight(max(a.actionSize(), settingsControlHeight())),
		style.Background(bg),
		style.Hover(style.Background(a.pal.hoverWash())),
		style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.985)),
	}
	if !reduceMotionNow() {
		st = append(st, ui.Animate(colourTransition()))
	}
	if glyph != "" {
		st = append(st, style.Justify(style.Start), style.Padding(0, Space12), style.Gap(Space8))
	}
	b := ui.ButtonBase().Label(label).AccessSelected(isSelected).Style(st...)
	return b.Children(func() {
		if glyph != "" {
			ui.Icon(icon(glyph)).Style(style.Width(15), style.Height(15), style.TextColor(ink))
		}
		lst := []style.Attr{style.FontSize(13), style.TextColor(ink), style.FontWeight(weight), style.MaxLines(1)}
		ui.Text(label).Style(lst...)
	})
}
func hasSource(list []core.Source, id core.SourceID) bool {
	for _, s := range list {
		if s.ID == id {
			return true
		}
	}
	return false
}
func (a *App) sourceSiblings(src core.Source) []core.Source {
	if src.ID == "" {
		return nil
	}
	owner := secretOwner(src)
	var out []core.Source
	for _, cand := range a.settings.Get().Sources {
		if secretOwner(cand) == owner {
			out = append(out, cand)
		}
	}
	return out
}
func (a *App) kindDraft(kind core.SourceKind) *kindFieldDraft {
	if a.form.drafts == nil {
		a.form.drafts = map[core.SourceKind]*kindFieldDraft{}
	}
	if d := a.form.drafts[kind]; d != nil {
		return d
	}
	d := &kindFieldDraft{sshRemoteAddr: ui.NewSignal(""), relayTarget: ui.NewSignal("")}
	a.form.drafts[kind] = d
	return d
}
func (a *App) selectedKinds() []core.SourceKind {
	kinds := slices.Clone(a.form.kinds.Peek())
	if len(kinds) == 0 {
		return []core.SourceKind{core.KindHermes}
	}
	// Tests and older call sites set form.kind or editing.Kind directly.
	if len(kinds) == 1 && a.form.editing != nil {
		kind := kinds[0]
		if idx := a.form.kind.Peek(); idx >= 0 && idx < len(sourceKindNames) && kindOf(idx) != kind {
			kind = kindOf(idx)
		} else if a.form.editing.Kind != "" && a.form.editing.Kind != kind {
			kind = a.form.editing.Kind
		}
		if kind != kinds[0] {
			draft := a.kindDraft(kind)
			if draft != a.form.drafts[kinds[0]] {
				if draft.sshRemoteAddr.Peek() == "" && draft.relayTarget.Peek() == "" {
					draft.sshRemoteAddr.Set(a.form.sshRemoteAddr.Peek())
					draft.relayTarget.Set(a.form.relayTarget.Peek())
				}
			}
			return []core.SourceKind{kind}
		}
	}
	return kinds
}
func (a *App) kindSelected(kind core.SourceKind) bool {
	return slices.Contains(a.form.kinds.Get(), kind)
}
func (a *App) setFormKinds(kinds []core.SourceKind) {
	out := make([]core.SourceKind, 0, len(kinds))
	seen := map[core.SourceKind]bool{}
	for _, kind := range kinds {
		if seen[kind] {
			continue
		}
		seen[kind] = true
		out = append(out, kind)
		a.kindDraft(kind)
	}
	if len(out) == 0 {
		out = []core.SourceKind{core.KindHermes}
		a.kindDraft(core.KindHermes)
	}
	a.form.kinds.Set(out)
	a.form.kind.Set(kindIndex(out[0]))
	if a.form.editing != nil {
		a.form.editing.Kind = out[0]
	}
	draft := a.kindDraft(out[0])
	a.form.sshRemoteAddr = draft.sshRemoteAddr
	a.form.relayTarget = draft.relayTarget
}
func (a *App) toggleRemoteKind(kind core.SourceKind) {
	if a.form.transport.Peek() == 0 && kind != core.KindHermes {
		return
	}
	kinds := slices.Clone(a.selectedKinds())
	if i := slices.Index(kinds, kind); i >= 0 {
		if len(kinds) <= 1 {
			a.form.kindNotice.Set(S("remote.kindAtLeastOne"))
			return
		}
		kinds = slices.Delete(kinds, i, i+1)
	} else {
		kinds = append(kinds, kind)
	}
	a.form.kindNotice.Set("")
	a.setFormKinds(kinds)
}
func (a *App) applyTransportKindRules(tr int) {
	if tr != 0 {
		a.form.kindNotice.Set("")
		return
	}
	kinds := slices.Clone(a.selectedKinds())
	kept := make([]core.SourceKind, 0, len(kinds))
	removed := false
	for _, kind := range kinds {
		if kind == core.KindHermes {
			kept = append(kept, kind)
		} else {
			removed = true
		}
	}
	if len(kept) == 0 {
		kept = []core.SourceKind{core.KindHermes}
		removed = true
	}
	a.setFormKinds(kept)
	if removed {
		a.form.kindNotice.Set(S("remote.directRemovedKinds"))
	} else {
		a.form.kindNotice.Set("")
	}
}
func newConnectionID() core.SourceID {
	return core.SourceID(fmt.Sprintf("c%d", time.Now().UnixNano()))
}
func (a *App) editSource(src core.Source) {
	a.settingsRoot = false
	a.settingsSources = false
	a.settingsPage = settingsSourcePage
	a.cancelFormTest()
	a.confirm = confirmState{}
	a.settingsSection = sourceSection(a.settings.Get(), src)
	if a.settingsSection != settingsLocal {
		a.stopDiscovery()
	}
	siblings := a.sourceSiblings(src)
	primary := src
	if len(siblings) > 0 {
		primary = siblings[0]
	}
	tr := 0
	switch primary.Transport {
	case "ssh":
		tr = 1
	case "relay-http":
		tr = 2
	}
	if a.settingsSection == settingsRemote && primary.Kind != core.KindHermes && tr == 0 {
		tr = 1
	}
	sshPort := ""
	if primary.SSHPort > 0 {
		sshPort = strconv.Itoa(primary.SSHPort)
	}
	a.resetSettingsForm()
	a.form.editing = &primary
	a.form.siblings = siblings
	if len(siblings) > 0 || primary.ID != "" {
		a.form.connectionID = secretOwner(primary)
	} else {
		a.form.connectionID = newConnectionID()
	}
	a.form.name.Set(primary.Name)
	a.form.addr.Set(primary.Addr)
	a.form.transport.Set(tr)
	a.form.sshHost.Set(primary.SSHHost)
	a.form.sshUser.Set(primary.SSHUser)
	a.form.sshPort.Set(sshPort)
	authIndex := sshAuthIndex(primary.SSHAuth)
	if a.phone() && tr == 1 && len(siblings) == 0 && primary.ID == "" && (primary.SSHAuth == "" || primary.SSHAuth == "agent") {
		// A phone has no SSH agent and no ~/.ssh: a brand new SSH source
		// starts on an imported private key rather than a method that can
		// never sign in there.
		authIndex = 1
	}
	a.form.sshAuth.Set(authIndex)
	a.form.sshKeyPath.Set(primary.SSHKeyPath)
	a.form.sshKeyLabel.Set(primary.SSHKeyName)
	if len(siblings) > 0 {
		kinds := make([]core.SourceKind, 0, len(siblings))
		for _, sib := range siblings {
			kinds = append(kinds, sib.Kind)
			draft := a.kindDraft(sib.Kind)
			draft.sshRemoteAddr.Set(sib.SSHRemoteAddr)
			draft.relayTarget.Set(sib.RelayTarget)
		}
		a.setFormKinds(kinds)
	} else {
		draft := a.kindDraft(primary.Kind)
		draft.sshRemoteAddr.Set(primary.SSHRemoteAddr)
		draft.relayTarget.Set(primary.RelayTarget)
		a.setFormKinds([]core.SourceKind{primary.Kind})
	}
	if primary.ID != "" {
		owner := secretOwner(primary)
		a.form.token.Set(a.secret(owner, "token"))
		a.form.hermesToken.Set(a.hermesToken(primary))
		a.form.user.Set(a.secret(owner, "user"))
		a.form.pass.Set(a.secret(owner, "pass"))
		a.form.sshPassword.Set(a.secret(owner, "sshpass"))
		a.form.sshKeyPass.Set(a.secret(owner, "sshkeypass"))
	}
	a.form.hermesAuth.Set(a.hermesAuthIndex(primary, a.form.hermesToken.Get(), a.form.user.Get(), a.form.pass.Get()))
	a.form.base = a.formSnapshot()
	a.refresh()
}

// hermesAuthIndex is the auth method switch shown in the Hermes form.
// An explicit saved mode wins; old sources with a stored account login and no
// Hermes token open on the account form.
func (a *App) hermesAuthIndex(src core.Source, token, user, pass string) int {
	switch src.HermesAuth {
	case "account":
		return 1
	case "token":
		return 0
	}
	if token == "" && (user != "" || pass != "") {
		return 1
	}
	return 0
}
func hermesAuthName(mode int) string {
	if mode == 1 {
		return "account"
	}
	return "token"
}
func newSettingsForm() settingsForm {
	form := settingsForm{name: ui.NewSignal(""), addr: ui.NewSignal(""), kind: ui.NewSignal(0), kinds: ui.NewSignalFunc([]core.SourceKind{core.KindHermes}, slices.Equal), kindNotice: ui.NewSignal(""), transport: ui.NewSignal(0), sshHost: ui.NewSignal(""), sshUser: ui.NewSignal(""), sshPort: ui.NewSignal(""), sshRemoteAddr: ui.NewSignal(""), sshAuth: ui.NewSignal(0), sshKeyPath: ui.NewSignal(""), sshKeyLabel: ui.NewSignal(""), sshKeyPass: ui.NewSignal(""), sshPassword: ui.NewSignal(""), relayTarget: ui.NewSignal(""), token: ui.NewSignal(""), hermesToken: ui.NewSignal(""), hermesAuth: ui.NewSignal(0), user: ui.NewSignal(""), pass: ui.NewSignal("")}
	form.drafts = map[core.SourceKind]*kindFieldDraft{
		core.KindHermes: {sshRemoteAddr: form.sshRemoteAddr, relayTarget: form.relayTarget},
	}
	return form
}

var sourceKindNames = []string{"Hermes", "herdr", "herdr-core", "Codex", "Claude", "pi", "ACP", "DSH"}

func sourceKindLabels(section settingsSection) []string {
	if section == settingsRemote {
		return []string{"Hermes", "herdr", "herdr-core"}
	}
	return sourceKindNames
}
func remoteTransportChoices(kind core.SourceKind) (labels []string, values []int) {
	return []string{S("remote.transportDirect"), "SSH", "Roost Relay"}, []int{0, 1, 2}
}
func kindIndex(k core.SourceKind) int {
	switch k {
	case core.KindHermes:
		return 0
	case core.KindHerdrTUI:
		return 1
	case core.KindHerdrCore:
		return 2
	case core.KindCodex:
		return 3
	case core.KindClaude:
		return 4
	case core.KindPi:
		return 5
	case core.KindACP:
		return 6
	case core.KindDSH:
		return 7
	}
	return 0
}
func kindOf(i int) core.SourceKind {
	switch i {
	case 1:
		return core.KindHerdrTUI
	case 2:
		return core.KindHerdrCore
	case 3:
		return core.KindCodex
	case 4:
		return core.KindClaude
	case 5:
		return core.KindPi
	case 6:
		return core.KindACP
	case 7:
		return core.KindDSH
	}
	return core.KindHermes
}

const (
	fieldWidth           = 560
	settingsContentWidth = 720
	settingsSidebarWidth = 240
	// settingsSavedListWidth is the saved-source column in the wide remote
	// workspace, beside the editor.
	settingsSavedListWidth = 232
)

// remoteSourcesWide reports whether the source page has room for the saved
// list column beside the editor. Narrower desktop windows keep the single
// column and the list in the navigation column.
func remoteSourcesWide() bool {
	if compactSettings() {
		return false
	}

	w, _ := windowSize()
	// Leave the editor column room for a full-width field beside the saved
	// list; below that the saved list stays in the navigation rail.
	return w >= settingsSidebarWidth+settingsSavedListWidth+640
}
func compactSettings() bool {
	c := ui.Current()
	w, _ := windowSize()
	safe := c.SafeArea().Get()
	right, left := safe.Right, safe.Left
	return w-left-right < 720
}
func (a *App) segmentedHeight() float32 {
	if !a.phone() {
		return 0
	}
	return TouchTarget + Space4 + 2
}
func settingsControlHeight() float32 {
	if compactSettings() {
		return TouchTarget
	}
	return 0
}
func (a *App) settingsButton(label string) ui.Element {
	b := a.button(label)
	if h := settingsControlHeight(); h > 0 {
		b = b.Style(style.MinHeight(h))
	}
	return b
}
func (a *App) settingsPrimaryButton(label string) ui.Element {
	b := a.primaryButton(label)
	if h := settingsControlHeight(); h > 0 {
		b = b.Style(style.MinHeight(h))
	}
	return b
}
func (a *App) backSettings(compact bool) {
	if compact && a.phone() {
		// A phone walks back up its own stack: editor or a section's page →
		// sources list → settings root → chat, and a preference page → root →
		// chat.
		switch {
		case a.settingsRoot:
			a.closeSettings()
		case a.settingsPage != settingsSourcePage:
			a.settingsPage = settingsSourcePage
			a.settingsRoot = true
			a.refresh()
		case a.form.editing != nil:
			a.settingsSources = true
			a.resetSettingsForm()
			a.refresh()
		case !a.settingsSources:
			a.settingsSources = true
			a.refresh()
		default:
			a.settingsSources = false
			a.settingsRoot = true
			a.refresh()
		}
		return
	}
	if compact && a.settingsPage != settingsSourcePage {
		a.settingsPage = settingsSourcePage
		a.refresh()
		return
	}
	if compact && a.settingsSources {
		a.settingsSources = false
		a.refresh()
		return
	}
	a.closeSettings()
}

// phoneFieldInput gives a single-line settings field the phone keyboard's
// Done key, which ends editing and dismisses the keyboard, as a native form
// field does.
func (a *App) phoneFieldInput(in *ui.TextInputElement) *ui.TextInputElement {
	if a.phone() {
		in.ReturnKey(ui.ReturnDone)
		in.OnSubmit(func() { ui.Current().ClearFocus() })
	}
	return in
}

func (a *App) settingsForm() {
	compact := compactSettings()
	padding, top := Space32, Space32
	if compact {
		padding, top = Space16, Space12
	}
	ui.Column().Key("settings-workspace").Hidden(func() bool {
		a.rev.Get()
		return compact && a.settingsSources
	}).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		ui.Column().Key("settings-source-page").Hidden(func() bool {
			a.rev.Get()
			return a.settingsPage != settingsSourcePage
		}).Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			if !compact && a.settingsSection == settingsRemote && remoteSourcesWide() {
				a.remoteSourceWorkspace(top, padding)
				return
			}
			ui.ScrollView().Key("settings-content").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				content := func() {
					ui.DynamicOn(func() string {
						a.rev.Get()
						return a.sourceContentKey()
					}, func(_ string) {
						if a.form.editing != nil {
							a.sourceFields()
						} else if a.settingsSection == settingsLocal {
							a.localServices()
						} else {
							a.manualSourcesIntro()
						}
					})
				}
				if a.phone() {
					// A phone's source editor is a plain form on the canvas, not a
					// white sheet around the whole page. Each field already sits on
					// its own surface; the floating glass action bar below is the
					// only thing lifted off the page.
					ui.Column().Style(style.Width(style.Fill), style.Padding(Space8, Space12, Space24, Space12)).Children(content)
					return
				}
				ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentWidth), style.AlignSelf(style.Center), style.Padding(top, padding, Space24, padding), style.Gap(Space16)).Children(content)
			})
			ui.DynamicOn(func() string {
				a.rev.Get()
				if a.form.editing == nil {
					return ""
				}
				return fmt.Sprintf("%d:%s", a.formGen, a.form.editing.ID)
			}, func(key string) {
				if key == "" || a.form.editing == nil {
					return
				}
				if a.phone() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(Space8, Space12, Space8, Space12)).Children(func() {
						a.sourceActions(a.form.editing)
					})
					return
				}
				ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentWidth), style.AlignSelf(style.Center), style.Padding(0, padding, Space12, padding)).Children(func() {
					ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(a.pal.Stroke), style.Margin(0, 0, Space8, 0))
					a.sourceActions(a.form.editing)
				})
			})
		})
		// The page the settings view is on is a binding inside it, not part of
		// what the view is made with: switching a page does not remake the
		// view, so the source form and its editing state stay.
		ui.DynamicOn(func() settingsPage {
			a.rev.Get()
			return a.settingsPage
		}, func(page settingsPage) {
			if page == settingsSourcePage {
				return
			}
			if a.phone() {
				// The header already carries the page title on a phone, and each
				// group of preference rows arrives in its own card: no single
				// sheet wraps the whole page.
				scroll := ui.ScrollView().Key(page).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
				scroll.Children(func() {
					a.phoneSettingsPageBody(func() {
						a.preferenceFields(page)
					})
				})
				pageSwitchFade(scroll)
				return
			}
			scroll := ui.ScrollView().Key(page).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
			scroll.Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentWidth), style.AlignSelf(style.Center), style.Padding(top, padding, Space24, padding), style.Gap(Space24)).Children(func() {
					a.settingsHeading(page.title())
					a.preferenceFields(page)
				})
			})
			pageSwitchFade(scroll)
		})
	})
}

// remoteSourceWorkspace is the wide remote-sources page: a stable saved-source
// column with its Add action always in place, and the editor beside it. The
// form keeps its undo history while the list changes, and the Add button never
// disappears just because a source is open.
func (a *App) remoteSourceWorkspace(top, padding float32) {
	ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Align(style.Stretch)).Children(func() {
		ui.Column().Style(style.Width(settingsSavedListWidth), style.NoShrink(true), style.BorderWidth(0, 1, 0, 0), style.BorderColor(a.pal.Stroke)).Children(func() {
			ui.DynamicOn(func() string {
				a.rev.Get()
				return a.sourcesPanelKey(a.settings.Get(), false)
			}, func(_ string) {
				s := a.settings.Get()
				var sources []core.Source
				for _, src := range s.Sources {
					if sourceSection(s, src) == settingsRemote {
						sources = append(sources, src)
					}
				}
				groups := groupSources(sources)
				ui.Column().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
					ui.Row().Style(style.Padding(Space16, Space16, Space8, Space16), style.Align(style.Center), style.Gap(Space8)).Children(func() {
						a.label(S("settings.savedSources"), a.pal.Text2).Style(style.Grow(1))
						ui.Text(fmt.Sprint(len(groups))).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
					})
					ui.ScrollView().Key("remote-sources-list").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
						ui.Column().Style(style.Gap(Space4), style.Padding(0, Space8, Space12, Space8)).Children(func() {
							if len(groups) == 0 {
								ui.Text(S("remote.noSaved")).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.Padding(Space8, Space8))
							}
							for _, group := range groups {
								a.configuredSourceRow(group, groupEnabled(s, group))
							}
						})
					})
					ui.Column().Style(style.Padding(0, Space12, Space12, Space12)).Children(func() {
						wordedIconButton("plus", S("remote.add"), 13).Style(style.Width(style.Fill), style.MinHeight(max(a.actionSize(), settingsControlHeight()))).OnClick(func() {
							a.addManualSource()
						})
					})
				})
			})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			ui.ScrollView().Key("settings-content").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentWidth), style.AlignSelf(style.Center), style.Padding(top, Space32, Space24, Space32), style.Gap(Space16)).Children(func() {
					ui.DynamicOn(func() string {
						a.rev.Get()
						return a.sourceContentKey()
					}, func(_ string) {
						if a.form.editing != nil {
							a.sourceFields()
						} else {
							a.manualSourcesIntro()
						}
					})
				})
			})
			ui.DynamicOn(func() string {
				a.rev.Get()
				if a.form.editing == nil {
					return ""
				}
				return fmt.Sprintf("%d:%s", a.formGen, a.form.editing.ID)
			}, func(key string) {
				if key == "" || a.form.editing == nil {
					return
				}
				ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentWidth), style.AlignSelf(style.Center), style.Padding(0, Space32, Space12, Space32)).Children(func() {
					ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(a.pal.Stroke), style.Margin(0, 0, Space8, 0))
					a.sourceActions(a.form.editing)
				})
			})
		})
	})
}

// sourceContentKey is what the source page's content is made of: the source
// being edited, or the local/manual page. It does not include unrelated
// revisions, so the form's editors keep their undo history while the rest of
// the window changes.
func (a *App) sourceContentKey() string {
	if a.form.editing == nil {
		if a.settingsSection == settingsLocal {
			return fmt.Sprintf("local:%d:%s", a.formGen, a.localServicesKey())
		}
		return fmt.Sprintf("manual:%d:%d", a.formGen, a.settingsSection)
	}
	return fmt.Sprintf("edit:%d:%s:%d", a.formGen, a.form.editing.ID, a.settingsSection)
}
func (a *App) settingsHeading(title string) {
	ui.Text(title).Role(ui.RoleHeading).Level(1).Style(style.FontSize(27), style.FontWeight(style.Bold), style.TextColor(a.pal.Text))
}
func (a *App) sectionTitle(title string) {
	ui.Column().Style(style.Width(style.Fill), style.MaxWidth(fieldWidth), style.Gap(Space8), style.Padding(Space4, 0, 0, 0)).Children(func() {
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(a.pal.Stroke))
		ui.Text(title).Role(ui.RoleHeading).Level(2).Style(style.FontSize(FontBodySm), style.FontWeight(style.Bold), style.TextColor(a.pal.Text))
	})
}

type sourceDiagKey struct {
	id             core.SourceID
	exists         bool
	enabled        bool
	state          client.State
	errText        string
	retrying       bool
	source         core.Source
	latency        string
	latencyManual  string
	latencyTesting bool
}

func sourceKindBadge(k core.SourceKind) string {
	switch k {
	case core.KindHermes:
		return "Hermes"
	case core.KindHerdrTUI:
		return "herdr"
	case core.KindHerdrCore:
		return "herdr-core"
	}
	return view.KindLabel(k)
}
func sourceTransportLabel(src core.Source) string {
	switch src.Transport {
	case "ssh":
		return "SSH"
	case "relay-http":
		return "Roost Relay"
	}
	return S("remote.transportDirect")
}

func (a *App) remoteKindChoices() {
	ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
		ui.Text(S("settings.kind")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
		kinds := []core.SourceKind{core.KindHermes, core.KindHerdrTUI, core.KindHerdrCore}
		options := make([]multiSelectOption, 0, len(kinds))
		for _, kind := range kinds {
			kind := kind
			options = append(options, multiSelectOption{
				key:      "source-kind-" + string(kind),
				label:    sourceKindBadge(kind),
				selected: func() bool { return a.kindSelected(kind) },
				disabled: func() bool {
					return a.form.transport.Get() == 0 && kind != core.KindHermes
				},
			})
		}
		a.multiSelectControl([]multiSelectRow{{key: "source-kind", options: options}}, func(_, option int) bool {
			a.toggleRemoteKind(kinds[option])
			return true
		})
		ui.DynamicOn(func() bool {
			return a.form.transport.Get() == 0
		}, func(direct bool) {
			if direct {
				ui.Text(S("remote.directHermesOnly")).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.LineHeight(1.4))
			}
		})
		ui.DynamicOn(func() string {
			return a.form.kindNotice.Get()
		}, func(notice string) {
			if notice != "" {
				ui.Text(notice).Style(style.FontSize(11), style.TextColor(a.pal.Blocked), style.LineHeight(1.4))
			}
		})
	})
}
func (a *App) sshSocketFields(field func(label string, v *ui.Signal[string], placeholder, hint string)) {
	ui.DynamicOn(func() string {
		return a.kindsFormSignature()
	}, func(_ string) {
		kinds := a.selectedKinds()
		multi := len(kinds) > 1
		for _, kind := range kinds {
			kind := kind
			draft := a.kindDraft(kind)
			suffix := ""
			if multi {
				suffix = " · " + sourceKindBadge(kind)
			}
			socket := "/run/user/1000/herdr.sock"
			if kind == core.KindHermes {
				socket = "127.0.0.1:9119"
			}
			customLabel := S("remote.sshSocketCustom") + suffix
			socketLabel := S("remote.sshSocket") + suffix
			open := ui.NewSignal(strings.TrimSpace(draft.sshRemoteAddr.Peek()) != "")
			ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
				b := ui.ButtonBase().Style(
					style.Width(style.Fill),
					style.MinHeight(a.actionSize()),
					style.Padding(0, 0),
					style.Gap(Space4),
					style.Justify(style.Start),
					style.Align(style.Center),
					style.Radius(RadiusControl),
					style.Hover(style.Background(a.pal.hoverWash())),
					style.Pressed(style.Background(a.pal.pressWash())),
					ui.Animate(colourTransition()),
				).Label(customLabel).Tooltip(S("remote.sshSocketCustomHint"))
				b.FocusRing(true)
				b.Expanded(open)
				b.OnClick(func() {
					open.Set(!open.Peek())
				})
				b.Children(func() {
					ui.Dynamic(func() {
						name := "chevron-right"
						if open.Peek() {
							name = "chevron-down"
						}
						ui.Icon(icon(name)).Style(style.Width(Space12), style.Height(Space12), style.TextColor(a.pal.Text2))
						ui.Text(customLabel).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
					})
				})
			})
			ui.Dynamic(func() {
				if !open.Get() {
					return
				}
				field(socketLabel, draft.sshRemoteAddr, socket, S("remote.sshSocketHint"))
			})
		}
	})
}
func (a *App) sourceHermesAuthFields(field func(label string, v *ui.Signal[string], placeholder, hint string), compact bool, src *core.Source) {
	a.sectionTitle(S("settings.sectionAuth"))
	ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
		row := lensRow{key: "hermes-auth", selected: a.form.hermesAuth.Peek(), options: []lensOption{
			{key: "token", label: S("settings.hermesAuthToken")},
			{key: "account", label: S("settings.hermesAuthAccount")},
		}}
		a.lensControl([]lensRow{row}, func(_, option int) {
			if option == 0 || option == 1 {
				a.form.hermesAuth.Set(option)
				a.refresh()
			}
		})
	})
	ui.DynamicOn(func() int { return a.form.hermesAuth.Get() }, func(mode int) {
		if mode == 1 {
			field(S("settings.user"), a.form.user, "", "")
			ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
				ui.Text(S("settings.pass")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
				in := a.phoneFieldInput(a.textInput(a.form.pass)).Password(true).Label(S("settings.pass")).Style(style.Grow(1), style.Height(TouchTarget), style.Padding(0, Space12), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()), style.Radius(RadiusCard))
				if compact {
					in = in.Style(style.MinHeight(TouchTarget))
				}
			})
			return
		}
		field(S("settings.hermesToken"), a.form.hermesToken, "", S("settings.hermesTokenHint"))
	})
}
func (a *App) sourceClearCredentialsButton(src *core.Source) {
	owner := secretOwner(*src)
	if a.form.connectionID != "" {
		owner = a.form.connectionID
	}
	if owner == "" {
		return
	}
	ui.Text(S("remote.credentialsHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
	a.settingsButton(S("remote.clearCredentials")).OnClick(func() {
		a.confirm = confirmState{open: true, title: S("remote.clearCredentials"), action: S("remote.confirmClear"), body: view.SourceLabel(*src) + " · " + string(owner) + "\n" + S("remote.clearCredentialsHint"), onYes: a.clearSourceCredentials}
		a.refresh()
	})
}
func (a *App) sourceFields() {
	compact := compactSettings()
	src := a.form.editing
	managed := a.settings.Get().Access[src.ID].Local
	title := S("settings.editSource")
	if src.ID != "" {
		title = view.SourceLabel(*src)
	}
	ui.Column().Style(style.Padding(0, Space4), style.Gap(Space4)).Children(func() {
		if !a.phone() && !compact {
			a.settingsHeading(title)
		}
		ui.Text(func() string {
			return a.settingsSection.title() + " · " + sourceKindBadge(kindOf(a.form.kind.Get()))
		}).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
	})
	ui.DynamicOn(func() sourceDiagKey {
		a.rev.Get()
		k := sourceDiagKey{id: src.ID, enabled: a.settings.Get().Enabled(src.ID)}
		if src.ID == "" {
			return k
		}
		if conn, ok := a.client.Conn(src.ID); ok {
			k.exists = true
			k.state = conn.State
			k.errText = errorText(conn.Err)
			k.source = conn.Source
		}
		k.retrying = a.sourceRetrying[src.ID]
		k.latency = a.latencyValueText(src.ID)
		k.latencyManual = a.latencyManualText(src.ID)
		k.latencyTesting = a.latencyTesting[src.ID] || (a.client != nil && a.client.LatencyMeasuring(src.ID))
		return k
	}, func(k sourceDiagKey) {
		if k.id == "" {
			return
		}
		if !k.exists && k.enabled {
			return
		}
		ui.Column().Style(style.Padding(Space12), style.Radius(RadiusCard), style.Background(a.pal.Bg)).Children(func() {
			a.sourceDiagnostics(k.id)
		})
	})
	field := func(label string, v *ui.Signal[string], placeholder, hint string) {
		ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
			ui.Text(label).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			in := a.phoneFieldInput(a.textInput(v))
			in.Placeholder(placeholder)
			in.Element = in.Element.Style(style.Grow(1), style.Height(TouchTarget), style.Padding(0, Space12), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()), style.Radius(RadiusCard))
			if compact {
				in.Element = in.Element.Style(style.MinHeight(TouchTarget))
			}
			if label == S("settings.relayToken") || label == S("settings.hermesToken") {
				in.Password(true)
			}
			in.Label(label)
			if hint != "" {
				ui.Text(hint).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
		})
	}
	if !managed && a.settingsSection == settingsRemote {
		a.sectionTitle(S("settings.sectionConnection"))
		a.remoteTransportRow()
		field(S("settings.name"), a.form.name, "Laptop", "")
		a.remoteKindChoices()
		ui.DynamicOn(func() int {
			return a.form.transport.Get()
		}, func(tr int) {
			switch tr {
			case 1:
				a.sshFields(field, compact)
				a.sshAuthFields(compact)
				a.sshSocketFields(field)
			case 2:
				field(S("remote.relayAddr"), a.form.addr, "https://relay.example.com:9443", "")
				field(S("settings.relayToken"), a.form.token, "", S("settings.relayTokenHint"))
			default:
				field(S("settings.addr"), a.form.addr, S("settings.addrHint"), S("remote.addressHint"))
			}
		})
		ui.DynamicOn(func() string {
			return fmt.Sprintf("%d/%v", a.form.transport.Get(), a.form.kinds.Get())
		}, func(_ string) {
			hasHermes := slices.Contains(a.form.kinds.Peek(), core.KindHermes)
			tr := a.form.transport.Peek()
			if hasHermes {
				a.sourceHermesAuthFields(field, compact, src)
			}
			if src.ID != "" && (hasHermes || tr == 2) {
				a.sourceClearCredentialsButton(src)
			}
		})
		if src.ID != "" {
			a.settingsButton(S("settings.delete")).OnClick(func() {
				id := src.ID
				owner := secretOwner(*src)
				if a.form.connectionID != "" {
					owner = a.form.connectionID
				}
				a.confirm = confirmState{open: true, title: S("settings.delete"), body: view.SourceLabel(*src) + " · " + string(owner) + "\n" + S("remote.removeHint"), onYes: func() {
					a.removeSource(id)
				}}
				a.refresh()
			})
		}
		ui.Show(func() bool {
			a.rev.Get()
			return a.confirm.open
		}, func() {
			a.confirmDialog()
		})
		return
	}
	a.sectionTitle(S("settings.sectionConnection"))
	field(S("settings.name"), a.form.name, "Laptop", "")
	if !managed {
		labels := sourceKindLabels(a.settingsSection)
		cur := kindIndex(kindOf(a.form.kind.Peek()))
		pick := func(full int) {
			if full < 0 || full >= len(sourceKindNames) {
				return
			}
			a.form.kind.Set(full)
			src.Kind = kindOf(full)
			if a.settingsSection == settingsRemote && src.Kind != core.KindHermes && a.form.transport.Peek() == 0 {
				a.form.transport.Set(1)
			}
		}
		ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
			ui.Text(S("settings.kind")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			if len(labels) <= 4 {
				selected := 0
				if cur >= 0 && cur < len(sourceKindNames) {
					if i := slices.Index(labels, sourceKindNames[cur]); i >= 0 {
						selected = i
					}
				}
				row := lensRow{key: "source-kind-" + itoa(int(a.settingsSection)), selected: selected}
				for i, name := range labels {
					row.options = append(row.options, lensOption{key: itoa(i), label: name})
				}
				a.lensControl([]lensRow{row}, func(_, option int) {
					if option >= 0 && option < len(labels) {
						pick(slices.Index(sourceKindNames, labels[option]))
					}
				})
				return
			}
			kindSig := ui.NewSignal("Hermes")
			if cur >= 0 && cur < len(sourceKindNames) {
				kindSig = ui.NewSignal(sourceKindNames[cur])
			}
			a.sourceKindSelect(kindSig, labels, func(i int) {
				if i < 0 || i >= len(labels) {
					return
				}
				pick(slices.Index(sourceKindNames, labels[i]))
			})
		})
	}
	ui.DynamicOn(func() core.SourceKind {
		return kindOf(a.form.kind.Get())
	}, func(kind core.SourceKind) {
		switch {
		case kind == core.KindACP:
			field(S("settings.acpSocket"), a.form.addr, "/path/to/agent.sock", S("settings.acpSocketHint"))
		case kind.ReadOnly():
			field(S("settings.historyFolder"), a.form.addr, "", S("settings.historyFolderHint"))
		case kind == core.KindHermes:
			if !managed {
				if a.settingsSection == settingsRemote {
					a.remoteTransportRow()
				}
				ui.DynamicOn(func() int {
					return a.form.transport.Get()
				}, func(tr int) {
					switch tr {
					case 1:
						a.sshFields(field, compact)
						a.sshAuthFields(compact)
						a.sshSocketFields(field)
					case 2:
						field(S("remote.relayAddr"), a.form.addr, "https://relay.example.com:9443", "")
						field(S("settings.relayToken"), a.form.token, "", S("settings.relayTokenHint"))
					default:
						hint := ""
						if a.settingsSection == settingsRemote {
							hint = S("remote.addressHint")
						}
						field(S("settings.addr"), a.form.addr, S("settings.addrHint"), hint)
					}
				})
			} else {
				ui.Text(src.Addr).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
			a.sourceHermesAuthFields(field, compact, src)
			if src.ID != "" {
				a.sourceClearCredentialsButton(src)
			}
		case !managed:
			if a.settingsSection == settingsRemote {
				a.remoteTransportRow()
				ui.DynamicOn(func() int {
					return a.form.transport.Get()
				}, func(tr int) {
					switch tr {
					case 1:
						a.sshFields(field, compact)
						a.sshAuthFields(compact)
						a.sshSocketFields(field)
					case 2:
						field(S("remote.relayAddr"), a.form.addr, "https://relay.example.com:9443", "")
						field(S("settings.relayToken"), a.form.token, "", S("settings.relayTokenHint"))
					default:
						field(S("settings.addr"), a.form.addr, "/run/user/1000/herdr.sock", S("remote.transportUnsupported"))
					}
				})
			} else {
				field(S("settings.addr"), a.form.addr, "/run/user/1000/herdr.sock", "")
			}
		}
	})
	if src.ID != "" {
		a.settingsButton(S("settings.delete")).OnClick(func() {
			id := src.ID
			a.confirm = confirmState{open: true, title: S("settings.delete"), body: view.SourceLabel(*src) + " · " + string(src.ID) + "\n" + S("remote.removeHint"), onYes: func() {
				a.removeSource(id)
			}}
			a.refresh()
		})
	}
	ui.Show(func() bool {
		a.rev.Get()
		return a.confirm.open
	}, func() {
		a.confirmDialog()
	})
}

// sshFields are the connection half of an SSH tunnel: where to connect.
func (a *App) sshFields(field func(label string, v *ui.Signal[string], placeholder, hint string), compact bool) {
	ui.Column().Style(style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
		ui.Text(S("remote.sshIntro")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
	})
	field(S("remote.sshHost"), a.form.sshHost, "dev.example.com", S("remote.sshHostHint"))
	field(S("remote.sshUser"), a.form.sshUser, S("remote.sshUserPlaceholder"), S("remote.sshUserHint"))
	field(S("remote.sshPort"), a.form.sshPort, "22", S("remote.sshPortHint"))
}

// sshAuthFields is how the SSH client proves who it is. A remote machine
// reached over SSH has its own login: without a method and its credential a
// herdr or Hermes source over SSH cannot connect at all. The method and the key
// path are saved with the source; the password and key passphrase go to the
// system keychain like every other credential.
func (a *App) sshAuthFields(compact bool) {
	ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
		ui.Text(S("remote.sshAuth")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
		row := lensRow{key: "ssh-auth", selected: a.form.sshAuth.Peek()}
		for i, name := range []string{S("remote.sshAuthAgent"), S("remote.sshAuthKey"), S("remote.sshAuthPassword")} {
			row.options = append(row.options, lensOption{key: itoa(i), label: name})
		}
		a.lensControl([]lensRow{row}, func(_, option int) {
			if option >= 0 && option < len(sshAuthMethods) {
				a.form.sshAuth.Set(option)
			}
		})
		ui.Text(S("remote.sshAuthHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
	})
	ui.DynamicOn(func() int { return a.form.sshAuth.Get() }, func(method int) {
		switch sshAuthMethod(method) {
		case "agent":
			if a.phone() {
				ui.Text(S("remote.sshAgentPhoneHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
		case "key":
			if a.phone() {
				// Phones have no filesystem path to keep: the picked key is
				// imported into the encrypted vault and settings hold only its
				// name.
				ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
					ui.Text(S("remote.sshKeyStored")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
					ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
						a.settingsButton(S("remote.sshKeyImport")).Style(style.MinHeight(TouchTarget)).OnClick(func() {
							a.pickSSHKeyPath()
						})
						ui.Dynamic(func() {
							if name := a.form.sshKeyLabel.Get(); name != "" {
								ui.Textf(S("remote.sshKeyImported"), name).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							}
						})
					})
					ui.Text(S("remote.sshKeyStoredHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
				})
			} else {
				ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
					ui.Text(S("remote.sshKeyPath")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
					ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
						in := a.phoneFieldInput(a.textInput(a.form.sshKeyPath))
						in.Placeholder("~/.ssh/id_ed25519")
						in.Label(S("remote.sshKeyPath"))
						in.Element = in.Element.Style(style.Grow(1), style.MinWidth(0), style.Height(TouchTarget), style.Padding(0, Space12), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()), style.Radius(RadiusCard))
						if compact {
							in.Element = in.Element.Style(style.MinHeight(TouchTarget))
						}
						a.settingsButton(S("remote.sshKeyBrowse")).Style(style.NoShrink(true), style.MinHeight(TouchTarget)).OnClick(func() {
							a.pickSSHKeyPath()
						})
					})
					ui.Text(S("remote.sshKeyPathHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
				})
			}
			ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
				ui.Text(S("remote.sshKeyPass")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
				in := a.phoneFieldInput(a.textInput(a.form.sshKeyPass)).Password(true)
				in.Element = in.Element.Style(style.Grow(1), style.Height(TouchTarget), style.Padding(0, Space12), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()), style.Radius(RadiusCard))
				if compact {
					in.Element = in.Element.Style(style.MinHeight(TouchTarget))
				}
				in.Label(S("remote.sshKeyPass"))
				ui.Text(S("remote.sshKeyPassHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			})
		case "password":
			ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
				ui.Text(S("remote.sshPassword")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
				in := a.phoneFieldInput(a.textInput(a.form.sshPassword)).Password(true)
				in.Element = in.Element.Style(style.Grow(1), style.Height(TouchTarget), style.Padding(0, Space12), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()), style.Radius(RadiusCard))
				if compact {
					in.Element = in.Element.Style(style.MinHeight(TouchTarget))
				}
				in.Label(S("remote.sshPassword"))
				ui.Text(S("remote.sshPasswordHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			})
		}
	})
}

func (a *App) remoteTransportRow() {
	labels, values := remoteTransportChoices(core.KindHermes)
	ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
		ui.Text(S("remote.transport")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
		cur := a.form.transport.Peek()
		idx := 0
		for i, v := range values {
			if v == cur {
				idx = i
			}
		}
		row := lensRow{key: "remote-transport", selected: idx}
		for i, label := range labels {
			row.options = append(row.options, lensOption{key: itoa(i), label: label})
		}
		a.lensControl([]lensRow{row}, func(_, option int) {
			if option >= 0 && option < len(values) {
				a.form.transport.Set(values[option])
				a.applyTransportKindRules(values[option])
			}
		})
	})
}

func (a *App) sourceActions(src *core.Source) {
	testing := func() bool {
		a.rev.Get()
		return a.form.testing
	}
	if a.phone() {
		// Two equal full-width keys in one liquid-glass pill at the foot of a
		// phone's source editor. The glass is the one lifted surface on the
		// page, so the form itself can stay flat on the canvas.
		bar := ui.Column().Style(
			style.Width(style.Fill), style.Padding(Space4), style.Radius(RadiusPill),
		).Material(a.pal.glassSurface(.46, .40))
		bar.Children(func() {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
				a.settingsButton(S("settings.test")).Style(style.Radius(RadiusPill), style.Grow(1), style.Basis(0), style.MinWidth(0)).Disabled(testing).OnClick(func() {
					a.testSource()
				})
				a.settingsPrimaryButton(S("settings.save")).Style(style.Radius(RadiusPill), style.Grow(1), style.Basis(0), style.MinWidth(0)).Disabled(func() bool {
					return strings.TrimSpace(a.form.name.Get()) == ""
				}).OnClick(a.saveSource)
			})
		})
	} else {
		ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
			a.settingsButton(S("settings.test")).Style(style.Radius(RadiusPill)).Disabled(testing).OnClick(func() {
				a.testSource()
			})
			ui.Show(testing, func() {
				ui.Spinner()
			})
			ui.Spacer()
			a.settingsPrimaryButton(S("settings.save")).Style(style.Radius(RadiusPill)).Disabled(func() bool {
				return strings.TrimSpace(a.form.name.Get()) == ""
			}).OnClick(a.saveSource)
		})
	}
	ui.Show(func() bool {
		a.rev.Get()
		return a.form.testMsg != ""
	}, func() {
		ui.DynamicOn(func() struct {
			msg string
			err bool
		} {
			a.rev.Get()
			return struct {
				msg string
				err bool
			}{a.form.testMsg, a.form.testErr}
		}, func(msg struct {
			msg string
			err bool
		}) {
			col := a.pal.Done
			if msg.err {
				col = a.pal.Blocked
			}
			ui.Text(msg.msg).Style(style.FontSize(12), style.TextColor(col), style.Padding(Space8, Space4, 0, Space4))
		})
	})
	ui.Show(func() bool {
		a.rev.Get()
		return a.form.err != nil
	}, func() {
		ui.Text(func() string {
			a.rev.Get()
			if a.form.err != nil {
				return a.form.err.Error()
			}
			return ""
		}).Style(style.FontSize(12), style.TextColor(a.pal.Blocked), style.Padding(Space8, Space4, 0, Space4))
	})
}
func (a *App) sourceKindSelect(value *ui.Signal[string], kinds []string, onPick func(int)) {
	sel := ui.SelectBase(value)
	height := max(a.actionSize(), settingsControlHeight())
	sel.Trigger.Label(S("settings.kind")).Style(style.MinHeight(height), style.Width(style.Fill), style.Padding(0, Space12), style.Gap(Space8), style.Radius(RadiusControl), style.Pressed(style.Scale(.94)), ui.Animate(colourTransition())).Material(a.pal.controlGlass()).Children(func() {
		ui.Text(func() string { return value.Get() }).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text), style.Grow(1), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
		ui.Icon(icon("chevron-down")).Style(style.Width(Space12), style.Height(Space12), style.TextColor(a.pal.Text2))
	})
	sel.Popup(func(panel ui.Element) {
		a.popoverSurface(panel.Style(style.MinWidth(200), style.Padding(Space4), style.Radius(RadiusCard), style.Overflow(style.Clip)))
		_, h := windowSize()
		ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(min(360, h/2))).Children(func() {
			for _, kind := range kinds {
				item := sel.Item(kind).Label(kind).Style(style.Width(style.Fill), style.MinHeight(height), style.Padding(0, Space12), style.Radius(RadiusControl))
				a.popoverItem(item, false, kind == value.Peek())
				item.Children(func() {
					ui.Text(kind).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text))
				})
			}
		})
	})
	ui.Watch(func() string {
		return value.Get()
	}, func(v, _ string) {
		if i := slices.Index(kinds, v); i >= 0 {
			onPick(i)
		}
	})
}
func (a *App) confirmDialog() {
	ui.Column().Style(style.Padding(Space12, Space16), style.Radius(RadiusCard), style.Gap(Space12), style.BorderWidth(1), style.BorderColor(a.pal.Stroke)).Material(a.pal.controlGlass()).Children(func() {
		ui.Text(a.confirm.title).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(a.pal.Text))
		ui.Text(a.confirm.body).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
		action := a.confirm.action
		if action == "" {
			action = S("settings.delete")
		}
		confirmYes := func() {
			fn := a.confirm.onYes
			a.confirm = confirmState{}
			if fn != nil {
				fn()
			}
			a.refresh()
		}
		if a.phone() {
			// A phone sheet stacks its actions as full-width thumb rows.
			ui.Column().Style(style.Gap(Space8), style.Width(style.Fill)).Children(func() {
				a.settingsButton(S("settings.cancel")).Style(style.Width(style.Fill), style.Justify(style.Center)).OnClick(func() {
					a.confirm = confirmState{}
					a.refresh()
				})
				a.settingsPrimaryButton(action).Style(style.Width(style.Fill), style.Justify(style.Center)).OnClick(confirmYes)
			})
		} else {
			ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
				a.settingsButton(S("settings.cancel")).OnClick(func() {
					a.confirm = confirmState{}
					a.refresh()
				})
				a.settingsPrimaryButton(action).OnClick(confirmYes)
			})
		}
	})
}

// formConnectionSources builds one source per selected type for the remote
// connection in the form. Existing per-kind IDs stay untouched; a new
// connection names its first type with the base connection ID and appends
// "-kind" for the rest.
func (a *App) formConnectionSources() ([]core.Source, bool) {
	if a.form.editing == nil {
		return nil, false
	}
	kinds := a.selectedKinds()
	var existing []core.Source
	if a.form.editing.ID != "" {
		existing = a.sourceSiblings(*a.form.editing)
	}
	if len(existing) == 0 && len(a.form.siblings) > 0 {
		existing = append([]core.Source(nil), a.form.siblings...)
	}
	existingByKind := map[core.SourceKind]core.Source{}
	for _, ex := range existing {
		existingByKind[ex.Kind] = ex
	}
	baseID := a.form.connectionID
	if baseID == "" {
		if a.form.editing.ID != "" {
			baseID = secretOwner(*a.form.editing)
		} else {
			baseID = newConnectionID()
		}
		a.form.connectionID = baseID
	}
	newConn := len(existing) == 0
	sshHost, sshUser, sshPort := normalizeSSHTarget(a.form.sshHost.Get(), a.form.sshUser.Get(), a.form.sshPort.Get())
	base := core.Source{
		Name:    strings.TrimSpace(a.form.name.Get()),
		SSHHost: sshHost, SSHUser: sshUser,
		SSHAuth: sshAuthMethod(a.form.sshAuth.Get()), SSHKeyPath: strings.TrimSpace(a.form.sshKeyPath.Get()),
	}
	if sshPort != "" {
		if p, err := strconv.Atoi(sshPort); err == nil && p > 0 && p <= 65535 {
			base.SSHPort = p
		} else {
			// Keep an invalid entry negative so validateRemoteSource can name
			// it instead of silently dialing port 22.
			base.SSHPort = -1
		}
	}
	switch a.form.transport.Get() {
	case 1:
		base.Transport = "ssh"
	case 2:
		base.Transport = "relay-http"
	}
	base.Remote, base.ViaHub = a.form.editing.Remote, a.form.editing.ViaHub
	base.SSHKeyStored, base.SSHKeyName = a.form.editing.SSHKeyStored, a.form.editing.SSHKeyName
	if base.SSHAuth != "key" {
		base.SSHKeyStored, base.SSHKeyName = false, ""
	} else if a.phone() {
		switch {
		case len(a.form.sshKeyData) > 0:
			base.SSHKeyStored = true
			base.SSHKeyName = a.form.sshKeyLabel.Get()
			base.SSHKeyPath = ""
		case a.form.editing.SSHKeyStored:
			base.SSHKeyStored = true
			base.SSHKeyName = a.form.sshKeyLabel.Get()
			base.SSHKeyPath = ""
		}
	}
	addr := strings.TrimSpace(a.form.addr.Get())
	out := make([]core.Source, 0, len(kinds))
	for i, kind := range kinds {
		src := base
		src.Kind = kind
		src.ConnectionID = string(baseID)
		if ex, ok := existingByKind[kind]; ok {
			src.ID = ex.ID
		} else if newConn && i == 0 {
			src.ID = baseID
		} else {
			src.ID = core.SourceID(string(baseID) + "-" + string(kind))
		}
		if kind == core.KindHermes {
			src.HermesAuth = hermesAuthName(a.form.hermesAuth.Get())
		}
		draft := a.kindDraft(kind)
		switch src.Transport {
		case "relay-http":
			src.Addr = addr
			if ex, ok := existingByKind[kind]; ok {
				src.RelayTarget = ex.RelayTarget
			}
		case "ssh":
			src.SSHRemoteAddr = strings.TrimSpace(draft.sshRemoteAddr.Get())
			if ex, ok := existingByKind[kind]; ok {
				src.Addr = ex.Addr
			}
		default:
			src.Addr = addr
		}
		out = append(out, src)
	}
	return out, newConn
}

// formSource is the source described by the current form, before saving or
// probing it. A grouped connection returns its first type.
func (a *App) formSource() core.Source {
	if a.settingsSection == settingsRemote && a.form.editing != nil && !a.settings.Get().Access[a.form.editing.ID].Local {
		if sources, _ := a.formConnectionSources(); len(sources) > 0 {
			return sources[0]
		}
	}
	return a.formSourceSingle()
}
func (a *App) formSourceSingle() core.Source {
	sshHost, sshUser, sshPort := normalizeSSHTarget(a.form.sshHost.Get(), a.form.sshUser.Get(), a.form.sshPort.Get())
	src := core.Source{
		Kind: kindOf(a.form.kind.Get()), Name: strings.TrimSpace(a.form.name.Get()), Addr: strings.TrimSpace(a.form.addr.Get()),
		SSHHost: sshHost, SSHUser: sshUser,
		SSHRemoteAddr: strings.TrimSpace(a.form.sshRemoteAddr.Get()),
		SSHAuth:       sshAuthMethod(a.form.sshAuth.Get()), SSHKeyPath: strings.TrimSpace(a.form.sshKeyPath.Get()),
	}
	if sshPort != "" {
		if p, err := strconv.Atoi(sshPort); err == nil && p > 0 && p <= 65535 {
			src.SSHPort = p
		} else {
			// Keep an invalid entry negative so validateRemoteSource can name
			// it instead of silently dialing port 22.
			src.SSHPort = -1
		}
	}
	switch a.form.transport.Get() {
	case 1:
		src.Transport = "ssh"
	case 2:
		src.Transport = "relay-http"
	}
	if a.form.editing != nil {
		src.ID = a.form.editing.ID
		src.ConnectionID = a.form.editing.ConnectionID
		src.Remote, src.ViaHub = a.form.editing.Remote, a.form.editing.ViaHub
		src.SSHKeyStored, src.SSHKeyName = a.form.editing.SSHKeyStored, a.form.editing.SSHKeyName
	}
	if src.SSHAuth != "key" {
		src.SSHKeyStored, src.SSHKeyName = false, ""
	} else if a.phone() {
		switch {
		case len(a.form.sshKeyData) > 0:
			src.SSHKeyStored = true
			src.SSHKeyName = a.form.sshKeyLabel.Get()
			src.SSHKeyPath = ""
		case a.form.editing != nil && a.form.editing.SSHKeyStored:
			src.SSHKeyStored = true
			src.SSHKeyName = a.form.sshKeyLabel.Get()
			src.SSHKeyPath = ""
		}
	}
	return src
}
func (a *App) testSource() {
	if a.form.editing == nil || a.form.testing {
		return
	}
	a.normalizeSSHFormSignals()
	a.form.testSeq++
	seq := a.form.testSeq
	a.form.testing = true
	a.form.testMsg = ""
	editing := a.form.editing
	startForm := a.formSnapshot()
	src := a.formSource()
	if a.settingsSection == settingsRemote {
		if err := a.validateRemoteForm(src); err != nil {
			a.form.testing = false
			a.form.testMsg = err.Error()
			a.form.testErr = true
			a.refresh()
			return
		}
	}
	token, user, pass := a.form.token.Get(), a.form.user.Get(), a.form.pass.Get()
	if src.Kind == core.KindHermes {
		// Hermes authenticates with its own credential, never with the Roost
		// relay token the connection form keeps in the token field.
		if src.HermesAuth == "account" {
			token, user, pass = "", a.form.user.Get(), a.form.pass.Get()
		} else {
			token, user, pass = a.form.hermesToken.Get(), "", ""
		}
	}
	sshSecrets := a.formSSHSecrets()
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	a.form.testCancel = cancel
	a.refresh()
	go func() {
		defer cancel()
		ad, err := a.buildWith(src, token, user, pass, sshSecrets)
		var sessions []core.Session
		var caps core.Cap
		if err == nil {
			defer ad.Close()
			sessions, err = ad.List(ctx)
			caps = ad.Caps()
		}
		a.update(func() {
			if a.form.editing != editing || a.form.testSeq != seq {
				return
			}
			a.form.testing = false
			a.form.testCancel = nil
			if a.formSnapshot() != startForm || !sameSSHSecrets(a.formSSHSecrets(), sshSecrets) {
				a.form.testMsg, a.form.testErr = S("source.testChanged"), true
				return
			}
			a.form.testErr = err != nil
			if err != nil {
				msg := sourceErrorText(err)
				if a.phone() && sourceLoopback(src) {
					msg += "\n" + S("source.phoneLoopbackHint")
				}
				a.form.testMsg = msg
				return
			}
			a.form.testMsg = fmt.Sprintf("%s · %s (%d)", S("source.testPassed"), view.CapSummary(caps), len(sessions))
		})
	}()
}

// validateSSHFormCredentials is the form-level check for shared SSH login
// details: the method's typed credential, or the stored key in the vault.
func (a *App) validateSSHFormCredentials(src core.Source, owner core.SourceID, newConn bool) error {
	if src.Transport == "ssh" && src.SSHAuth == "password" && newConn && a.form.sshPassword.Peek() == "" {
		return fmt.Errorf("%s", S("remote.sshPasswordMissing"))
	}
	if src.Transport == "ssh" && src.SSHAuth == "key" {
		switch {
		case len(a.form.sshKeyData) > 0:
			// A freshly picked key waits in the form for Save to import it.
		case src.SSHKeyStored:
			// A saved source already carries its key in the vault; a new one
			// must have picked one first.
			if newConn || len(a.form.sshKeyLabel.Get()) == 0 && src.SSHKeyName == "" {
				return fmt.Errorf("%s", S("remote.sshKeyMissing"))
			}
			if _, err := a.keyVault().load(owner); err != nil {
				return fmt.Errorf("%s", S("remote.sshKeyNotFound"))
			}
		default:
			path, err := expandSSHKeyPath(src.SSHKeyPath)
			if err != nil {
				return fmt.Errorf("%s", S("remote.sshKeyNotFound"))
			}
			info, err := os.Stat(path)
			if err != nil {
				return fmt.Errorf("%s", S("remote.sshKeyNotFound"))
			}
			if info.IsDir() {
				return fmt.Errorf("%s", S("remote.sshKeyNotFile"))
			}
		}
	}
	return nil
}

// validateRemoteForm is the form-level check for a remote source: the source
// itself (host, port, auth method, key path) plus credentials that are only in
// the form and not yet in the keychain.
func (a *App) validateRemoteForm(src core.Source) error {
	if err := validateRemoteSource(src); err != nil {
		return err
	}
	return a.validateSSHFormCredentials(src, secretOwner(src), src.ID == "")
}

// formSSHSecrets are the SSH credentials as they stand in the form: a probe
// must use what is typed, not what was last saved.
func sameSSHSecrets(a, b sshSecrets) bool {
	return a.password == b.password && a.keyPassphrase == b.keyPassphrase && bytes.Equal(a.keyData, b.keyData)
}

func (a *App) formSSHSecrets() sshSecrets {
	s := sshSecrets{password: a.form.sshPassword.Get(), keyPassphrase: a.form.sshKeyPass.Get()}
	if len(a.form.sshKeyData) > 0 {
		s.keyData = a.form.sshKeyData
	} else if a.form.editing != nil && a.form.editing.SSHKeyStored && a.form.editing.ID != "" {
		if data, err := a.keyVault().load(secretOwner(*a.form.editing)); err == nil {
			s.keyData = data
		}
	}
	return s
}

func (a *App) buildWith(src core.Source, token, user, pass string, sshSecrets sshSecrets) (adapter.Adapter, error) {
	switch src.Kind {
	case core.KindHermes:
		token, user, pass = hermesAuthValues(src, token, user, pass)
		cfg := hermes.Config{BaseURL: src.Addr, SourceID: src.ID, Token: token, User: user, Pass: pass}
		if src.Transport == "relay-http" && src.Addr != "" {
			cfg.BaseURL = a.relayBaseURL(src)
			cfg.RelayBase = strings.TrimRight(strings.TrimSpace(src.Addr), "/")
		} else if src.Transport == "ssh" && src.SSHHost != "" {
			remoteAddr, remoteKind, _, _ := sshTunnelTargets(src)
			sshCfg := sshConfigWith(src, remoteAddr, remoteKind, sshSecrets)
			cfg.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
				return relay.DialSSHStdio(ctx, sshCfg)
			}
			cfg.FetchFile = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchSSHFile(ctx, sshCfg, path, offset, prefixHash, dst)
			}
			if cfg.BaseURL == "" {
				cfg.BaseURL = "http://127.0.0.1:9119"
			}
		} else if cfg.BaseURL == "" {
			cfg.BaseURL = "http://127.0.0.1:9119"
		}
		return hermes.New(cfg), nil
	case core.KindHerdrTUI:
		cfg := herdrtui.Config{Socket: src.Addr, SourceID: src.ID, Local: src.Transport == ""}
		if src.Transport == "ssh" && src.SSHHost != "" {
			remoteAddr, remoteKind, terminalAddr, terminalKind := sshTunnelTargets(src)
			sshCfg := sshConfigWith(src, remoteAddr, remoteKind, sshSecrets)
			cfg.Dial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialSSHStdio(ctx, sshCfg)
			}
			cfg.FetchFile = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchSSHFile(ctx, sshCfg, path, offset, prefixHash, dst)
			}
			cfg.FetchFileMeta = func(ctx context.Context, path string, offset int64, prefixHash string, knownMod int64, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchSSHFileKnown(ctx, sshCfg, path, offset, prefixHash, knownMod, dst)
			}
			cfg.FetchFileTail = func(ctx context.Context, path string, maxBytes int64, dst io.Writer) (int64, int64, error) {
				return relay.FetchSSHFileTail(ctx, sshCfg, path, maxBytes, dst)
			}
			cfg.Branch = func(ctx context.Context, dir string) (string, bool, error) {
				return relay.FetchSSHBranch(ctx, sshCfg, dir)
			}
			cfg.Upload = func(ctx context.Context, name string, data []byte) (string, error) {
				return relay.UploadSSHFile(ctx, sshCfg, name, data)
			}
			if terminalAddr != "" || terminalKind != "" {
				terminalSSH := sshConfigWith(src, terminalAddr, terminalKind, sshSecrets)
				cfg.TerminalDial = func(ctx context.Context) (net.Conn, error) {
					return relay.DialSSHStdio(ctx, terminalSSH)
				}
			}
		} else if src.Transport == "relay-http" && src.Addr != "" {
			targetID := a.relayTargetFor(src, "herdr-tui")
			cfg.Dial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialRPCStream(ctx, src.Addr, token, targetID, "")
			}
			cfg.TerminalDial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialBinaryStream(ctx, src.Addr, token, targetID, "")
			}
			cfg.FetchFile = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchRelayFile(ctx, src.Addr, token, targetID, path, offset, prefixHash, dst)
			}
			cfg.FetchFileMeta = func(ctx context.Context, path string, offset int64, prefixHash string, knownMod int64, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchRelayFileKnown(ctx, src.Addr, token, targetID, path, offset, prefixHash, knownMod, dst)
			}
			cfg.FetchFileTail = func(ctx context.Context, path string, maxBytes int64, dst io.Writer) (int64, int64, error) {
				return relay.FetchRelayFileTail(ctx, src.Addr, token, targetID, path, maxBytes, dst)
			}
			cfg.Upload = func(ctx context.Context, name string, data []byte) (string, error) {
				return relay.UploadRelayFile(ctx, src.Addr, token, targetID, name, data)
			}
		}
		return herdrtui.New(cfg), nil
	case core.KindHerdrCore:
		cfg := herdrcore.Config{Socket: src.Addr, SourceID: src.ID}
		if src.Transport == "ssh" && src.SSHHost != "" {
			remoteAddr, remoteKind, _, _ := sshTunnelTargets(src)
			sshCfg := sshConfigWith(src, remoteAddr, remoteKind, sshSecrets)
			cfg.Dial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialSSHStdio(ctx, sshCfg)
			}
			cfg.FetchFile = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchSSHFile(ctx, sshCfg, path, offset, prefixHash, dst)
			}
			cfg.Upload = func(ctx context.Context, name string, data []byte) (string, error) {
				return relay.UploadSSHFile(ctx, sshCfg, name, data)
			}
		} else if src.Transport == "relay-http" && src.Addr != "" {
			targetID := a.relayTargetFor(src, "herdr-core")
			cfg.Dial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialRPCStream(ctx, src.Addr, token, targetID, "")
			}
			cfg.FetchFile = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchRelayFile(ctx, src.Addr, token, targetID, path, offset, prefixHash, dst)
			}
			cfg.Upload = func(ctx context.Context, name string, data []byte) (string, error) {
				return relay.UploadRelayFile(ctx, src.Addr, token, targetID, name, data)
			}
		}
		return herdrcore.New(cfg), nil
	case core.KindACP:
		return acp.New(acp.Config{Socket: src.Addr, SourceID: src.ID}), nil
	case core.KindHistory:
		if src.Transport == "relay-http" {
			return historyremote.NewRelay(historyremote.RelayConfig{Endpoint: src.Addr, Token: token, SourceID: src.ID}), nil
		}
		if src.Transport == "ssh" {
			return historyremote.NewSSH(historyremote.SSHConfig{SSH: sshConfigWith(src, "", "", sshSecrets), SourceID: src.ID}), nil
		}
		return nil, fmt.Errorf("roost: history is not available for %s", sourceTransportLabel(src))
	case core.KindPi:
		return history.New(history.Config{Kind: history.Pi, Root: src.Addr, SourceID: src.ID}), nil
	case core.KindCodex:
		return history.New(history.Config{Kind: history.Codex, Root: src.Addr, SourceID: src.ID}), nil
	case core.KindClaude:
		return history.New(history.Config{Kind: history.Claude, Root: src.Addr, SourceID: src.ID}), nil
	case core.KindDSH:
		return history.New(history.Config{Kind: history.DSH, Root: src.Addr, SourceID: src.ID}), nil
	}
	return nil, fmt.Errorf("roost: %s is not supported", view.KindLabel(src.Kind))
}

// formCredentials are the credentials the form would save: the Roost relay
// token only for a relay-http connection, and the Hermes credential chosen by
// the auth switch (Hermes token, or the account login).
func (a *App) formCredentials(hasHermes bool) (token, hermesToken, user, pass string) {
	if a.form.transport.Get() == 2 {
		token = a.form.token.Get()
	}
	if hasHermes {
		if a.form.hermesAuth.Get() == 1 {
			user, pass = a.form.user.Get(), a.form.pass.Get()
		} else {
			hermesToken = a.form.hermesToken.Get()
		}
	}
	return
}
func (a *App) saveSource() {
	a.cancelFormTest()
	a.normalizeSSHFormSignals()
	s := a.settings.Get()
	src := a.formSource()
	if src.Kind == core.KindACP && !filepath.IsAbs(src.Addr) {
		a.form.err = fmt.Errorf("%s", S("settings.acpSocketHint"))
		a.refresh()
		return
	}
	if a.settingsSection == settingsRemote && (a.form.editing == nil || !s.Access[a.form.editing.ID].Local) {
		a.saveRemoteConnection()
		return
	}
	if a.settingsSection == settingsRemote {
		if err := a.validateRemoteForm(src); err != nil {
			a.form.err = err
			a.refresh()
			return
		}
	}
	if s.Access[src.ID].Local {
		src.Kind, src.Addr = a.form.editing.Kind, a.form.editing.Addr
	}
	if src.Kind == core.KindHermes {
		src.HermesAuth = hermesAuthName(a.form.hermesAuth.Get())
	}
	if src.ID == "" {
		src.ID = core.SourceID(fmt.Sprintf("s%d", time.Now().UnixNano()))
	}
	found := false
	for i := range s.Sources {
		if s.Sources[i].ID == src.ID {
			s.Sources[i] = src
			found = true
		}
	}
	if !found {
		s.Sources = append(s.Sources, src)
	}
	if !a.prepareReconnect() {
		return
	}
	// Imported private keys live in the encrypted vault, never in settings.json.
	// The old file (if any) is kept so a failed save can put it back.
	owner := secretOwner(src)
	if owner == "" {
		owner = src.ID
	}
	vault := a.keyVault()
	oldKeyID := owner
	var previousKey []byte
	var wroteKey bool
	if a.phone() && src.SSHAuth == "key" && len(a.form.sshKeyData) > 0 {
		prev, err := vault.store(owner, a.form.sshKeyData)
		if err != nil {
			a.form.err = fmt.Errorf("%s", S("local.credentialsFailed"))
			a.refresh()
			return
		}
		previousKey, wroteKey = prev, true
	}
	rollbackVault := func() error {
		if !wroteKey {
			return nil
		}
		return vault.restore(oldKeyID, previousKey)
	}
	token, hermesTok, user, pass := a.formCredentials(src.Kind == core.KindHermes)
	rollback, err := writeSourceCredentials(a.secretStore(), owner, []sourceCredential{
		{field: "token", value: token, remove: token == ""},
		{field: "hermes-token", value: hermesTok, remove: hermesTok == ""},
		{field: "user", value: user, remove: user == ""},
		{field: "pass", value: pass, remove: pass == ""},
		{field: "sshpass", value: a.form.sshPassword.Get()},
		{field: "sshkeypass", value: a.form.sshKeyPass.Get()},
	})
	if err != nil {
		_ = rollbackVault()
		a.form.err = err
		a.refresh()
		return
	}
	if err := a.settings.Save(s); err != nil {
		a.form.err = err
		if back := rollback(); back != nil {
			a.form.err = back
		}
		if back := rollbackVault(); back != nil {
			a.form.err = back
		}
		a.forgetSecrets(owner)
		a.refresh()
		return
	}
	// Drop a stored key that the saved configuration no longer references
	// (the method changed away from "key", or a phone source stopped using an
	// imported one). A freshly imported key is already in place.
	if !(src.SSHKeyStored && src.SSHAuth == "key") {
		_ = vault.remove(owner)
	}
	a.forgetSecrets(owner)
	a.rememberSecret(owner, "token", token)
	a.rememberSecret(owner, "hermes-token", hermesTok)
	a.rememberSecret(owner, "user", user)
	a.rememberSecret(owner, "pass", pass)
	a.rememberSecret(owner, "sshpass", a.form.sshPassword.Get())
	a.rememberSecret(owner, "sshkeypass", a.form.sshKeyPass.Get())
	a.settingsSection = sourceSection(s, src)
	a.resetSettingsForm()
	a.replaceConnections()
	a.refresh()
}
func (a *App) saveRemoteConnection() {
	if a.form.editing == nil {
		return
	}
	s := a.settings.Get()
	if len(a.selectedKinds()) == 0 {
		a.form.err = fmt.Errorf("%s", S("remote.kindRequired"))
		a.refresh()
		return
	}
	sources, newConn := a.formConnectionSources()
	if len(sources) == 0 {
		a.form.err = fmt.Errorf("%s", S("remote.kindRequired"))
		a.refresh()
		return
	}
	for _, src := range sources {
		if err := validateRemoteSource(src); err != nil {
			a.form.err = err
			a.refresh()
			return
		}
	}
	baseID := a.form.connectionID
	if baseID == "" {
		baseID = secretOwner(sources[0])
	}
	if err := a.validateSSHFormCredentials(sources[0], baseID, newConn); err != nil {
		a.form.err = err
		a.refresh()
		return
	}
	var existing []core.Source
	if a.form.editing.ID != "" {
		existing = a.sourceSiblings(*a.form.editing)
	}
	if len(existing) == 0 {
		existing = append([]core.Source(nil), a.form.siblings...)
	}
	existingByKind := map[core.SourceKind]core.Source{}
	for _, ex := range existing {
		existingByKind[ex.Kind] = ex
	}
	generatedByKind := map[core.SourceKind]core.Source{}
	for _, src := range sources {
		generatedByKind[src.Kind] = src
	}
	var removed []core.SourceID
	for _, ex := range existing {
		if _, ok := generatedByKind[ex.Kind]; !ok {
			removed = append(removed, ex.ID)
		}
	}
	if !a.prepareReconnect() {
		return
	}
	vault := a.keyVault()
	oldKeyID := baseID
	var previousKey []byte
	var wroteKey bool
	if a.phone() && sources[0].SSHAuth == "key" && len(a.form.sshKeyData) > 0 {
		prev, err := vault.store(baseID, a.form.sshKeyData)
		if err != nil {
			a.form.err = fmt.Errorf("%s", S("local.credentialsFailed"))
			a.refresh()
			return
		}
		previousKey, wroteKey = prev, true
	}
	rollbackVault := func() error {
		if !wroteKey {
			return nil
		}
		return vault.restore(oldKeyID, previousKey)
	}
	hasHermes := false
	for _, src := range sources {
		if src.Kind == core.KindHermes {
			hasHermes = true
		}
	}
	token, hermesTok, user, pass := a.formCredentials(hasHermes)
	rollback, err := writeSourceCredentials(a.secretStore(), baseID, []sourceCredential{
		{field: "token", value: token, remove: token == ""},
		{field: "hermes-token", value: hermesTok, remove: hermesTok == ""},
		{field: "user", value: user, remove: user == ""},
		{field: "pass", value: pass, remove: pass == ""},
		{field: "sshpass", value: a.form.sshPassword.Get()},
		{field: "sshkeypass", value: a.form.sshKeyPass.Get()},
	})
	if err != nil {
		_ = rollbackVault()
		a.form.err = err
		a.refresh()
		return
	}
	out := make([]core.Source, 0, len(s.Sources)+len(sources))
	placed := map[core.SourceKind]bool{}
	for _, cur := range s.Sources {
		if secretOwner(cur) != baseID {
			out = append(out, cur)
			continue
		}
		if gen, ok := generatedByKind[cur.Kind]; ok {
			out = append(out, gen)
			placed[cur.Kind] = true
		}
	}
	for _, gen := range sources {
		if !placed[gen.Kind] {
			out = append(out, gen)
		}
	}
	s.Sources = out
	for _, id := range removed {
		delete(s.Access, id)
		for kind, prefs := range s.Sidebar {
			if prefs.Source == id {
				prefs.Source = ""
				s.Sidebar[kind] = prefs
			}
		}
	}
	disabledGroup := false
	for _, ex := range existing {
		if s.Access[ex.ID].Disabled {
			disabledGroup = true
			break
		}
	}
	if disabledGroup {
		if s.Access == nil {
			s.Access = map[core.SourceID]store.SourceAccess{}
		}
		for _, gen := range sources {
			if _, ok := existingByKind[gen.Kind]; ok {
				continue
			}
			access := s.Access[gen.ID]
			access.Disabled = true
			s.Access[gen.ID] = access
		}
	}
	if err := a.settings.Save(s); err != nil {
		a.form.err = err
		if back := rollback(); back != nil {
			a.form.err = back
		}
		if back := rollbackVault(); back != nil {
			a.form.err = back
		}
		a.forgetSecrets(baseID)
		a.refresh()
		return
	}
	if !(sources[0].SSHKeyStored && sources[0].SSHAuth == "key") {
		_ = vault.remove(baseID)
	}
	a.forgetSecrets(baseID)
	a.rememberSecret(baseID, "token", token)
	a.rememberSecret(baseID, "hermes-token", hermesTok)
	a.rememberSecret(baseID, "user", user)
	a.rememberSecret(baseID, "pass", pass)
	a.rememberSecret(baseID, "sshpass", a.form.sshPassword.Get())
	a.rememberSecret(baseID, "sshkeypass", a.form.sshKeyPass.Get())
	if len(removed) > 0 {
		for i := range a.inventoryFilters {
			filters := &a.inventoryFilters[i]
			if filters.sources == nil {
				continue
			}
			selected := filters.sources.Peek()
			changed := false
			for _, id := range removed {
				if slices.Contains(selected, id) {
					selected = slices.DeleteFunc(slices.Clone(selected), func(x core.SourceID) bool { return x == id })
					changed = true
				}
			}
			if changed {
				filters.sources.Set(selected)
			}
		}
	}
	a.settingsSection = sourceSection(s, sources[0])
	a.resetSettingsForm()
	a.replaceConnections()
	a.refresh()
}
func (a *App) removeSource(id core.SourceID) {
	a.cancelFormTest()
	s := a.settings.Get()
	owner := id
	for _, src := range s.Sources {
		if src.ID == id {
			owner = secretOwner(src)
			break
		}
	}
	var ids []core.SourceID
	kept := s.Sources[:0]
	for _, src := range s.Sources {
		if secretOwner(src) != owner {
			kept = append(kept, src)
			continue
		}
		ids = append(ids, src.ID)
	}
	s.Sources = kept
	for _, rid := range ids {
		delete(s.Access, rid)
		for kind, prefs := range s.Sidebar {
			if prefs.Source == rid {
				prefs.Source = ""
				s.Sidebar[kind] = prefs
			}
		}
	}
	if !a.prepareReconnect() {
		return
	}
	if err := a.settings.Save(s); err != nil {
		a.form.err = err
		a.refresh()
		return
	}
	for i := range a.inventoryFilters {
		filters := &a.inventoryFilters[i]
		if filters.sources == nil {
			continue
		}
		selected := filters.sources.Peek()
		changed := false
		for _, rid := range ids {
			if slices.Contains(selected, rid) {
				selected = slices.DeleteFunc(slices.Clone(selected), func(x core.SourceID) bool { return x == rid })
				changed = true
			}
		}
		if changed {
			filters.sources.Set(selected)
		}
	}
	for _, field := range []string{"token", "user", "pass", "sshpass", "sshkeypass"} {
		if err := a.secretStore().Delete(string(owner) + "/" + field); err != nil {
			a.toastErr(S("remote.credentialsLeft"))
			break
		}
	}
	if err := a.keyVault().remove(owner); err != nil {
		a.toastErr(S("remote.credentialsLeft"))
	}
	a.forgetSecrets(owner)
	a.resetSettingsForm()
	a.replaceConnections()
	a.refresh()
}
func (a *App) reconnect() {
	if !a.prepareReconnect() {
		return
	}
	a.replaceConnections()
}
func (a *App) prepareReconnect() bool {
	if a.blockQueueEditNavigation() {
		return false
	}
	if a.local.Err() != nil {
		a.openLocalRecovery()
		return false
	}
	if !a.persistDraft() {
		a.toastErr(S("composer.unsavedHint"))
		return false
	}
	for k, st := range a.local.All() {
		if len(st.Queue) == 0 || st.QueuePaused {
			continue
		}
		if err := a.local.Update(k, func(s *store.SessionLocal) {
			s.QueuePaused = true
		}); err != nil {
			a.queueSaveError(err)
			return false
		}
	}
	return true
}
func (a *App) replaceConnections() {
	a.requestReveal = nil
	a.requestPanel = nil
	a.renamePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.sourceRetrying = nil
	a.latencyTesting = nil
	a.latencyResult = nil
	a.findTarget = nil
	a.queueDetail = nil
	if a.term != nil && a.term.original {
		a.closeTerminal()
	}
	a.terminalInputs = nil
	a.answerForms = nil
	a.answers = nil
	a.askHolders = nil
	a.askDrafts = map[string]string{}
	a.clearPreview()
	// An echo belongs to the connection that accepted its message: a replaced
	// connection will never report it back, so keeping it would pin a stale
	// line to the foot of every conversation.
	a.sent = nil
	a.sentMeta = nil
	a.loading.Set(false)
	old := a.client
	a.client = client.New()
	a.subscribeClient()
	a.autoSelect = !a.phone() && !a.hasSel.Get() && a.selected.Get().ID == ""
	if a.loadCancel != nil {
		a.loadCancel()
		a.loadCancel = nil
	}
	a.loadSeq++
	sources := visibleEnabledSources(a.settings.Get(), a.historyInstalled)
	cl := a.client
	old.Close()
	for _, src := range sources {
		if defaultHistorySource(src) {
			a.addSource(cl, src)
		}
	}
	go func() {
		for _, src := range sources {
			if !defaultHistorySource(src) {
				a.addSource(cl, src)
			}
		}
	}()
	a.syncHistoryHosts()
	a.updateRelayTargets()
	a.refresh()
}
func maxf(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func transportIndex(t string) int {
	switch t {
	case "ssh":
		return 1
	case "relay-http":
		return 2
	}
	return 0
}
func relayTargetID(src core.Source, fallback string) string {
	if t := strings.TrimSpace(src.RelayTarget); t != "" {
		return t
	}
	return fallback
}
func (a *App) relayBaseURL(src core.Source) string {
	base := strings.TrimRight(strings.TrimSpace(src.Addr), "/")
	t := strings.TrimSpace(src.RelayTarget)
	if t == "" {
		if id := a.relayTargetFor(src, "hermes"); id != "hermes" && id != "" {
			t = id
		}
	}
	if t != "" {
		return base + "/v1/hermes-target/" + url.PathEscape(t)
	}
	return base + "/v1/hermes"
}
