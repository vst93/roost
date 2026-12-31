package app

import (
	"fmt"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"math"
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
			return S("header.new"), func() { a.createSessionFrom(core.Session{}) }, true
		}
	case inventoryHerdr:
		if label, run, ok := a.herdrNewAction(); ok {
			return label, run, true
		}
	}
	return "", nil, false
}

// phoneNewButton floats a visible create action over the phone list and its
// drawer. The old entry lived only inside the header overflow menu, which is
// why "new" looked absent on a phone.
func (a *App) phoneNewButton(label string, run func()) {
	surface := ui.Box().Style(
		style.Width(52), style.Height(52), style.NoShrink(true), style.Radius(RadiusPill),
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

// phoneSidebarHeader is the phone list's top bar: a large page title, then
// Settings and the list overflow. The module switch lives in the bottom dock
// beside the create action, where a thumb reaches it without leaving the list.
func (a *App) phoneSidebarHeader(top float32) {
	ui.Row().Style(style.Height(top+ToolbarHeight), style.Padding(top, Space12, 0, Space12), style.Gap(Space4), style.Align(style.Center)).DragWindow().Children(func() {
		ui.Text(S("tab.sessions")).Style(
			style.FontSize(22), style.FontWeight(style.Bold), style.TextColor(a.pal.Text),
			style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"),
		)
		ui.Show(func() bool {
			a.rev.Get()
			return a.tasksAvailable()
		}, func() {
			a.watchTasksRunning()
			btn := a.mobileLiquidGlassIcon("tasks", S("tasks.title"), a.actionSize())
			btn.Children(func() {
				ui.Dynamic(func() {
					a.rev.Get()
					if a.tasksReview != nil {
						a.tasksReview.Get()
					}
					a.tasksEntryReviewBadge(style.Position(style.Absolute), style.Top(2), style.Right(2))
				})
			})
			btn.OnClick(func() {
				a.openTasks()
			})
		})
		a.mobileLiquidGlassIcon("gear", S("header.settings"), a.actionSize()).OnClick(func() {
			a.openSettings()
		})
		a.sidebarPhoneOverflow(a.inventory.Peek())
	})
}

// phoneModuleDock is the phone list's module switch at the bottom of the page,
// left of the create key: one liquid-glass capsule whose segments are the
// visible modules, each an icon over its name with its attention count. It is
// the phone's own control rather than the desktop bar's segmented strip: it
// sits under the thumb, shows every choice at once so switching is one tap,
// and is left out when only one module is visible.
func (a *App) phoneModuleDock(choices []inventoryKind) {
	if len(choices) <= 1 {
		return
	}
	selectedIndex := 0
	for i, kind := range choices {
		if kind == a.inventory.Peek() {
			selectedIndex = i
			break
		}
	}
	selected := ui.NewSignal(selectedIndex)
	ui.Watch(func() inventoryKind { return a.inventory.Get() }, func(kind, _ inventoryKind) {
		for i, choice := range choices {
			if choice == kind {
				if selected.Peek() != i {
					selected.Set(i)
				}
				return
			}
		}
	})

	cap := ui.Row().Key("phone-module-dock").Style(
		style.Height(52), style.Padding(Space4), style.Gap(Space4),
		style.Grow(1), style.MinWidth(0),
		style.Align(style.Center), style.Radius(RadiusPill),
		style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: Space8, Spread: 0, Color: a.pal.Shadow.Alpha(.16)}),
	).Material(a.pal.segmentedTrack())
	cap = glassSheen(cap, a.pal, nil)
	cap.Role(ui.RoleTabList).Label(S("sidebar.moduleMenu"))
	position := ui.AnimateTo(func() float32 {
		return float32(selected.Get())
	}, lensSlideSpring)
	ui.Effect(func() {
		position.Get()
		if cap.Valid() {
			cap.Repaint()
		}
	})
	cap.Draw(func(p *ui.Painter, r ui.Rect) {
		pos := position.Peek()
		travel := clamp(abs32(pos-float32(selected.Peek()))*lensTravelSwell, 0, 1)
		a.paintPhoneDockLens(p, r, pos, len(choices), travel)
	})
	st := newLocal(func() lensPointerState { return lensPointerState{} })
	ctx := ui.Current()
	reduceMotion := func() bool { return ctx.Preferences().ReduceMotion }
	pick := func(picked int, dragged bool) {
		if picked < 0 || picked >= len(choices) {
			return
		}
		if picked != selected.Peek() {
			kind := choices[picked]
			if a.inventory.Peek() != kind {
				a.setInventory(kind)
				a.tapHaptic()
			} else {
				selected.Set(picked)
			}
		} else if dragged {
			position.Animate(float32(selected.Peek()), lensSlideSpring)
			if cap.Valid() {
				cap.Repaint()
			}
		}
	}
	drag := func(pos float32) {
		position.Animate(pos, lensDragSpring)
		if cap.Valid() {
			cap.Repaint()
		}
	}
	pickAt := func(x float32, dragged bool) {
		b := cap.Bounds()
		picked := int(math.Round(float64(clamp(lensPointerPosition(x, b.W, len(choices)), 0, float32(len(choices)-1)))))
		pick(picked, dragged)
	}
	cancel := func() {
		position.Animate(float32(selected.Peek()), lensSlideSpring)
		if cap.Valid() {
			cap.Repaint()
		}
	}
	bindLensPointer(cap, cap, len(choices), st, reduceMotion, drag, pickAt, cancel)
	cap.Children(func() {
		for i, kind := range choices {
			i, kind := i, kind
			isSelected := func() bool { return selected.Get() == i }
			label := inventoryLabel(kind)
			seg := ui.ButtonBase().Style(
				style.Height(TouchTarget), style.Padding(0, Space4),
				style.Grow(1), style.Basis(0), style.MinWidth(0),
				style.Align(style.Center), style.Justify(style.Center),
				style.Radius(RadiusPill),
				style.Pressed(style.Scale(.94)),
				ui.Animate(colourTransition()),
			).Label(label).Tooltip(label).Role(ui.RoleTab).AccessSelected(isSelected).FocusRing(true)
			seg.Children(func() {
				ui.Column().Style(style.Gap(Space4), style.Align(style.Center), style.Justify(style.Center), style.MinWidth(0)).Children(func() {
					ui.Box().Style(style.Width(24), style.Height(20), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Icon(icon(phoneModuleGlyph(kind))).Style(
							style.Width(18), style.Height(18), style.NoShrink(true),
							style.Dynamic(func() style.Attr {
								if isSelected() {
									return style.TextColor(a.pal.AccentText)
								}
								return style.TextColor(a.pal.Text2)
							}),
						)
						ui.Dynamic(func() {
							a.rev.Get()
							count, urgent := a.inventoryAttention(kind)
							if count <= 0 {
								return
							}
							bg, ink := a.pal.AccentFill, a.pal.OnAccent
							if urgent {
								bg, ink = a.pal.Blocked, a.pal.Bg
							}
							ui.Text(attentionBadgeText(count)).Style(
								style.Position(style.Absolute), style.Top(-2), style.Right(-4),
								style.FontSize(9), style.FontWeight(style.Bold), style.FixedLineHeight(12),
								style.TextColor(ink), style.Background(bg), style.Padding(0, Space4),
								style.Radius(RadiusPill), style.NoShrink(true),
							)
						})
					})
					ui.Text(label).Style(
						style.FontSize(10), style.FontWeight(style.Semibold), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0),
						style.Dynamic(func() style.Attr {
							if isSelected() {
								return style.TextColor(a.pal.AccentText)
							}
							return style.TextColor(a.pal.Text2)
						}),
					)
				})
			})
			bindLensPointer(seg, cap, len(choices), st, reduceMotion, drag, pickAt, cancel)
			seg.OnClick(func() {
				if a.inventory.Peek() != kind {
					a.setInventory(kind)
					a.tapHaptic()
				}
			})
		}
	})
}

