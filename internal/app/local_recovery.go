package app

import (
	"errors"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

func (a *App) localStorageBanner() {
	if a.local.Err() == nil {
		return
	}
	ui.Row().Style(s.Padding(Space8, Space24), s.Gap(Space8), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.closePalette()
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
	// The sealed store cannot have started a send. Still refuse recovery if any
	// request is already active instead of replacing state under its callback.
	for _, busy := range a.draining {
		if busy {
			a.localRecoveryNotice = "local.busy"
			return
		}
	}
	if err := a.local.RetryLoad(a.selected, a.composer.Get()); err != nil {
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
func (a *App) localRecoveryView() {
	c := ui.Current()
	if !a.localRecovery {
		return
	}
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	w, h := windowSize(c)
	ui.Overlay(func() {
		back := a.overlayBack()
		var panel ui.Element
		back.Children(func() {
			// TODO(mygo 1.0): .Width(min(float32(560), w-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .MaxHeight(h - 32) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			panel = a.overlaySurface(ui.Column().Style(s.Width(min(float32(560), w-32)), s.MaxHeight(h-32), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("local.recoveryTitle")).Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("local.recoveryTitle")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
					// TODO(mygo 1.0): this handler changes a.localRecovery, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					a.button(S("settings.done")).AutoFocus().OnClick(func() {
						a.localRecovery = false
					})
				})
				// TODO(mygo 1.0): .MaxHeight(max(float32(100), h-180)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.ScrollView().Key("local-recovery-info").Style(s.MaxHeight(max(float32(100), h-180)), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
						// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(S("local.explain")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
						// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(a.local.Path()).Style(s.FontSize(11), s.TextColor(a.pal.Text3)).Selectable()
						// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(S("local.repairHint")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
						// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(S("local.retryHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if a.localRecoveryNotice != "" {
							// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(S(a.localRecoveryNotice)).Style(s.FontSize(12), s.TextColor(a.pal.Blocked))
						}
					})
				})
				ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
					// TODO(mygo 1.0): this handler changes a.localRecoveryNotice, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					a.button(S("local.copyPath")).OnClick(func() {
						if err := mygo.Clipboard.Write(transfer.TextData(a.local.Path()), mygo.ClipboardOptions{}); err != nil {
							a.localRecoveryNotice = "local.copyFailed"
						} else {
							a.localRecoveryNotice = "local.pathCopied"
						}
					})
					a.primaryButton(S("local.retry")).OnClick(func() {
						a.retryLocalState()
					})
				})
			})
		})
		// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
		close := func() {
			a.localRecovery = false
		}
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}
