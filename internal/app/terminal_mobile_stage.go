package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// screenPaneIDs lists the panes of a split tree in reading order: left/top
// before right/bottom. The phone deck keeps that order when paging between
// terminal boards.
func screenPaneIDs(n *screenNode, out *[]string) {
	if n == nil {
		return
	}
	if n.paneID != "" {
		*out = append(*out, n.paneID)
		return
	}
	screenPaneIDs(n.first, out)
	screenPaneIDs(n.second, out)
}

// mobileDeckPanesFrom resolves a split tree to the live panes it names.
func (a *App) mobileDeckPanesFrom(root *screenNode) []*termPane {
	if root == nil || a.term == nil {
		return nil
	}
	source := a.term.key.Source
	var ids []string
	screenPaneIDs(root, &ids)
	panes := make([]*termPane, 0, len(ids))
	for _, id := range ids {
		if t := a.terms[core.SessionKey{Source: source, ID: id}]; t != nil {
			panes = append(panes, t)
		}
	}
	return panes
}

// mobileDeckPanes is the current phone deck's panes in reading order. A
// single-pane terminal is a deck of one, so the header switcher can still
// open its stage card.
func (a *App) mobileDeckPanes() []*termPane {
	if root := a.screenTree(); root != nil {
		return a.mobileDeckPanesFrom(root)
	}
	if a.term != nil && a.term.original {
		return []*termPane{a.term}
	}
	return nil
}

// mobileDeckIndex returns the pane's position in the deck.
func mobileDeckIndex(panes []*termPane, t *termPane) int {
	for i, p := range panes {
		if p == t {
			return i
		}
	}
	return -1
}

// mobileDeckStageOpen reports whether the phone's terminal switcher is showing.
func (a *App) mobileDeckStageOpen() bool {
	return a.mobileDeckStage != nil && a.mobileDeckStage.Peek()
}

func (a *App) ensureMobileDeckStage() *ui.Signal[bool] {
	if a.mobileDeckStage == nil {
		a.mobileDeckStage = ui.NewSignal(false)
	}
	return a.mobileDeckStage
}

// openMobileDeckStage opens the recents-style switcher for the current tab's
// terminal panes.
func (a *App) openMobileDeckStage() {
	if !a.phone() || !a.originalTerminalVisible() || !a.terminalOnly() {
		return
	}
	a.clearFocusOnPhone()
	if a.mobileDisplayOpen != nil {
		a.mobileDisplayOpen.Set(false)
	}
	a.ensureMobileDeckStage().Set(true)
	a.tapHaptic()
	a.refresh()
}

// closeMobileDeckStage dismisses the switcher without changing the active pane.
func (a *App) closeMobileDeckStage() {
	if a.mobileDeckStage == nil || !a.mobileDeckStage.Peek() {
		return
	}
	a.mobileDeckStage.Set(false)
	a.clearFocusOnPhone()
	a.refresh()
}

// selectMobileDeckPane makes a pane the active board and closes the switcher.
// The deck's selected-position animation runs underneath, so the chosen card
// slides into the centre rather than snapping there.
func (a *App) selectMobileDeckPane(t *termPane) {
	if t == nil {
		return
	}
	a.clearFocusOnPhone()
	if a.term != t {
		a.focusTermPane(t)
	}
	a.tapHaptic()
	a.closeMobileDeckStage()
}

// switchMobileTerminalPane moves to the next or previous pane of the phone
// deck, as a horizontal swipe or the switcher does.
func (a *App) switchMobileTerminalPane(step int) {
	if !a.phone() || step == 0 {
		return
	}
	panes := a.mobileDeckPanes()
	if len(panes) < 2 || a.term == nil {
		return
	}
	at := mobileDeckIndex(panes, a.term)
	if at < 0 {
		return
	}
	next := (at + step + len(panes)) % len(panes)
	if next == at {
		return
	}
	a.focusTermPane(panes[next])
	a.tapHaptic()
}

