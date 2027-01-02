package app

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The route control opens a session information card. The root page is a
// read-only listing of the facts the window knows about the session — agent,
// model, provider, reasoning depth, context, last response and place. Model
// and reasoning depth are two interactive rows among them that open their own
// secondary pages; changing a provider happens in the model page through a
// compact selector instead of a wall of flat tabs. /model and /thinking open
// their page directly.

type routePickerStage int

const (
	routePickerView routePickerStage = iota
	routePickerModel
	routePickerEffort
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
	agent      string
	model      string
	provider   string
	depthLevel string
	depthRaw   string
	known      bool
	unmeasured bool
	countOnly  bool
	used       int64
	size       int64
	tokenUsage core.TokenUsage
	hasUsage   bool
	cwd        string
	branch     string
	canModels  bool
	canEffort  bool
}

func (a *App) routePickerCard(panel ui.Element, k composerContextKey, open *ui.Signal[bool]) {
	panelW, _ := windowSize()
	cardW := min(float32(440), panelW-2*Space16)
	panel.Label(S("composer.routeTitle"))
	if a.phone() {
		// A phone shows the card at the window's width: the popover anchored to
		// the footer control was a narrow card squeezed over the editor it
		// belongs to.
		cardW = panelW - 2*Space8
		panel.Style(style.Width(cardW), style.Radius(RadiusPanel), style.Padding(Space16), style.Gap(Space12), style.Margin(0, 0, Space8, 0))
	} else {
		panel.Style(style.Width(cardW), style.Radius(RadiusPanel), style.Padding(Space16), style.Gap(Space12), style.Margin(0, 0, Space8, 0))
	}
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
		ui.Watch(func() string { return modelOptionsSignature(options.Get()) }, func(sig string, _ string) {
			list := options.Peek()
			if len(list) == 0 {
				return
			}
			providers := modelProviders(list, a.providerSwitchable(k.key, list))
			if len(providers) == 0 {
				return
			}
			current := providerFilter.Peek()
			if current == allProvidersScope {
				return
			}
			for _, provider := range providers {
				if provider == current {
					return
				}
			}
			providerFilter.Set(defaultProviderFilter(list, providers))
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
		return routePickerKey{
			stage: stage, agent: k.agent, model: k.model, provider: k.provider,
			depthLevel: k.effortLevel, depthRaw: k.effortRaw,
			known: k.hasContext, unmeasured: k.contextUnmeasured, countOnly: k.contextCountOnly, used: k.used, size: k.size,
			tokenUsage: k.tokenUsage, hasUsage: k.hasUsage,
			cwd: k.cwd, branch: k.branch, canModels: hasModels, canEffort: hasEffort,
		}
	}, func(key routePickerKey) {
		ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Gap(Space12)).Children(func() {
			switch key.stage {
			case routePickerModel:
				a.routePickerPageHead(S("composer.model"), func() { a.backToDetails(providerFilter, query) })
				a.modelSearchField(query, true)
				if key.canModels {
					a.modelPickerView(k.key, open, options, busy, errSig, providerFilter, query)
					return
				}
				if a.capsOf(k.key).Has(core.CapSend) {
					a.button(S("composer.changeModelCommand")).Style(style.FontSize(12)).OnClick(func() {
						a.openAgentModelCommand(k.key, open)
					})
				}
			case routePickerEffort:
				a.routePickerPageHead(S("composer.efforts"), func() { a.setRouteStage(routePickerView) })
				if key.canEffort {
					a.effortPickerView(k.key, open, efforts, effortBusy, effortErr, 320)
				}
			default:
				a.routePickerDetails(k, open, key, hasModels, hasEffort)
			}
		})
	})
}

func (a *App) backToDetails(providerFilter, query *ui.Signal[string]) {
	if query != nil {
		query.Set("")
	}
	if providerFilter != nil {
		providerFilter.Set("")
	}
	a.setRouteStage(routePickerView)
}

