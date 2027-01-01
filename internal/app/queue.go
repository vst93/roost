package app

import (
	"fmt"
	"github.com/egoist/mygo/style"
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
func (a *App) queueOf(k core.SessionKey) []string { // A deliberate withdrawal retires the delivery markers attached to that head.
	// Only the head is in flight: taking that one back would retire the sending
	// marker. The entries behind it are not being delivered, so they stay
	// available.

	return a.local.Get(k).Queue
}
func (a *App) queueReady(k core.SessionKey) bool {
	s, ok := a.client.Session(k)
	return ok && !s.TerminalOnly && a.connected(k) && a.capsOf(k).Has(core.CapSend) && (s.Status == core.StatusIdle || s.Status == core.StatusDone || s.Status == core.StatusBackground) && len(a.asksOf(k)) == 0
}
func retireQueueHead(s *store.SessionLocal) {
	s.Failed, s.FailErr = "", ""
	s.QueueSending, s.QueueWait = false, false
	s.QueuePaused = len(s.Queue) > 0
}
func (a *App) takeQueued(k core.SessionKey, index int, expected string) {
	if !a.hasSel.Get() || a.selected.Get() != k || a.draining[k] {
		return
	}
	if a.composer.Get() != "" {
		a.toast(S("queue.keepDraft"))
		return
	}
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
		a.composer.Set(text)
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
func (a *App) queueStrip() {
	if !a.hasSel.Peek() {
		return
	}
	k := a.selected.Peek()
	st := a.local.Get(k)
	q := st.Queue
	if len(q) == 0 {
		return
	}
	draftBusy := a.composer.Peek() != ""
	ui.Column().Style(style.Padding(Space8, Space12), style.Radius(RadiusCard), style.Gap(Space8), style.BorderWidth(1), style.BorderColor(a.pal.Stroke)).Material(a.pal.controlGlass()).Children(func() {
		ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
			a.label(S("queue.title"), a.pal.Working)
			ui.Text(fmt.Sprint(len(q))).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			ui.Spacer()
			if len(q) > 1 {
				label := S("queue.showAll")
				glyph := "expand"
				if a.queueExpanded {
					label = S("queue.collapse")
					glyph = "fold"
				}
				a.glassWordedButton(glyph, label, 11).OnClick(func() {
					a.queueExpanded = !a.queueExpanded
				})
			}
		})
		reason := a.queueReason(st)
		ui.Text(reason).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
		if st.QueuePaused {
			ui.Text(S("queue.pausedBadge")).Style(style.FontSize(11), style.TextColor(a.pal.Working))
		}
		if st.FailErr != "" {
			ui.Text(st.FailErr).Style(style.FontSize(11), style.TextColor(a.pal.Blocked), style.MaxLines(3)).Selectable()
		}
		count := 1
		if a.queueExpanded {
			count = len(q)
		}
		if draftBusy {
			ui.Text(S("queue.keepDraft")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		}
		ui.ScrollView().Style(style.MaxHeight(180), style.Gap(Space8)).Children(func() {
			for i := 0; i < count; i++ {
				i, text := i, q[i]
				ui.Row().Style(style.Gap(Space8), style.Align(style.Start)).Children(func() {
					ui.Text(fmt.Sprint(i+1)).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
					ui.Text(text).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(3)).Selectable()
					view := bareIconSquare("eye", fmt.Sprintf(S("queue.viewItem"), i+1), a.tapSize(22))
					view.OnClick(func() {
						a.queueDetail = &queueDetailState{key: k, index: i, text: text, queue: q, stale: a.draining[k]}
					})
					take := bareIconSquare("undo", fmt.Sprintf(S("queue.takeItem"), i+1), a.tapSize(22))
					take.Disabled(draftBusy || a.draining[k] || (st.QueueSending && i == 0))
					take.OnClick(func() {
						a.takeQueued(k, i, text)
					})
				})
			}
		})
	})
}
