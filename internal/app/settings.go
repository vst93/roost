package app

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/acp"
	"github.com/vst93/roost/internal/adapter/herdrcore"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// cancelFormTest invalidates both transport work and any queued UI result.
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
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.groupManager = nil
	a.cancelFormTest()
	a.queueDetail = nil
	a.screen = ScreenSettings
	a.settingsSources, a.settingsPage = false, settingsSourcePage
	a.chooseSettingsSection(settingsLocal)
	a.refresh()
}

// closeSettings returns to the chat.
func (a *App) closeSettings() {
	a.cancelFormTest()
	a.stopDiscovery()
	a.confirm = confirmState{}
	a.screen = ScreenChat
	a.settingsSources, a.settingsPage = false, settingsSourcePage
	a.form = settingsForm{}
	a.refresh()
}

// Keep the source editor mounted so preference navigation preserves its undo history.
func (a *App) settingsView(c *ui.Context) {
	compact := compactSettings(c)
	ui.Column(c).Fill().Children(func() {
		a.settingsPaneHeader(c)
		a.localStorageBanner(c)
		if compact && !a.settingsSources {
			a.compactSettingsNavigation(c)
		}
		ui.Row(c.Key("settings-panes")).Grow(1).MinHeight(0).FillWidth().MaxWidth(settingsWorkspaceWidth).
			AlignSelf(ui.Center).AlignItems(ui.Stretch).Children(func() {
			a.sourcesColumn(c)
			a.settingsForm(c)
		})
		a.toastLayer(c, Space8)
	})
}

func (a *App) settingsPaneHeader(c *ui.Context) {
	compact := compactSettings(c)
	bar := c.TitleBar()
	ui.Column(c).FillWidth().DragWindow().Children(func() {
		ui.Row(c).FillWidth().MaxWidth(settingsWorkspaceWidth).AlignSelf(ui.Center).
			Padding(max(bar.Bottom, Space8), max(bar.Right, Space16), Space8, max(bar.Left, Space16)).
			Gap(Space8).AlignItems(ui.Center).Children(func() {
			backLabel := S("settings.backToChat")
			if compact && (a.settingsPage != settingsSourcePage || a.settingsSources) {
				backLabel = S("settings.returnContent")
			}
			size := max(a.actionSize(), settingsControlHeight(c))
			if b := bareIconSquare(c, "chevron-left", backLabel, size); b.Clicked() {
				a.backSettings(compact)
			}
			ui.Text(c, S("settings.title")).FontSize(16).Bold().TextColor(a.pal.Text).Grow(1)
		})
		ui.Box(c).FillWidth().Height(1).Background(a.pal.Stroke)
	})
}

func (a *App) compactSettingsNavigation(c *ui.Context) {
	ui.Row(c.Key("settings-navigation")).Padding(Space8, Space12).
		Gap(Space4).AlignItems(ui.Center).Children(func() {
		if a.settingsNavButton(c.Key(settingsSourcePage), S("settings.sources"), "", a.settingsPage == settingsSourcePage).Grow(1).Basis(0).Clicked() {
			if a.settingsPage == settingsSourcePage {
				a.settingsSources = true
			}
			a.settingsPage = settingsSourcePage
		}
		for _, page := range settingsPreferencePages {
			label := page.title()
			if page == settingsRelayPage {
				label = "Relay"
			}
			if a.settingsNavButton(c.Key(page), label, "", a.settingsPage == page).Grow(1).Basis(0).Clicked() {
				a.showPreferences(page)
			}
		}
	})
}

