package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The route picker has two faces. The summary face is what a person sees by
// default: the current model and reasoning depth as two quiet, tappable tiles.
// Choosing either tile expands the card in place into one editor that holds
// both choices — the searchable model browser with its provider row on the
// left, the reasoning depths on the right — so model and depth are picked on
// one page without leaving chat. Choosing a value updates the selection in
// place; the back arrow folds the card to the summary, already showing the new
// route. /model and /thinking open the editor directly.

type routePickerStage int

const (
	routePickerView routePickerStage = iota
	routePickerEdit
)

func (a *App) setRouteStage(stage routePickerStage) {
	if a.routeStage == nil {
		a.routeStage = ui.NewSignal(stage)
	} else {
		a.routeStage.Set(stage)
	}
	a.refresh()
}

func (a *App) routePickerStageNow() routePickerStage {
	if a.routeStage == nil {
		return routePickerView
	}
	return a.routeStage.Get()
}

func (a *App) resetRoutePicker() {
	if a.routeStage != nil && a.routeStage.Peek() != routePickerView {
		a.routeStage.Set(routePickerView)
	}
}

type routePickerKey struct {
	stage      routePickerStage
	model      string
	provider   string
	depthLevel string
	depthRaw   string
	known      bool
	used       int64
	size       int64
	hasTokens  bool
	tokensIn   int
	tokensOut  int
	cwd        string
	branch     string
	canModels  bool
	canEffort  bool
	narrow     bool
}

func (a *App) routePickerCard(panel ui.Element, k composerContextKey, open *ui.Signal[bool]) {
	c := ui.Current()
	panelW, _ := windowSize(c)
	panel.Label(S("composer.routeTitle"))
	a.popoverSurface(panel)

	hasModels := k.hasSession && a.modelManager(k.key)
	hasEffort := k.hasSession && a.effortManager(k.key)
	options := ui.NewSignalFunc([]core.ModelOption(nil), func(a, b []core.ModelOption) bool { return modelOptionsSignature(a) == modelOptionsSignature(b) })
	busy := ui.NewSignal(false)
	errSig := ui.NewSignal("")
	providerFilter := ui.NewSignal("")
	query := ui.NewSignal("")
	if hasModels {
		ui.Watch(func() bool { return open.Get() }, func(v, _ bool) {
			if v {
				a.fetchModels(k.key, open, options, busy, errSig)
			}
		})
	}
	efforts := ui.NewSignalFunc([]core.EffortOption(nil), func(a, b []core.EffortOption) bool { return effortOptionsSignature(a) == effortOptionsSignature(b) })
	effortBusy := ui.NewSignal(false)
	effortErr := ui.NewSignal("")
	if hasEffort {
		ui.Watch(func() bool { return open.Get() }, func(v, _ bool) {
			if v {
				a.fetchEfforts(k.key, open, efforts, effortBusy, effortErr)
			}
		})
	}

	ui.DynamicOn(func() routePickerKey {
		stage := a.routePickerStageNow()
		editW := min(float32(520), panelW-2*Space16)
		narrow := editW < 460
		return routePickerKey{
			stage: stage, model: k.model, provider: k.provider,
			depthLevel: k.effortLevel, depthRaw: k.effortRaw,
			known: k.hasContext, used: k.used, size: k.size,
			hasTokens: k.hasTokens, tokensIn: k.tokensIn, tokensOut: k.tokensOut,
			cwd: k.cwd, branch: k.branch, canModels: hasModels, canEffort: hasEffort,
			narrow: narrow,
		}
	}, func(key routePickerKey) {
		cardW := min(float32(440), panelW-2*Space16)
		if key.stage == routePickerEdit {
			cardW = min(float32(520), panelW-2*Space16)
		}
		panel.Style(style.Width(cardW), style.Radius(RadiusPanel), style.Padding(Space16), style.Gap(Space12), style.Margin(0, 0, Space8, 0))
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space12)).Children(func() {
			if key.stage == routePickerEdit {
				a.routePickerEditor(k, open, key, options, busy, errSig, providerFilter, query, efforts, effortBusy, effortErr)
				return
			}
			a.routePickerSummary(k, open, key, hasModels, hasEffort)
		})
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space4), style.Padding(Space4, 0, 0, 0)).Children(func() {
			if k.hasContext {
				ui.Text(fmt.Sprintf(S("composer.contextTokens"), view.Tokens(int(k.used)), view.Tokens(int(k.size)))).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3)).Selectable()
			} else {
				ui.Text(S("composer.contextUnavailable")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			}
			if k.hasTokens {
				ui.Text(fmt.Sprintf(S("composer.responseTokens"), view.Tokens(k.tokensIn), view.Tokens(k.tokensOut))).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3)).Selectable()
			}
			if k.cwd != "" || k.branch != "" {
				ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Wrap(true), style.Align(style.Center)).Children(func() {
					if k.cwd != "" {
						ui.Row().Style(style.Gap(Space4), style.Align(style.Center)).Children(func() {
							ui.Icon(icon("folder")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.NoShrink(true))
							ui.Text(cwdTail(k.cwd, cardW*0.6)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…")).Tooltip(k.cwd).Selectable()
						})
					}
					if k.branch != "" {
						ui.Row().Style(style.Gap(Space4), style.Align(style.Center)).Children(func() {
							ui.Icon(icon("branch")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.NoShrink(true))
							ui.Text(k.branch).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…")).Selectable()
						})
					}
				})
			}
		})
	})
}

