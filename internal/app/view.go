package app

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// View is the window's whole interface, rebuilt from the state on every frame.
func (a *App) View(c *ui.Context) {
	// Without a window there is no UI thread, so update() queues its callbacks
	// instead of running them on a worker: this is where they run, before the
	// frame reads any of the state they set.
	a.drainPending()
	defer a.syncAskDrafts()
	defer a.expireRequestReveal(a.requestReveal)
	c.SetTheme(a.theme)
	a.shortcuts(c)
	// Paint an opaque base for the sidebar and translucent controls.
	c.Root().Background(a.pal.conversationCanvas())

	if a.screen == ScreenSettings {
		a.settingsView(c)
		a.paletteView(c)
		a.localRecoveryView(c)
		a.draftsView(c)
		a.queuesView(c)
		a.shortcutHelpView(c)
		return
	}
	// The layout is a function of the room the window has, read from the frame
	// being built rather than from the window object: that is what lets the
	// same view be tested at several sizes without a window at all.
	if wide(c) {
		a.splitView(c)
	} else {
		a.narrowView(c)
	}
	a.paletteView(c)
	a.newChatView(c)
	a.queueDetailView(c)
	a.localTitleView(c)
	a.requestsView(c)
	a.localRecoveryView(c)
	a.draftsView(c)
	a.queuesView(c)
	a.shortcutHelpView(c)
}

// overlaySurface styles dialogs independently of the window's native material.
func (a *App) overlaySurface(c *ui.Context, panel ui.Element) ui.Element {
	if w, _ := c.Size(); w > 0 {
		panel = a.sheetPanel(panel, w)
	}
	entered := ui.Local(panel, "entered", func() bool { return false })
	pose := ui.Pose{}
	if !*entered {
		pose, *entered = ui.Pose{Scale: 1 - OverlayScale, Fade: 1}, true
		c.Invalidate()
	}
	if !c.Preferences().ReduceMotion {
		panel = panel.AnimatePose(pose, ui.Animation{Duration: MotionOverlay})
	}
	return a.floatingSurface(panel, a.pal.glassSurface(.78, .74))
}

func (a *App) dialogInput(c *ui.Context, value *string) ui.Element {
	in := a.textInput(c, value).Height(TouchTarget).FontSize(FontInput).Padding(0, Space12).
		Radius(RadiusCard).Border(1, a.pal.fieldRim()).Background(a.pal.fieldFill())
	if a.phone() {
		in.MinHeight(TouchTarget)
	}
	return in
}

// panelSearch shares one field surface between the icon and native editor.
func (a *App) panelSearch(c *ui.Context, row ui.Element, value *string, label, placeholder string) ui.Element {
	var field ui.Element
	row.MinWidth(0).Gap(Space8).Padding(0, Space12).
		AlignItems(ui.Center).Radius(RadiusCard).Border(1, a.pal.fieldRim()).Material(a.pal.controlGlass())
	row.Children(func() {
		ui.Icon(c, icon("search")).Size(15, 15).TextColor(a.pal.Text2).Shrink(0)
		field = a.textInput(c, value).Label(label).Placeholder(placeholder).
			Height(TouchTarget).FontSize(FontInput).Padding(0).Grow(1).MinWidth(0).
			Border(0, ui.Transparent).Background(ui.Transparent)
	})
	if field.FocusVisible() {
		row.Border(1, a.pal.AccentText)
	}
	return field
}

// overlayBack centers desktop dialogs and anchors phone sheets to the bottom.
func (a *App) overlayBack(c *ui.Context) ui.Element {
	back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal()
	scrim, blur := ui.RGBA(0, 0, 0, .32), OverlayBlur
	if a.pal.isLight() {
		scrim, blur = ui.RGBA(255, 255, 255, .22), Space16
	}
	if !c.Preferences().ReduceTransparency {
		back.Material(glass.Blur{Radius: blur})
	}
	back.Children(func() {
		ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(true).Background(scrim)
	})
	if a.phone() {
		return back.Justify(ui.End).AlignItems(ui.Stretch)
	}
	return back.Center().AlignItems(ui.Center)
}

// sheetPanel shapes a dialog for the place overlayBack put it.
//
// A phone gets the sheet's own geometry: the window's full width, square bottom
// corners, and only the top two rounded, because its bottom edge is the screen's
// edge. A desktop keeps the dialog: inset, all four corners round.
func (a *App) sheetPanel(panel ui.Element, width float32) ui.Element {
	if a.phone() {
		return panel.Width(width).Radius(RadiusPanel, RadiusPanel, 0, 0)
	}
	return panel.Radius(RadiusPanel)
}

// narrowWidth is where the sidebar stops fitting beside the transcript.
const narrowWidth = 880

// wide reports whether the window has room for the sidebar next to the chat.
func wide(c *ui.Context) bool {
	w, _ := c.Size()
	return w >= narrowWidth
}

// splitView is the desktop layout: sidebar, transcript, composer.
func (a *App) splitView(c *ui.Context) {
	bar := c.TitleBar()
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		a.sidebar(c, bar)
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.conversationPane(c, bar) })
	})
}

// MyGo lays the root out inside the system safe area, including the keyboard.
func (a *App) narrowView(c *ui.Context) {
	bar := c.TitleBar()
	pane := ui.Column(c).Fill().Children(func() {
		ui.Column(c).Grow(1).Children(func() {
			if !a.hasSel && !a.termOpen {
				a.sidebar(c, bar)
				return
			}
			a.conversationPane(c, bar)
		})
		if a.phone() {
			a.tabBar(c)
		}
	})
	if a.phone() {
		a.swipeBack(c, pane)
	}
}

// swipeBack is the phone's way out of a conversation: a rightward drag from the
// left edge goes back to the session list, as every iOS navigation controller
// does.
//
// It watches the pane the gesture would move rather than laying a transparent
// strip over its left edge. A strip has to pass presses through to the list
// underneath, and an element that passes them through is never pressed itself,
// so the drag it reports is always zero — the gesture silently did nothing.
// Reading the pane's own pointer avoids that entirely.
//
// The gesture starts only inside the left TouchTarget, and ends with a rightward
// travel of a quarter of the width. Both bounds exist for the same reason: a
// conversation is a scroller, and a drag that began anywhere would fight its
// vertical scroll and its text selection.
func (a *App) swipeBack(c *ui.Context, pane ui.Element) {
	if !a.hasSel && !a.termOpen {
		// Already on the list: there is nothing to go back to.
		a.swipe = swipeState{}
		return
	}
	w, _ := c.Size()
	x, _, ok := pane.PointerPosition()
	if !pane.Pressed() {
		if a.swipe.active {
			travel := a.swipe.lastX - a.swipe.startX
			a.swipe = swipeState{}
			if travel >= w/4 {
				a.showSessionList()
			}
		}
		return
	}
	if !a.swipe.active {
		// A press that began at the edge is this gesture; one anywhere else is
		// the list's, and stays the list's.
		if ok && x < TouchTarget {
			a.swipe = swipeState{active: true, startX: x, lastX: x}
		}
		return
	}
	if ok {
		a.swipe.lastX = x
	}
}

// swipeState is the edge drag in progress, if any.
type swipeState struct {
	active bool
	startX float32
	lastX  float32
}

// phone reports whether the window is a phone's, which is where a bar of tabs
// at the bottom belongs: the desktop's narrow layout has no system chrome to
// match, and a tab bar there would be a second way to do what the sidebar
// already does.
//
// The platform is a field rather than a direct runtime.GOOS read so the phone
// layout can be tested: a test cannot change the GOOS it was compiled for, and
// a layout nobody can exercise is a layout nobody has checked. It is empty on a
// real run, which is what makes it fall through to the real platform.
func (a *App) phone() bool {
	platform := a.platform
	if platform == "" {
		platform = runtime.GOOS
	}
	switch platform {
	case "ios", "android":
		return true
	}
	return false
}

// button is every non-primary button in the window, and primaryButton its
// emphasised twin. Both exist for one reason: on a phone a button is a thumb
// target, so the 44-point floor belongs to the constructor rather than to each
// of a hundred call sites. It was a call-site rule for three review rounds, and
// each round found a dozen buttons that had been built without it — a dialog's
// Done at 34, a terminal action at 31, a sheet's Open at 32. A rule that must be
// remembered at every call site is not a rule.
//
// On a desktop the floor is zero: 44-point rows of dialog buttons are a phone
// idiom, and a mouse does not need them.
func (a *App) button(c *ui.Context, label string) ui.Element {
	b := ui.Button(c, label).Material(a.pal.controlGlass())
	if h := a.tapMin(); h > 0 {
		b.MinHeight(h)
	}
	if b.Pressed() {
		b.Material(a.pal.controlGlassPressed())
	} else if b.Hovered() {
		b.Material(a.pal.controlGlassHover())
	}
	if b.FocusVisible() {
		b.FocusRing(true)
	}
	return b
}

// glassSegmented keeps MyGo's radio-group keyboard behavior while moving one
// shared capsule beneath the selected label. That gives every grouped switch
// the same glass track and a short left/right transition.
func (a *App) glassSegmented(c *ui.Context, selected *int, labels ...string) ui.Element {
	if len(labels) == 0 {
		return ui.Element{}
	}
	index := min(max(*selected, 0), len(labels)-1)
	parts := ui.SegmentedBase(c, selected, len(labels))
	track := a.glassSegmentTrack(c, parts.Track, index, len(labels)).Label("Options")
	track.Children(func() {
		for i, label := range labels {
			segment := parts.Segment(i).Grow(1).Basis(0).MinHeight(a.actionSize()).
				Radius(RadiusPill).Label(label).Background(ui.Transparent)
			ink := a.pal.Text2
			if i == index {
				ink = a.pal.AccentText
			}
			if segment.Hovered() && i != index {
				segment.Background(a.pal.Hover.Alpha(.58))
				ink = a.pal.Text
			}
			if segment.Focused() {
				segment.FocusRing(true)
			}
			segment.Children(func() { ui.Text(c, label).FontSize(12).TextColor(ink).MaxLines(1) })
		}
	})
	return track
}

func (a *App) glassSegmentTrack(c *ui.Context, track ui.Element, index, count int) ui.Element {
	track.FillEqually().Padding(Space4).Gap(Space4).Radius(RadiusPill).Material(a.pal.segmentedTrack())
	position := float32(index)
	if c.Preferences().ReduceMotion {
		position = track.Jump("glass-segment-position", position)
	} else {
		position = track.AnimateTo("glass-segment-position", position,
			ui.Animation{Duration: MotionQuick, Ease: ui.EaseOut})
	}
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		inset, gap := Space4, Space4
		width := max(0, (r.W-2*inset-gap*float32(count-1))/float32(count))
		left := r.X + inset + position*(width+gap)
		height := max(0, r.H-2*inset)
		// The choice is a solid capsule, not a second pane of glass.
		//
		// The track is already the material; laying another sheet of it inside read as
		// glass stacked on glass for no reason — the one place in the window where the
		// effect was decoration rather than a statement about what floats over what. A
		// chosen segment is a choice, and a choice is a fill.
		p.FillRadii(ui.Rect{X: left, Y: r.Y + inset, W: width, H: height},
			[4]float32{height / 2, height / 2, height / 2, height / 2}, a.pal.Selected.Alpha(.82))
	})
	return track
}

// primaryButton is the one emphasised action on a surface, sized as button is.
func (a *App) primaryButton(c *ui.Context, label string) ui.Element {
	b := ui.PrimaryButton(c, label).Material(a.pal.primaryGlass())
	if h := a.tapMin(); h > 0 {
		b.MinHeight(h)
	}
	if b.Pressed() {
		b.Material(a.pal.primaryGlassPressed())
	} else if b.Hovered() {
		b.Material(a.pal.primaryGlassHover())
	}
	if b.FocusVisible() {
		b.FocusRing(true)
	}
	return b
}

// textInput and textArea are every field in the window, and they carry the
// same phone floor `button` does. The theme's field is 34 points — a pointer's
// field — and the gate that walks the accessibility tree found fourteen of them
// at that height the moment it started looking at RoleTextField, which it had
// never looked at.
func (a *App) textInput(c *ui.Context, value *string) ui.Element {
	e := ui.TextInput(c, value)
	if h := a.tapMin(); h > 0 {
		e.MinHeight(h)
	}
	return e
}

// textArea is textInput for a multi-line field.
func (a *App) textArea(c *ui.Context, value *string) ui.Element {
	e := ui.TextArea(c, value)
	if h := a.tapMin(); h > 0 {
		e.MinHeight(h)
	}
	return e
}

// label is the small bold caption above a group: a settings section, a source
// list, the terminal's title. They are all 11 points and all take the
// reference's open tracking, so the rule lives here instead of being restated
// — or, as it was, restated at two places out of twelve while DESIGN.md claimed
// it held for every one of them.
func (a *App) label(c *ui.Context, text string, col ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(FontLabel).Bold().
		LetterSpacing(TrackingLabel(FontLabel)).TextColor(col)
}

