package app

import (
	"cmp"
	"context"
	"fmt"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
	"math"
	"runtime"
	"slices"
	"strings"
	"time"
)

// settingsKey is which settings page is shown.
type settingsKey struct {
	section settingsSection
	page    settingsPage
	sources bool
}

// navKey is what a rebuild of the whole page depends on: which screen, which
// session is read, whether a terminal shows, and the window's room.
type navKey struct {
	Screen Screen
	Sel    core.SessionKey
	HasSel bool
	Width  int
	Height int
}

func (a *App) View() {
	c := ui.Current()
	// The reading width follows the window and the settings as they move:
	// it is a memo over them, read wherever the width is bound. The window
	// it reads has to be the one the view is in.
	// The find bar's close hands the keyboard back on the frame after it
	// goes, and remembers that it was on screen: it is window state, so it
	// is tracked here rather than where the transcript happens to be.
	ui.Watch(func() bool { return a.searching.Get() }, func(v, prev bool) {
		if v {
			a.findWasOpen = true
			return
		}
		if prev && a.findWasOpen {
			if a.hasSel.Peek() && a.capsOf(a.selected.Peek()).Has(core.CapSend) {
				a.composerFocus.Set(true)
			} else {
				a.bodyFocus.Set(a.hasSel.Peek())
			}
			// The bar has closed: the flag stays until the frame that runs
			// next, so the next frame's state agrees with what it saw.
			a.update(func() { a.findWasOpen = false })
		}
	})
	a.drainPending()
	defer a.syncAskDrafts()
	defer a.expireRequestReveal(a.requestReveal)
	c.SetTheme(a.theme)
	a.shortcuts()
	c.Root().Style(style.Background(a.pal.conversationCanvas()))
	// The view builds once. The screen switch decides once which page is built;
	// each page's chrome follows rev, and the transcript and sidebar lists
	// follow their item signals without being remade.
	// The key reads the window's size through a reader taken while the view is
	// being made: a rerun of the key can happen between frames, where
	// ui.Current has no window.
	size := c.Size()
	ui.DynamicOn(func() navKey {
		// The key is re-evaluated on every revision: a plain switch such as
		// termOpen decides the layout, and remakes the page only when the key
		// itself changes.
		a.rev.Get()
		sz := size.Get()
		return navKey{
			Screen: a.screen.Get(),
			Sel:    a.selected.Get(),
			HasSel: a.hasSel.Get(),
			Width:  int(sz.Width),
			Height: int(sz.Height),
		}
	}, func(k navKey) {
		if a.screen.Peek() == ScreenSettings {
			// The settings page remakes only when the page or section changes:
			// its controls hold their own state, and remaking on every saved
			// setting lost the press that made it.
			ui.DynamicOn(func() settingsKey {
				a.rev.Get()
				// The page is not part of the key: what it shows is chosen by
				// bindings inside the page, so switching a page does not remake
				// the settings view and lose the source form's editing state.
				return settingsKey{section: a.settingsSection, sources: a.settingsSources}
			}, func(settingsKey) {
				a.settingsView()
			})
			a.overlays()
			return
		}
		if wide() {
			a.splitView()
		} else {
			a.narrowView()
		}
		a.overlays()
	})
}

// overlays draws every dialog over the page. They open and close by state
// that handlers set, so the layer is remade as the revision moves, and a
// dialog that opens late still appears.
func (a *App) overlays() {
	a.paletteView()
	a.newChatView()
	a.queueDetailView()
	a.localTitleView()
	a.requestsView()
	a.localRecoveryView()
	// These two open by state handlers set, and their content follows the
	// store: their layer is remade as the revision moves.
	ui.Dynamic(func() {
		a.rev.Get()
		a.draftsView()
		a.queuesView()
	})
	a.shortcutHelpView()
}

func (a *App) overlaySurface(panel ui.Element) ui.Element {
	c := ui.Current()
	if w, _ := windowSize(c); w > 0 {
		panel = a.sheetPanel(panel, w)
	}
	if !ui.Untrack(c.Preferences).ReduceMotion {
		panel = enterPose(panel, style.Transform{Scale: 1 - OverlayScale}, ui.Animation{Duration: MotionOverlay})
	}
	return a.floatingSurface(panel, a.pal.glassSurface(.78, .74))
}
func (a *App) dialogInput(value *ui.Signal[string]) *ui.TextInputElement {
	in := a.textInput(value)
	in.Element = in.Element.Style(style.Height(TouchTarget), style.FontSize(FontInput), style.Padding(0, Space12), style.Radius(RadiusCard), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.Background(a.pal.fieldFill()))
	if a.phone() {
		in.Element = in.Element.Style(style.MinHeight(TouchTarget))
	}
	return in
}
func (a *App) panelSearch(row ui.Element, value *ui.Signal[string], label, placeholder string) *ui.TextInputElement {
	var field *ui.TextInputElement
	row.Style(style.MinWidth(0), style.Gap(Space8), style.Padding(0, Space12), style.Align(style.Center), style.Radius(RadiusCard), style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()), style.FocusVisible(style.BorderColor(a.pal.AccentText))).Material(a.pal.controlGlass())
	row.Children(func() {
		ui.Icon(icon("search")).Style(style.Width(15), style.Height(15), style.TextColor(a.pal.Text2), style.NoShrink(true))
		field = a.textInput(value)
		field.Placeholder(placeholder).Label(label)
		field.Element = field.Element.Style(style.Height(TouchTarget), style.FontSize(FontInput), style.Padding(0), style.Grow(1), style.MinWidth(0), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Background(style.Transparent))
	})
	return field
}
func (a *App) overlayBack() ui.Element {
	c := ui.Current()
	back := ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).Modal()
	scrim, blur := style.RGBA(0, 0, 0, .32), OverlayBlur
	if a.pal.isLight() {
		scrim, blur = style.RGBA(255, 255, 255, .22), Space16
	}
	if !ui.Untrack(c.Preferences).ReduceTransparency {
		back.Material(glass.Blur{Radius: blur})
	}
	back.Children(func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Background(scrim)).IgnoreInput(true)
	})
	if a.phone() {
		return back.Style(style.Justify(style.End), style.Align(style.Stretch))
	}
	return back.Style(style.Align(style.Center), style.Justify(style.Center))
}
func (a *App) sheetPanel(panel ui.Element, width float32) ui.Element {
	if a.phone() {
		return panel.Style(style.Width(width), style.Radius(RadiusPanel, RadiusPanel, 0, 0))
	}
	return panel.Style(style.Radius(RadiusPanel))
}

const narrowWidth = 880

func wide() bool {
	c := ui.Current()
	w, _ := windowSize(c)
	return w >= narrowWidth
}
func (a *App) splitView() {
	c := ui.Current()
	bar := c.TitleBar().Peek()
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		a.sidebar(bar)
		ui.Column().Style(style.Grow(1), style.Height(style.Fill)).Children(func() {
			a.conversationPane(bar)
		})
	})
}
func (a *App) narrowView() {
	c := ui.Current()
	bar := c.TitleBar().Peek()
	pane := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Grow(1)).Children(func() {
			if !a.hasSel.Peek() && !a.termOpen.Peek() {
				a.sidebar(bar)
				return
			}
			a.conversationPane(bar)
		})
		if a.phone() {
			a.tabBar()
		}
	})
	if a.phone() {
		a.swipeBack(pane)
	}
}
func (a *App) swipeBack(pane ui.Element) {
	if !a.hasSel.Peek() && !a.termOpen.Peek() {
		a.swipe = swipeState{}
		return
	}
	w, _ := windowSize(ui.Current())
	pane.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.X < TouchTarget {
				a.swipe = swipeState{active: true, startX: ev.X, lastX: ev.X}
			}
		case ui.PointerMove:
			if a.swipe.active {
				a.swipe.lastX = ev.X
			}
		case ui.PointerRelease, ui.PointerCancel:
			if a.swipe.active {
				travel := a.swipe.lastX - a.swipe.startX
				a.swipe = swipeState{}
				if travel >= w/4 {
					a.showSessionList()
				}
			}
		}
	})
}

