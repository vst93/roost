package app

import (
	"cmp"
	"context"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/vst93/roost/internal/adapter/history"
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
	// The look is part of the key because the page's texts and colours are
	// worked out as it is made: a language or theme switch has to remake it
	// for them to change.
	theme string
	lang  string
}

// navKey is what a rebuild of the whole page depends on: which screen, which
// session is read, whether a terminal shows, and the window's room.
type composerKey struct {
	key  core.SessionKey
	asks int
	// wide is the reading width: the composer is as wide as the prose it
	// answers, and a switch of it remakes this column.
	wide bool
	// enterSends swaps Enter and the submit chord, so the editor's keyboard
	// hint and its mobile return key follow the setting.
	enterSends bool
}

type navKey struct {
	Screen   Screen
	Sel      core.SessionKey
	HasSel   bool
	WideChat bool
	Theme    string
	Lang     string
	Width    int
	SafeTop  float32
	TitleBar ui.TitleBar
}

// pageSelection is the selection the page is built for. Every pane of an open
// split screen shares one page: focusing another pane changes the selection and
// the header or sidebar binding, not the layout the window draws. Without this
// the whole page was remade on each pane switch and the window flashed.
func (a *App) pageSelection() core.SessionKey {
	sel := a.selected.Get()
	if a.term != nil && a.term.original && a.deckActive() &&
		(a.termLayout.Workspace != "" || a.termLayout.Tab != "") {
		return core.SessionKey{
			Source: sel.Source,
			ID:     "\x00screen:" + a.termLayout.Workspace + ":" + a.termLayout.Tab,
		}
	}
	return sel
}

func (a *App) View() {
	c := ui.Current()
	// The context the view is made in: notices are posted to it, so their
	// work runs at the start of a frame on the UI side.
	a.viewCtx.Store(c)
	// A hidden window keeps its push streams, but slows periodic remote polls.
	// Showing it again refreshes connected sources at once.
	wasHidden := c.WindowHidden().Peek()
	ui.Watch(func() bool { return c.WindowHidden().Get() }, func(hidden, _ bool) {
		if hidden == wasHidden {
			return
		}
		wasHidden = hidden
		if a.client != nil {
			a.client.SetBackground(hidden)
		}
		if !hidden {
			a.ResumeConnections()
		}
	})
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
	a.mountTooltipHost()
	a.toastViewport()
	// The view builds once. The screen switch decides once which page is built;
	// each page's chrome follows rev, and the transcript and sidebar lists
	// follow their item signals without being remade.
	// The key reads the window's size through a reader taken while the view is
	// being made: a rerun of the key can happen between frames, where
	// ui.Current has no window.
	size := c.Size()
	safeArea := c.SafeArea()
	titleBar := c.TitleBar()
	ui.DynamicOn(func() navKey {
		// The key is re-evaluated on every revision: a plain switch such as
		// termOpen decides the layout, and remakes the page only when the key
		// itself changes.
		a.rev.Get()
		sz := size.Get()
		return navKey{
			Screen:   a.screen.Get(),
			Sel:      a.pageSelection(),
			HasSel:   a.hasSel.Get(),
			WideChat: a.settings.Get().WideChat,
			Theme:    a.settings.Get().Theme,
			Lang:     a.settings.Get().Lang,
			Width:    int(sz.Width),
			SafeTop:  safeArea.Get().Top,
			TitleBar: titleBar.Get(),
		}
	}, func(k navKey) {
		// A theme or language switch changes the page's own colours and
		// words, so the page is rebuilt and the window's theme is applied
		// to the tree that replaces it.
		a.wideLayout = k.Width >= narrowWidth
		if k.Width > 0 {
			a.sidebarWidth = clampSidebarWidth(a.sidebarWidthPeek(), float32(k.Width))
		}
		c.SetTheme(a.theme)
		c.Root().Style(style.Background(a.pal.conversationCanvas()))
		if a.screen.Peek() == ScreenTasks && a.phone() {
			a.tasksPageView()
			a.overlays()
			a.previewLayer()
			return
		}
		if a.screen.Peek() == ScreenSettings {
			// The settings page remakes only when the page or section changes:
			// its controls hold their own state, and remaking on every saved
			// setting lost the press that made it.
			ui.DynamicOn(func() settingsKey {
				a.rev.Get()
				// The page is not part of the key: what it shows is chosen by
				// bindings inside the page, so switching a page does not remake
				// the settings view and lose the source form's editing state.
				// Whether the sources are shown and which page is on are
				// bindings inside the page, not parts of its key: the form's
				// editors keep their history as the panes slide over.
				s := a.settings.Get()
				return settingsKey{section: a.settingsSection, theme: s.Theme, lang: s.Lang}
			}, func(settingsKey) {
				// The look is applied as this page is made, since a switch of
				// it remakes the page and nothing else: the window's theme and
				// the background behind the page follow it.
				c.SetTheme(a.theme)
				c.Root().Style(style.Background(a.pal.conversationCanvas()))
				a.settingsView()
			})
			a.overlays()
			a.previewLayer()
			return
		}
		if wide() {
			a.splitView()
		} else {
			a.narrowView()
		}
		a.overlays()
		a.previewLayer()
	})
}

// overlays draws every dialog over the page. Each layer follows its own open
// state and content key, so a dialog that opens late appears without polling
// or streaming remaking the controls of the dialog that is already open.
func (a *App) overlays() {
	a.chatChangesView()
	a.queueDetailView()
	a.renameView()
	a.requestsView()
	a.localRecoveryView()
	a.queuesView()
	a.shortcutHelpView()
	a.herdrGuideView()
	a.mobileDrawerOverlay()
	a.mobileDeckStageOverlay()
	if !a.phone() {
		a.tasksWindowView()
		a.tasksFormDialog()
	}
	a.taskDuplicateOverlay()
	// The close confirmation is keyed by what it asks rather than remade
	// with every revision: polling and streaming underneath keep moving the
	// revision, and a layer remade under them replays its arrival pose each
	// time, which reads as the dialog shaking in place. It draws last so a
	// confirmation opened from the floating Tasks window is above it.
	a.confirmOverlay()
}

func (a *App) overlaySurface(panel ui.Element) ui.Element {
	if w, _ := windowSize(); w > 0 {
		panel = a.sheetPanel(panel, w)
	}
	out := a.floatingSurface(panel, a.pal.glassSurface(.78, .74))
	if a.phone() {
		// A short grabber marks the bottom sheet as a sheet; it sits in the
		// panel's top padding and never takes input.
		ink := a.pal.Text3.Alpha(.55)
		out.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if r.H < 96 {
				return
			}
			p.FillRadii(ui.Rect{X: r.X + r.W/2 - 18, Y: r.Y + 7, W: 36, H: 4}, [4]float32{2, 2, 2, 2}, ink)
		})
	}
	return out
}

// fieldLook is the surface every form field wears, whether it sits in a
// dialog, an answer card or a settings sheet: the theme's field fill and rim
// with the card radius, so a text field never looks like a bare default box.
func (a *App) fieldLook() []style.Attr {
	return []style.Attr{
		style.BorderWidth(1), style.BorderColor(a.pal.fieldRim()),
		style.Background(a.pal.fieldFill()), style.Radius(RadiusCard),
	}
}

// formInput is a single-line field with the shared form surface. Callers add
// layout (Grow, MinHeight, Width) after it.
func (a *App) formInput(value *ui.Signal[string]) *ui.TextInputElement {
	in := a.textInput(value)
	attrs := append(a.fieldLook(), style.Height(TouchTarget), style.Padding(0, Space12), style.FontSize(FontInput))
	in.Element = in.Element.Style(attrs...)
	return in
}

// formTextArea is a multi-line field with the shared form surface. It starts
// with a fixed default height so a short viewport never squeezes it; a
// caller's own Lines still chooses how many lines it shows and grows through.
func (a *App) formTextArea(in *ui.TextAreaElement) *ui.TextAreaElement {
	attrs := append(a.fieldLook(), style.Padding(Space8, Space12), style.FontSize(FontInput), style.FixedLineHeight(21), style.NoShrink(true))
	in.Element = in.Element.Style(attrs...)
	in.Lines(3, 3)
	return in
}

func (a *App) dialogInput(value *ui.Signal[string]) *ui.TextInputElement {
	in := a.formInput(value)
	if a.phone() {
		in.Element = in.Element.Style(style.MinHeight(TouchTarget))
	}
	return in
}
func (a *App) panelSearch(row ui.Element, value *ui.Signal[string], label, placeholder string) *ui.TextInputElement {
	var field *ui.TextInputElement
	row.Style(style.MinWidth(0), style.Gap(Space8), style.Padding(0, Space12), style.Align(style.Center))
	focused := a.glassSearchRow(row, RadiusPill)
	row.Children(func() {
		ui.Icon(icon("search")).Style(style.Width(15), style.Height(15), style.NoShrink(true), style.TextColor(func() style.Color {
			if focused.Get() {
				return a.pal.AccentText
			}
			return a.pal.Text2
		}))
		field = a.textInput(value)
		field.Placeholder(placeholder).Label(label)
		field.Element = field.Element.Style(style.Height(TouchTarget), style.FontSize(FontInput), style.Padding(0), style.Grow(1), style.MinWidth(0), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Background(style.Transparent))
		field.OnFocus(focused.Set)
	})
	return field
}
func (a *App) overlayBack() ui.Element { return a.overlayBackWith(true) }

// overlayBackWith is a modal backdrop over the whole window. The blur reads
// what is underneath, so a large panel that leaves little of it visible skips
// it (see overlayBackBlur).
func (a *App) overlayBackWith(modal bool) ui.Element { return a.overlayBackBlur(modal, true) }

// overlayBackBlur is the shared backdrop: a scrim, optionally blurring what
// is behind it. Box shadows and strong blur over a large area are what made
// the big Tasks window stutter, so it draws without the material.
func (a *App) overlayBackBlur(modal, blur bool) ui.Element {
	c := ui.Current()
	back := ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
	if modal {
		back.Modal()
	}
	scrim, blurR := style.RGBA(0, 0, 0, .32), OverlayBlur
	if a.pal.isLight() {
		scrim, blurR = style.RGBA(255, 255, 255, .22), Space16
	}
	if blur && !ui.Untrack(c.Preferences).ReduceTransparency {
		back.Material(glass.Blur{Radius: blurR})
	}
	back.Children(func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Background(scrim)).IgnoreInput(true)
	})
	if a.phone() {
		back.Style(style.Justify(style.End), style.Align(style.Stretch))
	} else {
		back.Style(style.Align(style.Center), style.Justify(style.Center))
	}
	// The arrival belongs to the layer's own root: a panel under it is made
	// with the layer, and never counts as coming in.
	if !ui.Untrack(c.Preferences).ReduceMotion {
		if a.phone() {
			// A phone sheet rises from the bottom edge rather than growing from
			// the middle of the screen.
			back = sheetUp(back, 24, ui.Animation{Duration: MotionOverlay, Ease: ui.EaseOut})
		} else {
			back = enterPose(back, style.Transform{Scale: 1 - OverlayScale}, ui.Animation{Duration: MotionOverlay})
		}
	}
	return back
}
func (a *App) sheetPanel(panel ui.Element, width float32) ui.Element {
	if a.phone() {
		return panel.Style(style.Width(width), style.Radius(RadiusPanel, RadiusPanel, 0, 0))
	}
	return panel.Style(style.Radius(RadiusPanel))
}

const narrowWidth = 880

