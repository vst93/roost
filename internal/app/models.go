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

// openRoutePicker opens the model and reasoning card in the composer footer.
// With no stage it opens on the view summary; /model and /thinking pass their
// editing stage so command intent lands directly on the controls.
func (a *App) openRoutePicker(stages ...routePickerStage) {
	stage := routePickerView
	if len(stages) > 0 {
		stage = stages[0]
	}
	a.setRouteStage(stage)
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
		a.seedRouteFromModelList(k, cached.options)
		a.reconcileModelOptions(k, cached.options)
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
			a.seedRouteFromModelList(k, list)
			a.reconcileModelOptions(k, list)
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
		name = opt.ModelID
	}
	if name == "" {
		name = opt.ID
	}
	modelID, providerID := optionRouteModel(opt), optionRouteProvider(opt)
	displayProvider := strings.TrimSpace(opt.Provider)
	if displayProvider == "" {
		displayProvider = providerID
	}
	prevModel, prevProvider, prevContext := session.Model, session.Provider, session.ContextUsage
	// Reflect the choice at once so the card, footer and next opening agree
	// even before the runtime reports the new route back.
	a.applySessionFields(k, func(s *core.Session) {
		s.Model = modelID
		if displayProvider != "" {
			s.Provider = displayProvider
		}
		if !strings.EqualFold(prevModel, modelID) {
			s.ContextUsage = nil
		}
	})
	a.patchModelCacheCurrent(k, modelID, displayProvider)
	// A new model may expose a different depth capability; let the next
	// opening read the runtime's list again.
	if a.effortCache != nil && !strings.EqualFold(prevModel, modelID) {
		delete(a.effortCache, k)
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
				a.applySessionFields(k, func(s *core.Session) {
					s.Model, s.Provider, s.ContextUsage = prevModel, prevProvider, prevContext
				})
				a.patchModelCacheCurrent(k, prevModel, prevProvider)
				if a.modelCache != nil {
					delete(a.modelCache, k)
				}
				a.toastErr(err.Error())
				return
			}
			a.patchModelCacheCurrent(k, modelID, displayProvider)
			a.toast(name)
			a.refresh()
		})
	}()
}

// applySessionFields updates this window's copy of a session and redraws it.
// The runtime remains the authority: a later notice replaces these fields.
func (a *App) applySessionFields(k core.SessionKey, mutate func(*core.Session)) bool {
	s, ok := a.client.Session(k)
	if !ok {
		return false
	}
	mutate(&s)
	a.client.Apply(core.Notice{Source: k.Source, Session: k.ID, SessionInfo: &s})
	a.refresh()
	return true
}

func optionRouteModel(opt core.ModelOption) string {
	if opt.ModelID != "" {
		return opt.ModelID
	}
	return opt.ID
}

func optionRouteProvider(opt core.ModelOption) string {
	if opt.ProviderID != "" {
		return opt.ProviderID
	}
	return opt.Provider
}

// optionMatchesSession says whether the session's reported route is the one
// this model option names. A route with no model yet leaves the adapter's own
// Current reading alone.
func optionMatchesSession(opt core.ModelOption, s core.Session) bool {
	if s.Model == "" {
		return opt.Current
	}
	model := optionRouteModel(opt)
	modelOK := strings.EqualFold(s.Model, model) || strings.EqualFold(s.Model, opt.ID) ||
		(opt.Name != "" && strings.EqualFold(s.Model, opt.Name))
	if !modelOK {
		return false
	}
	provider := strings.TrimSpace(opt.Provider)
	providerID := strings.TrimSpace(opt.ProviderID)
	if provider == "" && providerID == "" {
		return true
	}
	if s.Provider == "" {
		return true
	}
	return strings.EqualFold(s.Provider, providerID) || strings.EqualFold(s.Provider, provider)
}

