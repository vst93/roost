package app

import (
	"fmt"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"time"
)

// openMobileDrawer shows the session list as a side drawer over the open
// conversation, keeping the selected session open underneath. Switching to
// another row swaps the conversation and closes the drawer; the conversation
// behind never unmounts, so its scroll and editor keep their state.
func (a *App) openMobileDrawer() {
	if !a.phone() || a.mobileDrawer == nil {
		return
	}
	a.drawerCloseSeq++
	// The drawer opens on the current selection; clearing the indicator keeps
	// a selection slide from an earlier switch from replaying on open.
	a.sidebarIndicator = selectionIndicator{}
	a.mobileDrawer.Set(true)
	a.tapHaptic()
	a.refresh()
}

func (a *App) closeMobileDrawer() {
	if a.mobileDrawer == nil || !a.mobileDrawer.Get() {
		return
	}
	a.drawerCloseSeq++
	a.mobileDrawer.Set(false)
	a.refresh()
}

// dismissMobileDrawerForNavigation closes the drawer when navigation leaves a
// row, unless a row click asked to keep it open for its selection transition.
func (a *App) dismissMobileDrawerForNavigation() {
	if a.keepMobileDrawer {
		return
	}
	if a.mobileDrawer != nil && a.mobileDrawer.Get() {
		a.mobileDrawer.Set(false)
	}
}

// openFromDrawer switches to a session picked in the phone drawer: the row's
// selection highlight slides to it while the drawer is still open, then the
// drawer closes so the new conversation is revealed instead of snapping.
func (a *App) openFromDrawer(k core.SessionKey) {
	if !a.phone() || !a.mobileDrawerOpen() {
		a.open(k)
		return
	}
	if a.hasSel.Get() && a.selected.Get() == k {
		a.closeMobileDrawer()
		a.open(k)
		return
	}
	a.keepMobileDrawer = true
	a.open(k)
	a.keepMobileDrawer = false
	if a.mobileDrawerOpen() && a.hasSel.Get() && a.selected.Get() == k {
		a.closeMobileDrawerAfter(MotionDuration)
	}
}

func (a *App) closeMobileDrawerAfter(delay time.Duration) {
	c := a.viewCtx.Load()
	if c == nil {
		a.closeMobileDrawer()
		return
	}
	a.drawerCloseSeq++
	seq := a.drawerCloseSeq
	c.After(delay, func() {
		if seq == a.drawerCloseSeq && a.mobileDrawerOpen() {
			a.closeMobileDrawer()
		}
	})
}

func (a *App) mobileDrawerOpen() bool {
	return a.mobileDrawer != nil && a.mobileDrawer.Get()
}

// mobileDrawerOverlay draws the phone's side drawer above the conversation
// page and its header. A keyed layer keeps the list mounted while the drawer is
// open instead of rebuilding it on every revision.
func (a *App) mobileDrawerOverlay() {
	if !a.phone() || a.mobileDrawer == nil {
		return
	}
	ui.DynamicOn(func() bool {
		a.rev.Get()
		return a.screen.Get() == ScreenChat && a.hasSel.Get() && a.mobileDrawer.Get()
	}, func(open bool) {
		if !open {
			return
		}
		a.mobileDrawerView()
	})
}