// mobileLiquidGlassButton is a true liquid-glass round key: refraction, tint
// and the material's rim over the painted backdrop, not a flat tinted tile.
func (a *App) mobileLiquidGlassButton(name, label string, size, glyph float32) ui.Element {
	b := ui.ButtonBase().Style(
		style.Width(size), style.Height(size), style.Radius(RadiusPill),
		style.Align(style.Center), style.Justify(style.Center),
		style.Pressed(style.Scale(.94)), ui.Animate(phoneHeaderMotion()),
	).Label(label).Tooltip(label).FocusRing(true)
	b.Material(iconGlassMaterial{
		a.pal.phoneHeaderGlass(),
		a.pal.phoneHeaderGlassHover(),
		a.pal.phoneHeaderGlassPressed(),
	})
	b = a.pal.phoneChromeLift(b)
	b = glassSheen(b, a.pal, nil)
	b.Children(func() {
		ui.Icon(icon(name)).Style(style.Width(glyph), style.Height(glyph), style.TextColor(a.pal.Text))
	})
	return b
}

// phoneHeaderIconSize is the glyph size shared by the phone header's controls:
// the sidebar key, the pane switch and the overflow. One drawing size keeps
// them reading as one row instead of three different scales.
const phoneHeaderIconSize float32 = 18

// phoneHeaderBareIcon is an icon button living inside a shared glass container
// (the right-hand header capsule): no glass of its own, just a quiet hover and
// pressed wash so it reads as part of the capsule rather than a nested pill.
func (a *App) phoneHeaderBareIcon(name, label string) ui.Element {
	size := a.actionSize()
	b := ui.ButtonBase().Style(
		style.Width(size), style.Height(size), style.Radius(RadiusPill),
		style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		style.Hover(style.Background(a.pal.hoverWash())),
		style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.94)),
		ui.Animate(phoneHeaderMotion()),
	).Label(label).Tooltip(label).FocusRing(true)
	b.Children(func() {
		ui.Icon(icon(name)).Style(
			style.Width(phoneHeaderIconSize), style.Height(phoneHeaderIconSize),
			style.TextColor(a.pal.Text),
		)
	})
	return b
}

func (a *App) mobileLiquidGlassIcon(name, label string, size float32) ui.Element {
	return a.mobileLiquidGlassButton(name, label, size, phoneHeaderIconSize)
}

// mobileDeckStageButton is the liquid-glass key in the phone header that opens
// the stage/recents view. It belongs only to pure terminal pages: an agent
// page with a chat/terminal toggle keeps its two-pane header clean, since
// splitting an agent pane is not encouraged.
func (a *App) mobileDeckStageButton() {
	ui.Show(func() bool {
		a.rev.Get()
		return a.phone() && a.originalTerminalVisible() && a.terminalOnly()
	}, func() {
		b := a.phoneHeaderBareIcon("panes", S("terminal.panes"))
		b.OnClick(func() {
			a.openMobileDeckStage()
		})
	})
}

// mobileDeckStageKey is what the switcher is made from: its open state and the
// pane/layout structure it lists. New splits and closed panes change it, so
// the overlay remakes with the current set of boards; streaming revisions
// leave it alone.
func (a *App) mobileDeckStageKey() string {
	if !a.phone() || a.mobileDeckStage == nil || !a.mobileDeckStage.Get() {
		return ""
	}
	a.rev.Get()
	if a.screen.Get() != ScreenChat || !a.originalTerminalVisible() || !a.terminalOnly() {
		return ""
	}
	panes := a.mobileDeckPanes()
	if len(panes) == 0 || a.term == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(string(a.term.key.Source))
	b.WriteByte('|')
	b.WriteString(a.term.key.ID)
	b.WriteByte('|')
	b.WriteString(a.termLayout.Workspace)
	b.WriteByte('|')
	b.WriteString(a.termLayout.Tab)
	for _, p := range a.termLayout.Panes {
		b.WriteString("|p:")
		b.WriteString(p.ID)
	}
	for _, t := range panes {
		b.WriteString("|t:")
		b.WriteString(t.key.ID)
		b.WriteByte(':')
		b.WriteString(t.pane.Title)
		b.WriteByte(':')
		b.WriteString(t.pane.Agent)
	}
	return b.String()
}

