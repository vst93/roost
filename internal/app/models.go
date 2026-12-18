package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type modelOptionCache struct {
	options []core.ModelOption
	err     string
	at      time.Time
}

type effortOptionCache struct {
	options []core.EffortOption
	err     string
	at      time.Time
}

const modelCacheTTL = 60 * time.Second
const effortCacheTTL = 60 * time.Second

func (a *App) modelManager(k core.SessionKey) bool {
	conn, ok := a.client.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return false
	}
	if _, ok := conn.Adapter.(adapter.ModelManager); !ok {
		return false
	}
	if sp, ok := conn.Adapter.(adapter.ModelSessionSupport); ok {
		session, ok := a.client.Session(k)
		if !ok || !sp.SupportsModels(session) {
			return false
		}
	}
	return true
}

func (a *App) effortManager(k core.SessionKey) bool {
	conn, ok := a.client.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return false
	}
	if _, ok := conn.Adapter.(adapter.EffortManager); !ok {
		return false
	}
	if sp, ok := conn.Adapter.(adapter.EffortSessionSupport); ok {
		session, ok := a.client.Session(k)
		if !ok || !sp.SupportsEfforts(session) {
			return false
		}
	}
	return true
}

// openRoutePicker opens the model and reasoning panel in the composer footer,
// the same panel the route chip opens by pointer.
func (a *App) openRoutePicker() {
	if a.routeOpen == nil {
		a.routeOpen = ui.NewSignal(false)
	}
	a.routeOpen.Set(true)
	a.refresh()
}

func (a *App) fetchModels(k core.SessionKey, open *ui.Signal[bool], options *ui.Signal[[]core.ModelOption], busy *ui.Signal[bool], errSig *ui.Signal[string]) {
	if !a.modelManager(k) {
		return
	}
	session, ok := a.client.Session(k)
	if !ok {
		return
	}
	if cached, ok := a.modelCache[k]; ok && time.Since(cached.at) < modelCacheTTL {
		options.Set(cached.options)
		errSig.Set(cached.err)
		return
	}
	busy.Set(true)
	errSig.Set("")
	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		list, err := cl.Models(ctx, session)
		errText := ""
		if err != nil {
			if adapter.IsUnsupported(err) {
				errText = ""
			} else {
				errText = err.Error()
			}
		}
		a.update(func() {
			if a.client != cl {
				return
			}
			if a.modelCache == nil {
				a.modelCache = map[core.SessionKey]modelOptionCache{}
			}
			a.modelCache[k] = modelOptionCache{options: list, err: errText, at: time.Now()}
			if open.Peek() {
				options.Set(list)
				busy.Set(false)
				errSig.Set(errText)
			}
		})
	}()
}

func (a *App) setModel(k core.SessionKey, opt core.ModelOption) {
	session, ok := a.client.Session(k)
	if !ok {
		return
	}
	cl := a.client
	name := opt.Name
	if name == "" {
		name = opt.ID
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		err := cl.SetModel(ctx, session, opt.ID)
		a.update(func() {
			if a.client != cl {
				return
			}
			if err != nil {
				a.toastErr(err.Error())
				return
			}
			if a.modelCache != nil {
				delete(a.modelCache, k)
			}
			a.toast(name)
			if a.hasSel.Get() && a.selected.Get() == k && !a.navigationBlocked() && a.capsOf(k).Has(core.CapTerminal) {
				a.openTerminal()
				return
			}
			a.refresh()
		})
	}()
}

func (a *App) fetchEfforts(k core.SessionKey, open *ui.Signal[bool], options *ui.Signal[[]core.EffortOption], busy *ui.Signal[bool], errSig *ui.Signal[string]) {
	if !a.effortManager(k) {
		return
	}
	session, ok := a.client.Session(k)
	if !ok {
		return
	}
	if cached, ok := a.effortCache[k]; ok && time.Since(cached.at) < effortCacheTTL {
		options.Set(cached.options)
		errSig.Set(cached.err)
		return
	}
	busy.Set(true)
	errSig.Set("")
	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		list, err := cl.Efforts(ctx, session)
		errText := ""
		if err != nil {
			if adapter.IsUnsupported(err) {
				errText = ""
			} else {
				errText = err.Error()
			}
		}
		a.update(func() {
			if a.client != cl {
				return
			}
			if a.effortCache == nil {
				a.effortCache = map[core.SessionKey]effortOptionCache{}
			}
			a.effortCache[k] = effortOptionCache{options: list, err: errText, at: time.Now()}
			if open.Peek() {
				options.Set(list)
				busy.Set(false)
				errSig.Set(errText)
			}
		})
	}()
}