func (a *App) mobileDrawerView() {
	c := ui.Current()
	w, h := windowSize()
	if w <= 0 || h <= 0 {
		return
	}
	drawerW := min(float32(360), w-56)
	if drawerW < 220 {
		drawerW = max(0, w-32)
	}
	bar := c.TitleBar().Peek()
	ui.Overlay(func() {
		// Scrim and panel are siblings under the overlay's layer root. A panel
		// nested inside a newly created scrim wrapper cannot run its own Enter
		// transition, so the drawer used to flash in at x=0; as a direct layer
		// child both its arrival and departure slide from the leading edge.
		scrim := ui.Column().Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
		).Modal()
		// No full-screen blur under the drawer: blurring the whole page on every
		// slide frame was the drawer's stutter. A flat scrim keeps the slide
		// smooth and still dims what it covers.
		scrimStyle := style.RGBA(0, 0, 0, .34)
		if a.pal.isLight() {
			scrimStyle = style.RGBA(0, 0, 0, .20)
		}
		if !ui.Untrack(c.Preferences).ReduceMotion {
			anim := ui.Animation{Duration: MotionOverlay, Ease: ui.EaseOut}
			scrim.Style(ui.Animate(&ui.Transition{Animation: anim, Opacity: true}), style.Background(scrimStyle), style.Enter(style.Opacity(0)), style.Exit(style.Opacity(0)))
		} else {
			scrim.Style(style.Background(scrimStyle))
		}
		scrim.Children(func() {
			ui.Box().Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
			).OnClick(func() { a.closeMobileDrawer() })
		})
		safe := c.SafeArea()
		panel := ui.Column().Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(drawerW),
			style.Radius(0, RadiusPanel, RadiusPanel, 0), style.Overflow(style.Clip),
			style.Background(a.pal.Panel), style.BorderWidth(1), style.BorderColor(a.pal.Stroke),
			// The drawer is an overlay over the whole window, so the root's
			// safe-area padding does not reach it: keep its header below the
			// system status bar and its foot above the home indicator itself.
			style.Dynamic(func() style.Attr {
				area := safe.Get()
				return style.Of(style.Padding(area.Top, 0, area.Bottom, 0))
			}),
		)
		if !ui.Untrack(c.Preferences).ReduceMotion {
			panel = slideDrawerIn(panel, drawerW, ui.Animation{Duration: MotionOverlay, Ease: ui.EaseOut})
		}
		panel.Children(func() {
			a.sidebar(bar)
		})
		// Escape closes the drawer before the system back returns to the list.
		panel.OverlayShortcut(0, ui.KeyEscape, func() { a.closeMobileDrawer() })
	})
}

// phoneNewActionFor is the current inventory's create action: a new
// conversation for Hermes, or a new workspace for herdr. It backs both the
// visible floating action button on the phone list and the list overflow menu.
func (a *App) phoneNewActionFor(kind inventoryKind) (label string, run func(), ok bool) {
	switch kind {
	case inventoryHermes:
		if len(a.client.Creatable()) > 0 {
			return S("header.new"), func() { a.openNewChat() }, true
		}
	case inventoryHerdr:
		from := a.newTerminalTarget()
		if a.workspaceCreator(from.Source) != nil {
			return S("workspace.new"), func() { a.createWorkspace(from) }, true
		}
	}
	return "", nil, false
}

// phoneNewButton floats a visible create action over the phone list and its
// drawer. The old entry lived only inside the header overflow menu, which is
// why "new" looked absent on a phone.
func (a *App) phoneNewButton(label string, run func()) {
	surface := ui.Box().Style(
		style.Width(52), style.Height(52), style.Radius(RadiusPill),
	).Material(a.pal.glassSurface(.62, .58))
	surface = a.pal.Elevation(surface)
	surface.Children(func() {
		b := ui.ButtonBase().Style(
			style.Width(52), style.Height(52), style.Align(style.Center), style.Justify(style.Center),
			style.Radius(RadiusPill), style.Hover(style.Background(a.pal.hoverWash())),
			style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.94)), ui.Animate(colourTransition()),
		).Label(label).Tooltip(label).Disabled(func() bool { return a.creatingTerminal }).FocusRing(true)
		b.Children(func() {
			ui.Icon(icon("plus")).Style(style.Width(22), style.Height(22), style.TextColor(a.pal.Text))
		})
		b.OnClick(func() {
			a.tapHaptic()
			run()
		})
	})
}

// phoneSidebarHeader is the phone list's top bar: a large page title, the
// current module as a compact menu instead of a full-width segmented strip,
// then Settings and the list overflow. Pulling the module switch into a menu
// leaves the row a comfortable thumb height and keeps the title readable at
// 320 points.
func (a *App) phoneSidebarHeader(top float32) {
	ui.Row().Style(style.Height(top+ToolbarHeight), style.Padding(top, Space12, 0, Space12), style.Gap(Space4), style.Align(style.Center)).DragWindow().Children(func() {
		ui.Text(S("tab.sessions")).Style(
			style.FontSize(22), style.FontWeight(style.Bold), style.TextColor(a.pal.Text),
			style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"),
		)
		ui.DynamicOn(func() string {
			a.rev.Get()
			return a.inventoryChoicesKey() + "|" + itoa(int(a.inventory.Peek()))
		}, func(_ string) {
			choices := a.inventoryChoices()
			current := a.inventory.Peek()
			if len(choices) > 1 {
				a.phoneModuleButton(current, choices)
				return
			}
			// One module is already the only one shown; a quiet pill names it
			// without pretending to be a switch.
			ui.Text(inventoryLabel(current)).Style(
				style.FontSize(FontLabel), style.FontWeight(style.Bold), style.TextColor(a.pal.Text3),
				style.Padding(Space4, Space8), style.Radius(RadiusPill), style.Background(a.pal.Elevated.Alpha(.22)),
				style.NoShrink(true),
			)
		})
		a.glassIconSquare("gear", S("header.settings"), a.actionSize()).OnClick(func() {
			a.openSettings()
		})
		a.sidebarPhoneOverflow(a.inventory.Peek())
	})
}