func wide() bool {
	w, _ := windowSize()
	return w >= narrowWidth
}
func (a *App) splitView() {
	c := ui.Current()
	bar := c.TitleBar().Peek()
	w, _ := windowSize()
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		a.sidebar(bar)
		ui.Column().Style(style.Grow(1), style.Height(style.Fill)).Children(func() {
			a.conversationPane(bar)
		})
		a.sidebarResizeHandle(w)
		a.sidebarResizeGuide(w, bar)
	})
}
func (a *App) narrowView() {
	c := ui.Current()
	bar := c.TitleBar().Peek()
	showConversation := a.hasSel.Peek() || a.termOpen.Peek()
	pane := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
	pane.Children(func() {
		ui.Column().Style(style.Grow(1)).Children(func() {
			if !showConversation {
				a.sidebar(bar)
				return
			}
			a.conversationPane(bar)
		})
	})
	if a.phone() && !ui.Untrack(c.Preferences).ReduceMotion && a.narrowPageSet && showConversation != a.narrowPageConv {
		// Moving between the list and a conversation fades the new page in;
		// the controls stay put so a fast tap is not chasing a moving target.
		pane = fadePageIn(pane, ui.Animation{Duration: MotionOverlay, Ease: ui.EaseOut})
	}
	a.narrowPageSet, a.narrowPageConv = true, showConversation
	if a.phone() {
		a.swipeBack(pane)
	}
}
func (a *App) swipeBack(pane ui.Element) {
	if !a.hasSel.Peek() && !a.termOpen.Peek() {
		a.swipe = swipeState{}
		return
	}
	w, _ := windowSize()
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
					a.openMobileDrawer()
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

// tapHaptic and impactHaptic give phone actions the light tick the native
// controls use. Desktops have no haptic engine; the calls are no-ops there and
// only run on the phone layout.
func (a *App) tapHaptic() {
	if a.phone() {
		mygo.Haptics.Selection()
	}
}
func (a *App) impactHaptic() {
	if a.phone() {
		mygo.Haptics.Light()
	}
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
	b = b.Style(style.Pressed(style.Scale(.97)), ui.Animate(colourTransition()))
	return b.FocusRing(true)
}
func (a *App) glassSegmented(selected *ui.Signal[int], onChange func(int), badge func(int) (int, bool), labels ...string) ui.Element {
	return a.glassSegmentedDisabled(nil, selected, onChange, badge, labels...)
}

// glassSegmentedDisabled is glassSegmented with a per-segment disabled check:
// a disabled segment stays visible but takes no click or focus.
func (a *App) glassSegmentedDisabled(disabled func(int) bool, selected *ui.Signal[int], onChange func(int), badge func(int) (int, bool), labels ...string) ui.Element {
	if len(labels) == 0 {
		return ui.Element{}
	}
	parts := ui.SegmentedBase(selected)
	if onChange != nil {
		// Watch also applies on mount. Rebuilding the control must not
		// dispatch another navigation or network request.
		last := selected.Peek()
		ui.Watch(func() int {
			return selected.Get()
		}, func(v, _ int) {
			if v == last {
				return
			}
			last = v
			onChange(v)
		})
	}
	track := a.glassSegmentTrack(parts.Group, selected, len(labels)).Label("Options")
	track.Children(func() {
		for i, label := range // View is the window's whole interface, rebuilt from the state on every frame.
		// Without a window there is no UI thread, so update() queues its callbacks
		// instead of running them on a worker: this is where they run, before the
		// frame reads any of the state they set.
		// Paint an opaque base for the sidebar and translucent controls.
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
		// splitView is the desktop layout: sidebar, transcript, composer.
		// MyGo lays the root out inside the system safe area, including the keyboard.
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
		// The transcript can scroll under the header glass. Terminal has its own body
		// below the same header, while the hidden chat keeps its native editor alive.
		// The transcript, composer and latest button each own a layer. The jump
		// button gets clearance from the measured dock, including any pending cards.
		// Keep the list's trailing space in sync with the laid-out dock.
		// Cancel any in-progress turn scroll before restoring follow mode.
		// A single pane behind the sidebar inventory catches light at its perimeter.
		// The surrounding gutter exposes the shared canvas.
		// The draggable header holds the brand and the active inventory mode.
		// All window-level actions live above the inventory. The list below is
		// deliberately calm: it contains conversations, not another toolbar.
		// The list's plus makes a workspace. It used to make a tab, which
		// left a person who wanted somewhere new to work with a second tab
		// in the workspace they were already in — and no way to make a
		// workspace at all.
		// filterNoMatchNotice is the state a filtered list shows: what the list is, and
		// the one action that brings the rest back. It lives here, with the list, so the
		// sidebar file keeps its filter panel untouched.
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
		// The same explanation and the same way out the empty list draws, in a
		// row: the list is not empty because the room section is above it, and
		// a filter that hides every conversation must still say so and offer
		// the way back.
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
		// The hover wash is the row's own state, a step of the same palette
		// session rows take: an opaque grey on the sidebar's lens reads as a band
		// drawn over the panel, and it did not match the rows it sits above.
		// A section label: small, so it takes the reference's open
		// tracking (0.02em) rather than the display's tight one.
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
		// sessionRow gives the title a full line and keeps secondary information together.
		// A herdr row is drawn the way its own config asks for it, and stops
		// there. The rest of this function is this window's idea of a useful
		// row — a source tag, an agent mark, an age — and a person who
		// configured their sidebar's fields did not ask for those. It is
		// their terminal's list, mirrored.
		// The agent's mark, in every inventory: a history row, a herdr
		// pane and a live conversation are all "what is this running",
		// and the answer is the same kind of fact. An agent this window
		// knows draws its own; one it does not keeps its name, because a
		// generic mark beside a name reads as "we do not know this one"
		// while a wrong logo reads as a fact.
		// The row's trailing marks are drawings. Each one is a single
		// fact about the row — it has a draft, it is pinned, it is a
		// terminal, it is read-only — and as words they were four short
		// grey labels competing with the title for the same 320 points.
		// The word is kept as the accessible name and the tooltip.
		// The state is always drawn, even when it is idle: a column
		// that is sometimes empty and sometimes not moves the title as
		// a turn starts and ends.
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
		// sidebarFooter holds only connection context and the optional demo notice.
		// It never competes with the conversation list for global navigation actions.
		// Only a compact status pocket remains below the inventory. It should read
		// as context for the source, never as another card competing with rows.
		// demoNotice says, once, that what is on screen is sample data.
		// "A preview with sample sessions" when there are none would be a
		// promise the window does not keep.
		// isDemo reports whether the only thing connected is the sample source.
		// connectionLine says, in one short line, whether the sources are reachable.
		// Only the title and actions need glass. Leave the space between them open to
		// the transcript, including pointer and wheel input.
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
		// The agent's mark leads the title: it is the first thing that
		// tells a person which window they are in when several are open,
		// and it costs one small drawing where a word costs a column.
		// The details control is a switch between two views, as the
		// reading width is, so it shows the one it switches to.
		//
		// The ordinary state is a transcript whose tool lines are
		// folded one by one, so the offer is to open them all; once
		// they are all open the offer is to fold them again. The two
		// were the wrong way round, which made the tooltip name the
		// state it was already in rather than the one a click reached.
		// The drawing is the width the transcript has now, and the
		// tooltip says what a click does to it.
		//
		// Both halves were the other way round. The icon showed the
		// view a click would switch to, which reads as "you are in
		// this one" — a control that shows where it leads has to say
		// so, and an icon cannot. The state is what a person is
		// looking at the button to confirm; the action is what they
		// are looking at the tooltip to learn.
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
		// contentDisclosureOpen applies the toolbar's one-shot display mode while
		// keeping each row's ordinary disclosure state intact. New tool/reasoning
		// rows therefore follow the mode too, which is what makes the control useful
		// during a live response.
		// One line, never wrapped: a status pill that broke "needs you" across two
		// lines grew the header taller than its own height and pushed the path
		// underneath out of sight.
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
		// The find bar and error banners come and go above this list. Give
		// the widget (not only its rows) a stable identity before construction.
		// One centred column of reading width: a 1400-point window with the
		// prose pinned to the left edge is what made the transcript read as
		// a demo.
		// A session with no editor still has a body to come back to. It is
		// focusable only while it holds the keyboard, so it never joins the
		// header's control row.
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
		// The herdr transcript loads earlier pages on upward scroll. A fixed
		// button at the top sits behind its floating session title.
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
		// RadiusCard, not RadiusPanel: a message bubble is one to
		// three lines tall, and the panel radius at 20 turns a
		// one-line message into a pill. The card radius keeps the
		// corner soft without swallowing the shape.
		// The clock opens a run, so it is drawn before what it times.
		// A group chat has several voices in one log: the speaker opens
		// the reply, above the text, in the same small grey the clock
		// uses. Without it a person cannot tell who answered, and the
		// pane reads as one agent writing both sides.
		// The person's own message is what a turn is anchored on, and it
		// was drawn in the same quiet ink as a tool line while the reply
		// was not. It takes the body ink and the body size; the reply keeps
		// the reading size, which is what a long answer is read at.
		// transcriptMarkdown uses the same native parser for history and the live
		// excerpt. Stream can render an unfinished fence or inline span in place.
		// eventTime is the small grey clock that opens a run of events.
		// eventTokens is the turn's accounting, when the runtime reported it.
		//
		// It is the quietest thing on the row and the last thing in it: the counts are
		// there to answer "how much did that cost" when someone asks, and a row of six
		// digits is not what a person is reading a reply for. They are abbreviated —
		// 12.4K rather than 12,431 — and the exact number is in the tooltip, which is
		// where a number that wants to be exact belongs.
		// foldedRow is a tool call or a reasoning block: one monospace line, opened by
		// a click into its body.
		// toolName is drawn as a wrench before the row's words, not written into them:
		// a column of tool rows is scanned for what was touched, and the tool's name
		// is the same word on every line of it. It stays in the row's accessible name
		// and its tooltip, so nothing is lost to a screen reader or a hover.
		// The arrow is the affordance, so it is the one thing that answers the
		// pointer; a row of grey glyphs with no change under the cursor reads as
		// inert text.
		// An individual click returns to ordinary per-row disclosure so the
		// toolbar mode never fights a person's next local choice.
		// A tool call's body arrives with a short fade-and-slide rather than a
		// jump: the row is a disclosure, and a disclosure that snaps makes the
		// transcript look like it reflowed by accident. motion() turns this into
		// an instant change when the system asks for less motion.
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
		// Tracking is part of the size: display serif set at exactly the
		// font's spacing reads loose at 40 and cramped at 24, so the
		// reference's -0.01em is applied through Tracking, which derives
		// the DIPs from the point size.
		// errorPane uses structured, credential-safe diagnostics and a read-only retry.
		// turnRunning reports whether the open session is working.
		// toastViewport draws the transient messages in the window's topmost layer.
		// Absolutely positioned, not a row in the flow. As a Fill() column it took
		// part in the layout, so while a toast was on screen the whole window was
		// laid out shorter than its own height and the rest stayed black: the
		// interface visibly jumped whenever a message appeared.
		// screenView draws a terminal screen capture.
		//
		// A pane the runtime cannot name a session file for is read as its screen, and
		// a screen is not prose: it is a fixed-width picture with box drawing, ANSI-era
		// alignment and a status bar. Rendering it as a paragraph is what put the agent
		// TUI's own rules and counters into the middle of a chat. It is shown instead as
		// what it is — a monospace capture in the code surface, folded when it is long,
		// labelled as a screen rather than as something either side said.
		labels {
			segment := parts.Segment().Label(label).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(a.actionSize()), style.Justify(style.Center), style.Align(style.Center), style.Radius(RadiusPill), style.Background(style.Transparent), style.Hover(style.Background(a.pal.Hover.Alpha(.58))))
			segment.FocusRing(true)
			if disabled != nil && disabled(i) {
				segment = segment.Disabled(true)
			}
			segment.Children(func() {
				ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.Justify(style.Center), style.MinWidth(0)).Children(func() {
					ui.Text(label).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.MaxLines(1), style.Shrink(1), style.MinWidth(0), style.When(func() bool { return selected.Get() == i }, style.TextColor(a.pal.AccentText)))
					if badge != nil {
						ui.Dynamic(func() {
							a.rev.Get()
							count, urgent := badge(i)
							if count <= 0 {
								return
							}
							bg, ink := a.pal.AccentFill, a.pal.OnAccent
							if urgent {
								bg, ink = a.pal.Blocked, a.pal.Bg
							}
							ui.Text(attentionBadgeText(count)).Style(style.FontSize(10), style.FontWeight(style.Bold), style.FixedLineHeight(14), style.TextColor(ink), style.Background(bg), style.Padding(0, Space4), style.Radius(RadiusPill), style.NoShrink(true))
						})
					}
				})
			})
		}
	})
	return track
}
func (a *App) glassSegmentTrack(track ui.Element, selected *ui.Signal[int], count int) ui.Element {
	track.Style(style.Padding(Space4), style.Gap(Space4), style.Radius(RadiusPill)).Material(a.pal.segmentedTrack())
	position := ui.AnimateTo(func() float32 {
		return float32(min(max(selected.Get(), 0), count-1))
	}, ui.Animation{Duration: MotionQuick, Ease: ui.EaseOut})
	ui.Effect(func() {
		position.Get()
		track.Repaint()
	})
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		box, radius := lensBox(r, position.Peek(), count, 0)
		p.FillRadii(box, [4]float32{radius, radius, radius, radius}, a.pal.Selected.Alpha(.82))
	})
	return track
}
func (a *App) primaryButton(label string) ui.Element {
	b := ui.PrimaryButton(label)
	if h := a.tapMin(); h > 0 {
		b = b.Style(style.MinHeight(h))
	}
	b = withGlassMaterial(b, a.pal.primaryGlass(), a.pal.primaryGlassHover(), a.pal.primaryGlassPressed())
	b = b.Style(style.Pressed(style.Scale(.97)), ui.Animate(colourTransition()))
	return b.FocusRing(true)
}

// dangerButton is a non-primary control that interrupts or discards work: it
// keeps the normal button's weight and glass, with the danger ink so it never
// reads as the recommended next step.
func (a *App) dangerButton(label string) ui.Element {
	return a.button(label).Style(style.TextColor(a.pal.Danger))
}
func (a *App) textInput(value *ui.Signal[string]) *ui.TextInputElement {
	e := ui.TextInput(value)
	if h := a.tapMin(); h > 0 {
		e.Element = e.Element.Style(style.MinHeight(h))
	}
	e.OnTextKey(func(k ui.TextKey) bool { return a.handleShortcutKey(k.Mods, k.Key) })
	return e
}
func (a *App) textArea(value *ui.Signal[string]) *ui.TextAreaElement {
	e := ui.TextArea(value)
	if h := a.tapMin(); h > 0 {
		e.Element = e.Element.Style(style.MinHeight(h))
	}
	e.OnTextKey(func(k ui.TextKey) bool { return a.handleShortcutKey(k.Mods, k.Key) })
	return e
}
func (a *App) label(text string, col style.Color) ui.Element {
	return ui.Text(text).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.LetterSpacing(TrackingLabel(FontLabel)), style.TextColor(col))
}