// mobileDeckStageOverlay mounts the terminal switcher above the page and its
// header, keyed by the pane structure so adding or closing a pane refreshes
// the stage cards without remaking them on every stream tick.
func (a *App) mobileDeckStageOverlay() {
	if !a.phone() || a.mobileDeckStage == nil {
		return
	}
	ui.DynamicOn(a.mobileDeckStageKey, func(key string) {
		if key == "" {
			return
		}
		a.mobileDeckStageView()
	})
}

// mobileDeckStageView is the phone's stage/recents view: every pane of the
// current tab as a labelled card with a live preview, with the active board
// marked. Tapping a card switches to it and lets the centre deck animate.
func (a *App) mobileDeckStageView() {
	c := ui.Current()
	panes := a.mobileDeckPanes()
	if len(panes) == 0 {
		return
	}
	safe := c.SafeArea()
	ui.Overlay(func() {
		reduceTransparency := ui.Untrack(c.Preferences).ReduceTransparency
		reduceMotion := ui.Untrack(c.Preferences).ReduceMotion
		anim := ui.Animation{Duration: MotionOverlay, Ease: ui.EaseOut}

		scrim := ui.Column().Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
		).Modal()
		if !reduceTransparency {
			scrim.Material(glass.Blur{Radius: 18})
		}
		if !reduceMotion {
			scrim.Style(
				ui.Animate(&ui.Transition{Animation: anim, Opacity: true}),
				style.Enter(style.Opacity(0)),
			)
		}
		scrim.Children(func() {
			scrimColor := style.RGBA(0, 0, 0, .40)
			if a.pal.isLight() {
				scrimColor = style.RGBA(0, 0, 0, .24)
			}
			ui.Box().Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
				style.Background(scrimColor),
			).OnClick(func() { a.closeMobileDeckStage() })
		})

		content := ui.Column().Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
			style.Gap(Space12),
			style.Dynamic(func() style.Attr {
				area := safe.Get()
				return style.Of(style.Padding(area.Top+Space8, area.Right+Space16, area.Bottom+Space16, area.Left+Space16))
			}),
		)
		if !reduceMotion {
			content.Style(
				ui.Animate(&ui.Transition{Animation: anim, Pose: true, Opacity: true}),
				style.Enter(style.Opacity(0), style.Scale(.97), style.Y(12)),
			)
		}
		content.Children(func() {
			base := a.term
			if base == nil {
				base = panes[0]
			}
			ui.Row().Style(style.Width(style.Fill), style.Height(ToolbarHeight), style.Gap(Space8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				ui.Text(S("terminal.panes")).Style(
					style.FontSize(20), style.FontWeight(style.Bold), style.TextColor(a.pal.Text),
					style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"),
				)
				if base != nil && base.pane.ID != "" && a.splitter(base.key.Source) != nil {
					// Phone panes always page left/right, so the runtime's
					// split direction has no visual meaning here: one split
					// action is enough.
					btn := a.mobileLiquidGlassIcon("split-right", S("pane.splitRight"), a.actionSize())
					btn.Disabled(func() bool {
						a.rev.Get()
						return a.splittingPane || a.splitLimitReached(base.pane)
					})
					btn.OnClick(func() {
						a.splitPane(base.pane, adapter.SplitRight)
					})
				}
				close := a.mobileLiquidGlassIcon("close", S("action.dismiss"), a.actionSize())
				close.OnClick(func() { a.closeMobileDeckStage() })
			})
			// A virtualized list rather than a ScrollView of every card: a long
			// deck scrolls by mounting only the cards near the viewport, not all
			// of them and their previews at once.
			cards := ui.List(panes, func(t *termPane) string { return t.key.ID }, func(t *termPane, _ ui.ListRow) {
				ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, Space12, 0)).Children(func() {
					a.mobileDeckStageCard(t)
				})
			}).RowHeight(186)
			cards.Element = cards.Element.NoOverscroll()
			cards.Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
		})
		content.OverlayShortcut(0, ui.KeyEscape, func() { a.closeMobileDeckStage() })
	})
}

