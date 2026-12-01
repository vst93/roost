package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

func (a *App) readingFocusUnavailable() string {
	if a.screen != ScreenChat {
		return "help.returnChat"
	}
	if !a.hasSel {
		return "help.selectConversation"
	}
	if a.termOpen && !a.readingFocus {
		return "readingFocus.closeTerminal"
	}
	return ""
}

// A layout choice, not a queue pause or an approval. Persist before hiding the
// editor; a failed write leaves both the visible editor and target unchanged.
func (a *App) toggleReadingFocus() {
	if a.navigationBlocked() || a.readingFocusUnavailable() != "" {
		return
	}
	if !a.readingFocus {
		if a.local.Err() != nil || !a.persistDraft() {
			a.toastErr(S("readingFocus.saveFailed"))
			return
		}
		a.syncAskDrafts()
		a.composerFocus = false
		a.queueConfirm = queueConfirmState{} // reopening must not revive a hidden confirmation
	}
	a.readingFocus = !a.readingFocus
	a.refresh()
}

// focusQueueState is the one-word delivery state in the focus layout's summary
// line. It keeps the same distinction as queueDeliveryOf (R26): a leftover
// sending marker is "unconfirmed", not "sending", and a failed send is "failed",
// not "unconfirmed" — a person reading the summary has to know which of the
// three they are looking at before they touch the queue.
func focusQueueState(st store.SessionLocal, sending bool) string {
	switch {
	case sending:
		return "readingFocus.sending"
	case st.Failed != "" || st.FailErr != "":
		return "readingFocus.failed"
	case st.QueueSending:
		return "readingFocus.uncertain"
	case st.QueuePaused:
		return "readingFocus.paused"
	case st.QueueWait:
		return "readingFocus.waiting"
	default:
		return "readingFocus.armed"
	}
}

func (a *App) readingFocusView(c *ui.Context) {
	if !a.readingFocus || !a.hasSel {
		return
	}
	st := a.local.Get(a.selected)
	asks := len(a.asksOf(a.selected))
	ui.Column(c.Key("reading-focus-summary")).Padding(Space8, Space24, Space12, Space24).Gap(Space8).
		BorderWidth(1, 0, 0, 0).BorderColor(a.pal.Hairline).Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, S("readingFocus.title")).FontSize(11).Bold().TextColor(a.pal.Text2).Grow(1)
			if asks > 0 && ui.Button(c, S("requests.short")).Label(S("requests.title")).FontSize(11).Clicked() {
				a.openRequests()
			}
			if ui.Button(c, S("readingFocus.exit")).FontSize(11).Clicked() {
				a.toggleReadingFocus()
			}
		})
		var status []string
		if a.composer != "" {
			label := "composer.saved"
			if st.Draft != a.composer || a.local.Err() != nil {
				label = "composer.unsaved"
			}
			status = append(status, S(label))
		}
		if asks > 0 {
			status = append(status, fmt.Sprintf(S("readingFocus.asks"), asks))
		}
		if len(st.Queue) > 0 || st.QueueSending || st.QueueWait {
			status = append(status, fmt.Sprintf(S("readingFocus.queue"), len(st.Queue), S(focusQueueState(st, a.draining[a.selected]))))
		}
		if len(status) > 0 {
			ui.Text(c, strings.Join(status, " · ")).FontSize(11).TextColor(a.pal.Text2)
		}
		ui.Text(c, S("readingFocus.hint")).FontSize(11).TextColor(a.pal.Text3)
	})
}
