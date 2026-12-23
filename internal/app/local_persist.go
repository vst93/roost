package app

import "time"

// localSaveDelay coalesces non-critical local state (reading position, unread
// counts, debounced drafts) into one background write, so switching a page never
// waits on disk I/O and a burst of remote events does not fsync per event.
const localSaveDelay = 250 * time.Millisecond

func (a *App) scheduleLocalSave() {
	if a == nil || a.local == nil {
		return
	}
	local := a.local
	a.localSaveMu.Lock()
	if a.localSaveTimer != nil {
		a.localSaveTimer.Stop()
	}
	a.localSaveTimer = time.AfterFunc(localSaveDelay, func() {
		a.localSaveMu.Lock()
		a.localSaveTimer = nil
		a.localSaveMu.Unlock()
		_ = local.Flush()
	})
	a.localSaveMu.Unlock()
}

func (a *App) flushLocal() {
	if a == nil || a.local == nil {
		return
	}
	local := a.local
	a.localSaveMu.Lock()
	if a.localSaveTimer != nil {
		a.localSaveTimer.Stop()
		a.localSaveTimer = nil
	}
	a.localSaveMu.Unlock()
	_ = local.Flush()
}