// routePickerDetails is the root page: one quiet list of the session's facts.
func (a *App) routePickerDetails(k composerContextKey, open *ui.Signal[bool], key routePickerKey, hasModels, hasEffort bool) {
	modelValue := key.model
	if modelValue == "" {
		modelValue = S("composer.routeEmpty")
	}
	modelSub := ""
	if key.model == "" && key.provider == "" {
		modelSub = S("composer.routeUnset")
	}
	var modelClick func()
	switch {
	case hasModels:
		modelClick = func() {
			if key.canEffort && a.modelManager(k.key) {
				a.setRouteStage(routePickerModel)
			} else {
				a.setRouteStage(routePickerModel)
			}
		}
	case a.capsOf(k.key).Has(core.CapSend):
		modelClick = func() { a.openAgentModelCommand(k.key, open) }
	}
	depthValue := effortLabel(key.depthLevel)
	if depthValue == "" {
		depthValue = key.depthRaw
	}
	if depthValue == "" {
		depthValue = S("composer.effortUnset")
	}
	var depthClick func()
	if hasEffort {
		depthClick = func() { a.setRouteStage(routePickerEffort) }
	}
	_, h := windowSize()
	detailH := min(float32(480), max(h-200, 180))
	ui.ScrollView().Key("route-details-scroll").Style(style.Width(style.Fill), style.MaxHeight(detailH), style.Grow(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space4)).Children(func() {
			ui.Text(S("composer.routeTitle")).Style(style.FontSize(FontBodySm), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text))
			if key.agent != "" {
				a.infoRow(S("composer.agent"), agentDisplayName(key.agent), "", nil)
			}
			a.infoRow(S("composer.model"), modelValue, modelSub, modelClick)
			if key.provider != "" {
				a.infoRow(S("composer.provider"), key.provider, "", nil)
			}
			a.infoRow(S("composer.efforts"), depthValue, effortDescription(key.depthLevel), depthClick)
			if key.known && key.unmeasured {
				a.contextInfoRow(fmt.Sprintf(S("composer.contextWindowTokens"), view.Tokens(int(key.size))), "", 0, false)
			} else if key.known && key.countOnly {
				a.contextInfoRow(fmt.Sprintf(S("composer.contextUsedTokens"), view.Tokens(int(key.used))), "", 0, false)
			} else if key.known {
				fraction := float64(key.used) / float64(key.size)
				a.contextInfoRow(contextPercentText(fraction), fmt.Sprintf(S("composer.contextTokens"), view.Tokens(int(key.used)), view.Tokens(int(key.size))), fraction, true)
			} else {
				a.contextInfoRow(S("composer.contextUnavailable"), "", 0, false)
			}
			if key.hasUsage && key.tokenUsage.Total() > 0 {
				a.usageInfoRow(key.tokenUsage)
			}
			a.costInfoRow(key)
			if key.cwd != "" {
				a.infoRow(S("composer.cwd"), key.cwd, "", nil)
			}
			if key.branch != "" {
				a.infoRow(S("composer.branch"), key.branch, "", nil)
			}
		})
	})
}

// costInfoRow shows the session's spend in the model information card. The
// amount is the agent's own reported cost, or its configured model price when
// no report exists; if neither is available it says so instead of showing $0.
func (a *App) costInfoRow(key routePickerKey) {
	u := key.tokenUsage
	priced := u.CostKnown && u.CostUSD > 0
	value := S("composer.costUnavailable")
	sub := ""
	if priced {
		value = formatTokenCost(u.CostUSD)
		if !u.CostComplete {
			value += " (" + S("composer.costPartial") + ")"
		}
		sub = S("composer.costHint")
		if u.CostEstimated {
			sub = S("composer.costEstimatedHint")
		}
	}
	ui.Row().Style(style.Width(style.Fill), style.MinHeight(34), style.Padding(Space4, Space4), style.Gap(Space12), style.Align(style.Center)).Children(func() {
		ui.Text(S("composer.cost")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Width(92), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
			withTip(ui.Text(value).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…")), value)
			if sub != "" {
				ui.Text(sub).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			}
		})
	})
}

// usageSlice is one bucket of the session-wide token breakdown, with the
// colour its segment and legend dot share.
type usageSlice struct {
	label  string
	tokens int64
	color  style.Color
}

