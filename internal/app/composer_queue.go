package app

import (
	"context"
	"time"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

type queueItemState uint8

const (
	queueWaiting queueItemState = iota
	queueSending
	queueFailed
)

type queuedMessage struct {
	id          uint64
	text        string
	attachments []core.Attachment
	at          time.Time
	state       queueItemState
	err         string
}

// queueTurnGate remembers that a prompt was just accepted by the runtime and
// that the next queued message must wait for that turn to finish. The native
// adapters do not all report "working" synchronously, so a gate waits either
// for a seen working state that ends, for a newer done/idle snapshot, or for a
// bounded grace period before allowing the next queued item through.
type queueTurnGate struct {
	at       time.Time
	baseline time.Time
	working  bool
}

const (
	// queuePumpInterval is the fallback wake-up for a queue whose session does
	// not push a status transition. Notices and loads pump immediately; this
	// only keeps a quiet runtime from stranding waiting messages.
	queuePumpInterval = 700 * time.Millisecond
	// queueTurnGrace bounds how long a submitted turn waits for evidence before
	// the next queued item is attempted. A runtime that reports nothing should
	// not turn a user queue into a permanent stall.
	queueTurnGrace = 6 * time.Second
)

func (a *App) queuedOf(k core.SessionKey) []queuedMessage {
	queue := a.queued[k]
	if len(queue) == 0 {
		return nil
	}
	out := make([]queuedMessage, len(queue))
	copy(out, queue)
	for i := range out {
		out[i].attachments = copyAttachments(out[i].attachments)
	}
	return out
}

func (a *App) queueIndexOf(k core.SessionKey, id uint64) int {
	for i, msg := range a.queued[k] {
		if msg.id == id {
			return i
		}
	}
	return -1
}

// runtimeBusy is the runtime's own evidence that a turn is in progress. It is
// separate from turnBusy so the queue pump can observe the end of a turn even
// while its own gate is still armed.
func (a *App) runtimeBusy(k core.SessionKey) bool {
	if a.holdTurn != nil && !a.holdTurn() {
		return false
	}
	if a.stopInFlight(k) {
		return true
	}
	if s, ok := a.client.Session(k); ok && s.Status == core.StatusWorking {
		return true
	}
	return a.preview.Get() != nil && a.preview.Get().Streaming && a.selected.Get() == k
}

func (a *App) turnBusy(k core.SessionKey) bool {
	if _, ok := a.queueGates[k]; ok {
		return true
	}
	return a.runtimeBusy(k)
}

func (a *App) beginQueueTurn(k core.SessionKey, at, baseline time.Time, working bool) {
	if a.queueGates == nil {
		a.queueGates = map[core.SessionKey]queueTurnGate{}
	}
	if working {
		working = a.runtimeBusy(k)
	}
	a.queueGates[k] = queueTurnGate{at: at, baseline: baseline, working: working || a.runtimeBusy(k)}
	a.scheduleQueuePump()
}

func (a *App) queuePausedAt(k core.SessionKey) bool {
	return a.queuePaused != nil && a.queuePaused[k]
}

func (a *App) pauseQueue(k core.SessionKey) {
	if len(a.queued[k]) == 0 {
		return
	}
	if a.queuePaused == nil {
		a.queuePaused = map[core.SessionKey]bool{}
	}
	a.queuePaused[k] = true
	a.persistPendingQueue(k)
	a.refresh()
}

func (a *App) resumeQueue(k core.SessionKey) {
	if a.queuePaused != nil {
		delete(a.queuePaused, k)
	}
	a.persistPendingQueue(k)
	a.refresh()
	a.pumpQueues()
}

func (a *App) enqueue(k core.SessionKey, text string, attachments []core.Attachment) {
	if text == "" && len(attachments) == 0 {
		return
	}
	if a.queued == nil {
		a.queued = map[core.SessionKey][]queuedMessage{}
	}
	a.queueSeq++
	id := a.queueSeq
	a.noteComposerDispatch(k)
	a.queued[k] = append(a.queued[k], queuedMessage{
		id:          id,
		text:        text,
		attachments: copyAttachments(attachments),
		at:          time.Now(),
		state:       queueWaiting,
	})
	if len(attachments) > 0 {
		if a.attachments != nil {
			delete(a.attachments, k)
		}
	}
	a.composer.Set("")
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = ""
	}); err != nil {
		a.toastErr(S("composer.unsavedHint"))
	}
	a.persistPendingQueue(k)
	a.refresh()
	a.scheduleQueuePump()
}

