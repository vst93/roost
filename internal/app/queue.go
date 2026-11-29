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

func (a *App) queueSaveError(err error) {
	if a.local.Err()!=nil { a.openLocalRecovery(); return }
	a.toastErr(S("queue.saveFailed") + " " + err.Error())
}

// enqueue is also used by non-composer callers; it does not replace a draft.
func (a *App) enqueue(k core.SessionKey, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Queue = append(s.Queue, text)
	}); err != nil {
		a.queueSaveError(err)
		return
	}
	a.toast(S("queue.added"))
}

// dequeue is a local withdrawal, never the start of a transport operation.
func (a *App) dequeue(k core.SessionKey) string {
	if a.draining[k] {
		return ""
	}
	var out string
	err := a.local.Update(k, func(s *store.SessionLocal) {
		if len(s.Queue) == 0 {
			return
		}
		out = s.Queue[0]
		s.Queue = s.Queue[1:]
		retireQueueHead(s)
	})
	if err != nil {
		a.queueSaveError(err)
		return ""
	}
	a.refresh()
	return out
}

func (a *App) queueOf(k core.SessionKey) []string { return a.local.Get(k).Queue }

func (a *App) queueReady(k core.SessionKey) bool {
	s, ok := a.client.Session(k)
	return ok && a.connected(k) && a.capsOf(k).Has(core.CapSend) &&
		(s.Status == core.StatusIdle || s.Status == core.StatusDone) && len(a.asksOf(k)) == 0
}

// All sends enter here. The head stays on disk until an acknowledged success;
// the marker written BEFORE sending makes shutdown/timeout recovery conservative.
func (a *App) drainQueue(k core.SessionKey) { a.startQueue(k, false) }

func (a *App) startQueue(k core.SessionKey, recovery bool) {
	if a.draining[k] || !a.queueReady(k) {
		return
	}
	st := a.local.Get(k)
	if len(st.Queue) == 0 || (!recovery && (st.QueuePaused || st.QueueSending || st.QueueWait)) {
		return
	}
	text := st.Queue[0]
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		// Recovery and the new sending marker are one disk transition. A
		// crash must never leave an uncertain item armed for automatic retry.
		s.QueueSending = true
		s.QueueWait = true
		s.QueuePaused = false
		s.Failed, s.FailErr = "", ""
	}); err != nil {
		a.queueSaveError(err)
		return
	}
	if a.draining == nil {
		a.draining = map[core.SessionKey]bool{}
	}
	a.draining[k] = true
	if d := a.queueDetail; d != nil && d.key == k {
		d.stale = true
	}
	cl := a.client
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		defer cancel()
		sendErr := cl.Send(ctx, k, text)
		// Persist even after the window closes. No UI callback is required to
		// preserve the result, and disk failure leaves the sending marker intact.
		saveErr := a.local.Update(k, func(s *store.SessionLocal) {
			s.QueueSending = false
			if sendErr != nil {
				s.QueuePaused = true
				s.QueueWait = false
				s.Failed, s.FailErr = text, sendErr.Error()
				return
			}
			s.Queue = s.Queue[1:]
			s.Failed, s.FailErr = "", ""
			// QueueWait is only cleared by an observed busy turn or a user's
			// confirmation, never by a possibly stale idle poll.
		})
		a.update(func() {
			delete(a.draining, k)
			if saveErr != nil {
				a.queueSaveError(saveErr)
				return
			}
			if a.client != cl {
				return
			}
			if sendErr != nil {
				a.refresh()
				return
			}
			if a.hasSel && a.selected == k {
				a.refreshTranscript()
			}
			a.drainQueue(k)
		})
	}()
}

// Polling sources may only report a turn via their refreshed session list.
// Watch sources also report it directly. Neither path releases unknown states.
func (a *App) observeQueues(n core.Notice) {
	for _, session := range a.client.Sessions() {
		if session.Source != n.Source || (n.Session != "" && session.ID != n.Session) {
			continue
		}
		k := session.Key()
		if !a.connected(k) {
			continue
		}
		st := a.local.Get(k)
		if len(st.Queue) == 0 && !st.QueueWait {
			continue
		}
		status := session.Status
		if n.Session == session.ID && n.Status != "" {
			status = n.Status
		}
		if st.QueueWait && !st.QueuePaused &&
			(status == core.StatusWorking || status == core.StatusBlocked) {
			if err := a.local.Update(k, func(s *store.SessionLocal) { s.QueueWait = false }); err != nil {
				a.queueSaveError(err)
				continue
			}
		}
		a.drainQueue(k)
	}
}

func (a *App) drainAll() {
	for _, s := range a.client.Sessions() {
		a.drainQueue(s.Key())
	}
}

// A deliberate withdrawal retires recovery for that head, but does not silently
// release the messages behind it. The user can resume the remaining queue.
func retireQueueHead(s *store.SessionLocal) {
	s.Failed, s.FailErr = "", ""
	s.QueueSending, s.QueueWait = false, false
	s.QueuePaused = len(s.Queue) > 0
}

func (a *App) takeQueued(k core.SessionKey, index int, expected string) {
	if !a.hasSel || a.selected != k || a.draining[k] {
		return
	}
	if a.composer != "" {
		a.toast(S("queue.keepDraft"))
		return
	}
	// Only the head is in flight: taking that one back would retire the sending
	// marker. The entries behind it are not being delivered, so they stay
	// available.
	if index == 0 {
		if st := a.local.Get(k); st.QueueSending {
			a.toastErr(S("queue.inFlight"))
			return
		}
	}
	var text string
	err := a.local.Update(k, func(s *store.SessionLocal) {
		if index < 0 || index >= len(s.Queue) || s.Queue[index] != expected {
			return
		}
		text = s.Queue[index]
		s.Queue = append(s.Queue[:index], s.Queue[index+1:]...)
		s.Draft = text
		if index == 0 {
			retireQueueHead(s)
		}
	})
	if err != nil {
		a.queueSaveError(err)
		return
	}
	if text != "" {
		a.composer = text
		a.queueDetail = nil
	}
	a.queueConfirm = false
	a.refresh()
}