// tabBar is the phone's navigation: the places a person moves between.
//
// Each item is a drawing only. Tabs are on the criterion's list of controls
// that carry an icon instead of a word, and the drawing is not a guess here:
// the same three drawings sit in the sidebar of the desktop layout, so the bar
// teaches nothing new. The word is still the accessible name, so a screen
// reader and a Tooltip both say which tab it is.
func (a *App) tabBar(c *ui.Context) {
	ui.Row(c).Height(ToolbarHeight).Gap(0).AlignItems(ui.Stretch).
		Background(a.pal.Elevated).Children(func() {
		tab := func(name, label string, on bool, fn func()) {
			col := a.pal.Text3
			if on {
				col = a.pal.Text
			}
			e := ui.Column(c).Grow(1).Center().
				Focusable().Role(ui.RoleButton).Label(label).Tooltip(label)
			if e.Pressed() {
				e.Background(a.pal.Selected.Alpha(.55))
			} else if e.Hovered() {
				e.Background(a.pal.Hover.Alpha(.72))
			}
			if e.FocusVisible() {
				e.FocusRing(true)
			}
			e.Children(func() {
				ui.Icon(c, icon(name)).Size(TouchTarget/2, TouchTarget/2).TextColor(col)
			})
			if e.Clicked() {
				fn()
			}
		}
		tab("sessions", S("tab.sessions"), !a.hasSel, func() {
			a.showSessionList()
		})
		label, glyph := S("tab.chat"), "chat"
		if a.originalTerminalVisible() || a.inventory == inventoryHerdr && !a.hasSel {
			label, glyph = S("tab.terminal"), "terminal"
		}
		tab(glyph, label, a.hasSel, func() {
			if !a.hasSel && !a.termOpen {
				a.selectFirst()
			}
		})
		tab("gear", S("tab.settings"), false, func() { a.openSettings() })
	})
}

// The transcript can scroll under the header glass. Terminal has its own body
// below the same header, while the hidden chat keeps its native editor alive.
func (a *App) conversationPane(c *ui.Context, bar ui.TitleBar) {
	turns := a.conversationTurns()
	a.header(c, bar, turns)
	terminal := a.termOpen && a.term != nil
	ui.Column(c.Key("chat-pane-body")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Hidden(terminal || a.terminalOnly()).Children(func() {
		if !a.terminalOnly() {
			a.conversationBody(c, bar, turns)
		}
	})
	if terminal {
		inset := a.headerTop(bar)
		if a.hasSel {
			inset += (ToolbarHeight+a.headerSurfaceHeight())/2 + Space12
		}
		ui.Column(c.Key("terminal-pane-body")).Absolute().Top(inset).Left(0).Right(0).Bottom(0).Children(func() {
			a.terminalView(c)
		})
	}
	bottom := Space8
	if a.hasSel && !terminal && !a.terminalOnly() {
		bottom += a.composerOverlayHeight
	}
	a.toastLayer(c, bottom)
}

func (a *App) conversationBody(c *ui.Context, bar ui.TitleBar, turns []conversationTurn) {
	var inset, listInset float32
	if a.hasSel {
		if c.Preferences().ReduceTransparency || a.local.Err() != nil || a.loading || a.loadErr != nil {
			inset = a.headerReserve(bar)
		} else {
			listInset = a.headerReserve(bar)
		}
	}
	ui.Column(c).Absolute().Top(inset).Left(0).Right(0).Bottom(0).Children(func() {
		a.localStorageBanner(c)
		a.chatArea(c, listInset, turns)
	})
	if listInset > 0 {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(listInset).
			IgnoreInput(true).ZIndex(1).Gradient(a.pal.conversationCanvas().Alpha(.32), a.pal.conversationCanvas().Alpha(0), 180)
	}
	if a.searching {
		a.searchOverlay(c, bar)
	}
}

// The transcript, composer and latest button each own a layer. The jump
// button gets clearance from the measured dock, including any pending cards.
func (a *App) chatArea(c *ui.Context, listInset float32, turns []conversationTurn) {
	ui.Box(c).Grow(1).FillWidth().FillHeight().Children(func() {
		composerInset := float32(0)
		if a.hasSel {
			composerInset = a.composerOverlayHeight
		}
		first, last := a.list.Visible()
		showLatest := a.hasSel && last >= first && (len(a.transcript) > 0 || a.preview != nil) && !a.list.AtEnd()
		jumpBottom := composerInset + Space12
		bottom, tail := float32(0), composerInset
		if c.Preferences().ReduceTransparency {
			bottom, tail = composerInset, 0
			if showLatest {
				bottom = jumpBottom + a.actionSize() + Space4
			}
		}
		ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(bottom).Children(func() {
			a.transcriptView(c, listInset, tail, len(turns) > 1)
		})
		if sideTurnRail(c) {
			a.turnRail(c, turns, listInset, max(composerInset, jumpBottom))
		}
		if !a.hasSel {
			return
		}
		ui.Column(c.Key("composer-overlay")).Absolute().Left(0).Right(0).Bottom(0).AlignItems(ui.Center).
			PaddingBottom(Space12).PassThrough().ZIndex(1).Children(func() { a.composerView(c) }).
			DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
				// Keep the list's trailing space in sync with the laid-out dock.
				if bounds.H != a.composerOverlayHeight {
					a.composerOverlayHeight = bounds.H
					c.Invalidate()
				}
			})
		if showLatest {
			ui.Row(c.Key("latest-overlay")).Absolute().Left(0).Right(0).Bottom(jumpBottom).
				Justify(ui.Center).PassThrough().ZIndex(2).Children(func() { a.latestButton(c) })
		}
	})
}

func (a *App) latestButton(c *ui.Context) {
	label := S("chat.latest")
	surface := a.pal.chrome()
	b := ui.ButtonBase(c).Label(label).Height(a.actionSize()).Padding(0, Space12).
		Gap(Space8).Radius(RadiusPill).
		Shadow(0, 4, Space12, 0, a.pal.Shadow.Alpha(.20))
	ink := a.pal.Text2
	if b.Pressed() {
		ink = a.pal.Text
		surface.tint = a.pal.Selected.Alpha(.42)
	} else if b.Hovered() {
		ink = a.pal.Text
		surface.tint = a.pal.Hover.Alpha(.34)
	}
	b.Material(surface).Children(func() {
		ui.Icon(c, icon("arrow-down")).Size(14, 14).TextColor(ink)
		ui.Text(c, label).FontSize(12).TextColor(ink)
	})
	if b.Clicked() {
		a.following = true
		// Cancel any in-progress turn scroll before restoring follow mode.
		a.turnJump, a.turnGlide = turnJumpState{}, turnGlide{}
		a.transcriptScroll = ui.ScrollState{}
		a.list.FollowEnd = true
		a.list.ScrollToEnd()
		if b.FocusVisible() {
			if a.capsOf(a.selected).Has(core.CapSend) || !a.connected(a.selected) {
				a.composerFocus = true
			} else {
				a.bodyFocus = true
			}
		}
		c.Invalidate()
	}
}

// A single pane behind the sidebar inventory catches light at its perimeter.
// The surrounding gutter exposes the shared canvas.
func (a *App) sidebar(c *ui.Context, bar ui.TitleBar) {
	pane := ui.Column(c).FillHeight()
	if wide(c) {
		pane.Width(a.sidebarWidth)
	} else {
		pane.FillWidth()
	}
	pane.Children(func() {
		if wide(c) {
			a.paneLens(c)
		}
		// The draggable header holds the brand and the active inventory mode.
		top := a.headerTop(bar)
		ui.Row(c).Height(top+ToolbarHeight).Padding(top, Space16, 0, Space16).DragWindow().
			Gap(Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "roost").Font(SerifDisplay).FontSize(17).Bold().TextColor(a.pal.AccentText).Shrink(0)
			a.inventorySelector(c)
		})
		// All window-level actions live above the inventory. The list below is
		// deliberately calm: it contains conversations, not another toolbar.
		ui.Row(c).Padding(Space4, Space16, Space8, Space16).Gap(Space4).AlignItems(ui.Center).Children(func() {
			search := ui.ButtonBase(c).Label(S("header.search")).Tooltip(S("palette.title")).
				Grow(1).MinHeight(a.actionSize()).Padding(0, Space8).Gap(Space8).
				Radius(RadiusPill).Material(a.pal.controlGlass())
			if search.Pressed() {
				search.Material(a.pal.controlGlassPressed())
			} else if search.Hovered() {
				search.Material(a.pal.controlGlassHover())
			}
			search.Children(func() {
				ui.Icon(c, icon("search")).Size(15, 15).TextColor(a.pal.Text2)
				ui.Text(c, S("sidebar.searchSessions")).FontSize(12).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
			})
			if search.Clicked() {
				a.openPalette()
			}
			if a.inventory == inventoryHermes && len(a.client.Creatable()) > 0 {
				if b := bareIconSquare(c, "plus", S("header.new"), a.actionSize()); b.Clicked() {
					a.openNewChat()
				}
			}
			if a.inventory == inventoryHerdr {
				// The list's plus makes a workspace. It used to make a tab, which
				// left a person who wanted somewhere new to work with a second tab
				// in the workspace they were already in — and no way to make a
				// workspace at all.
				from := a.newTerminalTarget()
				if a.workspaceCreator(from.Source) != nil && bareIconSquare(c, "plus", S("workspace.new"), a.actionSize()).Disabled(a.creatingTerminal).Clicked() {
					a.createWorkspace(from)
				}
			}
			if n := len(a.client.Asks()); n > 0 {
				if b := bareIconSquare(c, "alert", S("requests.title"), a.actionSize()); b.Tooltip(fmt.Sprintf(S("requests.count"), n)).Clicked() {
					a.openRequests()
				}
			} else if n := len(a.needsSessions()); n > 0 {
				if b := bareIconSquare(c, "alert", S("sidebar.nextNeedsLabel"), a.actionSize()); b.Tooltip(fmt.Sprintf(S("sidebar.nextNeeds"), n)).Clicked() {
					a.nextNeeds()
				}
			}
			a.sidebarSettings(c.Key("sidebar-settings"))
		})
		if !wide(c) {
			a.localStorageBanner(c)
		}
		a.sidebarControls(c)
		items := a.sidebarItems()
		a.sidebarList.Key = func(i int) any {
			if i >= len(items) {
				return i
			}
			if items[i].notice {
				return "filter-notice"
			}
			if items[i].roomHeader {
				return "rooms-section"
			}
			if items[i].noMatches {
				return "no-matches"
			}
			if items[i].room.ID != "" {
				return items[i].room.Key()
			}
			if items[i].header {
				if items[i].fold != nil {
					return *items[i].fold
				}
				return items[i].group.Bucket
			}
			return items[i].row.Session.Key()
		}
		a.sidebarList.KeepOffset = true
		// The state is the app's, not the element's: mygo dev writes an
		// element's local state down as JSON and reads it back on a restart,
		// and a ListState does not survive them (its measured heights are a
		// slice of the framework's own pointers, which are left out), so the
		// list came back half-written and panicked in the first frame.
		a.sessionInventory(c, items)
		a.sidebarFooter(c)
	})
}

// filterNoMatchNotice is the state a filtered list shows: what the list is, and
// the one action that brings the rest back. It lives here, with the list, so the
// sidebar file keeps its filter panel untouched.
func (a *App) filterNoMatchNotice(c *ui.Context) {
	ui.Column(c).Padding(Space24, Space16).Gap(Space8).Children(func() {
		ui.Text(c, S("sidebar.noMatches")).FontSize(12).TextColor(a.pal.Text2)
		if a.button(c, S("sidebar.clearFilters")).FontSize(11).Clicked() {
			a.resetSidebarFilters()
		}
	})
}

// sidebarRows flattens the groups into the rows the list shows.
type sidebarItem struct {
	header bool
	// roomHeader is the group-chat section's heading, and room is one of its
	// rows. They are separate from header/row because a room has no session
	// behind it: no status, no draft, no pin, no unread count.
	roomHeader bool
	roomCount  int
	room       core.Room
	// noMatches is the conversations' empty result, drawn as a row when the
	// list is not empty because the room section is above it.
	noMatches bool
	// notice is the line that explains the current view when the chosen
	// conversation is outside it. It is a row of the list, so it scrolls with
	// the list, but it is not a control: no focus, no click, no action.
	notice    bool
	next      bool
	group     view.Group
	row       view.Row
	workspace workspaceKey
	// fold is the key a section heading folds under, when it is not a status
	// bucket. A heading whose fold is nil folds under the navigation's own
	// bucket map; a workspace, a tool and a project each fold under their own
	// key in collapsedWorkspaces.
	//
	// It is an explicit field rather than something the row infers from
	// workspace.source. The archive's groups carry no source at all, so
	// inferring from it sent their headings to the bucket map under an empty
	// bucket, where a click wrote a key nothing ever read and the section never
	// closed.
	fold *workspaceKey
}

