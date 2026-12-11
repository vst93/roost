package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// lensControl is the shared control used by facets, settings and quick settings.
//
// Its resting state is deliberately simple: the selected option owns a solid highlight. When
// the value changes that highlight disappears, and one clear lens travels from the old option to
// the new one. The lens grows while it travels and gives the labels beneath it the glass effect;
// after it arrives it contracts and hands the highlight back to the selected option.
//
// This is the same state model as liquidglass's GlassLens. The glass is a travelling overlay,
// not a permanently visible capsule painted inside every segment.

type lensOption struct {
	key     string
	label   string
	glyph   string
	tooltip string
}

type lensRow struct {
	key           string
	options       []lensOption
	selected      int
	focusSelected bool
}

// lensMotion is the single owner of the transition phase. The position and glass channels are
// implementation details; phase prevents a settled frame from re-arming the same flight after a
// rebuild or a rapid second selection.
type lensMotion struct {
	target int
	phase  lensMotionPhase
}

type lensMotionPhase uint8

const (
	lensRest lensMotionPhase = iota
	lensTravel
	lensLanding
)

type lensDrag struct {
	active   bool
	segment  int
	position float32
}

const (
	// These are the proportions used by the reference GlassLens: a lens grows beyond its
	// option while travelling, then returns to the option's resting size.
	lensTravelWidth  = float32(.12)
	lensTravelHeight = float32(.35)
)

var (
	// The reference's default tempo is about .38s: one ease-out trip followed by a
	// short hand-off back to the flat highlight.
	lensSlide = ui.Animation{Duration: 380 * time.Millisecond, Ease: ui.EaseOut}
	lensLand  = ui.Animation{Duration: 100 * time.Millisecond, Ease: ui.EaseOut}
)

// lensControl builds one trough per row. A row whose selected value is -1 has no highlight;
// this matters for facets whose options wrap onto multiple lines. During a drag the lens is a
// continuous pointer preview; the value commits only when the press is released.
func (a *App) lensControl(c *ui.Context, rows []lensRow, onPick func(row, option int)) (focused bool) {
	for i := range rows {
		row := rows[i]
		selected := max(row.selected, 0)
		parts := ui.SegmentedBase(c.Key(row.key), &selected, len(row.options))
		// The parent owns the available width. The segments share it equally; a
		// minimum on the track itself would make rows with a label beside them
		// overflow their panel.
		track := parts.Track.FillWidth().MinWidth(0).MaxWidthPercent(100).
			Gap(Space4).Padding(Space4).Radius(RadiusPill).
			Background(a.pal.lensTrough())

		picked := -1
		ended := false
		drag := ui.Local(track, "lens-drag", func() lensDrag {
			return lensDrag{segment: -1}
		})
		segments := make([]ui.Element, len(row.options))
		motion := ui.Local(track, "lens-motion", func() lensMotion { return lensMotion{target: row.selected} })
		moving := motion.phase != lensRest || motion.target != row.selected

		track.Children(func() {
			for j, option := range row.options {
				chosen := j == row.selected
				seg := parts.Segment(j).Label(option.label).
					Grow(1).Basis(0).MinWidth(0).Shrink(1).MinHeight(a.actionSize()).Radius(RadiusPill).
					Padding(0, Space4).Background(ui.Transparent)
				segments[j] = seg

				dx, _, held := seg.Dragged()
				if held {
					drag.segment = j
					if dx != 0 {
						drag.active = true
					}
				}
				if _, _, done := seg.DragEnded(); done {
					drag.segment = j
					ended = true
					drag.active = true
				}

				// A click or arrow may have changed the canonical selected index during
				// this build. Hide the old fill in that same frame; the state machine
				// advances once below after all input is read.
				labelMoving := moving || drag.active || (row.selected >= 0 && selected != row.selected)
				ink := a.pal.Text2
				if chosen && !labelMoving {
					ink = a.pal.Text
				} else if seg.Hovered() || seg.Pressed() {
					ink = a.pal.Text
				}
				if seg.FocusVisible() {
					seg.FocusRing(true)
				}
				if seg.Focused() {
					focused = true
				}
				if chosen && row.focusSelected {
					seg.Focus()
				}
				if option.tooltip != "" {
					seg.Tooltip(option.tooltip)
				}
				seg.Children(func() {
					if option.glyph != "" {
						ui.Icon(c, icon(option.glyph)).Size(Space16, Space16).TextColor(ink)
						return
					}
					text := ui.Text(c, option.label).FontSize(FontLabel).TextColor(ink).MaxLines(1)
					if chosen && !labelMoving {
						text.Bold()
					}
				})

				if !drag.active && (seg.Pressed() || seg.Clicked()) && !chosen {
					picked = j
				}
			}
		})

		// The track's radio state is canonical for clicks and arrows. Read it after
		// the children so a rebuild cannot overwrite the first selection.
		if !drag.active && row.selected >= 0 && selected != row.selected {
			picked = selected
		}

		if drag.active || ended {
			if drag.segment >= 0 && drag.segment < len(segments) {
				// The pressed segment keeps pointer capture. Its local pointer position
				// remains continuous even while the pointer is between siblings.
				px, _, _ := segments[drag.segment].PointerPosition()
				b := segments[drag.segment].Bounds()
				worldX := b.X + px
				drag.position = lensPointerPosition(worldX-track.Bounds().X, track.Bounds().W, len(row.options))
			}
			if ended {
				picked = int(math.Round(float64(drag.position)))
			}
		}

		if row.selected >= 0 {
			// Exactly one state-machine advance per row and frame. Calling it both
			// before and after Children re-armed the channels and caused flicker.
			a.lensOn(c, track, row.key, row.selected, len(row.options), drag.active, drag.position)
		}
		if picked >= 0 && picked != row.selected {
			onPick(i, picked)
		}
		if ended {
			drag.active = false
			drag.segment = -1
		}
	}
	return focused
}

