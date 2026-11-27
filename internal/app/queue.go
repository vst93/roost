package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// A reply typed while the agent is still working is the single most common
// thing a person does with one of these clients: they read a reply, think of
// the next thing, and type it before the turn is over.
//
// Two behaviours are possible, and the wrong one is silently destructive:
//
//   - refuse, and lose what was typed (what a naive composer does);
//   - send it now, which interrupts or races the running turn.
//
// roost queues it instead. The text is kept per source and per session, shown
// in the sidebar as a count, and sent by itself when the turn ends. The person
// can see it, edit it, or take it back before it goes.
//
// Nothing here sends anything the person did not type, and nothing is sent to a
// session they are not looking at without saying so: the queue belongs to a
// session, and the sidebar says which one is holding one.

// queued is one reply waiting for its turn to end.
type queued struct {
	// text is what will be sent.
	text string
	// at is when it was typed, for the "waiting since" line.
	at time.Time
}

// enqueue puts a reply behind the running turn.
func (a *App) enqueue(k core.SessionKey, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Queue = append(s.Queue, text)
	})
	a.toast(S("queue.added"))
	a.refresh()
}

// dequeue takes the first queued reply back out, which is how a person changes
// their mind before it goes.
func (a *App) dequeue(k core.SessionKey) string {
	var out string
	a.local.Update(k, func(s *store.SessionLocal) {
		if len(s.Queue) == 0 {
			return
		}
		out = s.Queue[0]
		s.Queue = s.Queue[1:]
	})
	a.refresh()
	return out
}

// queueOf is the replies waiting for one session.
func (a *App) queueOf(k core.SessionKey) []string {
	return a.local.Get(k).Queue
}

// drainQueue sends the next queued reply, when the session is quiet.
//
// It runs after every notice, so a turn that ends releases exactly one reply:
// the next one waits for the turn that reply starts, which is what "one at a
// time, in the order typed" means.
func (a *App) drainQueue(k core.SessionKey) {
	if !a.connected(k) || a.draining[k] {
		return
	}
	q := a.queueOf(k)
	if len(q) == 0 {
		return
	}
	s, ok := a.client.Session(k)
	if !ok {
		return
	}
	// Only a quiet session takes the next reply. A blocked one is waiting on a
	// person, and sending would talk over the question it asked.
	if s.Status == core.StatusWorking || s.Status == core.StatusBlocked {
		return
	}
	if !a.capsOf(k).Has(core.CapSend) {
		return
	}
	if a.draining == nil {
		a.draining = map[core.SessionKey]bool{}
	}
	a.draining[k] = true
	text := a.dequeue(k)

	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		defer cancel()
		err := a.client.Send(ctx, k, text)
		a.mu.Lock()
		delete(a.draining, k)
		a.mu.Unlock()
		if err != nil {
			// A queued reply that cannot go back into the queue would be lost,
			// so it is put back at the front and the failure is shown.
			a.local.Update(k, func(s *store.SessionLocal) {
				s.Queue = append([]string{text}, s.Queue...)
				s.Failed = text
				s.FailErr = err.Error()
			})
			a.toastErr(err.Error())
			return
		}
		a.refresh()
	}()
}

// drainAll releases whatever each quiet session is holding, which is what a
// notice about a finished turn is for.
func (a *App) drainAll() {
	for _, conn := range a.client.Conns() {
		for _, s := range a.client.Sessions() {
			if s.Source != conn.Source.ID {
				continue
			}
			a.drainQueue(s.Key())
		}
	}
}

// queueStrip shows the replies waiting for their turn, above the composer:
// what will be sent, and a way to take it back.
func (a *App) queueStrip(c *ui.Context) {
	if !a.hasSel {
		return
	}
	q := a.queueOf(a.selected)
	if len(q) == 0 {
		return
	}
	ui.Column(c).Padding(8, 10).Radius(10).Gap(6).
		Background(a.pal.Elevated).Border(1, a.pal.Hairline).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, S("queue.title")).FontSize(11).Bold().TextColor(a.pal.Working)
				ui.Text(c, fmt.Sprintf("%d", len(q))).FontSize(11).TextColor(a.pal.Text3)
				ui.Spacer(c)
				// No fixed width: "Take it back" does not fit 88 points and was
				// being shortened to "Take it…". A button sizes to its label.
				if ui.Button(c, S("queue.take")).Label(S("queue.take")).Clicked() {
					back := a.dequeue(a.selected)
					if back != "" {
						a.composer = back
						a.saveDraft()
					}
				}
			})
			// The first is the one that will go next, so it is the one shown in
			// full; the rest are counted rather than listed, to keep the
			// composer where the person is typing.
			ui.Text(c, oneLine(q[0], 200)).FontSize(12).TextColor(a.pal.Text2)
			if len(q) > 1 {
				ui.Text(c, S("queue.more")).FontSize(10.5).TextColor(a.pal.Text3)
			}
		})
}
