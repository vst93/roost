package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"os/exec"
	"path/filepath"
	"runtime"
)

// localHistoryKinds is the history agent catalog's source-kind order. New
// agents are added to history.Agents, not to another list here.
func localHistoryKinds() []core.SourceKind {
	agents := history.Agents()
	out := make([]core.SourceKind, 0, len(agents))
	for _, agent := range agents {
		out = append(out, agent.SourceKind)
	}
	return out
}

func detectHistoryTools(home string) map[core.SourceKind]bool {
	installed := make(map[core.SourceKind]bool)
	for _, agent := range history.Agents() {
		kind, name := agent.SourceKind, agent.Executable
		if name == "" {
			name = agent.ID
		}
		candidates := []string{name}
		if filepath.IsAbs(home) {
			candidates = append(candidates, filepath.Join(home, ".local", "bin", name))
			if kind == core.KindPi {
				candidates = append(candidates, filepath.Join(home, ".pi", "agent", "bin", name))
			}
		}
		if runtime.GOOS == "darwin" {
			candidates = append(candidates, filepath.Join("/opt/homebrew/bin", name), filepath.Join("/usr/local/bin", name))
		}
		for _, path := range candidates {
			if _, err := exec.LookPath(path); err == nil {
				installed[kind] = true
				break
			}
		}
	}
	return installed
}
func defaultHistoryID(kind core.SourceKind) core.SourceID {
	return core.SourceID("local-history-" + string(kind))
}
func isLocalSource(src core.Source) bool {
	return !src.Remote && src.ViaHub == "" && src.Transport == ""
}
func defaultHistorySource(src core.Source) bool {
	return src.Kind.ReadOnly() && isLocalSource(src) && src.Addr == ""
}
func historyToolName(kind core.SourceKind) string {
	if info, ok := history.AgentBySourceKind(kind); ok && info.Label != "" {
		return info.Label
	}
	return string(kind)
}
func enabledSources(settings store.Settings, installed map[core.SourceKind]bool) []core.Source {
	var sources []core.Source
	configured := make(map[core.SourceKind]bool)
	for _, src := range settings.Sources {
		if defaultHistorySource(src) {
			configured[src.Kind] = true
			if !installed[src.Kind] || !settings.Enabled(defaultHistoryID(src.Kind)) {
				continue
			}
		}
		if settings.Enabled(src.ID) {
			sources = append(sources, src)
		}
	}
	for _, kind := range localHistoryKinds() {
		id := defaultHistoryID(kind)
		if installed[kind] && !configured[kind] && settings.Enabled(id) && !hasSource(settings.Sources, id) {
			sources = append(sources, core.Source{ID: id, Kind: kind, Name: historyToolName(kind)})
		}
	}
	return sources
}
func visibleEnabledSources(settings store.Settings, installed map[core.SourceKind]bool) []core.Source {
	all := enabledSources(settings, installed)
	out := make([]core.Source, 0, len(all))
	for _, src := range all {
		if inventoryVisibleIn(settings, inventoryOf(src.Kind)) {
			out = append(out, src)
		}
	}
	return out
}

func (a *App) syncLocalHistory() {
	wanted := make(map[core.SourceID]bool)
	for _, src := range visibleEnabledSources(a.settings.Get(), a.historyInstalled) {
		if defaultHistorySource(src) {
			wanted[src.ID] = true
			a.client.Add(a.ctx, src, a.build)
		}
	}
	for _, conn := range a.client.Conns() {
		src := conn.Source
		if defaultHistorySource(src) && !wanted[src.ID] {
			if a.hasSel.Get() && a.selected.Get().Source == src.ID {
				a.showSessionList()
				if a.loadCancel != nil {
					a.loadCancel()
					a.loadCancel = nil
				}
				a.loadSeq++
				if !a.hasSel.Get() {
					a.transcript.Set(nil)
					a.clearPreview()
				}
			}
			a.client.RemoveHistory(src.ID)
		}
	}
}
func (a *App) setHistoryAccess(kind core.SourceKind, enabled bool) {
	if !a.historyInstalled[kind] {
		return
	}
	err := a.settings.Update(func(s *store.Settings) {
		if s.Access == nil {
			s.Access = make(map[core.SourceID]store.SourceAccess)
		}
		set := func(id core.SourceID) {
			access := s.Access[id]
			access.Disabled = !enabled
			s.Access[id] = access
		}
		set(defaultHistoryID(kind))
		for _, src := range s.Sources {
			if src.Kind == kind && defaultHistorySource(src) {
				set(src.ID)
			}
		}
	})
	if err != nil {
		a.toastErr(S("history.saveFailed"))
		return
	}
	a.syncLocalHistory()
	a.refresh()
}
func (a *App) localHistoryServices() {
	a.sectionTitle(S("history.localTitle"))
	ui.Text(S("history.localHint")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
	enabled := make(map[core.SourceKind]bool)
	for _, src := range enabledSources(a.settings.Get(), a.historyInstalled) {
		if defaultHistorySource(src) {
			enabled[src.Kind] = true
		}
	}
	ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
		for _, kind := range localHistoryKinds() {
			label := historyToolName(kind)
			available := a.historyInstalled[kind]
			a.settingsSwitch(label, "", enabled[kind], !available, func(on bool) {
				a.setHistoryAccess(kind, on)
			})
		}
	})
}