// stagePreviewTTL is how often a stage card's preview text may refresh. The
// switcher lists every pane, so rebuilding every preview on each screen tick
// makes scrolling stutter; a slow tick keeps them live without that cost.
const stagePreviewTTL = 400 * time.Millisecond

// stagePreviewEntry is one cached preview: when it was built and the text.
type stagePreviewEntry struct {
	at   time.Time
	text string
}

// stagePreviewTextFn builds a pane's preview text. Tests swap it to count how
// often the switcher actually rebuilds a preview.
var stagePreviewTextFn = mobileTerminalPreviewText

// stageTick outlives any App: it is the low-frequency clock the stage cards
// subscribe to instead of the app revision, which changes on every stream
// frame.
var stageTick = ui.NewSignal(uint64(0))

// stagePreviewText returns the pane's preview text, rebuilt at most once per
// stagePreviewTTL.
func (a *App) stagePreviewText(t *termPane, now time.Time) string {
	if t == nil {
		return stagePreviewTextFn(t)
	}
	id := identityOf(t.pane)
	id.key = t.key
	if e, ok := a.stagePreviewCache[id]; ok && now.Sub(e.at) < stagePreviewTTL {
		return e.text
	}
	text := stagePreviewTextFn(t)
	if a.stagePreviewCache == nil {
		a.stagePreviewCache = map[terminalIdentity]stagePreviewEntry{}
	}
	a.stagePreviewCache[id] = stagePreviewEntry{at: now, text: text}
	return text
}

// stagePreviewTick is the signal the card previews follow. Reading it while
// the switcher is open arms its timer; a closed switcher leaves no timer
// running, so the tick stops with the page.
func (a *App) stagePreviewTick() uint64 {
	tick := stageTick.Get()
	if a.mobileDeckStageOpen() {
		a.armStagePreviewTick()
	}
	return tick
}

func (a *App) armStagePreviewTick() {
	if a.ctx != nil && a.ctx.Err() != nil {
		return
	}
	a.stageTickMu.Lock()
	if a.stageTickArmed {
		a.stageTickMu.Unlock()
		return
	}
	a.stageTickArmed = true
	a.stageTickMu.Unlock()
	time.AfterFunc(stagePreviewTTL, func() {
		a.stageTickMu.Lock()
		a.stageTickArmed = false
		a.stageTickMu.Unlock()
		if a.ctx != nil && a.ctx.Err() != nil {
			return
		}
		if !a.mobileDeckStageOpen() {
			return
		}
		a.update(func() { bumpStagePreviewTick() })
		a.armStagePreviewTick()
	})
}

// bumpStagePreviewTick advances the preview clock by one step.
func bumpStagePreviewTick() {
	stageTick.Set(stageTick.Peek() + 1)
}

// stageCardDrag tracks one card's horizontal swipe without any reactive state:
// it only feeds the card's paint-time offset while the finger moves.
type stageCardDrag struct {
	active   bool
	moved    bool
	suppress bool
	startX   float32
	startY   float32
	lastX    float32
	lastY    float32
}

