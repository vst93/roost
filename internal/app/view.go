package app

import (
	"context"
	"fmt"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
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
	// Where the window shows a material (macOS, Windows 11 22H2), the root
	// draws nothing and the sidebar floats on the frosted desktop. Everywhere
	// else — Linux, older Windows, a develop build with no material — the
	// root paints the deepest grey so the window is never see-through. This
	// is the one switch the whole glass layering depends on, so it is asked
	// once here and passed down rather than re-queried per pane.
	//
	// It is named `windowMaterial` rather than `glass`, which is the plugin's
	// package name: a local called `glass` in this function made
	// `glass.ScrollEdge` a field lookup on a bool, and the compiler's complaint
	// was about a missing field rather than about the shadowing that caused it.
	windowMaterial := a.glass(c)
	if windowMaterial {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(a.pal.Bg)
	}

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
		a.splitView(c, windowMaterial)
	} else {
		a.narrowView(c, windowMaterial)
	}
	a.paletteView(c)
	a.newChatView(c)
	a.queueDetailView(c)
	a.groupManagerView(c)
	a.bookmarksView(c)
	a.localTitleView(c)
	a.requestsView(c)
	a.localRecoveryView(c)
	a.draftsView(c)
	a.queuesView(c)
	a.shortcutHelpView(c)
}

// glass reports whether the window has a material of the platform's behind it,
// which is what lets the sidebar be a pane over the desktop.
//
// It is not the question the composer and the dialogs ask. Those two sample
// what this frame painted under them, not the desktop, and the plugin draws
// that with its own shaders on every platform — so they are glass whether or
// not the window has a material, and gating them on this was the reason the
// whole window went flat grey on Linux and on Windows before 11 22H2. Only the
// sidebar needs a real window material, because only the sidebar has the
// desktop behind it.
func (a *App) glass(c *ui.Context) bool { return c.Vibrancy() }

// floatGlass reports whether a floating surface — the composer, a dialog —
// is drawn as glass. It always is: `glass.Glass` is a shader of this frame's
// own pixels, so there is nothing platform-specific left to ask about. Reduce
// Transparency is not asked about here either; the plugin reads it itself and
// falls back to an opaque surface, which is the one place that decision
// belongs.
func (a *App) floatGlass() bool { return true }

// overlaySurface gives a floating panel its surface.
//
// Over the material the panel is a pane of glass: what it covers — the dimmed
// transcript — shows through it frosted, which is what makes a dialog feel laid
// on the window rather than pasted over it. With no material (Linux, Windows
// before 11 22H2) the same panel is the elevated grey, because a hole in a
// window with nothing behind it is a hole, not a material.
//
// The panel must already carry its Radius: glass is shaped by the element's
// radius, exactly as a background is, so the caller keeps its own corners.
func (a *App) overlaySurface(c *ui.Context, panel ui.Element) ui.Element {
	if w, _ := c.Size(); w > 0 {
		panel = a.sheetPanel(panel, w)
	}
	// Every dialog passes through here, so the arrival lives here too rather
	// than at twelve call sites that would drift apart.
	//
	// It is a pose, not a Transition's Enter, and that is not a preference. An
	// Enter only fires when an element appears inside a parent that the frame
	// before showed; a dialog is built from nothing — its overlay, its backdrop
	// and its panel all appear in one frame — so the Enter never ran and every
	// dialog in this window popped into place with no transition at all. The
	// pose is the documented way to come in from somewhere: pose it away in one
	// build, ask for the next frame, and pose it at its place in that one.
	entered := ui.Local(panel, "entered", func() bool { return false })
	pose := ui.Pose{}
	if !*entered {
		pose, *entered = ui.Pose{Scale: 1 - OverlayScale, Fade: 1}, true
		c.Invalidate()
	}
	// Reduce Motion is answered by a negative duration, which AnimatePose reads
	// as "go there at once": the panel still appears, it just does not travel.
	panel = panel.AnimatePose(pose, ui.Animation{Duration: motion(c, MotionOverlay)})
	// The rim and the lift are here, not at the twelve call sites: they are
	// what makes a panel read as laid on the window rather than as a region of
	// it, and a dialog that came out with neither would be a rectangle of one
	// grey against another with no edge at all. Ten of the twelve had their
	// own `.Border(1, Stroke)` and two had a shadow instead; both are now one
	// answer in one place.
	//
	// The rim is a stroke rather than the hairline grey because a stroke
	// composites over whatever the panel is made of — glass or elevated grey —
	// and the hairline is an opaque colour that only works on an opaque
	// surface.
	panel = panel.Border(1, a.pal.Stroke)
	if a.floatGlass() {
		// Liquid Glass, from the plugin: it bends and lights the pane, which is
		// what the style is. The 40-point blur of criterion 1 is on the
		// backdrop behind it (overlayBack), where it is a backdrop blur rather
		// than a panel's material — `glass.Blur{Radius: OverlayBlur}`.
		return panel.Material(glass.Glass{})
	}
	return a.pal.Elevation(panel.Background(a.pal.Elevated))
}