// routePickerSummary is the default face: only what the conversation runs on,
// with each tile expanding the editor. Nothing here lists the catalogues.
func (a *App) routePickerSummary(k composerContextKey, open *ui.Signal[bool], key routePickerKey, hasModels, hasEffort bool) {
	modelValue := key.model
	if modelValue == "" {
		modelValue = S("composer.routeEmpty")
	}
	depthValue := effortLabel(key.depthLevel)
	if depthValue == "" {
		depthValue = key.depthRaw
	}
	if depthValue == "" {
		depthValue = S("composer.effortUnset")
	}
	var modelClick func()
	switch {
	case hasModels || hasEffort:
		modelClick = func() { a.setRouteStage(routePickerEdit) }
	case a.capsOf(k.key).Has(core.CapSend):
		modelClick = func() { a.openAgentModelCommand(k.key, open) }
	}
	var depthClick func()
	if hasModels || hasEffort {
		depthClick = func() { a.setRouteStage(routePickerEdit) }
	}
	modelTile := func() {
		body := func() {
			ui.Text(modelValue).Style(style.FontSize(FontBodySm), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			if key.provider != "" {
				ui.Text(key.provider).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			} else if key.model == "" {
				ui.Text(S("composer.routeUnset")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			}
		}
		tile := a.routeSummaryTile(S("composer.model"), modelValue, modelClick, body)
		if modelClick != nil && !hasModels && !hasEffort {
			tile.Tooltip(S("composer.changeModelCommand"))
		}
	}
	depthTile := func() {
		body := func() {
			ui.Row().Style(style.Gap(Space4), style.Align(style.Center)).Children(func() {
				level := key.depthLevel
				if level == "" {
					level = core.ParseReasoning(key.depthRaw).Level
				}
				a.effortMeter(level)
				ui.Text(depthValue).Style(style.FontSize(FontBodySm), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			})
		}
		a.routeSummaryTile(S("composer.efforts"), depthValue, depthClick, body)
	}
	if key.narrow {
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
			modelTile()
			depthTile()
		})
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(Space12), style.Align(style.Stretch)).Children(func() {
		modelTile()
		depthTile()
	})
}

func (a *App) routeSummaryTile(caption, value string, onClick func(), body func()) ui.Element {
	tile := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4), style.Padding(Space8, Space12), style.Radius(RadiusCard), style.Background(a.pal.fieldFill()), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Label(caption + ": " + value)
	if onClick != nil {
		tile = tile.Focusable().Role(ui.RoleButton).Tooltip(caption + ": " + value)
		tile.FocusRing(true)
		tile.OnClick(onClick)
	} else {
		tile = tile.Role(ui.RoleText)
	}
	tile.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(func() {
				ui.Text(caption).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.LetterSpacing(TrackingLabel(FontLabel)), style.TextColor(a.pal.Text3))
				body()
			})
			if onClick != nil {
				ui.Icon(icon("chevron-right")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.Text3), style.NoShrink(true))
			}
		})
	})
	return tile
}

