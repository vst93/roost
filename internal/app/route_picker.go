package app

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The route picker is the card behind the composer's route control and the
// /model and /thinking commands. It is composed of a heading that names the
// current model, a body of two panes on desktop — models on the left, reasoning
// depth on the right — and one quiet meta footer for facts that are not
// choices. Nothing inside it is a labelled form field and no section is a card
// inside the card.

func (a *App) routePickerCard(panel ui.Element, k composerContextKey, open *ui.Signal[bool]) {
	c := ui.Current()
	panelW, _ := windowSize(c)
	cardW := min(float32(480), panelW-2*Space16)
	narrow := cardW < 420
	panel.Label(S("composer.routeTitle"))
	panel.Style(style.Width(cardW), style.Radius(RadiusPanel), style.Padding(Space16), style.Gap(Space12), style.Margin(0, 0, Space8, 0))
	a.popoverSurface(panel)

	depth := effortLabel(k.effortLevel)
	if depth == "" {
		depth = k.effortRaw
	}
	heading := k.model
	if heading == "" {
		heading = S("composer.routeEmpty")
	}
	parts := make([]string, 0, 2)
	if k.provider != "" {
		parts = append(parts, k.provider)
	}
	if depth != "" {
		parts = append(parts, depth)
	}
	if len(parts) == 0 && k.model == "" {
		parts = append(parts, S("composer.routeUnset"))
	}
	known := k.hasContext
	fraction := float64(0)
	percent := ""
	if known {
		fraction = float64(k.used) / float64(k.size)
		percent = fmt.Sprintf("%g%%", math.Round(fraction*100))
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(Space12), style.Align(style.Start)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
			ui.Text(heading).Style(style.FontSize(FontBody), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…")).Selectable()
			if len(parts) > 0 {
				ui.Text(strings.Join(parts, " · ")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…")).Selectable()
			}
		})
		if known {
			ui.Row().Style(style.NoShrink(true), style.Gap(Space4), style.Align(style.Center), style.Padding(Space4, 0, 0, 0)).Children(func() {
				a.contextRing(fraction, known)
				ui.Text(percent).Style(style.FontSize(FontLabel), style.TextColor(a.pal.contextInk(fraction))).Unselectable()
			})
		}
	})

	hasModels := k.hasSession && a.modelManager(k.key)
	hasEffort := k.hasSession && a.effortManager(k.key)
	if k.hasSession {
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
		modelsPane := func() {
			if hasModels {
				a.modelPickerView(k.key, open, options, busy, errSig, providerFilter)
				return
			}
			if a.capsOf(k.key).Has(core.CapSend) {
				a.button(S("composer.changeModelCommand")).Style(style.FontSize(12)).OnClick(func() {
					open.Set(false)
					if a.runRuntimeCommand(k.key, "model", "", "", true) {
						a.clearComposerForPicker(k.key)
						return
					}
					a.composer.Set("/model ")
					a.commandIndex = 0
					a.commandSuppressed = ""
					a.saveDraft()
					a.composerFocus.Set(true)
					a.refresh()
				})
			}
		}
		effortsPane := func() {
			a.effortPickerView(k.key, open, efforts, effortBusy, effortErr)
		}
		paneTitle := func(title string) {
			ui.Text(title).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.LetterSpacing(TrackingLabel(FontLabel)), style.TextColor(a.pal.Text3))
		}
		switch {
		case hasModels && hasEffort && !narrow:
			ui.Row().Style(style.Width(style.Fill), style.Gap(Space16), style.Align(style.Start)).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space8)).Children(func() {
					paneTitle(S("composer.models"))
					modelsPane()
				})
				ui.Column().Style(style.Width(176), style.NoShrink(true), style.Gap(Space8)).Children(func() {
					paneTitle(S("composer.efforts"))
					effortsPane()
				})
			})
		case hasModels || hasEffort:
			ui.Column().Style(style.Width(style.Fill), style.Gap(Space12)).Children(func() {
				if hasModels || a.capsOf(k.key).Has(core.CapSend) {
					ui.Column().Style(style.Gap(Space8)).Children(func() {
						paneTitle(S("composer.models"))
						modelsPane()
					})
				}
				if hasEffort {
					ui.Column().Style(style.Gap(Space8)).Children(func() {
						paneTitle(S("composer.efforts"))
						effortsPane()
					})
				}
			})
		}
	}

	// One quiet footer for facts that are not choices.
	ui.Column().Style(style.Width(style.Fill), style.Gap(Space4), style.Padding(Space4, 0, 0, 0)).Children(func() {
		if known {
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
			ui.Text(S("composer.modelsEmpty")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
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
		ui.ScrollView().Style(style.MaxHeight(232), style.Width(style.Fill)).Children(func() {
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
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(40), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl)).Focusable().Role(ui.RoleButton).Label(entry.Label).Tooltip(opt.Description)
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
		row.OnClick(func() { open.Set(false) })
	} else {
		row.OnClick(func() {
			open.Set(false)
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
		ui.ScrollView().Style(style.MaxHeight(232), style.Width(style.Fill)).Children(func() {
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
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(32), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl)).Focusable().Role(ui.RoleButton).Label(label)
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
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(weight), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
	})
	if opt.Current {
		row.OnClick(func() { open.Set(false) })
	} else {
		row.OnClick(func() {
			open.Set(false)
			a.setEffort(k, opt)
		})
	}
}