// usageSlices splits the cumulative counters into disjoint buckets. Providers
// report reasoning inside Output, so the thinking portion is taken out of
// Output before both are drawn; otherwise the bar would count it twice.
func (a *App) usageSlices(u core.TokenUsage) []usageSlice {
	var out []usageSlice
	add := func(labelKey string, tokens int64, tone int) {
		if tokens > 0 {
			out = append(out, usageSlice{label: S(labelKey), tokens: tokens, color: a.pal.ScreenTones[tone]})
		}
	}
	add("composer.usageInput", u.Input, 0)
	add("composer.usageCacheRead", u.CacheRead, 2)
	add("composer.usageCacheWrite", u.CacheWrite, 3)
	reasoning := min(u.Reasoning, u.Output)
	if reasoning < 0 {
		reasoning = 0
	}
	add("composer.usageOutput", u.Output-reasoning, 1)
	add("composer.usageReasoning", reasoning, 5)
	return out
}

func (a *App) usageBar(slices []usageSlice, total int64) ui.Element {
	summary := fmt.Sprintf(S("composer.usageExact"), view.TokensExact(int(total)))
	if len(slices) > 0 {
		lines := []string{summary}
		for _, sl := range slices {
			lines = append(lines, fmt.Sprintf("%s %s · %s", sl.label, view.TokensExact(int(sl.tokens)), contextPercentText(float64(sl.tokens)/float64(total))))
		}
		summary = strings.Join(lines, "\n")
	}
	box := withTip(ui.Box().Style(style.Width(style.Fill), style.Height(8), style.Radius(RadiusPill), style.NoShrink(true)), summary)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, a.pal.fieldFill(), r.H/2)
		if total <= 0 || len(slices) == 0 {
			return
		}
		const gap float32 = 2
		avail := r.W - gap*float32(max(len(slices)-1, 0))
		if avail <= 0 {
			avail = r.W
		}
		x := r.X
		for i, sl := range slices {
			w := avail * float32(float64(sl.tokens)/float64(total))
			if i == len(slices)-1 {
				w = r.X + r.W - x
			} else if w < 1 {
				w = 1
			}
			if maxW := r.X + r.W - x; w > maxW {
				w = maxW
			}
			if w > 0 {
				p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, sl.color, r.H/2)
			}
			x += w + gap
		}
	})
	return box
}

// usageInfoRow shows the session's cumulative consumption as a total, a
// proportional bar and a legend with each bucket's amount and share.
func (a *App) usageInfoRow(u core.TokenUsage) {
	total := u.Total()
	if total <= 0 && !u.HasUsage() {
		return
	}
	slices := a.usageSlices(u)
	ui.Row().Style(style.Width(style.Fill), style.Padding(Space4, Space4), style.Gap(Space12), style.Align(style.Start)).Children(func() {
		ui.Text(S("composer.usageTotal")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Width(92), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space8)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(Space4), style.Align(style.Center)).Children(func() {
				withTip(ui.Text(view.Tokens(int(total))).Style(style.FontSize(FontBodySm), style.FontWeight(style.Medium), style.TextColor(a.pal.Text)), fmt.Sprintf(S("composer.usageExact"), view.TokensExact(int(total))))
				ui.Text(S("composer.usageTokens")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			})
			a.usageBar(slices, total)
			ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				for _, sl := range slices {
					ui.Row().Style(style.Gap(Space4), style.Align(style.Center)).Children(func() {
						ui.Box().Style(style.Width(8), style.Height(8), style.Radius(RadiusPill), style.Background(sl.color), style.NoShrink(true))
						pct := contextPercentText(float64(sl.tokens) / float64(total))
						ui.Text(fmt.Sprintf("%s %s · %s", sl.label, view.Tokens(int(sl.tokens)), pct)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2))
					})
				}
			})
		})
	})
}

