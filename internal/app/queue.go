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
	if a.composer.Get() != "" {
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
	if !a.hasSel {
		return
	}
	k := a.selected
	st := a.local.Get(k)
	q := st.Queue
	if len(q) == 0 {
		return
	}
	draftBusy := a.composer.Get() != ""
	// TODO(mygo 1.0): .Border(a.pal.Stroke) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Padding(Space8, Space12), style.Radius(RadiusCard), style.Gap(Space8), style.BorderWidth(1), style.BorderColor(a.pal.Stroke)).Material(a.pal.controlGlass()).Children(func() {
		ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
			a.label(S("queue.title"), a.pal.Working)
			// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(fmt.Sprint(len(q))).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			ui.Spacer()
			if len(q) > 1 {
				label := S("queue.showAll")
				if a.queueExpanded {
					label = S("queue.collapse")
				}
				// TODO(mygo 1.0): this handler changes a.queueExpanded, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				a.button(label).Style(style.FontSize(11)).OnClick(func() {
					a.queueExpanded = !a.queueExpanded
				})
			}
		})
		reason := a.queueReason(st)
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(reason).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.QueuePaused {
			// TODO(mygo 1.0): .TextColor(a.pal.Working) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("queue.pausedBadge")).Style(style.FontSize(11), style.TextColor(a.pal.Working))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.FailErr != "" {
			// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(st.FailErr).Style(style.FontSize(11), style.TextColor(a.pal.Blocked), style.MaxLines(3)).Selectable()
		}
		count := 1
		if a.queueExpanded {
			count = len(q)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if draftBusy {
			// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("queue.keepDraft")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		}
		ui.ScrollView().Style(style.MaxHeight(180), style.Gap(Space8)).Children(func() {
			for i := 0; i < count; i++ {
				i, text := i, q[i]
				ui.Row().Style(style.Gap(Space8), style.Align(style.Start)).Children(func() {
					// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(fmt.Sprint(i+1)).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(text).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(3)).Selectable()
					// TODO(mygo 1.0): this handler changes a.queueDetail, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					a.button(S("queue.view")).Style(style.FontSize(11)).
						Label(fmt.Sprintf(S("queue.viewItem"), i+1)).OnClick(func() {
						a.queueDetail = &queueDetailState{key: k, index: i, text: text, queue: q, stale: a.draining[k]}
					})
					a.button(S("queue.take")).Label(fmt.Sprintf(S("queue.takeItem"), i+1)).Style(style.FontSize(11)).Disabled(draftBusy || a.draining[k] || (st.QueueSending && i == 0)).OnClick(func() {
						a.takeQueued(k, i, text)
					})
				})
			}
		})
	})
}
