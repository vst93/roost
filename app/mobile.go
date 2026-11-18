package main

// The phone rules (U3 of the UI contract, refactor-roost-ui.md §2.3).
//
// The window is the same tree on both ends — one token set, one component set —
// and what differs is how a *pointer-driven* design behaves when there is no
// pointer and the reader's thumb is 9mm wide. Three facts are the contract's,
// and this file is the only place they are decided:
//
//   - 触控目标 ≥ 48dp: every press target is at least 48 points on its least
//     edge. The desktop's steps are smaller on purpose (a 32-point send circle,
//     a 25-point ghost button, a 22-point agent row are right under a mouse), so
//     the phone lifts them and the desktop keeps them.
//   - 禁用 hover 态: a phone has pressed and selected, not hover. A hover fill
//     that sticks after a tap reads as "this row is selected" when nothing is
//     selected — so on a phone no row or control carries one.
//   - 底部主操作区避开系统栏: the composer keeps space5 under it instead of the
//     desktop's space4 (on top of the safe area ui.SafeArea already pads the
//     root by), and the window's own backdrop is the panel step rather than the
//     near-black background step (the contract's "不许纯黑底": #0B0B0C is
//     11/255, one step above the line, and a phone's bezel makes that read as
//     black). Measured in app/mobile_test.go (frames, in points) and in the
//     browser (scripts/smoke/mobile.mjs, rendered pixels).
//
// "A phone" is the same 700-point breakpoint the session column already uses
// (theme.go's phoneWindow): a narrow window is the phone layout, and a desktop
// window narrowed past it gets the same rules — the reader asked for a column
// that narrow, and 25-point targets are not a reward for it.
//
// The environment is a package variable for the same reason `theme` is: the
// root view sets both (main.go's root), and a helper deep in the tree (a code
// block's Copy button, an approval's choice) has no state to ask. It is an
// accessor, not a snapshot, so a style built from it follows a resize.

import (
	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"
)

// env is the root's environment accessor. Nil until the first window mounts, and
// nil forever in a test that renders one piece of the tree — the fallback below
// is then the desktop, which is the shape the design was drawn at.
var env signal.Accessor[ui.Environment]

// desktopEnv is the fallback: the window main.go opens (1100×800, no insets).
var desktopEnv = ui.Environment{Width: 1100, Height: 800, Scale: 1, FontScale: 1}

// windowEnv is the environment this render is for.
func windowEnv() ui.Environment {
	if env == nil {
		return desktopEnv
	}
	return env.Get()
}

// envStyle builds a style that follows the window: f runs again when the frame
// changes, so the phone rules apply to a window that is resized into one.
func envStyle(f func(ui.Environment) ui.Style) ui.StyleFunc {
	return func() ui.Style { return f(windowEnv()) }
}

// touchMin is the least edge of a press target on a phone (§2.3, 48dp).
const touchMin = 48

// isPhone is the layout's switch: below 700 points the session column is behind
// the header's button (M78-B15) and the touch rules above are in force.
func isPhone(e ui.Environment) bool { return e.Width < phoneWindow }

// tapTarget is a control's least edge: the design's step on a desktop, the
// contract's 48 points on a phone.
func tapTarget(e ui.Environment, edge float32) float32 {
	if isPhone(e) && edge < touchMin {
		return touchMin
	}
	return edge
}

// rowHeightFor is a pressable row's height: never under the 48-point target, and
// never under the design's own step (a session row stays 52).
func rowHeightFor(e ui.Environment, height float32) float32 { return tapTarget(e, height) }

// hoverFor is the fill a row or control shows while the pointer is over it: the
// hover step on a desktop, nothing on a phone (§2.3 — pressed and selected, not
// hover).
func hoverFor(e ui.Environment) *ui.Style {
	if isPhone(e) {
		return nil
	}
	return hoverFill()
}

// bottomClearance is the space a phone keeps under the composer: §2.3's "底部主
// 操作区留 ≥ 96 逻辑像素避让系统栏". The root already pads by the host's safe
// inset (ui.SafeArea), so what is left to add is 96 less that inset — a phone
// whose gesture bar is reported gets less, and one whose host reports nothing
// (the web, the fake host) gets the whole 96.
const bottomClearance = 96