func (a *App) settingsNavButton(c *ui.Context, label, glyph string, selected bool) ui.Element {
	b := ui.ButtonBase(c).Label(label).AccessSelected(selected).MinWidth(0).
		Radius(RadiusControl).MinHeight(max(a.actionSize(), settingsControlHeight(c)))
	ink := a.pal.Text2
	if selected {
		b.Background(a.pal.Selected)
		ink = a.pal.AccentText
	} else if b.Pressed() {
		b.Background(a.pal.pressWash())
		ink = a.pal.Text
	} else if b.Hovered() {
		b.Background(a.pal.hoverWash())
		ink = a.pal.Text
	}
	if glyph != "" {
		b.Justify(ui.Start).Padding(0, Space12).Gap(Space8)
	}
	return b.Children(func() {
		if glyph != "" {
			ui.Icon(c, icon(glyph)).Size(15, 15).TextColor(ink)
		}
		label := ui.Text(c, label).FontSize(13).TextColor(ink).MaxLines(1)
		if selected {
			label.Bold()
		}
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

// editSource opens a source in the form.
func (a *App) editSource(src core.Source) {
	a.settingsSources, a.settingsPage = false, settingsSourcePage
	a.cancelFormTest()
	a.confirm = confirmState{}
	a.settingsSection = sourceSection(a.settings.Get(), src)
	if a.settingsSection != settingsLocal {
		a.stopDiscovery()
	}
	tr := 0
	switch src.Transport {
	case "ssh":
		tr = 1
	case "relay-http":
		tr = 2
	}
	sshPort := ""
	if src.SSHPort > 0 {
		sshPort = strconv.Itoa(src.SSHPort)
	}
	a.form = settingsForm{
		editing:       &src,
		name:          src.Name,
		kind:          kindIndex(src.Kind),
		addr:          src.Addr,
		transport:     tr,
		sshHost:       src.SSHHost,
		sshUser:       src.SSHUser,
		sshPort:       sshPort,
		sshRemoteAddr: src.SSHRemoteAddr,
	}
	if src.ID != "" {
		a.form.token = a.secret(src.ID, "token")
		a.form.user = a.secret(src.ID, "user")
		a.form.pass = a.secret(src.ID, "pass")
	}
	a.refresh()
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
	}
	return core.KindHermes
}

const (
	fieldWidth             = 480
	settingsContentWidth   = 644
	settingsWorkspaceWidth = 976
	settingsSidebarWidth   = 216
)

func compactSettings(c *ui.Context) bool {
	w, _ := c.Size()
	_, right, _, left := c.SafeArea()
	return w-left-right < 720
}

// Keep settings actions touchable without enlarging desktop controls.
// segmentedHeight is the height a segmented control's *track* needs for its
// segments to be thumb-sized: the track insets them by Space4/2 of padding and
// a 1-point border on each side.
func (a *App) segmentedHeight() float32 {
	if !a.phone() {
		return 0
	}
	return TouchTarget + Space4 + 2
}

// settingsControlHeight is the touch floor for a settings action. It is not the
// same question as `tapMin`: a phone's sheet wants 44, and so does a 320-wide
// window where the form is compact, because that layout is reached by resizing
// a window down and the buttons stay under a finger or a trackpad at that size.
func settingsControlHeight(c *ui.Context) float32 {
	if compactSettings(c) {
		return TouchTarget
	}
	return 0
}

// settingsButton and settingsPrimaryButton are the settings surfaces' controls:
// the shared constructor plus that compact-layout floor.
func (a *App) settingsButton(c *ui.Context, label string) ui.Element {
	b := a.button(c, label)
	if h := settingsControlHeight(c); h > 0 {
		b.MinHeight(h)
	}
	return b
}

func (a *App) settingsPrimaryButton(c *ui.Context, label string) ui.Element {
	b := a.primaryButton(c, label)
	if h := settingsControlHeight(c); h > 0 {
		b.MinHeight(h)
	}
	return b
}

func (a *App) backSettings(compact bool) {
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

func (a *App) settingsForm(c *ui.Context) {
	compact := compactSettings(c)
	padding, top := Space24, Space24
	if compact {
		padding, top = Space16, Space12
	}
	ui.Column(c.Key("settings-workspace")).Hidden(compact && a.settingsSources).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		ui.Column(c.Key("settings-source-page")).Hidden(a.settingsPage != settingsSourcePage).Grow(1).MinHeight(0).Children(func() {
			ui.Scroll(c.Key("settings-content")).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().MaxWidth(settingsContentWidth).AlignSelf(ui.Center).
					Padding(top, padding, Space24, padding).Gap(Space16).Children(func() {
					if a.form.editing != nil {
						a.sourceFields(c)
					} else if a.settingsSection == settingsLocal {
						a.localServices(c)
					} else {
						a.manualSourcesIntro(c)
					}
				})
			})
			if a.form.editing != nil {
				ui.Column(c).FillWidth().MaxWidth(settingsContentWidth).AlignSelf(ui.Center).
					Padding(0, padding, Space12, padding).Children(func() {
					ui.Box(c).Height(1).FillWidth().Background(a.pal.Stroke).MarginBottom(Space8)
					a.sourceActions(c, a.form.editing)
				})
			}
		})
		page := a.settingsPage
		if page != settingsSourcePage {
			ui.Scroll(c.Key(page)).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().MaxWidth(settingsContentWidth).AlignSelf(ui.Center).
					Padding(top, padding, Space24, padding).Gap(Space24).Children(func() {
					a.settingsHeading(c, page.title())
					a.preferenceFields(c, page)
				})
			})
		}
	})
}