// contextInfoRow is the context row on the details page: the percentage with
// one decimal above its occupancy bar and the token count.
func (a *App) contextInfoRow(value, sub string, fraction float64, known bool) {
	ui.Row().Style(style.Width(style.Fill), style.MinHeight(52), style.Padding(Space4, Space4), style.Gap(Space12), style.Align(style.Center)).Children(func() {
		ui.Text(S("composer.context")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Width(92), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Align(style.Center)).Children(func() {
				ui.Text(value).Style(style.FontSize(FontBodySm), style.FontWeight(style.Medium), style.TextColor(a.pal.Text), style.NoShrink(true))
				if sub != "" {
					ui.Text(sub).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
			if known {
				a.contextProgressBar(fraction, true)
			}
		})
	})
}

func (a *App) infoRow(label, value, sub string, onClick func()) {
	minH := float32(34)
	if a.phone() {
		minH = TouchTarget
	}
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(minH), style.Padding(Space4, Space4), style.Gap(Space12), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition()))
	if onClick != nil {
		row = row.Focusable().Role(ui.RoleButton).Label(label + ": " + value)
		row.FocusRing(true)
		row.OnClick(onClick)
	}
	row.Children(func() {
		ui.Text(label).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Width(92), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
			withTip(ui.Text(value).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…")), value)
			if sub != "" {
				ui.Text(sub).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			}
		})
		if onClick != nil {
			ui.Icon(icon("chevron-right")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.Text3), style.NoShrink(true))
		}
	})
}

func (a *App) routePickerPageHead(title string, back func()) {
	btnSize := float32(26)
	if a.phone() {
		btnSize = TouchTarget
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Align(style.Center)).Children(func() {
		btn := withTip(ui.ButtonBase().Style(style.Width(btnSize), style.Height(btnSize), style.Radius(RadiusControl), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash()))).Focusable().Role(ui.RoleButton).Label(S("composer.routeBack")), S("composer.routeBack"))
		btn.FocusRing(true)
		btn.Children(func() {
			ui.Icon(icon("chevron-left")).Style(style.Width(14), style.Height(14), style.TextColor(a.pal.Text2), style.NoShrink(true))
		})
		btn.OnClick(back)
		ui.Text(title).Style(style.FontSize(FontBodySm), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text))
		ui.Spacer()
		a.glassIconSquare("close", S("settings.done"), btnSize).OnClick(back)
	})
}

func effortDescription(level string) string {
	switch level {
	case core.ReasoningOff, core.ReasoningMinimal, core.ReasoningLow, core.ReasoningMedium,
		core.ReasoningHigh, core.ReasoningXHigh, core.ReasoningMax:
		return S("effort.desc." + level)
	}
	return ""
}

func (a *App) modelSearchField(query *ui.Signal[string], autoFocus bool) {
	a.filterSearchField(query, S("composer.modelSearch"), S("composer.modelSearchHint"), S("composer.modelSearchClear"), autoFocus)
}

// filterSearchField is the compact search box shared by the model list and
// the provider menu. A nil signal leaves it inert.
func (a *App) filterSearchField(query *ui.Signal[string], label, hint, clearLabel string, autoFocus bool) {
	if query == nil {
		return
	}
	fieldH, clearSize := float32(34), float32(20)
	if a.phone() {
		fieldH, clearSize = TouchTarget, TouchTarget
	}
	row := ui.Row().Style(style.Width(style.Fill), style.Height(fieldH), style.Padding(0, Space8), style.Gap(Space8), style.Align(style.Center))
	focused := a.glassSearchRow(row, RadiusPill)
	row.Children(func() {
		ui.Icon(icon("search")).Style(style.Width(13), style.Height(13), style.NoShrink(true), style.TextColor(func() style.Color {
			if focused.Get() {
				return a.pal.AccentText
			}
			return a.pal.Text2
		}))
		in := a.textInput(query)
		in.Placeholder(hint).Label(label)
		in.Element = in.Element.Style(style.Height(fieldH-Space8), style.FontSize(FontBodySm), style.Padding(0), style.Grow(1), style.MinWidth(0), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Background(style.Transparent))
		in.OnFocus(focused.Set)
		if autoFocus {
			in.AutoFocus()
		}
		ui.Show(func() bool { return query.Get() != "" }, func() {
			clear := withTip(ui.ButtonBase().Style(style.Width(clearSize), style.Height(clearSize), style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash()))).Focusable().Role(ui.RoleButton).Label(clearLabel), clearLabel)
			clear.Children(func() {
				ui.Icon(icon("close")).Style(style.Width(10), style.Height(10), style.TextColor(a.pal.Text3))
			})
			clear.OnClick(func() { query.Set("") })
		})
	})
}