type swipeState struct {
	active bool
	startX float32
	lastX  float32
}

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
func (a *App) button(label string) ui.Element {
	b := ui.Button(label)
	if h := a.tapMin(); h > 0 {
		b = b.Style(style.MinHeight(h))
	}
	b = withGlassMaterial(b, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
	return b.FocusRing(true)
}
func (a *App) glassSegmented(selected *ui.Signal[int], onChange func(int), labels ...string) ui.Element {
	if len(labels) == 0 {
		return ui.Element{}
	}
	index := min(max(selected.Peek(), 0), len(labels)-1)
	parts := ui.SegmentedBase(selected)
	if onChange != nil {
		ui.Watch(func() int {
			return selected.Get()
		}, func(v, _ int) {
			onChange(v)
		})
	}
	track := a.glassSegmentTrack(parts.Group, index, len(labels)).Label("Options")
	track.Children(func() {
		for i, label := range // View is the window's whole interface, rebuilt from the state on every frame.
		// Without a window there is no UI thread, so update() queues its callbacks
		// instead of running them on a worker: this is where they run, before the
		// frame reads any of the state they set.
		// Paint an opaque base for the sidebar and translucent controls.
		// TODO(mygo 1.0): .Background(a.pal.conversationCanvas()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The layout is a function of the room the window has, read from the frame
		// being built rather than from the window object: that is what lets the
		// same view be tested at several sizes without a window at all.
		// overlaySurface styles dialogs independently of the window's native material.
		// panelSearch shares one field surface between the icon and native editor.
		// overlayBack centers desktop dialogs and anchors phone sheets to the bottom.
		// sheetPanel shapes a dialog for the place overlayBack put it.
		//
		// A phone gets the sheet's own geometry: the window's full width, square bottom
		// corners, and only the top two rounded, because its bottom edge is the screen's
		// edge. A desktop keeps the dialog: inset, all four corners round.
		// narrowWidth is where the sidebar stops fitting beside the transcript.
		// wide reports whether the window has room for the sidebar next to the chat.
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		// splitView is the desktop layout: sidebar, transcript, composer.
		// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
		// MyGo lays the root out inside the system safe area, including the keyboard.
		// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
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
		// Already on the list: there is nothing to go back to.
		// A press that began at the edge is this gesture; one anywhere
		// else is the list's, and stays the list's.
		// swipeState is the edge drag in progress, if any.
		// phone reports whether the window is a phone's, which is where a bar of tabs
		// at the bottom belongs: the desktop's narrow layout has no system chrome to
		// match, and a tab bar there would be a second way to do what the sidebar
		// already does.
		//
		// The platform is a field rather than a direct runtime.GOOS read so the phone
		// layout can be tested: a test cannot change the GOOS it was compiled for, and
		// a layout nobody can exercise is a layout nobody has checked. It is empty on a
		// real run, which is what makes it fall through to the real platform.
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
		// glassSegmented keeps MyGo's radio-group keyboard behavior while moving one
		// shared capsule beneath the selected label. That gives every grouped switch
		// the same glass track and a short left/right transition.
		// The choice is a solid capsule, not a second pane of glass.
		//
		// The track is already the material; laying another sheet of it inside read as
		// glass stacked on glass for no reason — the one place in the window where the
		// effect was decoration rather than a statement about what floats over what. A
		// chosen segment is a choice, and a choice is a fill.
		// primaryButton is the one emphasised action on a surface, sized as button is.
		// textInput and textArea are every field in the window, and they carry the
		// same phone floor `button` does. The theme's field is 34 points — a pointer's
		// field — and the gate that walks the accessibility tree found fourteen of them
		// at that height the moment it started looking at RoleTextField, which it had
		// never looked at.
		// textArea is textInput for a multi-line field.
		// label is the small bold caption above a group: a settings section, a source
		// list, the terminal's title. They are all 11 points and all take the
		// reference's open tracking, so the rule lives here instead of being restated
		// — or, as it was, restated at two places out of twelve while DESIGN.md claimed
		// it held for every one of them.
		// tabBar is the phone's navigation: the places a person moves between.
		//
		// Each item is a drawing only. Tabs are on the criterion's list of controls
		// that carry an icon instead of a word, and the drawing is not a guess here:
		// the same three drawings sit in the sidebar of the desktop layout, so the bar
		// teaches nothing new. The word is still the accessible name, so a screen
		// reader and a Tooltip both say which tab it is.
		// TODO(mygo 1.0): .Background(a.pal.Elevated) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The transcript can scroll under the header glass. Terminal has its own body
		// below the same header, while the hidden chat keeps its native editor alive.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .Top(inset) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Top(inset) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Height(listInset) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Gradient(a.pal.conversationCanvas().Alpha(.32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, ui.GradientFill(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The transcript, composer and latest button each own a layer. The jump
		// button gets clearance from the measured dock, including any pending cards.
		// Keep the list's trailing space in sync with the laid-out dock.
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this handler changes a.following, a.turnJump, a.turnGlide, a.transcriptScroll, a.list.FollowEnd, a.composerFocus.Get(), a.bodyFocus.Get(), which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		// Cancel any in-progress turn scroll before restoring follow mode.
		// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		// A single pane behind the sidebar inventory catches light at its perimeter.
		// The surrounding gutter exposes the shared canvas.
		// The draggable header holds the brand and the active inventory mode.
		// TODO(mygo 1.0): .Height(top + ToolbarHeight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Padding(top) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// All window-level actions live above the inventory. The list below is
		// deliberately calm: it contains conversations, not another toolbar.
		// TODO(mygo 1.0): .MinHeight(a.actionSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
		// The list's plus makes a workspace. It used to make a tab, which
		// left a person who wanted somewhere new to work with a second tab
		// in the workspace they were already in — and no way to make a
		// workspace at all.
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
		// TODO(mygo 1.0): sidebarSettings no longer takes a context: give the key to the element it makes with .Key
		// filterNoMatchNotice is the state a filtered list shows: what the list is, and
		// the one action that brings the rest back. It lives here, with the list, so the
		// sidebar file keeps its filter panel untouched.
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// sidebarRows flattens the groups into the rows the list shows.
		// transcriptItem is one row of the transcript list: an event, or the working
		// tail that follows the last event while a turn runs.
		// roomHeader is the group-chat section's heading, and room is one of its
		// rows. They are separate from header/row because a room has no session
		// behind it: no status, no draft, no pin, no unread count.
		// noMatches is the conversations' empty result, drawn as a row when the
		// list is not empty because the room section is above it.
		// notice is the line that explains the current view when the chosen
		// conversation is outside it. It is a row of the list, so it scrolls with
		// the list, but it is not a control: no focus, no click, no action.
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
		// The explanation goes above the groups it explains, and only while it is
		// true: the moment the chosen conversation is back in the list there is
		// nothing left to say.
		//
		// It is also not drawn when the conditions leave nothing at all: that state
		// has its own explanation and its own way out, and a second sentence above
		// an empty list would explain the view twice while offering no way back.
		// The rooms go above both: they are the same inventory's other kind of
		// conversation, and a person scanning the list should meet them first. They
		// are added after filtering on purpose — the panel has no condition a room
		// could satisfy, and the notice above is about a conversation, which a room
		// is not.
		// The empty-result explanation is normally the list's own empty state.
		// With rooms above it the list is never empty, so it has to become a
		// row here — otherwise a filter that hides every conversation leaves
		// the heading saying "0 / 3" and no way to clear it.
		// bucketItems is the list grouped by the three sections a person scans for:
		// what needs them, what is running, what is quiet.
		// historyItems is the read-only archive, grouped by what a person looking for
		// an old conversation would group it by: the tool that wrote the file, or the
		// project it was written in. A saved session has no status to group by — it is
		// not running — so the three status buckets are not offered there at all.
		// historyToolOrder fixes the order tools appear in the archive's grouping: the
		// order the settings screen lists them, not alphabetical, so the same tool does
		// not move because a new one was installed.
		// sidebarItemKey is the row's stable identity across builds.
		// An explanation of the view, not an alert: one sentence, no icon, no
		// dismiss button, no focus. It scrolls away with the rows it sits above.
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The same explanation and the same way out the empty list draws, in a
		// row: the list is not empty because the room section is above it, and
		// a filter that hides every conversation must still say so and offer
		// the way back.
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		// The rows a drag can land among are the sessions this list shows, in the
		// order it shows them: a heading is not a place a pane can be put.
		// sidebarSessionRows is the list's session rows, in display order, which is what a
		// drag moves among.
		// sectionClosed reports whether a section's heading is folded.
		//
		// A heading that carries its own fold key — a workspace, a tool in the archive,
		// a project — folds in collapsedWorkspaces. A heading that carries none is a
		// status bucket, which folds in the navigation's own map.
		// toggleSection folds or unfolds a section's heading, and reports whether it did.
		// sidebarSectionHeader draws one section's heading and folds it on click. The
		// block itself is sectionHeading's, so every kind of section looks the same.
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
		// Top, right, bottom, left: the left is the stagger (Space8, outside a
		// row's Space16), the right is the row's own Space16 so the count ends on
		// the same column as the metadata it sits above.
		// TODO(mygo 1.0): .MinHeight(max(SectionHeaderHeight, a.tapMin())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		// The hover wash is the row's own state, a step of the same palette
		// session rows take: an opaque grey on the sidebar's lens reads as a band
		// drawn over the panel, and it did not match the rows it sits above.
		// A section label: small, so it takes the reference's open
		// tracking (0.02em) rather than the display's tight one.
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		// The chevron keeps its box whether or not it is drawn, so the count
		// does not jump sideways as the pointer arrives.
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Opacity(boolOpacity(showState)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Opacity(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// boolOpacity is a fade that still reserves the space: a control that appears
		// on hover must not move the things around it when it appears.
		// Keep a quiet textual distinction even without color perception.
		// sessionSourceTag marks a conversation that does not run here.
		//
		// Local is the ordinary case, and the ordinary case needs no mark: a pill on
		// every row saying "Local" is a column of identical words that a person stops
		// seeing, and it costs the width the title needs. What is worth a mark is the
		// exception — a conversation on another machine — because that is the one whose
		// latency, permissions and missing files a person has to remember.
		// TODO(mygo 1.0): .Background(a.pal.Accent.Alpha(.10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// sessionRow gives the title a full line and keeps secondary information together.
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		// A herdr row is drawn the way its own config asks for it, and stops
		// there. The rest of this function is this window's idea of a useful
		// row — a source tag, an agent mark, an age — and a person who
		// configured their sidebar's fields did not ask for those. It is
		// their terminal's list, mirrored.
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The agent's mark, in every inventory: a history row, a herdr
		// pane and a live conversation are all "what is this running",
		// and the answer is the same kind of fact. An agent this window
		// knows draws its own; one it does not keeps its name, because a
		// generic mark beside a name reads as "we do not know this one"
		// while a wrong logo reads as a fact.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The row's trailing marks are drawings. Each one is a single
		// fact about the row — it has a draft, it is pinned, it is a
		// terminal, it is read-only — and as words they were four short
		// grey labels competing with the title for the same 320 points.
		// The word is kept as the accessible name and the tooltip.
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The state is always drawn, even when it is idle: a column
		// that is sometimes empty and sometimes not moves the title as
		// a turn starts and ends.
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Working) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The close control appears where the pointer is and where the
		// keyboard focus is. A row is mostly a thing to open, so a
		// permanent close button beside every title would be a row of
		// red targets next to a list of things to read; but a control
		// reachable only by right-clicking is one the keyboard cannot
		// find, which is why this one is a real button rather than a
		// mark that happens to react.
		// A drag moves the pane in the runtime's order, and only in the runtime's
		// own order: see reorderable. The row is the thing that moves, so the
		// draggable goes on it rather than on the list.
		// sessionMenu is what a right-click on a row offers: the actions that belong to
		// a session rather than to the window.
		// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
		// Closing is the one action here that destroys something, so it goes last and
		// alone, past a separator. It is offered only for a live pane: a Hermes
		// conversation and a saved history file are records of something that already
		// happened, and "close" on one of those would be a hide wearing a delete's
		// name.
		// connTrouble prioritizes failed sources over sources still connecting.
		// error or offline: this one wins over a mere "connecting".
		// emptySpec explains why there are no sessions to choose.
		// Nothing is connected at all. "Pick one from the sidebar" would be a
		// dead end: the sidebar has nothing to pick.
		// Connected and healthy, but the source reports nothing: "pick one from
		// the sidebar" would point at an empty list.
		// sidebarEmpty is what the sidebar says when it has no sessions to show.
		// Connected and usable, just nothing in it yet.
		// At 640 the sidebar is the only pane, so it must include the explanation.
		// Wide windows keep the full explanation in the main pane.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// sidebarFooter holds only connection context and the optional demo notice.
		// It never competes with the conversation list for global navigation actions.
		// Only a compact status pocket remains below the inventory. It should read
		// as context for the source, never as another card competing with rows.
		// demoNotice says, once, that what is on screen is sample data.
		// "A preview with sample sessions" when there are none would be a
		// promise the window does not keep.
		// TODO(mygo 1.0): .Background(a.pal.Elevated.Alpha(0.34)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(a.pal.Working) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Working) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// isDemo reports whether the only thing connected is the sample source.
		// connectionLine says, in one short line, whether the sources are reachable.
		// TODO(mygo 1.0): .Background(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// Only the title and actions need glass. Leave the space between them open to
		// the transcript, including pointer and wheel input.
		// TODO(mygo 1.0): .Top(a.headerTop(bar)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Height(surfaceHeight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// Prev/next conversation are desktop conveniences: a phone has the tab
		// bar, and three thumb-sized buttons beside a title did not fit at 390
		// — the fourth one (More, which holds groups and the terminal)
		// ran 39 points past the window edge and was unreachable.
		// Keep the conversation identity in one horizontal rhythm. The title
		// remains mounted while a refresh briefly replaces the session list, so
		// the top-left corner never turns into an unexplained blank patch.
		// The title names the conversation and is the last thing to give up
		// room; the working directory beside it is a detail. With the header
		// crowded — herdr mode adds the Chat/Terminal switch to the usual
		// action buttons — both used to shrink together, and the title lost:
		// at 880 points it rendered 25 wide, one letter and an ellipsis,
		// while the path kept its full width. So the detail goes first, and
		// the title keeps a floor it cannot be squeezed below.
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		// The agent's mark leads the title: it is the first thing that
		// tells a person which window they are in when several are open,
		// and it costs one small drawing where a word costs a column.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		// TODO(mygo 1.0): .Height(surfaceHeight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Size(a.actionSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
		// The details control is a switch between two views, as the
		// reading width is, so it shows the one it switches to.
		//
		// The ordinary state is a transcript whose tool lines are
		// folded one by one, so the offer is to open them all; once
		// they are all open the offer is to fold them again. The two
		// were the wrong way round, which made the tooltip name the
		// state it was already in rather than the one a click reached.
		// TODO(mygo 1.0): bareIconSquare no longer takes a context: give the key to the element it makes with .Key
		// The drawing is the width the transcript has now, and the
		// tooltip says what a click does to it.
		//
		// Both halves were the other way round. The icon showed the
		// view a click would switch to, which reads as "you are in
		// this one" — a control that shows where it leads has to say
		// so, and an icon cannot. The state is what a person is
		// looking at the button to confirm; the action is what they
		// are looking at the tooltip to learn.
		// TODO(mygo 1.0): bareIconSquare no longer takes a context: give the key to the element it makes with .Key
		// Closing a pane is offered here as well as on the row and in
		// its menu: this is where a person is when they decide they are
		// done with it, and going back to the list to close the thing
		// they are looking at is a trip for nothing.
		// The menu button is the same shape as its neighbours: an
		// iconButton carries the drawing, and PopoverMenuButton hangs
		// the menu off it. Before this it was a "⋯" character, which
		// the surrounding 1.5-point drawings made look like a typo.
		// The menu is the header's overflow. A wide window has room
		// for the actions themselves, so there is nothing left for it
		// to carry there: every one of them has a button on the
		// surface, and a menu that repeated one was a menu with one
		// duplicate in it. A phone, with no room at all, carries them
		// all.
		// Keep this last in the header so the switch shares one right edge in both views.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .Size(a.headerSurfaceHeight()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): paneSelector no longer takes a context: give the key to the element it makes with .Key
		// headerTop is the gap between the window's top and the floating header.
		//
		// On a desktop it clears the traffic lights; on a phone the title bar is the
		// system's own and the bar sits just under it. It is the same number the
		// transcript pads its top by, so the first line of prose starts below the glass
		// rather than under it.
		// headerReserve is how much room the floating header takes out of the top of a
		// scrolling pane: the bar, the two margins, and a little air under it.
		// headerActionGap keeps the header's buttons visibly apart, including in a
		// narrow window, without the cluster growing past its own row.
		// titleMinWidth is the least the session title may be squeezed to. Below this
		// an ellipsis names nothing, and a header that does not say which conversation
		// is open has lost its only job.
		// headerActionSize is the one size for every square action in the header: the
		// glyphs differ, but a row of buttons that are different sizes reads as noise.
		// tapMin is the least height an interactive row takes on this window: a thumb
		// needs 44 DIPs, a mouse does not. It is zero on a desktop, so rows there keep
		// their density instead of all growing to a phone's reach.
		// tapSize is a square control's side: v on a desktop, at least TouchTarget on a
		// phone, where a 30-point icon is a coin toss for a thumb.
		// actionSize is the header's square action size for this window.
		//
		// A mouse can hit a 34-point target; a thumb cannot, and a phone's own bars use
		// 44. The size is per window rather than per platform constant so the two
		// layouts cannot drift: every action in a row takes the same value from here.
		// headerStatus is the one word that says what the agent is doing, next to the
		// title. The sidebar's dot is a glance; this is the answer to "why is nothing
		// happening" without leaving the transcript.
		// contentDisclosureOpen applies the toolbar's one-shot display mode while
		// keeping each row's ordinary disclosure state intact. New tool/reasoning
		// rows therefore follow the mode too, which is what makes the control useful
		// during a live response.
		// One line, never wrapped: a status pill that broke "needs you" across two
		// lines grew the header taller than its own height and pushed the path
		// underneath out of sight.
		// TODO(mygo 1.0): .Background(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// sourceOf finds a source's configuration.
		// The sample source behaves like a Hermes one, and saying so is what
		// lets the failure panel name the command that fixes it.
		// transcriptRows is what the transcript draws: the saved events, plus the live
		// tail while a reply is still arriving.
		//
		// The live tail is an ordinary row rather than a separate panel. It used to be
		// a bordered "Live preview" card with its own heading, which meant a reply
		// changed shape halfway through its life — a chat message while it streamed,
		// and a different-looking block until the next history refresh replaced it.
		// Drawing it as the row it will become removes that seam, and removes the
		// second place the same text could appear.
		// The message this window just sent, drawn at once: the runtime reports it
		// back on the next read, and until then the person's own words are the only
		// thing that says the key did something. It is not a preview — it is their
		// line, already sent — so it is appended rather than merged, and the
		// transcript's own copy replaces it when the read returns.
		// A snapshot read taken mid-stream can carry the same reply the preview is
		// writing: it is stored under the runtime's event id, the preview under the
		// id of the delta that started it, so comparing ids misses it and the same
		// paragraph is drawn twice. A last row that is itself a streaming assistant
		// message is that reply, and the preview's text is the more complete one.
		// transcriptView is the scrolling list of events.
		// The find bar closed since the last frame (Escape, or the window's own
		// close): hand the keyboard back to the body instead of leaving it
		// nowhere. Whoever closed it, this is the frame after.
		// A writable session's editor takes the focus; a read-only history
		// has no editor at all, so the transcript itself takes it.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The find bar and error banners come and go above this list. Give
		// the widget (not only its rows) a stable identity before construction.
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		// One centred column of reading width: a 1400-point window with the
		// prose pinned to the left edge is what made the transcript read as
		// a demo.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .Width(prose) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Working) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		// A session with no editor still has a body to come back to. It is
		// focusable only while it holds the keyboard, so it never joins the
		// header's control row.
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
		// syncTranscriptFollowState mirrors the list's user scroll into the app's
		// follow flag. The list owns its internal following state, but the view sets
		// FollowEnd from a.following every frame, so the flag has to be cleared when
		// the person scrolls up or the next layout snaps back to the tail — and it has
		// to be set again when they come back, or the pane never follows again: the
		// conversation would sit still while messages arrived below the fold. Being
		// within FollowSlack of the end counts as being at it.
		// Nothing to scroll: there is no position to keep or to return to.
		// AtEnd is the list's own answer and not a comparison of Y with MaxY: a
		// list gliding towards a new row shows its end while the offset still lags
		// it, and that glide must not be read as the person scrolling away.
		// A jump to a turn starts at the end and travels up, so the frame it
		// begins on is still at the end; following there would cancel it.
		// The list's own following flag is set from the exact end, so
		// FollowEnd alone would leave the remaining slack unscrolled.
		// Cancels a turn scroll that was still gliding towards a row.
		// A room's log is read from its start and cut to the newest page, so its
		// cursor is the newest sequence read and there is no page before it to walk
		// to. Scrolling up must not ask for one.
		// ScrollState is the stable signal: List.Visible can remain stale for a
		// frame while a virtualized row is being measured. MaxY guards the first
		// layout frame so opening a session does not immediately page past the
		// initial snapshot.
		// A room's log is read from its start and cut to the newest page, so its
		// cursor is the newest sequence read and not a way back into the log: a
		// "load earlier" control here would ask the session path for a conversation
		// that is not one. The pane opens at the room's tail — but a tail that was
		// cut is worth saying, because a room that begins mid-sentence otherwise
		// reads as a room that was written that way.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .Width(a.proseWidth()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The herdr transcript loads earlier pages on upward scroll. A fixed
		// button at the top sits behind its floating session title.
		// TODO(mygo 1.0): .Width(a.proseWidth()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// readingWidth is how wide the transcript's prose column is. Codex's is about
		// this: wide enough for a code block, narrow enough to read without turning the
		// head.
		// contentDisclosureMenuLabel names the overflow menu's details item after the
		// view it switches to, as the header button does.
		// readingWidthMenuLabel names the overflow menu's reading-width item after the
		// view it switches to, as the header button does: the control is a choice between
		// two views, and a menu that said "Toggle" made a person click to find out which
		// way it went.
		// readingWidthAction is what a click on the width button does, for its tooltip.
		// transcriptPad is the gutter the prose keeps from the window edge when the
		// window is narrower than the reading column.
		// proseWidth is the reading column's actual width in this frame: the column,
		// unless the window is narrower than that, in which case the window minus its
		// gutters. A fixed 720 overflowed a 640-point window and cut every line off at
		// the right edge, which is what the narrow screenshot showed.
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		// prevEvent is the event before i, or an empty one at the start.
		// sameRun reports whether two events are the same side of the conversation
		// continuing, which is what lets a run of tool lines and paragraphs share one
		// clock instead of printing a timestamp between every line.
		//
		// The side, not the exact kind: a tool call is the assistant working, so
		// [message, tool, tool, message] is one run. Grouping on kind broke it at every
		// transition and put four clocks in a row.
		// In a group chat several agents answer one log. Two different speakers are
		// two voices, and joining them into one run is what made the room read as a
		// single agent talking to itself.
		// side is who an event belongs to: the person, or the agent and its tools.
		// eventRow draws one transcript event: a bubble for the person, Markdown for
		// the agent, one folded line for a tool call.
		// A column, not a bare row: the clock belongs under the bubble, and a
		// row put it beside the bubble's right edge, on the same line.
		// A message that was just sent rises into place, as a phone's does: the
		// row arrives at the end of a list that is already following its end, and
		// without the pose it appeared rather than landed. Only the local copy
		// animates — a row read back from the runtime is history, and history
		// does not move.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// RadiusCard, not RadiusPanel: a message bubble is one to
		// three lines tall, and the panel radius at 20 turns a
		// one-line message into a pill. The card radius keeps the
		// corner soft without swallowing the shape.
		// TODO(mygo 1.0): .Background(a.pal.Bubble) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// The clock opens a run, so it is drawn before what it times.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// A group chat has several voices in one log: the speaker opens
		// the reply, above the text, in the same small grey the clock
		// uses. Without it a person cannot tell who answered, and the
		// pane reads as one agent writing both sides.
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The person's own message is what a turn is anchored on, and it
		// was drawn in the same quiet ink as a tool line while the reply
		// was not. It takes the body ink and the body size; the reply keeps
		// the reading size, which is what a long answer is read at.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// transcriptMarkdown uses the same native parser for history and the live
		// excerpt. Stream can render an unfinished fence or inline span in place.
		// eventTime is the small grey clock that opens a run of events.
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// eventTokens is the turn's accounting, when the runtime reported it.
		//
		// It is the quietest thing on the row and the last thing in it: the counts are
		// there to answer "how much did that cost" when someone asks, and a row of six
		// digits is not what a person is reading a reply for. They are abbreviated —
		// 12.4K rather than 12,431 — and the exact number is in the tooltip, which is
		// where a number that wants to be exact belongs.
		// TODO(mygo 1.0): .TextColor(a.pal.Text3.Alpha(.75)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// foldedRow is a tool call or a reasoning block: one monospace line, opened by
		// a click into its body.
		// toolName is drawn as a wrench before the row's words, not written into them:
		// a column of tool rows is scanned for what was touched, and the tool's name
		// is the same word on every line of it. It stays in the row's accessible name
		// and its tooltip, so nothing is lost to a screen reader or a hover.
		// TODO(mygo 1.0): .MinHeight(a.tapMin()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The arrow is the affordance, so it is the one thing that answers the
		// pointer; a row of grey glyphs with no change under the cursor reads as
		// inert text.
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): this handler changes a.contentMode, a.folded, a.folded[e.ID], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		// An individual click returns to ordinary per-row disclosure so the
		// toolbar mode never fights a person's next local choice.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// A tool call's body arrives with a short fade-and-slide rather than a
		// jump: the row is a disclosure, and a disclosure that snaps makes the
		// transcript look like it reflowed by accident. motion() turns this into
		// an instant change when the system asks for less motion.
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
		// TODO(mygo 1.0): ui.Motion is gone: an element enters and exits with the attributes s.Enter(…) and s.Exit(…), animated by ui.Animate(…) (see docs/ui/migration.md#animation)
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(a.pal.Code) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// motion is how long a transition takes in this frame, and the only place that
		// decides it: negative means "show the change at once", which is what a person
		// who asked the system for less motion gets.
		//
		// The preference is read per frame rather than cached, because it can change
		// while the window is open and the next frame should already obey it.
		// motionFor is the same decision without a frame around it, so a test can ask
		// both preferences directly.
		//
		// It returns a negative duration, not zero, for less motion. MyGo reads a zero
		// Duration as "the default 200 ms" and a negative one as "no transition at
		// all", so zero would turn animation *on* for the people who asked it off —
		// the opposite of what this is for.
		// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
		// colourTransition animates a state change and nothing else: the reference
		// allows 200 ms ease-out on colour, and forbids displacement or scaling, which
		// is what makes a desktop app read as a web page imitating one.
		// stateSpec is one "nothing to show" panel.
		// mark is the icon above the title, when there is no spinner: a drawing
		// from the icon set rather than a character, so the empty states belong to
		// the same visual language as the rest of the window.
		// spinner shows a spinner in place of the glyph.
		// actions build the buttons under the body.
		// statePane draws an empty, loading or failed state as one quiet panel: a mark,
		// a sentence about what is happening, a second sentence about what to do, and
		// the buttons that do it.
		//
		// It exists because these states used to be a bare line of grey text, which is
		// what "looks like a demo" means: a person staring at a window that says
		// "Choose a session" with no hint about where sessions come from.
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		// Tracking is part of the size: display serif set at exactly the
		// font's spacing reads loose at 40 and cramped at 24, so the
		// reference's -0.01em is applied through Tracking, which derives
		// the DIPs from the point size.
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// errorPane uses structured, credential-safe diagnostics and a read-only retry.
		// TODO(mygo 1.0): this handler changes a.loading, a.loadErr, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		// turnRunning reports whether the open session is working.
		// toastLayer draws the transient messages.
		// Absolutely positioned, not a row in the flow. As a Fill() column it took
		// part in the layout, so while a toast was on screen the whole window was
		// laid out shorter than its own height and the rest stayed black: the
		// interface visibly jumped whenever a message appeared.
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		// TODO(mygo 1.0): .MaxWidth(min(520, w-2*Space16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// screenView draws a terminal screen capture.
		//
		// A pane the runtime cannot name a session file for is read as its screen, and
		// a screen is not prose: it is a fixed-width picture with box drawing, ANSI-era
		// alignment and a status bar. Rendering it as a paragraph is what put the agent
		// TUI's own rules and counters into the middle of a chat. It is shown instead as
		// what it is — a monospace capture in the code surface, folded when it is long,
		// labelled as a screen rather than as something either side said.
		// TODO(mygo 1.0): .MinHeight(a.tapMin()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(a.pal.Code) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		labels {
			segment := parts.Segment().Label(label).Style(style.Grow(1), style.Basis(0), style.MinHeight(a.actionSize()), style.Radius(RadiusPill), style.Background(style.Transparent))
			if i != index {
				segment.Style(style.Hover(style.Background(a.pal.Hover.Alpha(.58))))
			}
			segment.FocusRing(true)
			ink := a.pal.Text2
			if i == index {
				ink = a.pal.AccentText
			}
			segment.Children(func() {
				ui.Text(label).Style(style.FontSize(12), style.TextColor(ink), style.MaxLines(1))
			})
		}
	})
	return track
}
func (a *App) glassSegmentTrack(track ui.Element, index, count int) ui.Element {
	track.Style(style.Padding(Space4), style.Gap(Space4), style.Radius(RadiusPill)).Material(a.pal.segmentedTrack())
	position := float32(index)
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		inset, gap := Space4, Space4
		width := max(0, (r.W-2*inset-gap*float32(count-1))/float32(count))
		left := r.X + inset + position*(width+gap)
		height := max(0, r.H-2*inset)
		p.FillRadii(ui.Rect{X: left, Y: r.Y + inset, W: width, H: height}, [4]float32{height / 2, height / 2, height / 2, height / 2}, a.pal.Selected.Alpha(.82))
	})
	return track
}
func (a *App) primaryButton(label string) ui.Element {
	b := ui.PrimaryButton(label)
	if h := a.tapMin(); h > 0 {
		b = b.Style(style.MinHeight(h))
	}
	b = withGlassMaterial(b, a.pal.primaryGlass(), a.pal.primaryGlassHover(), a.pal.primaryGlassPressed())
	return b.FocusRing(true)
}
func (a *App) textInput(value *ui.Signal[string]) *ui.TextInputElement {
	e := ui.TextInput(value)
	if h := a.tapMin(); h > 0 {
		e.Element = e.Element.Style(style.MinHeight(h))
	}
	return e
}
func (a *App) textArea(value *ui.Signal[string]) *ui.TextAreaElement {
	e := ui.TextArea(value)
	if h := a.tapMin(); h > 0 {
		e.Element = e.Element.Style(style.MinHeight(h))
	}
	return e
}
func (a *App) label(text string, col style.Color) ui.Element {
	return ui.Text(text).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.LetterSpacing(TrackingLabel(FontLabel)), style.TextColor(col))
}
func (a *App) tabBar() {
	ui.Row().Style(style.Height(ToolbarHeight), style.Gap(0), style.Align(style.Stretch), style.Background(a.pal.Elevated)).Children(func() {
		tab := func(name, label string, on bool, fn func()) {
			col := a.pal.Text3
			if on {
				col = a.pal.Text
			}
			e := ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(a.pal.Hover.Alpha(.72))), style.Pressed(style.Background(a.pal.Selected.Alpha(.55)))).Focusable().Role(ui.RoleButton).Label(label).Tooltip(label)
			e.FocusRing(true)
			e.Children(func() {
				ui.Icon(icon(name)).Style(style.Width(TouchTarget/2), style.Height(TouchTarget/2), style.TextColor(col))
			})
			e.OnClick(func() {
				fn()
			})
		}
		tab("sessions", S("tab.sessions"), !a.hasSel.Peek(), func() {
			a.showSessionList()
		})
		label, glyph := S("tab.chat"), "chat"
		if a.originalTerminalVisible() || a.inventory.Peek() == inventoryHerdr && !a.hasSel.Peek() {
			label, glyph = S("tab.terminal"), "terminal"
		}
		tab(glyph, label, a.hasSel.Peek(), func() {
			if !a.hasSel.Get() && !a.termOpen.Get() {
				a.selectFirst()
			}
		})
		tab("gear", S("tab.settings"), false, func() {
			a.openSettings()
		})
	})
}
func (a *App) conversationPane(bar ui.TitleBar) {
	turns := a.conversationTurns()
	ui.Dynamic(func() {
		a.rev.Get()
		a.header(bar, turns)
	})
	// The terminal opens over the conversation by binding, not by remaking
	// the page: the editor keeps its buffer and its undo history across the
	// switch, as it did in 0.11.
	terminalNow := func() bool { return a.termOpen.Get() && a.term != nil }
	ui.Column().Key("chat-pane-body").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).Hidden(func() bool {
		return terminalNow() || a.terminalOnly()
	}).Children(func() {
		if !a.terminalOnly() {
			a.conversationBody(bar, turns)
		}
	})
	ui.Show(terminalNow, func() {
		inset := a.headerTop(bar)
		if a.hasSel.Peek() {
			inset += (ToolbarHeight+a.headerSurfaceHeight())/2 + Space12
		}
		ui.Column().Key("terminal-pane-body").Style(style.Position(style.Absolute), style.Top(inset), style.Left(0), style.Right(0), style.Bottom(0)).Children(func() {
			a.terminalView()
		})
	})
	// Toasts sit above the composer when it is showing, and above the
	// terminal when it is not.
	a.toastLayer(func() float32 {
		if !a.hasSel.Get() || terminalNow() || a.terminalOnly() {
			return Space8
		}
		return Space8 + a.composerOverlayHeight.Get()
	})
}
func (a *App) conversationBody(bar ui.TitleBar, turns []conversationTurn) {
	c := ui.Current()
	var inset, listInset float32
	if a.hasSel.Peek() {
		if ui.Untrack(c.Preferences).ReduceTransparency || a.local.Err() != nil || a.loading.Peek() || a.loadErr.Peek() != nil {
			inset = a.headerReserve(bar)
		} else {
			listInset = a.headerReserve(bar)
		}
	}
	ui.Column().Style(style.Position(style.Absolute), style.Top(inset), style.Left(0), style.Right(0), style.Bottom(0)).Children(func() {
		a.localStorageBanner()
		a.chatArea(listInset, turns)
	})
	if listInset > 0 {
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(listInset), style.ZIndex(1), ui.GradientFill(ui.LinearGradient{From: a.pal.conversationCanvas().Alpha(.32), To: a.pal.conversationCanvas().Alpha(0), Angle: 180})).IgnoreInput(true)
	}
	ui.Show(func() bool { return a.searching.Get() }, func() {
		a.searchOverlay(bar)
	})
}
func (a *App) chatArea(listInset float32, turns []conversationTurn) {
	c := ui.Current()
	ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		composerInset := float32(0)
		if a.hasSel.Peek() {
			composerInset = a.composerOverlayHeight.Peek()
		}
		first, last := 0, 0
		atEnd := true
		if a.list != nil {
			first, last = a.list.Visible()
			atEnd = a.list.AtEnd()
		}
		showLatest := a.hasSel.Peek() && last >= first && (len(a.transcript.Peek()) > 0 || a.preview.Peek() != nil) && !atEnd
		jumpBottom := composerInset + Space12
		bottom, tail := float32(0), composerInset
		if ui.Untrack(c.Preferences).ReduceTransparency {
			bottom, tail = composerInset, 0
			if showLatest {
				bottom = jumpBottom + a.actionSize() + Space4
			}
		}
		ui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(bottom)).Children(func() {
			a.transcriptView(listInset, tail, len(turns) > 1)
		})
		if sideTurnRail() {
			a.turnRail(turns, listInset, max(composerInset, jumpBottom))
		}
		if !a.hasSel.Peek() {
			return
		}
		ui.Column().Key("composer-overlay").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Align(style.Center), style.Padding(0, 0, Space12, 0), style.ZIndex(1)).PassThrough(true).Children(func() {
			// The composer is built once per session: what it shows follows
			// signals of its own, so a keystroke runs the editor's binding and
			// nothing else. The chip is the column's first row: the layout
			// keeps it above the queue and the editor by construction.
			ui.DynamicOn(func() core.SessionKey { return a.selected.Peek() }, func(core.SessionKey) {
				ui.Show(func() bool { return a.latestVisible() }, func() {
					ui.Row().Key("latest-overlay").Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(0, 0, Space8, 0)).PassThrough(true).Children(func() {
						a.latestButton()
					})
				})
				a.composerView()
			})
		}).DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
			// The transcript's end padding clears the glass alone: the chip
			// floats over the reading area and does not hold it up.
			glass := bounds
			if a.latestVisible() {
				glass.H = max(0, glass.H-52)
			}
			if glass.H != a.composerOverlayHeight.Peek() {
				ui.Current().Post(func() { a.composerOverlayHeight.Set(glass.H) })
			}
		})

	})
}