func (a *App) removeQueuedIndex(k core.SessionKey, index int) bool {
	if index < 0 || index >= len(a.queued[k]) {
		return false
	}
	a.queued[k] = append(a.queued[k][:index], a.queued[k][index+1:]...)
	if len(a.queued[k]) == 0 {
		delete(a.queued, k)
		delete(a.queueGates, k)
		if a.queuePaused != nil {
			delete(a.queuePaused, k)
		}
	}
	a.persistPendingQueue(k)
	return true
}

// dropQueued removes a message by position. It is only for explicit removal:
// sending never drops an item until the runtime accepts it.
func (a *App) dropQueued(k core.SessionKey, at int) {
	if at < 0 || at >= len(a.queued[k]) {
		return
	}
	if a.queued[k][at].state == queueSending {
		return
	}
	a.removeQueuedIndex(k, at)
	a.refresh()
}

func (a *App) pumpQueues() {
	if len(a.queued) == 0 && len(a.queueGates) == 0 {
		return
	}
	for k := range a.queued {
		a.pumpQueue(k)
	}
	for k := range a.queueGates {
		a.pumpQueue(k)
	}
	a.scheduleQueuePump()
}

func (a *App) scheduleQueuePump() {
	if a.queuePumpScheduled || a.ctx.Err() != nil || !a.needsQueuePumpTimer() {
		return
	}
	a.queuePumpScheduled = true
	time.AfterFunc(queuePumpInterval, func() {
		a.update(func() {
			a.queuePumpScheduled = false
			a.pumpQueues()
		})
	})
}

// needsQueuePumpTimer reports whether waiting could change the outcome without
// another notice: an armed turn gate that may expire, or a running turn whose
// end might not be pushed. A paused queue or a failed head waits for the
// person, so it does not spin a timer.
func (a *App) needsQueuePumpTimer() bool {
	if len(a.queueGates) > 0 {
		return true
	}
	for k, q := range a.queued {
		if len(q) == 0 || q[0].state != queueWaiting || a.queuePausedAt(k) {
			continue
		}
		if a.draining[k] || a.runningCommands[k] || a.runtimeBusy(k) {
			return true
		}
	}
	return false
}

func (a *App) pumpQueue(k core.SessionKey) {
	// Observe and settle an active turn gate first. A gate can outlive the
	// queue entry that created it, so it is also cleaned when no queue remains.
	if gate, ok := a.queueGates[k]; ok {
		if a.runtimeBusy(k) {
			if !gate.working {
				gate.working = true
				a.queueGates[k] = gate
			}
			return
		}
		if s, ok := a.client.Session(k); ok {
			ended := (s.Status == core.StatusDone || s.Status == core.StatusIdle || s.Status == core.StatusBackground) &&
				!gate.baseline.IsZero() && s.Updated.After(gate.baseline)
			if gate.working || ended || time.Since(gate.at) >= queueTurnGrace {
				delete(a.queueGates, k)
			} else {
				// A turn was submitted very recently; give the runtime/status
				// notice a moment to arrive instead of starting the next queued
				// message into the same turn.
				return
			}
		} else if time.Since(gate.at) >= queueTurnGrace {
			delete(a.queueGates, k)
		} else {
			return
		}
	}
	queue := a.queued[k]
	if len(queue) == 0 {
		if a.queuePaused != nil {
			delete(a.queuePaused, k)
		}
		delete(a.queueGates, k)
		return
	}
	if a.queuePausedAt(k) || a.draining[k] || a.runningCommands[k] {
		return
	}
	if !a.connected(k) || !a.capsOf(k).Has(core.CapSend) {
		return
	}
	s, ok := a.client.Session(k)
	if !ok || s.TerminalOnly {
		return
	}
	if s.Status == core.StatusBlocked || len(a.asksOf(k)) > 0 {
		return
	}
	if a.runtimeBusy(k) {
		return
	}
	head := queue[0]
	if head.state != queueWaiting {
		// Failed items wait for an explicit Retry/Send now, and a sending item
		// is already in flight. A later message must not overtake them.
		return
	}
	a.startQueued(k, head.id, true)
}