func (a *App) sidebarItems() []sidebarItem {
	groups := a.filteredGroups()
	items := a.inventoryItems(groups)
	// The explanation goes above the groups it explains, and only while it is
	// true: the moment the chosen conversation is back in the list there is
	// nothing left to say.
	//
	// It is also not drawn when the conditions leave nothing at all: that state
	// has its own explanation and its own way out, and a second sentence above
	// an empty list would explain the view twice while offering no way back.
	status := a.sidebarFilterStatus()
	if a.sidebarFiltersActive() && status.currentExcluded && status.matched > 0 {
		items = append([]sidebarItem{{notice: true}}, items...)
	}
	// The rooms go above both: they are the same inventory's other kind of
	// conversation, and a person scanning the list should meet them first. They
	// are added after filtering on purpose — the panel has no condition a room
	// could satisfy, and the notice above is about a conversation, which a room
	// is not.
	if rooms := a.roomItems(); len(rooms) > 0 {
		items = append(rooms, items...)
		// The empty-result explanation is normally the list's own empty state.
		// With rooms above it the list is never empty, so it has to become a
		// row here — otherwise a filter that hides every conversation leaves
		// the heading saying "0 / 3" and no way to clear it.
		if status.listed > 0 && status.matched == 0 {
			items = append(items, sidebarItem{noMatches: true})
		}
	}
	return items
}

func (a *App) inventoryItems(groups []view.Group) []sidebarItem {
	switch a.inventory {
	case inventoryHerdr:
		return a.herdrItems(a.orderedRows(groups))
	case inventoryHistory:
		return a.historyItems(a.orderedRows(groups))
	case inventoryHermes:
		if a.sidebarNav.grouping == groupStatus {
			return a.bucketItems(groups)
		}
		return inventoryRows(a.orderedRows(groups))
	}
	return a.bucketItems(groups)
}

// bucketItems is the list grouped by the three sections a person scans for:
// what needs them, what is running, what is quiet.
func (a *App) bucketItems(groups []view.Group) []sidebarItem {
	var out []sidebarItem
	for _, g := range groups {
		if len(g.Rows) == 0 {
			continue
		}
		out = append(out, sidebarItem{header: true, group: g})
		if a.sidebarNav.collapsed[g.Bucket] {
			continue
		}
		for _, r := range g.Rows {
			out = append(out, sidebarItem{row: r, group: g})
		}
	}
	return out
}

// historyItems is the read-only archive, grouped by what a person looking for
// an old conversation would group it by: the tool that wrote the file, or the
// project it was written in. A saved session has no status to group by — it is
// not running — so the three status buckets are not offered there at all.
func (a *App) historyItems(rows []view.Row) []sidebarItem {
	mode := a.sidebarNav.grouping
	if mode != groupTool && mode != groupProject {
		return inventoryRows(rows)
	}
	type groupKey struct {
		key   string
		label string
		order int
	}
	var order []groupKey
	groups := map[string][]view.Row{}
	for _, row := range rows {
		var k groupKey
		if mode == groupTool {
			kind := a.sourceOf(row.Session.Source).Kind
			k = groupKey{key: string(kind), label: historyToolName(kind), order: historyToolOrder(kind)}
		} else {
			project := view.ToolTarget(row.Session.Cwd)
			if project == "" {
				project = S("sidebar.noProject")
			}
			k = groupKey{key: project, label: project, order: 0}
		}
		if groups[k.key] == nil {
			order = append(order, k)
		}
		groups[k.key] = append(groups[k.key], row)
	}
	slices.SortStableFunc(order, func(x, y groupKey) int {
		if x.order != y.order {
			return cmp.Compare(x.order, y.order)
		}
		return cmp.Compare(strings.ToLower(x.label), strings.ToLower(y.label))
	})
	var out []sidebarItem
	for _, k := range order {
		key := workspaceKey{source: "", id: "history:" + k.key, mode: mode}
		out = append(out, sidebarItem{header: true, workspace: key, fold: &key,
			group: view.Group{Title: k.label, Rows: groups[k.key]}})
		if a.collapsedWorkspaces[key] {
			continue
		}
		out = append(out, inventoryRows(groups[k.key])...)
	}
	return out
}

// historyToolOrder fixes the order tools appear in the archive's grouping: the
// order the settings screen lists them, not alphabetical, so the same tool does
// not move because a new one was installed.
func historyToolOrder(kind core.SourceKind) int {
	switch kind {
	case core.KindPi:
		return 0
	case core.KindCodex:
		return 1
	case core.KindClaude:
		return 2
	}
	return 3
}

func (a *App) sidebarRow(c *ui.Context, r ui.ListRow, items []sidebarItem, selectedBounds *ui.Rect) {
	if r.Index >= len(items) {
		return
	}
	it := items[r.Index]
	if it.notice {
		// An explanation of the view, not an alert: one sentence, no icon, no
		// dismiss button, no focus. It scrolls away with the rows it sits above.
		ui.Row(c).Padding(0, Space16, Space4, Space16).Children(func() {
			ui.Text(c, S("sidebar.currentFiltered")).FontSize(11).TextColor(a.pal.Text3).Wrap()
		})
		return
	}
	if it.roomHeader {
		ui.Row(c).Padding(0, Space12).Children(func() {
			a.roomSectionHeader(c, it)
		})
		return
	}
	if it.noMatches {
		// The same explanation and the same way out the empty list draws, in a
		// row: the list is not empty because the room section is above it, and
		// a filter that hides every conversation must still say so and offer
		// the way back.
		ui.Column(c).Padding(Space24, Space16, Space8, Space16).Gap(Space8).Children(func() {
			ui.Text(c, S("sidebar.noMatches")).FontSize(12).TextColor(a.pal.Text2).Wrap()
			if a.button(c, S("sidebar.clearFilters")).FontSize(11).Clicked() {
				a.resetSidebarFilters()
			}
		})
		return
	}
	if it.room.ID != "" {
		a.roomRow(c, it.room, selectedBounds)
		return
	}
	if it.header {
		closed := a.sectionClosed(it)
		// The header keeps the row's own horizontal inset and radius so its
		// hover lands inside the sidebar's lens instead of painting across it:
		// a full-bleed wash on a 320-point sidebar reached the window edge and
		// read as a band drawn over the panel rather than as a row under the
		// pointer.
		//
		// A section that is not the first one carries a gap above it. Without
		// it the distance from one group's last row to the next group's
		// heading was two points more than the row pitch, so the two groups
		// read as one run of rows and the heading between them read as another
		// row. The gap is what makes the heading a boundary rather than an
		// entry.
		wrap := ui.Row(c).Padding(0, Space12)
		if r.Index > 0 {
			wrap.MarginTop(Space12)
		}
		wrap.Children(func() {
			a.sidebarSectionHeader(c, it, closed)
		})
		return
	}
	// The rows a drag can land among are the sessions this list shows, in the
	// order it shows them: a heading is not a place a pane can be put.
	a.sessionRow(c, r, it.row, sidebarSessionRows(items), selectedBounds)
}

// sidebarSessionRows is the list's session rows, in display order, which is what a
// drag moves among.
func sidebarSessionRows(items []sidebarItem) []view.Row {
	out := make([]view.Row, 0, len(items))
	for _, it := range items {
		if it.row.Session.ID != "" {
			out = append(out, it.row)
		}
	}
	return out
}

// sectionClosed reports whether a section's heading is folded.
//
// A heading that carries its own fold key — a workspace, a tool in the archive,
// a project — folds in collapsedWorkspaces. A heading that carries none is a
// status bucket, which folds in the navigation's own map.
func (a *App) sectionClosed(it sidebarItem) bool {
	if it.fold != nil {
		return a.collapsedWorkspaces[*it.fold]
	}
	return a.sidebarNav.collapsed[it.group.Bucket]
}

// toggleSection folds or unfolds a section's heading, and reports whether it did.
func (a *App) toggleSection(it sidebarItem) {
	closed := a.sectionClosed(it)
	if it.fold != nil {
		if a.collapsedWorkspaces == nil {
			a.collapsedWorkspaces = map[workspaceKey]bool{}
		}
		a.collapsedWorkspaces[*it.fold] = !closed
		a.refresh()
		return
	}
	if a.sidebarNav.collapsed == nil {
		a.sidebarNav.collapsed = map[core.Bucket]bool{}
	}
	a.sidebarNav.collapsed[it.group.Bucket] = !closed
	a.refresh()
}

// sidebarSectionHeader draws one section's heading and folds it on click. The
// block itself is sectionHeading's, so every kind of section looks the same.
func (a *App) sidebarSectionHeader(c *ui.Context, it sidebarItem, closed bool) {
	row := a.sectionHeading(c, it.group.Title, fmt.Sprint(len(it.group.Rows)), closed)
	if row.Clicked() {
		a.toggleSection(it)
	}
}

// sectionHeading is one group's heading block: a chevron, the group's name and
// its count, and nothing else. Every section in the sidebar draws through it —
// the three status buckets, a workspace, a tool in the archive, and the rooms —
// so the headings cannot drift apart into two slightly different rows.
//
// The block is a chapter label, not an entry. Three things make that true, and
// each of them was wrong before:
//
//   - The count sits at the far end of the block instead of pressed against the
//     name. At eight points from the name, in the same size, weight and ink, the
//     pair read as one word — "Terminal 4" — rather than as a name and a number
//     about the section.
//   - The name takes Text2 and the count Text3. The name is the thing a person
//     scans for; the count is a fact about it, and one step of ink says so
//     without a second weight or a second size.
//
// The heading sits one step *outside* the rows it labels: the block starts at
// Space8 from the list's inset and its name begins there, while a row's title
// begins at its own Space16. That inversion is the whole point. A heading whose
// name starts where its rows' titles start is one more left edge in a column of
// them; a heading that starts further out is the bracket the rows hang from,
// which is the one alignment a reader can see without counting points.
//
// The fold lives at the far end, with the count, because that is where the
// section's own state belongs: the name is what the section is, the chevron is
// what you can do to it. It shows when the section is folded — the only state a
// person cannot infer from the rows below — and on hover or focus, so the
// affordance is there when the pointer is.
func (a *App) sectionHeading(c *ui.Context, title, count string, closed bool) ui.Element {
	// Top, right, bottom, left: the left is the stagger (Space8, outside a
	// row's Space16), the right is the row's own Space16 so the count ends on
	// the same column as the metadata it sits above.
	row := ui.Row(c).FillWidth().Padding(Space8, Space16, Space4, Space8).Gap(Space8).AlignItems(ui.Center).
		MinHeight(max(SectionHeaderHeight, a.tapMin())).Radius(RadiusControl).
		Focusable().Role(ui.RoleButton).Label(title).Transition(colourTransition(c))
	if row.Hovered() {
		// The same wash a session row takes, not the palette's opaque Hover:
		// on the sidebar's lens an opaque grey reads as a band drawn over the
		// panel, and it did not match the rows it sits above.
		row.Background(a.pal.hoverWash())
	}
	showState := closed || row.Hovered() || row.FocusVisible()
	row.Children(func() {
		// A section label: small, so it takes the reference's open
		// tracking (0.02em) rather than the display's tight one.
		ui.Text(c, title).FontSize(FontLabel).Bold().
			LetterSpacing(TrackingLabel(FontLabel)).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
		// The count is about the section, so it belongs at the end of the
		// line, not beside the name: at the name's edge it read as the rest of
		// the word ("Terminal 4"). Out here it is a fact about the section, and
		// it stays while the rows are open — how many terminals there are is
		// worth knowing at a glance, and the stagger already separates it from
		// the name by most of the panel's width.
		//
		// The chevron goes to its left rather than at the very edge, so the
		// count ends on the same column as a row's right-hand metadata: two
		// right-aligned columns that miss each other by ten points read as a
		// mistake, and the eye finds it without being told.
		name := "chevron-down"
		if closed {
			name = "chevron-right"
		}
		// The chevron keeps its box whether or not it is drawn, so the count
		// does not jump sideways as the pointer arrives.
		ui.Icon(c, icon(name)).Size(10, 10).TextColor(a.pal.Text3).
			Opacity(boolOpacity(showState))
		ui.Text(c, count).FontSize(FontLabel).TextColor(a.pal.Text3).Shrink(0)
	})
	return row
}

// boolOpacity is a fade that still reserves the space: a control that appears
// on hover must not move the things around it when it appears.
func boolOpacity(show bool) float32 {
	if show {
		return 1
	}
	return 0
}

// Keep a quiet textual distinction even without color perception.
// sessionSourceTag marks a conversation that does not run here.
//
// Local is the ordinary case, and the ordinary case needs no mark: a pill on
// every row saying "Local" is a column of identical words that a person stops
// seeing, and it costs the width the title needs. What is worth a mark is the
// exception — a conversation on another machine — because that is the one whose
// latency, permissions and missing files a person has to remember.
func (a *App) sessionSourceTag(c *ui.Context, id core.SourceID) {
	if sourceSection(a.settings.Get(), a.sourceOf(id)) != settingsRemote {
		return
	}
	label := S("sidebar.remote")
	ui.Row(c).Size(Space16, Space16).Center().Radius(RadiusPill).Shrink(0).
		Background(a.pal.Accent.Alpha(.10)).Label(label).Tooltip(label).Children(func() {
		ui.Icon(c, icon("remote")).Size(11, 11).TextColor(a.pal.AccentText)
	})
}

func sidebarRowLabel(row view.Row, source string) string {
	label := row.Title + " · " + source
	if row.Status == core.StatusWorking {
		label += " · " + S("status.working")
	} else if row.Status == core.StatusBlocked {
		label += " · " + S("status.blocked")
	}
	return label + " · " + string(row.Session.Source) + " / " + row.Session.ID
}