// mobileDeckStageCard is one pane in the phone switcher. A swipe left or right
// past the dismiss threshold slides the card away and closes that pane; a
// shorter drag springs back. Tapping still selects the board.
func (a *App) mobileDeckStageCard(t *termPane) {
	label := firstNonEmptyString(t.pane.Title, t.pane.Agent, t.pane.ID)
	if label == "" {
		label = t.key.ID
	}
	winW, _ := windowSize()
	// The keyed stage layer remakes when the pane structure or selection
	// changes, so a card's style follows the selection it was built for and
	// never re-evaluates on a screen tick.
	selected := a.term == t
	border := a.pal.Stroke
	if selected {
		border = a.pal.Accent.Alpha(.80)
	}
	// A long deck only draws preview text near the selected card; a card far
	// off screen fills in on a later tick once it scrolls into view.
	showPreview := true
	if panes := a.mobileDeckPanes(); len(panes) > 8 {
		if sel := mobileDeckIndex(panes, a.term); sel >= 0 {
			at := mobileDeckIndex(panes, t)
			if at < 0 || at-sel > 3 || sel-at > 3 {
				showPreview = false
			}
		}
	}
	offset := ui.NewAnimated(0, ui.Animation{Duration: MotionOverlay, Ease: ui.EaseOut})
	drag := &stageCardDrag{}
	alive := true
	ui.OnCleanup(func() { alive = false })
	closable := a.closable(t.pane)
	const closeSize float32 = 32
	slot := ui.Column().Key("terminal-stage-slot:"+t.key.ID).Style(
		style.Width(style.Fill), style.Height(174), style.NoShrink(true),
		style.Radius(RadiusCard), style.Overflow(style.Clip),
	)
	slot.Children(func() {
		// The danger wash is the feedback under a card while it is swiped
		// away. It stays behind the card instead of becoming a card-sized
		// control of its own.
		ui.Box().Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
			style.Background(a.pal.Danger.Alpha(.24)),
		).IgnoreInput(true).AccessHidden(true)
		card := ui.Column().Key("terminal-stage-card:"+t.key.ID).Role(ui.RoleButton).Focusable().Label(label).Style(
			style.Width(style.Fill), style.Height(style.Fill), style.NoShrink(true),
			style.Radius(RadiusCard), style.Overflow(style.Clip),
			style.Background(a.pal.Panel), style.BorderWidth(1),
			style.BorderColor(border),
			ui.LivePose(ui.AnimatedPose{X: offset}),
		)
		card.OnPointer(func(ev ui.PointerEvent) {
			x, y := ev.Window.X, ev.Window.Y
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				drag.active, drag.moved, drag.suppress = true, false, false
				drag.startX, drag.startY, drag.lastX, drag.lastY = x, y, x, y
				offset.Stop()
			case ui.PointerMove:
				if !drag.active {
					return
				}
				drag.lastX, drag.lastY = x, y
				dx, dy := x-drag.startX, y-drag.startY
				if !drag.moved {
					if absF32(dx) > 12 && absF32(dx) > absF32(dy) {
						drag.moved, drag.suppress = true, true
					} else {
						return
					}
				}
				maxDx := max(float32(120), winW*.72)
				if dx > maxDx {
					dx = maxDx
				}
				if dx < -maxDx {
					dx = -maxDx
				}
				offset.Jump(dx)
			case ui.PointerRelease, ui.PointerCancel:
				if !drag.active {
					return
				}
				drag.active = false
				if !drag.moved {
					return
				}
				dx := drag.lastX - drag.startX
				dy := drag.lastY - drag.startY
				if ev.Kind == ui.PointerRelease && absF32(dx) >= 88 && absF32(dx) > absF32(dy) && a.closable(t.pane) && !a.closingSession {
					dir := float32(1)
					if dx < 0 {
						dir = -1
					}
					offset.Animate(dir*(winW+Space32), ui.Animation{Duration: MotionOverlay, Ease: ui.EaseOut})
					a.impactHaptic()
					a.closeSession(t.pane)
					if c := ui.Current(); c != nil {
						c.After(1200*time.Millisecond, func() {
							if alive && a.terms[t.key] == t && a.mobileDeckStageOpen() {
								offset.Set(0)
							}
						})
					}
					return
				}
				offset.Set(0)
			}
		})
		card.OnClick(func() {
			if drag.suppress {
				drag.suppress = false
				return
			}
			a.selectMobileDeckPane(t)
		})
		headerPad := Space12
		if closable {
			// Leave the floating close key its corner instead of letting the
			// title or the current badge run under it.
			headerPad = Space12 + closeSize + Space4
		}
		card.Children(func() {
			ui.Row().Style(
				style.Width(style.Fill), style.Height(TouchTarget), style.NoShrink(true),
				style.Padding(0, headerPad), style.Gap(Space8), style.Align(style.Center),
			).Children(func() {
				ui.Icon(icon("terminal")).Style(style.Width(14), style.Height(14), style.TextColor(a.pal.Text2), style.NoShrink(true))
				ui.Text(label).Style(
					style.FontSize(FontBodySm), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text),
					style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"),
				).Tooltip(label)
				if selected {
					ui.Text(S("terminal.panesCurrent")).Style(
						style.FontSize(FontLabel), style.FontWeight(style.Semibold), style.TextColor(a.pal.AccentText),
						style.Padding(Space4, Space8), style.Radius(RadiusPill), style.Background(a.pal.AccentTint),
						style.NoShrink(true),
					)
				}
			})
			ui.Column().Style(
				style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Overflow(style.Clip),
				style.Padding(Space4, Space12, Space8, Space12), style.Background(a.pal.Code),
			).Children(func() {
				if !showPreview {
					return
				}
				// A static snapshot of the pane's screen: scrolling the switcher
				// must not re-lay every preview on a timer, and the real terminal
				// stays mounted underneath, so the preview only needs to be a
				// representative frame.
				ui.Text(a.stagePreviewText(t, time.Now())).Style(
					style.Font(mobileMonoFamily()), style.FontSize(9), style.FixedLineHeight(11),
					style.TextColor(a.pal.Text2), style.MaxLines(10),
				)
			})
		})
		if closable {
			// A sibling above the card, not a child of it: the card is itself a
			// button, and a button nested inside a button is not an accessible
			// control of its own.
			close := a.mobileLiquidGlassButton("close", S("pane.close"), closeSize, 14)
			close.Style(style.Position(style.Absolute), style.Right(Space8), style.Top(Space8), style.ZIndex(2))
			close.OnClick(func() {
				a.tapHaptic()
				a.requestCloseSession(t.pane)
			})
		}
	})
}

