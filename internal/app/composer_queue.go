package app

import (
	"context"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// A message sent while a turn is running waits here, in this window, until the turn
// ends.
//
// Why wait at all: a runtime that accepts a second prompt mid-turn decides for itself
// what that means. herdr's pane takes the bytes and the agent reads them whenever it
// next looks at its input, which can be never — the line sits in the terminal's input
// buffer and the person believes they have sent it. ACP refuses outright. Neither is
// a queue, and a client that pretended otherwise would be guessing at the runtime's
// state.
//
// So the message stays here, where it can be seen, until there is a turn to send it
// into. It is not lost, it is not invisible, and it is not sent into a buffer nobody
// reads.
//
// The alternative — parsing each agent's own protocol to find out whether it is
// ready — was considered and rejected: every agent has a different answer, most of
// them have none, and a window that knew each one would break on the next release of
// any of them. The runtime already reports whether a turn is running, and that is the
// one fact this needs.

// queuedMessage is one message waiting for the turn in front of it to end.
type queuedMessage struct {
	// text is exactly what the person typed.
	text string
	// at is when they sent it, for the row's order and its tooltip.
	at time.Time
}

// queuedOf is the messages waiting on a session, oldest first.
func (a *App) queuedOf(k core.SessionKey) []queuedMessage {
	return a.queued[k]
}

// turnBusy reports whether a turn is running in this session, which is what makes a
// new message wait.
//
// It is the runtime's own answer rather than this window's guess: a session herdr
// calls working, a preview still streaming, a stop in flight. The composer's own
// drain is not part of it — a message being written to the transport is already on
// its way and must not be queued behind itself.
func (a *App) turnBusy(k core.SessionKey) bool {
	// holdTurn is the test seam: a fixture whose List always reports a running turn
	// can end it for one case without changing what the fixture is.
	if a.holdTurn != nil && !a.holdTurn() {
		return false
	}
	if a.stopInFlight(k) {
		return true
	}
	if s, ok := a.client.Session(k); ok && s.Status == core.StatusWorking {
		return true
	}
	return a.preview != nil && a.preview.Streaming && a.selected == k
}

// enqueue holds a message until the running turn ends.
//
// The composer is emptied at once, as it is for a send: a person who pressed the key
// expects their words to leave the editor. What they land in is the queue above it,
// which is a place they can see, rather than the runtime's input buffer, which they
// cannot.
func (a *App) enqueue(k core.SessionKey, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if a.queued == nil {
		a.queued = map[core.SessionKey][]queuedMessage{}
	}
	a.queued[k] = append(a.queued[k], queuedMessage{text: text, at: time.Now()})
	a.composer.Set("")
	if err := a.local.Update(k, func(s *store.SessionLocal) { s.Draft = "" }); err != nil {
		a.toastErr(S("composer.unsavedHint"))
	}
	a.refresh()
}

// dropQueued removes one waiting message, by its place in the queue.
func (a *App) dropQueued(k core.SessionKey, at int) {
	queue := a.queued[k]
	if at < 0 || at >= len(queue) {
		return
	}
	a.queued[k] = append(queue[:at:at], queue[at+1:]...)
	if len(a.queued[k]) == 0 {
		delete(a.queued, k)
	}
	a.refresh()
}

// releaseQueue sends the oldest waiting message when the turn that held it has ended.
//
// One at a time, and only while nothing is running: a queue that emptied itself would
// send the second message into the turn the first one started, which is the same
// mistake as sending mid-turn. The next one goes when the turn it started ends.
func (a *App) releaseQueue(k core.SessionKey) {
	if len(a.queued[k]) == 0 || a.turnBusy(k) || a.draining[k] || !a.connected(k) {
		return
	}
	if !a.capsOf(k).Has(core.CapSend) {
		return
	}
	if a.hasSel && a.selected != k {
		// The message belongs to a session the person is not looking at. Sending it
		// is still right — they pressed the key — but the window must not follow
		// them there, so it is sent without opening anything.
		a.sendQueued(k, false)
		return
	}
	a.sendQueued(k, true)
}

// sendQueued sends the head of a session's queue.
func (a *App) sendQueued(k core.SessionKey, selected bool) {
	queue := a.queued[k]
	if len(queue) == 0 {
		return
	}
	text := queue[0].text
	a.queued[k] = queue[1:]
	if len(a.queued[k]) == 0 {
		delete(a.queued, k)
	}
	// The message goes out the same way a typed one does: the local line is drawn at
	// once, and the read replaces it. That is one path for both, so a queued message
	// cannot behave differently from a typed one once it is on its way.
	a.deliver(k, text, selected)
	a.refresh()
}

// deliver writes a message to the runtime, with the local echo a typed send gets.
func (a *App) deliver(k core.SessionKey, text string, selected bool) {
	cl := a.client
	if a.sent == nil {
		a.sent = map[core.SessionKey]*core.Event{}
	}
	a.sent[k] = &core.Event{
		ID: localSentID, Kind: core.EventMessage, Role: core.RoleUser,
		Text: text, At: time.Now(), Streaming: true,
	}
	if a.draining == nil {
		a.draining = map[core.SessionKey]bool{}
	}
	a.draining[k] = true
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		defer cancel()
		err := cl.Send(ctx, k, text)
		a.update(func() {
			delete(a.draining, k)
			if err != nil {
				delete(a.sent, k)
				a.toastErr(S("composer.sendUnconfirmed"))
				a.refresh()
				return
			}
			_ = a.local.Update(k, func(s *store.SessionLocal) { s.LastSent = text })
			a.refresh()
		})
	}()
}