// sessionRow gives the title a full line and keeps secondary information together.
func (a *App) sessionRow(c *ui.Context, r ui.ListRow, row view.Row, siblings []view.Row, selectedBounds *ui.Rect) {
	s := row.Session
	sel := a.hasSel && a.selected == s.Key()
	bg := ui.Transparent
	if r.Hovered() {
		bg = a.pal.hoverWash()
	}
	ui.Column(c).Padding(0, Space12).Children(func() {
		e := ui.Column(c).Padding(Space4, Space16).Gap(Space4).Height(RowHeight).Justify(ui.Center).Radius(RadiusControl).
			Transition(colourTransition(c)).
			Focusable().Role(ui.RoleButton).AccessSelected(sel).Label(sidebarRowLabel(row, a.sourceName(s.Source)))
		if sel {
			*selectedBounds = e.Bounds()
			e.DrawOver(func(_ *ui.Painter, r ui.Rect) {
				if *selectedBounds != r {
					c.Invalidate()
				}
			})
		} else if bg.A > 0 {
			e.Background(bg)
		}
		e.Children(func() {
			// A herdr row is drawn the way its own config asks for it, and stops
			// there. The rest of this function is this window's idea of a useful
			// row — a source tag, an agent mark, an age — and a person who
			// configured their sidebar's fields did not ask for those. It is
			// their terminal's list, mirrored.
			if a.inventory == inventoryHerdr {
				a.herdrRow(c, s, row, sel)
				return
			}
			title := ui.Text(c, row.Title).FontSize(FontBodySm).FixedLineHeight(18).TextColor(a.pal.Text).MaxLines(1)
			if sel || row.Unread > 0 {
				title.Bold()
			}
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				a.sessionSourceTag(c, s.Source)
				// The agent's mark, in every inventory: a history row, a herdr
				// pane and a live conversation are all "what is this running",
				// and the answer is the same kind of fact. An agent this window
				// knows draws its own; one it does not keeps its name, because a
				// generic mark beside a name reads as "we do not know this one"
				// while a wrong logo reads as a fact.
				name := s.Agent
				if a.inventory == inventoryHistory {
					name = historyToolName(a.sourceOf(s.Source).Kind)
				}
				if name != "" {
					if _, known := agentIcon(name); known {
						ui.Row(c).Shrink(0).Label(name).Tooltip(name).Children(func() {
							agentMark(c, name, 12)
						})
					} else if a.inventory == inventoryHistory {
						ui.Text(c, name).FontSize(FontLabel).TextColor(a.pal.Text3).MaxLines(1).Shrink(0)
					}
				}
				meta := view.Ago(s.Updated, time.Now())
				if a.inventory == inventoryHerdr {
					meta = s.TabLabel
					if a.sidebarNav.grouping != groupWorkspace && s.WorkspaceLabel != "" {
						if meta != "" {
							meta = s.WorkspaceLabel + " / " + meta
						} else {
							meta = s.WorkspaceLabel
						}
					}
				}
				age := ui.Text(c, meta).FontSize(FontLabel).
					TextColor(a.pal.Text3).Grow(1).MaxLines(1)
				if !s.Updated.IsZero() {
					age.Tooltip(s.Updated.Local().Format(time.DateTime))
				}
				// The row's trailing marks are drawings. Each one is a single
				// fact about the row — it has a draft, it is pinned, it is a
				// terminal, it is read-only — and as words they were four short
				// grey labels competing with the title for the same 320 points.
				// The word is kept as the accessible name and the tooltip.
				mark := func(name, label string) {
					ui.Icon(c, icon(name)).Size(11, 11).TextColor(a.pal.Text3).Shrink(0).
						Label(label).Tooltip(label)
				}
				if row.Draft {
					mark("chat", S("sidebar.draft"))
				}
				if row.Pinned {
					mark("lock", S("sidebar.pinned"))
				}
				if s.TerminalOnly {
					mark("terminal", S("tab.terminal"))
				} else if !s.Writable {
					mark("lock", S("settings.readonly"))
				}
				if conn, ok := a.client.Conn(s.Source); ok && conn.State != client.StateConnected {
					label := S("conn.offline")
					switch conn.State {
					case client.StateConnecting:
						label = S("conn.connecting")
					case client.StateReconnecting:
						label = S("conn.reconnecting")
					}
					ui.Text(c, label).FontSize(FontLabel).TextColor(a.pal.Text3).MaxLines(1)
				} else {
					// The state is always drawn, even when it is idle: a column
					// that is sometimes empty and sometimes not moves the title as
					// a turn starts and ends.
					a.statusMark(c, row.Status, row.Pending)
				}
				if row.Failed {
					ui.Text(c, S("sidebar.failed")).FontSize(FontLabel).TextColor(a.pal.Blocked).MaxLines(1)
				}
				if row.Queued > 0 {
					label := fmt.Sprintf(S("sidebar.queuedCount"), row.Queued)
					ui.Text(c, label).FontSize(FontLabel).TextColor(a.pal.Working).MaxLines(1)
				}
				if row.Unread > 0 {
					ui.Text(c, fmt.Sprint(row.Unread)).FontSize(FontLabel).FixedLineHeight(14).Bold().
						TextColor(a.pal.Bg).Background(a.pal.Text).Padding(0, Space4).Radius(RadiusPill)
				}
				// The close control appears where the pointer is and where the
				// keyboard focus is. A row is mostly a thing to open, so a
				// permanent close button beside every title would be a row of
				// red targets next to a list of things to read; but a control
				// reachable only by right-clicking is one the keyboard cannot
				// find, which is why this one is a real button rather than a
				// mark that happens to react.
				if r.Hovered() || e.FocusVisible() {
					a.closeButton(c, s)
				}
			})
		})
		// A drag moves the pane in the runtime's order, and only in the runtime's
		// own order: see reorderable. The row is the thing that moves, so the
		// draggable goes on it rather than on the list.
		if index, ok := rowIndex(siblings, s.Key()); ok && a.reorderable() {
			a.reorderRow(e, s, siblings, index)
		}
		e.OnClick(func() { a.open(s.Key()) }).ContextMenu(func(m *ui.Menu) { a.sessionMenu(m, s) })
	})
}

// sessionMenu is what a right-click on a row offers: the actions that belong to
// a session rather than to the window.
func (a *App) sessionMenu(m *ui.Menu, s core.Session) {
	if m.Item(S("localTitle.title")).Chosen() {
		a.openLocalTitle(s.Key())
	}
	pinLabel := S("sidebar.pin")
	if a.local.Get(s.Key()).Pinned {
		pinLabel = S("sidebar.unpin")
	}
	if m.Item(pinLabel).Chosen() {
		a.togglePinned(s.Key())
	}
	if a.unreadOf(s.Key()) > 0 && m.Item(S("action.markRead")).Chosen() {
		a.clearUnread(s.Key())
		a.refresh()
	}
	if m.Item(S("menu.open")).Chosen() {
		a.open(s.Key())
	}
	if m.Item(S("menu.copyID")).Chosen() {
		a.copyText(s.ID)
	}
	if m.Item(S("menu.copyTitle")).Chosen() {
		a.copyText(a.sessionTitle(s))
	}
	m.Separator()
	if a.capsOf(s.Key()).Has(core.CapTerminal) && m.Item(S("tab.terminal")).Chosen() {
		a.open(s.Key())
		if a.hasSel && a.selected == s.Key() && !a.originalTerminalVisible() {
			a.openTerminal()
		}
	}
	if a.terminalCreator(s.Source) != nil {
		if m.Item(S("terminal.new")).Disabled(a.creatingTerminal).Chosen() {
			a.createTerminal(s)
		}
	} else if a.sessionInventoryKind(s) != inventoryHerdr && isLocalSource(a.sourceOf(s.Source)) && terminalAvailable() && m.Item(S("menu.terminalHere")).Chosen() {
		a.open(s.Key())
		if a.hasSel && a.selected == s.Key() {
			a.openTerminalIn(s.Cwd)
		}
	}
	if m.Item(S("menu.refreshSource")).Chosen() {
		a.refreshSource(s.Source)
	}
	// Closing is the one action here that destroys something, so it goes last and
	// alone, past a separator. It is offered only for a live pane: a Hermes
	// conversation and a saved history file are records of something that already
	// happened, and "close" on one of those would be a hide wearing a delete's
	// name.
	if a.closable(s) {
		m.Separator()
		if m.Item(S("pane.close")).Disabled(a.closingSession).Chosen() {
			a.closeSession(s)
		}
	}
}

// connTrouble prioritizes failed sources over sources still connecting.
func (a *App) connTrouble() (conn *client.Conn, connecting bool) {
	var bad *client.Conn
	for _, conn := range a.client.Conns() {
		switch conn.State {
		case client.StateConnected:
			continue
		case client.StateConnecting, client.StateReconnecting:
			if bad == nil {
				bad, connecting = conn, true
			}
		default:
			// error or offline: this one wins over a mere "connecting".
			return conn, false
		}
	}
	return bad, connecting
}

// emptySpec explains why there are no sessions to choose.
func (a *App) emptySpec(c *ui.Context) (stateSpec, bool) {
	if len(a.client.Conns()) == 0 {
		// Nothing is connected at all. "Pick one from the sidebar" would be a
		// dead end: the sidebar has nothing to pick.
		return stateSpec{
			mark:  "nest",
			title: S("state.noSourceTitle"),
			body:  S("state.noSourceBody"),
			actions: func() {
				if b := wordedIconButton(c, "plus", S("state.addSource"), 13); b.MinHeight(a.tapMin()).Clicked() {
					a.openSettings()
				}
			},
		}, true
	}
	conn, connecting := a.connTrouble()
	if conn == nil {
		// Connected and healthy, but the source reports nothing: "pick one from
		// the sidebar" would point at an empty list.
		if len(a.client.Sessions()) == 0 {
			return stateSpec{
				mark:  "nest",
				title: S("state.noSessionsTitle"),
				body:  S("state.noSessionsBody"),
				actions: func() {
					if a.button(c, S("state.openSettings")).Clicked() {
						a.openSettings()
					}
				},
			}, true
		}
		return stateSpec{}, false
	}
	name := conn.Source.Name
	if name == "" {
		name = view.SourceLabel(conn.Source)
	}
	if connecting {
		return stateSpec{
			spinner: true,
			title:   fmt.Sprintf(S("state.connectingTitle"), name),
			body:    S("state.connectingBody"),
			actions: func() {
				if a.button(c, S("state.openSettings")).Clicked() {
					a.openSettings()
				}
			},
		}, true
	}
	body := S("state.offlineBody")
	if conn.Err != nil {
		body = sourceErrorText(conn.Err) + "\n\n" + S("source.retainedHint")
	}
	return stateSpec{
		mark:  "alert",
		title: fmt.Sprintf(S("state.offlineTitle"), name),
		body:  body,
		actions: func() {
			if conn.Adapter != nil && a.primaryButton(c, S("conn.retry")).Disabled(a.sourceRetrying[conn.Source.ID]).Clicked() {
				a.retrySource(conn.Source.ID)
			}
			if a.button(c, S("state.openSettings")).Clicked() {
				a.openSourceSettings(conn.Source.ID)
			}
		},
	}, true
}

// sidebarEmpty is what the sidebar says when it has no sessions to show.
func (a *App) sidebarEmpty(c *ui.Context) {
	spec, ok := a.emptySpec(c)
	if !ok {
		// Connected and usable, just nothing in it yet.
		spec = stateSpec{
			title: S("state.noSessionsTitle"),
			body:  S("state.noSessionsBody"),
		}
	}

	// At 640 the sidebar is the only pane, so it must include the explanation.
	// Wide windows keep the full explanation in the main pane.
	ui.Column(c).Padding(Space16, Space16).Gap(Space8).Children(func() {
		if spec.spinner {
			ui.Spinner(c)
		} else if spec.mark != "" {
			ui.Icon(c, icon(spec.mark)).Size(20, 20).TextColor(a.pal.Text3)
		}
		ui.Text(c, spec.title).FontSize(13).Bold().TextColor(a.pal.Text2)
		if !wide(c) {
			ui.Text(c, spec.body).FontSize(12).TextColor(a.pal.Text3).LineHeight(1.55)
		}
		if spec.actions != nil {
			ui.Row(c).Gap(Space8).Children(spec.actions)
		}
	})
}

// sidebarFooter holds only connection context and the optional demo notice.
// It never competes with the conversation list for global navigation actions.
func (a *App) sidebarFooter(c *ui.Context) {
	// Only a compact status pocket remains below the inventory. It should read
	// as context for the source, never as another card competing with rows.
	ui.Column(c).Padding(0, Space16, paneInset, Space16).Gap(Space4).Children(func() {
		a.connectionLine(c)
		a.demoNotice(c)
	})
}

// demoNotice says, once, that what is on screen is sample data.
func (a *App) demoNotice(c *ui.Context) {
	if a.inventory != inventoryHermes || !a.isDemo() || len(a.client.Sessions()) == 0 {
		// "A preview with sample sessions" when there are none would be a
		// promise the window does not keep.
		return
	}
	ui.Row(c).Gap(Space8).AlignItems(ui.Center).Radius(RadiusPill).
		Background(a.pal.Elevated.Alpha(0.34)).Padding(Space4, Space8).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(a.pal.Working)
		ui.Text(c, S("conn.demo")).FontSize(11).Bold().TextColor(a.pal.Working).Grow(1).MaxLines(1).Tooltip(S("conn.demoHint"))
		if b := bareIconSquare(c, "plus", S("state.addSource"), a.tapSize(24)); b.Clicked() {
			a.openSettings()
		}
	})
}