// bottomSpacer is the clearance as a thing that takes room: a fixed-height view
// under the composer that no layout can compress. It is a view and not the
// composer's margin or the root's padding because both of those are what a short
// column gives up first — measured in Chromium, a 96-point margin landed the
// composer's card 18 points from the edge, and a root padding on the phone's
// nested column did not reach the layout at all. A sibling with a height and no
// shrink is the one shape that holds (the transcript list above it grows and
// shrinks; this does not).
func bottomSpacer() ui.Node {
	// A StyleFunc, not a value read once: the height depends on the frame, and a
	// component body runs once — a plain env.Get() here kept the 800×600 the
	// window was built at after the reader narrowed it (measured: the spacer
	// stayed 0 while the window was 640 wide).
	//
	// It carries the window's own fill, not only a height: an empty view with no
	// visual props is flattened away by the framework (it has no box to lay out),
	// and a spacer that is not there is a clearance that is not there.
	return ui.View(ui.ViewProps{Style: ui.StyleFunc(func() ui.Style {
		e := windowEnv()
		return ui.Style{
			Height:     ui.Pt(clearance(e)),
			Shrink:     ui.NoShrink,
			Background: windowBackground(e),
		}
	})})
}

// clearance is that height: 96 less the host's own bottom inset, never under
// space5, and nothing at all on a desktop (which has no system bar to avoid).
func clearance(e ui.Environment) float32 {
	if !isPhone(e) {
		return 0
	}
	bottom := bottomClearance - e.SafeBottom
	if bottom < space5 {
		bottom = space5
	}
	return bottom
}

// composerMargin is the space around the composer: the design's space4 on a
// desktop, and a step tighter on a phone, where the root already keeps the
// clearance below it.
func composerMargin(e ui.Environment) ui.Edges {
	if isPhone(e) {
		return ui.All(space3)
	}
	return ui.All(space4)
}

// headerSurface is the strip over the transcript. It is transparent on a
// desktop (the reading column is the whole pane) and a thin glass band on a
// phone, so the three regions a phone shows — the strip, the transcript, the
// composer card — are three visible tones rather than one flat field (§2.3's
// "功能区之间要有色调区分").
//
// The band is the hover step, not the card step: the composer is also a card,
// and two regions painted the same glass read as one field with a gap in it.
func headerSurface(e ui.Environment) ui.Style {
	if !isPhone(e) {
		return ui.Style{}
	}
	layer := cardGlass(theme.Hover, radiusRow)
	return ui.Style{Background: layer.Background, Gradient: layer.Gradient, Material: layer.Material}
}

// listPaneTint is the session column's tint: the panel step on a desktop (it
// sits beside the window's own background), and the elevated step on a phone,
// where the column *is* the screen and has to read as a surface over the
// backdrop rather than as more of it.
func listPaneTint(e ui.Environment) ui.Color {
	if isPhone(e) {
		return theme.Elevated
	}
	return theme.Panel
}

// windowBackground is the surface behind everything: the background step on a
// desktop, the panel step on a phone (the contract's "不许纯黑底" — and the pane
// glass then has a body to sit on rather than the window's black).
func windowBackground(e ui.Environment) ui.Color {
	if isPhone(e) {
		return theme.Panel
	}
	return theme.Bg
}

// approvalsSharePhone is how much of a phone's height the pending-approval card
// may take. It can hold a command, four choices and a clarify form; unbounded it
// pushed the composer out of the window and the 96-point clearance with it
// (measured: the card ended 18 points from the edge). 45% of 852 is 383 — room
// for two cards, and the composer stays where it was.
const approvalsSharePhone = 0.45

// approvalsMaxPhone is that ceiling for this window.
func approvalsMaxPhone(e ui.Environment) float32 { return e.Height * approvalsSharePhone }

// agentRowHeightNow is one adapter row's height: 22 under a mouse, the 48-point
// target under a thumb.
func agentRowHeightNow(e ui.Environment) float32 { return rowHeightFor(e, agentRowHeight) }

// touchTarget is the size of the one filled control.
func touchTarget(e ui.Environment) float32 { return tapTarget(e, sendButtonSize) }
