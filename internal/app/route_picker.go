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
// default: the current model and reasoning depth as two quiet, tappable
// tiles, nothing to read through. Choosing a tile expands the card in place
// into that one editor — the model list (with its provider row when the agent
// switches providers) or the reasoning depths — and choosing a value folds it
// back to the summary, already showing the new route. /model and /thinking
// open their editor directly.

type routePickerStage int

const (
	routePickerView routePickerStage = iota
	routePickerModels
	routePickerEfforts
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
}

func (a *App) routePickerCard(panel ui.Element, k composerContextKey, open *ui.Signal[bool]) {
	c := ui.Current()
	panelW, _ := windowSize(c)
	cardW := min(float32(440), panelW-2*Space16)
	narrow := cardW < 420
	panel.Label(S("composer.routeTitle"))
	panel.Style(style.Width(cardW), style.Radius(RadiusPanel), style.Padding(Space16), style.Gap(Space12), style.Margin(0, 0, Space8, 0))
	a.popoverSurface(panel)

	hasModels := k.hasSession && a.modelManager(k.key)
	hasEffort := k.hasSession && a.effortManager(k.key)
	options := ui.NewSignalFunc([]core.ModelOption(nil), func(a, b []core.ModelOption) bool { return modelOptionsSignature(a) == modelOptionsSignature(b) })
	busy := ui.NewSignal(false)
	errSig := ui.NewSignal("")
	providerFilter := ui.NewSignal("")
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

	panel.Children(func() {
		ui.DynamicOn(func() routePickerKey {
			stage := routePickerView
			if a.routeStage != nil {
				stage = a.routeStage.Get()
			}
			return routePickerKey{
				stage: stage, model: k.model, provider: k.provider,
				depthLevel: k.effortLevel, depthRaw: k.effortRaw,
				known: k.hasContext, used: k.used, size: k.size,
				hasTokens: k.hasTokens, tokensIn: k.tokensIn, tokensOut: k.tokensOut,
				cwd: k.cwd, branch: k.branch, canModels: hasModels, canEffort: hasEffort,
			}
		}, func(key routePickerKey) {
			ui.Column().Style(style.Width(style.Fill), style.Gap(Space12)).Children(func() {
				switch key.stage {
				case routePickerModels:
					a.routePickerEditHead(S("composer.models"))
					if key.canModels {
						a.modelPickerView(k.key, open, options, busy, errSig, providerFilter)
					}
				case routePickerEfforts:
					a.routePickerEditHead(S("composer.efforts"))
					if key.canEffort {
						a.effortPickerView(k.key, open, efforts, effortBusy, effortErr)
					}
				default:
					a.routePickerSummary(k, open, key, narrow, hasModels, hasEffort, providerFilter)
				}
			})
		})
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
}

// routePickerSummary is the default face: only what the conversation runs on,
// with each tile expanding its own editor on click. Nothing here lists the
// catalogues.
func (a *App) routePickerSummary(k composerContextKey, open *ui.Signal[bool], key routePickerKey, narrow, hasModels, hasEffort bool, providerFilter *ui.Signal[string]) {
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
	case hasModels:
		modelClick = func() {
			if providerFilter != nil {
				providerFilter.Set("")
			}
			a.setRouteStage(routePickerModels)
		}
	case a.capsOf(k.key).Has(core.CapSend):
		modelClick = func() { a.openAgentModelCommand(k.key, open) }
	}
	var depthClick func()
	if hasEffort {
		depthClick = func() { a.setRouteStage(routePickerEfforts) }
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
		if modelClick != nil && !hasModels {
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
	if narrow {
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

func (a *App) routePickerEditHead(title string) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Align(style.Center)).Children(func() {
		back := ui.ButtonBase().Style(style.Width(24), style.Height(24), style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash()))).Focusable().Role(ui.RoleButton).Label(S("composer.routeBack")).Tooltip(S("composer.routeBack"))
		back.FocusRing(true)
		back.Children(func() {
			ui.Icon(icon("chevron-left")).Style(style.Width(14), style.Height(14), style.TextColor(a.pal.Text2), style.NoShrink(true))
		})
		back.OnClick(func() { a.setRouteStage(routePickerView) })
		ui.Text(title).Style(style.FontSize(FontBodySm), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text))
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

// modelPickerEntries lists the rows the picker shows. With providerSwitch and
// a chosen provider only that provider's models appear, each labelled with its
// provider; otherwise the list is flat and carries no provider dimension.
func modelPickerEntries(list []core.ModelOption, providerSwitch bool, provider string) []modelPickerEntry {
	out := make([]modelPickerEntry, 0, len(list))
	for _, opt := range list {
		name := opt.Name
		if name == "" {
			name = opt.ID
		}
		optProvider := strings.TrimSpace(opt.Provider)
		if providerSwitch && provider != "" && optProvider != provider {
			continue
		}
		sub := ""
		if opt.ID != "" && opt.ID != name {
			sub = opt.ID
		}
		label := name
		if providerSwitch && optProvider != "" {
			label += " · " + optProvider
		}
		out = append(out, modelPickerEntry{Option: opt, Name: name, Sub: sub, Label: label})
	}
	return out
}

type modelViewKey struct {
	options  string
	busy     bool
	err      string
	provider string
}

func (a *App) modelPickerView(k core.SessionKey, open *ui.Signal[bool], options *ui.Signal[[]core.ModelOption], busy *ui.Signal[bool], errSig *ui.Signal[string], providerFilter *ui.Signal[string]) {
	ui.DynamicOn(func() modelViewKey {
		list := options.Get()
		filter := ""
		if providerFilter != nil {
			filter = providerFilter.Get()
		}
		return modelViewKey{options: modelOptionsSignature(list), busy: busy.Get(), err: errSig.Get(), provider: filter}
	}, func(key modelViewKey) {
		if key.err != "" {
			ui.Column().Style(style.Gap(Space4)).Children(func() {
				ui.Text(S("composer.modelsFailed")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2))
				ui.Text(key.err).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(3))
			})
			return
		}
		list := options.Peek()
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
		providerSwitch := a.providerSwitchable(k, list)
		providers := modelProviders(list, providerSwitch)
		filter := ""
		if providerSwitch {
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
					for _, provider := range providers {
						on := provider == filter
						chip := ui.ButtonBase().Style(style.Padding(Space4, Space8), style.MinHeight(24), style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(provider)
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
							ui.Text(provider).Style(style.FontSize(FontLabel), style.FontWeight(weight), style.TextColor(col), style.MaxLines(1), style.SingleLine(true))
						})
						name := provider
						chip.OnClick(func() { providerFilter.Set(name) })
					}
				})
			}
		}
		entries := modelPickerEntries(list, providerSwitch, filter)
		if len(entries) == 0 {
			ui.Text(S("composer.modelsEmpty")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			return
		}
		ui.ScrollView().Style(style.MaxHeight(240), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Gap(0), style.Width(style.Fill)).Children(func() {
				for _, entry := range entries {
					a.modelPickerRow(k, entry, open)
				}
			})
		})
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
		row.OnClick(func() { a.setRouteStage(routePickerView) })
	} else {
		row.OnClick(func() {
			a.setRouteStage(routePickerView)
			a.setModel(k, opt)
		})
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

func (a *App) effortPickerView(k core.SessionKey, open *ui.Signal[bool], options *ui.Signal[[]core.EffortOption], busy *ui.Signal[bool], errSig *ui.Signal[string]) {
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
		list := options.Peek()
		if key.busy {
			ui.Text(S("composer.effortsLoading")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			return
		}
		if len(list) == 0 {
			ui.Text(S("composer.effortsEmpty")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			return
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			for _, opt := range list {
				a.effortPickerRow(k, opt, open)
			}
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
	})
	if opt.Current {
		row.OnClick(func() { a.setRouteStage(routePickerView) })
	} else {
		row.OnClick(func() {
			a.setRouteStage(routePickerView)
			a.setEffort(k, opt)
		})
	}
}