func (a *App) settingsHeading(c *ui.Context, title string) {
	ui.Text(c, title).Role(ui.RoleHeading).Level(1).FontSize(27).Bold().TextColor(a.pal.Text).Wrap()
}

func (a *App) sectionTitle(c *ui.Context, title string) {
	ui.Column(c).FillWidth().MaxWidth(fieldWidth).Gap(Space8).PaddingTop(Space4).Children(func() {
		ui.Box(c).Height(1).FillWidth().Background(a.pal.Stroke)
		ui.Text(c, title).Role(ui.RoleHeading).Level(2).FontSize(FontBodySm).Bold().TextColor(a.pal.Text)
	})
}

func (a *App) sourceFields(c *ui.Context) {
	compact := compactSettings(c)
	src := a.form.editing
	managed := a.settings.Get().Access[src.ID].Local
	title := S("settings.editSource")
	if src.ID != "" {
		title = view.SourceLabel(*src)
	}
	ui.Column(c).Gap(Space4).Children(func() {
		a.settingsHeading(c, title)
		ui.Text(c, a.settingsSection.title()+" · "+view.KindLabel(src.Kind)).
			FontSize(12).TextColor(a.pal.Text2).Wrap()
	})
	_, connectedSource := a.client.Conn(src.ID)
	if src.ID != "" && (connectedSource || !a.settings.Get().Enabled(src.ID)) {
		ui.Column(c).Padding(Space12).Radius(RadiusCard).Background(a.pal.Bg).Children(func() {
			a.sourceDiagnostics(c, src.ID)
		})
	}

	// One field: a label, an input of a readable width, and the hint under it
	// rather than as the placeholder, where it disappeared the moment a value
	// was there.
	field := func(label string, v *string, placeholder, hint string) {
		ui.Column(c).Gap(Space8).FillWidth().MaxWidth(fieldWidth).Children(func() {
			ui.Text(c, label).FontSize(12).TextColor(a.pal.Text2)
			in := a.textInput(c.Key(label), v).Label(label).Placeholder(placeholder).Grow(1).
				Height(TouchTarget).Padding(0, Space12).
				Border(1, a.pal.fieldRim()).Background(a.pal.fieldFill()).Radius(RadiusCard)
			if compact {
				in.MinHeight(TouchTarget)
			}
			if label == S("settings.token") {
				in.Password()
			}
			if hint != "" {
				ui.Text(c, hint).FontSize(11).TextColor(a.pal.Text3).Wrap()
			}
		})
	}

	a.sectionTitle(c, S("settings.sectionConnection"))

	field(S("settings.name"), &a.form.name, "Laptop", "")

	if !managed && a.settingsSection != settingsRemote {
		ui.Column(c).Gap(Space8).Children(func() {
			ui.Text(c, S("settings.kind")).FontSize(12).TextColor(a.pal.Text2)
			kinds := []string{"Hermes", "herdr", "herdr-core", "Codex", "Claude", "pi", "ACP"}
			value := kinds[a.form.kind]
			if a.sourceKindSelect(c.Key("source-kind"), &value, kinds) {
				a.form.kind = slices.Index(kinds, value)
				src.Kind = kindOf(a.form.kind)
			}
		})
	}

	if src.Kind == core.KindACP {
		field(S("settings.acpSocket"), &a.form.addr, "/path/to/agent.sock", S("settings.acpSocketHint"))
	} else if src.Kind.ReadOnly() {
		field(S("settings.historyFolder"), &a.form.addr, "", S("settings.historyFolderHint"))
	} else if src.Kind == core.KindHermes {
		if !managed {
			if a.settingsSection == settingsRemote {
				ui.Column(c).Gap(Space8).FillWidth().MaxWidth(fieldWidth).Children(func() {
					ui.Text(c, S("remote.transport")).FontSize(12).TextColor(a.pal.Text2)
					a.glassSegmented(c, &a.form.transport, S("remote.transportDirect"), "SSH", "Roost Relay").MinHeight(a.segmentedHeight())
				})
			}
			switch a.form.transport {
			case 1:
				field(S("remote.sshHost"), &a.form.sshHost, "dev.example.com", "")
				field(S("remote.sshUser"), &a.form.sshUser, "ubuntu", "")
				field(S("remote.sshPort"), &a.form.sshPort, "22", "")
				field(S("remote.sshSocket"), &a.form.sshRemoteAddr, "127.0.0.1:9119", "")
			case 2:
				field(S("remote.relayAddr"), &a.form.addr, "https://relay.example.com:9443", "")
			default:
				hint := ""
				if a.settingsSection == settingsRemote {
					hint = S("remote.addressHint")
				}
				field(S("settings.addr"), &a.form.addr, S("settings.addrHint"), hint)
			}
		} else {
			ui.Text(c, src.Addr).FontSize(11).TextColor(a.pal.Text3)
		}
		a.sectionTitle(c, S("settings.sectionAuth"))
		field(S("settings.token"), &a.form.token, "", S("settings.tokenHint"))
		ui.Text(c, S("settings.orAccount")).FontSize(11).TextColor(a.pal.Text3).
			Padding(0, 0, Space4, 0)
		field(S("settings.user"), &a.form.user, "", "")
		ui.Column(c).Gap(Space8).FillWidth().MaxWidth(fieldWidth).Children(func() {
			ui.Text(c, S("settings.pass")).FontSize(12).TextColor(a.pal.Text2)
			in := a.textInput(c.Key("source-password"), &a.form.pass).Label(S("settings.pass")).Password().Grow(1).
				Height(TouchTarget).Padding(0, Space12).Border(1, a.pal.fieldRim()).
				Background(a.pal.fieldFill()).Radius(RadiusCard)
			if compact {
				in.MinHeight(TouchTarget)
			}
		})
		if src.ID != "" {
			ui.Text(c, S("remote.credentialsHint")).FontSize(11).TextColor(a.pal.Text3)
			if a.settingsButton(c, S("remote.clearCredentials")).Clicked() {
				a.confirm = confirmState{open: true, title: S("remote.clearCredentials"), action: S("remote.confirmClear"),
					body:  view.SourceLabel(*src) + " · " + string(src.ID) + "\n" + S("remote.clearCredentialsHint"),
					onYes: a.clearSourceCredentials}
			}
		}
	} else if !managed {
		if a.settingsSection == settingsRemote {
			ui.Column(c).Gap(Space8).FillWidth().MaxWidth(fieldWidth).Children(func() {
				ui.Text(c, S("remote.transport")).FontSize(12).TextColor(a.pal.Text2)
				a.glassSegmented(c, &a.form.transport, S("remote.transportDirect"), "SSH", "Roost Relay").MinHeight(a.segmentedHeight())
			})
			switch a.form.transport {
			case 1:
				field(S("remote.sshHost"), &a.form.sshHost, "dev.example.com", "")
				field(S("remote.sshUser"), &a.form.sshUser, "ubuntu", "")
				field(S("remote.sshPort"), &a.form.sshPort, "22", "")
				field(S("remote.sshSocket"), &a.form.sshRemoteAddr, "/run/user/1000/herdr.sock", "")
			case 2:
				field(S("remote.relayAddr"), &a.form.addr, "https://relay.example.com:9443", "")
				field(S("settings.token"), &a.form.token, "", S("settings.tokenHint"))
			default:
				field(S("settings.addr"), &a.form.addr, "/run/user/1000/herdr.sock", "")
			}
		} else {
			field(S("settings.addr"), &a.form.addr, "/run/user/1000/herdr.sock", "")
		}
	}

	if src.ID != "" {
		if a.settingsButton(c, S("settings.delete")).Clicked() {
			id := src.ID
			a.confirm = confirmState{
				open: true, title: S("settings.delete"),
				body:  view.SourceLabel(*src) + " · " + string(src.ID) + "\n" + S("remote.removeHint"),
				onYes: func() { a.removeSource(id) },
			}
		}
	}
	if a.confirm.open {
		a.confirmDialog(c)
	}
}