// latestVisible reports whether the "jump to latest" chip shows.
func (a *App) latestVisible() bool {
	if !a.hasSel.Get() {
		return false
	}
	if len(a.transcript.Get()) == 0 && a.preview.Get() == nil {
		return false
	}
	if a.list == nil {
		return false
	}
	return !a.list.AtEnd()
}

func (a *App) latestButton() {
	label := S("chat.latest")
	surface := a.pal.chrome()
	b := ui.ButtonBase().Label(label).Style(style.Height(a.actionSize()), style.Padding(0, Space12), style.Gap(Space8), style.Radius(RadiusPill), style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: Space12, Spread: 0, Color: a.pal.Shadow.Alpha(.20)}))
	hovered, pressed := surface, surface
	hovered.tint = a.pal.Hover.Alpha(.34)
	pressed.tint = a.pal.Selected.Alpha(.42)
	ink := a.pal.Text2
	b = withGlassMaterial(b, surface, hovered, pressed)
	b.Children(func() {
		ui.Icon(icon("arrow-down")).Style(style.Width(14), style.Height(14), style.TextColor(ink))
		ui.Text(label).Style(style.FontSize(12), style.TextColor(ink))
	})
	b.OnClick(func() {
		a.following.Set(true)
		a.turnJump = turnJumpState{}
		a.turnGlide = turnGlide{}
		a.transcriptScroll = ui.NewScrollState()
		if a.list != nil {
			a.list.FollowEnd()
			a.list.ScrollToEnd()
		}
		if b.FocusVisible() {
			if a.capsOf(a.selected.Get()).Has(core.CapSend) || !a.connected(a.selected.Get()) {
				a.composerFocus.Set(true)
			} else {
				a.bodyFocus.Set(true)
			}
			a.refresh()
		}
	})
}
func (a *App) sidebar(bar ui.TitleBar) {
	pane := ui.Column().Style(style.Height(style.Fill))
	if wide() {
		pane.Style(style.Width(a.sidebarWidth))
	} else {
		pane.Style(style.Width(style.Fill))
	}
	pane.Children(func() {
		if wide() {
			a.paneLens()
		}
		top := a.headerTop(bar)
		ui.Row().Style(style.Height(top+ToolbarHeight), style.Padding(top, Space16, 0, Space16), style.Gap(Space8), style.Align(style.Center)).DragWindow().Children(func() {
			ui.Text("roost").Style(style.Font(SerifDisplay), style.FontSize(17), style.FontWeight(style.Bold), style.TextColor(a.pal.AccentText), style.NoShrink(true))
			a.inventorySelector()
		})
		ui.Row().Style(style.Padding(Space4, Space16, Space8, Space16), style.Gap(Space4), style.Align(style.Center)).Children(func() {
			search := ui.ButtonBase().Label(S("header.search")).Tooltip(S("palette.title")).Style(style.Grow(1), style.MinHeight(a.actionSize()), style.Padding(0, Space8), style.Gap(Space8), style.Radius(RadiusPill))
			search = withGlassMaterial(search, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
			search.Children(func() {
				ui.Icon(icon("search")).Style(style.Width(15), style.Height(15), style.TextColor(a.pal.Text2))
				ui.Text(S("sidebar.searchSessions")).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(1))
			})
			search.OnClick(func() {
				a.openPalette()
			})
			if a.inventory.Peek() == inventoryHermes && len(a.client.Creatable()) > 0 {
				bareIconSquare("plus", S("header.new"), a.actionSize()).OnClick(func() {
					a.openNewChat()
				})
			}
			if a.inventory.Peek() == inventoryHerdr {
				from := a.newTerminalTarget()
				if a.workspaceCreator(from.Source) != nil {
					bareIconSquare("plus", S("workspace.new"), a.actionSize()).Disabled(a.creatingTerminal).OnClick(func() {
						a.createWorkspace(from)
					})
				}
			}
			if n := len(a.client.Asks()); n > 0 {
				bareIconSquare("alert", S("requests.title"), a.actionSize()).Tooltip(fmt.Sprintf(S("requests.count"), n)).OnClick(func() {
					a.openRequests()
				})
			} else if n := len(a.needsSessions()); n > 0 {
				bareIconSquare("alert", S("sidebar.nextNeedsLabel"), a.actionSize()).Tooltip(fmt.Sprintf(S("sidebar.nextNeeds"), n)).OnClick(func() {
					a.nextNeeds()
				})
			}
			a.sidebarSettings()
		})
		if !wide() {
			a.localStorageBanner()
		}
		a.sidebarControls()
		items := a.sidebarItems()
		a.sessionInventory(items)
		a.sidebarFooter()
	})
}
func (a *App) filterNoMatchNotice() {
	ui.Column().Style(style.Padding(Space24, Space16), style.Gap(Space8)).Children(func() {
		ui.Text(S("sidebar.noMatches")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
		a.button(S("sidebar.clearFilters")).Style(style.FontSize(11)).OnClick(func() {
			a.resetSidebarFilters()
		})
	})
}

type transcriptItem struct {
	ev      core.Event
	index   int
	working bool
}
type sidebarItem struct {
	header     bool
	roomHeader bool
	roomCount  int
	room       core.Room
	noMatches  bool
	notice     bool
	next       bool
	group      view.Group
	row        view.Row
	workspace  workspaceKey
	fold       *workspaceKey
}

func (a *App) sidebarItems() []sidebarItem {
	groups := a.filteredGroups()
	items := a.inventoryItems(groups)
	status := a.sidebarFilterStatus()
	if a.sidebarFiltersActive() && status.currentExcluded && status.matched > 0 {
		items = append([]sidebarItem{{notice: true}}, items...)
	}
	if rooms := a.roomItems(); len(rooms) > 0 {
		items = append(rooms, items...)
		if status.listed > 0 && status.matched == 0 {
			items = append(items, sidebarItem{noMatches: true})
		}
	}
	return items
}
func (a *App) inventoryItems(groups []view.Group) []sidebarItem {
	switch a.inventory.Peek() {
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
		out = append(out, sidebarItem{header: true, workspace: key, fold: &key, group: view.Group{Title: k.label, Rows: groups[k.key]}})
		if a.collapsedWorkspaces[key] {
			continue
		}
		out = append(out, inventoryRows(groups[k.key])...)
	}
	return out
}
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
func sidebarItemKey(it sidebarItem) string {
	switch {
	case it.notice:
		return "filter-notice"
	case it.roomHeader:
		return "rooms-section"
	case it.noMatches:
		return "no-matches"
	case it.room.ID != "":
		return "room:" + fmt.Sprint(it.room.Key())
	case it.header:
		if it.fold != nil {
			return fmt.Sprintf("header:%v", *it.fold)
		}
		return "header:" + fmt.Sprint(it.group.Bucket)
	case it.row.Session.ID != "":
		return "session:" + string(it.row.Session.Source) + "/" + it.row.Session.ID
	}
	return "row"
}
func (a *App) sidebarRow(it sidebarItem, index int, selectedBounds *ui.Rect) {
	if it.notice {
		ui.Row().Style(style.Padding(0, Space16, Space4, Space16)).Children(func() {
			ui.Text(S("sidebar.currentFiltered")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		})
		return
	}
	if it.roomHeader {
		ui.Row().Style(style.Padding(0, Space12)).Children(func() {
			a.roomSectionHeader(it)
		})
		return
	}
	if it.noMatches {
		ui.Column().Style(style.Padding(Space24, Space16, Space8, Space16), style.Gap(Space8)).Children(func() {
			ui.Text(S("sidebar.noMatches")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			a.button(S("sidebar.clearFilters")).Style(style.FontSize(11)).OnClick(func() {
				a.resetSidebarFilters()
			})
		})
		return
	}
	if it.room.ID != "" {
		a.roomRow(it.room, selectedBounds)
		return
	}
	if it.header {
		closed := a.sectionClosed(it)
		wrap := ui.Row().Style(style.Padding(0, Space12))
		if index > 0 {
			wrap.Style(style.Margin(Space12, 0, 0, 0))
		}
		wrap.Children(func() {
			a.sidebarSectionHeader(it, closed)
		})
		return
	}
	a.sessionRow(it.row, selectedBounds)
}
func sidebarSessionRows(items []sidebarItem) []view.Row {
	out := make([]view.Row, 0, len(items))
	for _, it := range items {
		if it.row.Session.ID != "" {
			out = append(out, it.row)
		}
	}
	return out
}
func (a *App) sectionClosed(it sidebarItem) bool {
	if it.fold != nil {
		return a.collapsedWorkspaces[*it.fold]
	}
	return a.sidebarNav.collapsed[it.group.Bucket]
}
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
func (a *App) sidebarSectionHeader(it sidebarItem, closed bool) {
	row := a.sectionHeading(it.group.Title, fmt.Sprint(len(it.group.Rows)), closed)
	row.OnClick(func() {
		a.toggleSection(it)
	})
}
func (a *App) sectionHeading(title, count string, closed bool) ui.Element {
	row := ui.Row().Style(style.Width(style.Fill), style.Padding(Space8, Space16, Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.MinHeight(max(SectionHeaderHeight, a.tapMin())), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(title)
	chevron := []style.Attr{style.Width(10), style.Height(10), style.TextColor(a.pal.Text3)}
	if !closed {
		chevron = append(chevron, style.Opacity(0), style.Hover(style.Opacity(1)), style.FocusVisible(style.Opacity(1)))
	}
	row.Children(func() {
		ui.Text(title).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.LetterSpacing(TrackingLabel(FontLabel)), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(1))
		name := "chevron-down"
		if closed {
			name = "chevron-right"
		}
		ui.Icon(icon(name)).Style(chevron...)
		ui.Text(count).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.NoShrink(true))
	})
	return row
}
func boolOpacity(show bool) float32 {
	if show {
		return 1
	}
	return 0
}
func (a *App) sessionSourceTag(id core.SourceID) {
	if sourceSection(a.settings.Get(), a.sourceOf(id)) != settingsRemote {
		return
	}
	label := S("sidebar.remote")
	ui.Row().Style(style.Width(Space16), style.Height(Space16), style.Align(style.Center), style.Justify(style.Center), style.Radius(RadiusPill), style.NoShrink(true), style.Background(a.pal.Accent.Alpha(.10))).Label(label).Tooltip(label).Children(func() {
		ui.Icon(icon("remote")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.AccentText))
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
func (a *App) sessionRow(row view.Row, selectedBounds *ui.Rect) {
	s := row.Session
	sel := a.hasSel.Peek() && a.selected.Peek() == s.Key()
	ui.Column().Style(style.Padding(0, Space12)).Children(func() {
		e := ui.Column().Style(style.Padding(Space4, Space16), style.Gap(Space4), style.Height(RowHeight), style.Justify(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).AccessSelected(sel).Label(sidebarRowLabel(row, a.sourceName(s.Source)))
		if sel {
			*selectedBounds = e.Bounds()
			e.DrawOver(func(_ *ui.Painter, r ui.Rect) {
				if *selectedBounds != r {
				}
			})
		}
		e.Group().Children(func() {
			if a.inventory.Peek() == inventoryHerdr {
				a.herdrRow(s, row, sel)
				return
			}
			title := ui.Text(row.Title).Style(style.FontSize(FontBodySm), style.FixedLineHeight(18), style.TextColor(a.pal.Text), style.MaxLines(1))
			if sel || row.Unread > 0 {
				title.Style(style.FontWeight(style.Bold))
			}
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
				a.sessionSourceTag(s.Source)
				name := s.Agent
				if a.inventory.Peek() == inventoryHistory {
					name = historyToolName(a.sourceOf(s.Source).Kind)
				}
				if name != "" {
					if _, known := agentIcon(name); known {
						ui.Row().Style(style.NoShrink(true)).Label(name).Tooltip(name).Children(func() {
							agentMark(name, 12)
						})
					} else if a.inventory.Peek() == inventoryHistory {
						ui.Text(name).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.NoShrink(true))
					}
				}
				meta := view.Ago(s.Updated, time.Now())
				if a.inventory.Peek() == inventoryHerdr {
					meta = s.TabLabel
					if a.sidebarNav.grouping != groupWorkspace && s.WorkspaceLabel != "" {
						if meta != "" {
							meta = s.WorkspaceLabel + " / " + meta
						} else {
							meta = s.WorkspaceLabel
						}
					}
				}
				age := ui.Text(meta).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Grow(1), style.MaxLines(1))
				if !s.Updated.IsZero() {
					age.Tooltip(s.Updated.Local().Format(time.DateTime))
				}
				mark := func(name, label string) {
					ui.Icon(icon(name)).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.NoShrink(true)).Label(label).Tooltip(label)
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
					ui.Text(label).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1))
				} else {
					a.statusMark(row.Status, row.Pending)
				}
				if row.Failed {
					ui.Text(S("sidebar.failed")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Blocked), style.MaxLines(1))
				}
				if row.Queued > 0 {
					label := fmt.Sprintf(S("sidebar.queuedCount"), row.Queued)
					ui.Text(label).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Working), style.MaxLines(1))
				}
				if row.Unread > 0 {
					ui.Text(fmt.Sprint(row.Unread)).Style(style.FontSize(FontLabel), style.FixedLineHeight(14), style.FontWeight(style.Bold), style.TextColor(a.pal.Bg), style.Background(a.pal.Text), style.Padding(0, Space4), style.Radius(RadiusPill))
				}
				a.closeButton(s)
			})
		})
		if a.reorderable() {
			// The drag moves a pane among the rows the list shows, read once
			// as the row is built.
			siblings := sidebarSessionRows(ui.Untrack(a.sidebarFeed.Get))
			if index, ok := rowIndex(siblings, s.Key()); ok {
				a.reorderRow(e, s, siblings, index)
			}
		}
		e.OnClick(func() {
			a.open(s.Key())
		}).ContextMenu(func(m *ui.Menu) {
			a.sessionMenu(m, s)
		})
	})
}
func (a *App) sessionMenu(m *ui.Menu, s core.Session) {
	m.Item(S("localTitle.title")).OnClick(func() {
		a.openLocalTitle(s.Key())
	})
	pinLabel := S("sidebar.pin")
	if a.local.Get(s.Key()).Pinned {
		pinLabel = S("sidebar.unpin")
	}
	m.Item(pinLabel).OnClick(func() {
		a.togglePinned(s.Key())
	})
	if a.unreadOf(s.Key()) > 0 {
		m.Item(S("action.markRead")).OnClick(func() {
			a.clearUnread(s.Key())
			a.refresh()
		})
	}
	m.Item(S("menu.open")).OnClick(func() {
		a.open(s.Key())
	})
	m.Item(S("menu.copyID")).OnClick(func() {
		a.copyText(s.ID)
	})
	m.Item(S("menu.copyTitle")).OnClick(func() {
		a.copyText(a.sessionTitle(s))
	})
	m.Separator()
	if a.capsOf(s.Key()).Has(core.CapTerminal) {
		m.Item(S("tab.terminal")).OnClick(func() {
			a.open(s.Key())
			if a.hasSel.Get() && a.selected.Get() == s.Key() && !a.originalTerminalVisible() {
				a.openTerminal()
			}
		})
	}
	if a.terminalCreator(s.Source) != nil {
		m.Item(S("terminal.new")).Disabled(a.creatingTerminal).OnClick(func() {
			a.createTerminal(s)
		})
	} else if a.sessionInventoryKind(s) != inventoryHerdr && isLocalSource(a.sourceOf(s.Source)) && terminalAvailable() {
		m.Item(S("menu.terminalHere")).OnClick(func() {
			a.open(s.Key())
			if a.hasSel.Get() && a.selected.Get() == s.Key() {
				a.openTerminalIn(s.Cwd)
			}
		})
	}
	m.Item(S("menu.refreshSource")).OnClick(func() {
		a.refreshSource(s.Source)
	})
	if a.closable(s) {
		m.Separator()
		m.Item(S("pane.close")).Disabled(a.closingSession).OnClick(func() {
			a.closeSession(s)
		})
	}
}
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
			return conn, false
		}
	}
	return bad, connecting
}
func (a *App) emptySpec() (stateSpec, bool) {
	if len(a.client.Conns()) == 0 {
		return stateSpec{mark: "nest", title: S("state.noSourceTitle"), body: S("state.noSourceBody"), actions: func() {
			wordedIconButton("plus", S("state.addSource"), 13).Style(style.MinHeight(a.tapMin())).OnClick(func() {
				a.openSettings()
			})
		}}, true
	}
	conn, connecting := a.connTrouble()
	if conn == nil {
		if len(a.client.Sessions()) == 0 {
			return stateSpec{mark: "nest", title: S("state.noSessionsTitle"), body: S("state.noSessionsBody"), actions: func() {
				a.button(S("state.openSettings")).OnClick(func() {
					a.openSettings()
				})
			}}, true
		}
		return stateSpec{}, false
	}
	name := conn.Source.Name
	if name == "" {
		name = view.SourceLabel(conn.Source)
	}
	if connecting {
		return stateSpec{spinner: true, title: fmt.Sprintf(S("state.connectingTitle"), name), body: S("state.connectingBody"), actions: func() {
			a.button(S("state.openSettings")).OnClick(func() {
				a.openSettings()
			})
		}}, true
	}
	body := S("state.offlineBody")
	if conn.Err != nil {
		body = sourceErrorText(conn.Err) + "\n\n" + S("source.retainedHint")
	}
	return stateSpec{mark: "alert", title: fmt.Sprintf(S("state.offlineTitle"), name), body: body, actions: func() {
		if conn.Adapter != nil {
			a.primaryButton(S("conn.retry")).Disabled(a.sourceRetrying[conn.Source.ID]).OnClick(func() {
				a.retrySource(conn.Source.ID)
			})
		}
		a.button(S("state.openSettings")).OnClick(func() {
			a.openSourceSettings(conn.Source.ID)
		})
	}}, true
}
func (a *App) sidebarEmpty() {
	spec, ok := a.emptySpec()
	if !ok {
		spec = stateSpec{title: S("state.noSessionsTitle"), body: S("state.noSessionsBody")}
	}
	ui.Column().Style(style.Padding(Space16, Space16), style.Gap(Space8)).Children(func() {
		if spec.spinner {
			ui.Spinner()
		} else if spec.mark != "" {
			ui.Icon(icon(spec.mark)).Style(style.Width(20), style.Height(20), style.TextColor(a.pal.Text3))
		}
		ui.Text(spec.title).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(a.pal.Text2))
		if !wide() {
			ui.Text(spec.body).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.LineHeight(1.55))
		}
		if spec.actions != nil {
			ui.Row().Style(style.Gap(Space8)).Children(spec.actions)
		}
	})
}
func (a *App) sidebarFooter() {
	ui.Column().Style(style.Padding(0, Space16, paneInset, Space16), style.Gap(Space4)).Children(func() {
		a.connectionLine()
		a.demoNotice()
	})
}
func (a *App) demoNotice() {
	if a.inventory.Peek() != inventoryHermes || !a.isDemo() || len(a.client.Sessions()) == 0 {
		return
	}
	ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusPill), style.Background(a.pal.Elevated.Alpha(0.34)), style.Padding(Space4, Space8)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(a.pal.Working))
		ui.Text(S("conn.demo")).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(a.pal.Working), style.Grow(1), style.MaxLines(1)).Tooltip(S("conn.demoHint"))
		bareIconSquare("plus", S("state.addSource"), a.tapSize(24)).OnClick(func() {
			a.openSettings()
		})
	})
}
func (a *App) isDemo() bool {
	conns := a.client.Conns()
	return len(conns) == 1 && conns[0].Source.ID == "demo"
}
func (a *App) connectionLine() {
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
		ui.Row().Style(style.Padding(Space8, Space8), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(a.pal.Blocked))
			ui.Text(S("conn.offline")+" · "+strings.Join(errs, ", ")).Style(style.FontSize(11), style.TextColor(a.pal.Blocked))
		})
	}
}
func (a *App) header(bar ui.TitleBar, turns []conversationTurn) {
	c := ui.Current()
	if !a.hasSel.Peek() {
		return
	}
	s, ok := a.session()
	surfaceHeight := a.headerSurfaceHeight()
	ui.Row().Style(style.Position(style.Absolute), style.Left(Space8), style.Right(Space8), style.Top(a.headerTop(bar)), style.Height(ToolbarHeight), style.Gap(Space4), style.Align(style.Center), style.ZIndex(2)).PassThrough(true).Children(func() {
		ui.Row().Style(style.Height(surfaceHeight), style.Padding(0, Space12), style.Gap(Space8), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), style.Radius(RadiusPanel)).DragWindow().Material(a.pal.barSurface()).Children(func() {
			if !wide() {
				bareIconSquare("chevron-left", S("header.back"), a.actionSize()).OnClick(func() {
					a.showSessionList()
				})
			}
			headerTitle := a.titleForKey(a.selected.Peek())
			if ok {
				headerTitle = a.sessionTitle(s)
			}
			paneWidth, _ := windowSize(c)
			showMeta := paneWidth >= 700
			ui.Row().Style(style.Gap(Space8), style.Shrink(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
				if ok && s.Agent != "" {
					if _, known := agentIcon(s.Agent); known {
						ui.Row().Style(style.NoShrink(true)).Label(s.Agent).Tooltip(s.Agent).Children(func() {
							agentMark(s.Agent, 14)
						})
					}
				}
				ui.Text(headerTitle).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(titleMinWidth), style.SingleLine(true), style.Ellipsis("…"))
				if !ok {
					return
				}
				a.headerStatus(s)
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
					ui.Text(meta).Style(style.Font(MonoCode), style.FontSize(11), style.TextColor(a.pal.Text3), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).Tooltip(fullMeta)
				}
			})
		})
		ui.Spacer().PassThrough(true)
		if ok {
			caps := a.capsOf(a.selected.Peek())
			if a.termOpen.Peek() {
				a.terminalHeaderActions()
				a.headerPaneSelector()
				return
			}
			w, _ := windowSize(c)
			compactTools := a.hasOriginalTerminal() && w < 540
			ui.Row().Style(style.Height(surfaceHeight), style.NoShrink(true), style.Gap(headerActionGap), style.Align(style.Center), style.Padding(Space4), style.Radius(RadiusPill)).Material(a.pal.barSurface()).Children(func() {
				if !caps.Has(core.CapSend) {
					label := S("settings.readonly")
					ui.Box().Key("readonly-status").Style(style.Width(a.actionSize()), style.Height(a.actionSize()), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Label(label).Tooltip(S("composer.readonly")).Children(func() {
						ui.Icon(icon("lock")).Style(style.Width(Space16), style.Height(Space16), style.TextColor(a.pal.Text2))
					})
				}
				if !compactTools {
					searchBtn := bareIconSquare("search", S("header.search"), a.actionSize()).Tooltip(S("search.label"))
					if a.palette.focusReturn {
						searchBtn.Focus()
						a.palette.focusReturn = false
					}
					searchBtn.OnClick(func() {
						if a.searching.Get() {
							a.closeFind()
						} else {
							a.openFind()
						}
					})
				}
				if !a.phone() && !compactTools {
					contentIcon, contentLabel := "unfold-all", S("header.unfoldAll")
					if a.contentMode > 0 {
						contentIcon, contentLabel = "fold-all", S("header.foldAll")
					}
					bareIconSquare(contentIcon, contentLabel, a.actionSize()).OnClick(func() {
						a.toggleContentDisclosure()
					})
					wideChat := a.settings.Get().WideChat
					widthIcon, widthLabel := "width-narrow", S("header.readingStandard")
					if wideChat {
						widthIcon, widthLabel = "width-wide", S("header.readingWide")
					}
					widthBtn := bareIconSquare(widthIcon, widthLabel, a.actionSize())
					widthBtn.Description(readingWidthAction(wideChat)).Tooltip(widthLabel + "\n" + readingWidthAction(wideChat))
					widthBtn.OnClick(func() {
						a.setSettings(func(st *store.Settings) {
							st.WideChat = !wideChat
						})
					})
					if a.closable(s) {
						a.closeButton(s)
					}
					bareIconSquare("refresh", S("header.refresh"), a.actionSize()).OnClick(func() {
						a.refreshSource(a.selected.Get().Source)
					})
					if caps.Has(core.CapNew) {
						bareIconSquare("plus", S("header.new"), a.actionSize()).Disabled(!a.connected(a.selected.Peek())).OnClick(func() {
							a.openNewChat()
						})
					}
				}
				if !sideTurnRail() && len(turns) > 1 {
					a.turnPicker(turns, a.currentTurn(turns), false)
				}
				more := bareIconSquare("more", S("header.more"), a.actionSize())
				more.PopoverMenuButton(func(m *ui.Menu) {
					if a.phone() || compactTools {
						m.Item(S("header.search")).OnClick(func() {
							if compactTools {
								a.openFind()
							} else {
								a.openPalette()
							}
						})
						m.Item(S("header.refresh")).OnClick(func() {
							a.refreshSource(a.selected.Get().Source)
						})
						if caps.Has(core.CapNew) {
							m.Item(S("header.new")).Disabled(!a.connected(a.selected.Get())).OnClick(func() {
								a.openNewChat()
							})
						}
						m.Item(a.contentDisclosureMenuLabel()).OnClick(func() {
							a.toggleContentDisclosure()
						})
						m.Separator()
						m.Item(readingWidthMenuLabel(a.settings.Get().WideChat)).OnClick(func() {
							a.setSettings(func(st *store.Settings) {
								st.WideChat = !st.WideChat
							})
						})
					}
				}, a.glassMenu())
			})
			a.headerPaneSelector()
		}
	})
}
func (a *App) headerPaneSelector() {
	if !a.hasOriginalTerminal() && !a.originalTerminalVisible() {
		return
	}
	if a.terminalOnly() {
		label := S("tab.terminal")
		ui.Box().Style(style.Width(a.headerSurfaceHeight()), style.Height(a.headerSurfaceHeight()), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill)).Material(a.pal.barSurface()).Label(label).Tooltip(label).Children(func() {
			ui.Icon(icon("terminal")).Style(style.Width(Space16), style.Height(Space16), style.TextColor(a.pal.Text2))
		})
		return
	}
	a.paneSelector()
}
func (a *App) headerTop(bar ui.TitleBar) float32 {
	return max(0, bar.Bottom) + Space8
}
func (a *App) headerSurfaceHeight() float32 {
	return a.actionSize() + 2*Space4
}
func (a *App) headerReserve(bar ui.TitleBar) float32 {
	return a.headerTop(bar) + ToolbarHeight + Space12
}