// isDemo reports whether the only thing connected is the sample source.
func (a *App) isDemo() bool {
	conns := a.client.Conns()
	return len(conns) == 1 && conns[0].Source.ID == "demo"
}

// connectionLine says, in one short line, whether the sources are reachable.
func (a *App) connectionLine(c *ui.Context) {
	conns := a.inventoryConnections()
	if len(conns) == 0 {
		return
	}
	var errs []string
	for _, conn := range conns {
		if conn.Err != nil {
			errs = append(errs, conn.Source.Name)
		}
	}
	if len(errs) > 0 {
		ui.Row(c).Padding(Space8, Space8).Gap(Space8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(a.pal.Blocked)
			ui.Text(c, S("conn.offline")+" · "+strings.Join(errs, ", ")).FontSize(11).TextColor(a.pal.Blocked)
		})
	}
}

// Only the title and actions need glass. Leave the space between them open to
// the transcript, including pointer and wheel input.
func (a *App) header(c *ui.Context, bar ui.TitleBar, turns []conversationTurn) {
	if !a.hasSel {
		return
	}
	s, ok := a.session()
	surfaceHeight := a.headerSurfaceHeight()
	ui.Row(c).Absolute().Left(Space8).Right(Space8).Top(a.headerTop(bar)).Height(ToolbarHeight).
		Gap(Space4).AlignItems(ui.Center).PassThrough().ZIndex(2).Children(func() {
		ui.Row(c).Height(surfaceHeight).Padding(0, Space12).Gap(Space8).AlignItems(ui.Center).
			Shrink(1).MinWidth(0).Radius(RadiusPanel).DragWindow().Material(a.pal.barSurface()).Children(func() {
			if !wide(c) {
				if b := bareIconSquare(c, "chevron-left", S("header.back"), a.actionSize()); b.Clicked() {
					a.showSessionList()
				}
			}
			// Prev/next conversation are desktop conveniences: a phone has the tab
			// bar, and three thumb-sized buttons beside a title did not fit at 390
			// — the fourth one (More, which holds groups and the terminal)
			// ran 39 points past the window edge and was unreachable.
			// Keep the conversation identity in one horizontal rhythm. The title
			// remains mounted while a refresh briefly replaces the session list, so
			// the top-left corner never turns into an unexplained blank patch.
			headerTitle := a.titleForKey(a.selected)
			if ok {
				headerTitle = a.sessionTitle(s)
			}
			// The title names the conversation and is the last thing to give up
			// room; the working directory beside it is a detail. With the header
			// crowded — herdr mode adds the Chat/Terminal switch to the usual
			// action buttons — both used to shrink together, and the title lost:
			// at 880 points it rendered 25 wide, one letter and an ellipsis,
			// while the path kept its full width. So the detail goes first, and
			// the title keeps a floor it cannot be squeezed below.
			paneWidth, _ := c.Size()
			showMeta := paneWidth >= 700
			ui.Row(c).Gap(Space8).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
				// The agent's mark leads the title: it is the first thing that
				// tells a person which window they are in when several are open,
				// and it costs one small drawing where a word costs a column.
				if ok && s.Agent != "" {
					if _, known := agentIcon(s.Agent); known {
						ui.Row(c).Shrink(0).Label(s.Agent).Tooltip(s.Agent).Children(func() {
							agentMark(c, s.Agent, 14)
						})
					}
				}
				ui.Text(c, headerTitle).FontSize(15).Bold().TextColor(a.pal.Text).
					Grow(1).MinWidth(titleMinWidth).SingleLine().Ellipsis("…")
				if !ok {
					return
				}
				a.headerStatus(c, s)
				meta := s.Cwd
				fullMeta := s.Cwd
				if meta == "" {
					source := a.sourceOf(s.Source)
					if conn, ok := a.client.Conn(s.Source); ok {
						source = conn.Source
					}
					meta = view.SourceLabel(source)
					fullMeta = meta
					if meta == string(s.Source) {
						meta, fullMeta = "", ""
					}
				} else {
					meta = view.ToolTarget(meta)
				}
				if a.local.Get(s.Key()).Title != "" {
					if meta != "" {
						meta += " · "
					}
					meta += S("localTitle.marker")
				}
				if meta != "" && showMeta {
					ui.Text(c, meta).Font(MonoCode).FontSize(11).TextColor(a.pal.Text3).
						Shrink(1).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(fullMeta)
				}
			})
		})
		ui.Spacer(c).PassThrough()
		if ok {
			caps := a.capsOf(a.selected)
			if a.termOpen {
				a.terminalHeaderActions(c)
				a.headerPaneSelector(c)
				return
			}
			w, _ := c.Size()
			compactTools := a.hasOriginalTerminal() && w < 540
			ui.Row(c).Height(surfaceHeight).Shrink(0).Gap(headerActionGap).AlignItems(ui.Center).Padding(Space4).
				Radius(RadiusPill).Material(a.pal.barSurface()).Children(func() {
				if !caps.Has(core.CapSend) {
					label := S("settings.readonly")
					ui.Box(c.Key("readonly-status")).Size(a.actionSize(), a.actionSize()).Center().Shrink(0).
						Label(label).Tooltip(S("composer.readonly")).Children(func() {
						ui.Icon(c, icon("lock")).Size(Space16, Space16).TextColor(a.pal.Text2)
					})
				}
				if !compactTools {
					searchBtn := bareIconSquare(c, "search", S("header.search"), a.actionSize()).Tooltip(S("search.label"))
					if a.palette.focusReturn {
						searchBtn.Focus()
						a.palette.focusReturn = false
					}
					if searchBtn.Clicked() {
						if a.searching {
							a.closeFind()
						} else {
							a.openFind()
						}
					}
				}
				if !a.phone() && !compactTools {
					// The details control is a switch between two views, as the
					// reading width is, so it shows the one it switches to.
					//
					// The ordinary state is a transcript whose tool lines are
					// folded one by one, so the offer is to open them all; once
					// they are all open the offer is to fold them again. The two
					// were the wrong way round, which made the tooltip name the
					// state it was already in rather than the one a click reached.
					contentIcon, contentLabel := "unfold-all", S("header.unfoldAll")
					if a.contentMode > 0 {
						contentIcon, contentLabel = "fold-all", S("header.foldAll")
					}
					if bareIconSquare(c.Key("toggle-content"), contentIcon, contentLabel, a.actionSize()).Clicked() {
						a.toggleContentDisclosure()
					}
					// The drawing is the width the transcript has now, and the
					// tooltip says what a click does to it.
					//
					// Both halves were the other way round. The icon showed the
					// view a click would switch to, which reads as "you are in
					// this one" — a control that shows where it leads has to say
					// so, and an icon cannot. The state is what a person is
					// looking at the button to confirm; the action is what they
					// are looking at the tooltip to learn.
					wideChat := a.settings.Get().WideChat
					widthIcon, widthLabel := "width-narrow", S("header.readingStandard")
					if wideChat {
						widthIcon, widthLabel = "width-wide", S("header.readingWide")
					}
					widthBtn := bareIconSquare(c.Key("toggle-width"), widthIcon, widthLabel, a.actionSize())
					widthBtn.Description(readingWidthAction(wideChat)).
						Tooltip(widthLabel + "\n" + readingWidthAction(wideChat))
					if widthBtn.Clicked() {
						a.setSettings(func(st *store.Settings) { st.WideChat = !wideChat })
					}
					// Closing a pane is offered here as well as on the row and in
					// its menu: this is where a person is when they decide they are
					// done with it, and going back to the list to close the thing
					// they are looking at is a trip for nothing.
					if a.closable(s) {
						a.closeButton(c, s)
					}
					if b := bareIconSquare(c, "refresh", S("header.refresh"), a.actionSize()); b.Clicked() {
						a.refreshSource(a.selected.Source)
					}
					if caps.Has(core.CapNew) {
						if b := bareIconSquare(c, "plus", S("header.new"), a.actionSize()); b.Disabled(!a.connected(a.selected)).Clicked() {
							a.openNewChat()
						}
					}
				}
				// The menu button is the same shape as its neighbours: an
				// iconButton carries the drawing, and PopoverMenuButton hangs
				// the menu off it. Before this it was a "⋯" character, which
				// the surrounding 1.5-point drawings made look like a typo.
				if !sideTurnRail(c) && len(turns) > 1 {
					a.turnPicker(c, turns, a.currentTurn(turns), false)
				}
				// The menu is the header's overflow. A wide window has room
				// for the actions themselves, so there is nothing left for it
				// to carry there: every one of them has a button on the
				// surface, and a menu that repeated one was a menu with one
				// duplicate in it. A phone, with no room at all, carries them
				// all.
				more := bareIconSquare(c, "more", S("header.more"), a.actionSize())
				more.PopoverMenuButton(func(m *ui.Menu) {
					if a.phone() || compactTools {
						if m.Item(S("header.search")).Chosen() {
							if compactTools {
								a.openFind()
							} else {
								a.openPalette()
							}
						}
						if m.Item(S("header.refresh")).Chosen() {
							a.refreshSource(a.selected.Source)
						}
						if caps.Has(core.CapNew) && m.Item(S("header.new")).Disabled(!a.connected(a.selected)).Chosen() {
							a.openNewChat()
						}
						if m.Item(a.contentDisclosureMenuLabel()).Chosen() {
							a.toggleContentDisclosure()
						}
						m.Separator()
						if m.Item(readingWidthMenuLabel(a.settings.Get().WideChat)).Chosen() {
							a.setSettings(func(st *store.Settings) { st.WideChat = !st.WideChat })
						}
					}
				}, a.glassMenu())
			})
			a.headerPaneSelector(c)
		}
	})
}

// Keep this last in the header so the switch shares one right edge in both views.
func (a *App) headerPaneSelector(c *ui.Context) {
	if !a.hasOriginalTerminal() && !a.originalTerminalVisible() {
		return
	}
	if a.terminalOnly() {
		label := S("tab.terminal")
		ui.Box(c).Size(a.headerSurfaceHeight(), a.headerSurfaceHeight()).Center().Shrink(0).
			Radius(RadiusPill).Material(a.pal.barSurface()).Label(label).Tooltip(label).Children(func() {
			ui.Icon(c, icon("terminal")).Size(Space16, Space16).TextColor(a.pal.Text2)
		})
		return
	}
	a.paneSelector(c.Key("pane-selector"))
}

// headerTop is the gap between the window's top and the floating header.
//
// On a desktop it clears the traffic lights; on a phone the title bar is the
// system's own and the bar sits just under it. It is the same number the
// transcript pads its top by, so the first line of prose starts below the glass
// rather than under it.
func (a *App) headerTop(bar ui.TitleBar) float32 {
	return max(0, bar.Bottom) + Space8
}

func (a *App) headerSurfaceHeight() float32 { return a.actionSize() + 2*Space4 }

// headerReserve is how much room the floating header takes out of the top of a
// scrolling pane: the bar, the two margins, and a little air under it.
func (a *App) headerReserve(bar ui.TitleBar) float32 {
	return a.headerTop(bar) + ToolbarHeight + Space12
}

// headerActionGap keeps the header's buttons visibly apart, including in a
// narrow window, without the cluster growing past its own row.
const headerActionGap = Space4

// titleMinWidth is the least the session title may be squeezed to. Below this
// an ellipsis names nothing, and a header that does not say which conversation
// is open has lost its only job.
const titleMinWidth float32 = 96

// headerActionSize is the one size for every square action in the header: the
// glyphs differ, but a row of buttons that are different sizes reads as noise.
const headerActionSize = 34

// tapMin is the least height an interactive row takes on this window: a thumb
// needs 44 DIPs, a mouse does not. It is zero on a desktop, so rows there keep
// their density instead of all growing to a phone's reach.
func (a *App) tapMin() float32 {
	if a.phone() {
		return TouchTarget
	}
	return 0
}

// tapSize is a square control's side: v on a desktop, at least TouchTarget on a
// phone, where a 30-point icon is a coin toss for a thumb.
func (a *App) tapSize(v float32) float32 {
	if a.phone() {
		return max(v, TouchTarget)
	}
	return v
}

// actionSize is the header's square action size for this window.
//
// A mouse can hit a 34-point target; a thumb cannot, and a phone's own bars use
// 44. The size is per window rather than per platform constant so the two
// layouts cannot drift: every action in a row takes the same value from here.
func (a *App) actionSize() float32 {
	if a.phone() {
		return TouchTarget
	}
	return headerActionSize
}

// headerStatus is the one word that says what the agent is doing, next to the
// title. The sidebar's dot is a glance; this is the answer to "why is nothing
// happening" without leaving the transcript.
// contentDisclosureOpen applies the toolbar's one-shot display mode while
// keeping each row's ordinary disclosure state intact. New tool/reasoning
// rows therefore follow the mode too, which is what makes the control useful
// during a live response.
func (a *App) contentDisclosureOpen(id string) bool {
	if a.contentMode > 0 {
		return true
	}
	if a.contentMode < 0 {
		return false
	}
	return a.folded[id]
}