func (a *App) conversationPane(bar ui.TitleBar) {
	c := ui.Current()
	safeTop := float32(0)
	if a.phone() {
		safeTop = c.SafeArea().Peek().Top
	}
	// The phone's status bar and title row share one progressive blur: the
	// body still extends under it and fades into it, with no hard seam.
	a.mobileHeaderBackdrop(bar, safeTop)
	// The header is made once with the page. What it shows follows its own
	// bindings and keyed sections, so a revision underneath (polling,
	// streaming, terminal reads) does not remake the action controls under
	// the pointer and replay their hover and tooltip from rest.
	a.header(bar)
	// The terminal opens over the conversation by binding, not by remaking
	// the page: the editor keeps its buffer and its undo history across the
	// switch, as it did in 0.11.
	terminalNow := func() bool { return a.termOpen.Get() && a.term != nil }
	// On a phone, flipping back to the conversation keeps the terminal view
	// mounted and only hides it, so flipping back to the terminal is instant
	// and its grid keeps its focus and rows. A terminal dropped by navigation
	// (a.term == nil) still unmounts.
	keepTerminal := func() bool {
		if terminalNow() {
			return true
		}
		return a.phone() && a.term != nil && a.term.original
	}
	// On a phone the body starts at the window's top edge so scrolling text
	// passes under the translucent status-bar cover; its own top padding keeps
	// the first row clear of the status bar and header.
	ui.Column().Key("chat-pane-body").Style(style.Position(style.Absolute), style.Top(-safeTop), style.Left(0), style.Right(0), style.Bottom(0)).Hidden(func() bool {
		return terminalNow() || a.terminalOnly()
	}).Children(func() {
		if !a.terminalOnly() {
			a.conversationBody(bar)
		}
	})
	ui.Show(keepTerminal, func() {
		inset := a.headerTop(bar)
		if a.hasSel.Peek() {
			inset += (ToolbarHeight+a.headerSurfaceHeight())/2 + Space8
		}
		ui.Column().Key("terminal-pane-body").Style(style.Position(style.Absolute), style.Top(inset), style.Left(0), style.Right(0), style.Bottom(0)).Hidden(func() bool {
			return !terminalNow()
		}).Children(func() {
			a.terminalView()
		})
	})
}
func (a *App) conversationBody(bar ui.TitleBar) {
	c := ui.Current()
	safeTop := float32(0)
	if a.phone() {
		safeTop = c.SafeArea().Peek().Top
	}
	var inset, listInset float32
	if a.hasSel.Peek() {
		if ui.Untrack(c.Preferences).ReduceTransparency || a.local.Err() != nil {
			inset = a.headerReserve(bar) + safeTop
		} else {
			listInset = a.headerReserve(bar) + safeTop
		}
	}
	ui.Column().Style(style.Position(style.Absolute), style.Top(inset), style.Left(0), style.Right(0), style.Bottom(0)).Children(func() {
		a.localStorageBanner()
		a.chatArea(listInset)
	})
	if listInset > 0 {
		// Between the header's two glass clusters the rows scroll under
		// nothing: this is the pane's own fade at the window's top, not a
		// bar across the pane.
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(listInset), style.ZIndex(1), ui.GradientFill(ui.LinearGradient{From: a.pal.conversationCanvas().Alpha(.32), To: a.pal.conversationCanvas().Alpha(0), Angle: 180})).IgnoreInput(true)
	}
	if a.phone() && a.hasSel.Peek() {
		top := float32(Space4)
		if listInset > 0 {
			top += listInset
		}
		a.chatChangesPhoneAction(top)
	}
	ui.Show(func() bool { return a.searching.Get() }, func() {
		a.searchOverlay(bar)
	})
}
func (a *App) chatArea(listInset float32) {
	c := ui.Current()
	ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		opaque := ui.Untrack(c.Preferences).ReduceTransparency
		bottom := func() float32 {
			if opaque && a.hasSel.Get() {
				return a.composerOverlayHeight.Get()
			}
			return 0
		}
		ui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(bottom)).Children(func() {
			a.transcriptView(listInset, opaque)
		})
		if a.sideTurnRail() {
			ui.DynamicOn(func() string {
				a.transcript.Get()
				bottom := a.composerOverlayHeight.Get() + Space12
				turns := a.conversationTurns()
				var b strings.Builder
				fmt.Fprintf(&b, "%g|", bottom)
				for _, t := range turns {
					fmt.Fprintf(&b, "%d:%s\x00", t.row, t.prompt)
				}
				return b.String()
			}, func(string) {
				a.turnRail(a.conversationTurns(), listInset, a.composerOverlayHeight.Peek()+Space12)
			})
		}
		if !a.hasSel.Peek() {
			return
		}
		ui.Column().Key("composer-overlay").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Align(style.Center), style.Padding(0, 0, Space8, 0), style.ZIndex(1)).PassThrough(true).Children(func() {
			// The composer is built once per session: what it shows follows
			// signals of its own, so a keystroke runs the editor's binding and
			// nothing else. The chip is the column's first row: the layout
			// keeps it above the queue and the editor by construction.
			// The composer is made per session, and again when what it
			// shows moves: the requests waiting on the session are part of
			// it, so the menu that reviews them is remade with them.
			ui.DynamicOn(func() composerKey {
				a.rev.Get()
				st := a.settings.Get()
				return composerKey{key: a.selected.Peek(), asks: len(a.asksOf(a.selected.Peek())), wide: st.WideChat, enterSends: st.EnterSends}
			}, func(composerKey) {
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
				glass.H = max(0, glass.H-a.actionSize()-Space8)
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
	if a.phone() {
		// A phone's jump control is one round glass key over the transcript,
		// with the word kept as its accessible name and tooltip.
		b.Style(style.Width(a.actionSize()), style.Padding(0), style.Gap(0), style.Justify(style.Center), style.Align(style.Center))
	}
	hovered, pressed := surface, surface
	hovered.tint = a.pal.Hover.Alpha(.34)
	pressed.tint = a.pal.Selected.Alpha(.42)
	ink := a.pal.Text2
	b = withGlassMaterial(b, surface, hovered, pressed)
	b = b.Style(style.Pressed(style.Scale(.97)), ui.Animate(colourTransition()))
	b.Children(func() {
		ui.Icon(icon("arrow-down")).Style(style.Width(14), style.Height(14), style.TextColor(ink))
		if !a.phone() {
			ui.Text(label).Style(style.FontSize(12), style.TextColor(ink))
		}
	})
	b.OnClick(func() {
		a.following.Set(true)
		a.readingTarget = -1
		a.turnJump = turnJumpState{}
		a.turnGlide = turnGlide{}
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
	winW, _ := windowSize()
	pane := ui.Column().Style(style.Height(style.Fill)).OnPointerMove(func(x, y float32) {
		// Any real movement re-arms the gear's hover after a click into
		// settings; a pointer left resting on the gear never produces one.
		a.quickHoverSuppressed = false
	})
	if a.phone() {
		// Pull the list down to refresh its sources: the phone's answer to
		// the desktop's refresh entry, which has no hover menu to live in.
		// The list refreshes its own connections when the pull fires.
		pane.Style(style.Height(style.Fill))
	}
	if wide() {
		pane.Style(style.Width(func() float32 { return clampSidebarWidth(a.sidebarWidthValue(), winW) }))
	} else {
		pane.Style(style.Width(style.Fill))
	}
	pane.Children(func() {
		if wide() {
			a.paneLens()
		}
		top := a.headerTop(bar)
		// The top row is only identity: the brand and the inventory switch.
		// With a single module there is no switch, so the row goes with it.
		// Actions live in the workspace row below, and settings sits at the
		// bottom-left where a person looks for it.
		if a.phone() {
			a.phoneSidebarHeader(top)
		} else {
			// Window controls take their own band above the sidebar identity.
			// The band is always a separate row, never shared with the brand or
			// module switch, and the identity row keeps the same shape at every
			// sidebar width; only the band's height follows the platform's
			// title bar (traffic lights on macOS, caption buttons on Windows,
			// GTK buttons on Linux, all zero in full screen).
			controls := max(0, bar.Bottom)
			if controls > 0 {
				ui.Box().Style(style.Width(style.Fill), style.Height(controls)).DragWindow()
			}
			ui.DynamicOn(func() sidebarIdentityLayout {
				a.rev.Get()
				shown := strings.Contains(a.inventoryChoicesKey(), ",")
				return sidebarIdentityLayout{shown: shown, brand: shown && !a.hideLogo()}
			}, func(layout sidebarIdentityLayout) {
				if !layout.shown {
					// With one module there is no switch, and the identity row has
					// nothing left to carry: it disappears, leaving only the small
					// top inset when there is no window-control band.
					if controls == 0 {
						ui.Box().Style(style.Width(style.Fill), style.Height(Space4)).DragWindow()
					}
					return
				}
				ui.Row().Style(style.Height(Space4+ToolbarHeight), style.Padding(Space4, Space12, 0, Space12), style.Gap(Space8), style.Align(style.Center)).DragWindow().Children(func() {
					if layout.brand {
						a.brandTile()
					}
					ui.DynamicOn(func() string {
						a.rev.Get()
						return a.inventoryChoicesKey()
					}, func(key string) {
						if !strings.Contains(key, ",") {
							return
						}
						a.inventorySelector()
					})
				})
			})
		}
		if !wide() {
			a.localStorageBanner()
		}
		ui.DynamicOn(a.inventory.Get, func(kind inventoryKind) {
			a.sidebarToolbar(kind)
			a.sidebarControls()
		})
		ui.DynamicOn(func() string {
			a.rev.Get()
			return a.historyHostsKey()
		}, func(key string) {
			if key == "" {
				return
			}
			a.historyHostBar()
		})
		a.sessionInventory()
		if a.phone() {
			a.phoneSidebarFooter()
			a.phoneListBottomBar()
		} else {
			a.sidebarFooter()
		}
		// Settings floats at the bottom-left over the list on desktop; its glass
		// face separates it from the connection line when the footer has one.
		// A phone already has the tab bar's gear, so the floating one is a second
		// way to the same page taking room from the list.
		if !a.phone() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(Space12), style.Bottom(paneInset+Space4), style.ZIndex(4)).Children(func() {
				a.sidebarSettings()
			})
			ui.Show(func() bool {
				a.rev.Get()
				return a.tasksAvailable()
			}, func() {
				ui.Box().Style(style.Position(style.Absolute), style.Left(Space12), style.Bottom(paneInset+Space4+a.actionSize()+Space8), style.ZIndex(4)).Children(func() {
					a.sidebarTasks()
				})
			})
		}
	})
}

// filteredCurrentNotice says that the chosen conversation is outside the
// conditions, above the list it is missing from.
func (a *App) filteredCurrentNotice() {
	ui.Row().Style(style.Padding(0, Space16, Space4, Space16)).Children(func() {
		ui.Text(S("sidebar.currentFiltered")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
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

// livePreviewID is the stable row key of a reply still streaming.
const livePreviewID = "live-preview"

type thinkingMode int

const (
	thinkingInline thinkingMode = iota
	thinkingHidden
	thinkingUnified
)

func parseThinkingMode(v string) thinkingMode {
	switch v {
	case "hidden":
		return thinkingHidden
	case "unified":
		return thinkingUnified
	}
	return thinkingInline
}

func (a *App) thinkingMode() thinkingMode {
	if a.settings == nil {
		return thinkingInline
	}
	return parseThinkingMode(a.settings.Get().ThinkingDisplay)
}

type transcriptItem struct {
	ev    core.Event
	index int
	// last is the last event index this row covers; a single event covers
	// only itself, a group covers the run it stands for.
	last    int
	working bool
	// background marks an activity tail for work still running outside the
	// turn, with the counts it should name: the row's text changes when the
	// roster's counts do, so the list has to see them in the item.
	background bool
	bgProcess  int
	bgSubagent int
	// open is the row's disclosure state as it was built: a row whose item
	// did not change is kept, so the state has to be part of the item or the
	// fold controls would change nothing.
	open bool
	// group is the run of consecutive tool calls this row stands for, when
	// there is more than one; ev is the first of them. membersOpen keeps each
	// member's own disclosure state in the item so opening one rebuilds the
	// row, as a single tool row's open field does.
	group       []core.Event
	membersOpen []bool
	// thinking is a turn's collected thinking when the display mode groups
	// them at the top of the answer.
	thinking    []core.Event
	thinkingIdx []int
	// members are the original event indices this row shows, for scrolling
	// and find jumps.
	members []int
	// preview marks the live streaming reply: its row stays the same item
	// while the text grows, so the list does not remake it and lose its
	// measured height (and with it the scroll position) on every delta.
	preview bool
	// loadEarlier is the first row while the session has older pages. It is
	// part of the list so it scrolls under the header with the prose.
	loadEarlier bool
	// reply is the answer-level copy state of an assistant message row, nil
	// when the row is drawn on its own.
	reply *replyCopy
	// prev is the event the row above ended with as drawn. In merged
	// thinking mode the collected thinking block moves above the answer, so
	// spacing follows the visible neighbour rather than the raw event order.
	prev core.Event
	// afterThinking marks the row right below a collapsed merged thinking
	// block, so the answer sits close under its header instead of leaving a
	// blank line.
	afterThinking bool
}

// replyCopy is what an assistant message row knows of its whole answer for the
// copy actions: the text of the answer's earlier message segments, whether the
// last segment is the streaming preview (read when drawing or copying, never
// stored here, so the preview row keeps its key as the text grows), and the
// token accounting of the answer's last response. A non-nil empty replyCopy on
// a row of an answer whose actions sit on a later row draws no actions.
type replyCopy struct {
	text   string
	live   bool
	tokens *core.Tokens
}

func transcriptItemKey(it transcriptItem) string {
	if it.loadEarlier {
		return "load-earlier"
	}
	if it.working {
		if it.background {
			return fmt.Sprintf("background:%d:%d", it.bgProcess, it.bgSubagent)
		}
		return "working"
	}
	if it.thinking != nil {
		return "think:" + it.ev.ID
	}
	if it.group != nil {
		return "tools:" + it.ev.ID
	}
	return it.ev.ID
}

// containsEvent reports whether the row shows the event with this id, either
// as itself or as one of its grouped calls or thinking.
func (it transcriptItem) containsEvent(id string) bool {
	if id == "" {
		return false
	}
	if it.ev.ID == id {
		return true
	}
	for _, e := range it.group {
		if e.ID == id {
			return true
		}
	}
	for _, e := range it.thinking {
		if e.ID == id {
			return true
		}
	}
	return false
}

// toolGroupable reports whether a tool event joins the run of consecutive tool
// calls around it. A subagent row is an event of its own — it opens another
// conversation — so it stays out of the group.
func toolGroupable(e core.Event) bool {
	return e.Kind == core.EventTool && !(e.ChildID != "" && e.Tool == "")
}

// contentGroupOpen is the disclosure state of a grouped row: the toolbar's
// one-shot all-open/all-closed mode first, then the group's own choice.
func (a *App) contentGroupOpen(key string) bool {
	if a.contentMode > 0 {
		return true
	}
	if a.contentMode < 0 {
		return false
	}
	return a.folded[key]
}

func (a *App) toolGroupOpen(firstID string) bool {
	return a.contentGroupOpen("group:" + firstID)
}

func (a *App) thinkingGroupOpen(firstID string) bool {
	return a.contentGroupOpen("think:" + firstID)
}

// transcriptLayout turns the events into the rows the list draws: consecutive
// tool calls grouped, and thinking shown inline, hidden, or collected at the
// top of each answer according to the display mode.
func transcriptLayout(evs []core.Event, mode thinkingMode) []transcriptItem {
	type unit struct {
		index       int
		ev          core.Event
		thinking    []core.Event
		thinkingIdx []int
	}
	var units []unit
	if mode == thinkingUnified {
		insertAt := map[int][]core.Event{}
		insertIdx := map[int][]int{}
		skip := make([]bool, len(evs))
		// Turns are separated by the person's messages; thinking before the
		// next prompt belongs to the answer that follows the previous one.
		start := 0
		for i := 0; i <= len(evs); i++ {
			if i < len(evs) {
				e := evs[i]
				if i == start || e.Kind != core.EventMessage || e.Role != core.RoleUser {
					continue
				}
			}
			if i > start {
				var group []core.Event
				var idxs []int
				for k := start; k < i; k++ {
					if evs[k].Kind == core.EventThinking {
						group = append(group, evs[k])
						idxs = append(idxs, k)
					}
				}
				if len(group) > 0 {
					first := start
					if evs[start].Kind == core.EventMessage && evs[start].Role == core.RoleUser {
						first = start + 1
					}
					pos := i
					for k := first; k < i; k++ {
						if evs[k].Kind != core.EventThinking {
							pos = k
							break
						}
					}
					insertAt[pos] = group
					insertIdx[pos] = idxs
					for _, k := range idxs {
						skip[k] = true
					}
				}
			}
			start = i
		}
		for i := 0; i <= len(evs); i++ {
			if group, ok := insertAt[i]; ok {
				units = append(units, unit{index: i, ev: group[0], thinking: group, thinkingIdx: insertIdx[i]})
			}
			if i == len(evs) {
				break
			}
			if skip[i] {
				continue
			}
			units = append(units, unit{index: i, ev: evs[i]})
		}
	} else {
		for i, e := range evs {
			if mode == thinkingHidden && e.Kind == core.EventThinking {
				continue
			}
			units = append(units, unit{index: i, ev: e})
		}
	}
	var items []transcriptItem
	for i := 0; i < len(units); {
		u := units[i]
		if u.thinking != nil {
			last := u.thinkingIdx[0]
			for _, k := range u.thinkingIdx {
				if k > last {
					last = k
				}
			}
			items = append(items, transcriptItem{
				ev: u.ev, index: u.index, last: last,
				thinking: u.thinking, thinkingIdx: u.thinkingIdx, members: u.thinkingIdx,
			})
			i++
			continue
		}
		if toolGroupable(u.ev) {
			j := i + 1
			for j < len(units) && units[j].thinking == nil && toolGroupable(units[j].ev) {
				j++
			}
			if j-i >= 2 {
				group := make([]core.Event, 0, j-i)
				members := make([]int, 0, j-i)
				for k := i; k < j; k++ {
					group = append(group, units[k].ev)
					members = append(members, units[k].index)
				}
				items = append(items, transcriptItem{
					ev: u.ev, index: u.index, last: units[j-1].index,
					group: group, members: members,
				})
				i = j
				continue
			}
		}
		items = append(items, transcriptItem{ev: u.ev, index: u.index, last: u.index, members: []int{u.index}})
		i++
	}
	return items
}

// transcriptItemCount is how many event rows the transcript shows under the
// default inline display.
func transcriptItemCount(evs []core.Event) int {
	return len(transcriptLayout(evs, thinkingInline))
}

func (a *App) transcriptLayout() []transcriptItem {
	return transcriptLayout(a.transcript.Peek(), a.thinkingMode())
}

// toolGroupAt is the first event's id of the tool group containing eventIndex,
// when the event is part of a group of two or more.
func (a *App) toolGroupAt(eventIndex int) (string, bool) {
	for _, it := range a.transcriptLayout() {
		if it.group == nil {
			continue
		}
		for _, m := range it.members {
			if m == eventIndex {
				return it.ev.ID, true
			}
		}
	}
	return "", false
}

// thinkingGroupAt is the first thinking event's id of the unified thinking
// group containing eventIndex.
func (a *App) thinkingGroupAt(eventIndex int) (string, bool) {
	for _, it := range a.transcriptLayout() {
		if it.thinking == nil {
			continue
		}
		for _, m := range it.thinkingIdx {
			if m == eventIndex {
				return it.ev.ID, true
			}
		}
	}
	return "", false
}

// loadEarlierShown is showLoadEarlier without binding reads, for the scroll
// and jump handlers that map an event index to a list row.
func (a *App) loadEarlierShown() bool {
	if !a.hasSel.Peek() || !a.transcriptMore.Peek() {
		return false
	}
	if _, isRoom := core.RoomIDOf(a.selected.Peek()); isRoom {
		return false
	}
	return inventoryOf(a.sourceOf(a.selected.Peek().Source).Kind) != inventoryHerdr
}

// transcriptItemIndex maps an event index to the list row that shows it, so a
// jump or a restored reading position lands on a grouped row rather than
// counting the events it folded together.
func (a *App) transcriptItemIndex(eventIndex int) int {
	items := a.transcriptLayout()
	offset := 0
	if a.loadEarlierShown() {
		offset = 1
	}
	for i, it := range items {
		for _, m := range it.members {
			if m == eventIndex {
				return i + offset
			}
		}
	}
	for i, it := range items {
		if it.index > eventIndex {
			return i + offset
		}
	}
	return len(items) + offset
}

// transcriptEventIndex maps a list row back to the first event it shows.
func (a *App) transcriptEventIndex(itemIndex int) int {
	items := a.transcriptLayout()
	if a.loadEarlierShown() {
		if itemIndex <= 0 {
			return 0
		}
		itemIndex--
	}
	if itemIndex < 0 || itemIndex >= len(items) {
		return len(a.transcript.Peek())
	}
	return items[itemIndex].index
}

// toolGroupSummary is what a collapsed run says: one repeated tool reads as
// "Read ×3", mixed tools as "Tool calls ×3" followed by their names.
func toolGroupSummary(group []core.Event) (summary, names, label string) {
	seen := map[string]bool{}
	var unique []string
	for _, e := range group {
		name := strings.TrimSpace(e.Tool)
		if name == "" {
			name = S("event.tool")
		}
		if !seen[name] {
			seen[name] = true
			unique = append(unique, name)
		}
	}
	names = strings.Join(unique, " · ")
	if len(unique) == 1 {
		summary = fmt.Sprintf("%s ×%d", unique[0], len(group))
		return summary, "", summary
	}
	summary = fmt.Sprintf(S("event.toolGroup"), len(group))
	if names != "" {
		label = summary + " · " + names
	} else {
		label = summary
	}
	return summary, names, label
}

type sidebarItem struct {
	header     bool
	roomHeader bool
	// search result fields: search marks a flat result row, searchEvent and
	// searchSnippet carry the transcript match, and searchChosen is the
	// keyboard-highlighted row.
	search        bool
	searchEvent   string
	searchSnippet string
	searchChosen  bool
	searchStatus  string
	searchBusy    bool
	searchRetry   bool
	roomCount     int
	room          core.Room
	noMatches     bool
	notice        bool
	// historyMore is the trailing "load more" row under a remote host's
	// history page; historyMoreBusy disables it while the next page is read.
	historyMore     bool
	historyMoreBusy bool
	// roomsFailed says the last rooms read failed: the section's line
	// comes and goes with it, and the key carries it so the row is remade.
	roomsFailed bool
	next        bool
	// closed is a section heading's fold state as it was built. The list keeps
	// a row whose item did not change, so the state has to be part of the item
	// or the heading's chevron would stay on the old glyph after a click.
	closed    bool
	group     view.Group
	row       view.Row
	workspace workspaceKey
	fold      *workspaceKey
	// showRemote marks a remote herdr row when the list draws several hosts,
	// so the row can carry the system's small remote mark. Local rows carry
	// none: local is the ordinary case. remoteName is set only when more than
	// one remote host is live, so the host's name appears exactly when it is
	// needed to tell two remote machines apart.
	showRemote bool
	remoteName string
}

func (a *App) sidebarItems() []sidebarItem {
	query := strings.TrimSpace(a.sidebarNav.query)
	var items []sidebarItem
	if query != "" {
		results := a.sidebarSearchResultItems()
		if text, busy, retry := a.sidebarSearchStatus(); text != "" {
			items = append(items, sidebarItem{searchStatus: text, searchBusy: busy, searchRetry: retry})
		}
		items = append(items, results...)
		if len(results) == 0 && !a.sidebarSearch.searching {
			items = append(items, sidebarItem{noMatches: true})
		}
		if rooms := a.roomItems(); len(rooms) > 0 {
			items = append(rooms, items...)
		}
		return items
	}
	groups := a.filteredGroups()
	items = a.inventoryItems(groups)
	status := a.sidebarFilterStatus()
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
		items := a.historyItems(a.orderedRows(groups))
		if a.historyMoreSource() != "" {
			items = append(items, sidebarItem{historyMore: true, historyMoreBusy: a.historyMoreBusy})
		}
		return items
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
		closed := a.sidebarNav.collapsed[g.Bucket]
		out = append(out, sidebarItem{header: true, group: g, closed: closed})
		if closed {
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
			if hk, ok := history.AgentKind(row.Session.Agent); ok {
				if sk, ok := history.AgentBySourceKindForKind(hk); ok {
					kind = sk
				}
			}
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
		closed := a.collapsedWorkspaces[key]
		out = append(out, sidebarItem{header: true, workspace: key, fold: &key, closed: closed, group: view.Group{Title: k.label, Rows: groups[k.key]}})
		if closed {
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
	case core.KindDSH:
		return 3
	}
	return 4
}
func sidebarItemKey(it sidebarItem) string {
	switch {
	case it.searchStatus != "":
		return "search-status"
	case it.search:
		key := "search:" + string(it.row.Session.Source) + "/" + it.row.Session.ID
		if it.searchEvent != "" {
			key += ":" + it.searchEvent
		}
		return key
	case it.notice:
		return "filter-notice"
	case it.historyMore:
		return "history-more"
	case it.roomHeader:
		return fmt.Sprintf("rooms-section:%v", it.roomsFailed)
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
func (a *App) sidebarRow(it sidebarItem, index int) {
	if it.searchStatus != "" {
		ui.Row().Style(style.Padding(Space8, Space16), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			if it.searchBusy {
				ui.Spinner()
			}
			ui.Text(it.searchStatus).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Grow(1), style.MaxLines(2))
			if it.searchRetry {
				a.button(S("action.retry")).Style(style.FontSize(11)).OnClick(func() {
					a.runSidebarSearch(a.sidebarNav.query)
				})
			}
		})
		return
	}
	if it.notice {
		ui.Row().Style(style.Padding(0, Space16, Space4, Space16)).Children(func() {
			ui.Text(S("sidebar.currentFiltered")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		})
		return
	}
	if it.historyMore {
		ui.Row().Style(style.Padding(Space8, Space16, Space16, Space16), style.Justify(style.Center)).Children(func() {
			a.button(S("history.loadMore")).Style(style.FontSize(FontLabel)).Disabled(it.historyMoreBusy).OnClick(func() {
				a.loadMoreHistory()
			})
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
		a.roomRow(it.room)
		return
	}
	if it.header {
		wrap := ui.Row().Style(style.Padding(0, Space12))
		if index > 0 {
			wrap.Style(style.Margin(Space12, 0, 0, 0))
		}
		wrap.Children(func() {
			a.sidebarSectionHeader(it)
		})
		return
	}
	if it.search {
		a.searchResultRow(it)
		return
	}
	a.sessionRow(it.row, it)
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
		if a.inventory.Peek() == inventoryHerdr && a.groupDropSuppressed(*it.fold) {
			return
		}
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
func (a *App) sidebarSectionHeader(it sidebarItem) {
	row := a.sectionHeading(it.group.Title, fmt.Sprint(len(it.group.Rows)), it.closed)
	row.OnClick(func() {
		a.toggleSection(it)
	})
	if a.inventory.Peek() == inventoryHerdr && it.fold != nil {
		a.groupReorderHeader(row, it.workspace)
	}
}

// disclosureChevron draws the section's arrow: down when open, right when
// folded. The glyph is picked when the row is made, with no animated value or
// revision watcher per row — a transcript can hold hundreds of these.
func (a *App) disclosureChevron(open bool, size float32, attrs ...style.Attr) ui.Element {
	name := "chevron-right"
	if open {
		name = "chevron-down"
	}
	base := []style.Attr{style.Width(size), style.Height(size), style.TextColor(a.pal.Text3)}
	base = append(base, attrs...)
	return ui.Icon(icon(name)).Style(base...)
}

// collapseContentKey folds one disclosure from its footer, returning it to the
// same per-row state a click on its header uses.
func (a *App) collapseContentKey(key string) {
	a.contentMode = 0
	if a.folded == nil {
		a.folded = map[string]bool{}
	}
	a.folded[key] = false
	a.holdPlace()
	a.refresh()
}

// disclosureFooter is the small fold control at the bottom of an expanded
// detail, so a long body can be closed without scrolling back to its header.
func (a *App) disclosureFooter(fn func()) ui.Element {
	return ui.Row().Style(style.Width(style.Fill), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Justify(style.End)).PassThrough(true).Children(func() {
		b := a.messageActionButton("fold", S("event.collapse"), fn)
		withTip(b, S("event.collapse"))
	})
}

func (a *App) sectionHeading(title, count string, closed bool) ui.Element {
	row := ui.Row().Style(style.Width(style.Fill), style.Padding(0, Space16, 0, Space8), style.Gap(Space8), style.Align(style.Center), style.MinHeight(max(SectionHeaderHeight, a.tapMin())), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(title)
	var chevronAttrs []style.Attr
	// Desktop hides the chevron until the row is hovered or focused; a phone
	// has no hover, so the disclosure arrow is always shown there.
	if !closed && !a.phone() {
		chevronAttrs = append(chevronAttrs, style.Opacity(0), style.Hover(style.Opacity(1)), style.FocusVisible(style.Opacity(1)))
	}
	row.Children(func() {
		ui.Text(title).Style(style.FontSize(12), style.FontWeight(style.Semibold), style.LetterSpacing(TrackingLabel(12)), style.FixedLineHeight(16), style.TextColor(a.pal.Text2), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
		a.disclosureChevron(!closed, 10, chevronAttrs...)
		ui.Text(count).Style(style.FontSize(12), style.FixedLineHeight(16), style.TextColor(a.pal.Text3), style.NoShrink(true))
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
	withTip(ui.Row().Style(style.Width(Space16), style.Height(Space16), style.Align(style.Center), style.Justify(style.Center), style.Radius(RadiusPill), style.NoShrink(true), style.Background(a.pal.Accent.Alpha(.10))).Label(label), label).Children(func() {
		ui.Icon(icon("remote")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.AccentText))
	})
}
func sidebarRowLabel(row view.Row, source string) string {
	label := row.Title + " · " + source
	switch {
	case row.Status == core.StatusWorking:
		label += " · " + S("status.working")
	case row.Status == core.StatusBackground:
		label += " · " + S("status.background")
	case row.Status == core.StatusBlocked:
		label += " · " + S("status.blocked")
	case row.Status == core.StatusDone && row.Unread > 0:
		label += " · " + S("status.doneUnread")
	case row.Status == core.StatusDone:
		label += " · " + S("status.done")
	}
	return label + " · " + string(row.Session.Source) + " / " + row.Session.ID
}

// sidebarRowHeight is the row's height: 48 on desktop, and taller on a phone
// where the row is a thumb target and the second line needs room under the
// first.
func (a *App) sidebarRowHeight() float32 {
	if a.phone() {
		return RowHeight + Space8
	}
	return RowHeight
}

func (a *App) sessionRow(row view.Row, meta sidebarItem) {
	s := row.Session
	sel := func() bool { return a.hasSel.Get() && a.selected.Get() == s.Key() }
	ui.Column().Style(style.Padding(0, Space12)).Children(func() {
		attrs := []style.Attr{style.Padding(Space4, Space16), style.Gap(Space4), style.Height(a.sidebarRowHeight()), style.Justify(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.985)), ui.Animate(colourTransition())}
		if a.phone() {
			// A phone's list has no sidebar lens to give the rows depth, and
			// the selection fill lives on the row itself so it moves and
			// stretches with the row during a rubber-band scroll instead of
			// staying fixed like an overlay above the list.
			attrs = append(attrs, style.Radius(RadiusCard), style.Margin(0, Space4, 0, Space4), style.Dynamic(func() style.Attr {
				if sel() || meta.searchChosen {
					return style.Background(a.pal.Selected)
				}
				return style.Background(a.pal.Elevated.Alpha(.20))
			}))
		} else if meta.searchChosen {
			attrs = append(attrs, style.Background(a.pal.Selected))
		}
		e := ui.Column().Style(attrs...).Focusable().Role(ui.RoleButton).AccessSelected(func() bool { return sel() || meta.searchChosen }).Label(sidebarRowLabel(row, a.sourceName(s.Source)))
		a.trackSidebarRow(s.Key(), e)
		e.Group().Children(func() {
			if a.inventory.Peek() == inventoryHerdr {
				a.herdrRow(s, row, sel, meta.showRemote, meta.remoteName)
				return
			}
			connDown, connLabel := false, ""
			if conn, ok := a.client.Conn(s.Source); ok && conn.State != client.StateConnected && !a.connTroubleHidden(s.Source) {
				connDown = true
				connLabel = S("conn.offline")
				switch conn.State {
				case client.StateConnecting:
					connLabel = S("conn.connecting")
				case client.StateReconnecting:
					connLabel = S("conn.reconnecting")
				}
			}
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
				ui.Column().Style(style.Gap(Space4), style.Grow(1), style.MinWidth(0)).Children(func() {
					ui.Text(row.Title).Style(style.FontSize(FontBodySm), style.FixedLineHeight(18), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Dynamic(func() style.Attr {
						if sel() || row.Unread > 0 {
							return style.FontWeight(style.Bold)
						}
						return style.FontWeight(style.Regular)
					}))
					ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
						if meta.searchSnippet != "" {
							ui.Text(oneLine(meta.searchSnippet, 120)).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
							a.sessionSourceTag(s.Source)
							return
						}
						a.sessionSourceTag(s.Source)
						name := s.Agent
						if a.inventory.Peek() == inventoryHistory {
							name = historyToolName(a.sourceOf(s.Source).Kind)
						}
						if name != "" {
							if _, known := agentIcon(name); known {
								withTip(ui.Row().Style(style.NoShrink(true)).Label(name), name).Children(func() {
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
						age := ui.Text(meta).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
						if !s.Updated.IsZero() {
							withTip(age, s.Updated.Local().Format(time.DateTime))
						}
						mark := func(name, label string) {
							withTip(ui.Icon(icon(name)).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.NoShrink(true)).Label(label), label)
						}
						if row.Draft {
							mark("chat", S("sidebar.draft"))
						}
						if row.Pinned {
							mark("lock", S("sidebar.pinned"))
						}
						if s.TerminalOnly {
							mark("terminal", S("tab.terminal"))
						} else if !s.Writable && !s.ReadOnly {
							// A saved history row is an archive by definition; a lock on
							// every row says nothing and repeats what the source already is.
							mark("lock", S("settings.readonly"))
						}
						if connDown {
							ui.Text(connLabel).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1))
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
						// The row's own close is a pointer affordance; on a phone
						// closing is in the long-press menu, so the row keeps its
						// width for the title.
						if !a.phone() {
							a.closeButton(s)
						}
					})
				})
				// The agent's state sits at the row's right edge, centred on its
				// height: it is the answer for the whole row, not one more fact
				// beside the age.
				if !connDown {
					a.statusMark(row.Status, row.Pending, row.Unread)
				}
			})
		})
		if a.reorderable() {
			a.reorderRow(e, s)
		}
		e.OnClick(func() {
			if meta.search {
				a.openSidebarSearchItem(meta)
				return
			}
			if a.reorder.suppressKey == s.Key() {
				a.reorder.suppressKey = core.SessionKey{}
				return
			}
			if a.phone() {
				a.openFromDrawer(s.Key())
				if !a.mobileDrawerOpen() && a.hasSel.Peek() && a.selected.Peek() == s.Key() && a.screen.Peek() == ScreenChat {
					a.clearFocusOnPhone()
				}
				return
			}
			a.open(s.Key())
			if a.hasSel.Peek() && a.selected.Peek() == s.Key() && !a.blockQueueEditNavigation() {
				a.focusActiveInput()
			}
		})
		e = a.contextMenu(e, func(m *appMenu) {
			a.sessionMenu(m, s)
		})
	})
}
func (a *App) sessionMenu(m *appMenu, s core.Session) {
	if a.sessionRenamer(s.Source) != nil {
		label := S("menu.renamePaneLabel")
		if a.renameTitled(s.Source) {
			label = S("menu.renameSession")
		}
		m.Item(label).OnClick(func() {
			a.openRename(s.Key())
		})
	}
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
	if a.taskEnvForSession(s.Source) != "" {
		m.Item(S("menu.createTask")).OnClick(func() {
			a.createTaskFromSession(s)
		})
	}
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
	if a.phone() && a.canMoveRow(s) {
		m.Separator()
		m.Item(S("sidebar.moveUp")).OnClick(func() {
			a.moveRowBy(s, -1)
		})
		m.Item(S("sidebar.moveDown")).OnClick(func() {
			a.moveRowBy(s, 1)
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
		return stateSpec{title: S("state.noSourceTitle"), body: S("state.noSourceBody"), actions: func() {
			wordedIconButton("plus", S("state.addSource"), 13).Style(style.MinHeight(a.tapMin())).OnClick(func() {
				a.openSettings()
			})
		}}, true
	}
	conn, connecting := a.connTrouble()
	if conn == nil {
		if len(a.client.Sessions()) == 0 {
			return stateSpec{title: S("state.noSessionsTitle"), body: S("state.noSessionsBody"), actions: func() {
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
	// The desktop gear floats over the list's bottom-left, so the footer starts
	// to its right; a phone has no gear there and keeps the list's own inset.
	left := Space12 + a.actionSize() + Space8
	if a.phone() {
		left = Space12
	}
	ui.Column().Style(style.Padding(0, Space12, paneInset, left), style.Gap(Space4)).Children(func() {
		a.connectionLine()
		a.demoNotice()
	})
}

// phoneSidebarFooter is the phone list's footer: the connection line and the
// demo notice, inline pills above the bottom dock. The add-source action is
// left out here: the dock's create key already opens the flow that adds a
// source, and a second round key on the same edge read as a duplicate.
func (a *App) phoneSidebarFooter() {
	if a.inventory.Peek() != inventoryHermes || !a.isDemo() || len(a.client.Sessions()) == 0 {
		a.connectionLine()
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.Padding(0, Space16, Space8, Space16), style.Align(style.Center)).Children(func() {
		pill := withTip(ui.Row().Style(
			style.MinHeight(a.tapMin()), style.Gap(Space8), style.Align(style.Center),
			style.Radius(RadiusPill), style.Background(a.pal.Elevated.Alpha(0.34)),
			style.Padding(Space4, Space12), style.Pressed(style.Scale(.97)), ui.Animate(colourTransition()),
		).Focusable().Role(ui.RoleButton).Label(S("conn.demo")), S("conn.demoHint"))
		pill.OnClick(func() {
			a.openSettings()
		})
		pill.Children(func() {
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(a.pal.Working))
			withTip(ui.Text(S("conn.demo")).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(a.pal.Working), style.MaxLines(1)), S("conn.demoHint"))
		})
	})
}
func (a *App) demoNotice() {
	if a.inventory.Peek() != inventoryHermes || !a.isDemo() || len(a.client.Sessions()) == 0 {
		return
	}
	ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusPill), style.Background(a.pal.Elevated.Alpha(0.34)), style.Padding(Space4, Space8)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(a.pal.Working))
		withTip(ui.Text(S("conn.demo")).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(a.pal.Working), style.Grow(1), style.MaxLines(1)), S("conn.demoHint"))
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
		if conn.Err != nil && !a.connTroubleHidden(conn.Source.ID) {
			errs = append(errs, conn.Source.Name)
		}
	}
	if len(errs) > 0 {
		ui.Row().Style(style.Padding(0, Space4), style.Gap(Space8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			a.noticeChip(S("conn.offline")+" · "+strings.Join(errs, ", "), a.pal.Blocked, "alert")
		})
	}
}
func (a *App) header(bar ui.TitleBar) {
	if !a.hasSel.Peek() {
		return
	}
	if a.phone() {
		a.phoneHeader(bar)
		return
	}
	surfaceHeight := a.headerSurfaceHeight()
	ui.Row().Style(style.Position(style.Absolute), style.Left(Space8), style.Right(Space8), style.Top(a.headerTop(bar)), style.Height(ToolbarHeight), style.Gap(Space4), style.Align(style.Center), style.ZIndex(2)).PassThrough(true).Children(func() {
		ui.Row().Style(style.Height(surfaceHeight), style.Padding(0, Space12), style.Gap(Space8), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), style.Radius(RadiusPanel)).DragWindow().Material(a.pal.barSurface()).Children(func() {
			if !wide() {
				bareIconSquare("chevron-left", S("header.back"), a.actionSize()).OnClick(func() {
					if a.phone() {
						a.openMobileDrawer()
						return
					}
					a.showSessionList()
				})
			}
			ui.Row().Style(style.Gap(Space8), style.Shrink(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
				// The title takes its own width, not the row's spare space: a
				// short name should not be pushed apart by a growing text box.
				ui.Text(func() string {
					a.rev.Get()
					return a.titleForKey(a.selected.Peek())
				}).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			})
		})
		ui.Spacer().PassThrough(true)
		ui.Show(func() bool {
			a.rev.Get()
			_, ok := a.session()
			return ok
		}, func() {
			ui.Show(func() bool { return a.termOpen.Get() }, func() {
				a.terminalHeaderActions()
			}, func() {
				a.chatHeaderActions()
			})
			a.headerPaneSelector()
		})
	})
}

// chatHeaderActions is the conversation header's inline action cluster. Its
// buttons stay mounted across revisions; the key only remakes the cluster when
// which controls exist changes.
type chatHeaderActionsKey struct {
	compact  bool
	caps     core.Cap
	closable bool
	quickNew bool
}

func (a *App) chatHeaderActions() {
	ui.DynamicOn(func() chatHeaderActionsKey {
		a.rev.Get()
		w, _ := windowSize()
		compact := a.hasOriginalTerminal() && w < 540
		s, ok := a.session()
		return chatHeaderActionsKey{
			compact:  compact,
			caps:     a.capsOf(a.selected.Peek()),
			closable: ok && a.closable(s),
			quickNew: ok && (a.canCloneSession(s) || a.terminalCreator(s.Source) != nil),
		}
	}, func(k chatHeaderActionsKey) {
		s, _ := a.session()
		surfaceHeight := a.headerSurfaceHeight()
		ui.Row().Style(style.Height(surfaceHeight), style.NoShrink(true), style.Gap(headerActionGap), style.Align(style.Center), style.Padding(Space4), style.Radius(RadiusPill)).Material(a.pal.barSurface()).Children(func() {
			if !k.caps.Has(core.CapSend) {
				label := S("settings.readonly")
				withTip(ui.Box().Key("readonly-status").Style(style.Width(a.actionSize()), style.Height(a.actionSize()), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Label(label), S("composer.readonly")).Children(func() {
					ui.Icon(icon("lock")).Style(style.Width(Space16), style.Height(Space16), style.TextColor(a.pal.Text2))
				})
			}
			if !k.compact {
				searchBtn := withTip(bareIconSquare("search", S("header.search"), a.actionSize()), S("search.label"))
				searchBtn.OnClick(func() {
					if a.searching.Get() {
						a.closeFind()
					} else {
						a.openFind()
					}
				})
			}
			if !k.compact {
				contentBtn := bareIconSquareGlyph(func() string {
					a.rev.Get()
					if a.contentMode > 0 {
						return "fold-all"
					}
					return "unfold-all"
				}, S("header.unfoldAll"), a.actionSize())
				withTip(contentBtn.Label(func() string {
					a.rev.Get()
					if a.contentMode > 0 {
						return S("header.foldAll")
					}
					return S("header.unfoldAll")
				}), func() string {
					a.rev.Get()
					if a.contentMode > 0 {
						return S("header.foldAll")
					}
					return S("header.unfoldAll")
				})
				contentBtn.OnClick(func() {
					a.toggleContentDisclosure()
				})
				widthLabel := func() string {
					if a.settings.Get().WideChat {
						return S("header.readingWide")
					}
					return S("header.readingStandard")
				}
				widthBtn := bareIconSquareGlyph(func() string {
					if a.settings.Get().WideChat {
						return "width-wide"
					}
					return "width-narrow"
				}, S("header.readingStandard"), a.actionSize())
				withTip(widthBtn.Label(widthLabel).Description(func() string {
					return readingWidthAction(a.settings.Get().WideChat)
				}), func() string {
					return widthLabel() + "\n" + readingWidthAction(a.settings.Get().WideChat)
				})
				widthBtn.OnClick(func() {
					a.setSettings(func(st *store.Settings) {
						st.WideChat = !st.WideChat
					})
				})
				if k.caps.Has(core.CapNew) || k.quickNew {
					bareIconSquare("plus", S("header.new"), a.actionSize()).Disabled(func() bool {
						a.rev.Get()
						return !a.connected(a.selected.Peek())
					}).OnClick(func() {
						if s, ok := a.session(); ok {
							a.newSessionFrom(s)
						} else {
							a.newSessionAction()
						}
					})
				}
			}
			a.chatChangesHeaderAction()
			if !a.sideTurnRail() {
				// The count is a binding, not a remake: the trigger is
				// pressed and focused like any button, and remaking it
				// under the pointer would lose both. What it reads is read
				// as a dependency, so the slide and a jump are heard.
				a.headerTurnPicker()
			}
			if a.phone() || k.compact {
				a.chatHeaderMore(s, k.caps)
			}
			// The close control is always the last in the cluster on desktop,
			// so the destructive action keeps one place. A phone's cluster is
			// one overflow button, so close lives in its menu.
			if k.closable && !a.phone() {
				a.closeButton(s)
			}
		})
	})
}

// headerTurnPicker keeps the conversation's turn count and its list keyed by
// the turns themselves, not by every revision: an idle poll does not remake
// the trigger under the pointer.
func (a *App) headerTurnPicker() {
	ui.DynamicOn(func() string {
		a.transcript.Get()
		turns := a.conversationTurns()
		if len(turns) < 2 {
			return ""
		}
		var b strings.Builder
		for _, t := range turns {
			fmt.Fprintf(&b, "%d:%s\x00", t.row, t.prompt)
		}
		return b.String()
	}, func(key string) {
		if key == "" {
			return
		}
		turns := a.conversationTurns()
		a.turnPicker(turns, func() int {
			a.rev.Get()
			a.transcriptScroll.Y()
			if a.turnTop != nil {
				a.turnTop.Get()
			}
			return a.currentTurn(turns)
		}, false)
	})
}

// phoneHeader is the phone's conversation/terminal title row: the round
// liquid-glass sidebar key and a bare title on the left, and one liquid-glass
// capsule on the right holding the read-only mark, pane overview key, faint
// divider, selected chat/terminal glass lens and the overflow key. It sits on
// the blended title-bar backdrop so the top of the page reads as one
// continuous surface while the controls float above it.
// phoneHeaderTitle is the phone header's title: the focused pane's name while a
// split terminal deck is active, otherwise the session title.
func (a *App) phoneHeaderTitle() string {
	if a.phone() && a.term != nil {
		if panes := a.mobileDeckPanes(); len(panes) > 1 {
			if t := a.term; t != nil {
				if label := firstNonEmptyString(t.pane.Title, t.pane.Agent, t.pane.ID); label != "" {
					return label
				}
			}
		}
	}
	return a.titleForKey(a.selected.Peek())
}

func (a *App) phoneHeader(bar ui.TitleBar) {
	ui.Row().Key("phone-header").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(a.headerTop(bar)), style.Height(ToolbarHeight), style.Padding(0, Space12), style.Gap(Space8), style.Align(style.Center), style.ZIndex(2)).PassThrough(true).Children(func() {
		ui.Row().Key("phone-header-identity").Style(style.Height(ToolbarHeight), style.Gap(Space8), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
			// The sidebar opener is a liquid-glass round key, the same glass as
			// the other floating keys on a phone: a bare glyph on the blurred
			// title bar read as a missing button rather than a control.
			sidebar := a.mobileLiquidGlassIcon("sidebar", S("header.sidebar"), a.actionSize())
			sidebar.OnClick(func() { a.openMobileDrawer() })
			withTip(ui.Text(func() string {
				a.rev.Get()
				return view.HeaderTitle(a.phoneHeaderTitle(), phoneHeaderTitleMax)
			}).Style(
				style.FontSize(16), style.FontWeight(style.Bold), style.TextColor(a.pal.Text),
				style.Shrink(1), style.MinWidth(0), style.MaxWidth(phoneHeaderTitleWidth()),
				style.SingleLine(true), style.Ellipsis("…"),
			), func() string {
				a.rev.Get()
				return a.phoneHeaderTitle()
			})
		})
		ui.Row().Key("phone-header-actions").Style(style.Height(ToolbarHeight), style.Gap(Space8), style.Align(style.Center), style.NoShrink(true)).PassThrough(true).Children(func() {
			ui.Show(func() bool {
				a.rev.Get()
				_, ok := a.session()
				return ok
			}, func() {
				a.phoneHeaderCapsule()
			})
		})
	})
}

// phoneHeaderHasPaneSwitch reports whether the right-hand header capsule
// carries the chat/terminal switch after the overflow key. The faint divider
// only shows between that switch area and the more button.
func (a *App) phoneHeaderHasPaneSwitch() bool {
	a.rev.Get()
	if _, ok := a.session(); !ok {
		return false
	}
	return a.hasOriginalTerminal() && !a.terminalOnly()
}

// phoneHeaderCapsule is the phone header's right-hand glass group: the pane
// switch, the read-only mark, the pane overview key and the overflow button
// share one liquid-glass capsule instead of floating as separate circular
// keys. Its material matches the sidebar key on the left, and its 44-point
// buttons sit in a 52-point capsule like the module dock.
func (a *App) phoneHeaderCapsule() {
	cap := ui.Row().Key("phone-header-capsule").Style(
		style.Height(TouchTarget+2*Space4), style.Padding(Space4), style.Gap(Space4),
		style.Align(style.Center), style.Radius(RadiusPill), style.NoShrink(true),
	).Material(a.pal.phoneHeaderGlass())
	cap = a.pal.phoneChromeLift(cap)
	cap = glassSheen(cap, a.pal, nil)
	cap.Children(func() {
		ui.Show(func() bool {
			a.rev.Get()
			_, ok := a.session()
			return ok && !a.capsOf(a.selected.Peek()).Has(core.CapSend)
		}, func() {
			label := S("settings.readonly")
			withTip(ui.Box().Key("readonly-status").Style(
				style.Width(TouchTarget), style.Height(TouchTarget), style.Align(style.Center), style.Justify(style.Center),
				style.NoShrink(true),
			).Label(label), S("composer.readonly")).Children(func() {
				ui.Icon(icon("lock")).Style(style.Width(phoneHeaderIconSize), style.Height(phoneHeaderIconSize), style.TextColor(a.pal.Text2))
			})
		})
		a.mobileDeckStageButton()
		a.phoneWindowMore()
		ui.Show(a.phoneHeaderHasPaneSwitch, func() {
			ui.Box().Key("phone-header-divider").Style(
				style.Width(1), style.Height(18), style.NoShrink(true),
				style.Background(a.pal.phoneHeaderDivider()),
			).IgnoreInput(true)
			a.phonePaneSwitch()
		})
	})
}

// phonePaneSwitch is the phone header's chat/terminal two-segment switch. Its
// selected state is one clear liquid-glass lens inside the capsule: it slides
// between segments with the shared dock spring and swells a little on the way,
// instead of filling the segment with a solid accent block.
func (a *App) phonePaneSwitch() {
	showing := a.termOpen.Peek() && a.term != nil && a.term.original
	initial := 0
	if showing {
		initial = 1
	}
	selected := a.paneSelectorSignal(initial)
	parts := ui.SegmentedBase(selected)
	group := parts.Group.Key("phone-pane-switch").Style(
		style.Width(TouchTarget*2), style.Height(TouchTarget), style.NoShrink(true),
	).Label(S("tab.chat") + " / " + S("tab.terminal"))
	position := ui.AnimateTo(func() float32 {
		return float32(selected.Get())
	}, lensSlideSpring)
	ui.Effect(func() {
		position.Get()
		if group.Valid() {
			group.Repaint()
		}
	})
	group.Draw(func(p *ui.Painter, r ui.Rect) {
		pos := position.Peek()
		travel := clamp(abs32(pos-float32(selected.Peek()))*lensTravelSwell, 0, 1)
		a.paintPhoneSwitchLens(p, r, pos, 2, travel)
	})
	group.Children(func() {
		for i, glyph := range []string{"chat", "terminal"} {
			i := i
			label := S("tab.chat")
			if i == 1 {
				label = S("tab.terminal")
			}
			isSelected := func() bool { return selected.Get() == i }
			seg := withTip(parts.Segment().Label(label), label).Group()
			seg.Style(
				style.Height(TouchTarget), style.Grow(1), style.Basis(0), style.MinWidth(0), style.NoShrink(true),
				style.Justify(style.Center), style.Align(style.Center), style.Radius(RadiusPill),
				style.Background(style.Transparent),
				style.Pressed(style.Scale(.94)),
				style.When(func() bool { return selected.Get() != i }, style.Hover(style.Background(a.pal.hoverWash()))),
				ui.Animate(phoneHeaderMotion()),
			)
			seg.FocusRing(true)
			seg.Children(func() {
				ui.Icon(icon(glyph)).Style(
					style.Width(phoneHeaderIconSize), style.Height(phoneHeaderIconSize),
					style.Dynamic(func() style.Attr {
						if isSelected() {
							return style.TextColor(a.pal.AccentText)
						}
						return style.TextColor(a.pal.Text2)
					}),
				)
			})
		}
	})
}

// phoneWindowMore is the phone conversation/terminal header's overflow: the
// actions of the open window (search, disclosure, close, terminal actions,
// settings). They used to share the drawer's overflow with the list's own
// actions, where a person looking for a window action met list commands that
// were not about the page in front of them. Keeping them here means every
// action of the window is on the window, beside its title.
func (a *App) phoneWindowMore() ui.Element {
	more := a.phoneHeaderBareIcon("more", S("header.more"))
	var anchor ui.Element
	more.Ref(&anchor)
	more = a.phoneHeaderMenu(more, func(m *appMenu) {
		if t := a.term; a.originalTerminalVisible() && t != nil {
			hasSnapshot, ready, keyboard := a.terminalActionState(t)
			a.terminalMoreMenu(m, t, keyboard, ready, hasSnapshot)
			return
		}
		if s, ok := a.session(); ok {
			a.chatPhoneMenu(m, s, a.capsOf(a.selected.Peek()))
		}
	})
	a.mobileTerminalDisplayPopover(anchor)
	return more
}

// chatPhoneMenu is the conversation's window menu on a phone: search,
// content disclosure, settings and closing the session.
func (a *App) chatPhoneMenu(m *appMenu, s core.Session, caps core.Cap) {
	m.Item(S("header.search")).OnClick(func() {
		a.openFind()
	})
	m.Item(a.contentDisclosureMenuLabel()).OnClick(func() {
		a.toggleContentDisclosure()
	})
	m.Separator()
	m.Item(S("header.settings")).OnClick(func() {
		a.openSettings()
	})
	if a.closable(s) {
		m.Separator()
		m.Item(S("pane.close")).OnClick(func() {
			a.requestCloseSession(s)
		})
	}
}

// chatHeaderMore is the conversation header's overflow menu. It carries the
// desktop compact window's actions, and every one of a phone's: a phone has
// no room for inline buttons beside its title.
func (a *App) chatHeaderMore(s core.Session, caps core.Cap) {
	more := bareIconSquare("more", S("header.more"), a.actionSize())
	a.menuButton(more, func(m *appMenu) {
		m.Item(S("header.search")).OnClick(func() {
			a.openFind()
		})
		if caps.Has(core.CapNew) || a.canCloneSession(s) || a.terminalCreator(s.Source) != nil {
			m.Item(S("header.new")).Disabled(!a.connected(a.selected.Get())).OnClick(func() {
				a.newSessionFrom(s)
			})
		}
		m.Item(a.contentDisclosureMenuLabel()).OnClick(func() {
			a.toggleContentDisclosure()
		})
		if !a.phone() {
			m.Separator()
			m.Item(readingWidthMenuLabel(a.settings.Get().WideChat)).OnClick(func() {
				a.setSettings(func(st *store.Settings) {
					st.WideChat = !st.WideChat
				})
			})
		}
		if a.phone() {
			m.Separator()
			m.Item(S("header.settings")).OnClick(func() {
				a.openSettings()
			})
		}
		if a.phone() && a.closable(s) {
			m.Separator()
			m.Item(S("pane.close")).OnClick(func() {
				a.requestCloseSession(s)
			})
		}
	}, a.glassMenu())
}

func (a *App) headerPaneSelector() {
	ui.Show(func() bool {
		a.rev.Get()
		return a.hasOriginalTerminal() || a.originalTerminalVisible()
	}, func() {
		ui.DynamicOn(func() bool {
			a.rev.Get()
			return a.terminalOnly()
		}, func(only bool) {
			if only {
				label := S("tab.terminal")
				// The one-choice state is the same height as the action cluster beside
				// it, and square: a status mark, not a smaller button.
				size := a.headerSurfaceHeight()
				box := withTip(ui.Box().Style(style.Width(size), style.Height(size), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill)).Label(label), label)
				if !a.phone() {
					box.Material(a.pal.barSurface())
				} else {
					box.Style(style.Width(a.actionSize()), style.Height(a.actionSize()))
				}
				box.Children(func() {
					ui.Icon(icon("terminal")).Style(style.Width(Space16), style.Height(Space16), style.TextColor(a.pal.Text2))
				})
				return
			}
			a.paneSelector()
		})
	})
}

// sidebarIdentityLayout is what the sidebar's top identity row is made as:
// whether it exists and whether the brand tile is in it. Its geometry is always
// the same row under the window controls, at every sidebar width.
type sidebarIdentityLayout struct {
	shown bool
	brand bool
}

// headerTop is the gap between the window's top and a floating header over
// the conversation pane. Only window controls on the right share that corner
// (Windows, and some Linux layouts); macOS's traffic lights sit over the
// sidebar, so they must not push the conversation header or terminal down.
func (a *App) headerTop(bar ui.TitleBar) float32 {
	if bar.Right > 0 {
		return max(0, bar.Bottom) + Space4
	}
	return Space4
}
func (a *App) headerSurfaceHeight() float32 {
	return a.actionSize() + 2*Space4
}
func (a *App) headerReserve(bar ui.TitleBar) float32 {
	return a.headerTop(bar) + ToolbarHeight + Space8
}

const headerActionGap = Space4
const titleMinWidth float32 = 96

// phoneHeaderTitleMax bounds the conversation title on a phone: the bar is
// narrow, and a long path-like title is cut at a separator and then trimmed.
const phoneHeaderTitleMax = 20

// phoneHeaderTitleWidth caps the title in the phone header so a long name
// never crowds the chat/terminal switch on the other side.
func phoneHeaderTitleWidth() float32 {
	w, _ := windowSize()
	return phoneHeaderTitleWidthFor(w)
}
func phoneHeaderTitleWidthFor(w float32) float32 {
	return min(float32(240), max(float32(88), w*.42))
}

const headerActionSize = 30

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
		baseline := a.sentMeta[a.selected.Get()].baseline
		if findSentEvent(a.transcript.Get(), sent, baseline) == nil {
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

// replySpans maps the last row of an assistant answer to its copy state, so an
// answer split by tool calls has one pair of copy actions at its end and copies
// every text segment of that answer. A user message, a system row or another
// speaker ends an answer. live is the index of the streaming preview row, -1
// when none: its text is read at draw time and only the earlier segments are
// stored.
func replySpans(evs []core.Event, live int) map[int]*replyCopy {
	out := map[int]*replyCopy{}
	type run struct {
		speaker string
		texts   []string
		tokens  *core.Tokens
		rows    []int
		live    bool
	}
	var cur *run
	flush := func() {
		if cur == nil {
			return
		}
		last := -1
		if n := len(cur.rows); n > 0 {
			last = cur.rows[n-1]
		}
		for _, i := range cur.rows {
			if i != last {
				out[i] = &replyCopy{}
				continue
			}
			out[i] = &replyCopy{text: strings.Join(cur.texts, "\n\n"), live: cur.live, tokens: cur.tokens}
		}
		cur = nil
	}
	for i, e := range evs {
		if e.Kind == core.EventMessage && e.Role == core.RoleAssistant {
			if cur != nil && e.Speaker != cur.speaker {
				flush()
			}
			if cur == nil {
				cur = &run{speaker: e.Speaker}
			}
			cur.rows = append(cur.rows, i)
			if i == live {
				cur.live = true
			} else if strings.TrimSpace(e.Text) != "" {
				cur.texts = append(cur.texts, e.Text)
			}
			if eventHasTokens(e) {
				cur.tokens = e.Tokens
			}
			continue
		}
		if e.Kind == core.EventTool || e.Kind == core.EventThinking || e.Kind == core.EventError || e.Kind == core.EventScreen {
			if cur == nil {
				cur = &run{}
			}
			cur.rows = append(cur.rows, i)
			continue
		}
		flush()
	}
	flush()
	return out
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
	hasWorkingTail := a.hasSel.Get() && !hasPreview && !streamingReply && (a.turnRunning() || !a.backgroundWorking().Empty())
	items := make([]transcriptItem, 0, len(evs)+1)
	if a.showLoadEarlier() {
		items = append(items, transcriptItem{loadEarlier: true})
	}
	preview := a.preview.Peek()
	liveReply := hasPreview && preview != nil &&
		preview.Kind == core.EventMessage && preview.Role == core.RoleAssistant
	mode := a.thinkingMode()
	var prev core.Event
	prevThinking := false
	for _, it := range transcriptLayout(evs, mode) {
		if liveReply && it.group == nil && it.thinking == nil && it.index == live {
			it.preview = true
			it.ev = core.Event{ID: livePreviewID, Kind: preview.Kind, Role: preview.Role, Streaming: preview.Streaming}
		}
		switch {
		case it.thinking != nil:
			it.open = a.thinkingGroupOpen(it.ev.ID)
		case it.group != nil:
			it.open = a.toolGroupOpen(it.ev.ID)
			it.membersOpen = make([]bool, len(it.group))
			for k, e := range it.group {
				it.membersOpen[k] = a.contentDisclosureOpen(e.ID)
			}
		default:
			it.open = a.contentDisclosureOpen(it.ev.ID)
		}
		if mode == thinkingUnified {
			it.prev = prev
			it.afterThinking = prevThinking
		} else {
			it.prev = prevEvent(evs, it.index)
		}
		items = append(items, it)
		if mode == thinkingUnified {
			prevThinking = false
			switch {
			case it.thinking != nil:
				prev = it.ev
				prevThinking = !it.open
			case it.group != nil:
				prev = it.group[len(it.group)-1]
			default:
				prev = it.ev
			}
		}
	}
	// The copy actions belong to the last row of each answer as drawn. In
	// merged thinking mode the collected thinking block sits above the answer,
	// so following the raw event order would move the actions up to the
	// thinking header (or hide them when thinking is hidden).
	spans := make([]core.Event, 0, len(items))
	spanItems := make([]int, 0, len(items))
	liveSpan := -1
	for i := range items {
		it := &items[i]
		if it.loadEarlier || it.working {
			continue
		}
		e := it.ev
		if it.preview {
			if it.index >= 0 && it.index < len(evs) {
				e = evs[it.index]
			}
			liveSpan = len(spans)
		}
		spans = append(spans, e)
		spanItems = append(spanItems, i)
	}
	for k, rc := range replySpans(spans, liveSpan) {
		if rc != nil {
			items[spanItems[k]].reply = rc
		}
	}
	if hasWorkingTail {
		it := transcriptItem{index: len(evs), last: len(evs), working: true}
		if !a.turnRunning() && hasPreview == false && !streamingReply {
			if work := a.backgroundWorking(); !work.Empty() {
				it.background = true
				it.bgProcess, it.bgSubagent = work.Processes, work.Subagents
			}
		}
		items = append(items, it)
	}
	return items
}

// showLoadEarlier reports whether the transcript's first row is the
// "load earlier" control: a paged, non-herdr history with older pages.
func (a *App) showLoadEarlier() bool {
	if !a.hasSel.Get() || !a.transcriptMore.Get() {
		return false
	}
	if _, isRoom := core.RoomIDOf(a.selected.Get()); isRoom {
		return false
	}
	return inventoryOf(a.sourceOf(a.selected.Get().Source).Kind) != inventoryHerdr
}

func (a *App) loadEarlierRow() {
	ui.Row().Style(style.Width(a.proseWidth()), style.AlignSelf(style.Center), style.Justify(style.Center), style.Padding(Space4, a.transcriptGutter())).Children(func() {
		b := a.button(S("history.loadEarlier")).Disabled(func() bool { return a.transcriptOlder.Get() })
		b.OnClick(func() {
			a.loadOlderTranscript()
		})
	})
}

func (a *App) transcriptView(listInset float32, opaque bool) {
	c := ui.Current()
	safeTop := float32(0)
	if a.phone() {
		safeTop = c.SafeArea().Peek().Top
	}
	a.md.WrapCode = !wide()
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill)).OnScroll(func(ev ui.ScrollEvent) bool {
		_, dy := ev.Distance()
		if dy != 0 {
			a.readingTarget = -1
			a.turnJump, a.turnGlide = turnJumpState{}, turnGlide{}
		}
		return false
	}).Children(func() {
		// Banners sit under the header and do not take part in the list's
		// scroll, so an empty or failed read stays readable while the rows
		// scroll beneath it.
		ui.Column().Style(style.Position(style.Absolute), style.Top(listInset), style.Left(0), style.Right(0), style.Bottom(0), style.ZIndex(1)).PassThrough(true).Children(func() {
			ui.DynamicOn(a.transcriptBannersKey, func(string) {
				a.transcriptBanners()
			})
		})
		prose := a.proseWidth()
		readingTop := float32(0)
		rowAtTop := 0
		targetY, targetFound := float32(0), false
		transcript := ui.List(a.transcriptFeed, transcriptItemKey, func(it transcriptItem, r ui.ListRow) {
			if it.loadEarlier {
				a.loadEarlierRow()
				return
			}
			ui.Row().Style(style.Justify(style.Center)).Children(func() {
				if !it.working {
					row := ui.Column().Style(style.Width(prose))
					highlight := it.containsEvent(a.findID)
					if highlight {
						if tint := a.findRowTint(a.findID); tint != style.Transparent {
							row.Style(style.Background(tint), style.Radius(RadiusCard), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motion(MotionQuick)}, Colors: true}))
						}
					}
					row.Children(func() {
						if a.searching.Peek() && a.findID != "" && highlight {
							label := S("search.current")
							if a.findIndex < 0 {
								label = S("search.resultMarker")
							}
							ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.Padding(Space4, 0)).Children(func() {
								ui.Box().Style(style.Width(5), style.Height(5), style.Radius(RadiusPill), style.Background(a.pal.findHighlight()))
								ui.Text(label).Style(style.FontSize(11), style.TextColor(a.pal.Working))
							})
						}
						evs, _ := a.transcriptRows()
						switch {
						case it.thinking != nil:
							a.thinkingGroupRow(it, it.prev, prose)
						case it.group != nil:
							a.toolGroupRow(it, it.prev, prose)
						default:
							a.eventRowReplyAfter(it.ev, it.prev, prose, it.reply, it.afterThinking)
						}
						if it.reply != nil && !(it.ev.Kind == core.EventMessage && it.ev.Role == core.RoleAssistant) {
							a.assistantReplyFooter(core.Event{}, it.reply)
						}
						if it.last == len(evs)-1 && rowStreaming(evs) {
							a.transcriptActivity(S("event.writing"))
						}
					}).DrawOver(func(_ *ui.Painter, r ui.Rect) {
						if a.turnGlide.active && a.turnJump.id != "" && it.ev.ID == a.turnJump.id {
							targetY, targetFound = r.Y, true
						}
						if r.Y <= readingTop && r.Y+r.H > readingTop {
							rowAtTop = max(it.index, rowAtTop)
						}
					})
				} else if it.background {
					a.backgroundTailView(prose)
				} else {
					a.workingTailView(prose)
				}
			})
		})
		a.list = transcript
		// Let MyGo anchor the end while rows are measured. Only a change of
		// content may resume following inside the slack, never a wheel step.
		ui.Watch(func() int { return len(a.transcriptFeed.Get()) }, func(_, _ int) {
			if a.following.Peek() {
				transcript.FollowEnd()
			} else {
				transcript.HoldPlace()
			}
		})
		transcript.Key("transcript").Style(style.Grow(1),
			style.Padding(func() style.Edges {
				gutter := a.transcriptGutter()
				pad := style.Edges{Top: Space16 + listInset, Right: gutter, Bottom: Space16, Left: gutter}
				if !opaque && a.hasSel.Get() {
					pad.Bottom += a.composerOverlayHeight.Get()
				}
				return pad
			}), style.Gap(0), style.Justify(style.Start))
		transcript.TrackScroll(a.transcriptScroll)
		// A glide is done when the scroll stops where it sent it. The scroll
		// stops painting once it is still, so its own signal is what says so.
		ui.Watch(func() bool { return a.transcriptScroll.Scrolling() }, func(moving, was bool) {
			if moving || !was {
				return
			}
			if g := a.turnGlide; g.active && abs32(a.transcriptScroll.Y()-g.destination) <= 2 {
				a.turnGlide = turnGlide{}
			}
		})
		if a.hasPendingScroll {
			a.hasPendingScroll = false
			transcript.HoldPlace()
			transcript.ScrollTo(a.pendingScroll, style.Start)
		}
		transcript.Draw(func(_ *ui.Painter, r ui.Rect) {
			readingTop, rowAtTop = r.Y+safeTop+Space16+1, 0
			targetFound = false
		}).DrawOver(func(_ *ui.Painter, viewport ui.Rect) {
			targetRow := turnRow(a.turnJump.id, a.transcript.Peek())
			if a.turnGlide.active && targetRow >= 0 {
				a.advanceTurnGlide(a.transcriptItemIndex(targetRow), viewport, targetY, targetFound, Space16)
			}
			if a.locateEl.Valid() {
				if r := a.locateEl.Bounds(); r.H > 0 {
					// A target inside an opened group is offset inside the
					// list row; keep it clear of the floating header.
					if dy := r.Y - (listInset + Space16); abs32(dy) > 1 {
						a.list.ScrollBy(dy)
					}
					a.locateEl = ui.Element{}
				}
			}
			if rowAtTop != a.turnAtTop {
				a.turnAtTop = rowAtTop
				if a.turnTop != nil {
					a.turnTop.Set(rowAtTop)
				}
			}
			if jump := &a.turnJump; jump.id != "" && !jump.ready && !a.turnGlide.active {
				jump.first, jump.last = a.list.Visible()
				jump.ready = true
			}
		})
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
		}, func(n, _ [2]float32) {
			a.settleReadingRow()
			if n[1] > 0 && a.readingTarget < 0 && !a.turnGlide.active {
				a.following.Set(n[1]-n[0] <= FollowSlack)
			}
			// A reply growing while a person reads above it must not move
			// their view: the streaming row's height changes the estimate of
			// rows above, which shifts the virtual offset. Put the view back
			// where it was unless the wheel moved it.
			a.maybeLoadOlderTranscript()
		})
	})
}

// transcriptBanners is the state pane, or the error and loading lines above
// the list. It follows rev, so it changes with the load it describes without
// remaking the list.
// transcriptBannersKey describes what the banners and state pane show, not
// the revision that carried it: an unrelated update does not remake an action
// button under the pointer.
func (a *App) transcriptBannersKey() string {
	a.rev.Get()
	evs, live := a.transcriptRows()
	hasPreview := live >= 0
	count := len(evs)
	loadErr := a.visibleLoadErr()
	if a.loading.Get() && count == 0 && !hasPreview {
		return "loading"
	}
	if loadErr != nil && count == 0 && !hasPreview {
		return "error:" + a.historyErrorText(loadErr)
	}
	if a.loadErr.Get() != nil && count == 0 && !hasPreview {
		// A read that failed during a quiet reconnect reads as loading, not as
		// an error, and its reveal is driven by the repo's connection timer.
		return "loading"
	}
	if !a.hasSel.Get() {
		if spec, ok := a.emptySpec(); ok {
			return fmt.Sprintf("spec:%t:%s:%s:%t:%s:%t", ok, spec.title, spec.body, spec.spinner, spec.mark, spec.actions != nil)
		}
		return fmt.Sprintf("none:%t", len(a.client.Sessions()) == 0)
	}
	if count == 0 {
		body := "state.emptyBody"
		if !a.reachable(a.selected.Get()) {
			body = "composer.offlineHint"
		} else if !a.capsOf(a.selected.Get()).Has(core.CapSend) {
			body = "state.emptyReadonlyBody"
		}
		return "empty:" + body
	}
	key := fmt.Sprintf("rows:%t:%t:", loadErr != nil, a.loading.Get() && !a.loadingQuiet)
	if loadErr != nil {
		key += a.historyErrorText(loadErr)
	}
	if a.transcriptMore.Get() {
		if _, isRoom := core.RoomIDOf(a.selected.Peek()); isRoom {
			key += "/roomTruncated"
		} else if inventoryOf(a.sourceOf(a.selected.Peek().Source).Kind) == inventoryHerdr {
			key += fmt.Sprintf("/retry:%t", a.transcriptOlder.Get())
		}
	}
	return key
}

func (a *App) transcriptBanners() {
	evs, live := a.transcriptRows()
	hasPreview := live >= 0
	count := len(evs)
	if a.loading.Peek() && count == 0 && !hasPreview {
		a.statePane(stateSpec{spinner: true, title: S("state.loadingTitle"), body: S("state.loadingBody")})
		return
	}
	if err := a.visibleLoadErr(); err != nil && count == 0 && !hasPreview {
		a.errorPane(err)
		return
	}
	if a.loadErr.Peek() != nil && count == 0 && !hasPreview {
		a.statePane(stateSpec{spinner: true, title: S("state.loadingTitle"), body: S("state.loadingBody")})
		return
	}
	if !a.hasSel.Peek() {
		if spec, ok := a.emptySpec(); ok {
			a.statePane(spec)
			return
		}
		a.statePane(stateSpec{title: S("session.noneSelected"), body: S("session.noneHint"), actions: func() {
			a.primaryButton(S("session.openFirst")).Disabled(len(a.client.Sessions()) == 0).OnClick(func() {
				a.selectFirst()
			})
		}})
		return
	}
	if count == 0 {
		body := S("state.emptyBody")
		if !a.reachable(a.selected.Peek()) {
			body = S("composer.offlineHint")
		} else if !a.capsOf(a.selected.Peek()).Has(core.CapSend) {
			body = S("state.emptyReadonlyBody")
		}
		a.statePane(stateSpec{title: S("state.emptyTitle"), body: body})
		return
	}
	if err := a.visibleLoadErr(); err != nil {
		a.centredNotice(a.historyErrorText(err), a.pal.Blocked)
	}
	if a.loading.Peek() && !a.loadingQuiet {
		ui.Text(S("state.loadingTitle")).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.Padding(Space8, Space24), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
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
	if _, isRoom := core.RoomIDOf(a.selected.Peek()); isRoom {
		if a.transcriptMore.Peek() {
			ui.Row().Style(style.Width(a.proseWidth()), style.AlignSelf(style.Center), style.Padding(Space4, a.transcriptGutter())).Children(func() {
				ui.Text(S("rooms.truncated")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			})
		}
		return
	}
	// Paged histories draw the load-earlier control as the list's first row.
	// What remains here is a failed read's recovery and herdr's retry.
	if a.visibleLoadErr() == nil {
		return
	}
	ui.Row().Style(style.Width(a.proseWidth()), style.AlignSelf(style.Center), style.Padding(Space4, a.transcriptGutter()), style.Gap(Space8), style.MinWidth(0)).Children(func() {
		if a.transcriptMore.Peek() && inventoryOf(a.sourceOf(a.selected.Peek().Source).Kind) == inventoryHerdr {
			button := a.button(S("action.retry")).Disabled(a.transcriptOlder.Peek())
			button.OnClick(func() {
				a.loadOlderTranscript()
			})
		}
		a.noticeChip(S("history.loadFailed"), a.pal.Blocked, "alert")
	})
}
func (a *App) workingTailView(w float32) {
	ui.Column().Style(style.Width(w), style.Padding(Space16, 0, 0, 0)).Children(func() {
		a.transcriptActivity(S("event.processing"))
	})
}

// backgroundTailView is the activity line a conversation keeps while work it
// started is still running with no turn: a background process or a delegated
// subagent. It names how much is alive, because "processing…" would claim a
// turn that already wrote its reply.
func (a *App) backgroundTailView(w float32) {
	work := a.backgroundWorking()
	label := S("event.background")
	if work.Processes > 0 && work.Subagents > 0 {
		label = fmt.Sprintf(S("event.backgroundMixed"), work.Processes, work.Subagents)
	} else if work.Subagents > 0 {
		label = fmt.Sprintf(S("event.backgroundSubagents"), work.Subagents)
	} else if work.Processes > 0 {
		label = fmt.Sprintf(S("event.backgroundProcesses"), work.Processes)
	}
	ui.Column().Style(style.Width(w), style.Padding(Space16, 0, 0, 0)).Children(func() {
		a.transcriptActivity(label)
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

// transcriptGutter is the side margin of the transcript: a phone spends less
// of its narrow width on gutters and gives the reading column the room.
func (a *App) transcriptGutter() float32 {
	if a.phone() {
		return Space12
	}
	return transcriptPad
}

func (a *App) proseWidth() float32 {
	w, _ := windowSize()
	if wide() {
		w -= a.sidebarWidth
	}
	avail := max(0, w-2*a.transcriptGutter())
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
func detailRow(e core.Event) bool {
	return e.Kind == core.EventTool || e.Kind == core.EventThinking || e.Kind == core.EventError
}
func (a *App) eventRow(e core.Event, prev core.Event, w float32) {
	a.eventRowReply(e, prev, w, nil)
}
func (a *App) eventRowReply(e core.Event, prev core.Event, w float32, reply *replyCopy) {
	a.eventRowReplyAfter(e, prev, w, reply, false)
}
func (a *App) eventRowReplyAfter(e core.Event, prev core.Event, w float32, reply *replyCopy, afterThinking bool) {
	c := ui.Current()
	grouped := sameRun(prev, e) || afterThinking
	gap := Space24
	if prev.ID == "" {
		gap = 0
	} else if afterThinking {
		gap = Space4
	} else if grouped {
		gap = Space12
		if detailRow(prev) && detailRow(e) {
			gap = Space4
		}
	}
	if view.IsBubble(e) {
		bubble := ui.Column().Style(style.Width(w), style.Padding(gap, 0, 0, 0), style.Gap(Space4))
		if e.ID == localSentID && !ui.Untrack(c.Preferences).ReduceMotion {
			bubble = enterPose(bubble, style.Transform{Scale: .94, Y: 8}, ui.Animation{Duration: MotionQuick})
		}
		bubbleRadius := RadiusCard
		if a.phone() {
			bubbleRadius = RadiusPanel
		}
		bubble.Children(func() {
			ui.Row().Style(style.Justify(style.End)).Children(func() {
				if len(e.Attachments) == 0 {
					ui.Column().Style(style.MaxWidth(w*.90), style.MinWidth(0), style.Padding(Space12, Space16), style.Radius(bubbleRadius), style.Background(a.pal.Bubble)).Children(func() {
						a.transcriptMarkdown(e)
					})
				} else {
					ui.Column().Style(style.MaxWidth(w*.90), style.MinWidth(0), style.Padding(Space12, Space16), style.Radius(bubbleRadius), style.Background(a.pal.Bubble), style.Gap(Space8)).Children(func() {
						a.eventAttachments(e.Attachments, maxf(0, w*.90-2*Space16))
						if strings.TrimSpace(e.Text) != "" {
							a.transcriptMarkdown(e)
						}
					})
				}
			})
			if !grouped {
				ui.Row().Style(style.Justify(style.End), style.Gap(Space8), style.Align(style.Center), style.MinHeight(a.tapMin())).PassThrough(true).Children(func() {
					a.eventTime(e)
					if text := a.eventMessageText(e); text != "" {
						// A message action is for the pointer and assistive
						// technology, not a tab stop of its own: a long
						// conversation would otherwise put hundreds of copy
						// buttons between the header and the composer.
						b := iconSquare("copy", S("action.copy"), a.tapSize(24)).TabStop(false)
						b.OnClick(func() {
							a.copyText(text)
						})
					}
				})
			}
		})
		return
	}
	ui.Column().Style(style.Width(w), style.Padding(gap, 0, 0, 0), style.Gap(Space8)).Children(func() {
		if !grouped && e.Kind != core.EventTool && e.Kind != core.EventError {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).PassThrough(true).Children(func() {
				a.eventTime(e)
				ui.Spacer()
			})
		}
		switch e.Kind {
		case core.EventTool, core.EventThinking, core.EventError:
			a.foldedRow(e, w)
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
				if len(e.Attachments) > 0 {
					a.eventAttachments(e.Attachments, w)
					if strings.TrimSpace(e.Text) != "" {
						a.transcriptMarkdown(e)
					}
				} else {
					a.transcriptMarkdown(e)
				}
				a.assistantReplyFooter(e, reply)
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
	switch e.Role {
	case core.RoleAssistant:
		opts = &a.replyMarkdown
		opts.WrapCode = a.md.WrapCode
	case core.RoleUser:
		opts = &a.userMarkdown
		opts.WrapCode = a.md.WrapCode
	}
	if e.ID == livePreviewID {
		markdown.Stream(func() string {
			if p := a.preview.Get(); p != nil {
				return p.Text
			}
			return ""
		}, func() bool {
			p := a.preview.Get()
			return p == nil || !p.Streaming
		}, opts)
		return
	}
	source := e.Text
	if highlighted := a.highlightMarkdown(e.ID, e.Text); highlighted != e.Text {
		source = highlighted
	}
	markdown.Stream(source, !e.Streaming, opts)
}
func (a *App) eventTime(e core.Event) {
	if t := view.Clock(e.At); t != "" {
		withTip(ui.Text(t).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3)), e.At.Local().Format(time.DateTime))
	}
}
func (a *App) eventMessageText(e core.Event) string {
	if e.ID == livePreviewID {
		if p := a.preview.Peek(); p != nil {
			return p.Text
		}
		return ""
	}
	return e.Text
}
func eventHasTokens(e core.Event) bool {
	return e.Tokens != nil && (e.Tokens.In != 0 || e.Tokens.Out != 0)
}
func (a *App) eventTokens(e core.Event) {
	if !eventHasTokens(e) {
		return
	}
	a.eventTokensOf(e.Tokens)
}
func (a *App) eventTokensOf(tokens *core.Tokens) {
	in, out := tokens.In, tokens.Out
	exact := fmt.Sprintf(S("event.tokensExact"), view.TokensExact(in), view.TokensExact(out))
	withTip(ui.Textf("%s ↑ %s ↓", view.Tokens(in), view.Tokens(out)).Style(style.FontSize(10), style.TextColor(a.pal.Text3.Alpha(.75))), exact).Unselectable()
}
func (a *App) assistantReplyFooter(e core.Event, reply *replyCopy) {
	text, live, tokens := a.eventMessageText(e), false, e.Tokens
	if reply != nil {
		text, live, tokens = reply.text, reply.live, reply.tokens
	}
	hasTokens := tokens != nil && (tokens.In != 0 || tokens.Out != 0)
	shown := text
	if live {
		shown = a.replyText(reply, e)
	}
	hasCopy := strings.TrimSpace(shown) != ""
	if !hasTokens && !hasCopy {
		return
	}
	footerMin := a.tapMin()
	if a.phone() {
		// Message copy actions are secondary controls on a phone: keep their
		// own compact hit area instead of stretching them to the 44-point bar.
		footerMin = Space32
	}
	ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.MinHeight(footerMin), style.Wrap(true)).PassThrough(true).Children(func() {
		if hasTokens {
			a.eventTokensOf(tokens)
		}
		if hasCopy {
			a.messageActionButton("copy", S("action.copyText"), func() {
				a.copyText(markdownPlainText(a.replyText(reply, e)))
			})
			a.messageActionButton("file", S("action.copyMarkdown"), func() {
				a.copyText(a.replyText(reply, e))
			})
		}
	})
}

// replyText is the whole text the copy actions of a row copy: the answer's
// saved segments plus, while streaming, the preview's current text.
func (a *App) replyText(reply *replyCopy, e core.Event) string {
	if reply == nil {
		return a.eventMessageText(e)
	}
	if !reply.live {
		return reply.text
	}
	live := ""
	if p := a.preview.Peek(); p != nil {
		live = p.Text
	} else if e.Kind == core.EventMessage && e.Role == core.RoleAssistant && e.ID != livePreviewID {
		live = e.Text
	}
	switch {
	case strings.TrimSpace(live) == "":
		return reply.text
	case reply.text == "":
		return live
	}
	return reply.text + "\n\n" + live
}
func (a *App) messageActionButton(name, label string, fn func()) ui.Element {
	b := wordedIconButton(name, label, 11)
	minHeight := a.tapSize(24)
	if a.phone() {
		minHeight = Space32
	}
	b.Style(
		style.MinHeight(minHeight),
		style.Padding(Space4, Space8),
		style.Radius(RadiusControl),
		style.TextColor(a.pal.Text3),
		style.Hover(style.Background(a.pal.hoverWash()), style.TextColor(a.pal.Text2)),
		style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.97)),
	)
	b.TabStop(false)
	b.OnClick(fn)
	return b
}

// thinkingGroupRow draws a turn's collected thinking as one collapsed block at
// the top of its answer; opening it shows every thinking block together.
func (a *App) thinkingGroupRow(it transcriptItem, prev core.Event, w float32) {
	open := it.open
	summary := S("event.thinking")
	if len(it.thinking) > 1 {
		summary = fmt.Sprintf(S("event.thinkingGroup"), len(it.thinking))
	}
	grouped := sameRun(prev, it.ev)
	gap := Space24
	if prev.ID == "" {
		gap = 0
	} else if grouped {
		gap = Space12
		if prev.Kind == core.EventTool || prev.Kind == core.EventThinking {
			gap = Space4
		}
	}
	ui.Column().Style(style.Width(w), style.Padding(gap, 0, 0, 0), style.Gap(Space4)).Children(func() {
		ui.Row().Style(style.Width(w), style.Gap(Space4), style.Align(style.Center)).PassThrough(true).Children(func() {
			row := withTip(ui.Row().Style(style.Width(maxf(0, w-30)), style.Padding(Space8, Space12), style.Radius(RadiusControl), style.Gap(Space8), style.Align(style.Center), style.MinHeight(a.tapMin()), style.Hover(style.Background(a.pal.hoverWash())), style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.992)), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(summary), summary)
			row.Group()
			row.Children(func() {
				a.disclosureChevron(a.thinkingGroupOpen(it.ev.ID), 9, style.GroupHover(style.TextColor(a.pal.Text2)))
				ui.Text(summary).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(a.pal.Text2), style.Grow(1), style.MaxLines(1))
			})
			row.OnClick(func() {
				a.contentMode = 0
				if a.folded == nil {
					a.folded = map[string]bool{}
				}
				a.folded["think:"+it.ev.ID] = !open
				a.holdPlace()
				a.refresh()
			})
		})
		if open {
			ui.Row().Style(style.Width(w), style.Align(style.Stretch), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motion(MotionQuick)}, Colors: true}), style.Enter(style.Opacity(0), style.Y(8))).PassThrough(true).Children(func() {
				ui.Box().Style(style.Width(1), style.Background(a.pal.Hairline), style.Margin(0, Space4, 0, Space12), style.NoShrink(true))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(func() {
					ui.Column().Style(style.Padding(Space8, Space12), style.Radius(RadiusControl), style.Background(a.pal.foldedSurface()), style.BorderWidth(1), style.BorderColor(a.pal.Stroke), style.Gap(Space8)).Children(func() {
						for i, e := range it.thinking {
							if i > 0 {
								ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(a.pal.Stroke))
							}
							block := ui.Column().Style(style.Width(style.Fill))
							block.Children(func() {
								ui.Text(e.Text).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.5)).Selectable()
							})
							if a.locateID == e.ID {
								a.locateEl, a.locateID = block, ""
							}
						}
						ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(a.pal.Stroke))
						a.disclosureFooter(func() {
							row := a.transcriptItemIndex(it.thinkingIdx[0])
							a.collapseContentKey("think:" + it.ev.ID)
							if a.list != nil {
								a.list.ScrollTo(row, style.Start)
							}
						})
					})
				})
			})
		}
	})
}