const headerActionGap = Space4
const titleMinWidth float32 = 96
const headerActionSize = 34

func (a *App) tapMin() float32 {
	if a.phone() {
		return TouchTarget
	}
	return 0
}
func (a *App) tapSize(v float32) float32 {
	if a.phone() {
		return max(v, TouchTarget)
	}
	return v
}
func (a *App) actionSize() float32 {
	if a.phone() {
		return TouchTarget
	}
	return headerActionSize
}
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
func (a *App) headerStatus(s core.Session) {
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
	ui.Row().Style(style.Gap(Space4), style.NoShrink(true), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(col))
		ui.Text(label).Style(style.FontSize(11), style.TextColor(col), style.MaxLines(1))
	})
}
func (a *App) sourceOf(id core.SourceID) core.Source {
	for _, s := range a.settings.Get().Sources {
		if s.ID == id {
			return s
		}
	}
	if id == "demo" {
		return core.Source{ID: "demo", Kind: core.KindHermes, Name: S("conn.demo")}
	}
	if conn, ok := a.client.Conn(id); ok {
		return conn.Source
	}
	return core.Source{ID: id, Name: string(id)}
}
func (a *App) transcriptRows() (rows []core.Event, live int) {
	// Read as a binding: the list's feed is a memo over these signals, and a
	// Peek here would freeze the list at its first value.
	rows = a.transcript.Get()
	live = -1
	if sent := a.sent[a.selected.Get()]; sent != nil && a.hasSel.Get() {
		if !transcriptHasUserText(a.transcript.Get(), sent.Text) {
			rows = append(append([]core.Event(nil), rows...), *sent)
		}
	}
	if a.preview.Get() == nil || !a.hasSel.Get() {
		return rows, live
	}
	n := len(rows)
	sameRow := n > 0 && a.preview.Get().ID != "" && rows[n-1].ID == a.preview.Get().ID && rows[n-1].Kind == a.preview.Get().Kind && rows[n-1].Role == a.preview.Get().Role
	sameReply := n > 0 && rows[n-1].Kind == core.EventMessage && rows[n-1].Role == core.RoleAssistant && rows[n-1].Streaming && a.preview.Get().Kind == core.EventMessage && a.preview.Get().Role == core.RoleAssistant
	if sameRow || sameReply {
		merged := make([]core.Event, n)
		copy(merged, rows)
		merged[n-1] = *a.preview.Get()
		return merged, n - 1
	}
	return append(rows, *a.preview.Get()), n
}