func (a *App) toggleContentDisclosure() {
	if a.contentMode > 0 {
		a.contentMode = -1
	} else {
		a.contentMode = 1
	}
	a.refresh()
}

func (a *App) headerStatus(c *ui.Context, s core.Session) {
	label, col := "", a.pal.Text3
	if conn, ok := a.client.Conn(s.Source); !ok || conn.State != client.StateConnected {
		label, col = S("conn.offline"), a.pal.Blocked
		if ok {
			switch conn.State {
			case client.StateConnecting:
				label, col = S("conn.connecting"), a.pal.Text3
			case client.StateReconnecting:
				label, col = S("conn.reconnecting"), a.pal.Working
			}
		}
	} else {
		switch s.Status {
		case core.StatusWorking:
			label, col = S("status.working"), a.pal.Working
		case core.StatusBlocked:
			label, col = S("status.blocked"), a.pal.Blocked
		case core.StatusDone:
			label, col = S("status.done"), a.pal.Done
		default:
			return
		}
	}
	// One line, never wrapped: a status pill that broke "needs you" across two
	// lines grew the header taller than its own height and pushed the path
	// underneath out of sight.
	ui.Row(c).Gap(Space4).Shrink(0).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(5, 5).Radius(3).Background(col)
		ui.Text(c, label).FontSize(11).TextColor(col).MaxLines(1)
	})
}

// sourceOf finds a source's configuration.
func (a *App) sourceOf(id core.SourceID) core.Source {
	for _, s := range a.settings.Get().Sources {
		if s.ID == id {
			return s
		}
	}
	if id == "demo" {
		// The sample source behaves like a Hermes one, and saying so is what
		// lets the failure panel name the command that fixes it.
		return core.Source{ID: "demo", Kind: core.KindHermes, Name: S("conn.demo")}
	}
	if conn, ok := a.client.Conn(id); ok {
		return conn.Source
	}
	return core.Source{ID: id, Name: string(id)}
}

// transcriptRows is what the transcript draws: the saved events, plus the live
// tail while a reply is still arriving.
//
// The live tail is an ordinary row rather than a separate panel. It used to be
// a bordered "Live preview" card with its own heading, which meant a reply
// changed shape halfway through its life — a chat message while it streamed,
// and a different-looking block until the next history refresh replaced it.
// Drawing it as the row it will become removes that seam, and removes the
// second place the same text could appear.
func (a *App) transcriptRows() (rows []core.Event, live int) {
	rows = a.transcript
	live = -1
	// The message this window just sent, drawn at once: the runtime reports it
	// back on the next read, and until then the person's own words are the only
	// thing that says the key did something. It is not a preview — it is their
	// line, already sent — so it is appended rather than merged, and the
	// transcript's own copy replaces it when the read returns.
	if sent := a.sent[a.selected]; sent != nil && a.hasSel {
		if !transcriptHasUserText(a.transcript, sent.Text) {
			rows = append(append([]core.Event(nil), rows...), *sent)
		}
	}
	if a.preview == nil || !a.hasSel {
		return rows, live
	}
	n := len(rows)
	// A snapshot read taken mid-stream can carry the same reply the preview is
	// writing: it is stored under the runtime's event id, the preview under the
	// id of the delta that started it, so comparing ids misses it and the same
	// paragraph is drawn twice. A last row that is itself a streaming assistant
	// message is that reply, and the preview's text is the more complete one.
	sameRow := n > 0 && a.preview.ID != "" && rows[n-1].ID == a.preview.ID &&
		rows[n-1].Kind == a.preview.Kind && rows[n-1].Role == a.preview.Role
	sameReply := n > 0 && rows[n-1].Kind == core.EventMessage &&
		rows[n-1].Role == core.RoleAssistant && rows[n-1].Streaming &&
		a.preview.Kind == core.EventMessage && a.preview.Role == core.RoleAssistant
	if sameRow || sameReply {
		merged := make([]core.Event, n)
		copy(merged, rows)
		merged[n-1] = *a.preview
		return merged, n - 1
	}
	return append(rows, *a.preview), n
}

// transcriptView is the scrolling list of events.
func (a *App) transcriptView(c *ui.Context, listInset, composerInset float32, trackTurn bool) {
	evs, live := a.transcriptRows()
	hasPreview := live >= 0
	streamingReply := false
	if hasPreview {
		streamingReply = evs[live].Streaming
	} else if len(evs) > 0 {
		last := evs[len(evs)-1]
		streamingReply = last.Kind == core.EventMessage && last.Role == core.RoleAssistant && last.Streaming
	}
	hasWorkingTail := a.hasSel && !hasPreview && !streamingReply && a.turnRunning()
	count := len(evs)
	if hasWorkingTail {
		count++
	}
	a.list.Key = func(i int) any {
		if i < len(evs) {
			return evs[i].ID
		}
		return struct{ kind string }{"working"}
	}
	a.list.FollowEnd = a.following
	a.list.FollowAnimation = &ui.Smooth
	a.md.WrapCode = !wide(c)

	ui.Column(c).Grow(1).FillWidth().FillHeight().Children(func() {
		// The find bar closed since the last frame (Escape, or the window's own
		// close): hand the keyboard back to the body instead of leaving it
		// nowhere. Whoever closed it, this is the frame after.
		if !a.searching && a.findWasOpen {
			a.findWasOpen = false
			// A writable session's editor takes the focus; a read-only history
			// has no editor at all, so the transcript itself takes it.
			if a.hasSel && a.capsOf(a.selected).Has(core.CapSend) {
				a.composerFocus = true
			} else {
				a.bodyFocus = a.hasSel
			}
		}
		if a.searching {
			a.findWasOpen = true
		}
		if a.loading && len(evs) == 0 && !hasPreview {
			a.statePane(c, stateSpec{
				spinner: true,
				title:   S("state.loadingTitle"),
				body:    S("state.loadingBody"),
			})
			return
		}
		if a.loadErr != nil && len(evs) == 0 && !hasPreview {
			a.errorPane(c, a.loadErr)
			return
		}
		if !a.hasSel {
			if spec, ok := a.emptySpec(c); ok {
				a.statePane(c, spec)
				return
			}
			a.statePane(c, stateSpec{
				mark:  "nest",
				title: S("session.noneSelected"),
				body:  S("session.noneHint"),
				actions: func() {
					if a.primaryButton(c, S("session.openFirst")).Disabled(len(a.client.Sessions()) == 0).Clicked() {
						a.selectFirst()
					}
				},
			})
			return
		}
		if count == 0 {
			body := S("state.emptyBody")
			if !a.connected(a.selected) {
				body = S("composer.offlineHint")
			} else if !a.capsOf(a.selected).Has(core.CapSend) {
				body = S("state.emptyReadonlyBody")
			}
			a.statePane(c, stateSpec{
				mark:  "nest",
				title: S("state.emptyTitle"),
				body:  body,
			})
			return
		}
		if a.loadErr != nil {
			ui.Text(c, a.historyErrorText(a.loadErr)).FontSize(11).TextColor(a.pal.Blocked).Padding(Space8, Space24)
		}
		if a.loading {
			ui.Text(c, S("state.loadingTitle")).FontSize(11).TextColor(a.pal.Text3).Padding(Space8, Space24)
		}
		a.transcriptHistoryControls(c)
		// The find bar and error banners come and go above this list. Give
		// the widget (not only its rows) a stable identity before construction.
		prose := a.proseWidth(c)
		readingTop := float32(0)
		rowAtTop := 0
		targetRow, targetY, targetFound := -1, float32(0), false
		if a.turnGlide.active {
			for i, event := range evs {
				if event.ID == a.turnJump.id {
					targetRow = i
					break
				}
			}
			if targetRow < 0 {
				a.turnGlide = turnGlide{}
			}
		}
		transcript := ui.List(c.Key("transcript"), &a.list, count, func(i int) {
			// One centred column of reading width: a 1400-point window with the
			// prose pinned to the left edge is what made the transcript read as
			// a demo.
			ui.Row(c).Justify(ui.Center).Children(func() {
				if i < len(evs) {
					row := ui.Column(c).Width(prose)
					if tint := a.findRowTint(c, evs[i].ID); tint != ui.Transparent {
						row.Background(tint).Radius(RadiusCard).
							Transition(ui.ElementTransition{Duration: motion(c, MotionQuick), Colors: true})
					}
					row.Children(func() {
						if a.searching && a.findID != "" && evs[i].ID == a.findID {
							label := S("search.current")
							if a.findIndex < 0 {
								label = S("search.resultMarker")
							}
							ui.Row(c).Gap(Space8).AlignItems(ui.Center).Padding(Space4, 0).Children(func() {
								ui.Box(c).Size(5, 5).Radius(RadiusPill).Background(ui.Hex("#ffd60a"))
								ui.Text(c, label).FontSize(11).TextColor(a.pal.Working)
							})
						}
						a.eventRow(c, evs[i], prevEvent(evs, i), prose)
						if i == len(evs)-1 && streamingReply {
							a.transcriptActivity(c, S("event.writing"))
						}
					}).DrawOver(func(_ *ui.Painter, r ui.Rect) {
						if i == targetRow {
							targetY, targetFound = r.Y, true
						}
						if trackTurn && r.Y <= readingTop && r.Y+r.H > readingTop {
							rowAtTop = max(i, rowAtTop)
						}
					})
				} else {
					a.workingTailView(c, prose)
				}
			})
		}).Grow(1).Padding(Space16+listInset, transcriptPad, Space16, transcriptPad).PaddingBottom(Space16 + composerInset).Gap(0).Justify(ui.Start)
		transcript = transcript.TrackScroll(&a.transcriptScroll)
		if trackTurn {
			transcript.Draw(func(_ *ui.Painter, r ui.Rect) {
				readingTop, rowAtTop = r.Y+Space16+listInset+1, 0
				targetFound = false
			}).DrawOver(func(_ *ui.Painter, viewport ui.Rect) {
				if targetRow >= 0 {
					a.advanceTurnGlide(c, targetRow, viewport, targetY, targetFound, Space16+listInset)
				}
				if rowAtTop != a.turnAtTop {
					a.turnAtTop = rowAtTop
					c.Invalidate()
				}
				if jump := &a.turnJump; jump.id != "" && !jump.ready && !a.turnGlide.active {
					jump.first, jump.last = a.list.Visible()
					jump.ready = true
				}
				a.syncTranscriptFollowState()
				a.maybeLoadOlderTranscript()
			})
		} else {
			transcript.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
				a.syncTranscriptFollowState()
				a.maybeLoadOlderTranscript()
			})
		}
		if a.bodyFocus || a.bodyFocused {
			// A session with no editor still has a body to come back to. It is
			// focusable only while it holds the keyboard, so it never joins the
			// header's control row.
			transcript.Focusable().Label(S("transcript.body"))
			if a.bodyFocus {
				transcript.Focus()
				a.bodyFocus = false
				a.bodyFocused = true
			}
		}
	})
}

// syncTranscriptFollowState mirrors the list's user scroll into the app's
// follow flag. The list owns its internal following state, but the view sets
// FollowEnd from a.following every frame, so the flag has to be cleared when
// the person scrolls up or the next layout snaps back to the tail — and it has
// to be set again when they come back, or the pane never follows again: the
// conversation would sit still while messages arrived below the fold. Being
// within FollowSlack of the end counts as being at it.
func (a *App) syncTranscriptFollowState() {
	if a.transcriptScroll.MaxY <= Space32 {
		// Nothing to scroll: there is no position to keep or to return to.
		return
	}
	// AtEnd is the list's own answer and not a comparison of Y with MaxY: a
	// list gliding towards a new row shows its end while the offset still lags
	// it, and that glide must not be read as the person scrolling away.
	if a.list.AtEnd() || a.transcriptScroll.MaxY-a.transcriptScroll.Y <= FollowSlack {
		// A jump to a turn starts at the end and travels up, so the frame it
		// begins on is still at the end; following there would cancel it.
		if a.following || a.turnGlide.active {
			return
		}
		a.following = true
		a.list.FollowEnd = true
		// The list's own following flag is set from the exact end, so
		// FollowEnd alone would leave the remaining slack unscrolled.
		a.list.ScrollToEnd()
		return
	}
	if !a.following {
		return
	}
	a.following = false
	a.list.FollowEnd = false
	// Cancels a turn scroll that was still gliding towards a row.
	a.turnJump, a.turnGlide = turnJumpState{}, turnGlide{}
}

func (a *App) maybeLoadOlderTranscript() {
	if !a.transcriptMore || a.transcriptOlder || a.loading || a.loadErr != nil || !a.hasSel || a.terminalOnly() {
		return
	}
	// A room's log is read from its start and cut to the newest page, so its
	// cursor is the newest sequence read and there is no page before it to walk
	// to. Scrolling up must not ask for one.
	if _, isRoom := core.RoomIDOf(a.selected); isRoom {
		return
	}
	// ScrollState is the stable signal: List.Visible can remain stale for a
	// frame while a virtualized row is being measured. MaxY guards the first
	// layout frame so opening a session does not immediately page past the
	// initial snapshot.
	if a.transcriptScroll.MaxY <= 0 || a.transcriptScroll.Y > Space32 {
		return
	}
	a.loadOlderTranscript()
}