// seedRouteFromModelList fills a session's route from the runtime's own
// `current` model choice when no usage reading has arrived yet. It is the
// compatibility path for runtimes whose session creation reports no route but
// whose model catalog knows the current one.
func (a *App) seedRouteFromModelList(k core.SessionKey, list []core.ModelOption) {
	s, ok := a.client.Session(k)
	if !ok || s.Model != "" {
		return
	}
	for _, opt := range list {
		if !opt.Current {
			continue
		}
		model := optionRouteModel(opt)
		if model == "" {
			continue
		}
		provider := strings.TrimSpace(opt.Provider)
		if provider == "" {
			provider = strings.TrimSpace(optionRouteProvider(opt))
		}
		a.applySessionFields(k, func(s *core.Session) {
			s.Model = model
			if provider != "" {
				s.Provider = provider
			}
		})
		a.patchModelCacheCurrent(k, model, provider)
		return
	}
}

func (a *App) reconcileModelOptions(k core.SessionKey, list []core.ModelOption) {
	s, ok := a.client.Session(k)
	if !ok || s.Model == "" {
		return
	}
	for i := range list {
		list[i].Current = optionMatchesSession(list[i], s)
	}
}

func (a *App) patchModelCacheCurrent(k core.SessionKey, model, provider string) {
	if a.modelCache == nil {
		return
	}
	cached, ok := a.modelCache[k]
	if !ok {
		return
	}
	route := core.Session{Model: model, Provider: provider}
	list := append([]core.ModelOption(nil), cached.options...)
	for i := range list {
		list[i].Current = optionMatchesSession(list[i], route)
	}
	cached.options = list
	a.modelCache[k] = cached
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
		a.reconcileEffortOptions(k, cached.options)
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
			a.reconcileEffortOptions(k, list)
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
	level := opt.Level
	if level == "" {
		level = core.ParseReasoning(opt.ID).Level
	}
	if level == "" {
		level = opt.ID
	}
	raw := opt.ID
	if raw == "" {
		raw = level
	}
	prevEffort, prevRaw := session.ThinkingEffort, session.ThinkingRaw
	a.applySessionFields(k, func(s *core.Session) {
		s.ThinkingEffort, s.ThinkingRaw = level, raw
	})
	a.patchEffortCacheCurrent(k, level)
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		err := cl.SetEffort(ctx, session, opt.ID)
		a.update(func() {
			if a.client != cl {
				return
			}
			if err != nil {
				a.applySessionFields(k, func(s *core.Session) {
					s.ThinkingEffort, s.ThinkingRaw = prevEffort, prevRaw
				})
				a.patchEffortCacheCurrent(k, core.ParseReasoning(prevEffort).Level)
				if a.effortCache != nil {
					delete(a.effortCache, k)
				}
				a.toastErr(err.Error())
				return
			}
			a.patchEffortCacheCurrent(k, level)
			a.toast(label)
			a.refresh()
		})
	}()
}

// reconcileEffortOptions re-marks the depth list against the window's current
// session so a freshly fetched list and the visible route never disagree.
func (a *App) reconcileEffortOptions(k core.SessionKey, list []core.EffortOption) {
	s, ok := a.client.Session(k)
	if !ok {
		return
	}
	current := core.ParseReasoning(s.ThinkingEffort)
	if current.Level == "" {
		current = core.ParseReasoning(s.ThinkingRaw)
	}
	if current.Level == "" {
		return
	}
	for i := range list {
		level := list[i].Level
		if level == "" {
			level = core.ParseReasoning(list[i].ID).Level
		}
		list[i].Current = level == current.Level
	}
}

func (a *App) patchEffortCacheCurrent(k core.SessionKey, level string) {
	if a.effortCache == nil || level == "" {
		return
	}
	cached, ok := a.effortCache[k]
	if !ok {
		return
	}
	list := append([]core.EffortOption(nil), cached.options...)
	for i := range list {
		lv := list[i].Level
		if lv == "" {
			lv = core.ParseReasoning(list[i].ID).Level
		}
		list[i].Current = lv == level
	}
	cached.options = list
	a.effortCache[k] = cached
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