// toolGroupRow draws a run of consecutive tool calls as one disclosure: the
// header says how many ran, and opening it shows the calls themselves, each
// still opening into its own body.
func (a *App) toolGroupRow(it transcriptItem, prev core.Event, w float32) {
	open := it.open
	summary, names, label := toolGroupSummary(it.group)
	failed := false
	for _, e := range it.group {
		if e.ToolStatus == "failed" || e.ToolStatus == "error" {
			failed = true
			break
		}
	}
	groupInk, iconName := a.pal.Text, "tool"
	if failed {
		// A failed tool stays legible without shouting over the conversation.
		groupInk, iconName = a.pal.Blocked.Alpha(.75), "alert"
	}
	grouped := sameRun(prev, it.ev)
	gap := Space24
	if prev.ID == "" {
		gap = 0
	} else if grouped {
		gap = Space12
		if prev.Kind == core.EventTool || prev.Kind == core.EventThinking {
			gap = Space4
		}
	}
	ui.Column().Style(style.Width(w), style.Padding(gap, 0, 0, 0), style.Gap(Space4)).Children(func() {
		ui.Row().Style(style.Width(w), style.Gap(Space4), style.Align(style.Center)).PassThrough(true).Children(func() {
			row := withTip(ui.Row().Style(style.Width(maxf(0, w-30)), style.Padding(Space8, Space12), style.Radius(RadiusControl), style.Gap(Space8), style.Align(style.Center), style.MinHeight(a.tapMin()), style.Hover(style.Background(a.pal.hoverWash())), style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.992)), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label), label)
			row.Group()
			row.Children(func() {
				a.disclosureChevron(a.toolGroupOpen(it.ev.ID), 9, style.GroupHover(style.TextColor(a.pal.Text2)))
				ui.Icon(icon(iconName)).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.GroupHover(style.TextColor(a.pal.Text2)))
				ui.Text(summary).Style(style.Font("monospace"), style.FontSize(12), style.FontWeight(style.Medium), style.TextColor(groupInk), style.NoShrink(true))
				if names != "" {
					ui.Text(names).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(a.pal.Text3), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
			row.OnClick(func() {
				a.contentMode = 0
				if a.folded == nil {
					a.folded = map[string]bool{}
				}
				a.folded["group:"+it.ev.ID] = !open
				a.holdPlace()
				a.refresh()
			})
		})
		if open {
			// The group is one layer above its calls: a hairline down the left
			// marks the nesting, and the calls sit indented under the header.
			ui.Row().Style(style.Width(w), style.Align(style.Stretch), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motion(MotionQuick)}, Colors: true}), style.Enter(style.Opacity(0), style.Y(8))).PassThrough(true).Children(func() {
				ui.Box().Style(style.Width(1), style.Background(a.pal.Hairline), style.Margin(0, Space4, 0, Space12), style.NoShrink(true))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(func() {
					for _, e := range it.group {
						r := a.foldedRow(e, maxf(0, w-Space24))
						if a.locateID == e.ID && r.Valid() {
							a.locateEl, a.locateID = r, ""
						}
					}
					ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(a.pal.Hairline))
					a.disclosureFooter(func() {
						row := a.transcriptItemIndex(it.index)
						a.collapseContentKey("group:" + it.ev.ID)
						if a.list != nil {
							a.list.ScrollTo(row, style.Start)
						}
					})
				})
			})
		}
	})
}