// overlayBack is the dimmed backdrop every dialog is laid on, and where the
// dialog sits in it.
//
// On a desktop that is the middle of the window: a dialog is a thing you look
// at. On a phone it is the bottom edge: a dialog there is a sheet, and a sheet
// that floated in the middle at thumb height would be the one place nobody can
// reach. Both are the same backdrop; only the alignment differs, so every
// dialog gets the phone's shape without knowing it has one.
func (a *App) overlayBack(c *ui.Context) ui.Element {
	back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal()
	if a.floatGlass() {
		// Criterion 1's 40-point blur, and it belongs here rather than on the
		// panel: the material covers the window behind the dialog, which is the
		// thing that has to be blurred. `glass.Blur` is the plugin's knob for
		// it — an earlier draft of DESIGN.md claimed the toolkit offered no
		// such knob, and that was wrong: `Blur{Radius: 40}` is exactly it.
		//
		// The dim is a child, because a material replaces an element's
		// background: blur first, then the scrim over it, then the panel.
		back.Material(glass.Blur{Radius: OverlayBlur})
		back.Children(func() {
			ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(true).
				Background(ui.RGBA(0, 0, 0, 0.34))
		})
	} else {
		back.Background(ui.RGBA(0, 0, 0, 0.55))
	}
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
func (a *App) splitView(c *ui.Context, windowMaterial bool) {
	bar := c.TitleBar()
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		a.sidebar(c, bar, windowMaterial)
		// One 1px line, never a shadow and never thicker. Over the material it
		// is the translucent white stroke; over opaque surfaces it is the
		// hairline grey.
		divider := a.pal.Hairline
		if windowMaterial {
			divider = a.pal.Stroke
		}
		ui.Box(c).Width(1).Background(divider).FillHeight()
		// The content half is always opaque. Only the sidebar floats on the
		// material; letting the transcript go transparent would put the
		// desktop behind the text, and no sentence is readable over a
		// wallpaper. The material is a sidebar's, not the window's.
		ui.Column(c).Grow(1).FillHeight().Background(a.pal.Panel).Children(func() {
			// The header floats over the transcript: the prose scrolls under
			// the glass bar and fades into it, which is the one thing a
			// material is for.
			//
			// The two are the other way round from how it looks. The header is
			// the child *in flow*, and the content is the absolute one laid
			// over the whole column. MyGo puts the children in flow first and
			// the absolute ones above them, in the accessibility tree and in
			// the Tab order, so building the content in flow and the header
			// absolute put the toolbar's four actions *after* the composer:
			// Tab out of the transcript jumped back up to the top of the
			// window. ZIndex moves the painting; it does not move the focus.
			// This way the bar is first in the reading order and the prose
			// still starts at the top of the pane.
			a.header(c, bar)
			ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Children(func() {
				a.localStorageBanner(c)
				a.chatArea(c)
			})
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(a.headerEdge(bar)).
				IgnoreInput(true).ZIndex(1).
				Material(glass.ScrollEdge{Hard: true, Background: a.pal.Panel})
		})
	})
}

