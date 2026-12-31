package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// On a phone, tap-opened menus and popovers are centered modal cards instead
// of panels anchored beside the control that opened them: a thumb covers the
// button, and a panel below it is both small and easy to miss. They share one
// transition so every card appears and leaves the same way.

type appMenu struct {
	items []*appMenuItem
}

type appMenuItem struct {
	label, subtitle, trailing string
	onClick                   func()
	disabled, checked, danger bool
	separator                 bool
}

func (m *appMenu) Item(label string) *appMenuItem {
	it := &appMenuItem{label: label}
	m.items = append(m.items, it)
	return it
}

func (m *appMenu) Separator() {
	m.items = append(m.items, &appMenuItem{separator: true})
}

func (it *appMenuItem) OnClick(fn func()) *appMenuItem {
	it.onClick = fn
	return it
}

func (it *appMenuItem) Disabled(v bool) *appMenuItem {
	it.disabled = v
	return it
}

func (it *appMenuItem) Checked(v bool) *appMenuItem {
	it.checked = v
	return it
}

func (it *appMenuItem) Danger() *appMenuItem {
	it.danger = true
	return it
}

func (it *appMenuItem) Subtitle(s string) *appMenuItem {
	it.subtitle = s
	return it
}

func (it *appMenuItem) Trailing(s string) *appMenuItem {
	it.trailing = s
	return it
}

func (m *appMenu) addTo(um *ui.Menu) {
	for _, it := range m.items {
		if it.separator {
			um.Separator()
			continue
		}
		mi := um.Item(it.label)
		if it.disabled {
			mi.Disabled(true)
		}
		if it.checked {
			mi.Checked(true)
		}
		if it.danger {
			mi.Danger()
		}
		if it.subtitle != "" {
			mi.Subtitle(it.subtitle)
		}
		if it.trailing != "" {
			mi.Trailing(it.trailing)
		}
		if it.onClick != nil {
			fn := it.onClick
			mi.OnClick(fn)
		}
	}
}

// contextMenu attaches a row's context menu using the same presentation as
// the app's menu buttons: drawn in the window on a desktop, and a centered
// modal card on a phone. A phone opens it from a long press; a desktop from
// the secondary button or the menu key.
func (a *App) contextMenu(el ui.Element, build func(*appMenu)) ui.Element {
	if a.phone() {
		open := ui.NewSignal(false)
		ui.ContextMenuBase(el, open)
		a.phoneMenuDialog(open, ui.PopoverMenuButtonOptions{}, build)
		return el
	}
	return el.PopoverMenu(func(um *ui.Menu) {
		m := &appMenu{}
		build(m)
		m.addTo(um)
		um.Style(a.glassMenuPanel()...)
		um.ItemStyle(a.glassMenuItem()...)
	})
}

// menuButton keeps the desktop's anchored popover menu and gives a phone a
// centered dialog built from the same items.
func (a *App) menuButton(el ui.Element, build func(*appMenu), opts ...ui.PopoverMenuButtonOptions) ui.Element {
	if !a.phone() {
		return el.PopoverMenuButton(func(um *ui.Menu) {
			m := &appMenu{}
			build(m)
			m.addTo(um)
		}, opts...)
	}
	var opt ui.PopoverMenuButtonOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	open := opt.Open
	if open == nil {
		open = ui.NewSignal(false)
	}
	el = el.HasPopup(ui.PopupDialog).Expanded(open)
	el.OnClick(func() {
		open.Set(!open.Peek())
	})
	a.phoneMenuDialog(open, opt, build)
	return el
}

