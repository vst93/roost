package app

import (
	"github.com/vst93/roost/internal/core"
	"reflect"
)

func (a *App) shouldRevealRequest(ask core.Ask) bool {
	return a.requestReveal != nil && a.hasSel.Peek() && a.selected.Peek() == requestSession(ask) && !a.termOpen.Peek() && !a.navigationBlocked() && reflect.DeepEqual(*a.requestReveal, ask)
}
func (a *App) expireRequestReveal(start *core.Ask) {
	if a.requestReveal == start {
		a.requestReveal = nil
	}
}

// Called in the card's render pass, before layout. This is an immediate local
// navigation intent, not a pending history-read callback or an answer focus.
// Defer this at the start of View. Consume the intent even if its card vanished,
// changed, or was hidden. A new intent created later in that same frame belongs
// to the next frame and must not be discarded by the older frame's cleanup.