func (a *App) foldedRow(e core.Event, w float32) ui.Element {
	open := a.contentDisclosureOpen(e.ID)
	label, text := view.EventHeading(e), e.Text
	if e.ChildID != "" && e.Tool == "" {
		label = e.Title
		if label == "" {
			label = S("event.subagent")
		}
		child := core.SessionKey{Source: a.selected.Peek().Source, ID: e.ChildID}
		if session, ok := a.client.Session(child); ok && session.ParentID == a.selected.Peek().ID {
			return a.button(label).Label(S("event.subagent") + " · " + label).OnClick(func() {
				a.open(child)
			})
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
	failed := e.Kind == core.EventError || e.Kind == core.EventTool && (e.ToolStatus == "failed" || e.ToolStatus == "error")
	iconName, iconLabel := "tool", toolName
	if e.Kind == core.EventThinking {
		label = S("event.thinking")
	}
	if e.Kind == core.EventError {
		iconName, iconLabel = "alert", S("event.error")
	}
	labelInk := a.pal.Text2
	if failed {
		labelInk, iconName = a.pal.Blocked.Alpha(.75), "alert"
	}
	header := ui.Row().Style(style.Width(w), style.Gap(Space4), style.Align(style.Center)).PassThrough(true)
	header.Children(func() {
		row := ui.Row().Style(style.Width(maxf(0, w-30)), style.Padding(Space8, Space12), style.Radius(RadiusControl), style.Gap(Space8), style.Align(style.Center), style.MinHeight(a.tapMin()), style.Hover(style.Background(a.pal.hoverWash())), style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.992)), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label)
		row.Group()
		row.Children(func() {
			a.disclosureChevron(a.contentDisclosureOpen(e.ID), 9, style.GroupHover(style.TextColor(a.pal.Text2)))
			if toolName != "" || e.Kind == core.EventError {
				withTip(ui.Icon(icon(iconName)).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3), style.GroupHover(style.TextColor(a.pal.Text2))), iconLabel).Label(iconLabel)
			}
			if !a.searchRichText(label, 12, labelInk) {
				ui.Text(label).Style(style.Font("monospace"), style.FontSize(12), style.FixedLineHeight(16), style.TextColor(labelInk), style.Grow(1), style.MaxLines(1))
			}
		})
		row.OnClick(func() {
			a.contentMode = 0
			if a.folded == nil {
				a.folded = map[string]bool{}
			}
			a.folded[e.ID] = !open
			a.holdPlace()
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
			ui.Column().Style(style.Radius(RadiusControl), style.Background(a.pal.foldedSurface()), style.BorderWidth(1), style.BorderColor(a.pal.Stroke), style.Overflow(style.Clip)).Children(func() {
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
						if e.Kind == core.EventTool || e.Kind == core.EventError {
							st = append(st, style.Font(MonoCode))
						}
						ui.Text(text).Style(st...).Selectable()
					}
				})
				if len(e.Attachments) > 0 {
					ui.Box().Style(style.Padding(Space8, Space12, Space12, Space12)).Children(func() {
						a.eventAttachments(e.Attachments, maxf(0, w-Space24))
					})
				}
				ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(a.pal.Stroke))
				a.disclosureFooter(func() {
					eventIndex := -1
					for i, ev := range a.transcript.Peek() {
						if ev.ID == e.ID {
							eventIndex = i
							break
						}
					}
					nested := false
					if eventIndex >= 0 {
						_, nested = a.toolGroupAt(eventIndex)
					}
					a.collapseContentKey(e.ID)
					if nested {
						a.locateEl, a.locateID = ui.Element{}, e.ID
					} else if eventIndex >= 0 && a.list != nil {
						a.list.ScrollTo(a.transcriptItemIndex(eventIndex), style.Start)
					}
				})
			})
		})
	}
	return header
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
	// Pose rides on the same transition so a pressed control sinks a hair while
	// its wash changes; hover and selection still move nothing because they carry
	// no pose of their own.
	return &ui.Transition{Animation: ui.Animation{Duration: motion(MotionDuration), Ease: ui.EaseOut}, Colors: true, Pose: true}
}