// openAgentModelCommand falls back to the agent's own /model command by
// putting it in the composer, instead of jumping the window into terminal mode
// just to switch a model. The person stays in the conversation and chooses
// whether to run it.
func (a *App) openAgentModelCommand(k core.SessionKey, open *ui.Signal[bool]) {
	open.Set(false)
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

// searchCompact lowercases a string and keeps only letters and digits, so a
// query like "gptx" finds "GPT X" without depending on punctuation or spacing.
func searchCompact(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isSubsequence(needle, haystack string) bool {
	if needle == "" {
		return true
	}
	i := 0
	for _, r := range haystack {
		if r == rune(needle[i]) {
			i++
			if i == len(needle) {
				return true
			}
		}
	}
	return false
}

func allTermsIn(terms []string, text string) bool {
	for _, term := range terms {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

// fuzzyQueryScore matches every word of the query in any order, either as a
// substring or as a subsequence of the punctuation-free text. Lower scores are
// better matches: exact and prefix names come before provider/id hits.
func fuzzyQueryScore(query string, name string, fields ...string) (int, bool) {
	query = strings.Join(strings.Fields(strings.ToLower(query)), " ")
	if query == "" {
		return 0, true
	}
	terms := strings.Fields(query)
	nameLower := strings.ToLower(name)
	haystack := strings.ToLower(strings.Join(append([]string{name}, fields...), " "))
	compact := searchCompact(haystack)
	for _, term := range terms {
		if strings.Contains(haystack, term) {
			continue
		}
		if compactTerm := searchCompact(term); compactTerm != "" && isSubsequence(compactTerm, compact) {
			continue
		}
		return 0, false
	}
	switch {
	case nameLower == query:
		return 0, true
	case strings.HasPrefix(nameLower, query):
		return 1, true
	case strings.Contains(nameLower, query):
		return 2, true
	case allTermsIn(terms, nameLower):
		return 3, true
	case allTermsIn(terms, haystack):
		return 4, true
	default:
		return 5, true
	}
}

func filterProviderOptions(options []string, query string, label func(string) string) []string {
	query = strings.TrimSpace(query)
	if query == "" {
		return options
	}
	type scored struct {
		value string
		score int
	}
	var hits []scored
	for _, opt := range options {
		if score, ok := fuzzyQueryScore(query, label(opt), opt); ok {
			hits = append(hits, scored{value: opt, score: score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score < hits[j].score })
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.value
	}
	return out
}

// filterModelEntries narrows and ranks entries by the query across name, id,
// provider and description. Every query word must match, in any order.
func filterModelEntries(list []modelPickerEntry, query string) []modelPickerEntry {
	if strings.TrimSpace(query) == "" {
		return list
	}
	type scored struct {
		entry modelPickerEntry
		score int
	}
	var hits []scored
	for _, entry := range list {
		score, ok := fuzzyQueryScore(query, entry.Name,
			entry.Sub, entry.Label, entry.Option.ID, entry.Option.ModelID,
			entry.Option.Provider, entry.Option.Description,
		)
		if ok {
			hits = append(hits, scored{entry: entry, score: score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score < hits[j].score })
	out := make([]modelPickerEntry, len(hits))
	for i, h := range hits {
		out[i] = h.entry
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
		providerCounts := map[string]int{}
		for _, opt := range list {
			if provider := strings.TrimSpace(opt.Provider); provider != "" {
				providerCounts[provider]++
			}
		}
		totalModels := len(list)
		trimmedQuery := strings.TrimSpace(key.query)
		filter := ""
		if providerSwitch {
			if trimmedQuery != "" {
				filter = allProvidersScope
			} else {
				filter = key.provider
				valid := filter == allProvidersScope
				for _, provider := range providers {
					if provider == filter {
						valid = true
						break
					}
				}
				if !valid {
					filter = defaultProviderFilter(list, providers)
				}
			}
			if len(providers) > 1 {
				ui.Row().Style(style.Gap(Space12), style.Align(style.Center)).Children(func() {
					ui.Text(S("composer.provider")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Width(92), style.NoShrink(true))
					a.providerSelect(providerFilter, providers, filter, trimmedQuery != "", providerCounts, totalModels)
				})
			}
		}
		entries := modelPickerEntries(list, providerSwitch, filter)
		entries = filterModelEntries(entries, trimmedQuery)
		if len(entries) == 0 {
			ui.Textf(S("composer.modelsNoMatch"), strings.TrimSpace(key.query)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			return
		}
		truncated := false
		if len(entries) > modelRenderLimit {
			entries = entries[:modelRenderLimit]
			truncated = true
		}
		_, h := windowSize()
		listH := min(float32(360), max(h-300, 160))
		ui.ScrollView().Key("model-picker-list").Style(style.Width(style.Fill), style.MaxHeight(listH), style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Gap(0), style.Width(style.Fill)).Children(func() {
				for _, entry := range entries {
					a.modelPickerRow(k, entry, open)
				}
			})
		})
		if truncated {
			ui.Textf(S("composer.modelsTruncated"), modelRenderLimit).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
		}
	})
}

// providerSelect is the compact provider control on the model page: one row
// showing the current provider and its model count; the list appears only
// when opened, searchable and scrollable for long installs instead of a wall
// of flat tabs.
func (a *App) providerSelect(providerFilter *ui.Signal[string], providers []string, effective string, searching bool, counts map[string]int, total int) {
	options := append([]string{allProvidersScope}, providers...)
	open := ui.NewSignal(false)
	providerQuery := ui.NewSignal("")
	ui.Watch(func() bool { return open.Get() }, func(v, was bool) {
		if !v && was {
			providerQuery.Set("")
		}
	})
	sel := ui.SelectBaseOpen(providerFilter, open)
	triggerH := float32(32)
	if a.phone() {
		triggerH = TouchTarget
	}
	shown := func() string {
		cur := providerFilter.Get()
		if searching || cur == "" {
			cur = effective
		}
		if cur == "" {
			cur = effective
		}
		return cur
	}
	labelFor := func(value string) string {
		if value == allProvidersScope {
			return S("composer.allProviders")
		}
		return value
	}
	countFor := func(value string) int {
		if value == allProvidersScope {
			return total
		}
		return counts[value]
	}
	sel.Trigger.Label(S("composer.provider")).Style(style.Grow(1), style.Height(triggerH), style.Padding(0, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill())).Children(func() {
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			ui.Text(func() string { return labelFor(shown()) }).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text(func() string {
				if n := countFor(shown()); n > 0 {
					return fmt.Sprint(n)
				}
				return ""
			}).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.NoShrink(true))
		})
		ui.Icon(icon("chevron-down")).Style(style.Width(10), style.Height(10), style.TextColor(a.pal.Text3), style.NoShrink(true))
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(style.MinWidth(240), style.Padding(Space8), style.Gap(Space8), style.Radius(RadiusCard), style.Overflow(style.Clip))
		a.popoverSurface(panel)
		a.filterSearchField(providerQuery, S("composer.providerSearch"), S("composer.providerSearchHint"), S("composer.providerSearchClear"), true)
		ui.DynamicOn(func() string { return providerQuery.Get() }, func(q string) {
			visible := filterProviderOptions(options, q, labelFor)
			if len(visible) == 0 {
				ui.Textf(S("composer.providersNoMatch"), strings.TrimSpace(q)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Padding(Space4, Space4))
				return
			}
			_, h := windowSize()
			ui.ScrollView().Key("provider-options").Style(style.Width(style.Fill), style.MaxHeight(min(float32(320), h/2)), style.Grow(1), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Gap(0), style.Width(style.Fill)).Children(func() {
					for _, option := range visible {
						value := option
						label := labelFor(value)
						item := sel.Item(value).Label(label).Style(style.Width(style.Fill), style.MinHeight(a.tapSize(32)), style.Padding(Space4, Space8), style.Radius(RadiusControl))
						item = a.popoverItem(item, false, value == effective)
						item.Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
								ui.Text(label).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
								if n := countFor(value); n > 0 {
									ui.Text(fmt.Sprint(n)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.NoShrink(true))
								}
							})
						})
					}
				})
			})
		})
	})
}

func (a *App) modelPickerRow(k core.SessionKey, entry modelPickerEntry, open *ui.Signal[bool]) {
	opt := entry.Option
	row := withTip(ui.Row().Style(style.Width(style.Fill), style.MinHeight(max(40, a.tapMin())), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(entry.Label), opt.Description)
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
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(max(44, a.tapMin())), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label)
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