func (a *App) resumeQueue(k core.SessionKey, expected string) {
	if !a.hasSel || a.selected != k || a.draining[k] {
		return
	}
	st := a.local.Get(k)
	if len(st.Queue) == 0 || st.Queue[0] != expected {
		return
	}
	// In flight or unconfirmed: resuming here would be a second delivery of the
	// same message, so it stays refused until the marker clears.
	if st.QueueSending || st.Failed != "" || st.FailErr != "" {
		return
	}
	a.queueConfirm = false
	// Resume releases the pause only. The head is sent by the ordinary drain
	// path once this session really is ready, which is why nothing is appended,
	// nothing is skipped, and no send happens now.
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.QueuePaused = false
		s.QueueWait = false
	}); err != nil {
		a.queueSaveError(err)
		return
	}
	a.refresh()
}

func (a *App) queueReason(k core.SessionKey, st store.SessionLocal) string {
	switch {
	case a.draining[k] || st.QueueSending:
		// The head is in flight: nothing here may send it a second time.
		return S("queue.inFlight")
	case st.Failed != "" || st.FailErr != "":
		// Failed, and the retry is the only thing that sends it again.
		return S("queue.failed")
	case st.QueuePaused:
		return S("queue.paused")
	case !a.connected(k):
		return S("queue.offline")
	case !a.capsOf(k).Has(core.CapSend):
		return S("composer.readonly")
	case st.QueueWait:
		return S("queue.waitTurn")
	case !a.queueReady(k):
		return S("queue.waitQuiet")
	default:
		return S("queue.ready")
	}
}

func (a *App) queueStrip(c *ui.Context) {
	if !a.hasSel {
		return
	}
	k := a.selected
	st := a.local.Get(k)
	q := st.Queue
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
		reason := a.queueReason(k, st)
		ui.Text(c, reason).FontSize(11).TextColor(a.pal.Text2)
		if st.QueuePaused {
			ui.Text(c, S("queue.pausedBadge")).FontSize(10).TextColor(a.pal.Working)
		}
		if st.FailErr != "" {
			ui.Text(c, st.FailErr).FontSize(11).TextColor(a.pal.Blocked).MaxLines(3).Selectable()
		}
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
					if ui.Button(c, S("queue.view")).FontSize(11).
						Label(fmt.Sprintf(S("queue.viewItem"), i+1)).Clicked() {
						a.queueDetail = &queueDetailState{key: k, index: i, text: text, queue: q, stale: a.draining[k]}
					}
					if ui.Button(c, S("queue.take")).Label(fmt.Sprintf(S("queue.takeItem"), i+1)).FontSize(11).Disabled(draftBusy || a.draining[k] || (st.QueueSending && i == 0)).Clicked() {
						a.takeQueued(k, i, text)
					}
				})
			}
		})
		if draftBusy {
			ui.Text(c, S("queue.keepDraft")).FontSize(10.5).TextColor(a.pal.Text3)
		}
		if !a.draining[k] {
			if a.queueConfirm {
				ui.Text(c, S("queue.resumeWarning")).FontSize(11).TextColor(a.pal.Blocked)
				ui.Row(c).Gap(6).Wrap().Children(func() {
					if ui.Button(c, S("queue.confirmResume")).Disabled(!a.queueReady(k)).Clicked() {
						a.resumeQueue(k, q[0])
					}
					if ui.Button(c, S("settings.cancel")).Clicked() {
						a.queueConfirm = false
					}
				})
			} else if st.QueuePaused || st.QueueSending || st.QueueWait {
				blocked := st.QueueSending || st.Failed != "" || st.FailErr != "" || !a.queueReady(k)
				if ui.Button(c, S("queue.resume")).Disabled(blocked).Clicked() {
					a.queueConfirm = true
				}
			} else if ui.Button(c, S("queue.pause")).Clicked() {
				if err := a.local.Update(k, func(s *store.SessionLocal) { s.QueuePaused = true }); err != nil {
					a.queueSaveError(err)
				}
			}
		}
	})
}

// The composer describes what this submission will do, not just the agent's
// status. Paused/uncertain queues never promise automatic delivery after a turn.
func (a *App) composerDelivery(k core.SessionKey, st store.SessionLocal) (string, string) {
	queued := S("composer.queue")
	switch {
	case a.draining[k]:
		return queued, S("composer.queueSendingHint")
	case st.QueueSending || st.Failed != "":
		return S("composer.addQueue"), S("composer.queueUncertainHint")
	case st.QueuePaused:
		return S("composer.addQueue"), S("composer.queuePausedHint")
	case st.QueueWait:
		return queued, S("composer.queueWaitHint")
	case len(a.asksOf(k)) > 0:
		return queued, S("composer.answerFirst")
	}
	if s, ok := a.client.Session(k); !ok || s.Status == core.StatusUnknown || s.Status == "" {
		return queued, S("composer.queueUnknownHint")
	} else if s.Status == core.StatusWorking || s.Status == core.StatusBlocked {
		return queued, S("composer.queueHint")
	}
	if len(st.Queue) > 0 {
		return queued, S("composer.queueOrderHint")
	}
	return S("composer.send"), S("composer.hint")
}