func (a *App) sourceActions(c *ui.Context, src *core.Source) {
	ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
		if a.settingsButton(c, S("settings.test")).Radius(RadiusPill).
			Disabled(a.form.testing || !a.settings.Get().Enabled(src.ID)).Clicked() {
			a.testSource()
		}
		if a.form.testing {
			ui.Spinner(c)
		}
		ui.Spacer(c)
		a.settingsPrimaryButton(c, S("settings.save")).Radius(RadiusPill).
			Disabled(strings.TrimSpace(a.form.name) == "").OnClick(a.saveSource)
	})
	if a.form.testMsg != "" {
		col := a.pal.Done
		if a.form.testErr {
			col = a.pal.Blocked
		}
		ui.Text(c, a.form.testMsg).FontSize(12).TextColor(col).Padding(Space8, Space4, 0, Space4)
	}
	if a.form.err != nil {
		ui.Text(c, a.form.err.Error()).FontSize(12).TextColor(a.pal.Blocked).Padding(Space8, Space4, 0, Space4)
	}
}

func (a *App) sourceKindSelect(c *ui.Context, value *string, kinds []string) bool {
	sel := ui.SelectBase(c, value)
	height := max(a.actionSize(), settingsControlHeight(c))
	sel.Trigger.Label(S("settings.kind")).MinHeight(height).FillWidth().Padding(0, Space12).
		Gap(Space8).Radius(RadiusControl).Material(a.pal.controlGlass()).Children(func() {
		ui.Text(c, *value).FontSize(FontBodySm).TextColor(a.pal.Text).Grow(1).MaxLines(1)
		ui.Icon(c, icon("chevron-down")).Size(Space12, Space12).TextColor(a.pal.Text2)
	})
	sel.Popup(func(panel ui.Element) {
		a.popoverSurface(panel.Padding(Space4).Radius(RadiusCard).Clip())
		_, h := c.Size()
		ui.Scroll(c).MaxHeight(min(360, h/2)).Children(func() {
			for _, kind := range kinds {
				item := sel.Item(kind).Label(kind).MinHeight(height).Padding(0, Space12).Radius(RadiusControl)
				if item.Highlighted() || kind == *value {
					item.Background(a.pal.Selected)
				}
				item.Children(func() { ui.Text(c, kind).FontSize(FontBodySm).TextColor(a.pal.Text) })
			}
		})
	})
	return sel.Trigger.Changed()
}

