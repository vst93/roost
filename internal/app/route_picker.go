package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The route picker has two faces. The summary is compact and read-only: the
// current model and reasoning depth sit beside one another with a quiet change
// affordance. Choosing either opens one editor that holds both choices — the
// searchable model browser on the left, the reasoning depths on the right — so
// the route is adjusted on one page. Values update in place; Done (or the back
// arrow) returns to the summary, already showing the new route. /model and
// /thinking open the editor directly.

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
		editW := min(float32(600), panelW-2*Space16)
		narrow := editW < 520
		return routePickerKey{
			stage: stage, model: k.model, provider: k.provider,
			depthLevel: k.effortLevel, depthRaw: k.effortRaw,
			known: k.hasContext, used: k.used, size: k.size,
			hasTokens: k.hasTokens, tokensIn: k.tokensIn, tokensOut: k.tokensOut,
			cwd: k.cwd, branch: k.branch, canModels: hasModels, canEffort: hasEffort,
			narrow: narrow,
		}
	}, func(key routePickerKey) {
		cardW := min(float32(420), panelW-2*Space16)
		if key.stage == routePickerEdit {
			cardW = min(float32(600), panelW-2*Space16)
		}
		panel.Style(style.Width(cardW), style.Radius(RadiusPanel), style.Padding(Space16), style.Gap(Space12), style.Margin(0, 0, Space8, 0))
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space12)).Children(func() {
			if key.stage == routePickerEdit {
				a.routePickerEditor(k, open, key, options, busy, errSig, providerFilter, query, efforts, effortBusy, effortErr)
				return
			}
			a.routePickerSummary(k, open, key, hasModels, hasEffort)
		})
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(a.pal.Stroke))
		ui.Row().Style(style.Width(style.Fill), style.Gap(Space12), style.Align(style.Start)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(func() {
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
								ui.Text(cwdTail(k.cwd, cardW*0.55)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…")).Tooltip(k.cwd).Selectable()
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
	})
}

// routePickerSummary is the compact read-only face. Two fields sit side by side
// (stacked on a narrow window) with their values and a change chevron; no
// catalogues are listed here.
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
	var onClick func()
	switch {
	case hasModels || hasEffort:
		onClick = func() { a.setRouteStage(routePickerEdit) }
	case a.capsOf(k.key).Has(core.CapSend):
		onClick = func() { a.openAgentModelCommand(k.key, open) }
	}
	modelTile := func() {
		a.routeSummaryField(S("composer.model"), modelValue, key.provider, onClick)
	}
	depthTile := func() {
		a.routeSummaryField(S("composer.efforts"), depthValue, effortDescription(key.depthLevel), onClick)
	}
	if key.narrow {
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
			modelTile()
			depthTile()
		})
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(0), style.Align(style.Stretch)).Children(func() {
		modelTile()
		ui.Box().Style(style.Width(1), style.AlignSelf(style.Stretch), style.Background(a.pal.Stroke))
		depthTile()
	})
}

func (a *App) routeSummaryField(caption, value, sub string, onClick func()) ui.Element {
	field := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4), style.Padding(Space8, Space12), style.Radius(RadiusCard), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Label(caption + ": " + value)
	if onClick != nil {
		field = field.Focusable().Role(ui.RoleButton).Tooltip(caption + ": " + value)
		field.FocusRing(true)
		field.OnClick(onClick)
	} else {
		field = field.Role(ui.RoleText)
	}
	field.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Align(style.Start)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(func() {
				ui.Text(caption).Style(style.FontSize(FontLabel), style.FontWeight(style.Semibold), style.LetterSpacing(TrackingLabel(FontLabel)), style.TextColor(a.pal.Text3))
				ui.Text(value).Style(style.FontSize(FontBodySm), style.FontWeight(style.Medium), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
				if sub != "" {
					ui.Text(sub).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
			if onClick != nil {
				ui.Icon(icon("chevron-right")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.Text3), style.NoShrink(true), style.Padding(Space4, 0, 0, 0))
			}
		})
	})
	return field
}

func effortDescription(level string) string {
	switch level {
	case core.ReasoningOff, core.ReasoningMinimal, core.ReasoningLow, core.ReasoningMedium,
		core.ReasoningHigh, core.ReasoningXHigh, core.ReasoningMax:
		return S("effort.desc." + level)
	}
	return ""
}

