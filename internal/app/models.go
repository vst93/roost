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

// modelPickerEntry is one row of the model picker: either a provider section
// heading or a selectable model. Label is the accessible name, Name the visual
// model name and Sub the second line.
type modelPickerEntry struct {
	Header bool
	Text   string
	Option core.ModelOption
	Name   string
	Sub    string
	Label  string
}

// modelPickerEntries lays out a model list. With providerSwitch the rows are
// grouped under provider headings and each row names its provider; without it
// the list is flat and carries no provider dimension.
func modelPickerEntries(list []core.ModelOption, providerSwitch bool) []modelPickerEntry {
	out := make([]modelPickerEntry, 0, len(list)+2)
	lastProvider := ""
	for _, opt := range list {
		name := opt.Name
		if name == "" {
			name = opt.ID
		}
		provider := strings.TrimSpace(opt.Provider)
		if providerSwitch {
			if provider != "" && provider != lastProvider {
				lastProvider = provider
				out = append(out, modelPickerEntry{Header: true, Text: provider})
			}
			sub := ""
			if provider != "" {
				sub = provider
			}
			if opt.ID != "" && opt.ID != name {
				if sub != "" {
					sub += " · "
				}
				sub += opt.ID
			}
			label := name
			if provider != "" {
				label += " · " + provider
			}
			out = append(out, modelPickerEntry{Option: opt, Name: name, Sub: sub, Label: label})
			continue
		}
		sub := ""
		if opt.ID != "" && opt.ID != name {
			sub = opt.ID
		}
		out = append(out, modelPickerEntry{Option: opt, Name: name, Sub: sub, Label: name})
	}
	return out
}

func (a *App) modelPickerView(k core.SessionKey, open *ui.Signal[bool], options *ui.Signal[[]core.ModelOption], busy *ui.Signal[bool], errSig *ui.Signal[string]) {
	ui.DynamicOn(func() modelPickerKey {
		list := options.Get()
		return modelPickerKey{options: modelOptionsSignature(list), busy: busy.Get(), err: errSig.Get()}
	}, func(key modelPickerKey) {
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
		entries := modelPickerEntries(list, providerSwitch)
		ui.ScrollView().Style(style.MaxHeight(220), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Gap(0), style.Width(style.Fill)).Children(func() {
				for _, entry := range entries {
					if entry.Header {
						ui.Text(entry.Text).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.LetterSpacing(TrackingLabel(FontLabel)), style.TextColor(a.pal.Text3), style.Padding(Space8, Space8, Space4, Space8)).Role(ui.RoleText).Unselectable()
						continue
					}
					a.modelPickerRow(k, entry, open)
				}
			})
		})
	})
}

func (a *App) modelPickerRow(k core.SessionKey, entry modelPickerEntry, open *ui.Signal[bool]) {
	opt := entry.Option
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(32), style.Padding(0, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(entry.Label).Tooltip(opt.Description)
	if opt.Current {
		row.Style(style.Background(a.pal.Selected))
	}
	row.Children(func() {
		if opt.Current {
			ui.Icon(icon("check")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.AccentText), style.NoShrink(true))
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
			ui.Text(entry.Name).Style(style.FontSize(12), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			if entry.Sub != "" {
				ui.Text(entry.Sub).Style(style.FontSize(10), style.TextColor(a.pal.Text3), style.MaxLines(1), style.Ellipsis("…"))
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
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(32), style.Padding(0, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label)
	if opt.Current {
		row.Style(style.Background(a.pal.Selected))
	}
	row.Children(func() {
		if opt.Current {
			ui.Icon(icon("check")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.AccentText), style.NoShrink(true))
		}
		ui.Text(label).Style(style.FontSize(12), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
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