func (a *App) phoneModuleButton(current inventoryKind, choices []inventoryKind) {
	label := inventoryLabel(current)
	b := ui.ButtonBase().Style(
		style.Height(a.actionSize()), style.Padding(0, Space8), style.Gap(Space4),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		style.Radius(RadiusPill), style.Pressed(style.Scale(.95)),
		ui.Animate(colourTransition()),
	).Label(label).Tooltip(S("sidebar.moduleMenu"))
	b.Material(a.pal.controlGlass())
	b.FocusRing(true)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(FontBodySm), style.FontWeight(style.Medium), style.TextColor(a.pal.Text), style.MaxLines(1))
		ui.Dynamic(func() {
			a.rev.Get()
			count, urgent := a.inventoryAttention(current)
			if count <= 0 {
				return
			}
			bg, ink := a.pal.AccentFill, a.pal.OnAccent
			if urgent {
				bg, ink = a.pal.Blocked, a.pal.Bg
			}
			ui.Text(attentionBadgeText(count)).Style(style.FontSize(10), style.FontWeight(style.Bold), style.FixedLineHeight(14), style.TextColor(ink), style.Background(bg), style.Padding(0, Space4), style.Radius(RadiusPill), style.NoShrink(true)).AccessHidden(true)
		})
		ui.Icon(icon("chevron-down")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.Text2), style.NoShrink(true))
	})
	a.menuButton(b, func(m *appMenu) {
		for _, kind := range choices {
			kind := kind
			itemLabel := inventoryLabel(kind)
			if n, _ := a.inventoryAttention(kind); n > 0 {
				itemLabel = fmt.Sprintf("%s (%d)", itemLabel, n)
			}
			m.Item(itemLabel).Checked(kind == current).OnClick(func() {
				if a.inventory.Peek() != kind {
					a.setInventory(kind)
					a.tapHaptic()
				}
			})
		}
	}, a.glassMenu())
}

// phoneSidebarToolbar is the list's action row on a phone. With the module
// switch and overflow moved up into the header, the search capsule gets the
// full row beside the filter and alert controls, and the filtered count stays
// on the same line.
func (a *App) phoneSidebarToolbar(kind inventoryKind) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(Space4, Space12, Space8, Space12), style.Gap(Space8), style.Align(style.Center)).Children(func() {
		a.sidebarSearchField(kind)
		a.sidebarCountInline()
		if n := len(a.client.Asks()); n > 0 {
			a.glassIconSquare("alert", S("requests.title"), a.actionSize()).Tooltip(fmt.Sprintf(S("requests.count"), n)).OnClick(func() {
				a.openRequests()
			})
		} else if n := len(a.needsSessions()); n > 0 {
			a.glassIconSquare("alert", S("sidebar.nextNeedsLabel"), a.actionSize()).Tooltip(fmt.Sprintf(S("sidebar.nextNeeds"), n)).OnClick(func() {
				a.nextNeeds()
			})
		}
		a.sidebarFilterButton()
	})
}

// clearFocusOnPhone drops the keyboard focus when a phone switches pages or
// opens another conversation, so no keyboard lingers from the previous view.
func (a *App) clearFocusOnPhone() {
	if !a.phone() {
		return
	}
	c := a.viewCtx.Load()
	if c != nil && c.FocusTakesText() {
		c.ClearFocus()
	}
}

// mobileStatusBarGlass covers the system status bar area with a frosted
// translucent cap. On a phone the conversation body runs up to the window's
// top edge, so scrolling text passes behind this glass and remains faintly
// readable through it instead of being cut off by an opaque strip.
func (a *App) mobileStatusBarGlass() {
	if !a.phone() {
		return
	}
	c := ui.Current()
	safe := c.SafeArea()
	ui.Show(func() bool { return safe.Get().Top > 0 }, func() {
		ui.Overlay(func() {
			ui.Box().Style(
				style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0),
				style.Dynamic(func() style.Attr { return style.Of(style.Height(safe.Get().Top)) }),
			).Material(glass.ScrollEdge{Hard: true, Background: a.pal.conversationCanvas()}).IgnoreInput(true)
		})
	})
}