// narrowView is the phone-and-small-window layout: one pane at a time, with a
// bar of tabs at the bottom on a phone.
//
// MyGo v0.10 lays the root out inside the system safe area (including the
// keyboard). Applying those insets again would waste the phone's usable area.
func (a *App) narrowView(c *ui.Context, windowMaterial bool) {
	bar := c.TitleBar()
	pane := ui.Column(c).Fill().Children(func() {
		// One pane at a time, and the pane is opaque: the sidebar's material
		// belongs to the desktop layout, where there is a sidebar beside
		// content. A full-screen list drawn on the material would put the
		// desktop behind a list of sessions.
		ui.Column(c).Grow(1).Background(a.pal.Panel).Children(func() {
			if !a.hasSel {
				// The list fills the pane here, so it is the sidebar's own
				// surface rather than the content's.
				a.sidebar(c, bar, false)
				return
			}
			a.header(c, bar)
			ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Children(func() {
				a.localStorageBanner(c)
				a.chatArea(c)
			})
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(a.headerEdge(bar)).
				IgnoreInput(true).ZIndex(1).
				Material(glass.ScrollEdge{Hard: true, Background: a.pal.Panel})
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
	if !a.hasSel {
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
	b := ui.Button(c, label)
	if h := a.tapMin(); h > 0 {
		b.MinHeight(h)
	}
	return b
}

// primaryButton is the one emphasised action on a surface, sized as button is.
func (a *App) primaryButton(c *ui.Context, label string) ui.Element {
	b := ui.PrimaryButton(c, label)
	if h := a.tapMin(); h > 0 {
		b.MinHeight(h)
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
				Focusable().Role(ui.RoleButton).Label(label).Tooltip(label).Children(func() {
				ui.Icon(c, icon(name)).Size(TouchTarget/2, TouchTarget/2).TextColor(col)
			})
			if e.Clicked() {
				fn()
			}
		}
		tab("sessions", S("tab.sessions"), !a.hasSel, func() {
			a.showSessionList()
		})
		tab("chat", S("tab.chat"), a.hasSel, func() {
			if !a.hasSel {
				a.selectFirst()
			}
		})
		tab("gear", S("tab.settings"), false, func() { a.openSettings() })
	})
}

// chatArea is the transcript and its composer, with the terminal beside them
// when it is open: the terminal takes a third of the width, because the point
// of it is to watch both.
func (a *App) chatArea(c *ui.Context) {
	if a.termOpen && a.term != nil && wide(c) {
		ui.Row(c).Grow(1).FillHeight().AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Grow(2).FillHeight().Children(func() {
				a.transcriptView(c)
				a.composerView(c)
			})
			ui.Box(c).Width(1).Background(a.pal.Hairline).FillHeight()
			ui.Column(c).Grow(1).FillHeight().Children(func() {
				a.terminalView(c)
			})
		})
		return
	}
	if a.termOpen && a.term != nil {
		// A narrow window shows one of them, and the terminal is the one the
		// person just asked for.
		a.terminalView(c)
		return
	}
	a.transcriptView(c)
	if a.hasSel {
		a.composerView(c)
	}
}

// sidebar draws the three sections and the footer.
//
// With a material behind the window the sidebar paints pal.Glass — the deep
// grey at 80% — and lets the platform's material show through it: that is the
// reference's sidebar, and it is a paint of its own rather than nothing, since
// an unpainted column would show the desktop untoned. Without a material it is
// the deepest grey, and the halves are told apart by a single 1px stroke. The
// sidebar is never wrapped in a border or a shadow.
func (a *App) sidebar(c *ui.Context, bar ui.TitleBar, glass bool) {
	pane := ui.Column(c).FillHeight()
	if wide(c) {
		pane.Width(a.sidebarWidth)
	} else {
		pane.FillWidth()
	}
	if glass {
		// The reference's sidebar: 80% opaque deep grey over a blurred
		// backdrop. pal.Glass is that layer; the blur behind it is the system
		// material this window was created with (VibrancySidebar), because a
		// window's material is drawn by the platform — mygo does not expose a
		// radius for it, and the glass plugin's Blur samples this frame, not
		// the desktop, so it could not stand in.
		pane.Background(a.pal.Glass)
	} else {
		// Below the material the sidebar is the deepest grey, not the mid one:
		// the content half beside it is a step lighter, and the toolbar a step
		// lighter again. That is the three-depth scale, and filling the sidebar
		// with the content's grey collapsed it to two.
		pane.Background(a.pal.Bg)
	}
	pane.
		Padding(0, 0, 0, 0).
		Children(func() {
			// The traffic lights sit over the sidebar's top on macOS, so its
			// first content starts below them.
			top := bar.Bottom
			if top < 10 {
				top = 10
			}
			ui.Row(c).Height(top+44).Padding(top, Space12, 0, Space12).DragWindow().
				AlignItems(ui.Center).Children(func() {
				// The app's own name, in the display serif but at UI size: a
				// window title, not a headline. The serif's display sizes
				// (24/32/40) are spent on the empty-state pane, the one
				// surface that is a statement rather than a control; putting
				// them here as well would push the session list down and
				// break the desktop density the same reference asks for.
				ui.Text(c, "roost").Font(SerifDisplay).FontSize(15).Bold().TextColor(a.pal.Text)
				ui.Spacer(c)
				if b := iconSquare(c, "help", S("help.title"), a.actionSize()); b.KeyShortcuts(0, ui.KeyF1).MinHeight(a.actionSize()).Clicked() {
					a.openShortcutHelp()
				}
				if !a.hasSel {
					a.conversationNavigation(c)
				}
				if a.anyAsk() > 0 {
					ui.Badge(c, fmt.Sprint(a.anyAsk())).Background(a.pal.Blocked).TextColor(a.pal.Bg)
				}
			})
			ui.Row(c).Padding(Space4, Space12, Space8, Space12).Gap(Space4).Children(func() {
				// The palette entry is the magnifier: it is the same action as
				// the header's search, and giving one a word and the other a
				// drawing made them look like different things.
				if b := iconButton(c, "search", S("header.search")); b.Grow(1).MinHeight(a.actionSize()).Clicked() {
					a.openPalette()
				}
				if len(a.client.Creatable()) > 0 {
					if b := iconSquare(c, "plus", S("header.new"), a.actionSize()); b.Clicked() {
						a.openNewChat()
					}
				}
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
				if items[i].header {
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
			ui.List(c.Key("session-sidebar"), &a.sidebarList, len(items)).Grow(1).Rows(func(r ui.ListRow) {
				// One row per section header, then its sessions, so a single
				// virtual list holds the whole sidebar.
				a.sidebarRow(c, r, items, glass)
			}).Children(func() {
				// A list with no rows shows this instead, which is the first
				// thing a new install sees: it has to say what roost is for and
				// what to do next, not sit blank.
				if len(a.client.Sessions()) > 0 {
					a.filterNoMatchNotice(c)
				} else {
					a.sidebarEmpty(c)
				}
			})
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
	next   bool
	group  view.Group
	row    view.Row
}

func (a *App) sidebarItems() []sidebarItem {
	var out []sidebarItem
	for _, g := range a.filteredGroups() {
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

func (a *App) sidebarRow(c *ui.Context, r ui.ListRow, items []sidebarItem, glass bool) {
	if r.Index >= len(items) {
		return
	}
	it := items[r.Index]
	if it.header {
		closed := a.sidebarNav.collapsed[it.group.Bucket]
		row := ui.Row(c).Padding(Space12, Space16, Space8, Space16).Gap(Space8).AlignItems(ui.Center).
			MinHeight(a.tapMin()).
			Focusable().Role(ui.RoleButton).Label(it.group.Title).Transition(colourTransition(c))
		if row.Hovered() {
			row.Background(a.pal.Hover)
		}
		row.Children(func() {
			name := "chevron-down"
			if closed {
				name = "chevron-right"
			}
			ui.Icon(c, icon(name)).Size(11, 11).TextColor(a.pal.Text3)
			// A section label: small, so it takes the reference's open
			// tracking (0.02em) rather than the display's tight one.
			ui.Text(c, it.group.Title).FontSize(FontLabel).Bold().
				LetterSpacing(TrackingLabel(FontLabel)).TextColor(a.pal.Text3)
			ui.Text(c, fmt.Sprint(len(it.group.Rows))).FontSize(11).TextColor(a.pal.Text3)
		})
		if row.Clicked() {
			if a.sidebarNav.collapsed == nil {
				a.sidebarNav.collapsed = map[core.Bucket]bool{}
			}
			a.sidebarNav.collapsed[it.group.Bucket] = !closed
			a.refresh()
		}
		return
	}
	a.sessionRow(c, r, it.row, glass)
}

// sessionRow is one session: title, metadata, status dot, and the local hints.
//
// A row's own surface is the *only* thing that can hide the material: with the
// sidebar transparent, a row painted in the panel grey would cover the glass
// it sits on and the whole sidebar would look opaque again. So with a material
// a resting row draws nothing, and only hover and selection — which are states,
// not decoration — paint a surface.
func (a *App) sessionRow(c *ui.Context, r ui.ListRow, row view.Row, glass bool) {
	s := row.Session
	sel := a.hasSel && a.selected == s.Key()
	bg := a.pal.Panel
	if glass {
		bg = ui.Transparent
	}
	if r.Hovered() {
		bg = a.pal.Hover
	}
	if sel {
		bg = a.pal.Selected
	}
	// The row is one desktop list row: two lines of text at the 44-point
	// token's scale, not a card. The gutters are the row's own, not a
	// wrapper's: an outer inset would put the row plus its insets off the
	// 44-point token the layout gate measures. A title (17) + caption (14) +
	// gap (4) is 43, so MinHeight lifts the row to exactly 44.
	ui.Column(c).Padding(0, Space8).Children(func() {
		e := ui.Column(c).Padding(0, Space12).Gap(Space4).MinHeight(RowHeight).Radius(RadiusControl).Background(bg).
			Transition(colourTransition(c)).
			Focusable().Role(ui.RoleButton).Label(row.Title + " · " + a.sourceName(s.Source) + " · " + string(s.Source) + " / " + s.ID)
		e.Children(func() {
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				title := ui.Text(c, row.Title).FontSize(FontBodySm).FixedLineHeight(17).TextColor(a.pal.Text).Grow(1).MaxLines(1)
				if sel || row.Unread > 0 {
					title.Bold()
				}
				ui.Text(c, view.Ago(s.Updated, time.Now())).FontSize(11).TextColor(a.pal.Text3)
			})
			if len(a.client.Conns()) > 1 {
				source := a.sourceOf(s.Source)
				ui.Text(c, string(s.Source)+" · "+view.SourceLabel(source)).
					FontSize(11).TextColor(a.pal.Text3).MaxLines(1)
			}
			var meta []string
			if s.Cwd != "" {
				meta = append(meta, path.Base(strings.ReplaceAll(s.Cwd, "\\", "/")))
			}
			if s.Agent != "" {
				meta = append(meta, s.Agent)
			}
			if !s.Writable {
				meta = append(meta, S("settings.readonly"))
			}
			caption := strings.Join(meta, " · ")
			if row.Draft {
				caption = S("sidebar.draft") + " · " + strings.Join(strings.Fields(a.local.Get(s.Key()).Draft), " ")
			}
			if row.Pinned {
				caption = S("sidebar.pinned") + " · " + caption
			}
			if names := groupNames(a.localGroups().All(), s.Key()); names != "" {
				ui.Text(c, names).FontSize(11).TextColor(a.pal.Text2).MaxLines(1)
			}
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, caption).FontSize(11).FixedLineHeight(14).TextColor(a.pal.Text3).Grow(1).MaxLines(1)
				// One fixed strip for the marks, so the dot sits at the same
				// place on every row and the unread count is always rightmost.
				// Each cell keeps its width whether or not it has anything in
				// it: a row without a badge must not shift its neighbours.
				ui.Row(c).Gap(0).AlignItems(ui.Center).Children(func() {
					cell := func(width float32, fn func()) {
						ui.Box(c).Width(width).Height(14).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Center().Children(fn)
						})
					}
					cell(markDotCell, func() {
						if conn, ok := a.client.Conn(s.Source); ok && conn.State != client.StateConnected {
							label := S("conn.offline")
							if conn.State == client.StateConnecting {
								label = S("conn.connecting")
							}
							ui.Text(c, label).FontSize(11).TextColor(a.pal.Text3)
						} else if row.Pending > 0 || row.Status == core.StatusWorking || row.Status == core.StatusBlocked {
							a.statusDot(c, row)
						}
					})
					cell(markFailedCell, func() {
						if row.Failed {
							ui.Text(c, S("sidebar.failed")).FontSize(11).TextColor(a.pal.Blocked)
						}
					})
					cell(markQueuedCell, func() {
						if row.Queued > 0 {
							ui.Row(c).Gap(Space4).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, icon("queue")).Size(10, 10).TextColor(a.pal.Working)
								ui.Text(c, fmt.Sprint(row.Queued)).FontSize(11).TextColor(a.pal.Working)
							})
						}
					})
					cell(markUnreadCell, func() {
						if row.Unread > 0 {
							ui.Text(c, fmt.Sprint(row.Unread)).FontSize(11).Bold().
								TextColor(a.pal.Bg).Background(a.pal.Text).Padding(Space4, Space4).Radius(RadiusPill)
						}
					})
				})
			})
		})
		e.OnClick(func() { a.open(s.Key()) }).ContextMenu(func(m *ui.Menu) { a.sessionMenu(m, s) })
	})
}

