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

// openSettings switches to the settings page.
func (a *App) cancelFormTest() {
	if a.form.testCancel != nil { a.form.testCancel(); a.form.testCancel = nil; a.form.testing = false; a.form.testSeq++ }
}

func (a *App) openSettings() {
	a.cancelFormTest()
	a.queueDetail = nil
	a.screen = ScreenSettings
	a.form = settingsForm{}
	a.discoverLocal()
	a.refresh()
}

// closeSettings returns to the chat.
func (a *App) closeSettings() {
	a.cancelFormTest()
	a.stopDiscovery()
	a.screen = ScreenChat
	a.form = settingsForm{}
	a.refresh()
}

// settingsView is the settings page: sources on the left, the form on the
// right, appearance and language below.
func (a *App) settingsView(c *ui.Context) {
	bar := c.TitleBar()
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Height(maxf(bar.Bottom, 0)+52).Padding(bar.Bottom, 18, 0, 18).
			Gap(10).AlignItems(ui.Center).DragWindow().
			BorderWidth(0, 0, 1, 0).BorderColor(a.pal.Hairline).Children(func() {
				if ui.Button(c, "‹").Label(S("header.back")).Width(30).Clicked() {
					a.closeSettings()
				}
				ui.Text(c, S("settings.title")).FontSize(15).Bold().TextColor(a.pal.Text)
				ui.Spacer(c)
				if ui.PrimaryButton(c, S("settings.done")).Clicked() {
					a.closeSettings()
				}
			})
		ui.Row(c).Grow(1).FillHeight().AlignItems(ui.Stretch).Children(func() {
			a.sourcesColumn(c)
			ui.Box(c).Width(1).Background(a.pal.Hairline).FillHeight()
			a.settingsForm(c)
		})
		a.toastLayer(c)
	})
}