// routePickerEditor is the one editing page. The model browser (searchable,
// scoped by provider tabs, all models when the query is present) and the
// reasoning depths are both on this page; choices update in place, and Done
// folds back to the summary.
func (a *App) routePickerEditor(k composerContextKey, open *ui.Signal[bool], key routePickerKey, options *ui.Signal[[]core.ModelOption], busy *ui.Signal[bool], errSig *ui.Signal[string], providerFilter, query *ui.Signal[string], efforts *ui.Signal[[]core.EffortOption], effortBusy *ui.Signal[bool], effortErr *ui.Signal[string]) {
	done := func() {
		if query != nil {
			query.Set("")
		}
		if providerFilter != nil {
			providerFilter.Set("")
		}
		a.setRouteStage(routePickerView)
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Align(style.Center)).Children(func() {
		back := ui.ButtonBase().Style(style.Width(26), style.Height(26), style.Radius(RadiusControl), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash()))).Focusable().Role(ui.RoleButton).Label(S("composer.routeBack")).Tooltip(S("composer.routeBack"))
		back.FocusRing(true)
		back.Children(func() {
			ui.Icon(icon("chevron-left")).Style(style.Width(14), style.Height(14), style.TextColor(a.pal.Text2), style.NoShrink(true))
		})
		back.OnClick(done)
		ui.Text(S("composer.routeTitle")).Style(style.FontSize(FontBodySm), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text))
		ui.Spacer()
		a.button(S("settings.done")).Style(style.FontSize(FontLabel), style.MinHeight(26)).OnClick(done)
	})
	sectionTitle := func(title string) {
		ui.Text(title).Style(style.FontSize(FontLabel), style.FontWeight(style.Semibold), style.LetterSpacing(TrackingLabel(FontLabel)), style.TextColor(a.pal.Text3))
	}
	modelsPane := func() {
		if key.canModels {
			sectionTitle(S("composer.models"))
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
	effortsPane := func() {
		if !key.canEffort {
			return
		}
		sectionTitle(S("composer.efforts"))
		a.effortPickerView(k.key, open, efforts, effortBusy, effortErr, 320)
	}
	showModels := key.canModels || (!key.canEffort && a.capsOf(k.key).Has(core.CapSend))
	if key.narrow {
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space16)).Children(func() {
			if showModels {
				ui.Column().Style(style.Gap(Space8)).Children(modelsPane)
			}
			if key.canEffort {
				ui.Column().Style(style.Gap(Space8)).Children(effortsPane)
			}
		})
		return
	}
	if !key.canModels || !key.canEffort {
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space16)).Children(func() {
			if showModels {
				ui.Column().Style(style.Gap(Space8)).Children(modelsPane)
			}
			if key.canEffort {
				ui.Column().Style(style.Gap(Space8)).Children(effortsPane)
			}
		})
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(Space24), style.Align(style.Start)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space8)).Children(modelsPane)
		ui.Column().Style(style.Width(200), style.NoShrink(true), style.Gap(Space8)).Children(effortsPane)
	})
}

func (a *App) modelSearchField(query *ui.Signal[string], autoFocus bool) {
	if query == nil {
		return
	}
	row := ui.Row().Style(style.Width(style.Fill), style.Height(34), style.Padding(0, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()))
	row.Children(func() {
		ui.Icon(icon("search")).Style(style.Width(13), style.Height(13), style.TextColor(a.pal.Text3), style.NoShrink(true))
		in := a.textInput(query)
		in.Placeholder(S("composer.modelSearchHint")).Label(S("composer.modelSearch"))
		in.Element = in.Element.Style(style.Height(30), style.FontSize(FontBodySm), style.Padding(0), style.Grow(1), style.MinWidth(0), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Background(style.Transparent))
		if autoFocus {
			in.AutoFocus()
		}
		ui.Show(func() bool { return query.Get() != "" }, func() {
			clear := ui.ButtonBase().Style(style.Width(20), style.Height(20), style.Radius(RadiusControl), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash()))).Focusable().Role(ui.RoleButton).Label(S("composer.modelSearchClear")).Tooltip(S("composer.modelSearchClear"))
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
				// Searching spans every provider; provider tabs return when the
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
					ui.Row().Style(style.Gap(Space16), style.Wrap(true), style.Width(style.Fill), style.Align(style.Center)).Children(func() {
						for _, provider := range append([]string{allProvidersScope}, providers...) {
							now := provider
							on := now == filter
							label := now
							if now == allProvidersScope {
								label = S("composer.allProviders")
							}
							tab := ui.ButtonBase().Style(style.Padding(Space4, 0), style.MinHeight(24), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label)
							tab.Children(func() {
								col := a.pal.Text3
								weight := style.Regular
								if on {
									col = a.pal.Text
									weight = style.Semibold
								}
								ui.Text(label).Style(style.FontSize(FontBodySm), style.FontWeight(weight), style.TextColor(col), style.MaxLines(1), style.SingleLine(true))
							})
							tab.OnClick(func() { providerFilter.Set(now) })
						}
					})
				}
			}
		}
		entries := modelPickerEntries(list, providerSwitch, filter)
		entries = filterModelEntries(entries, trimmedQuery)
		if len(entries) == 0 {
			ui.Text(fmt.Sprintf(S("composer.modelsNoMatch"), strings.TrimSpace(key.query))).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3)).Style(style.Padding(Space8, 0))
			return
		}
		truncated := false
		if len(entries) > modelRenderLimit {
			entries = entries[:modelRenderLimit]
			truncated = true
		}
		ui.ScrollView().Style(style.MaxHeight(280), style.Width(style.Fill)).Children(func() {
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
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(40), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(entry.Label).Tooltip(opt.Description)
	if opt.Current {
		row.Style(style.Background(a.pal.Selected))
	}
	row.Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
			ui.Text(entry.Name).Style(style.FontSize(FontBodySm), style.FontWeight(style.Medium), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			if entry.Sub != "" {
				ui.Text(entry.Sub).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			}
		})
		if opt.Current {
			ui.Icon(icon("check")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.AccentText), style.NoShrink(true))
		}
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

func (a *App) effortPickerView(k core.SessionKey, open *ui.Signal[bool], options *ui.Signal[[]core.EffortOption], busy *ui.Signal[bool], errSig *ui.Signal[string], maxHeight float32) {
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
		ui.ScrollView().Style(style.MaxHeight(maxHeight), style.Width(style.Fill)).Children(func() {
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
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(44), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label)
	if opt.Current {
		row.Style(style.Background(a.pal.Selected))
	}
	row.Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
			weight := style.Regular
			if opt.Current {
				weight = style.Semibold
			}
			ui.Text(label).Style(style.FontSize(FontBodySm), style.FontWeight(weight), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			if desc := effortDescription(opt.Level); desc != "" {
				ui.Text(desc).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			}
		})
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