func (a *App) setEffort(k core.SessionKey, opt core.EffortOption) {
	session, ok := a.client.Session(k)
	if !ok {
		return
	}
	cl := a.client
	label := effortOptionLabel(opt)
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		err := cl.SetEffort(ctx, session, opt.ID)
		a.update(func() {
			if a.client != cl {
				return
			}
			if err != nil {
				a.toastErr(err.Error())
				return
			}
			if a.effortCache != nil {
				delete(a.effortCache, k)
			}
			a.toast(label)
			if a.hasSel.Get() && a.selected.Get() == k && !a.navigationBlocked() && a.capsOf(k).Has(core.CapTerminal) {
				a.openTerminal()
				return
			}
			a.refresh()
		})
	}()
}

// setEffortLevel applies a depth named in a typed command or panel choice.
func (a *App) setEffortLevel(k core.SessionKey, raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if cached, ok := a.effortCache[k]; ok {
		for _, opt := range cached.options {
			if strings.EqualFold(opt.ID, raw) || strings.EqualFold(opt.Level, raw) || strings.EqualFold(opt.Name, raw) {
				a.setEffort(k, opt)
				return true
			}
		}
	}
	level := core.ParseReasoning(raw).Level
	if level == "" {
		a.toastErr(fmt.Sprintf(S("composer.effortUnknown"), raw))
		return false
	}
	a.setEffort(k, core.EffortOption{ID: level, Level: level})
	return true
}

// providerSwitchable reports whether the model picker should render provider
// groups: only agents that can move between providers, and only when the
// runtime actually names more than one. Codex stays a flat list.
func (a *App) providerSwitchable(k core.SessionKey, list []core.ModelOption) bool {
	if session, ok := a.client.Session(k); ok {
		if profile, known := core.AgentProfileFor(session.Agent); known && !profile.ProviderSwitch {
			return false
		}
	}
	providers := map[string]bool{}
	for _, opt := range list {
		if p := strings.TrimSpace(opt.Provider); p != "" {
			providers[p] = true
		}
	}
	return len(providers) > 1
}

type modelPickerKey struct {
	options string
	busy    bool
	err     string
}

func modelOptionsSignature(list []core.ModelOption) string {
	var b []byte
	for _, opt := range list {
		b = append(b, opt.ID...)
		b = append(b, '|')
		b = append(b, opt.Name...)
		b = append(b, '|')
		b = append(b, opt.Provider...)
		if opt.Current {
			b = append(b, '!')
		}
		b = append(b, ';')
	}
	return string(b)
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
				ui.Row().Style(style.Gap(Space4), style.Wrap(true), style.Width(style.Fill), style.Align(style.Center)).Children(func() {
					for _, provider := range providers {
						on := provider == filter
						chip := ui.ButtonBase().Style(style.Padding(Space4, Space8), style.MinHeight(26), style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(provider)
						if on {
							chip.Style(style.Background(a.pal.Selected))
						}
						chip.Children(func() {
							col := a.pal.Text2
							if on {
								col = a.pal.AccentText
							}
							ui.Text(provider).Style(style.FontSize(FontLabel), style.TextColor(col), style.MaxLines(1), style.SingleLine(true))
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
		ui.ScrollView().Style(style.MaxHeight(220), style.Width(style.Fill)).Children(func() {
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
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(36), style.Padding(0, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(entry.Label).Tooltip(opt.Description)
	if opt.Current {
		row.Style(style.Background(a.pal.Selected))
	}
	row.Children(func() {
		if opt.Current {
			ui.Icon(icon("check")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.AccentText), style.NoShrink(true))
		} else {
			ui.Box().Style(style.Width(12), style.Height(12), style.NoShrink(true))
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
			ui.Text(entry.Name).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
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
	box := ui.Box().Style(style.Width(26), style.Height(14), style.NoShrink(true))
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
		ui.ScrollView().Style(style.MaxHeight(170), style.Width(style.Fill)).Children(func() {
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
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(36), style.Padding(0, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label)
	if opt.Current {
		row.Style(style.Background(a.pal.Selected))
	}
	row.Children(func() {
		level := opt.Level
		if level == "" {
			level = core.ParseReasoning(opt.ID).Level
		}
		a.effortMeter(level)
		ui.Text(label).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
		if opt.Current {
			ui.Icon(icon("check")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.AccentText), style.NoShrink(true))
		}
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