// transcriptItems is the list's rows: the events, plus the working tail that
// follows the last event while a turn runs.
func (a *App) transcriptItems() []transcriptItem {
	evs, live := a.transcriptRows()
	hasPreview := live >= 0
	streamingReply := false
	if hasPreview {
		streamingReply = evs[live].Streaming
	} else if n := len(evs); n > 0 {
		last := evs[n-1]
		streamingReply = last.Kind == core.EventMessage && last.Role == core.RoleAssistant && last.Streaming
	}
	hasWorkingTail := a.hasSel.Get() && !hasPreview && !streamingReply && a.turnRunning()
	items := make([]transcriptItem, 0, len(evs)+1)
	for i, ev := range evs {
		items = append(items, transcriptItem{ev: ev, index: i})
	}
	if hasWorkingTail {
		items = append(items, transcriptItem{index: len(evs), working: true})
	}
	return items
}

func (a *App) transcriptView(listInset, composerInset float32, trackTurn bool) {
	a.md.WrapCode = !wide()
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Dynamic(func() {
			a.rev.Get()
			a.transcriptBanners()
		})
		prose := a.proseWidth()
		readingTop := float32(0)
		rowAtTop := 0
		targetY, targetFound := float32(0), false
		transcript := ui.List(a.transcriptFeed, func(it transcriptItem) string {
			if it.working {
				return "working"
			}
			return it.ev.ID
		}, func(it transcriptItem, r ui.ListRow) {
			ui.Row().Style(style.Justify(style.Center)).Children(func() {
				if !it.working {
					row := ui.Column().Style(style.Width(prose))
					if tint := a.findRowTint(it.ev.ID); tint != style.Transparent {
						row.Style(style.Background(tint), style.Radius(RadiusCard), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motion(MotionQuick)}, Colors: true}))
					}
					row.Children(func() {
						if a.searching.Peek() && a.findID != "" && it.ev.ID == a.findID {
							label := S("search.current")
							if a.findIndex < 0 {
								label = S("search.resultMarker")
							}
							ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.Padding(Space4, 0)).Children(func() {
								ui.Box().Style(style.Width(5), style.Height(5), style.Radius(RadiusPill), style.Background(style.Hex("#ffd60a")))
								ui.Text(label).Style(style.FontSize(11), style.TextColor(a.pal.Working))
							})
						}
						evs, _ := a.transcriptRows()
						a.eventRow(it.ev, prevEvent(evs, it.index), prose)
						if it.index == len(evs)-1 && rowStreaming(evs) {
							a.transcriptActivity(S("event.writing"))
						}
					}).DrawOver(func(_ *ui.Painter, r ui.Rect) {
						if a.turnGlide.active && a.turnJump.id != "" && it.ev.ID == a.turnJump.id {
							targetY, targetFound = r.Y, true
						}
						if trackTurn && r.Y <= readingTop && r.Y+r.H > readingTop {
							rowAtTop = max(it.index, rowAtTop)
						}
					})
				} else {
					a.workingTailView(prose)
				}
			})
		})
		a.list = transcript
		// The app owns following: the list is told to show its end while the
		// person is there, and to hold its place while they are not. A list
		// that follows by itself counts its bottom inset as the end, so a
		// view inside that inset would never stop following.
		// A conversation that follows shows its end when its rows arrive;
		// a saved reading position moves it back once the rows hold it.
		if a.following.Peek() {
			transcript.FollowEnd()
			transcript.FollowAnimation(ui.Smooth)
		}
		ui.Watch(func() int { return len(a.transcriptFeed.Get()) }, func(_, _ int) {
			if a.following.Peek() {
				transcript.FollowEnd()
			} else {
				transcript.HoldPlace()
			}
		})
		transcript.Key("transcript").Style(style.Grow(1),
			style.Padding(func() style.Edges {
				return style.Edges{Top: Space16 + listInset, Right: transcriptPad, Bottom: Space16 + a.composerOverlayHeight.Get(), Left: transcriptPad}
			}), style.Gap(0), style.Justify(style.Start))
		transcript.TrackScroll(a.transcriptScroll)
		// Reading history keeps the row at the top of the view where it is
		// as the rows around it are measured and grow; following the end
		// holds nothing.
		transcript.HoldRow(func() (int, float32, bool) {
			if a.following.Peek() {
				return 0, 0, false
			}
			first, _ := transcript.Visible()
			return first, 0, true
		})
		if a.hasPendingScroll {
			a.hasPendingScroll = false
			transcript.HoldPlace()
			transcript.ScrollTo(a.pendingScroll, style.Start)
		}
		if trackTurn {
			transcript.Draw(func(_ *ui.Painter, r ui.Rect) {
				readingTop, rowAtTop = r.Y+Space16+listInset+1, 0
				targetFound = false
			}).DrawOver(func(_ *ui.Painter, viewport ui.Rect) {
				evs, _ := a.transcriptRows()
				targetRow := turnRow(a.turnJump.id, evs)
				if a.turnGlide.active && targetRow >= 0 {
					a.advanceTurnGlide(targetRow, viewport, targetY, targetFound, Space16+listInset)
				}
				if rowAtTop != a.turnAtTop {
					a.turnAtTop = rowAtTop
				}
				if jump := &a.turnJump; jump.id != "" && !jump.ready && !a.turnGlide.active {
					jump.first, jump.last = a.list.Visible()
					jump.ready = true
				}
			})
		}
		if a.bodyFocus.Peek() || a.bodyFocused.Peek() {
			transcript.Focusable().Label(S("transcript.body"))
			if a.bodyFocus.Peek() {
				// Asked for before the view was made: taken as it is.
				transcript.AutoFocus()
			}
		}
		// The keyboard is handed over when the request is made: the view is
		// not remade for it, so a watch on the request does the focusing.
		ui.Watch(func() bool { return a.bodyFocus.Get() }, func(focus, _ bool) {
			if !focus || !transcript.Valid() {
				return
			}
			transcript.Focusable().Label(S("transcript.body"))
			transcript.Focus()
			a.bodyFocus.Set(false)
			a.bodyFocused.Set(true)
		})
		// What the offset means: the restore aim, following, and loading an
		// earlier page.
		ui.Watch(func() int { return len(a.transcript.Get()) }, func(_, _ int) {
			a.restorePendingReading(a.selected.Peek())
		})
		ui.Watch(func() [2]float32 {
			return [2]float32{a.transcriptScroll.Y(), a.transcriptScroll.MaxY()}
		}, func(n, o [2]float32) {
			// Rows measured under a reader move the offset by a few points
			// without moving what they read. That is not a scroll.
			if !a.following.Peek() && o[1] != n[1] && n[0] > o[0] && n[0]-o[0] <= 8 {
				a.transcriptScroll.ScrollTo(0, o[0])
			}
			a.settleReadingRow()
			a.syncTranscriptFollowState()
			a.maybeLoadOlderTranscript()
		})
	})
}