// startQueued marks one queue entry sending and submits it. The item remains in
// the queue until the transport accepts it, so a failure is never lost and the
// user sees a sending row instead of a disappearing one.
func (a *App) startQueued(k core.SessionKey, id uint64, selected bool) bool {
	if a.draining[k] || a.runningCommands[k] {
		return false
	}
	index := a.queueIndexOf(k, id)
	if index < 0 {
		return false
	}
	if a.queued[k][index].state == queueSending {
		return false
	}
	if !a.connected(k) {
		a.toastErr(S("conn.offline"))
		return false
	}
	if !a.capsOf(k).Has(core.CapSend) {
		a.toastErr(S("composer.readonly"))
		return false
	}
	session, ok := a.client.Session(k)
	if !ok {
		return false
	}
	if session.TerminalOnly {
		return false
	}
	if hint := a.promptBlocked(k); hint != "" {
		a.toastErr(S(hint))
		return false
	}
	if a.queued[k][index].state == queueFailed {
		// An explicit retry clears the old error before it is sent.
		a.queued[k][index].err = ""
	}
	a.queued[k][index].state = queueSending
	a.noteComposerDispatch(k)
	msg := a.queued[k][index]
	text := msg.text
	atts := copyAttachments(msg.attachments)
	started := time.Now()
	baseline := session.Updated
	busyBefore := a.runtimeBusy(k)
	cl := a.client

	if a.sent == nil {
		a.sent = map[core.SessionKey]*core.Event{}
	}
	sentEvent := &core.Event{
		ID: localSentID, Kind: core.EventMessage, Role: core.RoleUser,
		Text: text, At: time.Now(), Streaming: true, Attachments: copyAttachments(atts),
	}
	a.sent[k] = sentEvent
	a.noteSent(k, sentEvent)
	a.rememberSentAttachments(k, text, atts)
	if a.draining == nil {
		a.draining = map[core.SessionKey]bool{}
	}
	a.draining[k] = true
	a.persistPendingQueue(k)
	a.refresh()

	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		defer cancel()
		materialized, matErr := a.materializeAttachments(atts)
		var err error
		if matErr != nil {
			err = matErr
		} else {
			err = cl.SendWithAttachments(ctx, k, text, materialized)
		}
		a.update(func() {
			delete(a.draining, k)
			idx := a.queueIndexOf(k, id)
			if a.client != cl {
				if a.sent[k] == sentEvent {
					a.forgetSent(k)
				}
				if idx >= 0 {
					a.queued[k][idx].state = queueFailed
					a.queued[k][idx].err = S("conn.offline")
				}
				a.persistPendingQueue(k)
				a.refresh()
				a.pumpQueues()
				return
			}
			if err != nil {
				if a.sent[k] == sentEvent {
					a.forgetSent(k)
				}
				if idx >= 0 {
					a.queued[k][idx].state = queueFailed
					a.queued[k][idx].err = err.Error()
				} else {
					// Defensive: never lose the message if the row vanished while
					// the transport was in flight.
					a.queued[k] = append([]queuedMessage{{
						id: id, text: text, attachments: copyAttachments(atts), at: msg.at,
						state: queueFailed, err: err.Error(),
					}}, a.queued[k]...)
				}
				a.persistPendingQueue(k)
				a.toastErr(S("queue.sendFailed") + ": " + err.Error())
				a.refresh()
				a.pumpQueues()
				return
			}
			if idx >= 0 {
				a.removeQueuedIndex(k, idx)
			}
			if a.sent[k] == sentEvent {
				a.markSentAccepted(k)
			}
			_ = a.local.Update(k, func(s *store.SessionLocal) {
				s.LastSent = text
			})
			a.beginQueueTurn(k, started, baseline, busyBefore)
			if selected || a.hasSel.Get() && a.selected.Get() == k {
				if a.hasSel.Get() && a.selected.Get() == k {
					a.refreshTranscript()
				}
			}
			a.refresh()
			a.pumpQueues()
		})
	}()
	return true
}

// sendQueuedNow sends one queued message immediately, overriding the running
// turn and a paused queue for that one item. The rest retain their order.
func (a *App) sendQueuedNow(k core.SessionKey, index int) {
	if index < 0 || index >= len(a.queued[k]) {
		return
	}
	msg := a.queued[k][index]
	if msg.state == queueSending || a.draining[k] {
		return
	}
	a.startQueued(k, msg.id, true)
}

// takeQueuedMessage returns a waiting or failed message to the editor above
// whatever is already typed, including its attachments. A sending row is not
// withdrawable because the transport may already have accepted it.
func (a *App) takeQueuedMessage(k core.SessionKey, index int) {
	queue := a.queued[k]
	if index < 0 || index >= len(queue) || queue[index].state == queueSending {
		return
	}
	if !a.hasSel.Get() || a.selected.Get() != k {
		return
	}
	msg := queue[index]
	a.removeQueuedIndex(k, index)
	if a.composer.Get() == "" {
		a.composer.Set(msg.text)
	} else if msg.text != "" {
		a.composer.Set(msg.text + "\n\n" + a.composer.Get())
	}
	if len(msg.attachments) > 0 {
		if a.attachments == nil {
			a.attachments = map[core.SessionKey][]core.Attachment{}
		}
		list := append([]core.Attachment(nil), a.attachmentsOf(k)...)
		list = append(list, copyAttachments(msg.attachments)...)
		a.attachments[k] = list
	}
	a.saveDraft()
	a.refresh()
	a.pumpQueues()
}