// sourcesColumn lists the configured sources and the Add button.
func (a *App) sourcesColumn(c *ui.Context) {
	s := a.settings.Get()
	// A source being added shows in the list too, so the form on the right
	// always has a row on the left: an editor with nothing beside it reads as a
	// bug even when it is not.
	var sources []core.Source
	for _, src := range s.Sources { if !s.Access[src.ID].Local { sources = append(sources, src) } }
	if a.form.editing != nil && a.form.editing.ID != "" && !hasSource(sources, a.form.editing.ID) && !s.Access[a.form.editing.ID].Local {
		sources = append(sources, *a.form.editing)
	}
	ui.Column(c).Width(settingsSidebar).FillHeight().Padding(14, 12).Gap(10).Children(func() {
		if ui.Button(c, S("local.title")).Clicked() {
			a.cancelFormTest()
			a.form = settingsForm{}
			a.discoverLocal()
		}
		ui.Text(c, S("settings.sources")).FontSize(11).Bold().TextColor(a.pal.Text3)
		if len(sources) == 0 {
			ui.Text(c, S("settings.noSources")).FontSize(12).TextColor(a.pal.Text3)
		}
		for _, src := range sources {
			src := src
			sel := a.form.editing != nil && a.form.editing.ID == src.ID
			row := ui.Column(c).Key(src.ID).Label(view.SourceLabel(src)).
				Role(ui.RoleButton).Focusable().Padding(10, 12).Radius(8).Gap(2)
			if sel {
				row.Background(a.pal.Selected)
			} else if row.Hovered() {
				row.Background(a.pal.Hover)
			}
			row.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, view.SourceLabel(src)).FontSize(13).TextColor(a.pal.Text).
						MaxLines(1)
					ui.Spacer(c)
					if src.Kind.ReadOnly() {
						ui.Text(c, S("settings.readonly")).FontSize(10).TextColor(a.pal.Text3)
					}
					// The connection's health, as a dot.
					col := a.pal.Unknown
					if conn, ok := a.client.Conn(src.ID); ok {
						switch conn.State {
						case "connected":
							col = a.pal.Done
						case "error", "offline":
							col = a.pal.Blocked
						case "connecting":
							col = a.pal.Working
						}
					}
					ui.Box(c).Size(6, 6).Radius(3).Background(col)
				})
				// Identify the configured source without repeating an endpoint
				// that could contain authentication material.
				ui.Text(c, view.KindLabel(src.Kind)+" · "+string(src.ID)).FontSize(11).
					TextColor(a.pal.Text3).MaxLines(1)
			})
			if row.Clicked() {
				a.editSource(src)
			}
		}
		ui.Spacer(c)
		if ui.Button(c, "+ "+S("settings.addSource")).Clicked() {
			a.editSource(core.Source{Kind: core.KindHermes})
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
	a.cancelFormTest()
	a.form = settingsForm{
		editing: &src,
		name:    src.Name,
		kind:    kindIndex(src.Kind),
		addr:    src.Addr,
	}
	a.form.token = a.secret(src.ID, "token")
	a.form.user = a.secret(src.ID, "user")
	a.form.pass = a.secret(src.ID, "pass")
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

// settingsSidebar is narrow enough that a 640-point window still leaves the
// form a usable column: 640 - 232 = 408, minus the form's own padding.
const settingsSidebar = 232

// settingsForm is the right-hand pane: the source's fields, the test button,
// and the appearance controls below them.
func (a *App) settingsForm(c *ui.Context) {
	ui.Scroll(c).Grow(1).FillHeight().Children(func() {
		ui.Column(c).Padding(24, 26).Gap(22).MaxWidth(fieldWidth + 52).Children(func() {
			if a.form.editing != nil {
				a.sourceFields(c)
			} else {
				a.localServices(c)
			}
			a.appearanceFields(c)
		})
	})
}

// sectionTitle is the heading of one group of settings, with a rule under it so
// the groups read as groups rather than as one long form.
func (a *App) sectionTitle(c *ui.Context, title string) {
	ui.Column(c).Gap(7).Children(func() {
		ui.Text(c, title).FontSize(11).Bold().TextColor(a.pal.Text3)
		ui.Box(c).Height(1).Background(a.pal.Hairline)
	})
}

func (a *App) sourceFields(c *ui.Context) {
	src := a.form.editing
	managed := a.settings.Get().Access[src.ID].Local
	ui.Text(c, S("settings.editSource")).FontSize(15).Bold().TextColor(a.pal.Text)
	if src.ID != "" { a.sourceDiagnostics(c, src.ID) }

	// One field: a label, an input of a readable width, and the hint under it
	// rather than as the placeholder, where it disappeared the moment a value
	// was there.
	field := func(label string, v *string, placeholder, hint string) {
		ui.Column(c).Gap(5).Children(func() {
			ui.Text(c, label).FontSize(11.5).TextColor(a.pal.Text2)
			in := ui.TextInput(c, v).Label(label).Placeholder(placeholder).Grow(1)
			if label == S("settings.token") { in.Password() }
			if hint != "" {
				ui.Text(c, hint).FontSize(10.5).TextColor(a.pal.Text3)
			}
		})
	}

	a.sectionTitle(c, S("settings.sectionConnection"))

	field(S("settings.name"), &a.form.name, "Laptop", "")

	if managed {
		ui.Text(c, view.KindLabel(src.Kind)+" · "+src.Addr).FontSize(11).TextColor(a.pal.Text2)
	} else {
	ui.Column(c).Gap(5).Children(func() {
		ui.Text(c, S("settings.kind")).FontSize(11.5).TextColor(a.pal.Text2)
		// Short labels: five long names do not fit a 400-point column, and the
		// distinction between the two herdr transports is the transport itself,
		// not the parenthesis around it.
		kinds := []string{"Hermes", "herdr", "herdr-core", "Codex", "Claude"}
		if ui.Segmented(c, &a.form.kind, kinds...).Changed() {
			src.Kind = kindOf(a.form.kind)
		}
	})
	}

	if src.Kind == core.KindHermes {
		if !managed { field(S("settings.addr"), &a.form.addr, S("settings.addrHint"), "") }
		a.sectionTitle(c, S("settings.sectionAuth"))
		field(S("settings.token"), &a.form.token, "", S("settings.tokenHint"))
		ui.Text(c, S("settings.orAccount")).FontSize(10.5).TextColor(a.pal.Text3).
			Padding(0, 0, 2, 0)
		field(S("settings.user"), &a.form.user, "", "")
		ui.Column(c).Gap(5).Children(func() {
			ui.Text(c, S("settings.pass")).FontSize(11.5).TextColor(a.pal.Text2)
			ui.TextInput(c, &a.form.pass).Label(S("settings.pass")).Password().Grow(1)
		})
	} else if !managed {
		field(S("settings.addr"), &a.form.addr, "/run/user/1000/herdr.sock", "")
	}

	// The buttons sit with the fields they act on, left-aligned under them,
	// rather than pushed to the far right edge of the window.
	ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
		if ui.Button(c, S("settings.test")).Disabled(a.form.testing || !a.settings.Get().Enabled(src.ID)).Clicked() {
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
			if ui.Button(c, S("settings.delete")).Clicked() {
				id := src.ID
				a.confirm = confirmState{
					open: true, title: S("settings.delete"),
					body: view.SourceLabel(*src),
					onYes: func() {
						a.removeSource(id)
					},
				}
			}
		}
		ui.PrimaryButton(c, S("settings.save")).Disabled(strings.TrimSpace(a.form.name) == "").OnClick(func() {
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
	ui.Row(c).Padding(12, 14).Radius(10).Gap(10).AlignItems(ui.Center).
		Background(a.pal.Elevated).Border(1, a.pal.Hairline).Children(func() {
			ui.Text(c, a.confirm.title+": "+a.confirm.body).FontSize(12.5).TextColor(a.pal.Text).Grow(1)
			if ui.Button(c, S("settings.cancel")).Clicked() {
				a.confirm = confirmState{}
			}
			if ui.PrimaryButton(c, S("settings.delete")).Clicked() {
				fn := a.confirm.onYes
				a.confirm = confirmState{}
				if fn != nil {
					fn()
				}
			}
		})
}

// appearanceFields is the theme, language and notification controls.
func (a *App) appearanceFields(c *ui.Context) {
	s := a.settings.Get()
	ui.Box(c).Height(1).Background(a.pal.Hairline)
	ui.Text(c, S("settings.appearance")).FontSize(14).Bold().TextColor(a.pal.Text)

	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, S("settings.theme")).FontSize(11).Bold().TextColor(a.pal.Text3)
		idx := 0
		switch s.Theme {
		case "dark":
			idx = 1
		case "light":
			idx = 2
		}
		if ui.Segmented(c, &idx, S("settings.themeSystem"), S("settings.themeDark"), S("settings.themeLight")).Changed() {
			name := []string{"system", "dark", "light"}[idx]
			a.setSettings(func(st *store.Settings) { st.Theme = name })
		}
	})

	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, S("settings.language")).FontSize(11).Bold().TextColor(a.pal.Text3)
		idx := 0
		if s.Lang == "zh-Hans" {
			idx = 1
		}
		if ui.Segmented(c, &idx, "English", "中文").Changed() {
			lang := "en"
			if idx == 1 {
				lang = "zh-Hans"
			}
			a.setSettings(func(st *store.Settings) { st.Lang = lang })
		}
	})

	notify := s.Notify
	if ui.Switch(c, &notify).Changed() {
		a.setSettings(func(st *store.Settings) { st.Notify = notify })
	}
	ui.Text(c, S("settings.notifications")).FontSize(12).TextColor(a.pal.Text2)
}

