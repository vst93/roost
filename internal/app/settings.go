package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/herdrcore"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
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
	a.bookmarkPanel = nil
	a.cancelFormTest()
	a.queueDetail = nil
	a.screen = ScreenSettings
	a.settingsSources = false
	a.chooseSettingsSection(settingsLocal)
	a.refresh()
}

// closeSettings returns to the chat.
func (a *App) closeSettings() {
	a.cancelFormTest()
	a.stopDiscovery()
	a.confirm = confirmState{}
	a.screen = ScreenChat
	a.settingsSources = false
	a.form = settingsForm{}
	a.refresh()
}

// settingsView keeps two panes only when both have usable width. Compact
// navigation hides (rather than destroys) the form and its native editor state.
func (a *App) settingsView(c *ui.Context) {
	bar := c.TitleBar()
	compact := compactSettings(c)
	// The content half is opaque, exactly as it is in the split view: only the
	// sidebar floats on the window's material. Without this the settings page
	// was the one screen that did not paint a surface, so on a window with a
	// material every label sat on the desktop showing through the root — the
	// whole form came out washed to the point of being unreadable, which the
	// `settings-dark-glass` picture showed the first time it was taken.
	ui.Column(c).Fill().Background(a.pal.Panel).Children(func() {
		ui.Row(c).Height(maxf(bar.Bottom, 0)+52).Padding(bar.Bottom, Space16, 0, Space16).
			Gap(Space12).AlignItems(ui.Center).DragWindow().Children(func() {
			backLabel := S("header.back")
			if compact && a.settingsSources {
				backLabel = S("settings.returnContent")
			}
			if b := bareIconSquare(c, "chevron-left", backLabel, 44); b.MinHeight(44).Clicked() {
				a.backSettings(compact)
			}
			ui.Text(c, S("settings.title")).FontSize(15).Bold().TextColor(a.pal.Text)
			ui.Spacer(c)
			if b := bareIconSquare(c, "help", S("help.title"), 44); b.KeyShortcuts(0, ui.KeyF1).MinHeight(44).Clicked() {
				a.openShortcutHelp()
			}
			if a.settingsPrimaryButton(c, S("settings.done")).MinHeight(44).Clicked() {
				a.closeSettings()
			}
		})
		a.localStorageBanner(c)
		ui.Row(c.Key("settings-navigation")).Hidden(!compact).Padding(Space8, Space12).Gap(Space12).AlignItems(ui.Center).Children(func() {
			if a.settingsButton(c, S("settings.sources")).MinHeight(44).Clicked() {
				a.settingsSources = !a.settingsSources
			}
			ui.Text(c, a.settingsSection.title()).FontSize(12).TextColor(a.pal.Text2).MaxLines(1).Grow(1)
		})
		ui.Row(c.Key("settings-panes")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Children(func() {
			a.sourcesColumn(c)
			// The same seam the sidebar has in the chat layout: one 1px line,
			// never a shadow, between the two panes of settings. The two halves
			// differ by one step of grey, and the line is what makes that step
			// read as a seam rather than as a mis-set colour.
			ui.Box(c.Key("settings-divider")).Hidden(compact).Width(1).Background(a.pal.Hairline).FillHeight()
			a.settingsForm(c)
		})
		a.toastLayer(c)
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
	a.settingsSources = false
	a.cancelFormTest()
	a.confirm = confirmState{}
	a.settingsSection = sourceSection(a.settings.Get(), src)
	if a.settingsSection != settingsLocal {
		a.stopDiscovery()
	}
	a.form = settingsForm{
		editing: &src,
		name:    src.Name,
		kind:    kindIndex(src.Kind),
		addr:    src.Addr,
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
	}
	return core.KindHermes
}

// fieldWidth is how wide a settings input is. A field that stretches to the
// width of a maximised window is the single thing that made this page look
// unfinished: the label sat at the left edge and the value at the right, with
// nothing between them.
const fieldWidth = 420

// Two panes need at least 720 DIPs; below that the form gets the full width.
const settingsSidebar = 232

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
	if compact && a.settingsSources {
		a.settingsSources = false
		a.refresh()
		return
	}
	a.closeSettings()
}

// settingsForm is the right-hand pane: the source's fields, the test button,
// and the appearance controls below them.
func (a *App) settingsForm(c *ui.Context) {
	compact := compactSettings(c)
	padding := Space24
	if compact {
		padding = Space16
	}
	ui.Scroll(c.Key("settings-content")).Hidden(compact && a.settingsSources).Grow(1).MinHeight(0).FillHeight().Children(func() {
		ui.Column(c).Padding(Space24, padding).Gap(Space24).FillWidth().MaxWidth(fieldWidth + padding*2).Children(func() {
			if a.form.editing != nil {
				a.sourceFields(c)
			} else if a.settingsSection == settingsLocal {
				a.localServices(c)
			} else {
				a.manualSourcesIntro(c)
			}
			a.appearanceFields(c)
		})
	})
}

// sectionTitle is the heading of one group of settings.
//
// It used to carry a rule under it, and with two groups on the page the form
// read as a table with two rows. The label alone, at 11 points and open
// tracking, over a 24-point gap, is enough to start a group: the eye reads
// the space, and nothing has to be drawn to make it.
func (a *App) sectionTitle(c *ui.Context, title string) {
	ui.Column(c).Gap(Space8).Padding(Space24, 0, 0, 0).Children(func() {
		a.label(c, title, a.pal.Text3)
	})
}

func (a *App) sourceFields(c *ui.Context) {
	compact := compactSettings(c)
	src := a.form.editing
	managed := a.settings.Get().Access[src.ID].Local
	ui.Text(c, S("settings.editSource")).FontSize(15).Bold().TextColor(a.pal.Text)
	if src.ID != "" {
		a.sourceDiagnostics(c, src.ID)
	}

	// One field: a label, an input of a readable width, and the hint under it
	// rather than as the placeholder, where it disappeared the moment a value
	// was there.
	field := func(label string, v *string, placeholder, hint string) {
		ui.Column(c).Gap(Space8).Children(func() {
			ui.Text(c, label).FontSize(12).TextColor(a.pal.Text2)
			in := a.textInput(c.Key(label), v).Label(label).Placeholder(placeholder).Grow(1)
			if compact {
				in.MinHeight(44)
			}
			if label == S("settings.token") {
				in.Password()
			}
			if hint != "" {
				ui.Text(c, hint).FontSize(11).TextColor(a.pal.Text3)
			}
		})
	}

	a.sectionTitle(c, S("settings.sectionConnection"))

	field(S("settings.name"), &a.form.name, "Laptop", "")

	if managed || a.settingsSection == settingsRemote {
		ui.Text(c, view.KindLabel(src.Kind)+" · "+string(src.ID)).FontSize(11).TextColor(a.pal.Text2)
	} else {
		ui.Column(c).Gap(Space8).Children(func() {
			ui.Text(c, S("settings.kind")).FontSize(12).TextColor(a.pal.Text2)
			// Short labels: five long names do not fit a 400-point column, and the
			// distinction between the two herdr transports is the transport itself,
			// not the parenthesis around it.
			kinds := []string{"Hermes", "herdr", "herdr-core", "Codex", "Claude"}
			changed := false
			if compact {
				value := kinds[a.form.kind]
				changed = ui.Select(c.Key("source-kind"), &value, kinds).Label(S("settings.kind")).MinHeight(44).FillWidth().Changed()
				if changed {
					for i, label := range kinds {
						if value == label {
							a.form.kind = i
							break
						}
					}
				}
			} else {
				changed = ui.Segmented(c, &a.form.kind, kinds...).MinHeight(a.segmentedHeight()).Changed()
			}
			if changed {
				src.Kind = kindOf(a.form.kind)
			}
		})
	}

	if src.Kind == core.KindHermes {
		if !managed {
			hint := ""
			if a.settingsSection == settingsRemote {
				hint = S("remote.addressHint")
			}
			field(S("settings.addr"), &a.form.addr, S("settings.addrHint"), hint)
		} else {
			ui.Text(c, src.Addr).FontSize(11).TextColor(a.pal.Text3)
		}
		a.sectionTitle(c, S("settings.sectionAuth"))
		field(S("settings.token"), &a.form.token, "", S("settings.tokenHint"))
		ui.Text(c, S("settings.orAccount")).FontSize(11).TextColor(a.pal.Text3).
			Padding(0, 0, Space4, 0)
		field(S("settings.user"), &a.form.user, "", "")
		ui.Column(c).Gap(Space8).Children(func() {
			ui.Text(c, S("settings.pass")).FontSize(12).TextColor(a.pal.Text2)
			in := a.textInput(c.Key("source-password"), &a.form.pass).Label(S("settings.pass")).Password().Grow(1)
			if compact {
				in.MinHeight(44)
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
		field(S("settings.addr"), &a.form.addr, "/run/user/1000/herdr.sock", "")
	}

	// The buttons sit with the fields they act on, left-aligned under them,
	// rather than pushed to the far right edge of the window.
	ui.Row(c).Gap(Space8).Wrap().AlignItems(ui.Center).Children(func() {
		if a.settingsButton(c, S("settings.test")).Disabled(a.form.testing || !a.settings.Get().Enabled(src.ID)).Clicked() {
			a.testSource()
		}
		if a.form.testing {
			ui.Spinner(c)
		}
		if a.form.testMsg != "" {
			col := a.pal.Done
			if a.form.testErr {
				col = a.pal.Blocked
			}
			ui.Text(c, a.form.testMsg).FontSize(12).TextColor(col).MaxWidth(420)
		}
		ui.Spacer(c)
		if src.ID != "" {
			if a.settingsButton(c, S("settings.delete")).Clicked() {
				id := src.ID
				a.confirm = confirmState{
					open: true, title: S("settings.delete"),
					body: view.SourceLabel(*src) + " · " + string(src.ID) + "\n" + S("remote.removeHint"),
					onYes: func() {
						a.removeSource(id)
					},
				}
			}
		}
		a.settingsPrimaryButton(c, S("settings.save")).Disabled(strings.TrimSpace(a.form.name) == "").OnClick(func() {
			a.saveSource()
		})
	})

	if a.form.err != nil {
		ui.Text(c, a.form.err.Error()).FontSize(12).TextColor(a.pal.Blocked)
	}
	if a.confirm.open {
		a.confirmDialog(c)
	}
}

func (a *App) confirmDialog(c *ui.Context) {
	ui.Column(c).Padding(Space12, Space16).Radius(RadiusCard).Gap(Space12).
		Background(a.pal.Elevated).Children(func() {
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

// appearanceFields is the theme, language and notification controls.
func (a *App) appearanceFields(c *ui.Context) {
	s := a.settings.Get()
	ui.Text(c, S("settings.appearance")).FontSize(FontInput).Bold().TextColor(a.pal.Text).
		Padding(Space24, 0, 0, 0)

	ui.Column(c).Gap(Space4).Children(func() {
		a.label(c, S("settings.theme"), a.pal.Text3)
		idx := 0
		switch s.Theme {
		case "dark":
			idx = 1
		case "light":
			idx = 2
		}
		if ui.Segmented(c, &idx, S("settings.themeSystem"), S("settings.themeDark"), S("settings.themeLight")).MinHeight(a.segmentedHeight()).Changed() {
			name := []string{"system", "dark", "light"}[idx]
			a.setSettings(func(st *store.Settings) { st.Theme = name })
		}
	})

	ui.Column(c).Gap(Space4).Children(func() {
		a.label(c, S("settings.language"), a.pal.Text3)
		idx := 0
		if s.Lang == "zh-Hans" {
			idx = 1
		}
		if ui.Segmented(c, &idx, "English", "中文").MinHeight(a.segmentedHeight()).Changed() {
			lang := "en"
			if idx == 1 {
				lang = "zh-Hans"
			}
			a.setSettings(func(st *store.Settings) { st.Lang = lang })
		}
	})

	notify := s.Notify
	if ui.Switch(c, &notify).MinHeight(a.tapMin()).MinWidth(a.tapMin()).Changed() {
		a.setSettings(func(st *store.Settings) { st.Notify = notify })
	}
	ui.Text(c, S("settings.notifications")).FontSize(12).TextColor(a.pal.Text2)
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
		if cfg.BaseURL == "" {
			cfg.BaseURL = "http://127.0.0.1:9119"
		}
		return hermes.New(cfg), nil
	case core.KindHerdrTUI:
		return herdrtui.New(herdrtui.Config{Socket: src.Addr, SourceID: src.ID}), nil
	case core.KindHerdrCore:
		return herdrcore.New(herdrcore.Config{Socket: src.Addr, SourceID: src.ID}), nil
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
		ID:   a.form.editing.ID,
		Kind: kindOf(a.form.kind),
		Name: strings.TrimSpace(a.form.name),
		Addr: strings.TrimSpace(a.form.addr),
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
	if !a.prepareReconnect() {
		return
	}
	if err := a.settings.Save(s); err != nil {
		a.form.err = err
		a.refresh()
		return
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
	a.readingFocus = false
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.groupManager = nil
	a.bookmarkPanel = nil
	a.sourceRetrying = nil
	a.findTarget = nil
	a.queueDetail = nil
	a.closeNewChat()
	if a.term != nil && a.term.original {
		a.closeTerminal()
	}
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
	settings := a.settings.Get()
	cl := a.client
	// Close synchronously seals the old client before another UI action can
	// enqueue work against it. Adapter Close only releases roost resources.
	old.Close()
	go func() {
		for _, src := range settings.Sources {
			if settings.Enabled(src.ID) {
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