// transcriptBanners is the state pane, or the error and loading lines above
// the list. It follows rev, so it changes with the load it describes without
// remaking the list.
func (a *App) transcriptBanners() {
	evs, live := a.transcriptRows()
	hasPreview := live >= 0
	count := len(evs)
	if a.loading.Get() && count == 0 && !hasPreview {
		a.statePane(stateSpec{spinner: true, title: S("state.loadingTitle"), body: S("state.loadingBody")})
		return
	}
	if a.loadErr.Get() != nil && count == 0 && !hasPreview {
		a.errorPane(a.loadErr.Get())
		return
	}
	if !a.hasSel.Get() {
		if spec, ok := a.emptySpec(); ok {
			a.statePane(spec)
			return
		}
		a.statePane(stateSpec{mark: "nest", title: S("session.noneSelected"), body: S("session.noneHint"), actions: func() {
			a.primaryButton(S("session.openFirst")).Disabled(len(a.client.Sessions()) == 0).OnClick(func() {
				a.selectFirst()
			})
		}})
		return
	}
	if count == 0 {
		body := S("state.emptyBody")
		if !a.connected(a.selected.Get()) {
			body = S("composer.offlineHint")
		} else if !a.capsOf(a.selected.Get()).Has(core.CapSend) {
			body = S("state.emptyReadonlyBody")
		}
		a.statePane(stateSpec{mark: "nest", title: S("state.emptyTitle"), body: body})
		return
	}
	if a.loadErr.Get() != nil {
		ui.Text(a.historyErrorText(a.loadErr.Get())).Style(style.FontSize(11), style.TextColor(a.pal.Blocked), style.Padding(Space8, Space24))
	}
	if a.loading.Get() {
		ui.Text(S("state.loadingTitle")).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.Padding(Space8, Space24))
	}
	a.transcriptHistoryControls()
}

