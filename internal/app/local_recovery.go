package app

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

func (a *App) localStorageBanner(c *ui.Context) {
	if a.local.Err() == nil {
		return
	}
	ui.Row(c).Padding(6, 18).Gap(Space8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, S("local.blocked")).FontSize(11).TextColor(a.pal.Blocked).Grow(1)
		if ui.Button(c, S("local.review")).Clicked() {
			a.openLocalRecovery()
		}
	})
}
func (a *App) openLocalRecovery() {
	a.readingFocus = false
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.closePalette()
	a.closeNewChat()
	a.groupManager = nil
	a.bookmarkPanel = nil
	a.queueDetail = nil
	a.localRecovery = true
	a.localRecoveryNotice = ""
	a.refresh()
}
func (a *App) retryLocalState() {
	if a.local.Err() == nil {
		return
	}
	// The sealed store cannot have started a send. Still refuse recovery if any
	// request is already active instead of replacing state under its callback.
	for _, busy := range a.draining {
		if busy {
			a.localRecoveryNotice = "local.busy"
			return
		}
	}
	if err := a.local.RetryLoad(a.selected, a.composer); err != nil {
		a.localRecoveryNotice = "local.retryFailed"
		if errors.Is(err, store.ErrLocalDraftConflict) {
			a.localRecoveryNotice = "local.conflict"
		}
		return
	}
	if a.selected.ID != "" {
		a.restoreDraft(a.selected)
	}
	a.localRecovery = false
	a.localRecoveryNotice = ""
	a.toast(S("local.recovered"))
	a.refresh()
}
func (a *App) localRecoveryView(c *ui.Context) {
	if !a.localRecovery {
		return
	}
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().Modal().Background(ui.RGBA(0, 0, 0, .55))
		back.Children(func() {
			a.overlaySurface(c, ui.Column(c).Width(min(float32(560), w-32)).MaxHeight(h-32).Padding(16).Gap(Space12).
				Radius(12)).Border(1, a.pal.Hairline).Role(ui.RoleDialog).Label(S("local.recoveryTitle")).Children(func() {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, S("local.recoveryTitle")).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
					if ui.Button(c, S("settings.done")).AutoFocus().Clicked() {
						a.localRecovery = false
					}
				})
				ui.Scroll(c.Key("local-recovery-info")).MaxHeight(max(float32(100), h-180)).FillWidth().Children(func() {
					ui.Column(c).Gap(Space12).FillWidth().Children(func() {
						ui.Text(c, S("local.explain")).FontSize(12).TextColor(a.pal.Text2)
						ui.Text(c, a.local.Path()).FontSize(11).TextColor(a.pal.Text3).Selectable()
						ui.Text(c, S("local.repairHint")).FontSize(12).TextColor(a.pal.Text2)
						ui.Text(c, S("local.retryHint")).FontSize(11).TextColor(a.pal.Text3)
						if a.localRecoveryNotice != "" {
							ui.Text(c, S(a.localRecoveryNotice)).FontSize(12).TextColor(a.pal.Blocked)
						}
					})
				})
				ui.Row(c).Gap(Space8).Wrap().Children(func() {
					if ui.Button(c, S("local.copyPath")).Clicked() {
						if err := mygo.Clipboard.Write(transfer.TextData(a.local.Path()), mygo.ClipboardOptions{}); err != nil {
							a.localRecoveryNotice = "local.copyFailed"
						} else {
							a.localRecoveryNotice = "local.pathCopied"
						}
					}
					if ui.PrimaryButton(c, S("local.retry")).Clicked() {
						a.retryLocalState()
					}
				})
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) {
			a.localRecovery = false
		}
	})
}
