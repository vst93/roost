package app

import (
	"errors"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

func (a *App) localStorageBanner() {
	if a.local.Err() == nil {
		return
	}
	ui.Row().Style(s.Padding(Space8, Space24), s.Gap(Space8), s.Align(s.Center)).Children(func() {
		ui.Text(S("local.blocked")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked), s.Grow(1))
		a.button(S("local.review")).OnClick(func() {
			a.openLocalRecovery()
		})
	})
}
func (a *App) openLocalRecovery() {
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.paneLabelPanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.closeNewChat()
	a.queueDetail = nil
	a.localRecovery = true
	a.localRecoveryNotice = ""
	a.refresh()
}
func (a *App) retryLocalState() {
	if a.local.Err() == nil {
		return
	}
	for _, busy := range
	// The sealed store cannot have started a send. Still refuse recovery if any
	// request is already active instead of replacing state under its callback.
	a.draining {
		if busy {
			a.localRecoveryNotice = "local.busy"
			a.refresh()
			return
		}
	}
	if err := a.local.RetryLoad(a.selected.Get(), a.composer.Get()); err != nil {
		a.localRecoveryNotice = "local.retryFailed"
		if errors.Is(err, store.ErrLocalDraftConflict) {
			a.localRecoveryNotice = "local.conflict"
		}
		a.refresh()
		return
	}
	a.restorePendingQueues()
	if a.selected.Get().ID != "" {
		a.restoreDraft(a.selected.Get())
	}
	a.localRecovery = false
	a.localRecoveryNotice = ""
	a.toast(S("local.recovered"))
	a.refresh()
}

type localRecoveryViewKey struct {
	open   bool
	notice string
	path   string
}

func (a *App) localRecoveryView() {
	ui.DynamicOn(func() localRecoveryViewKey {
		a.rev.Get()
		return localRecoveryViewKey{open: a.localRecovery, notice: a.localRecoveryNotice, path: a.local.Path()}
	}, func(k localRecoveryViewKey) {
		if !k.open {
			return
		}
		w, h := windowSize()
		ui.Overlay(func() {
			back := a.overlayBack()
			var panel ui.Element
			back.Children(func() {
				panel = a.overlaySurface(ui.Column().Style(s.Width(min(float32(560), w-32)), s.MaxHeight(h-32), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("local.recoveryTitle")).Children(func() {
					ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
						ui.Text(S("local.recoveryTitle")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
						a.button(S("settings.done")).AutoFocus().OnClick(func() {
							a.localRecovery = false
							a.refresh()
						})
					})
					ui.ScrollView().Key("local-recovery-info").Style(s.MaxHeight(max(float32(100), h-180)), s.Width(s.Fill)).Children(func() {
						ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
							ui.Text(S("local.explain")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
							ui.Text(k.path).Style(s.FontSize(11), s.TextColor(a.pal.Text3)).Selectable()
							ui.Text(S("local.repairHint")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
							ui.Text(S("local.retryHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
							if k.notice != "" {
								ui.Text(S(k.notice)).Style(s.FontSize(12), s.TextColor(a.pal.Blocked))
							}
						})
					})
					ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
						a.button(S("local.copyPath")).OnClick(func() {
							if err := a.writeClipboard(a.local.Path()); err != nil {
								a.localRecoveryNotice = "local.copyFailed"
							} else {
								a.localRecoveryNotice = "local.pathCopied"
							}
							a.refresh()
						})
						a.primaryButton(S("local.retry")).OnClick(func() {
							a.retryLocalState()
						})
					})
				})
			})
			close := func() {
				a.localRecovery = false
				a.refresh()
			}
			back.OverlayShortcut(0, ui.KeyEscape, close)
			panel.OnPressOutside(close)
		})
	})
}