// lensOn advances exactly one state machine per frame. Dragging uses Jump so the lens follows
// the pointer; a committed value uses one ease-out position animation and one short landing.
func (a *App) lensOn(c *ui.Context, track ui.Element, key string, index, count int, dragging bool, dragPosition float32) bool {
	motion := ui.Local(track, "lens-motion", func() lensMotion { return lensMotion{target: index} })
	positionKey := "lens-position-" + key
	glassKey := "lens-glass-" + key

	if dragging {
		position := track.Jump(positionKey, dragPosition)
		track.Jump(glassKey, 1)
		motion.phase = lensTravel
		track.Draw(func(p *ui.Painter, r ui.Rect) {
			a.paintLensGlass(p, r, position, count, 1)
		})
		return true
	}

	if c.Preferences().ReduceMotion {
		position := track.Jump(positionKey, float32(index))
		track.Jump(glassKey, 0)
		motion.target, motion.phase = index, lensRest
		track.Draw(func(p *ui.Painter, r ui.Rect) {
			a.paintLensHighlight(p, r, position, count)
		})
		return false
	}

	position := track.AnimateTo(positionKey, float32(index), lensSlide)
	if motion.target != index {
		// Retarget from the channel's current position. A new choice during an
		// existing flight replaces that flight; it never starts a second one.
		motion.target, motion.phase = index, lensTravel
		track.Jump(glassKey, 1)
	} else if motion.phase == lensRest && !track.Settled(positionKey) {
		// This is the release path: dragging left the position between options,
		// so the next settled value must still travel before it can land.
		motion.phase = lensTravel
		track.Jump(glassKey, 1)
	}

	glassAmount := float32(0)
	switch motion.phase {
	case lensTravel:
		glassAmount = 1
		if track.Settled(positionKey) {
			motion.phase = lensLanding
			track.Jump(glassKey, 1)
		}
	case lensLanding:
		glassAmount = track.AnimateTo(glassKey, 0, lensLand)
		if track.Arrived(glassKey) || glassAmount <= .01 {
			motion.phase = lensRest
			glassAmount = 0
		}
	}

	moving := motion.phase != lensRest || glassAmount > .01
	// Draw runs before the track's children. The Clear material therefore samples
	// the trough and page behind it, while the option labels are painted afterwards
	// and remain crisp instead of being blurred by their own lens. Keep this as one
	// callback: Element.Draw has one slot, and separate callbacks would overwrite
	// one another while the state is moving.
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		if moving && glassAmount > .01 {
			a.paintLensGlass(p, r, position, count, glassAmount)
			return
		}
		if !moving {
			a.paintLensHighlight(p, r, position, count)
		}
	})
	return moving
}

func (a *App) paintLensHighlight(p *ui.Painter, r ui.Rect, position float32, count int) {
	box, radius := lensBox(r, position, count, 0)
	p.Fill(box, a.pal.lensChosen(), radius)
}

func (a *App) paintLensGlass(p *ui.Painter, r ui.Rect, position float32, count int, amount float32) {
	box, radius := lensBox(r, position, count, amount)
	a.pal.lensGlass().PaintMaterial(p, box, [4]float32{radius, radius, radius, radius})
}

// lensBox uses the segment's center and size. The resting highlight and the travelling glass
// therefore share a geometry; the only difference while travelling is the reference lens's
// 12% width and 35% height swell.
func lensBox(r ui.Rect, position float32, count int, amount float32) (ui.Rect, float32) {
	inset, gap := Space4, Space4
	width := max(0, (r.W-2*inset-gap*float32(count-1))/float32(count))
	height := max(0, r.H-2*inset)
	left := r.X + inset + position*(width+gap)
	centerX := left + width/2
	centerY := r.Y + inset + height/2
	w := width * (1 + lensTravelWidth*amount)
	h := height * (1 + lensTravelHeight*amount)
	box := ui.Rect{X: centerX - w/2, Y: centerY - h/2, W: w, H: h}
	return box, h / 2
}

func (p Palette) lensChosen() ui.Color { return p.Selected }

// lensGlass is transparent Clear glass. It keeps the shader's bezel and rim so the moving
// shape reads as liquid, while lensControl paints it before the option labels so those labels
// remain sharp.
func (p Palette) lensGlass() chromeGlass {
	return chromeGlass{
		tint:        p.Elevated.Alpha(ifLight(p.isLight(), .015, .012)),
		rim:         p.glassRim().Alpha(.24),
		refract:     true,
		clear:       true,
		clarity:     .92,
		transparent: true,
	}
}

func ifLight(light bool, yes, no float32) float32 {
	if light {
		return yes
	}
	return no
}

func (p Palette) lensTrough() ui.Color {
	if p.isLight() {
		return ui.RGBA(0, 0, 0, .05)
	}
	return ui.RGBA(255, 255, 255, .07)
}

func lensControlMinWidth(options []lensOption) float32 {
	width := float32(0)
	for _, option := range options {
		width = max(width, float32(len([]rune(option.label))*7+20))
	}
	return max(96, width*float32(len(options)))
}

func lensPointerPosition(x, width float32, count int) float32 {
	if count <= 1 {
		return 0
	}
	inset, gap := Space4, Space4
	slot := max(0, (width-2*inset-gap*float32(count-1))/float32(count))
	if slot+gap <= 0 {
		return 0
	}
	return max(0, min(float32(count-1), (x-inset-slot/2)/(slot+gap)))
}