func (a *App) phoneMenuDialog(open *ui.Signal[bool], opt ui.PopoverMenuButtonOptions, build func(*appMenu)) {
	a.phoneDialogWith(open, func(panel ui.Element) {
		w, h := windowSize()
		maxW := min(float32(340), max(w-2*Space16, 0))
		maxH := max(h-2*Space32, TouchTarget+2*Space8)
		panel.Style(
			style.Width(maxW), style.MaxWidth(maxW), style.MaxHeight(maxH),
			style.Padding(Space8), style.Gap(Space4), style.Radius(RadiusPanel),
			style.Overflow(style.Clip), style.Margin(0),
			style.Background(a.pal.Panel), style.BorderWidth(1), style.BorderColor(a.pal.Stroke),
		)
		m := &appMenu{}
		build(m)
		ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(max(maxH-2*Space8, TouchTarget))).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(Space4)).Children(func() {
				for _, it := range m.items {
					if it.separator {
						ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Margin(Space4, Space8), style.Background(a.pal.Stroke))
						continue
					}
					row := ui.ButtonBase().Style(
						style.Width(style.Fill), style.MinHeight(TouchTarget), style.Padding(Space4, Space12),
						style.Gap(Space8), style.Align(style.Center), style.Justify(style.Start),
						style.Radius(RadiusControl), style.Background(style.Transparent),
						style.Hover(style.Background(a.pal.hoverWash())),
						style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.99)),
						ui.Animate(colourTransition()),
					).Label(it.label).Disabled(it.disabled)
					if it.checked {
						row.Children(func() {
							ui.Icon(icon("check")).Style(style.Width(14), style.Height(14), style.TextColor(a.pal.AccentText), style.NoShrink(true))
						})
					}
					row.Children(func() {
						ink := a.pal.Text
						if it.danger {
							ink = a.pal.Danger
						}
						col := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0))
						col.Children(func() {
							ui.Text(it.label).Style(style.FontSize(FontBodySm), style.TextColor(ink), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
							if it.subtitle != "" {
								ui.Text(it.subtitle).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
							}
						})
						if it.trailing != "" {
							ui.Text(it.trailing).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.NoShrink(true))
						}
					})
					item := it
					row.OnClick(func() {
						if item.disabled {
							return
						}
						open.Set(false)
						if item.onClick != nil {
							item.onClick()
						}
					})
				}
			})
		})
	})
}

// popover is PopoverBase on a desktop and a centered modal card on a phone.
func (a *App) popover(anchor ui.Element, open *ui.Signal[bool], fn func(panel ui.Element), place ...ui.Placement) {
	if !a.phone() {
		ui.PopoverBase(anchor, open, fn, place...)
		return
	}
	a.phoneDialogWith(open, fn)
}

// phoneDialogWith centers a popover's own content in a modal card with the
// shared pop-in and pop-out transition.
func (a *App) phoneDialogWith(open *ui.Signal[bool], build func(panel ui.Element)) {
	w, h := windowSize()
	maxW := min(float32(360), max(w-2*Space16, 0))
	maxH := max(h-2*Space32, TouchTarget*3)
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		scrim := style.RGBA(0, 0, 0, .34)
		if a.pal.isLight() {
			scrim = style.RGBA(0, 0, 0, .20)
		}
		backdrop.Style(style.Background(scrim), style.Padding(Space16))
		panel.Style(
			style.Width(maxW), style.MaxWidth(maxW), style.MaxHeight(maxH),
			style.Radius(RadiusPanel), style.Overflow(style.Clip), style.Margin(0),
		)
		build(panel)
		panel.Style(
			style.Width(maxW), style.MaxWidth(maxW), style.MaxHeight(maxH),
			style.Radius(RadiusPanel), style.Overflow(style.Clip), style.Margin(0),
		)
		a.animatePhonePopup(panel)
	})
}

func (a *App) animatePhonePopup(panel ui.Element) {
	if reduceMotionNow() {
		return
	}
	panel.Style(
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: MotionOverlay, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
		style.Enter(style.Opacity(0), style.Scale(.94), style.Y(10)),
		style.Exit(style.Opacity(0), style.Scale(.97), style.Y(6)),
	)
}