// phoneHeaderMotion is the soft spring the phone header's controls settle
// with: a pressed key sinks a hair and comes back with a little life instead
// of snapping, while the colour wash still eases over the same beat.
func phoneHeaderMotion() *ui.Transition {
	return &ui.Transition{
		Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0.12}},
		Colors:    true,
		Pose:      true,
	}
}

type stateSpec struct {
	mark    string
	spinner bool
	title   string
	body    string
	actions func()
}

func (a *App) statePane(spec stateSpec) {
	ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space12), style.Padding(Space24)).Children(func() {
		if spec.spinner {
			ui.Spinner()
		} else if spec.mark != "" {
			ui.Icon(icon(spec.mark)).Style(style.Width(32), style.Height(32), style.TextColor(a.pal.Text3))
		}
		if spec.title != "" {
			w, _ := windowSize()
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
		sel := a.selected.Peek()
		a.primaryButton(S("conn.retry")).Disabled(a.sourceRetrying[sel.Source]).OnClick(func() {
			k := a.selected.Peek()
			if !a.connected(k) {
				a.retrySource(k.Source)
			} else {
				a.loading.Set(true)
				a.loadingQuiet = false
				a.loadErr.Set(nil)
				a.load(k)
			}
		})
		a.button(S("header.settings")).OnClick(func() {
			a.openSourceSettings(a.selected.Peek().Source)
		})
	}})
}
func (a *App) turnRunning() bool {
	s, ok := a.session()
	return ok && s.Status == core.StatusWorking
}