func (a *App) transcriptHistoryControls(c *ui.Context) {
	// A room's log is read from its start and cut to the newest page, so its
	// cursor is the newest sequence read and not a way back into the log: a
	// "load earlier" control here would ask the session path for a conversation
	// that is not one. The pane opens at the room's tail — but a tail that was
	// cut is worth saying, because a room that begins mid-sentence otherwise
	// reads as a room that was written that way.
	if _, isRoom := core.RoomIDOf(a.selected); isRoom {
		if a.transcriptMore {
			ui.Row(c).Width(a.proseWidth(c)).AlignSelf(ui.Center).Padding(Space4, transcriptPad).Children(func() {
				ui.Text(c, S("rooms.truncated")).FontSize(11).TextColor(a.pal.Text3).Wrap()
			})
		}
		return
	}
	// The herdr transcript loads earlier pages on upward scroll. A fixed
	// button at the top sits behind its floating session title.
	showLoadEarlier := a.transcriptMore && inventoryOf(a.sourceOf(a.selected.Source).Kind) != inventoryHerdr
	if !showLoadEarlier && a.loadErr == nil {
		return
	}
	ui.Row(c).Width(a.proseWidth(c)).AlignSelf(ui.Center).Padding(Space4, transcriptPad).Gap(Space8).Children(func() {
		if a.transcriptMore {
			label := S("history.loadEarlier")
			if a.transcriptOlder {
				label = S("history.loadingEarlier")
			} else if !showLoadEarlier {
				label = S("action.retry")
			}
			button := a.button(c, label).Disabled(a.transcriptOlder)
			if button.Clicked() {
				a.loadOlderTranscript()
			}
		}
		if a.loadErr != nil {
			ui.Text(c, S("history.loadFailed")).FontSize(11).TextColor(a.pal.Blocked)
		}
	})
}

func (a *App) workingTailView(c *ui.Context, w float32) {
	ui.Column(c).Width(w).Padding(Space16, 0, 0, 0).Children(func() {
		a.transcriptActivity(c, S("event.processing"))
	})
}

// readingWidth is how wide the transcript's prose column is. Codex's is about
// this: wide enough for a code block, narrow enough to read without turning the
// head.
const readingWidth = 720

// contentDisclosureMenuLabel names the overflow menu's details item after the
// view it switches to, as the header button does.
func (a *App) contentDisclosureMenuLabel() string {
	if a.contentMode > 0 {
		return S("header.foldAll")
	}
	return S("header.unfoldAll")
}

// readingWidthMenuLabel names the overflow menu's reading-width item after the
// view it switches to, as the header button does: the control is a choice between
// two views, and a menu that said "Toggle" made a person click to find out which
// way it went.
// readingWidthAction is what a click on the width button does, for its tooltip.
func readingWidthAction(wide bool) string {
	if wide {
		return S("header.readingStandardAction")
	}
	return S("header.readingWideAction")
}

func readingWidthMenuLabel(wide bool) string {
	if wide {
		return S("header.readingStandardAction")
	}
	return S("header.readingWideAction")
}

// transcriptPad is the gutter the prose keeps from the window edge when the
// window is narrower than the reading column.
const transcriptPad = Space16

// proseWidth is the reading column's actual width in this frame: the column,
// unless the window is narrower than that, in which case the window minus its
// gutters. A fixed 720 overflowed a 640-point window and cut every line off at
// the right edge, which is what the narrow screenshot showed.
func (a *App) proseWidth(c *ui.Context) float32 {
	w, _ := c.Size()
	if wide(c) {
		w -= a.sidebarWidth
	}
	avail := max(0, w-2*transcriptPad)
	if a.settings.Get().WideChat {
		return avail
	}
	return min(readingWidth, avail)
}

// prevEvent is the event before i, or an empty one at the start.
func prevEvent(evs []core.Event, i int) core.Event {
	if i <= 0 {
		return core.Event{}
	}
	return evs[i-1]
}

// sameRun reports whether two events are the same side of the conversation
// continuing, which is what lets a run of tool lines and paragraphs share one
// clock instead of printing a timestamp between every line.
//
// The side, not the exact kind: a tool call is the assistant working, so
// [message, tool, tool, message] is one run. Grouping on kind broke it at every
// transition and put four clocks in a row.
func sameRun(prev, e core.Event) bool {
	if prev.ID == "" || side(prev) != side(e) {
		return false
	}
	// In a group chat several agents answer one log. Two different speakers are
	// two voices, and joining them into one run is what made the room read as a
	// single agent talking to itself.
	if prev.Speaker != e.Speaker {
		return false
	}
	if e.At.IsZero() || prev.At.IsZero() {
		return true
	}
	previous, current := prev.At.Local(), e.At.Local()
	return current.Year() == previous.Year() && current.YearDay() == previous.YearDay() && e.At.Sub(prev.At) < 10*time.Minute
}

// side is who an event belongs to: the person, or the agent and its tools.
func side(e core.Event) core.Role {
	if e.Role == core.RoleUser {
		return core.RoleUser
	}
	return core.RoleAssistant
}

// eventRow draws one transcript event: a bubble for the person, Markdown for
// the agent, one folded line for a tool call.
func (a *App) eventRow(c *ui.Context, e core.Event, prev core.Event, w float32) {
	grouped := sameRun(prev, e)
	gap := Space24
	if prev.ID == "" {
		gap = 0
	} else if grouped {
		gap = Space12
		if (prev.Kind == core.EventTool || prev.Kind == core.EventThinking) &&
			(e.Kind == core.EventTool || e.Kind == core.EventThinking) {
			gap = Space4
		}
	}
	if view.IsBubble(e) {
		// A column, not a bare row: the clock belongs under the bubble, and a
		// row put it beside the bubble's right edge, on the same line.
		bubble := ui.Column(c).Width(w).Padding(gap, 0, 0, 0).Gap(Space4)
		// A message that was just sent rises into place, as a phone's does: the
		// row arrives at the end of a list that is already following its end, and
		// without the pose it appeared rather than landed. Only the local copy
		// animates — a row read back from the runtime is history, and history
		// does not move.
		if e.ID == localSentID && !c.Preferences().ReduceMotion {
			entered := ui.Local(bubble, "sent-in", func() bool { return false })
			pose := ui.Pose{}
			if !*entered {
				pose, *entered = ui.Pose{Scale: .94, Fade: 1, Y: 8}, true
				c.Invalidate()
			}
			bubble = bubble.AnimatePose(pose, ui.Animation{Duration: MotionQuick})
		}
		bubble.Children(func() {
			ui.Row(c).Justify(ui.End).Children(func() {
				// RadiusCard, not RadiusPanel: a message bubble is one to
				// three lines tall, and the panel radius at 20 turns a
				// one-line message into a pill. The card radius keeps the
				// corner soft without swallowing the shape.
				ui.Column(c).MaxWidth(w*.90).MinWidth(0).Padding(Space12, Space16).Radius(RadiusCard).
					Background(a.pal.Bubble).Children(func() {
					a.transcriptMarkdown(c, e)
				})
			})
			if !grouped {
				ui.Row(c).Justify(ui.End).Gap(Space8).AlignItems(ui.Center).PassThrough().Children(func() {
					a.eventTime(c, e)
				})
			}
		})
		return
	}
	ui.Column(c).Width(w).Padding(gap, 0, 0, 0).Gap(Space8).Children(func() {
		// The clock opens a run, so it is drawn before what it times.
		if !grouped && e.Kind != core.EventTool {
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).PassThrough().Children(func() {
				a.eventTime(c, e)
				ui.Spacer(c)
			})
		}
		switch e.Kind {
		case core.EventTool, core.EventThinking:
			a.foldedRow(c, e, w)
		case core.EventError:
			a.diagnosticView(c, e.Text, longDiagnostic(e.Text))
		case core.EventNotice:
			if commandFailure(e.Text) {
				a.diagnosticView(c, e.Text, longDiagnostic(e.Text))
			} else {
				ui.Text(c, e.Text).FontSize(12).TextColor(a.pal.Text3)
			}
		case core.EventScreen:
			a.screenView(c, e)
		default:
			if e.Kind == core.EventMessage && e.Role == core.RoleAssistant {
				// A group chat has several voices in one log: the speaker opens
				// the reply, above the text, in the same small grey the clock
				// uses. Without it a person cannot tell who answered, and the
				// pane reads as one agent writing both sides.
				if e.Speaker != "" {
					ui.Text(c, e.Speaker).FontSize(FontLabel).Bold().
						TextColor(a.pal.Text2).MaxLines(1)
				}
				a.transcriptMarkdown(c, e)
				a.eventTokens(c, e)
				return
			}
			// The person's own message is what a turn is anchored on, and it
			// was drawn in the same quiet ink as a tool line while the reply
			// was not. It takes the body ink and the body size; the reply keeps
			// the reading size, which is what a long answer is read at.
			if e.Role == core.RoleUser {
				if !a.searchRichText(c, e.Text, 14, a.pal.Text) {
					ui.Text(c, e.Text).FontSize(14).TextColor(a.pal.Text).Selectable()
				}
			} else if !a.searchRichText(c, e.Text, 13, a.pal.Text2) {
				ui.Text(c, e.Text).FontSize(13).TextColor(a.pal.Text2).Selectable()
			}
		}
		a.eventTokens(c, e)
	})
}

// transcriptMarkdown uses the same native parser for history and the live
// excerpt. Stream can render an unfinished fence or inline span in place.
func (a *App) transcriptMarkdown(c *ui.Context, e core.Event) {
	opts := &a.md
	if e.Role == core.RoleAssistant {
		opts = &a.replyMarkdown
		opts.WrapCode = a.md.WrapCode
	}
	source := e.Text
	if highlighted := a.highlightMarkdown(e.ID, e.Text); highlighted != e.Text {
		source = highlighted
	}
	if e.Streaming {
		markdown.Stream(c, source, opts)
	} else {
		markdown.View(c, source, opts)
	}
}

// eventTime is the small grey clock that opens a run of events.
func (a *App) eventTime(c *ui.Context, e core.Event) {
	if t := view.Clock(e.At); t != "" {
		ui.Text(c, t).FontSize(FontLabel).TextColor(a.pal.Text3).Tooltip(e.At.Local().Format(time.DateTime))
	}
}

// eventTokens is the turn's accounting, when the runtime reported it.
//
// It is the quietest thing on the row and the last thing in it: the counts are
// there to answer "how much did that cost" when someone asks, and a row of six
// digits is not what a person is reading a reply for. They are abbreviated —
// 12.4K rather than 12,431 — and the exact number is in the tooltip, which is
// where a number that wants to be exact belongs.
func (a *App) eventTokens(c *ui.Context, e core.Event) {
	if e.Tokens == nil {
		return
	}
	in, out := e.Tokens.In, e.Tokens.Out
	if in == 0 && out == 0 {
		return
	}
	exact := fmt.Sprintf(S("event.tokensExact"), view.TokensExact(in), view.TokensExact(out))
	ui.Text(c, fmt.Sprintf("%s ↑ %s ↓", view.Tokens(in), view.Tokens(out))).
		FontSize(10).TextColor(a.pal.Text3.Alpha(.75)).Tooltip(exact).Unselectable()
}