func (a *App) confirmDialog(c *ui.Context) {
	ui.Column(c).Padding(Space12, Space16).Radius(RadiusCard).Gap(Space12).
		Border(1, a.pal.Stroke).Material(a.pal.controlGlass()).Children(func() {
		ui.Text(c, a.confirm.title).FontSize(13).Bold().TextColor(a.pal.Text)
		ui.Text(c, a.confirm.body).FontSize(12).TextColor(a.pal.Text2)
		ui.Row(c).Gap(Space8).Wrap().Children(func() {
			if a.settingsButton(c, S("settings.cancel")).Clicked() {
				a.confirm = confirmState{}
			}
			action := a.confirm.action
			if action == "" {
				action = S("settings.delete")
			}
			if a.settingsPrimaryButton(c, action).Clicked() {
				fn := a.confirm.onYes
				a.confirm = confirmState{}
				if fn != nil {
					fn()
				}
			}
		})
	})
}

// testSource probes the source in the form without saving it.
func (a *App) testSource() {
	if a.form.editing == nil || a.form.testing {
		return
	}
	if !a.settings.Get().Enabled(a.form.editing.ID) {
		return
	}
	a.form.testSeq++
	seq := a.form.testSeq
	a.form.testing = true
	a.form.testMsg = ""
	editing := a.form.editing
	src := core.Source{ID: editing.ID, Kind: kindOf(a.form.kind), Name: a.form.name, Addr: a.form.addr}
	if a.settingsSection == settingsRemote {
		if err := validateRemoteSource(src); err != nil {
			a.form.testing = false
			a.form.testMsg = err.Error()
			a.form.testErr = true
			return
		}
	}
	token, user, pass := a.form.token, a.form.user, a.form.pass
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	a.form.testCancel = cancel
	a.refresh()
	go func() {
		defer cancel()
		ad, err := a.buildWith(src, token, user, pass)
		var sessions []core.Session
		var caps core.Cap
		if err == nil {
			defer ad.Close()
			sessions, err = ad.List(ctx)
			caps = ad.Caps()
		}
		a.update(func() {
			// A probe belongs to this form instance and these exact values.
			// It cannot publish into a different source or newly edited fields.
			if a.form.editing != editing || a.form.testSeq != seq {
				return
			}
			a.form.testing = false
			a.form.testCancel = nil
			if a.form.addr != src.Addr || a.form.name != src.Name || kindOf(a.form.kind) != src.Kind ||
				a.form.token != token || a.form.user != user || a.form.pass != pass {
				a.form.testMsg, a.form.testErr = S("source.testChanged"), true
				return
			}
			a.form.testErr = err != nil
			if err != nil {
				a.form.testMsg = sourceErrorText(err)
				return
			}
			a.form.testMsg = fmt.Sprintf("%s · %s (%d)", S("source.testPassed"), view.CapSummary(caps), len(sessions))
		})
	}()
}

