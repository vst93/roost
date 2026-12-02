package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

const conversationTrailLimit = 64

// Window-only navigation, not runtime history or a persistent activity log.
// Repeated visits are meaningful; only consecutive identical keys collapse.
type conversationTrail struct {
	keys      []core.SessionKey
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
func (n *conversationTrail) target(delta int) (core.SessionKey, int, bool) {
	at := n.at + delta
	if (delta != -1 && delta != 1) || at < 0 || at >= len(n.keys) {
		return core.SessionKey{}, 0, false
	}
	return n.keys[at], at, true
}
func (a *App) navigationBlocked() bool {
	return a.requestPanel != nil || a.titlePanel != nil || a.shortcutPanel != nil || a.screen != ScreenChat || a.palette.open || a.newChat.open || a.confirm.open || a.queueDetail != nil || a.queues != nil || a.drafts != nil || a.groupManager != nil || a.bookmarkPanel != nil || a.localRecovery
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
	// open's draft save guard decides success. A failed switch changes neither
	// the history cursor nor its forward branch, and installs no delayed intent.
	a.navigation.traveling = true
	a.open(k)
	a.navigation.traveling = false
	if !a.hasSel || a.selected != k {
		return
	}
	a.navigation.at = at
	// History navigation returns to the conversation, never an auxiliary shell.
	if a.term != nil && a.term.original {
		a.closeTerminal()
	}
	a.termOpen = false
	a.refresh()
}
func (a *App) conversationNavigation(c *ui.Context) {
	ui.Row(c).Gap(Space4).AlignItems(ui.Center).Children(func() {
		for _, delta := range []int{-1, 1} {
			name, label := "arrow-left", S("nav.back")
			if delta > 0 {
				name, label = "arrow-right", S("nav.forward")
			}
			_, _, ok := a.navigation.target(delta)
			if b := bareIconSquare(c, name, label, a.tapSize(28)); b.Disabled(!ok || a.navigationBlocked()).Clicked() {
				a.navigateConversation(delta)
			}
		}
	})
}
