package app

import (
	"reflect"

	"github.com/vst93/roost/internal/core"
)

// Called in the card's render pass, before layout. This is an immediate local
// navigation intent, not a pending history-read callback or an answer focus.
func (a *App) shouldRevealRequest(ask core.Ask) bool {
	return a.requestReveal != nil && a.hasSel && a.selected == requestSession(ask) &&
		!a.readingFocus && !a.termOpen && !a.navigationBlocked() &&
		reflect.DeepEqual(*a.requestReveal, ask)
}

// Defer this at the start of View. Consume the intent even if its card vanished,
// changed, or was hidden. A new intent created later in that same frame belongs
// to the next frame and must not be discarded by the older frame's cleanup.
func (a *App) expireRequestReveal(start *core.Ask) {
	if a.requestReveal == start {
		a.requestReveal = nil
	}
}