// paintPhoneDockLens draws the dock's travelling selection: a clear pane of
// liquid glass that swells slightly as it moves between modules and settles
// into a faintly accent-tinted lens. Keeping one lens behind the segments,
// instead of framing each selected segment with its own fill and border, is
// what makes the three-up switch read as one light surface.
func (a *App) paintPhoneDockLens(p *ui.Painter, r ui.Rect, position float32, count int, travel float32) {
	a.paintGlassSelectorLens(p, r, position, count, travel, 1)
}

// phoneDockLensBox uses the segment's centre and size. The resting lens fills
// the segment's 44-point face; while moving it swells around its centre so it
// clears the neighbouring segments without changing the dock's height.
func phoneDockLensBox(r ui.Rect, position float32, count int, travel float32) (ui.Rect, float32) {
	inset, gap := float32(Space4), float32(Space4)
	width := max(0, (r.W-2*inset-gap*float32(count-1))/float32(count))
	height := max(0, r.H-2*inset)
	left := r.X + inset + position*(width+gap)
	centerX := left + width/2
	centerY := r.Y + r.H/2
	w := width * (1 + .09*travel)
	h := height * (1 + .16*travel)
	box := ui.Rect{X: centerX - w/2, Y: centerY - h/2, W: w, H: h}
	return box, h / 2
}