// mobileTerminalPreviewText returns the tail of a pane's screen for the
// switcher preview. It is static text, not a second grid: the live grid stays
// mounted on the deck below so focus and resize state are never duplicated.
func mobileTerminalPreviewText(t *termPane) string {
	var text string
	if t != nil {
		if t.mobile != nil {
			text = t.mobile.screenText()
		} else {
			text = t.screen.Text
		}
	}
	text = strings.TrimRight(text, " \n\t")
	if text == "" {
		if t != nil && t.readAt.IsZero() {
			return S("terminal.loading")
		}
		return S("terminal.empty")
	}
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	if len(lines) > 10 {
		lines = lines[len(lines)-10:]
	}
	return strings.Join(lines, "\n")
}

// mobileTerminalDeckView draws a phone split screen as a card stage: the
// focused terminal is the large board in the centre, while the other panes
// sit as scaled cards peeking from the sides. Switching animates the whole
// row; swiping or the header's glass switcher moves between boards.
func (a *App) mobileTerminalDeckView(root *screenNode) {
	if a.term == nil {
		return
	}
	panes := a.mobileDeckPanesFrom(root)
	if len(panes) == 0 {
		return
	}
	winW, _ := windowSize()
	cardW := max(float32(1), winW-2*Space8)
	selected := ui.AnimateTo(func() float32 {
		a.rev.Get()
		if i := mobileDeckIndex(panes, a.term); i >= 0 {
			return float32(i)
		}
		return 0
	}, ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.EaseOut})
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Dynamic(func() {
			a.rev.Get()
			if cur := a.term; cur != nil {
				a.terminalStatus(cur, a.terminalPaneState(cur).current)
			}
		})
		deck := ui.Box().Key("mobile-terminal-deck").Style(
			style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Overflow(style.Clip),
		)
		deck.Children(func() {
			for i, t := range panes {
				i, t := i, t
				state := a.watchTerminalScreen(t)
				a.mobileTerminalCard(t, state, i, selected, cardW)
			}
		})
		a.mobileTerminalKeys(a.term)
	})
}