// testSource probes the source in the form without saving it.
func (a *App) testSource() {
	if a.form.editing == nil || a.form.testing { return }
	if !a.settings.Get().Enabled(a.form.editing.ID) { return }
	a.form.testSeq++
	seq := a.form.testSeq
	a.form.testing = true
	a.form.testMsg = ""
	editing := a.form.editing
	src := core.Source{ID: editing.ID, Kind: kindOf(a.form.kind), Name: a.form.name, Addr: a.form.addr}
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
			if a.form.editing != editing || a.form.testSeq != seq { return }
			a.form.testing = false
			a.form.testCancel = nil
			if a.form.addr != src.Addr || a.form.name != src.Name || kindOf(a.form.kind) != src.Kind ||
				a.form.token != token || a.form.user != user || a.form.pass != pass {
				a.form.testMsg, a.form.testErr = S("source.testChanged"), true
				return
			}
			a.form.testErr = err != nil
			if err != nil { a.form.testMsg = sourceErrorText(err); return }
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
	if !a.prepareReconnect() { return }
	rollback, err := writeSourceCredentials(mygo.Secrets, src.ID, []sourceCredential{
		{"token", a.form.token}, {"user", a.form.user}, {"pass", a.form.pass},
	})
	if err != nil { a.form.err = err; a.refresh(); return }
	if err := a.settings.Save(s); err != nil {
		a.form.err = err
		if back := rollback(); back != nil { a.form.err = back }
		a.refresh()
		return
	}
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
	if !a.prepareReconnect() { return }
	if err := a.settings.Save(s); err != nil { a.form.err = err; a.refresh(); return }
	_ = mygo.Secrets.Delete(string(id) + "/token")
	a.form = settingsForm{}
	a.replaceConnections()
	a.refresh()
}

// reconnect rebuilds every connection from the settings.
func (a *App) reconnect() {
	if !a.prepareReconnect() { return }
	a.replaceConnections()
}

func (a *App) prepareReconnect() bool {
	if a.hasSel {
		text := a.composer
		if err := a.local.Update(a.selected, func(s *store.SessionLocal) { s.Draft = text }); err != nil {
			a.queueSaveError(err)
			return false
		}
	}
	for k, st := range a.local.All() {
		if len(st.Queue) == 0 || st.QueuePaused { continue }
		if err := a.local.Update(k, func(s *store.SessionLocal) { s.QueuePaused = true }); err != nil {
			a.queueSaveError(err)
			return false
		}
	}
	return true
}

func (a *App) replaceConnections() {
	a.sourceRetrying = nil
	a.findTarget = nil
	a.queueDetail = nil
	a.closeNewChat()
	if a.term != nil && a.term.original { a.closeTerminal() }
	a.queueConfirm = false
	a.closePalette()
	// Answers and especially secret fields belong to this connection only.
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
			if settings.Enabled(src.ID) { cl.Add(a.ctx, src, a.build) }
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
