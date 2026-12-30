package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// dragSpring is the quick, lightly bouncy settle used when a dragged row
// crosses another and the rows make room for it. The homepage sidebar and the
// tasks sidebar share it so a drag feels the same wherever it happens.
var dragSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond, Bounce: 0.06}}

// dragLiftedPose is the pose of a row held by the pointer: it follows the
// pointer and grows slightly, so it reads as picked up.
func dragLiftedPose(y float32) s.Transform {
	return s.Transform{Y: y, Scale: 1.015}
}

// dragLiftedShadow is the raised shadow a lifted row casts over the list.
func (a *App) dragLiftedShadow() s.BoxShadow {
	return s.BoxShadow{X: 0, Y: 6, Blur: Space16, Spread: 0, Color: a.pal.Shadow.Alpha(.24)}
}

// styleDragRow gives a reorderable row the shared drag look: grab cursor,
// lifted pose, elevated fill, raised shadow and z-index. lifted reports whether
// this row is the one being dragged; pose returns its transform; resting, when
// set, is the fill the lifted fill temporarily replaces.
func (a *App) styleDragRow(row ui.Element, lifted func() bool, pose func() s.Transform, resting func() s.Color) {
	row.Style(
		s.Cursor(func() s.CursorShape {
			if lifted() {
				return s.CursorGrabbing
			}
			return s.CursorGrab
		}),
		ui.LivePose(pose),
		s.ZIndex(func() int {
			if lifted() {
				return 10
			}
			return 0
		}),
		s.Dynamic(func() s.Attr {
			if lifted() {
				return s.Background(a.pal.Elevated)
			}
			if resting != nil {
				return s.Background(resting())
			}
			return s.Of()
		}),
		s.Shadow(func() s.BoxShadow {
			if lifted() {
				return a.dragLiftedShadow()
			}
			return s.BoxShadow{}
		}),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: motion(MotionQuick), Ease: ui.EaseOut},
			Colors:    true, Shadow: true,
		}),
	)
}