// mobileTerminalCard is one pane of the phone deck. Every card keeps a full
// live grid laid out at the same size; moving between boards is a paint-time
// pose animation, so the grids are never rebuilt and the remote panes do not
// resize while the carousel slides.
func (a *App) mobileTerminalCard(t *termPane, state *ui.Memo[termPaneState], index int, selected *ui.Animated, cardW float32) {
	key := "terminal-card:" + t.key.ID
	label := firstNonEmptyString(t.pane.Title, t.pane.Agent, t.pane.ID)
	if label == "" {
		label = t.key.ID
	}
	focus := func() {
		if a.term != t {
			a.focusTermPane(t)
		}
	}
	card := ui.Column().Key(key).Style(
		style.Position(style.Absolute), style.Left(Space8), style.Right(Space8), style.Top(Space8), style.Bottom(Space8),
		style.MinWidth(0), style.MinHeight(0), style.Overflow(style.Clip),
		style.Radius(RadiusCard), style.Background(a.pal.Panel), style.BorderWidth(1),
		style.Dynamic(func() style.Attr {
			a.rev.Get()
			if a.term == t {
				return style.Of(style.BorderColor(a.pal.Accent.Alpha(.75)), style.ZIndex(3))
			}
			return style.Of(style.BorderColor(a.pal.Stroke), style.ZIndex(1))
		}),
	).OnClick(focus).Role(ui.RoleGroup).Label(label)
	card.Style(
		ui.LivePose(func() style.Transform {
			delta := float32(index) - selected.Get()
			abs := absF32(delta)
			scale := float32(1) - min(abs, 1)*.14
			if abs > 1 {
				scale -= min(abs-1, 2) * .04
			}
			if scale < .72 {
				scale = .72
			}
			return style.Transform{
				X: delta * cardW * .82, Y: min(abs, 2) * 6, Scale: scale,
				OriginX: style.Frac(.5), OriginY: style.Frac(.5),
			}
		}),
		ui.LiveOpacity(func() float32 {
			abs := absF32(float32(index) - selected.Get())
			if abs >= 2.2 {
				return 0
			}
			return max(0, 1-abs*.42)
		}),
	)
	card.Children(func() {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Overflow(style.Clip)).OnClick(focus).Children(func() {
			a.terminalPaneBody(t, state)
		})
	})
}

// openMobileDisplay shows the phone terminal's quick display settings popover
// from the header overflow menu.
func (a *App) openMobileDisplay() {
	if !a.phone() || !a.originalTerminalVisible() {
		return
	}
	a.ensureMobileDisplayOpen().Set(true)
	a.tapHaptic()
	a.refresh()
}

func (a *App) ensureMobileDisplayOpen() *ui.Signal[bool] {
	if a.mobileDisplayOpen == nil {
		a.mobileDisplayOpen = ui.NewSignal(false)
	}
	return a.mobileDisplayOpen
}

