package app

// Migration helpers for the mygo 1.0 move. Each one stands in for an API the
// retained engine replaced, and each is revisited as its call sites move to
// the 1.0 idiom (signals, states, paint-time values).

import (
	"time"

	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// windowSize reads the window's size once, for the layout decisions the view
// makes as it is built.
func windowSize() (w, h float32) {
	c := ui.Current()
	s := c.Size().Peek()
	return s.Width, s.Height
}

// uiNow is the clock the interface runs on: the window's own clock while one
// is present, so timers armed from background callbacks share the clock the
// frame loop advances (a tester's clock only moves when it advances it).
func (a *App) uiNow() time.Time {
	if a != nil {
		if c := a.viewCtx.Load(); c != nil {
			return c.Now()
		}
	}
	return time.Now()
}

// newLocal makes component-local state: a component runs once in 1.0, so a
// plain value lasts as long as its elements.
func newLocal[T any](init func() T) *T {
	v := init()
	return &v
}

// withGlassMaterial gives a control its material for the resting, hovered and
// pressed pointer states, which 1.0 follows through signals rather than polls.
func withGlassMaterial(el ui.Element, normal, hover, press ui.Material) ui.Element {
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)
	el.OnHover(hovered.Set)
	el.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			pressed.Set(true)
		case ui.PointerRelease, ui.PointerCancel:
			pressed.Set(false)
		}
	})
	return el.MaterialFunc(func() ui.Material {
		if pressed.Get() {
			return press
		}
		if hovered.Get() {
			return hover
		}
		return normal
	})
}

// enterPose fades and scales an overlay in as it first shows, in place of the
// pre-1.0 per-frame pose animation.
func enterPose(el ui.Element, pose style.Transform, a ui.Animation) ui.Element {
	attrs := []style.Attr{ui.Animate(&ui.Transition{Animation: a, Pose: true, Opacity: true})}
	if pose.Scale > 0 {
		attrs = append(attrs, style.Enter(style.Scale(pose.Scale)))
	}
	return el.Style(attrs...)
}

// fadePageIn cross-fades a page as phone navigation moves between the session
// list and a conversation. The pose stays fixed so touching a control while a
// page is arriving never means chasing a moving target; Reduce Motion skips the
// caller entirely so the page is simply present.
func fadePageIn(el ui.Element, a ui.Animation) ui.Element {
	return el.Style(
		ui.Animate(&ui.Transition{Animation: a, Opacity: true}),
		style.Enter(style.Opacity(0)),
	)
}

// pageSwitchFade cross-fades content swapped inside an existing panel, as
// settings moves between preference pages. Reduce Motion skips the wrapper so
// the new page is simply present and never starts at zero opacity.
func pageSwitchFade(el ui.Element) ui.Element {
	if reduceMotionNow() {
		return el
	}
	return fadePageIn(el, ui.Animation{Duration: MotionQuick, Ease: ui.EaseOut})
}

// reduceMotionNow reports the window's Reduce Motion preference at build
// time, for the places that skip an entering pose altogether rather than
// relying on a transition to finish it at once.
func reduceMotionNow() bool {
	c := ui.Current()
	return c != nil && ui.Untrack(c.Preferences).ReduceMotion
}

// popoverEnter is the short scale-and-fade a panel beside its anchor plays
// as it opens. It is empty under Reduce Motion.
func popoverEnter() []style.Attr {
	if reduceMotionNow() {
		return nil
	}
	return []style.Attr{
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: MotionQuick, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
		style.Enter(style.Opacity(0), style.Scale(.98)),
	}
}

// slideDrawerIn slides a side drawer from the leading edge in, and back out
// when it closes. The offset is the drawer's width so it starts and ends
// fully off screen.
func slideDrawerIn(el ui.Element, offset float32, a ui.Animation) ui.Element {
	pose := style.Pose(style.Transform{X: -offset})
	// Slide without fading the whole panel: a large translated surface is far
	// cheaper to composite opaque than one whose every pixel is also blended.
	return el.Style(
		ui.Animate(&ui.Transition{Animation: a, Pose: true}),
		style.Enter(pose),
		style.Exit(pose),
	)
}

// sheetUp raises a bottom sheet into place with a short fade instead of the
// desktop dialog's centered scale.
func sheetUp(el ui.Element, y float32, a ui.Animation) ui.Element {
	return el.Style(
		ui.Animate(&ui.Transition{Animation: a, Pose: true, Opacity: true}),
		style.Enter(style.Opacity(0), style.Y(y)),
	)
}

// withOpenGlassMaterial is withGlassMaterial for a control whose own open
// state also presses it, as the composer's route and context popovers.
func withOpenGlassMaterial(el ui.Element, open *ui.Signal[bool], normal, hover, press ui.Material) ui.Element {
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)
	el.OnHover(hovered.Set)
	el.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			pressed.Set(true)
		case ui.PointerRelease, ui.PointerCancel:
			pressed.Set(false)
		}
	})
	return el.MaterialFunc(func() ui.Material {
		if open.Get() || pressed.Get() {
			return press
		}
		if hovered.Get() {
			return hover
		}
		return normal
	})
}

// navWith builds a sidebar state for tests and callers with a few fields set.
func navWith(mut func(*sidebarState)) sidebarState {
	n := newSidebarState()
	mut(&n)
	return n
}
