package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func (a *App) queueSaveError(err error) {
	if a.local.Err() != nil {
		a.openLocalRecovery()
		return
	}
	a.toastErr(S("queue.saveFailed") + " " + err.Error())
}

func (a *App) queueOf(k core.SessionKey) []string { return a.local.Get(k).Queue }

func (a *App) queueReady(k core.SessionKey) bool {
	s, ok := a.client.Session(k)
	return ok && !s.TerminalOnly && a.connected(k) && a.capsOf(k).Has(core.CapSend) &&
		(s.Status == core.StatusIdle || s.Status == core.StatusDone) && len(a.asksOf(k)) == 0
}

// A deliberate withdrawal retires the delivery markers attached to that head.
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
			a.toastErr(S("queue.uncertain"))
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
		s.DraftUnconfirmed = index == 0 && (s.Failed != "" || s.FailErr != "")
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
	a.refresh()
}

func (a *App) queueReason(st store.SessionLocal) string {
	switch {
	case st.QueueSending:
		return S("queue.uncertain")
	case st.Failed != "" || st.FailErr != "":
		return S("queue.failed")
	case st.QueuePaused:
		return S("queue.paused")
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
	ui.Column(c).Padding(Space8, Space12).Radius(RadiusCard).Gap(Space8).
		Border(1, a.pal.Stroke).Material(a.pal.controlGlass()).Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			a.label(c, S("queue.title"), a.pal.Working)
			ui.Text(c, fmt.Sprint(len(q))).FontSize(11).TextColor(a.pal.Text3)
			ui.Spacer(c)
			if len(q) > 1 {
				label := S("queue.showAll")
				if a.queueExpanded {
					label = S("queue.collapse")
				}
				if a.button(c, label).FontSize(11).Clicked() {
					a.queueExpanded = !a.queueExpanded
				}
			}
		})
		reason := a.queueReason(st)
		ui.Text(c, reason).FontSize(11).TextColor(a.pal.Text2)
		if st.QueuePaused {
			ui.Text(c, S("queue.pausedBadge")).FontSize(11).TextColor(a.pal.Working)
		}
		if st.FailErr != "" {
			ui.Text(c, st.FailErr).FontSize(11).TextColor(a.pal.Blocked).MaxLines(3).Selectable()
		}
		count := 1
		if a.queueExpanded {
			count = len(q)
		}
		if draftBusy {
			ui.Text(c, S("queue.keepDraft")).FontSize(11).TextColor(a.pal.Text3)
		}
		ui.Scroll(c).MaxHeight(180).Gap(Space8).Children(func() {
			for i := 0; i < count; i++ {
				i, text := i, q[i]
				ui.Row(c).Gap(Space8).AlignItems(ui.Start).Children(func() {
					ui.Text(c, fmt.Sprint(i+1)).FontSize(11).TextColor(a.pal.Text3)
					ui.Text(c, text).FontSize(12).TextColor(a.pal.Text2).Grow(1).MaxLines(3).Selectable()
					if a.button(c, S("queue.view")).FontSize(11).
						Label(fmt.Sprintf(S("queue.viewItem"), i+1)).Clicked() {
						a.queueDetail = &queueDetailState{key: k, index: i, text: text, queue: q, stale: a.draining[k]}
					}
					if a.button(c, S("queue.take")).Label(fmt.Sprintf(S("queue.takeItem"), i+1)).FontSize(11).Disabled(draftBusy || a.draining[k] || (st.QueueSending && i == 0)).Clicked() {
						a.takeQueued(k, i, text)
					}
				})
			}
		})
	})
}