// mobileTerminalDisplayPopover mounts the quick display settings as a floating
// glass panel anchored to the overflow button, so the terminal grid stays
// visible and each font/padding choice shows behind it live.
func (a *App) mobileTerminalDisplayPopover(anchor ui.Element) {
	if !a.phone() || !a.originalTerminalVisible() {
		return
	}
	open := a.ensureMobileDisplayOpen()
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		w, _ := windowSize()
		panel.Style(
			style.Width(min(300, max(w-2*Space16, 200))), style.Padding(Space12), style.Gap(Space8),
			style.Radius(RadiusCard), style.Overflow(style.Clip), style.Origin(.94, 0),
		)
		g := a.pal.phoneHeaderGlass()
		g.clarity = .2
		panel.Material(g)
		if !reduceMotionNow() {
			panel.Style(
				ui.Animate(&ui.Transition{
					Animation: ui.Animation{Spring: ui.SpringOptions{Mass: 1, Stiffness: 420, Damping: 34}},
					Pose:      true, Opacity: true,
				}),
				style.Enter(style.Opacity(0), style.Scale(.94), style.Y(-6)),
				style.Exit(style.Opacity(0), style.Scale(.97), style.Y(-4)),
			)
		}
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space8)).Children(func() {
			ui.Text(S("terminal.display")).Style(style.FontSize(FontBodySm), style.FontWeight(style.Semibold), style.TextColor(a.pal.Text), style.Grow(1))
			ui.Text(func() string {
				a.rev.Get()
				if a.term == nil || a.term.mobile == nil || a.term.mobile.sizeSig == nil {
					return ""
				}
				a.term.mobile.sizeSig.Get()
				cols, rows := a.term.mobile.gridSize()
				if cols <= 0 || rows <= 0 {
					return ""
				}
				return fmt.Sprintf("%d × %d", cols, rows)
			}).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3)).Tooltip(S("terminal.resolution")).AccessHidden(true)
		})
		a.phoneTerminalChoice(S("terminal.fontSize"), func(st store.Settings) string {
			return itoa(int(mobileTermFontSize(st.TerminalFontSize)))
		}, terminalFontSizeLabels(), func(i int) {
			size := terminalFontSizePresets[i]
			a.setSettings(func(st *store.Settings) { st.TerminalFontSize = size })
		})
		a.phoneTerminalChoice(S("terminal.padding"), func(st store.Settings) string {
			x, y := mobilePaddingClamp(st.TerminalPaddingX, 16), mobilePaddingClamp(st.TerminalPaddingY, 12)
			return terminalPaddingLabel(x, y)
		}, terminalPaddingLabels(), func(i int) {
			preset := terminalPaddingPresets[i]
			a.setSettings(func(st *store.Settings) {
				st.TerminalPaddingX, st.TerminalPaddingY = preset.x, preset.y
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: Space8})
}

// phoneTerminalChoice draws one labelled preset row in the display sheet: the
// current value and one tappable chip per option, updating live as chosen.
func (a *App) phoneTerminalChoice(title string, current func(store.Settings) string, options []string, onPick func(int)) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space8)).Children(func() {
			ui.Text(title).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.Grow(1))
			ui.Text(func() string {
				a.rev.Get()
				if a.settings == nil {
					return ""
				}
				return current(a.settings.Get())
			}).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3)).AccessHidden(true)
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(Space4), style.Wrap(true)).Children(func() {
			for i, label := range options {
				i := i
				chip := ui.ButtonBase().Style(
					style.Height(TouchTarget), style.MinWidth(TouchTarget), style.Padding(0, Space8),
					style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center),
					style.Pressed(style.Scale(.95)), ui.Animate(colourTransition()),
				).Label(label).KeepFocus()
				chip.Style(style.Dynamic(func() style.Attr {
					a.rev.Get()
					if a.settings != nil && current(a.settings.Get()) == label {
						return style.Of(style.Background(a.pal.AccentTint), style.TextColor(a.pal.AccentText), style.BorderWidth(1), style.BorderColor(a.pal.Accent.Alpha(.5)))
					}
					return style.Of(style.Background(a.pal.Elevated.Alpha(.38)), style.TextColor(a.pal.Text2))
				}))
				chip.Children(func() {
					ui.Text(label).Style(style.FontSize(FontLabel))
				})
				chip.OnClick(func() {
					a.tapHaptic()
					onPick(i)
				})
			}
		})
	})
}

// mobileDeckStageKeyBump forces the keyed stage overlay to rebuild its card
// list after the pane set changed without closing and reopening the overlay.
func (a *App) mobileDeckStageKeyBump() {
	if a.mobileDeckStage != nil && a.mobileDeckStage.Peek() {
		a.refresh()
	}
}