// rowStreaming reports whether the last event is an assistant reply still
// arriving.
func rowStreaming(evs []core.Event) bool {
	if n := len(evs); n > 0 {
		last := evs[n-1]
		return last.Kind == core.EventMessage && last.Role == core.RoleAssistant && last.Streaming
	}
	return false
}

// turnRow is the index of the event a turn jump targets.
func turnRow(id string, evs []core.Event) int {
	if id == "" {
		return -1
	}
	for i, ev := range evs {
		if ev.ID == id {
			return i
		}
	}
	return -1
}

func (a *App) syncTranscriptFollowState() {
	if a.list == nil {
		return
	}
	if a.transcriptScroll.MaxY() <= Space32 {
		// Nothing to scroll: there is no position to keep or to return to.
		return
	}
	maxY, y := a.transcriptScroll.MaxY(), a.transcriptScroll.Y()
	atEnd := maxY-y <= FollowSlack
	if atEnd != a.following.Get() {
		a.following.Set(atEnd)
	}
	// Being within the slack counts as being at the end: show it, so the
	// last few points of inset do not leave the view short of its end.
	if atEnd && maxY-y > 0 {
		a.list.ScrollToEnd()
	}
}

func (a *App) maybeLoadOlderTranscript() {
	if !a.transcriptMore.Get() || a.transcriptOlder.Get() || a.loading.Get() || a.loadErr.Get() != nil || !a.hasSel.Get() || a.terminalOnly() {
		return
	}
	if _, isRoom := core.RoomIDOf(a.selected.Get()); isRoom {
		return
	}
	if a.transcriptScroll.MaxY() <= 0 || a.transcriptScroll.Y() > Space32 {
		return
	}
	a.loadOlderTranscript()
}
func (a *App) transcriptHistoryControls() {
	if _, isRoom := core.RoomIDOf(a.selected.Get()); isRoom {
		if a.transcriptMore.Get() {
			ui.Row().Style(style.Width(a.proseWidth()), style.AlignSelf(style.Center), style.Padding(Space4, transcriptPad)).Children(func() {
				ui.Text(S("rooms.truncated")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			})
		}
		return
	}
	showLoadEarlier := a.transcriptMore.Get() && inventoryOf(a.sourceOf(a.selected.Get().Source).Kind) != inventoryHerdr
	if !showLoadEarlier && a.loadErr.Get() == nil {
		return
	}
	ui.Row().Style(style.Width(a.proseWidth()), style.AlignSelf(style.Center), style.Padding(Space4, transcriptPad), style.Gap(Space8)).Children(func() {
		if a.transcriptMore.Peek() {
			label := S("history.loadEarlier")
			if a.transcriptOlder.Peek() {
				label = S("history.loadingEarlier")
			} else if !showLoadEarlier {
				label = S("action.retry")
			}
			button := a.button(label).Disabled(a.transcriptOlder.Peek())
			button.OnClick(func() {
				a.loadOlderTranscript()
			})
		}
		if a.loadErr.Peek() != nil {
			ui.Text(S("history.loadFailed")).Style(style.FontSize(11), style.TextColor(a.pal.Blocked))
		}
	})
}
func (a *App) workingTailView(w float32) {
	ui.Column().Style(style.Width(w), style.Padding(Space16, 0, 0, 0)).Children(func() {
		a.transcriptActivity(S("event.processing"))
	})
}

const readingWidth = 720

func (a *App) contentDisclosureMenuLabel() string {
	if a.contentMode > 0 {
		return S("header.foldAll")
	}
	return S("header.unfoldAll")
}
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

const transcriptPad = Space16

func (a *App) proseWidth() float32 {
	c := ui.Current()
	w, _ := windowSize(c)
	if wide() {
		w -= a.sidebarWidth
	}
	avail := max(0, w-2*transcriptPad)
	if a.settings.Get().WideChat {
		return avail
	}
	return min(readingWidth, avail)
}

func prevEvent(evs []core.Event, i int) core.Event {
	if i <= 0 {
		return core.Event{}
	}
	return evs[i-1]
}
func sameRun(prev, e core.Event) bool {
	if prev.ID == "" || side(prev) != side(e) {
		return false
	}
	if prev.Speaker != e.Speaker {
		return false
	}
	if e.At.IsZero() || prev.At.IsZero() {
		return true
	}
	previous, current := prev.At.Local(), e.At.Local()
	return current.Year() == previous.Year() && current.YearDay() == previous.YearDay() && e.At.Sub(prev.At) < 10*time.Minute
}
func side(e core.Event) core.Role {
	if e.Role == core.RoleUser {
		return core.RoleUser
	}
	return core.RoleAssistant
}
func (a *App) eventRow(e core.Event, prev core.Event, w float32) {
	c := ui.Current()
	grouped := sameRun(prev, e)
	gap := Space24
	if prev.ID == "" {
		gap = 0
	} else if grouped {
		gap = Space12
		if (prev.Kind == core.EventTool || prev.Kind == core.EventThinking) && (e.Kind == core.EventTool || e.Kind == core.EventThinking) {
			gap = Space4
		}
	}
	if view.IsBubble(e) {
		bubble := ui.Column().Style(style.Width(w), style.Padding(gap, 0, 0, 0), style.Gap(Space4))
		if e.ID == localSentID && !ui.Untrack(c.Preferences).ReduceMotion {
			bubble = enterPose(bubble, style.Transform{Scale: .94, Y: 8}, ui.Animation{Duration: MotionQuick})
		}
		bubble.Children(func() {
			ui.Row().Style(style.Justify(style.End)).Children(func() {
				ui.Column().Style(style.MaxWidth(w*.90), style.MinWidth(0), style.Padding(Space12, Space16), style.Radius(RadiusCard), style.Background(a.pal.Bubble)).Children(func() {
					a.transcriptMarkdown(e)
				})
			})
			if !grouped {
				ui.Row().Style(style.Justify(style.End), style.Gap(Space8), style.Align(style.Center)).PassThrough(true).Children(func() {
					a.eventTime(e)
				})
			}
		})
		return
	}
	ui.Column().Style(style.Width(w), style.Padding(gap, 0, 0, 0), style.Gap(Space8)).Children(func() {
		if !grouped && e.Kind != core.EventTool {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).PassThrough(true).Children(func() {
				a.eventTime(e)
				ui.Spacer()
			})
		}
		switch e.Kind {
		case core.EventTool, core.EventThinking:
			a.foldedRow(e, w)
		case core.EventError:
			a.diagnosticView(e.Text, longDiagnostic(e.Text))
		case core.EventNotice:
			if commandFailure(e.Text) {
				a.diagnosticView(e.Text, longDiagnostic(e.Text))
			} else {
				ui.Text(e.Text).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
			}
		case core.EventScreen:
			a.screenView(e)
		default:
			if e.Kind == core.EventMessage && e.Role == core.RoleAssistant {
				if e.Speaker != "" {
					ui.Text(e.Speaker).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.TextColor(a.pal.Text2), style.MaxLines(1))
				}
				a.transcriptMarkdown(e)
				a.eventTokens(e)
				return
			}
			if e.Role == core.RoleUser {
				if !a.searchRichText(e.Text, 14, a.pal.Text) {
					ui.Text(e.Text).Style(style.FontSize(14), style.TextColor(a.pal.Text)).Selectable()
				}
			} else if !a.searchRichText(e.Text, 13, a.pal.Text2) {
				ui.Text(e.Text).Style(style.FontSize(13), style.TextColor(a.pal.Text2)).Selectable()
			}
		}
		a.eventTokens(e)
	})
}
func (a *App) transcriptMarkdown(e core.Event) {
	opts := &a.md
	if e.Role == core.RoleAssistant {
		opts = &a.replyMarkdown
		opts.WrapCode = a.md.WrapCode
	}
	source := e.Text
	if highlighted := a.highlightMarkdown(e.ID, e.Text); highlighted != e.Text {
		source = highlighted
	}
	markdown.Stream(source, !e.Streaming, opts)
}
func (a *App) eventTime(e core.Event) {
	if t := view.Clock(e.At); t != "" {
		ui.Text(t).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3)).Tooltip(e.At.Local().Format(time.DateTime))
	}
}
func (a *App) eventTokens(e core.Event) {
	if e.Tokens == nil {
		return
	}
	in, out := e.Tokens.In, e.Tokens.Out
	if in == 0 && out == 0 {
		return
	}
	exact := fmt.Sprintf(S("event.tokensExact"), view.TokensExact(in), view.TokensExact(out))
	ui.Textf("%s ↑ %s ↓", view.Tokens(in), view.Tokens(out)).Style(style.FontSize(10), style.TextColor(a.pal.Text3.Alpha(.75))).Tooltip(exact).Unselectable()
}
func (a *App) foldedRow(e core.Event, w float32) {
	open := a.contentDisclosureOpen(e.ID)
	label, text := view.EventHeading(e), e.Text
	if e.ChildID != "" && e.Tool == "" {
		label = e.Title
		if label == "" {
			label = S("event.subagent")
		}
		child := core.SessionKey{Source: a.selected.Peek().Source, ID: e.ChildID}
		if session, ok := a.client.Session(child); ok && session.ParentID == a.selected.Peek().ID {
			a.button(label).Label(S("event.subagent") + " · " + label).OnClick(func() {
				a.open(child)
			})
			return
		}
	}
	if e.Output != "" {
		if text != "" {
			text += "\n\n" + S("event.output") + "\n"
		}
		text += e.Output
	}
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
	ui.Row().Style(style.Width(w), style.Gap(Space4), style.Align(style.Center)).PassThrough(true).Children(func() {
		row := ui.Row().Style(style.Width(maxf(0, w-30)), style.Padding(Space8, Space12), style.Radius(RadiusControl), style.Gap(Space8), style.Align(style.Center), style.MinHeight(a.tapMin())).Focusable().Role(ui.RoleButton).Label(label)
		row.Children(func() {
			name := "chevron-right"
			if open {
				name = "chevron-down"
			}
			ui.Icon(icon(name)).Style(style.Width(9), style.Height(9), style.TextColor(a.pal.Text3))
			if toolName != "" {
				ui.Icon(icon("tool")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3)).Tooltip(toolName).Label(toolName)
			}
			if !a.searchRichText(label, 12, a.pal.Text2) {
				ui.Text(label).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(1))
			}
		})
		row.OnClick(func() {
			a.contentMode = 0
			if a.folded == nil {
				a.folded = map[string]bool{}
			}
			a.folded[e.ID] = !open
			a.list.HoldPlace()
			a.refresh()
		})
	})
	if open {
		ui.Column().Style(style.Padding(0, Space12), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motion(MotionQuick)}, Colors: true}), style.Enter(style.Opacity(0), style.Y(8))).Children(func() {
			for _, q := range e.Questions {
				ui.Text(q.Question).Style(style.FontSize(13), style.TextColor(a.pal.Text))
				if len(q.Options) > 0 {
					ui.Text(strings.Join(q.Options, " · ")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
				}
			}
			if e.ChildID != "" {
				child := core.SessionKey{Source: a.selected.Peek().Source, ID: e.ChildID}
				if session, ok := a.client.Session(child); ok && session.ParentID == a.selected.Peek().ID {
					a.button(S("event.subagent") + " · " + session.Title).OnClick(func() {
						a.open(child)
					})
				}
			}
			ui.Column().Style(style.Radius(RadiusControl), style.Background(a.pal.Code)).Children(func() {
				ui.Row().Style(style.Padding(Space4, Space12), style.Gap(Space8), style.Align(style.Center)).Children(func() {
					ui.Textf(S("event.lines"), strings.Count(text, "\n")+1).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
					ui.Spacer()
					if e.Truncated && a.capsOf(a.selected.Peek()).Has(core.CapExpand) {
						a.button(S("event.expand")).Style(style.FontSize(11)).Disabled(!a.connected(a.selected.Peek())).OnClick(func() {
							a.expand(e)
						})
					}
					iconSquare("copy", S("action.copy"), a.tapSize(24)).OnClick(func() {
						a.copyText(text)
					})
				})
				ui.ScrollView().Style(style.MaxHeight(320), style.Padding(Space8, Space12, Space12, Space12)).Children(func() {
					if !a.searchRichText(text, 12, a.pal.Text2) {
						st := []style.Attr{style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.5)}
						if e.Kind == core.EventTool {
							st = append(st, style.Font(MonoCode))
						}
						ui.Text(text).Style(st...).Selectable()
					}
				})
			})
		})
	}
}
func (a *App) expand(e core.Event) {
	k, cl := a.selected.Get(), a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		body, err := cl.Expand(ctx, k, e.ID)
		a.update(func() {
			if a.client != cl || !a.hasSel.Get() || a.selected.Get() != k {
				return
			}
			if err != nil {
				a.toastErr(err.Error())
				return
			}
			for i := range a.transcript.Get() {
				if a.transcript.Get()[i].ID == e.ID {
					events := slices.Clone(a.transcript.Get())
					events[i].Text = body
					events[i].Truncated = false
					a.transcript.Set(events)
					break
				}
			}
		})
	}()
}
func (a *App) transcriptActivity(label string) {
	c := ui.Current()
	still := ui.Untrack(c.Preferences).ReduceMotion
	muted, accent := a.pal.Text3.Alpha(.68), a.pal.AccentText
	ui.Row().Role(ui.RoleStatus).Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(22), style.Height(Space16), style.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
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
		ui.Text(label).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
	})
}
func motion(d time.Duration) time.Duration {
	c := ui.Current()
	return motionFor(ui.Untrack(c.Preferences), d)
}
func motionFor(p ui.Preferences, d time.Duration) time.Duration {
	if p.ReduceMotion {
		return -1
	}
	return d
}
func colourTransition() *ui.Transition {
	return &ui.Transition{Animation: ui.Animation{Duration: motion(MotionDuration)}, Colors: true}
}