// buildWith builds an adapter with credentials that are not saved yet, which
// is what the Test button runs before anything is written to disk.
func (a *App) buildWith(src core.Source, token, user, pass string) (adapter.Adapter, error) {
	switch src.Kind {
	case core.KindHermes:
		cfg := hermes.Config{BaseURL: src.Addr, SourceID: src.ID, Token: token, User: user, Pass: pass}
		if src.Transport == "relay-http" && src.Addr != "" {
			cfg.BaseURL = strings.TrimRight(src.Addr, "/") + "/v1/hermes"
		} else if src.Transport == "ssh" && src.SSHHost != "" {
			remoteAddr := src.SSHRemoteAddr
			if remoteAddr == "" {
				remoteAddr = "127.0.0.1:9119"
			}
			sshCfg := relay.SSHConfig{Host: src.SSHHost, User: src.SSHUser, Port: src.SSHPort, RemoteAddr: remoteAddr}
			cfg.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
				return relay.DialSSHStdio(ctx, sshCfg)
			}
			if cfg.BaseURL == "" {
				cfg.BaseURL = "http://127.0.0.1:9119"
			}
		} else if cfg.BaseURL == "" {
			cfg.BaseURL = "http://127.0.0.1:9119"
		}
		return hermes.New(cfg), nil
	case core.KindHerdrTUI:
		cfg := herdrtui.Config{Socket: src.Addr, SourceID: src.ID}
		if src.Transport == "ssh" && src.SSHHost != "" {
			sshCfg := relay.SSHConfig{Host: src.SSHHost, User: src.SSHUser, Port: src.SSHPort, RemoteAddr: src.SSHRemoteAddr}
			if sshCfg.RemoteAddr == "" {
				sshCfg.RemoteAddr = src.Addr
			}
			cfg.Dial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialSSHStdio(ctx, sshCfg)
			}
			if socket, ok := herdrtui.ClientSocketPath(sshCfg.RemoteAddr); ok {
				terminalSSH := sshCfg
				terminalSSH.RemoteAddr = socket
				cfg.TerminalDial = func(ctx context.Context) (net.Conn, error) {
					return relay.DialSSHStdio(ctx, terminalSSH)
				}
			}
		} else if src.Transport == "relay-http" && src.Addr != "" {
			cfg.Dial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialRPCStream(ctx, src.Addr, token, "herdr-tui", "")
			}
			cfg.TerminalDial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialBinaryStream(ctx, src.Addr, token, "herdr-tui", "")
			}
		}
		return herdrtui.New(cfg), nil
	case core.KindHerdrCore:
		cfg := herdrcore.Config{Socket: src.Addr, SourceID: src.ID}
		if src.Transport == "ssh" && src.SSHHost != "" {
			sshCfg := relay.SSHConfig{Host: src.SSHHost, User: src.SSHUser, Port: src.SSHPort, RemoteAddr: src.SSHRemoteAddr}
			if sshCfg.RemoteAddr == "" {
				sshCfg.RemoteAddr = src.Addr
			}
			cfg.Dial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialSSHStdio(ctx, sshCfg)
			}
		} else if src.Transport == "relay-http" && src.Addr != "" {
			cfg.Dial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialRPCStream(ctx, src.Addr, token, "herdr-core", "")
			}
		}
		return herdrcore.New(cfg), nil
	case core.KindACP:
		return acp.New(acp.Config{Socket: src.Addr, SourceID: src.ID}), nil
	case core.KindPi:
		return history.New(history.Config{Kind: history.Pi, Root: src.Addr, SourceID: src.ID}), nil
	case core.KindCodex:
		return history.New(history.Config{Kind: history.Codex, Root: src.Addr, SourceID: src.ID}), nil
	case core.KindClaude:
		return history.New(history.Config{Kind: history.Claude, Root: src.Addr, SourceID: src.ID}), nil
	}
	return nil, fmt.Errorf("roost: %s is not supported", view.KindLabel(src.Kind))
}

