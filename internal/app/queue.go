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

	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		defer cancel()
		err := cl.Send(ctx, k, text)
		if err != nil {
			// Persist the failed item even if the window has just closed and
			// update no longer accepts UI callbacks. Local is concurrency-safe.
			a.local.Update(k, func(s *store.SessionLocal) {
				s.Queue = append([]string{text}, s.Queue...)
				s.Failed, s.FailErr = text, err.Error()
			})
		}
		a.update(func() {
			delete(a.draining, k)
			if err != nil {
				a.toastErr(err.Error())
				return
			}
			if a.client == cl && a.hasSel && a.selected == k {
				a.refreshTranscript()
			}
		})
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

// takeQueued restores one queued message only into an empty composer. The
// item/position check prevents a stale visible row from removing another item.
func (a *App) takeQueued(k core.SessionKey, index int, expected string) {
	if !a.hasSel || a.selected != k || a.draining[k] || a.sending {
		return
	}
	if a.composer != "" {
		a.toast(S("queue.keepDraft"))
		return
	}
	var text string
	a.local.Update(k, func(s *store.SessionLocal) {
		if index < 0 || index >= len(s.Queue) || s.Queue[index] != expected {
			return
		}
		text = s.Queue[index]
		s.Queue = append(s.Queue[:index], s.Queue[index+1:]...)
		s.Draft = text
		if s.Failed == text {
			s.Failed, s.FailErr = "", ""
		}
	})
	if text != "" {
		a.composer = text
	}
	a.refresh()
}

// queueStrip makes every queued message inspectable and recoverable. Taking
// one back edits it in the composer; it is not sent again until asked.
func (a *App) queueStrip(c *ui.Context) {
	if !a.hasSel {
		return
	}
	k := a.selected
	q := a.queueOf(k)
	if len(q) == 0 {
		return
	}
	draftBusy := a.composer != ""
	ui.Column(c).Padding(8, 10).Radius(10).Gap(6).
		Background(a.pal.Elevated).Border(1, a.pal.Hairline).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, S("queue.title")).FontSize(11).Bold().TextColor(a.pal.Working)
			ui.Text(c, fmt.Sprint(len(q))).FontSize(11).TextColor(a.pal.Text3)
			ui.Spacer(c)
			if len(q) > 1 {
				label := S("queue.showAll")
				if a.queueExpanded {
					label = S("queue.collapse")
				}
				if ui.Button(c, label).FontSize(11).Clicked() {
					a.queueExpanded = !a.queueExpanded
				}
			}
		})
		count := 1
		if a.queueExpanded {
			count = len(q)
		}
		ui.Scroll(c).MaxHeight(180).Gap(8).Children(func() {
			for i := 0; i < count; i++ {
				i, text := i, q[i]
				ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
					ui.Text(c, fmt.Sprint(i+1)).FontSize(10.5).TextColor(a.pal.Text3)
					ui.Text(c, text).FontSize(12).TextColor(a.pal.Text2).Grow(1).MaxLines(3).Selectable()
					if ui.Button(c, S("queue.take")).FontSize(11).
						Disabled(draftBusy || a.draining[k] || a.sending).Clicked() {
						a.takeQueued(k, i, text)
					}
				})
			}
		})
		if draftBusy {
			ui.Text(c, S("queue.keepDraft")).FontSize(10.5).TextColor(a.pal.Text3)
		}
	})
}