// phoneModuleGlyph is the mark a module wears in the phone dock. The two
// source modules use their vendors' own marks; History is roost's own
// gathering of saved agents, so it keeps the set's history clock.
func phoneModuleGlyph(kind inventoryKind) string {
	switch kind {
	case inventoryHerdr:
		return "herdr-logo"
	case inventoryHistory:
		return "history"
	default:
		return "hermes-logo"
	}
}

// phoneListBottomBar is the phone list's bottom bar: the module dock on the
// left when there are modules to switch between, and the create key on the
// right. It sits in the layout under the list rather than floating over it, so
// the last row and the connection footer stay clear of it, and a thumb reaches
// both controls without leaving the list.
func (a *App) phoneListBottomBar() {
	label, run, hasNew := a.phoneNewActionFor(a.inventory.Peek())
	choices := a.inventoryChoices()
	if len(choices) <= 1 && !hasNew {
		return
	}
	ui.Row().Key("phone-list-bottom-bar").Style(
		style.Width(style.Fill), style.NoShrink(true), style.Padding(Space4, Space16, Space12, Space16),
		style.Align(style.Center), style.Gap(Space12),
	).Children(func() {
		ui.DynamicOn(func() string {
			a.rev.Get()
			return a.inventoryChoicesKey()
		}, func(_ string) {
			a.phoneModuleDock(a.inventoryChoices())
		})
		if len(choices) <= 1 {
			ui.Spacer().PassThrough(true)
		}
		if hasNew {
			a.phoneNewButton(label, run)
		}
	})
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

// mobileTopFade is the phone title bar's backdrop: a progressive blur and
// canvas tint that fade together into the page below. Unlike a hard scroll
// edge it draws no bottom rule, so the status bar, the title row and the page
// read as one continuous surface while the system glyphs keep a calm
// background. The fade covers the status bar inset and the header row and
// trails off below the header instead of cutting the content off at a line.
type mobileTopFade struct {
	bg   style.Color
	blur float32
}

func (m mobileTopFade) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if box.W <= 0 || box.H <= 0 {
		return
	}
	if p.Preferences().ReduceTransparency {
		p.FillRadii(box, radii, m.bg)
		return
	}
	mask := ui.LinearGradient{From: style.RGBA(0, 0, 0, 1), To: style.RGBA(0, 0, 0, 0), Angle: 180}
	glass.Blur{Radius: m.blur, Mask: &mask}.PaintMaterial(p, box, radii)
	p.FillGradient(box, ui.LinearGradient{From: m.bg.Alpha(.88), To: m.bg.Alpha(0), Angle: 180}, 0)
}

// mobileHeaderBackdrop lays the phone's blended title bar under the header
// controls and over the page body. The page still extends under it, so the
// transcript keeps its full height and scrolls into the blur rather than
// starting below an opaque band. The header controls sit above it (ZIndex 2),
// so they stay sharp while only what scrolls behind them is softened.
func (a *App) mobileHeaderBackdrop(bar ui.TitleBar, safeTop float32) {
	if !a.phone() {
		return
	}
	top := a.headerTop(bar)
	height := safeTop + top + ToolbarHeight + Space16
	ui.Box().Key("phone-header-backdrop").Style(
		style.Position(style.Absolute), style.Top(-safeTop), style.Left(0), style.Right(0),
		style.Height(height), style.ZIndex(1),
	).Material(mobileTopFade{bg: a.pal.conversationCanvas(), blur: 18}).IgnoreInput(true)
}