// foldedRow is a tool call or a reasoning block: one monospace line, opened by
// a click into its body.
func (a *App) foldedRow(c *ui.Context, e core.Event, w float32) {
	open := a.contentDisclosureOpen(e.ID)
	label, text := view.EventHeading(e), e.Text
	if e.ChildID != "" && e.Tool == "" {
		label = e.Title
		if label == "" {
			label = S("event.subagent")
		}
		child := core.SessionKey{Source: a.selected.Source, ID: e.ChildID}
		if session, ok := a.client.Session(child); ok && session.ParentID == a.selected.ID {
			if a.button(c, label).Label(S("event.subagent") + " · " + label).Clicked() {
				a.open(child)
			}
			return
		}
	}
	if e.Output != "" {
		if text != "" {
			text += "\n\n" + S("event.output") + "\n"
		}
		text += e.Output
	}
	// toolName is drawn as a wrench before the row's words, not written into them:
	// a column of tool rows is scanned for what was touched, and the tool's name
	// is the same word on every line of it. It stays in the row's accessible name
	// and its tooltip, so nothing is lost to a screen reader or a hover.
	toolName := ""
	if e.Kind == core.EventTool {
		toolName = e.Tool
		if summary, output, ok := terminalResult(text); ok {
			label = summary
			text = output
		}
	}
	if e.Kind == core.EventThinking {
		label = S("event.thinking")
	}
	ui.Row(c).Width(w).Gap(Space4).AlignItems(ui.Center).PassThrough().Children(func() {
		row := ui.Row(c).Width(maxf(0, w-30)).Padding(Space8, Space12).Radius(RadiusControl).Gap(Space8).AlignItems(ui.Center).
			MinHeight(a.tapMin()).
			Focusable().Role(ui.RoleButton).Label(label)
		row.Children(func() {
			// The arrow is the affordance, so it is the one thing that answers the
			// pointer; a row of grey glyphs with no change under the cursor reads as
			// inert text.
			name := "chevron-right"
			if open {
				name = "chevron-down"
			}
			ui.Icon(c, icon(name)).Size(9, 9).TextColor(a.pal.Text3)
			if toolName != "" {
				ui.Icon(c, icon("tool")).Size(11, 11).TextColor(a.pal.Text3).Tooltip(toolName).Label(toolName)
			}
			if !a.searchRichText(c, label, 12, a.pal.Text2) {
				ui.Text(c, label).Font("monospace").FontSize(12).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
			}
		})
		if row.Clicked() {
			// An individual click returns to ordinary per-row disclosure so the
			// toolbar mode never fights a person's next local choice.
			a.contentMode = 0
			if a.folded == nil {
				a.folded = map[string]bool{}
			}
			a.folded[e.ID] = !open
			a.list.HoldPlace()
			a.refresh()
		}
	})
	if open {
		// A tool call's body arrives with a short fade-and-slide rather than a
		// jump: the row is a disclosure, and a disclosure that snaps makes the
		// transcript look like it reflowed by accident. motion() turns this into
		// an instant change when the system asks for less motion.
		ui.Column(c).Padding(0, Space12).
			Transition(ui.ElementTransition{
				Duration: motion(c, MotionQuick),
				Colors:   true,
				Enter:    &ui.Motion{},
			}).
			Children(func() {
				for _, q := range e.Questions {
					ui.Text(c, q.Question).FontSize(13).TextColor(a.pal.Text).Wrap()
					if len(q.Options) > 0 {
						ui.Text(c, strings.Join(q.Options, " · ")).FontSize(12).TextColor(a.pal.Text2).Wrap()
					}
				}
				if e.ChildID != "" {
					child := core.SessionKey{Source: a.selected.Source, ID: e.ChildID}
					if session, ok := a.client.Session(child); ok && session.ParentID == a.selected.ID &&
						a.button(c, S("event.subagent")+" · "+session.Title).Clicked() {
						a.open(child)
					}
				}

				ui.Column(c).Radius(RadiusControl).Background(a.pal.Code).Children(func() {
					ui.Row(c).Padding(Space4, Space12).Gap(Space8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf(S("event.lines"), strings.Count(text, "\n")+1)).FontSize(11).TextColor(a.pal.Text3)
						ui.Spacer(c)
						if e.Truncated && a.capsOf(a.selected).Has(core.CapExpand) {
							if a.button(c, S("event.expand")).FontSize(11).Disabled(!a.connected(a.selected)).Clicked() {
								a.expand(e)
							}
						}
						if b := iconSquare(c, "copy", S("action.copy"), a.tapSize(24)); b.Clicked() {
							a.copyText(text)
						}
					})
					ui.Scroll(c).MaxHeight(320).Padding(Space8, Space12, Space12, Space12).Children(func() {
						if !a.searchRichText(c, text, 12, a.pal.Text2) {
							body := ui.Text(c, text).FontSize(12).TextColor(a.pal.Text2).LineHeight(1.5).Selectable()
							if e.Kind == core.EventTool {
								body.Font(MonoCode)
							}
						}
					})
				})
			})
	}
}

func (a *App) expand(e core.Event) {
	k, cl := a.selected, a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		body, err := cl.Expand(ctx, k, e.ID)
		a.update(func() {
			if a.client != cl || !a.hasSel || a.selected != k {
				return
			}
			if err != nil {
				a.toastErr(err.Error())
				return
			}
			for i := range a.transcript {
				if a.transcript[i].ID == e.ID {
					events := slices.Clone(a.transcript)
					events[i].Text = body
					events[i].Truncated = false
					a.transcript = events
					break
				}
			}
		})
	}()
}

func (a *App) transcriptActivity(c *ui.Context, label string) {
	still := c.Preferences().ReduceMotion
	muted, accent := a.pal.Text3.Alpha(.68), a.pal.AccentText
	ui.Row(c).Role(ui.RoleStatus).Gap(Space8).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(22, Space16).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
			const period = 1100 * time.Millisecond
			phase := 0.0
			if !still {
				phase = float64(p.Now().UnixNano()%int64(period)) / float64(period)
				p.AnimationFrameRate(30)
			}
			for dot := range 3 {
				lift := float32(0)
				if !still {
					crest := .5 + .5*math.Cos(2*math.Pi*(phase-.16*float64(dot)))
					lift = float32(crest * crest)
				}
				const diameter = 5
				x := r.X + .5 + Space8*float32(dot)
				y := r.Y + (r.H-diameter)/2 + 1.5 - 4.5*lift
				p.Fill(ui.Rect{X: x, Y: y, W: diameter, H: diameter}, muted.Mix(accent, lift), diameter/2.0)
			}
		})
		ui.Text(c, label).FontSize(FontLabel).TextColor(a.pal.Text3)
	})
}

// motion is how long a transition takes in this frame, and the only place that
// decides it: negative means "show the change at once", which is what a person
// who asked the system for less motion gets.
//
// The preference is read per frame rather than cached, because it can change
// while the window is open and the next frame should already obey it.
func motion(c *ui.Context, d time.Duration) time.Duration {
	return motionFor(c.Preferences(), d)
}

// motionFor is the same decision without a frame around it, so a test can ask
// both preferences directly.
//
// It returns a negative duration, not zero, for less motion. MyGo reads a zero
// Duration as "the default 200 ms" and a negative one as "no transition at
// all", so zero would turn animation *on* for the people who asked it off —
// the opposite of what this is for.
func motionFor(p ui.Preferences, d time.Duration) time.Duration {
	if p.ReduceMotion {
		return -1
	}
	return d
}

// colourTransition animates a state change and nothing else: the reference
// allows 200 ms ease-out on colour, and forbids displacement or scaling, which
// is what makes a desktop app read as a web page imitating one.
func colourTransition(c *ui.Context) ui.ElementTransition {
	return ui.ElementTransition{
		Duration: motion(c, MotionDuration),
		Colors:   true,
	}
}

// stateSpec is one "nothing to show" panel.
type stateSpec struct {
	// mark is the icon above the title, when there is no spinner: a drawing
	// from the icon set rather than a character, so the empty states belong to
	// the same visual language as the rest of the window.
	mark string
	// spinner shows a spinner in place of the glyph.
	spinner bool
	title   string
	body    string
	// actions build the buttons under the body.
	actions func()
}

// statePane draws an empty, loading or failed state as one quiet panel: a mark,
// a sentence about what is happening, a second sentence about what to do, and
// the buttons that do it.
//
// It exists because these states used to be a bare line of grey text, which is
// what "looks like a demo" means: a person staring at a window that says
// "Choose a session" with no hint about where sessions come from.
func (a *App) statePane(c *ui.Context, spec stateSpec) {
	ui.Column(c).Grow(1).Center().Gap(Space12).Padding(Space24).Children(func() {
		if spec.spinner {
			ui.Spinner(c)
		} else if spec.mark != "" {
			ui.Icon(c, icon(spec.mark)).Size(32, 32).TextColor(a.pal.Text3)
		}
		if spec.title != "" {
			// This pane is the window's one display surface: no data, no
			// controls, just a statement and one action. That is where the
			// reference's heading size and its serif belong; the body and every
			// control stay at desktop density, which is what the same reference
			// asks for. A narrow window steps down to the subheading size, so a
			// phone does not get a headline wider than its screen.
			// Three sizes, one per token, by how much room the pane has: the
			// reference's display size on a wide window, its heading on a
			// narrower one, its subheading on a phone. A single size at every
			// width is what makes a placeholder look pasted in.
			w, _ := c.Size()
			size := FontSubhead
			switch {
			case w >= 1100:
				size = FontDisplay
			case wide(c):
				size = FontHeading
			case w >= 760:
				size = FontTitle
			}
			// Tracking is part of the size: display serif set at exactly the
			// font's spacing reads loose at 40 and cramped at 24, so the
			// reference's -0.01em is applied through Tracking, which derives
			// the DIPs from the point size.
			ui.Text(c, spec.title).Font(SerifDisplay).FontSize(size).FontWeight(600).
				LetterSpacing(Tracking(size)).
				TextColor(a.pal.Text).MaxWidth(420).TextAlign(ui.Center)
		}
		if spec.body != "" {
			ui.Text(c, spec.body).FontSize(13).TextColor(a.pal.Text3).
				MaxWidth(420).TextAlign(ui.Center).LineHeight(1.6)
		}
		if spec.actions != nil {
			ui.Row(c).Gap(Space8).Justify(ui.Center).Children(spec.actions)
		}
	})
}

// errorPane uses structured, credential-safe diagnostics and a read-only retry.
func (a *App) errorPane(c *ui.Context, err error) {
	body := a.historyErrorText(err)
	a.statePane(c, stateSpec{
		mark:  "alert",
		title: S("error.title"),
		body:  body,
		actions: func() {
			if a.primaryButton(c, S("conn.retry")).Disabled(a.sourceRetrying[a.selected.Source]).Clicked() {
				if !a.connected(a.selected) {
					a.retrySource(a.selected.Source)
				} else {
					a.loading = true
					a.loadErr = nil
					a.load(a.selected)
				}
			}
			if a.button(c, S("header.settings")).Clicked() {
				a.openSourceSettings(a.selected.Source)
			}
		},
	})
}

// turnRunning reports whether the open session is working.
func (a *App) turnRunning() bool {
	s, ok := a.session()
	return ok && s.Status == core.StatusWorking
}

// toastLayer draws the transient messages.
func (a *App) toastLayer(c *ui.Context, bottom float32) {
	ts := a.liveToasts()
	if len(ts) == 0 {
		return
	}
	// Absolutely positioned, not a row in the flow. As a Fill() column it took
	// part in the layout, so while a toast was on screen the whole window was
	// laid out shorter than its own height and the rest stayed black: the
	// interface visibly jumped whenever a message appeared.
	ui.Column(c).Absolute().Left(0).Right(0).Bottom(bottom).IgnoreInput(true).ZIndex(3).
		AlignItems(ui.Center).Gap(Space8).Children(func() {
		for _, t := range ts {
			col := a.pal.Text2
			if t.err {
				col = a.pal.Blocked
			}
			w, _ := c.Size()
			a.floatingSurface(ui.Row(c).MaxWidth(min(520, w-2*Space16)).Padding(Space8, Space16).Gap(Space8).
				AlignItems(ui.Center).Radius(RadiusPill), a.pal.glassSurface(.78, .74)).Children(func() {
				if t.err {
					ui.Icon(c, icon("alert")).Size(Space16, Space16).TextColor(col).Shrink(0)
				}
				ui.Text(c, t.text).FontSize(12).TextColor(col).Wrap().MinWidth(0).Shrink(1)
			})
		}
	})
}

// screenView draws a terminal screen capture.
//
// A pane the runtime cannot name a session file for is read as its screen, and
// a screen is not prose: it is a fixed-width picture with box drawing, ANSI-era
// alignment and a status bar. Rendering it as a paragraph is what put the agent
// TUI's own rules and counters into the middle of a chat. It is shown instead as
// what it is — a monospace capture in the code surface, folded when it is long,
// labelled as a screen rather than as something either side said.
func (a *App) screenView(c *ui.Context, e core.Event) {
	text := strings.TrimRight(e.Text, "\n")
	if strings.TrimSpace(text) == "" {
		return
	}
	lines := strings.Count(text, "\n") + 1
	collapsible := lines > 24 || e.Truncated
	open := a.contentDisclosureOpen(e.ID)
	label := fmt.Sprintf(S("event.screen"), lines)
	if e.Truncated {
		label += " · " + S("event.screenCut")
	}
	ui.Row(c).Gap(Space4).AlignItems(ui.Center).PassThrough().Children(func() {
		row := ui.Row(c).Padding(Space8, Space12).Radius(RadiusControl).Gap(Space8).AlignItems(ui.Center).
			MinHeight(a.tapMin()).Focusable().Role(ui.RoleButton).Label(label)
		row.Children(func() {
			name := "chevron-right"
			if open || !collapsible {
				name = "chevron-down"
			}
			ui.Icon(c, icon(name)).Size(9, 9).TextColor(a.pal.Text3)
			ui.Text(c, label).FontSize(12).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
		})
		if row.Clicked() && collapsible {
			a.contentMode = 0
			if a.folded == nil {
				a.folded = map[string]bool{}
			}
			a.folded[e.ID] = !open
			a.list.HoldPlace()
			a.refresh()
		}
	})
	if collapsible && !open {
		return
	}
	ui.Column(c).Radius(RadiusCard).Background(a.pal.Code).Clip().Children(func() {
		ui.Row(c).Padding(Space4, Space12).Gap(Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, S("event.screenSource")).FontSize(11).TextColor(a.pal.Text3)
			ui.Spacer(c)
			if b := iconSquare(c, "copy", S("action.copy"), a.tapSize(24)); b.Clicked() {
				a.copyText(text)
			}
		})
		ui.Scroll(c).MaxHeight(320).Padding(Space8, Space12, Space12, Space12).Children(func() {
			ui.Text(c, text).Font(MonoCode).FontSize(12).LineHeight(1.45).
				TextColor(a.pal.Text2).Selectable()
		})
	})
}
