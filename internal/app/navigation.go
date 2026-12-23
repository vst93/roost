package app

import (
	"fmt"
	"github.com/vst93/roost/internal/core"
)

const conversationTrailLimit = 64

type conversationTrail struct {
	keys []core. // Window-only navigation, not runtime history or a persistent activity log.
		// Repeated visits are meaningful; only consecutive identical keys collapse.
		// visited reports whether this conversation has been open in this window before.
		// It is what tells "opening" from "coming back": a conversation opened for the
		// first time starts at its newest message, and one returned to resumes where the
		// person left it.
		// open's draft save guard decides success. A failed switch changes neither
		// the history cursor nor its forward branch, and installs no delayed intent.
		SessionKey
	at        int
	traveling bool
}

func (n *conversationTrail) record(k core.SessionKey) {
	if n.traveling || k.Source == "" || k.ID == "" {
		return
	}
	if len(n.keys) > 0 && n.keys[n.at] == k {
		return
	}
	if len(n.keys) > 0 {
		n.keys = n.keys[:n.at+1]
	}
	n.keys = append(n.keys, k)
	if len(n.keys) > conversationTrailLimit {
		n.keys = append([]core.SessionKey(nil), n.keys[len(n.keys)-conversationTrailLimit:]...)
	}
	n.at = len(n.keys) - 1
}
func (n *conversationTrail) visited(k core.SessionKey) bool {
	for _, seen := range n.keys {
		if seen == k {
			return true
		}
	}
	return false
}
func (n *conversationTrail) target(delta int) (core.SessionKey, int, bool) {
	at := n.at + delta
	if (delta != -1 && delta != 1) || at < 0 || at >= len(n.keys) {
		return core.SessionKey{}, 0, false
	}
	return n.keys[at], at, true
}
func (a *App) navigationBlocked() bool {
	return a.requestPanel != nil || a.titlePanel != nil || a.paneLabelPanel != nil || a.shortcutPanel != nil || a.herdrGuide != nil || a.attachmentPreview != nil || a.screen.Peek() != ScreenChat || a.newChat.open || a.confirm.open || a.queueDetail != nil || a.queues != nil || a.drafts != nil || a.localRecovery
}
func (a *App) navigateConversation(delta int) {
	if a.navigationBlocked() {
		return
	}
	k, at, ok := a.navigation.target(delta)
	if !ok {
		return
	}
	if _, listed := a.client.Session(k); !listed {
		a.toastErr(fmt.Sprintf(S("nav.unavailable"), localSessionLabel(k)))
		return
	}
	a.navigation.traveling = true
	a.open(k)
	a.navigation.traveling = false
	if !a.hasSel.Get() || a.selected.Get() != k {
		return
	}
	a.navigation.at = at
	if a.termOpen.Get() && !a.terminalOnly() {
		a.closeTerminal()
	}
	a.refresh()
}