// saveSource writes the form to the settings and connects it.
func (a *App) saveSource() {
	a.cancelFormTest()
	s := a.settings.Get()
	src := core.Source{
		ID:            a.form.editing.ID,
		Kind:          kindOf(a.form.kind),
		Name:          strings.TrimSpace(a.form.name),
		Addr:          strings.TrimSpace(a.form.addr),
		SSHHost:       strings.TrimSpace(a.form.sshHost),
		SSHUser:       strings.TrimSpace(a.form.sshUser),
		SSHRemoteAddr: strings.TrimSpace(a.form.sshRemoteAddr),
	}
	if src.Kind == core.KindACP && !filepath.IsAbs(src.Addr) {
		a.form.err = fmt.Errorf("%s", S("settings.acpSocketHint"))
		a.refresh()
		return
	}

	if p, err := strconv.Atoi(strings.TrimSpace(a.form.sshPort)); err == nil && p > 0 {
		src.SSHPort = p
	}
	switch a.form.transport {
	case 1:
		src.Transport = "ssh"
	case 2:
		src.Transport = "relay-http"
	}
	src.Remote, src.ViaHub = a.form.editing.Remote, a.form.editing.ViaHub
	if a.settingsSection == settingsRemote {
		if err := validateRemoteSource(src); err != nil {
			a.form.err = err
			a.refresh()
			return
		}
	}
	if s.Access[src.ID].Local {
		src.Kind, src.Addr = a.form.editing.Kind, a.form.editing.Addr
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
	rollback, err := writeSourceCredentials(mygo.Secrets, src.ID, []sourceCredential{
		{field: "token", value: a.form.token}, {field: "user", value: a.form.user}, {field: "pass", value: a.form.pass},
	})
	if err != nil {
		a.form.err = err
		a.refresh()
		return
	}
	if err := a.settings.Save(s); err != nil {
		a.form.err = err
		if back := rollback(); back != nil {
			a.form.err = back
		}
		a.refresh()
		return
	}
	a.settingsSection = sourceSection(s, src)
	a.form = settingsForm{}
	// Already persisted drafts and paused queues before saving.
	a.replaceConnections()
	a.refresh()
}

func (a *App) removeSource(id core.SourceID) {
	a.cancelFormTest()
	s := a.settings.Get()
	kept := s.Sources[:0]
	for _, src := range s.Sources {
		if src.ID != id {
			kept = append(kept, src)
		}
	}
	s.Sources = kept
	delete(s.Access, id)
	for kind, prefs := range s.Sidebar {
		if prefs.Source == id {
			prefs.Source = ""
			s.Sidebar[kind] = prefs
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
	if a.sidebarNav.source == id {
		a.sidebarNav.source = ""
	}
	for i := range a.inventoryFilters {
		if a.inventoryFilters[i].source == id {
			a.inventoryFilters[i].source = ""
		}
	}
	for _, field := range []string{"token", "user", "pass"} {
		if err := mygo.Secrets.Delete(string(id) + "/" + field); err != nil {
			a.toastErr(S("remote.credentialsLeft"))
			break
		}
	}
	a.form = settingsForm{}
	a.replaceConnections()
	a.refresh()
}

// reconnect rebuilds every connection from the settings.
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
		if err := a.local.Update(k, func(s *store.SessionLocal) { s.QueuePaused = true }); err != nil {
			a.queueSaveError(err)
			return false
		}
	}
	return true
}

func (a *App) replaceConnections() {
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.groupManager = nil
	a.sourceRetrying = nil
	a.findTarget = nil
	a.queueDetail = nil
	a.closeNewChat()
	if a.term != nil && a.term.original {
		a.closeTerminal()
	}
	a.terminalInputs = nil
	a.queueConfirm = queueConfirmState{}
	a.closePalette()
	// Answers and especially secret fields belong to this connection only.
	a.answerForms = nil
	a.answers = nil
	a.askHolders = nil
	a.askDrafts = map[string]string{}
	// Replacing a source keeps cached history, but invalidates its live preview.
	a.clearPreview()
	a.loading = false
	old := a.client
	a.client = client.New()
	a.subscribeClient()
	a.autoSelect = !a.hasSel && a.selected.ID == ""
	if a.loadCancel != nil {
		a.loadCancel()
		a.loadCancel = nil
	}
	a.loadSeq++
	sources := enabledSources(a.settings.Get(), a.historyInstalled)
	cl := a.client
	// Close synchronously seals the old client before another UI action can
	// enqueue work against it. Adapter Close only releases roost resources.
	old.Close()
	for _, src := range sources {
		if defaultHistorySource(src) {
			cl.Add(a.ctx, src, a.build)
		}
	}
	go func() {
		for _, src := range sources {
			if !defaultHistorySource(src) {
				cl.Add(a.ctx, src, a.build)
			}
		}
	}()
	a.refresh()
}

func maxf(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}