// sessionMenu is what a right-click on a row offers: the actions that belong to
// a session rather than to the window.
func (a *App) sessionMenu(m *ui.Menu, s core.Session) {
	if m.Item(S("localTitle.title")).Chosen() {
		a.openLocalTitle(s.Key())
	}
	if m.Item(S("groups.assign")).Chosen() {
		a.openGroupManager(s.Key())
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
	if m.Item(S("readingFocus.title")).Chosen() {
		a.toggleReadingFocus()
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
	if terminalAvailable() {
		if m.Item(S("terminal.original")).Chosen() {
			a.open(s.Key())
			if !a.hasSel || a.selected != s.Key() {
				return
			}
			a.openTerminal()
		}
		if m.Item(S("menu.terminalHere")).Chosen() {
			a.open(s.Key())
			if !a.hasSel || a.selected != s.Key() {
				return
			}
			a.openTerminalIn(s.Cwd)
		}
	}
	if m.Item(S("menu.refreshSource")).Chosen() {
		a.refreshSource(s.Source)
	}
}

// statusDot is the six-point circle that says what a session is doing.
func (a *App) statusDot(c *ui.Context, row view.Row) {
	if row.Pending > 0 {
		// One red count is enough: the number is the whole message, and a
		// sentence beside a dot made the row jump as it changed.
		ui.Text(c, fmt.Sprint(row.Pending)).FontSize(11).Bold().
			TextColor(a.pal.Bg).Background(a.pal.Blocked).
			Padding(Space4, Space8).Radius(RadiusPill)
		return
	}
	col := a.pal.DotColor(int(row.Dot))
	ui.Box(c).Size(6, 6).Radius(3).Background(col)
}

// connTrouble prioritizes failed sources over sources still connecting.
func (a *App) connTrouble() (conn *client.Conn, connecting bool) {
	var bad *client.Conn
	for _, conn := range a.client.Conns() {
		switch conn.State {
		case client.StateConnected:
			continue
		case client.StateConnecting:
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

// sidebarFooter holds the settings entry and the connection state.
func (a *App) sidebarFooter(c *ui.Context) {
	ui.Column(c).Padding(Space8, Space12, Space12, Space12).Gap(Space4).Children(func() {
		// Whatever needs a person stays in the footer, outside the scrolling
		// list: it must not be pushed below the fold by a long session list.
		if n := len(a.client.Asks()); n > 0 {
			if a.button(c, fmt.Sprintf(S("requests.count"), n)).Label(S("requests.title")).FontSize(11).Grow(1).Clicked() {
				a.openRequests()
			}
		} else if n := len(a.needsSessions()); n > 0 {
			if a.button(c, fmt.Sprintf(S("sidebar.nextNeeds"), n)).Label(S("sidebar.nextNeedsLabel")).FontSize(11).Grow(1).Clicked() {
				a.nextNeeds()
			}
		}
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Padding(Space8, 0, 0, 0).Children(func() {
			// The footer's three actions are drawings only — criterion 5 puts
			// settings among the iconised controls, and at 240 points a word
			// beside the gear pushed the row past the sidebar's edge (it
			// clipped "Queues" to "Q"). Their names live in Label and in the
			// Tooltip, so nothing is lost to a pointer or to a screen reader.
			e := ui.Row(c).Grow(1).Padding(Space8, Space8).Radius(RadiusControl).Gap(Space8).AlignItems(ui.Center).
				MinHeight(a.tapMin()).Focusable().Role(ui.RoleButton).Label(S("header.settings")).Transition(colourTransition(c))
			if e.Hovered() {
				e.Background(a.pal.Hover)
			}
			e.Children(func() {
				ui.Icon(c, icon("gear")).Size(15, 15).TextColor(a.pal.Text2)
			})
			if e.Clicked() {
				a.openSettings()
			}
			// Icon-only, with the name as both the accessible label and a
			// tooltip. With words these three did not fit a 240-point sidebar:
			// "All local bookmarks" alone is 146 points, and the row ran 49
			// past the sidebar's edge, clipping "Queues" to "Q".
			if b := iconSquare(c, "star-outline", S("bookmarks.all"), a.tapSize(30)); b.Tooltip(S("bookmarks.all")).Clicked() {
				a.openBookmarkLibrary()
			}
			if b := iconSquare(c, "queue", S("queues.short"), a.tapSize(30)); b.Tooltip(S("queues.short")).Clicked() {
				a.openQueues()
			}
		})
		a.connectionLine(c)
		a.demoNotice(c)
	})
}

// demoNotice says, once, that what is on screen is sample data.
func (a *App) demoNotice(c *ui.Context) {
	if !a.isDemo() || len(a.client.Sessions()) == 0 {
		// "A preview with sample sessions" when there are none would be a
		// promise the window does not keep.
		return
	}
	ui.Column(c).Padding(Space8, Space12).Gap(Space4).Radius(RadiusControl).
		Background(a.pal.Elevated).Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, S("conn.demo")).FontSize(11).Bold().TextColor(a.pal.Working)
		})
		ui.Text(c, S("conn.demoHint")).FontSize(11).TextColor(a.pal.Text3).
			LineHeight(1.45)
		if b := wordedIconButton(c, "plus", S("state.addSource"), 11); b.MinHeight(a.tapMin()).Clicked() {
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
	conns := a.client.Conns()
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

// header is the session's title bar: title, source, status, actions.
//
// It floats over the transcript rather than sitting above it. The prose scrolls
// under it and fades into it through the glass — that is the whole reason a
// material is worth its cost, and it is what makes the window read as one big
// surface with a few things laid on it instead of a grid of bands. It is
// positioned rather than laid out, so it is built after the content it covers.
func (a *App) header(c *ui.Context, bar ui.TitleBar) {
	s, ok := a.session()
	// The band is the title bar's own height plus the margins that lift it off
	// the window's edges. The transcript scrolls the whole height and gets
	// matching padding at its top, so its first line starts below the bar
	// without the bar taking room in the layout.
	top := a.headerTop(bar)
	ui.Row(c).Absolute().Left(Space8).Right(Space8).Top(top).Height(ToolbarHeight).
		Padding(0, Space12).Gap(Space12).AlignItems(ui.Center).
		Radius(RadiusPanel).DragWindow().ZIndex(2).
		// Tinted toward the window's own grey: the material's rim, bezel and
		// light still read, but the body of the bar is toned enough that the
		// prose sliding under it does not come back as a smudge behind the
		// title. An untinted bar is frostier than a toolbar wants — at 15-point
		// text the blur cannot swallow a line, and the ghost of the previous
		// paragraph sitting behind the session's name is worse than no material
		// at all.
		Material(glass.Glass{Tint: a.pal.Panel.Alpha(0.82)}).Children(func() {
		if !wide(c) {
			if b := bareIconSquare(c, "chevron-left", S("header.back"), a.actionSize()); b.Clicked() {
				a.showSessionList()
			}
		}
		// Prev/next conversation are desktop conveniences: a phone has the tab
		// bar, and three thumb-sized buttons beside a title did not fit at 390
		// — the fourth one (More, which holds bookmarks, groups and the
		// terminal) ran 39 points past the window edge and was unreachable.
		if a.hasSel && !a.phone() {
			a.conversationNavigation(c)
		}
		if ok {
			// The title column takes whatever room is left and the action
			// cluster keeps its own width, so a long title shortens with an
			// ellipsis instead of pushing the buttons off the edge. Before
			// this the title had a fixed 460-point cap and no claim on the
			// row, so at 640 it and the buttons fought for the same space.
			// Title on its own line, status and path under it. Beside the
			// title the status pill had to fight it for room and lost its
			// own label to an ellipsis ("need…"); on the second line it
			// always has the space it needs, and the title can shorten
			// freely.
			ui.Column(c).Gap(Space4).Grow(1).Children(func() {
				ui.Text(c, a.sessionTitle(s)).FontSize(15).Bold().TextColor(a.pal.Text).
					MaxLines(1)
				meta := s.Cwd
				if meta == "" {
					meta = view.SourceLabel(a.sourceOf(s.Source))
				}
				// History can revisit identical session titles from different
				// sources. Keep that identity visible even without the sidebar.
				meta = string(s.Source) + " · " + meta
				if a.local.Get(s.Key()).Title != "" {
					meta += " · " + S("localTitle.marker")
				}
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					a.headerStatus(c, s)
					ui.Text(c, meta).FontSize(11).TextColor(a.pal.Text3).MaxLines(1)
				})
			})
		} else {
			// Nothing in the header: the pane already explains the state,
			// and saying "Choose a session" twice in one window reads as a
			// stutter.
			ui.Spacer(c)
		}
		if ok {
			caps := a.capsOf(a.selected)
			if !caps.Has(core.CapSend) {
				ui.Row(c).Padding(Space4, Space8).Radius(RadiusPill).Background(a.pal.Elevated).
					Children(func() {
					ui.Text(c, S("settings.readonly")).FontSize(11).TextColor(a.pal.Text3)
				})
			}
			// Three frequent actions stay on the surface; everything else
			// lives behind one menu, so the header stops reading as a row of
			// glyphs. Every action keeps its own name and its own condition.
			//
			// The cluster is one pane of glass, not four panes in a row:
			// glass.Group merges the panes that nearly touch into a single
			// surface with one bezel around it, as AppKit's
			// NSGlassEffectContainerView does. Four separate squares each
			// carrying its own background is what made the header look like a
			// toolbar of buttons pasted onto a bar; one merged pane reads as a
			// single control that happens to have four stops.
			cluster := glass.NewGroup(c)
			cluster.Radius = RadiusPill
			cluster.Gap(headerActionGap).AlignItems(ui.Center).Padding(Space4).Children(func() {
				searchBtn := cluster.Pane(bareIconSquare(c, "search", S("header.search"), a.actionSize()))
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
				if !a.phone() {
					if b := cluster.Pane(bareIconSquare(c, "refresh", S("header.refresh"), a.actionSize())); b.Clicked() {
						a.refreshSource(a.selected.Source)
					}
					if caps.Has(core.CapNew) {
						if b := cluster.Pane(bareIconSquare(c, "plus", S("header.new"), a.actionSize())); b.Disabled(!a.connected(a.selected)).Clicked() {
							a.openNewChat()
						}
					}
				}
				// The menu button is the same shape as its neighbours: an
				// iconButton carries the drawing, and PopoverMenuButton hangs
				// the menu off it. Before this it was a "⋯" character, which
				// the surrounding 1.5-point drawings made look like a typo.
				more := cluster.Pane(bareIconSquare(c, "more", S("header.more"), a.actionSize()))
				more.PopoverMenuButton(func(m *ui.Menu) {
					// On a phone the two actions the header had no room for
					// live here, first: they are still one tap away.
					if a.phone() {
						if m.Item(S("header.search")).Chosen() {
							a.openPalette()
						}
						if m.Item(S("header.refresh")).Chosen() {
							a.refreshSource(a.selected.Source)
						}
						if caps.Has(core.CapNew) && m.Item(S("header.new")).Disabled(!a.connected(a.selected)).Chosen() {
							a.openNewChat()
						}
						m.Separator()
					}
					// The name stays the parent's: the glyph used to change
					// with the terminal's state, the accessible name did not.
					if terminalAvailable() {
						if m.Item(S("action.terminal")).Chosen() {
							a.openTerminal()
						}
					}
					if m.Item(S("bookmarks.title")).Chosen() {
						a.openBookmarks()
					}
					if m.Item(S("groups.manageLabel")).Chosen() {
						a.openGroupManager(s.Key())
					}
					// One action, one name: the item is always "Reading
					// focus" to assistive technology, and only the words
					// it draws follow the state.
					reading := m.Item(S("readingFocus.title"))
					reading.Content(func(ic ui.MenuItemContent) {
						text := S("readingFocus.title")
						if a.readingFocus {
							text = S("readingFocus.exit")
						}
						ui.Text(ic.Context, text).TextColor(ic.Text).MaxLines(1)
					})
					if reading.Chosen() {
						a.toggleReadingFocus()
					}
				}, ui.PopoverMenuButtonOptions{Item: func(item ui.Element) {
					// A drawn menu's rows are the theme's: 32 points, a
					// pointer's row. On a phone this menu is the header — the
					// actions that did not fit live in it — so its rows take
					// the thumb floor through MyGo's per-item hook.
					if h := a.tapMin(); h > 0 {
						item.MinHeight(h)
					}
				}})
			})
		}
	})
}

// headerTop is the gap between the window's top and the floating header.
//
// On a desktop it clears the traffic lights; on a phone the title bar is the
// system's own and the bar sits just under it. It is the same number the
// transcript pads its top by, so the first line of prose starts below the glass
// rather than under it.
func (a *App) headerTop(bar ui.TitleBar) float32 {
	if bar.Bottom > 0 {
		return bar.Bottom + Space8
	}
	return Space8
}

// headerReserve is how much room the floating header takes out of the top of a
// scrolling pane: the bar, the two margins, and a little air under it.
func (a *App) headerReserve(bar ui.TitleBar) float32 {
	return a.headerTop(bar) + ToolbarHeight + Space12
}

// headerEdge is how tall the fade under the floating header is.
//
// It is taller than the reserve on purpose. A fade that stopped exactly at the
// bar's bottom edge left the first line of a scrolled row sliced in half right
// underneath it — the one thing a scroll edge exists to prevent — because the
// rows keep scrolling to the very top of the pane, not to the reserve. The
// extra Space16 is where the last of the content goes to nothing.
func (a *App) headerEdge(bar ui.TitleBar) float32 {
	return a.headerReserve(bar) + Space16
}

// The mark strip's fixed cells, in the one order the row uses: state, failed,
// queued, unread. Fixed widths keep the dot centred and the unread count at the
// right edge whether or not the other marks are present.
const (
	markDotCell    = 22
	markFailedCell = 16
	markQueuedCell = 22
	markUnreadCell = 24
)

// headerActionGap keeps the header's buttons visibly apart, including in a
// narrow window, without the cluster growing past its own row.
const headerActionGap = Space4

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
func (a *App) headerStatus(c *ui.Context, s core.Session) {
	label, col := "", a.pal.Text3
	if conn, ok := a.client.Conn(s.Source); !ok || conn.State != client.StateConnected {
		label, col = S("conn.offline"), a.pal.Blocked
		if ok && conn.State == client.StateConnecting {
			label, col = S("conn.connecting"), a.pal.Text3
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
	ui.Row(c).Gap(Space8).AlignItems(ui.Center).Padding(Space4, Space8).Radius(RadiusPill).
		Background(col.Alpha(0.10)).Children(func() {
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
	return core.Source{ID: id, Name: string(id)}
}

// transcriptView is the scrolling list of events.
func (a *App) transcriptView(c *ui.Context) {
	evs := a.transcript
	hasPreview := a.preview != nil && a.hasSel
	count := len(evs)
	if hasPreview {
		count++
	}
	a.list.Key = func(i int) any {
		if i < len(evs) {
			return evs[i].ID
		}
		return struct{}{} // the temporary row cannot collide with a history ID
	}
	a.list.FollowEnd = a.following
	a.list.FollowAnimation = &ui.Smooth
	a.md.WrapCode = !wide(c)

	ui.Column(c).Grow(1).FillHeight().Children(func() {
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
			a.searchBar(c)
		}
		if a.bookmarkID != "" {
			ui.Row(c).Padding(Space8, Space24).Gap(Space8).Children(func() {
				label := fmt.Sprintf(S("bookmarks.located"), a.bookmarkID)
				if bookmarkIndex(a.transcript, a.bookmarkID) < 0 {
					label = S("bookmarks.missing")
				}
				ui.Text(c, label).FontSize(11).TextColor(a.pal.Text2).Grow(1)
				if b := iconSquare(c, "close", S("bookmarks.dismiss"), a.tapSize(28)); b.Clicked() {
					a.bookmarkID = ""
				}
			})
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
		// The find bar and error banners come and go above this list. Give
		// the widget (not only its rows) a stable identity before construction.
		transcript := ui.List(c.Key("transcript"), &a.list, count, func(i int) {
			// One centred column of reading width: a 1400-point window with the
			// prose pinned to the left edge is what made the transcript read as
			// a demo.
			ui.Row(c).Justify(ui.Center).Children(func() {
				if i < len(evs) {
					ui.Column(c).Children(func() {
						if a.searching && a.findID != "" && evs[i].ID == a.findID {
							label := S("search.current")
							if a.findIndex < 0 {
								label = S("search.resultMarker")
							}
							ui.Text(c, label).FontSize(11).TextColor(a.pal.Working).Padding(Space4, 0)
						}
						if a.bookmarkID != "" && evs[i].ID == a.bookmarkID {
							ui.Text(c, S("bookmarks.marker")).FontSize(11).TextColor(a.pal.Working).Padding(Space4, 0)
						}
						a.eventRow(c, evs[i], prevEvent(evs, i))
					})
				} else {
					a.livePreviewView(c)
				}
			})
		}).Grow(1).Padding(Space24+a.headerReserve(c.TitleBar()), transcriptPad).Gap(0).Justify(ui.Start)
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
		// Following the end is a mode, and the person can leave it by scrolling
		// up. Saying so, with a way back, is what keeps a new reply from being
		// missed without taking the reading position away.
		//
		// Its own row under the list, not a floating chip over it: anything
		// drawn on top of a scroll viewport covers whatever happens to be at
		// the bottom edge, which in this transcript is usually the middle of a
		// code block. A row costs 30 points of viewport and hides nothing.
		// The scroll edge: what slides under the floating header fades into the
		// window's own background instead of being sliced off at a hard line.
		// It passes the pointer through, so it is decoration and nothing else —
		// the header above it is what takes the presses.
		edge := a.headerReserve(c.TitleBar())
		_ = edge
		if !a.list.AtEnd() {
			ui.Row(c).Justify(ui.Center).Padding(0, 0, Space8, 0).Children(func() {
				e := a.pal.Elevation(ui.Row(c).Padding(Space8, Space16).Radius(RadiusPill).
					Background(a.pal.Elevated).Children(func() {
						ui.Text(c, S("chat.latest")).FontSize(12).TextColor(a.pal.Text2)
					}))
				if e.Clicked() {
					a.following = true
					a.list.FollowEnd = true
					a.list.ScrollToEnd()
					a.refresh()
				}
			})
		}
		a.toastLayer(c)
	})
}

// livePreviewView is deliberately separate from the official conversation:
// it is only the latest live excerpt, never another historical message.
func (a *App) livePreviewView(c *ui.Context) {
	e := a.preview
	if e == nil {
		return
	}
	ui.Column(c).Width(a.proseWidth(c)).Padding(Space24, 0, 0, 0).Gap(Space8).Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, S("preview.title")).FontSize(11).Bold().TextColor(a.pal.Text2).Grow(1)
			if b := iconSquare(c, "close", S("action.dismiss"), a.tapSize(28)); b.Clicked() {
				a.clearPreview()
			}
		})
		ui.Text(c, S("preview.hint")).FontSize(11).TextColor(a.pal.Text3).LineHeight(1.4)
		text := ui.Text(c, e.Text).FontSize(13).TextColor(a.pal.Text2).LineHeight(1.5).MaxLines(8).Selectable()
		if e.Kind == core.EventTool {
			text.Font("monospace")
		}
		if e.Streaming {
			a.writingCue(c)
		} else {
			ui.Text(c, S("preview.syncing")).FontSize(11).TextColor(a.pal.Text3)
		}
	})
}

// readingWidth is how wide the transcript's prose column is. Codex's is about
// this: wide enough for a code block, narrow enough to read without turning the
// head.
const readingWidth = 720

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
		w -= a.sidebarWidth + 1
		if a.termOpen && a.term != nil {
			w = (w - 1) * 2 / 3
		}
	}
	return max(0, min(readingWidth, w-2*transcriptPad))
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
	if e.At.IsZero() || prev.At.IsZero() {
		return true
	}
	return e.At.Sub(prev.At) < 10*time.Minute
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
func (a *App) eventRow(c *ui.Context, e core.Event, prev core.Event) {
	w := a.proseWidth(c)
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
		ui.Column(c).Width(w).Padding(gap, 0, 0, 0).Gap(Space4).Children(func() {
			ui.Row(c).Justify(ui.End).Children(func() {
				// RadiusCard, not RadiusPanel: a message bubble is one to
				// three lines tall, and the panel radius at 20 turns a
				// one-line message into a pill. The card radius keeps the
				// corner soft without swallowing the shape.
				ui.Column(c).MaxWidth(min(560, w*0.88)).Padding(Space12, Space16).Radius(RadiusCard).
					Background(a.pal.Bubble).Children(func() {
					ui.Text(c, e.Text).FontSize(FontInput).TextColor(a.pal.Text).
						LineHeight(1.5).Selectable()
				})
			})
			if !grouped || bookmarkable(a.sourceOf(a.selected.Source).Kind, e) {
				ui.Row(c).Justify(ui.End).Gap(Space8).AlignItems(ui.Center).Children(func() {
					if !grouped {
						a.eventTime(c, e)
					}
					a.bookmarkAction(c, e)
				})
			}
		})
		return
	}
	ui.Column(c).Width(w).Padding(gap, 0, 0, 0).Gap(Space8).Children(func() {
		// The clock opens a run, so it is drawn before what it times.
		if !grouped || bookmarkable(a.sourceOf(a.selected.Source).Kind, e) {
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				if !grouped {
					a.eventTime(c, e)
				}
				ui.Spacer(c)
				a.bookmarkAction(c, e)
			})
		}
		switch e.Kind {
		case core.EventTool, core.EventThinking:
			a.foldedRow(c, e)
		case core.EventError:
			ui.Column(c).Padding(Space12, Space12).Radius(RadiusControl).Gap(Space4).
				Background(a.pal.Elevated).Children(func() {
				ui.Text(c, S("event.error")).FontSize(11).Bold().TextColor(a.pal.Blocked)
				ui.Text(c, e.Text).FontSize(13).TextColor(a.pal.Text).Selectable()
			})
		case core.EventNotice:
			ui.Text(c, e.Text).FontSize(12).TextColor(a.pal.Text3)
		default:
			if e.Kind == core.EventMessage && e.Role == core.RoleAssistant {
				if e.Streaming {
					markdown.Stream(c, e.Text, &a.md)
					a.writingCue(c)
				} else {
					markdown.View(c, e.Text, &a.md)
				}
				a.eventTokens(c, e)
				return
			}
			ui.Text(c, e.Text).FontSize(13).TextColor(a.pal.Text2).Selectable()
		}
		a.eventTokens(c, e)
	})
}