// routePickerEditor is the one editing page: models and reasoning depth are
// chosen together. Selecting either updates in place and stays here so both
// choices can be adjusted; the back arrow returns to the summary.
func (a *App) routePickerEditor(k composerContextKey, open *ui.Signal[bool], key routePickerKey, options *ui.Signal[[]core.ModelOption], busy *ui.Signal[bool], errSig *ui.Signal[string], providerFilter, query *ui.Signal[string], efforts *ui.Signal[[]core.EffortOption], effortBusy *ui.Signal[bool], effortErr *ui.Signal[string]) {
	back := func() {
		if query != nil {
			query.Set("")
		}
		if providerFilter != nil {
			providerFilter.Set("")
		}
		a.setRouteStage(routePickerView)
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Align(style.Center)).Children(func() {
		btn := ui.ButtonBase().Style(style.Width(24), style.Height(24), style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash()))).Focusable().Role(ui.RoleButton).Label(S("composer.routeBack")).Tooltip(S("composer.routeBack"))
		btn.FocusRing(true)
		btn.Children(func() {
			ui.Icon(icon("chevron-left")).Style(style.Width(14), style.Height(14), style.TextColor(a.pal.Text2), style.NoShrink(true))
		})
		btn.OnClick(back)
		ui.Text(S("composer.routeTitle")).Style(style.FontSize(FontBodySm), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text))
	})
	paneTitle := func(title string) {
		ui.Text(title).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.LetterSpacing(TrackingLabel(FontLabel)), style.TextColor(a.pal.Text3))
	}
	modelsPane := func() {
		if key.canModels {
			paneTitle(S("composer.models"))
			a.modelSearchField(query, !key.narrow)
			a.modelPickerView(k.key, open, options, busy, errSig, providerFilter, query)
			return
		}
		if !key.canEffort && a.capsOf(k.key).Has(core.CapSend) {
			a.button(S("composer.changeModelCommand")).Style(style.FontSize(12)).OnClick(func() {
				a.openAgentModelCommand(k.key, open)
			})
		}
	}
	effortsPane := func(wrap bool) {
		if !key.canEffort {
			return
		}
		paneTitle(S("composer.efforts"))
		a.effortPickerView(k.key, open, efforts, effortBusy, effortErr, wrap)
	}
	showModels := key.canModels || (!key.canEffort && a.capsOf(k.key).Has(core.CapSend))
	if key.narrow {
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space12)).Children(func() {
			if showModels {
				ui.Column().Style(style.Gap(Space8)).Children(modelsPane)
			}
			if key.canEffort {
				ui.Column().Style(style.Gap(Space8)).Children(func() { effortsPane(true) })
			}
		})
		return
	}
	if !key.canModels || !key.canEffort {
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space12)).Children(func() {
			if showModels {
				ui.Column().Style(style.Gap(Space8)).Children(modelsPane)
			}
			if key.canEffort {
				ui.Column().Style(style.Gap(Space8)).Children(func() { effortsPane(true) })
			}
		})
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(Space16), style.Align(style.Start)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space8)).Children(modelsPane)
		ui.Column().Style(style.Width(176), style.NoShrink(true), style.Gap(Space8)).Children(func() {
			effortsPane(false)
		})
	})
}

func (a *App) modelSearchField(query *ui.Signal[string], autoFocus bool) {
	if query == nil {
		return
	}
	row := ui.Row().Style(style.Width(style.Fill), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()))
	row.Children(func() {
		ui.Icon(icon("search")).Style(style.Width(13), style.Height(13), style.TextColor(a.pal.Text3), style.NoShrink(true))
		in := a.textInput(query)
		in.Placeholder(S("composer.modelSearchHint")).Label(S("composer.modelSearch"))
		in.Element = in.Element.Style(style.Height(30), style.FontSize(FontBodySm), style.Padding(0), style.Grow(1), style.MinWidth(0), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Background(style.Transparent))
		if autoFocus {
			in.AutoFocus()
		}
		ui.Show(func() bool { return query.Get() != "" }, func() {
			clear := ui.ButtonBase().Style(style.Width(20), style.Height(20), style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash()))).Focusable().Role(ui.RoleButton).Label(S("composer.modelSearchClear")).Tooltip(S("composer.modelSearchClear"))
			clear.Children(func() {
				ui.Icon(icon("close")).Style(style.Width(10), style.Height(10), style.TextColor(a.pal.Text3))
			})
			clear.OnClick(func() { query.Set("") })
		})
	})
}