func queueStateString(st queueItemState) string {
	switch st {
	case queueSending:
		return "sending"
	case queueFailed:
		return "failed"
	default:
		return "waiting"
	}
}

func queueStateFromString(st string) queueItemState {
	switch st {
	case "sending":
		return queueSending
	case "failed":
		return queueFailed
	default:
		return queueWaiting
	}
}

func pendingFromQueue(queue []queuedMessage) []store.PendingMessage {
	if len(queue) == 0 {
		return nil
	}
	out := make([]store.PendingMessage, 0, len(queue))
	for _, msg := range queue {
		pm := store.PendingMessage{
			ID: msg.id, Text: msg.text, At: msg.at,
			State: queueStateString(msg.state), Error: msg.err,
		}
		for _, att := range msg.attachments {
			pm.Attachments = append(pm.Attachments, store.PendingAttachment{
				ID: att.ID, Kind: att.Kind, Name: att.Name, MIME: att.MIME, Size: att.Size,
				Path: att.Path, URL: att.URL, Width: att.Width, Height: att.Height,
				Data: append([]byte(nil), att.Data...),
			})
		}
		out = append(out, pm)
	}
	return out
}

func queueFromPending(pending []store.PendingMessage) []queuedMessage {
	if len(pending) == 0 {
		return nil
	}
	out := make([]queuedMessage, 0, len(pending))
	for _, pm := range pending {
		msg := queuedMessage{
			id: pm.ID, text: pm.Text, at: pm.At,
			state: queueStateFromString(pm.State), err: pm.Error,
		}
		for _, att := range pm.Attachments {
			msg.attachments = append(msg.attachments, core.Attachment{
				ID: att.ID, Kind: att.Kind, Name: att.Name, MIME: att.MIME, Size: att.Size,
				Path: att.Path, URL: att.URL, Width: att.Width, Height: att.Height,
				Data: append([]byte(nil), att.Data...),
			})
		}
		out = append(out, msg)
	}
	return out
}

// persistPendingQueue writes the active queue into local state so a restart or
// crash does not silently discard prompts the person already sent. A row that
// was in flight is restored as failed/unconfirmed rather than retried blindly.
func (a *App) persistPendingQueue(k core.SessionKey) {
	if a.local == nil {
		return
	}
	pending := pendingFromQueue(a.queued[k])
	paused := a.queuePausedAt(k)
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Pending = pending
		s.PendingPaused = paused
	}); err != nil {
		if a.local.Err() != nil {
			a.openLocalRecovery()
			return
		}
		a.toastErr(S("queue.saveFailed") + " " + err.Error())
	}
}

// restorePendingQueues loads durable active queues after startup or local
// recovery. It never overwrites a queue already present in this window.
func (a *App) restorePendingQueues() {
	if a.local == nil || a.local.Err() != nil {
		return
	}
	changed := false
	for k, st := range a.local.All() {
		if len(st.Pending) == 0 || len(a.queued[k]) > 0 {
			continue
		}
		queue := queueFromPending(st.Pending)
		uncertain := false
		for i := range queue {
			if queue[i].id > a.queueSeq {
				a.queueSeq = queue[i].id
			}
			if queue[i].id == 0 {
				a.queueSeq++
				queue[i].id = a.queueSeq
			}
			if queue[i].at.IsZero() {
				queue[i].at = time.Now()
			}
			if queue[i].state == queueSending {
				queue[i].state = queueFailed
				queue[i].err = S("queue.restartUncertain")
				uncertain = true
			}
		}
		if len(queue) == 0 {
			continue
		}
		if a.queued == nil {
			a.queued = map[core.SessionKey][]queuedMessage{}
		}
		a.queued[k] = queue
		if st.PendingPaused || uncertain {
			if a.queuePaused == nil {
				a.queuePaused = map[core.SessionKey]bool{}
			}
			a.queuePaused[k] = true
		}
		changed = true
		a.persistPendingQueue(k)
	}
	if changed {
		a.refresh()
		a.scheduleQueuePump()
	}
}
