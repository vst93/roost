package main

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"

	"github.com/vst93/roost/internal/proto"
)

// M25-I1: stopping a turn from the window.
//
// The hub has had POST /api/v1/sessions/{id}/interrupt since M7-H2 and
// `roostd interrupt` has used it since then; the window did not. So the one
// turn a person can watch here — the agent working in their own terminal, or a
// turn Feishu started — was a turn they could not stop without going back to
// the CLI.
//
// The composer's Cancel stays what it is: it cancels *this window's* turn, by
// cancelling the request that carries it. A turn this window did not start has
// no such request, and the agent's process is not roost's to signal
// (docs/PRINCIPLES.md rule 6), so the only honest stop is asking the service to
// interrupt it. That is what this button does, and it appears only when that
// question has an answer: the channel implements Interrupter, the hub has not
// said this agent cannot (`interrupt:false`, M91-S8 — the hub implements the
// interface for every adapter it mounts), and the selected session is actually
// working.

const (
	// stopLabel is the button's name. Not "Cancel": the composer already has
	// one, and two controls with one name make a text-driven press a coin toss
	// (docs/M24-A2.md §4, the same reason `Answer` is not `Send`).
	stopLabel = "Stop"
	// interruptTimeout bounds the ask. It is one RPC to the service, not a turn:
	// the hub's own handler bounds the adapter call at 30 s, so a client that
	// waits longer is waiting on a dead hub.
	interruptTimeout = 35 * time.Second
	// interruptUnsupportedText is what a 501 leaves behind. The hub's own
	// sentence for it is "this adapter cannot interrupt a turn", which is the
	// fact; this is the same fact in the window's voice, where there is no
	// "adapter" to speak of.
	interruptUnsupportedText = "This channel cannot stop a turn."
)

// stopShown is whether the Stop button is on screen: the channel can interrupt,
// it has not said it cannot, the connection is up, and the session on screen is
// running a turn. An idle session has nothing to stop, and a button that is
// there all the time would be one more control that mostly does nothing (the
// composer's Cancel stays for the turn this window runs, where "mostly" is not
// true).
func (s *state) stopShown() signal.Accessor[bool] {
	return signal.Func(func() bool {
		// Each input is read before the answer is decided: the early returns
		// this used to have left the later signals unwatched (app/reads_test.go).
		capable := s.interruptCapable.Get()
		off := s.interruptOff.Get()
		down := s.conn.Get().unavailable()
		sess, ok := s.selectedSession()
		return capable && !off && !down && ok && sess.Status == proto.StatusWorking
	})
}

// stopDisabled greys the button while the ask is in flight, so a second press
// is not a second interrupt.
func (s *state) stopDisabled() signal.Accessor[bool] {
	return signal.Func(func() bool { return s.interrupting.Get() })
}

// interruptSelected asks the channel to stop the selected session's turn.
//
// Nothing is decided here: an idle session, a channel without Interrupt or a
// press during an in-flight press all return without sending. On success the
// status on screen is not guessed — the list is re-read, because the session
// going idle is the agent's fact to report, and a window that painted it idle
// first would be showing a status nobody said.
func (s *state) interruptSelected() {
	src, ok := s.source().(Interrupter)
	if !ok || !s.stopShown().Get() {
		return
	}
	sess, ok := s.selectedSession()
	if !ok {
		return
	}
	id := sess.ID
	s.interrupting.Set(true)
	s.sendErr.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), interruptTimeout)
		defer cancel()
		err := src.Interrupt(ctx, id)
		ui.Post(func() {
			s.interrupting.Set(false)
			if err != nil {
				if errors.Is(err, errUnsupported) {
					// A capability answer: stop offering the button, say it once.
					s.interruptOff.Set(true)
					s.sendErr.Set(interruptUnsupportedText)
					return
				}
				s.sendErr.Set(err.Error())
				return
			}
			// The interrupt landed; what the session does next is the source's to
			// say. Re-read both surfaces the turn touched.
			s.loadSessions()
			s.fetchTranscript(id)
		})
	}()
}