// openAgentModelCommand sends the agent's own /model command (for an agent
// without a window model manager) or falls back to putting it in the composer.
func (a *App) openAgentModelCommand(k core.SessionKey, open *ui.Signal[bool]) {
	open.Set(false)
	if a.runRuntimeCommand(k, "model", "", "", true) {
		a.clearComposerForPicker(k)
		return
	}
	a.composer.Set("/model ")
	a.commandIndex = 0
	a.commandSuppressed = ""
	a.saveDraft()
	a.composerFocus.Set(true)
	a.refresh()
}

// modelPickerEntry is one selectable model row: Option is what switches, Name
// the visual model name, Sub its second line and Label the accessible name
// (which carries the provider when providers are in play).
type modelPickerEntry struct {
	Option core.ModelOption
	Name   string
	Sub    string
	Label  string
}

// modelProviders lists the distinct providers in list order when the picker
// renders a provider choice. A single-provider or non-switching agent gets
// none.
func modelProviders(list []core.ModelOption, providerSwitch bool) []string {
	if !providerSwitch {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, opt := range list {
		provider := strings.TrimSpace(opt.Provider)
		if provider == "" || seen[provider] {
			continue
		}
		seen[provider] = true
		out = append(out, provider)
	}
	return out
}

// defaultProviderFilter selects the provider the picker opens on: the current
// model's provider, else the first one.
func defaultProviderFilter(list []core.ModelOption, providers []string) string {
	if len(providers) == 0 {
		return ""
	}
	for _, opt := range list {
		if opt.Current {
			if provider := strings.TrimSpace(opt.Provider); provider != "" {
				return provider
			}
		}
	}
	return providers[0]
}

const allProvidersScope = "*"

// modelPickerEntries lists the rows the picker shows. With providerSwitch and
// a chosen provider only that provider's models appear, each labelled with its
// provider; the all-providers scope ("*") or a non-switching agent shows every
// model. Without providers the list is flat and carries no provider dimension.
func modelPickerEntries(list []core.ModelOption, providerSwitch bool, provider string) []modelPickerEntry {
	out := make([]modelPickerEntry, 0, len(list))
	showAll := provider == allProvidersScope
	for _, opt := range list {
		name := opt.Name
		if name == "" {
			name = opt.ID
		}
		optProvider := strings.TrimSpace(opt.Provider)
		if providerSwitch && !showAll && provider != "" && optProvider != provider {
			continue
		}
		sub := ""
		if opt.ID != "" && opt.ID != name {
			sub = opt.ID
		}
		if showAll && optProvider != "" {
			if sub != "" {
				sub = optProvider + " · " + sub
			} else {
				sub = optProvider
			}
		}
		label := name
		if providerSwitch && optProvider != "" {
			label += " · " + optProvider
		}
		out = append(out, modelPickerEntry{Option: opt, Name: name, Sub: sub, Label: label})
	}
	return out
}

// filterModelEntries narrows the list to entries whose name, id, provider or
// description contain the query, case-insensitively.
func filterModelEntries(list []modelPickerEntry, query string) []modelPickerEntry {
	query = strings.Join(strings.Fields(strings.ToLower(query)), " ")
	if query == "" {
		return list
	}
	out := make([]modelPickerEntry, 0, len(list))
	for _, entry := range list {
		haystack := strings.ToLower(strings.Join([]string{
			entry.Name, entry.Sub, entry.Label, entry.Option.ID,
			entry.Option.ModelID, entry.Option.Provider, entry.Option.Description,
		}, " "))
		if strings.Contains(haystack, query) {
			out = append(out, entry)
		}
	}
	return out
}

type modelViewKey struct {
	options  string
	busy     bool
	err      string
	provider string
	query    string
}

const modelRenderLimit = 200

func (a *App) modelPickerView(k core.SessionKey, open *ui.Signal[bool], options *ui.Signal[[]core.ModelOption], busy *ui.Signal[bool], errSig *ui.Signal[string], providerFilter, query *ui.Signal[string]) {
	ui.DynamicOn(func() modelViewKey {
		list := options.Get()
		filter, q := "", ""
		if providerFilter != nil {
			filter = providerFilter.Get()
		}
		if query != nil {
			q = query.Get()
		}
		return modelViewKey{options: modelOptionsSignature(list), busy: busy.Get(), err: errSig.Get(), provider: filter, query: q}
	}, func(key modelViewKey) {
		if key.err != "" {
			ui.Column().Style(style.Gap(Space4)).Children(func() {
				ui.Text(S("composer.modelsFailed")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2))
				ui.Text(key.err).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(3))
			})
			return
		}
		list := append([]core.ModelOption(nil), options.Peek()...)
		if key.busy {
			ui.Text(S("composer.modelsLoading")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			return
		}
		if len(list) == 0 {
			ui.Column().Style(style.Gap(Space8)).Children(func() {
				ui.Text(S("composer.modelsEmpty")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
				if a.capsOf(k).Has(core.CapSend) {
					a.button(S("composer.changeModelCommand")).Style(style.FontSize(12)).OnClick(func() {
						a.openAgentModelCommand(k, open)
					})
				}
			})
			return
		}
		a.reconcileModelOptions(k, list)
		providerSwitch := a.providerSwitchable(k, list)
		providers := modelProviders(list, providerSwitch)
		trimmedQuery := strings.TrimSpace(key.query)
		filter := ""
		if providerSwitch {
			if trimmedQuery != "" {
				// Search spans every provider; the provider row returns when the
				// query is cleared.
				filter = allProvidersScope
			} else {
				filter = key.provider
				valid := false
				for _, provider := range providers {
					if provider == filter {
						valid = true
						break
					}
				}
				if !valid {
					filter = defaultProviderFilter(list, providers)
				}
				if len(providers) > 1 {
					ui.Row().Style(style.Gap(Space4), style.Wrap(true), style.Width(style.Fill), style.Align(style.Center), style.Padding(Space4), style.Radius(RadiusCard), style.Background(a.pal.lensTrough())).Children(func() {
						for _, provider := range append([]string{allProvidersScope}, providers...) {
							now := provider
							on := now == filter
							label := now
							if now == allProvidersScope {
								label = S("composer.allProviders")
							}
							chip := ui.ButtonBase().Style(style.Padding(Space4, Space8), style.MinHeight(24), style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label)
							if on {
								chip.Material(a.pal.chosenRow())
							}
							chip.Children(func() {
								col := a.pal.Text2
								weight := style.Regular
								if on {
									col = a.pal.Text
									weight = style.Semibold
								}
								ui.Text(label).Style(style.FontSize(FontLabel), style.FontWeight(weight), style.TextColor(col), style.MaxLines(1), style.SingleLine(true))
							})
							chip.OnClick(func() { providerFilter.Set(now) })
						}
					})
				}
			}
		}
		entries := modelPickerEntries(list, providerSwitch, filter)
		entries = filterModelEntries(entries, trimmedQuery)
		if len(entries) == 0 {
			ui.Text(fmt.Sprintf(S("composer.modelsNoMatch"), strings.TrimSpace(key.query))).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			return
		}
		truncated := false
		if len(entries) > modelRenderLimit {
			entries = entries[:modelRenderLimit]
			truncated = true
		}
		ui.ScrollView().Style(style.MaxHeight(240), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Gap(0), style.Width(style.Fill)).Children(func() {
				for _, entry := range entries {
					a.modelPickerRow(k, entry, open)
				}
			})
		})
		if truncated {
			ui.Text(fmt.Sprintf(S("composer.modelsTruncated"), modelRenderLimit)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
		}
	})
}