type stateSpec struct {
	mark    string
	spinner bool
	title   string
	body    string
	actions func()
}

func (a *App) statePane(spec stateSpec) {
	c := ui.Current()
	ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space12), style.Padding(Space24)).Children(func() {
		if spec.spinner {
			ui.Spinner()
		} else if spec.mark != "" {
			ui.Icon(icon(spec.mark)).Style(style.Width(32), style.Height(32), style.TextColor(a.pal.Text3))
		}
		if spec.title != "" {
			w, _ := windowSize(c)
			size := FontSubhead
			switch {
			case w >= 1100:
				size = FontDisplay
			case wide():
				size = FontHeading
			case w >= 760:
				size = FontTitle
			}
			ui.Text(spec.title).Style(style.Font(SerifDisplay), style.FontSize(size), style.FontWeight(600), style.LetterSpacing(Tracking(size)), style.TextColor(a.pal.Text), style.MaxWidth(420), style.TextAlign(style.Center))
		}
		if spec.body != "" {
			ui.Text(spec.body).Style(style.FontSize(13), style.TextColor(a.pal.Text3), style.MaxWidth(420), style.TextAlign(style.Center), style.LineHeight(1.6))
		}
		if spec.actions != nil {
			ui.Row().Style(style.Gap(Space8), style.Justify(style.Center)).Children(spec.actions)
		}
	})
}
func (a *App) errorPane(err error) {
	body := a.historyErrorText(err)
	a.statePane(stateSpec{mark: "alert", title: S("error.title"), body: body, actions: func() {
		a.primaryButton(S("conn.retry")).Disabled(a.sourceRetrying[a.selected.Get().Source]).OnClick(func() {
			if !a.connected(a.selected.Get()) {
				a.retrySource(a.selected.Get().Source)
			} else {
				a.loading.Set(true)
				a.loadErr.Set(nil)
				a.load(a.selected.Get())
			}
		})
		a.button(S("header.settings")).OnClick(func() {
			a.openSourceSettings(a.selected.Get().Source)
		})
	}})
}
func (a *App) turnRunning() bool {
	s, ok := a.session()
	return ok && s.Status == core.StatusWorking
}
func (a *App) toastLayer(bottom func() float32) {
	c := ui.Current()
	ts := a.liveToasts()
	if len(ts) == 0 {
		return
	}
	ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(bottom), style.ZIndex(3), style.Align(style.Center), style.Gap(Space8)).IgnoreInput(true).Children(func() {
		for _, t := range ts {
			col := a.pal.Text2
			if t.err {
				col = a.pal.Blocked
			}
			w, _ := windowSize(c)
			a.floatingSurface(ui.Row().Style(style.MaxWidth(min(520, w-2*Space16)), style.Padding(Space8, Space16), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusPill)), a.pal.glassSurface(.78, .74)).Children(func() {
				if t.err {
					ui.Icon(icon("alert")).Style(style.Width(Space16), style.Height(Space16), style.TextColor(col), style.NoShrink(true))
				}
				ui.Text(t.text).Style(style.FontSize(12), style.TextColor(col), style.MinWidth(0), style.Shrink(1))
			})
		}
	})
}
func (a *App) screenView(e core.Event) {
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
	ui.Row().Style(style.Gap(Space4), style.Align(style.Center)).PassThrough(true).Children(func() {
		row := ui.Row().Style(style.Padding(Space8, Space12), style.Radius(RadiusControl), style.Gap(Space8), style.Align(style.Center), style.MinHeight(a.tapMin())).Focusable().Role(ui.RoleButton).Label(label)
		row.Children(func() {
			name := "chevron-right"
			if open || !collapsible {
				name = "chevron-down"
			}
			ui.Icon(icon(name)).Style(style.Width(9), style.Height(9), style.TextColor(a.pal.Text3))
			ui.Text(label).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(1))
		})
		if collapsible {
			row.OnClick(func() {
				a.contentMode = 0
				if a.folded == nil {
					a.folded = map[string]bool{}
				}
				a.folded[e.ID] = !open
				if a.list != nil {
					a.list.HoldPlace()
				}
				a.refresh()
			})
		}
	})
	if collapsible && !open {
		return
	}
	ui.Column().Style(style.Radius(RadiusCard), style.Background(a.pal.Code), style.Overflow(style.Clip)).Children(func() {
		ui.Row().Style(style.Padding(Space4, Space12), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			ui.Text(S("event.screenSource")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			ui.Spacer()
			iconSquare("copy", S("action.copy"), a.tapSize(24)).OnClick(func() {
				a.copyText(text)
			})
		})
		ui.ScrollView().Style(style.MaxHeight(320), style.Padding(Space8, Space12, Space12, Space12)).Children(func() {
			ui.Text(text).Style(style.Font(MonoCode), style.FontSize(12), style.LineHeight(1.45), style.TextColor(a.pal.Text2)).Selectable()
		})
	})
}
