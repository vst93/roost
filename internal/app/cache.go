package app

import (
	"fmt"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

const cacheSaveDelay = 350 * time.Millisecond

func cacheTranscriptKey(k core.SessionKey) string {
	return string(k.Source) + "\x00" + k.ID
}

func cacheTerminalKey(id terminalIdentity) string {
	return string(id.key.Source) + "\x00" + id.key.ID + "\x00" + id.workspace + "\x00" + id.tab + "\x00" + id.terminal
}

func cacheTerminalSessionPrefix(k core.SessionKey) string {
	return string(k.Source) + "\x00" + k.ID + "\x00"
}

// cacheSourceFingerprint ties cached rows to the configured connection they
// came from. Renaming a source leaves the rows valid; pointing the same source
// id at another host or transport must not show the old host's conversations.
func cacheSourceFingerprint(src core.Source) string {
	return fmt.Sprintf("%s|%s|%t|%s|%s|%s|%s|%s|%d|%s|%s|%s|%t|%s",
		src.Kind, src.Addr, src.Remote, src.ViaHub, src.Transport, src.RelayTarget,
		src.SSHHost, src.SSHUser, src.SSHPort, src.SSHRemoteAddr, src.SSHAuth,
		src.SSHKeyPath, src.SSHKeyStored, src.SSHKeyName)
}

func (a *App) cacheSource(id core.SourceID) core.Source {
	if a.settings != nil {
		for _, src := range a.settings.Get().Sources {
			if src.ID == id {
				return src
			}
		}
	}
	if a.client != nil {
		if conn, ok := a.client.Conn(id); ok {
			return conn.Source
		}
	}
	return core.Source{ID: id}
}

// seedCachedSources restores the local session lists of visible sources before
// their connections start. The first successful List replaces each list.
func (a *App) seedCachedSources(sources []core.Source) bool {
	if a.cache == nil || a.client == nil {
		return false
	}
	seeded := false
	for _, src := range sources {
		entry, ok := a.cache.SourceSessions(src.ID, cacheSourceFingerprint(src))
		if !ok || len(entry.Sessions) == 0 {
			continue
		}
		sessions := make([]core.Session, len(entry.Sessions))
		for i, session := range entry.Sessions {
			session.Source = src.ID
			sessions[i] = session
		}
		a.client.SeedSessions(src.ID, sessions)
		seeded = true
	}
	return seeded
}

// rememberSourceSessions saves one source's listing after a live list or push
// update. The cache is debounced so a burst of notices costs one disk write.
func (a *App) rememberSourceSessions(id core.SourceID) {
	if a.cache == nil || a.client == nil || id == "" {
		return
	}
	src := a.cacheSource(id)
	if a.cache.PutSourceSessions(id, cacheSourceFingerprint(src), a.client.SessionsOf(id)) {
		a.scheduleCacheSave()
	}
}

func (a *App) forgetCachedSession(k core.SessionKey) {
	delete(a.transcriptCache, k)
	if a.cache == nil {
		return
	}
	changed := a.cache.DeleteTranscript(cacheTranscriptKey(k))
	if a.cache.DeleteTerminalsForSession(cacheTerminalSessionPrefix(k)) {
		changed = true
	}
	if changed {
		a.scheduleCacheSave()
	}
}

func (a *App) rememberCachedTerminal(t *termPane) {
	if a.cache == nil || t == nil {
		return
	}
	src := a.cacheSource(t.pane.Source)
	entry := store.CacheTerminalEntry{Target: t.screen.Target, Workspace: t.screen.Workspace, Tab: t.screen.Tab, Text: t.screen.Text, ANSI: t.screen.ANSI, Truncated: t.screen.Truncated}
	if a.cache.PutTerminal(cacheTerminalKey(identityOf(t.pane)), cacheSourceFingerprint(src), entry) {
		a.scheduleCacheSave()
	}
}

func (a *App) cachedTerminal(id terminalIdentity, src core.Source) (adapter.Screen, time.Time, bool) {
	if a.cache == nil {
		return adapter.Screen{}, time.Time{}, false
	}
	entry, ok := a.cache.Terminal(cacheTerminalKey(id), cacheSourceFingerprint(src))
	if !ok {
		return adapter.Screen{}, time.Time{}, false
	}
	return adapter.Screen{Target: entry.Target, Workspace: entry.Workspace, Tab: entry.Tab, Text: entry.Text, ANSI: entry.ANSI, Truncated: entry.Truncated}, entry.At, true
}

func (a *App) dropCachedTerminalSession(k core.SessionKey) {
	if a.cache == nil {
		return
	}
	if a.cache.DeleteTerminalsForSession(cacheTerminalSessionPrefix(k)) {
		a.scheduleCacheSave()
	}
}

func (a *App) scheduleCacheSave() {
	if a.cache == nil {
		return
	}
	a.cacheSaveMu.Lock()
	if a.cacheSaveTimer != nil {
		a.cacheSaveTimer.Stop()
	}
	a.cacheSaveTimer = time.AfterFunc(cacheSaveDelay, func() {
		a.cacheSaveMu.Lock()
		a.cacheSaveTimer = nil
		a.cacheSaveMu.Unlock()
		if a.cache != nil {
			_ = a.cache.Save()
		}
	})
	a.cacheSaveMu.Unlock()
}

func (a *App) flushCache() {
	if a.cache == nil {
		return
	}
	a.cacheSaveMu.Lock()
	if a.cacheSaveTimer != nil {
		a.cacheSaveTimer.Stop()
		a.cacheSaveTimer = nil
	}
	a.cacheSaveMu.Unlock()
	_ = a.cache.Save()
}