func (a *App) modelPickerRow(k core.SessionKey, entry modelPickerEntry, open *ui.Signal[bool]) {
	opt := entry.Option
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(38), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl)).Focusable().Role(ui.RoleButton).Label(entry.Label).Tooltip(opt.Description)
	row = a.popoverItem(row, false, opt.Current)
	row.Children(func() {
		if opt.Current {
			ui.Icon(icon("check")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.AccentText), style.NoShrink(true))
		} else {
			ui.Box().Style(style.Width(12), style.Height(12), style.NoShrink(true))
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
			ui.Text(entry.Name).Style(style.FontSize(FontBodySm), style.FontWeight(style.Medium), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			if entry.Sub != "" {
				ui.Text(entry.Sub).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			}
		})
	})
	if opt.Current {
		row.OnClick(func() {})
	} else {
		row.OnClick(func() { a.setModel(k, opt) })
	}
}

type effortPickerKey struct {
	options string
	busy    bool
	err     string
}

func effortOptionsSignature(list []core.EffortOption) string {
	var b []byte
	for _, opt := range list {
		b = append(b, opt.ID...)
		b = append(b, '|')
		b = append(b, opt.Level...)
		b = append(b, '|')
		b = append(b, opt.Name...)
		if opt.Current {
			b = append(b, '!')
		}
		b = append(b, ';')
	}
	return string(b)
}