// backgroundWorking reports the work the open conversation still has running
// after its turn ended, when its runtime can say (Hermes's live-work roster).
// The transcript keeps an activity line while it is non-empty, so a long
// background job does not read as a stopped conversation.
func (a *App) backgroundWorking() core.BackgroundWork {
	if !a.hasSel.Peek() {
		return core.BackgroundWork{}
	}
	if s, ok := a.session(); ok && s.Background != nil {
		return *s.Background
	}
	return core.BackgroundWork{}
}

// toastViewport installs the window's single toast layer. The toolkit's toast
// layer is topmost, above pages, the floating Tasks window and dialogs alike,
// and lives once per window: pages never draw their own copy. Messages raised
// before the view existed are replayed here so they still appear on the first
// frame.
func (a *App) toastViewport() {
	ui.ToastViewportBase(func(v ui.Element) {
		v.Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0),
			style.Bottom(func() float32 { return a.toastBottom() }),
			style.Align(style.Center), style.Gap(Space8),
		)
		// The column spans the window to centre its messages, but only the
		// pills themselves take input: the empty band beside them must leave
		// the controls behind it clickable.
		v.HitTest(func(x, y float32, r ui.Rect) bool { return false })
	}, func(t ui.ToastParts) {
		a.toastElement(t)
	})
	a.liveToasts()
	for i := range a.toasts {
		t := a.toasts[i]
		if t.id == 0 {
			a.toastSeq++
			t.id = a.toastSeq
		}
		if t.uiID == "" {
			t.uiID = fmt.Sprintf("toast-%d", t.id)
		}
		a.toasts[i] = t
		a.showToast(t)
	}
}

