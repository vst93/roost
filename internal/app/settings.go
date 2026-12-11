package app

import (
	"context"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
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
	"net"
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
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.cancelFormTest()
	a.queueDetail = nil
	a.screen.Set(ScreenSettings)
	a.settingsSources = false
	a.settingsPage = settingsSourcePage
	a.chooseSettingsSection(settingsLocal)
	a.refresh()
}
func (a *App) closeSettings() {
	a.cancelFormTest()
	a.stopDiscovery()
	a.confirm = confirmState{}
	a.screen.Set(ScreenChat)
	a.settingsSources = false
	a.settingsPage = settingsSourcePage
	a.form = newSettingsForm()
	a.refresh()
}
func (a *App) settingsView() {
	compact := compactSettings()
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		a.settingsPaneHeader()
		a.localStorageBanner()
		if compact && !a.settingsSources {
			a.compactSettingsNavigation()
		}
		ui.Row().Key("settings-panes").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.MaxWidth(settingsWorkspaceWidth), style.AlignSelf(style.Center), style.Align(style.Stretch)).Children(func() {
			a.sourcesColumn()
			a.settingsForm()
		})
		a.toastLayer(func() float32 { return Space8 })
	})
}
func (a *App) settingsPaneHeader() {
	c := ui.Current()
	compact := compactSettings()
	bar := c.TitleBar().Peek()
	ui.Column().Style(style.Width(style.Fill)).DragWindow().Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MaxWidth(settingsWorkspaceWidth), style.AlignSelf(style.Center), style.Padding(max(bar.Bottom, Space8), max(bar.Right, Space16), Space8, max(bar.Left, Space16)), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			backLabel := S("settings.backToChat")
			if compact && (a.settingsPage != settingsSourcePage || a.settingsSources) {
				backLabel = S("settings.returnContent")
			}
			size := max(a.actionSize(), settingsControlHeight())
			bareIconSquare("chevron-left", backLabel, size).OnClick(func() {
				a.backSettings(compact)
			})
			ui.Text(S("settings.title")).Style(style.FontSize(16), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1))
		})
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(a.pal.Stroke))
	})
}
func (a *App) compactSettingsNavigation() {
	ui.Row().Key("settings-navigation").Style(style.Padding(Space8, Space12), style.Gap(Space4), style.Align(style.Center)).Children(func() {
		a.settingsNavButton(S("settings.sources"), "", a.settingsPage == settingsSourcePage).Style(style.Grow(1), style.Basis(0)).OnClick(func() {
			if a.settingsPage == settingsSourcePage {
				a.settingsSources = true
			}
			a.settingsPage = settingsSourcePage
		})
		for _, page := range // cancelFormTest invalidates both transport work and any queued UI result.
		// closeSettings returns to the chat.
		// Keep the source editor mounted so preference navigation preserves its undo history.
		// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
		// TODO(mygo 1.0): .Padding(max(bar.Bottom, Space8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(a.pal.Stroke) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this handler changes a.settingsSources, a.settingsPage, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		// TODO(mygo 1.0): settingsNavButton no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): settingsNavButton no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): .MinHeight(max(a.actionSize(), settingsControlHeight())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// editSource opens a source in the form.
		// newSettingsForm is an empty source form with its editors' signals made.
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		// Keep settings actions touchable without enlarging desktop controls.
		// segmentedHeight is the height a segmented control's *track* needs for its
		// segments to be thumb-sized: the track insets them by Space4/2 of padding and
		// a 1-point border on each side.
		// settingsControlHeight is the touch floor for a settings action. It is not the
		// same question as `tapMin`: a phone's sheet wants 44, and so does a 320-wide
		// window where the form is compact, because that layout is reached by resizing
		// a window down and the buttons stay under a finger or a trackpad at that size.
		// settingsButton and settingsPrimaryButton are the settings surfaces' controls:
		// the shared constructor plus that compact-layout floor.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .Background(a.pal.Stroke) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(a.pal.Stroke) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .Background(a.pal.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// One field: a label, an input of a readable width, and the hint under it
		// rather than as the placeholder, where it disappeared the moment a value
		// was there.
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MinHeight(a.segmentedHeight()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): textInput no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): .Border(a.pal.fieldRim()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(a.pal.fieldFill()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this handler changes a.confirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MinHeight(a.segmentedHeight()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .FillWidth is an attribute now: put s.Width(s.Fill) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MinHeight is an attribute now: put s.MinHeight(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Clip is an attribute now: put s.Overflow(s.Clip) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		// TODO(mygo 1.0): .MaxHeight(min(360, h/2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MinHeight is an attribute now: put s.MinHeight(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(a.pal.Stroke) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this handler changes a.confirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		// testSource probes the source in the form without saving it.
		// A probe belongs to this form instance and these exact values.
		// It cannot publish into a different source or newly edited fields.
		// buildWith builds an adapter with credentials that are not saved yet, which
		// is what the Test button runs before anything is written to disk.
		// saveSource writes the form to the settings and connects it.
		// Already persisted drafts and paused queues before saving.
		// reconnect rebuilds every connection from the settings.
		// Answers and especially secret fields belong to this connection only.
		// Replacing a source keeps cached history, but invalidates its live preview.
		// Close synchronously seals the old client before another UI action can
		// enqueue work against it. Adapter Close only releases roost resources.
		settingsPreferencePages {
			label := page.title()
			if page == settingsRelayPage {
				label = "Relay"
			}
			a.settingsNavButton(label, "", a.settingsPage == page).Style(style.Grow(1), style.Basis(0)).OnClick(func() {
				a.showPreferences(page)
			})
		}
	})
}
func (a *App) settingsNavButton(label, glyph string, selected bool) ui.Element {
	st := []style.Attr{style.MinWidth(0), style.Radius(RadiusControl), style.MinHeight(max(a.actionSize(), settingsControlHeight())), style.Hover(style.Background(a.pal.hoverWash())), style.Pressed(style.Background(a.pal.pressWash()))}
	if selected {
		st = append(st, style.Background(a.pal.Selected))
	}
	if glyph != "" {
		st = append(st, style.Justify(style.Start), style.Padding(0, Space12), style.Gap(Space8))
	}
	b := ui.ButtonBase().Label(label).AccessSelected(selected).Style(st...)
	ink := a.pal.Text2
	if selected {
		ink = a.pal.AccentText
	}
	return b.Children(func() {
		if glyph != "" {
			ui.Icon(icon(glyph)).Style(style.Width(15), style.Height(15), style.TextColor(ink))
		}
		lst := []style.Attr{style.FontSize(13), style.TextColor(ink), style.MaxLines(1)}
		if selected {
			lst = append(lst, style.FontWeight(style.Bold))
		}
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
func (a *App) editSource(src core.Source) {
	a.settingsSources = false
	a.settingsPage = settingsSourcePage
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
	a.form = newSettingsForm()
	a.form.editing = &src
	a.form.name.Set(src.Name)
	a.form.kind.Set(kindIndex(src.Kind))
	a.form.addr.Set(src.Addr)
	a.form.transport.Set(tr)
	a.form.sshHost.Set(src.SSHHost)
	a.form.sshUser.Set(src.SSHUser)
	a.form.sshPort.Set(sshPort)
	a.form.sshRemoteAddr.Set(src.SSHRemoteAddr)
	if src.ID != "" {
		a.form.token.Set(a.secret(src.ID, "token"))
		a.form.user.Set(a.secret(src.ID, "user"))
		a.form.pass.Set(a.secret(src.ID, "pass"))
	}
	a.refresh()
}
func newSettingsForm() settingsForm {
	return settingsForm{name: ui.NewSignal(""), addr: ui.NewSignal(""), kind: ui.NewSignal(0), transport: ui.NewSignal(0), sshHost: ui.NewSignal(""), sshUser: ui.NewSignal(""), sshPort: ui.NewSignal(""), sshRemoteAddr: ui.NewSignal(""), token: ui.NewSignal(""), user: ui.NewSignal(""), pass: ui.NewSignal("")}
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

func compactSettings() bool {
	c := ui.Current()
	w, _ := windowSize(c)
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
func (a *App) settingsForm() {
	compact := compactSettings()
	padding, top := Space24, Space24
	if compact {
		padding, top = Space16, Space12
	}
	ui.Column().Key("settings-workspace").Hidden(compact && a.settingsSources).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		ui.Column().Key("settings-source-page").Hidden(func() bool {
			a.rev.Get()
			return a.settingsPage != settingsSourcePage
		}).Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.ScrollView().Key("settings-content").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentWidth), style.AlignSelf(style.Center), style.Padding(top, padding, Space24, padding), style.Gap(Space16)).Children(func() {
					if a.form.editing != nil {
						a.sourceFields()
					} else if a.settingsSection == settingsLocal {
						a.localServices()
					} else {
						a.manualSourcesIntro()
					}
				})
			})
			if a.form.editing != nil {
				ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentWidth), style.AlignSelf(style.Center), style.Padding(0, padding, Space12, padding)).Children(func() {
					ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(a.pal.Stroke), style.Margin(0, 0, Space8, 0))
					a.sourceActions(a.form.editing)
				})
			}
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
			ui.ScrollView().Key(page).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentWidth), style.AlignSelf(style.Center), style.Padding(top, padding, Space24, padding), style.Gap(Space24)).Children(func() {
					a.settingsHeading(page.title())
					a.preferenceFields(page)
				})
			})
		})
	})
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
func (a *App) sourceFields() {
	compact := compactSettings()
	src := a.form.editing
	managed := a.settings.Get().Access[src.ID].Local
	title := S("settings.editSource")
	if src.ID != "" {
		title = view.SourceLabel(*src)
	}
	ui.Column().Style(style.Gap(Space4)).Children(func() {
		a.settingsHeading(title)
		ui.Text(a.settingsSection.title()+" · "+view.KindLabel(src.Kind)).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
	})
	_, connectedSource := a.client.Conn(src.ID)
	if src.ID != "" && (connectedSource || !a.settings.Get().Enabled(src.ID)) {
		ui.Column().Style(style.Padding(Space12), style.Radius(RadiusCard), style.Background(a.pal.Bg)).Children(func() {
			a.sourceDiagnostics(src.ID)
		})
	}
	field := func(label string, v *ui.Signal[string], placeholder, hint string) {
		ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
			ui.Text(label).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			in := a.textInput(v)
			in.Placeholder(placeholder)
			in.Element = in.Element.Style(style.Grow(1), style.Height(TouchTarget), style.Padding(0, Space12), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()), style.Radius(RadiusCard))
			if compact {
				in.Element = in.Element.Style(style.MinHeight(TouchTarget))
			}
			if label == S("settings.token") {
				in.Password(true)
			}
			in.Label(label)
			if hint != "" {
				ui.Text(hint).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
		})
	}
	a.sectionTitle(S("settings.sectionConnection"))
	field(S("settings.name"), a.form.name, "Laptop", "")
	if !managed && a.settingsSection != settingsRemote {
		ui.Column().Style(style.Gap(Space8)).Children(func() {
			ui.Text(S("settings.kind")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			kinds := []string{"Hermes", "herdr", "herdr-core", "Codex", "Claude", "pi", "ACP"}
			kindSig := ui.NewSignal(kinds[a.form.kind.Peek()])
			a.sourceKindSelect(kindSig, kinds, func(i int) {
				a.form.kind.Set(i)
				src.Kind = kindOf(i)
			})
		})
	}
	if src.Kind == core.KindACP {
		field(S("settings.acpSocket"), a.form.addr, "/path/to/agent.sock", S("settings.acpSocketHint"))
	} else if src.Kind.ReadOnly() {
		field(S("settings.historyFolder"), a.form.addr, "", S("settings.historyFolderHint"))
	} else if src.Kind == core.KindHermes {
		if !managed {
			if a.settingsSection == settingsRemote {
				ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
					ui.Text(S("remote.transport")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
					a.glassSegmented(a.form.transport, nil, S("remote.transportDirect"), "SSH", "Roost Relay").Style(style.MinHeight(a.segmentedHeight()))
				})
			}
			switch a.form.transport.Peek() {
			case 1:
				field(S("remote.sshHost"), a.form.sshHost, "dev.example.com", "")
				field(S("remote.sshUser"), a.form.sshUser, "ubuntu", "")
				field(S("remote.sshPort"), a.form.sshPort, "22", "")
				field(S("remote.sshSocket"), a.form.sshRemoteAddr, "127.0.0.1:9119", "")
			case 2:
				field(S("remote.relayAddr"), a.form.addr, "https://relay.example.com:9443", "")
			default:
				hint := ""
				if a.settingsSection == settingsRemote {
					hint = S("remote.addressHint")
				}
				field(S("settings.addr"), a.form.addr, S("settings.addrHint"), hint)
			}
		} else {
			ui.Text(src.Addr).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		}
		a.sectionTitle(S("settings.sectionAuth"))
		field(S("settings.token"), a.form.token, "", S("settings.tokenHint"))
		ui.Text(S("settings.orAccount")).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.Padding(0, 0, Space4, 0))
		field(S("settings.user"), a.form.user, "", "")
		ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
			ui.Text(S("settings.pass")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			in := a.textInput(a.form.pass).Password(true).Label(S("settings.pass")).Style(style.Grow(1), style.Height(TouchTarget), style.Padding(0, Space12), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()), style.Radius(RadiusCard))
			if compact {
				in = in.Style(style.MinHeight(TouchTarget))
			}
		})
		if src.ID != "" {
			ui.Text(S("remote.credentialsHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			a.settingsButton(S("remote.clearCredentials")).OnClick(func() {
				a.confirm = confirmState{open: true, title: S("remote.clearCredentials"), action: S("remote.confirmClear"), body: view.SourceLabel(*src) + " · " + string(src.ID) + "\n" + S("remote.clearCredentialsHint"), onYes: a.clearSourceCredentials}
			})
		}
	} else if !managed {
		if a.settingsSection == settingsRemote {
			ui.Column().Style(style.Gap(Space8), style.Width(style.Fill), style.MaxWidth(fieldWidth)).Children(func() {
				ui.Text(S("remote.transport")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
				a.glassSegmented(a.form.transport, nil, S("remote.transportDirect"), "SSH", "Roost Relay").Style(style.MinHeight(a.segmentedHeight()))
			})
			switch a.form.transport.Peek() {
			case 1:
				field(S("remote.sshHost"), a.form.sshHost, "dev.example.com", "")
				field(S("remote.sshUser"), a.form.sshUser, "ubuntu", "")
				field(S("remote.sshPort"), a.form.sshPort, "22", "")
				field(S("remote.sshSocket"), a.form.sshRemoteAddr, "/run/user/1000/herdr.sock", "")
			case 2:
				field(S("remote.relayAddr"), a.form.addr, "https://relay.example.com:9443", "")
				field(S("settings.token"), a.form.token, "", S("settings.tokenHint"))
			default:
				field(S("settings.addr"), a.form.addr, "/run/user/1000/herdr.sock", "")
			}
		} else {
			field(S("settings.addr"), a.form.addr, "/run/user/1000/herdr.sock", "")
		}
	}
	if src.ID != "" {
		a.settingsButton(S("settings.delete")).OnClick(func() {
			id := src.ID
			a.confirm = confirmState{open: true, title: S("settings.delete"), body: view.SourceLabel(*src) + " · " + string(src.ID) + "\n" + S("remote.removeHint"), onYes: func() {
				a.removeSource(id)
			}}
		})
	}
	if a.confirm.open {
		a.confirmDialog()
	}
}
func (a *App) sourceActions(src *core.Source) {
	ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
		a.settingsButton(S("settings.test")).Style(style.Radius(RadiusPill)).Disabled(a.form.testing || !a.settings.Get().Enabled(src.ID)).OnClick(func() {
			a.testSource()
		})
		if a.form.testing {
			ui.Spinner()
		}
		ui.Spacer()
		a.settingsPrimaryButton(S("settings.save")).Style(style.Radius(RadiusPill)).Disabled(strings.TrimSpace(a.form.name.Peek()) == "").OnClick(a.saveSource)
	})
	if a.form.testMsg != "" {
		col := a.pal.Done
		if a.form.testErr {
			col = a.pal.Blocked
		}
		ui.Text(a.form.testMsg).Style(style.FontSize(12), style.TextColor(col), style.Padding(Space8, Space4, 0, Space4))
	}
	if a.form.err != nil {
		ui.Text(a.form.err.Error()).Style(style.FontSize(12), style.TextColor(a.pal.Blocked), style.Padding(Space8, Space4, 0, Space4))
	}
}
func (a *App) sourceKindSelect(value *ui.Signal[string], kinds []string, onPick func(int)) {
	c := ui.Current()
	sel := ui.SelectBase(value)
	height := max(a.actionSize(), settingsControlHeight())
	sel.Trigger.Label(S("settings.kind")).Style(style.MinHeight(height), style.Width(style.Fill), style.Padding(0, Space12), style.Gap(Space8), style.Radius(RadiusControl)).Material(a.pal.controlGlass()).Children(func() {
		ui.Text(value.Peek()).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text), style.Grow(1), style.MaxLines(1))
		ui.Icon(icon("chevron-down")).Style(style.Width(Space12), style.Height(Space12), style.TextColor(a.pal.Text2))
	})
	sel.Popup(func(panel ui.Element) {
		a.popoverSurface(panel.Style(style.Padding(Space4), style.Radius(RadiusCard), style.Overflow(style.Clip)))
		_, h := windowSize(c)
		ui.ScrollView().Style(style.MaxHeight(min(360, h/2))).Children(func() {
			for _, kind := range kinds {
				item := sel.Item(kind).Label(kind).Style(style.MinHeight(height), style.Padding(0, Space12), style.Radius(RadiusControl))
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
		ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
			a.settingsButton(S("settings.cancel")).OnClick(func() {
				a.confirm = confirmState{}
			})
			action := a.confirm.action
			if action == "" {
				action = S("settings.delete")
			}
			a.settingsPrimaryButton(action).OnClick(func() {
				fn := a.confirm.onYes
				a.confirm = confirmState{}
				if fn != nil {
					fn()
				}
			})
		})
	})
}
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
	src := core.Source{ID: editing.ID, Kind: kindOf(a.form.kind.Get()), Name: a.form.name.Get(), Addr: a.form.addr.Get()}
	if a.settingsSection == settingsRemote {
		if err := validateRemoteSource(src); err != nil {
			a.form.testing = false
			a.form.testMsg = err.Error()
			a.form.testErr = true
			return
		}
	}
	token, user, pass := a.form.token.Get(), a.form.user.Get(), a.form.pass.Get()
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
			if a.form.editing != editing || a.form.testSeq != seq {
				return
			}
			a.form.testing = false
			a.form.testCancel = nil
			if a.form.addr.Get() != src.Addr || a.form.name.Get() != src.Name || kindOf(a.form.kind.Get()) != src.Kind || a.form.token.Get() != token || a.form.user.Get() != user || a.form.pass.Get() != pass {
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
func (a *App) saveSource() {
	a.cancelFormTest()
	s := a.settings.Get()
	src := core.Source{ID: a.form.editing.ID, Kind: kindOf(a.form.kind.Get()), Name: strings.TrimSpace(a.form.name.Get()), Addr: strings.TrimSpace(a.form.addr.Get()), SSHHost: strings.TrimSpace(a.form.sshHost.Get()), SSHUser: strings.TrimSpace(a.form.sshUser.Get()), SSHRemoteAddr: strings.TrimSpace(a.form.sshRemoteAddr.Get())}
	if src.Kind == core.KindACP && !filepath.IsAbs(src.Addr) {
		a.form.err = fmt.Errorf("%s", S("settings.acpSocketHint"))
		a.refresh()
		return
	}
	if p, err := strconv.Atoi(strings.TrimSpace(a.form.sshPort.Get())); err == nil && p > 0 {
		src.SSHPort = p
	}
	switch a.form.transport.Get() {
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
	rollback, err := writeSourceCredentials(mygo.Secrets, src.ID, []sourceCredential{{field: "token", value: a.form.token.Get()}, {field: "user", value: a.form.user.Get()}, {field: "pass", value: a.form.pass.Get()}})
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
	a.form = newSettingsForm()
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
	if a.sidebarNav.source.Get() == id {
		a.sidebarNav.source.Set("")
	}
	for i := range a.inventoryFilters {
		if a.inventoryFilters[i].source.Get() == id {
			a.inventoryFilters[i].source.Set("")
		}
	}
	for _, field := range []string{"token", "user", "pass"} {
		if err := mygo.Secrets.Delete(string(id) + "/" + field); err != nil {
			a.toastErr(S("remote.credentialsLeft"))
			break
		}
	}
	a.form = newSettingsForm()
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
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.sourceRetrying = nil
	a.findTarget = nil
	a.queueDetail = nil
	a.closeNewChat()
	if a.term != nil && a.term.original {
		a.closeTerminal()
	}
	a.terminalInputs = nil
	a.closePalette()
	a.answerForms = nil
	a.answers = nil
	a.askHolders = nil
	a.askDrafts = map[string]string{}
	a.clearPreview()
	a.loading.Set(false)
	old := a.client
	a.client = client.New()
	a.subscribeClient()
	a.autoSelect = !a.hasSel.Get() && a.selected.Get().ID == ""
	if a.loadCancel != nil {
		a.loadCancel()
		a.loadCancel = nil
	}
	a.loadSeq++
	sources := enabledSources(a.settings.Get(), a.historyInstalled)
	cl := a.client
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