func effortOptionLabel(opt core.EffortOption) string {
	if opt.Level != "" {
		if label := effortLabel(opt.Level); label != "" {
			return label
		}
	}
	if opt.Name != "" {
		return opt.Name
	}
	return opt.ID
}

var effortLevelOrder = []string{
	core.ReasoningOff, core.ReasoningMinimal, core.ReasoningLow,
	core.ReasoningMedium, core.ReasoningHigh, core.ReasoningXHigh, core.ReasoningMax,
}

// effortSteps maps a normalized reasoning level to how many of the meter's six
// bars are lit: off lights none, max lights all six.
func effortSteps(level string) int {
	if level == "" {
		level = core.ParseReasoning(level).Level
	}
	for i, candidate := range effortLevelOrder {
		if candidate == level {
			return i
		}
	}
	return 0
}

// effortMeter draws the depth as six ascending bars, lit up to the level.
func (a *App) effortMeter(level string) ui.Element {
	steps := effortSteps(level)
	box := ui.Box().Style(style.Width(24), style.Height(14), style.NoShrink(true))
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		const bars = 6
		dim := a.pal.Text3.Alpha(.26)
		for i := 0; i < bars; i++ {
			h := float32(4 + i*2)
			col := dim
			if i < steps {
				col = a.pal.AccentText
			}
			p.Fill(ui.Rect{X: r.X + float32(i)*4, Y: r.Y + r.H - h, W: 2.5, H: h}, col, 1)
		}
	})
	return box
}

func (a *App) effortPickerView(k core.SessionKey, open *ui.Signal[bool], options *ui.Signal[[]core.EffortOption], busy *ui.Signal[bool], errSig *ui.Signal[string], wrap bool) {
	ui.DynamicOn(func() effortPickerKey {
		list := options.Get()
		return effortPickerKey{options: effortOptionsSignature(list), busy: busy.Get(), err: errSig.Get()}
	}, func(key effortPickerKey) {
		if key.err != "" {
			ui.Column().Style(style.Gap(Space4)).Children(func() {
				ui.Text(S("composer.effortsFailed")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2))
				ui.Text(key.err).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(3))
			})
			return
		}
		list := append([]core.EffortOption(nil), options.Peek()...)
		a.reconcileEffortOptions(k, list)
		if key.busy {
			ui.Text(S("composer.effortsLoading")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			return
		}
		if len(list) == 0 {
			ui.Text(S("composer.effortsEmpty")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			return
		}
		if wrap {
			ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				for _, opt := range list {
					a.effortPickerRow(k, opt, open)
				}
			})
			return
		}
		ui.ScrollView().Style(style.MaxHeight(240), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Gap(0), style.Width(style.Fill)).Children(func() {
				for _, opt := range list {
					a.effortPickerRow(k, opt, open)
				}
			})
		})
	})
}

func (a *App) effortPickerRow(k core.SessionKey, opt core.EffortOption, open *ui.Signal[bool]) {
	label := effortOptionLabel(opt)
	row := ui.Row().Style(style.MinHeight(34), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl)).Focusable().Role(ui.RoleButton).Label(label)
	row = a.popoverItem(row, false, opt.Current)
	row.Children(func() {
		level := opt.Level
		if level == "" {
			level = core.ParseReasoning(opt.ID).Level
		}
		a.effortMeter(level)
		weight := style.Regular
		if opt.Current {
			weight = style.Semibold
		}
		ui.Text(label).Style(style.FontSize(FontBodySm), style.FontWeight(weight), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true))
		if opt.Current {
			ui.Icon(icon("check")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.AccentText), style.NoShrink(true))
		}
	})
	if opt.Current {
		row.OnClick(func() {})
	} else {
		row.OnClick(func() { a.setEffort(k, opt) })
	}
}