// toastBottom keeps the global messages clear of the composer on the chat
// page and inside the floating Tasks window when it is open.
func (a *App) toastBottom() float32 {
	if !a.phone() && a.tasks != nil && a.tasks.open {
		_, h := windowSize()
		ph := h * 0.9
		y0 := (h - ph) / 2
		return h - (y0 + ph) + Space16
	}
	if a.screen.Peek() == ScreenChat && a.hasSel.Peek() && !a.terminalOnly() && !(a.termOpen.Peek() && a.term != nil) {
		return Space16 + a.composerOverlayHeight.Get()
	}
	return Space24
}

// toastElement draws one message of the global layer: a glass pill with an
// optional action and a compact close button, animated in unless Reduce Motion
// is on.
func (a *App) toastElement(t ui.ToastParts) {
	c := ui.Current()
	reduce := c != nil && ui.Untrack(c.Preferences).ReduceMotion
	t.Root.Style(style.Align(style.Center))
	if !reduce {
		anim := ui.Animation{Duration: MotionOverlay, Ease: ui.EaseOut}
		t.Root.Style(
			ui.Animate(&ui.Transition{Animation: anim, Pose: true, Opacity: true}),
			style.Enter(style.Opacity(0), style.Y(12)),
		)
	}
	isErr := t.Type == "error"
	t.Root.Children(func() {
		a.toastPillWith(t.Title, isErr, func(ink style.Color) {
			if t.Action != "" {
				a.toastActionButton(t, ink)
			}
			a.toastCloseButton(t, ink)
		})
	})
}

// toastPill is one message bubble: a glass pill with the same red alert mark
// a failure uses in the toast layer. It is also used by views that have a
// state-backed message to show without inserting a row into their layout.
func (a *App) toastPill(text string, isErr bool) ui.Element {
	return a.toastPillWith(text, isErr, nil)
}

func (a *App) toastPillWith(text string, isErr bool, extra func(ink style.Color)) ui.Element {
	ink := a.pal.Text2
	if isErr {
		ink = a.pal.Blocked
	}
	w, _ := windowSize()
	row := ui.Row().Style(style.MaxWidth(min(560, w-2*Space16)), style.Padding(Space8, Space8, Space8, Space16), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusPill)).OnClick(func() {})
	out := a.floatingSurface(row, a.pal.glassSurface(.78, .74))
	row.Children(func() {
		if isErr {
			ui.Icon(icon("alert")).Style(style.Width(Space16), style.Height(Space16), style.TextColor(ink), style.NoShrink(true))
		}
		ui.Text(text).Style(style.FontSize(12), style.TextColor(ink), style.MinWidth(0), style.Shrink(1))
		if extra != nil {
			extra(ink)
		}
	})
	return out
}

func (a *App) toastActionButton(t ui.ToastParts, ink style.Color) {
	b := t.ActionButton().Label(t.Action)
	b.Style(
		style.MinHeight(0), style.Padding(Space4, Space12), style.Radius(RadiusPill),
		style.Background(a.pal.hoverWash()), style.Hover(style.Background(a.pal.hoverWash())),
		style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.97)), ui.Animate(colourTransition()),
	)
	b.FocusRing(true)
	b.Children(func() {
		ui.Text(t.Action).Style(style.FontSize(12), style.TextColor(ink), style.SingleLine(true))
	})
}

func (a *App) toastCloseButton(t ui.ToastParts, ink style.Color) {
	b := withTip(t.CloseButton().Label(S("toast.dismiss")), S("toast.dismiss"))
	a.styleToastCloseButton(b, ink)
}

func (a *App) toastDismissButton(onClick func(), ink style.Color) {
	b := withTip(ui.ButtonBase().Label(S("toast.dismiss")), S("toast.dismiss")).OnClick(onClick)
	a.styleToastCloseButton(b, ink)
}

func (a *App) styleToastCloseButton(b ui.Element, ink style.Color) {
	b.Style(
		style.Width(20), style.Height(20), style.MinHeight(0), style.Padding(0), style.Radius(RadiusPill),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		style.Hover(style.Background(a.pal.hoverWash())),
		style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.94)), ui.Animate(colourTransition()),
	)
	b.FocusRing(true)
	b.Children(func() {
		ui.Icon(icon("close")).Style(style.Width(12), style.Height(12), style.TextColor(ink))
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
		row := ui.Row().Style(style.Padding(Space8, Space12), style.Radius(RadiusControl), style.Gap(Space8), style.Align(style.Center), style.MinHeight(a.tapMin()), style.Hover(style.Background(a.pal.hoverWash())), style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.992)), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label)
		row.Children(func() {
			a.disclosureChevron(!collapsible || a.contentDisclosureOpen(e.ID), 9)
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
					a.holdPlace()
				}
				a.refresh()
			})
		}
	})
	if collapsible && !open {
		return
	}
	ui.Column().Style(style.Radius(RadiusCard), style.Background(a.pal.foldedSurface()), style.BorderWidth(1), style.BorderColor(a.pal.Stroke), style.Overflow(style.Clip), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motion(MotionQuick)}, Colors: true}), style.Enter(style.Opacity(0), style.Y(8))).Children(func() {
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
