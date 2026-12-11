package app

import (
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

// lensMotion is kept on the track so a rebuilt row keeps its animation identity. from is the
// position at which the current flight began; target is the selected option the flight will land
// on. The pointer is intentionally local to each row: facets can have more than one line.
type lensMotion struct {
	target   int
	from     float32
	inFlight bool
	settling bool
}

type lensDrag struct {
	active bool
}

const (
	// These are the proportions used by the reference GlassLens: a lens grows beyond its
	// option while travelling, then returns to the option's resting size.
	lensTravelWidth  = float32(.12)
	lensTravelHeight = float32(.35)
)

var (
	lensOpen = ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut}
	lensLand = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}
)

// lensControl builds one trough per row. A row whose selected value is -1 has no highlight;
// this matters for facets whose options wrap onto multiple lines.
func (a *App) lensControl(c *ui.Context, rows []lensRow, onPick func(row, option int)) (focused bool) {
	for i := range rows {
		row := rows[i]
		selected := max(row.selected, 0)
		parts := ui.SegmentedBase(c.Key(row.key), &selected, len(row.options))
		track := parts.Track.Gap(Space4).Padding(Space4).Radius(RadiusPill).
			Background(a.pal.lensTrough())

		moving := false
		if row.selected >= 0 {
			moving = a.lensOn(c, track, row.key, row.selected, len(row.options))
		}

		var picked = -1
		var ended bool
		segments := make([]ui.Element, len(row.options))
		drag := ui.Local(track, "lens-drag", func() lensDrag { return lensDrag{} })
		track.Children(func() {
			for j, option := range row.options {
				chosen := j == row.selected
				seg := parts.Segment(j).Label(option.label).
					Grow(1).Basis(0).MinHeight(a.actionSize()).Radius(RadiusPill).
					Padding(0, Space4).Background(ui.Transparent)
				segments[j] = seg
				dx, dy, held := seg.Dragged()
				if held && (dx != 0 || dy != 0) {
					drag.active = true
				}
				if _, _, done := seg.DragEnded(); done {
					ended = true
				}

				ink := a.pal.Text2
				if chosen && !moving {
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
					if chosen && !moving {
						text.Bold()
					}
				})

				// A quick click changes the value at once, while the shared lens animates from
				// this segment. Dragged presses report the segment currently under the pointer.
				if (seg.Pressed() || seg.Clicked()) && !chosen {
					picked = j
				}
			}
		})
		// SegmentedBase owns the radio state and updates selected for clicks and
		// arrow keys. Read that canonical value once after its children are built;
		// relying only on each segment's Clicked signal misses a click when the
		// panel is rebuilt by the first selection change.
		if row.selected >= 0 && selected != row.selected {
			picked = selected
		}
		if drag.active {
			// The pressed segment remains the input handler after the pointer leaves it.
			// The track tracks that pointer and maps its window coordinate back to the
			// sibling currently under it.
			px, _, _ := track.PointerPosition()
			worldX := track.Bounds().X + px
			for k, other := range segments {
				b := other.Bounds()
				if worldX >= b.X && worldX <= b.X+b.W {
					picked = k
					break
				}
			}
		}
		if picked >= 0 && picked != row.selected {
			onPick(i, picked)
		}
		if ended {
			drag.active = false
		}
	}
	return focused
}

// lensOn paints the two states of the selected option:
//
//   - Draw: the solid resting highlight below the labels;
//   - DrawOver: the clear travelling lens above the labels, so its material can bend what it
//     passes, as the reference implementation's canvas does.
//
// The lens is centered on the option it is passing. Its width and height swell while moving;
// it does not follow the earlier, incorrect model of a capsule thrown upward on a sine curve.
func (a *App) lensOn(c *ui.Context, track ui.Element, key string, index, count int) bool {
	motion := ui.Local(track, "lens-motion", func() lensMotion {
		return lensMotion{target: index}
	})
	positionKey := "lens-position-" + key
	glassKey := "lens-glass-" + key

	if c.Preferences().ReduceMotion {
		position := track.Jump(positionKey, float32(index))
		motion.target = index
		motion.from = position
		motion.inFlight = false
		motion.settling = false
		track.Draw(func(p *ui.Painter, r ui.Rect) {
			a.paintLensHighlight(p, r, position, count)
		})
		return false
	}

	changed := motion.target != index
	position := track.AnimateTo(positionKey, float32(index), ui.Snappy)
	if changed {
		// Retarget from the position currently under the lens. This is important when a
		// person changes the value again before the first flight has landed.
		motion.from = position
		motion.target = index
		motion.inFlight = true
		motion.settling = false
		track.Jump(glassKey, 0)
	}

	glassAmount := float32(0)
	if motion.inFlight {
		if motion.settling {
			glassAmount = track.AnimateTo(glassKey, 0, lensLand)
			if track.Arrived(glassKey) || glassAmount <= .01 {
				motion.inFlight = false
				motion.settling = false
				glassAmount = 0
			}
		} else {
			glassAmount = track.AnimateTo(glassKey, 1, lensOpen)
			if track.Arrived(positionKey) || track.Settled(positionKey) {
				// Keep the glass fully open for the hand-off, then animate its contraction.
				motion.settling = true
				track.Jump(glassKey, 1)
				glassAmount = track.AnimateTo(glassKey, 0, lensLand)
			}
		}
	}

	moving := motion.inFlight || !track.Settled(positionKey) || glassAmount > .01
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		if !moving {
			a.paintLensHighlight(p, r, position, count)
		}
	})
	track.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if moving && glassAmount > .01 {
			a.paintLensGlass(p, r, position, count, glassAmount)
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

// lensChosen is the opaque resting highlight. The chosen option is a flat fill when still;
// glass is reserved for the transition itself.
func (p Palette) lensChosen() ui.Color {
	return p.Selected
}

// lensGlass is a clear lens, rather than a regular frosted pane. Its low tint keeps the
// labels and trough visible while the shader's refraction and rim make the moving state legible.
func (p Palette) lensGlass() chromeGlass {
	surface := p.glassSurface(.10, .08)
	surface.tint = p.Elevated.Alpha(ifLight(p.isLight(), .10, .08))
	surface.rim = p.glassRim().Alpha(.30)
	surface.clear = true
	return surface
}

func ifLight(light bool, yes, no float32) float32 {
	if light {
		return yes
	}
	return no
}

// lensTrough is a flat track. The travelling lens is the only material on it.
func (p Palette) lensTrough() ui.Color {
	if p.isLight() {
		return ui.RGBA(0, 0, 0, .05)
	}
	return ui.RGBA(255, 255, 255, .07)
}

// Keep the compile-time contract visible to tests and to future callers that need the same
// reference proportions.
var _ = lensTravelWidth