// eventTime is the small grey clock that opens a run of events.
func (a *App) eventTime(c *ui.Context, e core.Event) {
	if t := view.Clock(e.At); t != "" {
		ui.Text(c, t).FontSize(11).TextColor(a.pal.Text3)
	}
}

// eventTokens is the turn's accounting, when the runtime reported it.
func (a *App) eventTokens(c *ui.Context, e core.Event) {
	if e.Tokens == nil {
		return
	}
	in, out := e.Tokens.In, e.Tokens.Out
	if in == 0 && out == 0 {
		return
	}
	ui.Text(c, fmt.Sprintf("%d in · %d out", in, out)).FontSize(11).TextColor(a.pal.Text3)
}

// foldedRow is a tool call or a reasoning block: one monospace line, opened by
// a click into its body.
func (a *App) foldedRow(c *ui.Context, e core.Event) {
	open := a.folded[e.ID]
	label := view.EventHeading(e)
	if e.Kind == core.EventThinking {
		label = S("event.thinking")
	}
	starred := bookmarkable(a.sourceOf(a.selected.Source).Kind, e) && bookmarkIndex(a.transcript, e.ID) >= 0
	// The line and its star are siblings, not nested: a star inside the
	// disclosure row would both disappear from the accessibility tree (the row
	// carries the button role) and toggle the row while being clicked.
	ui.Row(c).Gap(Space4).AlignItems(ui.Center).Children(func() {
		row := ui.Row(c).Padding(Space8, Space12).Radius(RadiusControl).Gap(Space8).AlignItems(ui.Center).Grow(1).
			MinHeight(a.tapMin()).
			Focusable().Role(ui.RoleButton).Label(label).Transition(colourTransition(c))
		if row.Hovered() {
			row.Background(a.pal.Hover)
		}
		row.Children(func() {
			// The arrow is the affordance, so it is the one thing that answers the
			// pointer; a row of grey glyphs with no change under the cursor reads as
			// inert text.
			name := "chevron-right"
			if open {
				name = "chevron-down"
			}
			ui.Icon(c, icon(name)).Size(9, 9).TextColor(a.pal.Text3)
			ui.Text(c, label).Font("monospace").FontSize(12).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
		})
		if row.Clicked() {
			a.folded[e.ID] = !open
			a.list.HoldPlace()
			a.refresh()
		}
		// A tool row is a stored row with its own number, so it carries the same
		// star a message does — beside the one line, never on a header of its own
		// that would break the folded shape.
		if starred {
			a.bookmarkButton(c, a.selected, e.ID, 22, 18)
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
				ui.Column(c).Radius(RadiusControl).Background(a.pal.Code).Children(func() {
					ui.Row(c).Padding(Space4, Space12).Gap(Space8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf(S("event.lines"), strings.Count(e.Text, "\n")+1)).FontSize(11).TextColor(a.pal.Text3)
						ui.Spacer(c)
						if e.Truncated && a.capsOf(a.selected).Has(core.CapExpand) {
							if a.button(c, S("event.expand")).FontSize(11).Disabled(!a.connected(a.selected)).Clicked() {
								a.expand(e)
							}
						}
						if b := iconButton(c, "copy", S("action.copy")); b.MinHeight(a.tapMin()).Clicked() {
							a.copyText(e.Text)
						}
					})
					ui.Scroll(c).MaxHeight(320).Padding(Space8, Space12, Space12, Space12).Children(func() {
						text := ui.Text(c, e.Text).FontSize(12).TextColor(a.pal.Text2).LineHeight(1.5).Selectable()
						if e.Kind == core.EventTool {
							text.Font("monospace")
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
					a.transcript[i].Text = body
					a.transcript[i].Truncated = false
				}
			}
		})
	}()
}

// writingCue is the mark under a reply that is still arriving. Words fading in
// one at a time are the progress; this is only the confirmation that more is
// coming, which matters when a model pauses mid-sentence and the transcript
// would otherwise look finished.
//
// With less motion asked for, it is a still line of text: the information
// survives, the movement does not.
func (a *App) writingCue(c *ui.Context) {
	ui.Row(c).Gap(Space8).AlignItems(ui.Center).Padding(Space4, 0).Children(func() {
		if !c.Preferences().ReduceMotion {
			ui.Spinner(c)
		}
		ui.Text(c, S("event.writing")).FontSize(11).TextColor(a.pal.Text3)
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

// overlayTransition is how a dialog arrives and leaves: it fades in from
// nothing and scales up by two percent, over MotionOverlay.
//
// The scale is the one place in this window where something other than a colour
// moves, and it is confined to surfaces that float. A panel that only fades
// reads as a photograph of a panel being developed; a hair of scale is what
// tells the eye it is a thing being laid down on the window rather than a
// picture fading into it. Nothing in the transcript, the lists or the toolbar
// scales: text that grows is a web page imitating a desktop app.
//
// Colours are in the transition too, so a dialog whose surface changes while it
// is up — a scope flipping, a row turning selected — eases rather than snaps.
// The panel's own fill is a material, so there is no background colour to
// flash; what eases is what is drawn on it.
func overlayTransition(c *ui.Context) ui.ElementTransition {
	return ui.ElementTransition{
		Duration: motion(c, MotionOverlay),
		Colors:   true,
		Enter:    &ui.Motion{Scale: 1 - OverlayScale},
		// It leaves the way it came, a little faster: a dialog on its way out
		// has already been answered, and the window behind it is what the
		// person is going back to.
		ExitDuration: motion(c, MotionOverlay*3/4),
		Exit:         &ui.Motion{Scale: 1 - OverlayScale},
	}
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
func (a *App) toastLayer(c *ui.Context) {
	ts := a.liveToasts()
	if len(ts) == 0 {
		return
	}
	// Absolutely positioned, not a row in the flow. As a Fill() column it took
	// part in the layout, so while a toast was on screen the whole window was
	// laid out shorter than its own height and the rest stayed black: the
	// interface visibly jumped whenever a message appeared.
	ui.Column(c).Absolute().Left(0).Right(0).Bottom(6).
		AlignItems(ui.Center).Gap(Space8).Children(func() {
		for _, t := range ts {
			col := a.pal.Text2
			if t.err {
				col = a.pal.Blocked
			}
			a.pal.Elevation(ui.Row(c).Padding(Space8, Space16).Radius(RadiusCard).Background(a.pal.Selected).
				Children(func() {
					ui.Text(c, t.text).FontSize(12).TextColor(col).MaxWidth(520)
				}))
		}
	})
}
