package app

import (
	"context"
	"fmt"
	"strings"
	"time"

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
