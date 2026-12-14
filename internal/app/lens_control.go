package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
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
	lensRise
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
func (a *App) lensControl(rows []lensRow, onPick func(row, option int)) (focused bool) {
	for i := range rows {
		row := rows[i]
		selected := row.selected
		// Create the stack first, then build SegmentedBase inside it. MyGo attaches
		// elements to the current parent at construction time; this keeps the glass
		// track and the crisp-label overlay in one stacking context.
		stack := ui.Box().Style(s.Width(s.Fill), s.MinWidth(0))
		var parts *ui.SegmentedParts
		var track ui.Element

		sig := ui.NewSignal(selected)
		position := ui.NewAnimated(float32(max(selected, 0)), lensSlide)
		glass := ui.NewAnimated(0, lensLand)
		phase := ui.NewSignal(lensRest)

		stack.Children(func() {
			parts = ui.SegmentedBase(sig)
			// The parent owns the available width. The segments share it equally; a
			// minimum on the track itself would make rows with a label beside them
			// overflow their panel.
			track = parts.Group.Key(row.key)
			track.Style(s.Width(s.Fill), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(Space4), s.Padding(Space4), s.Radius(RadiusPill), s.Background(a.pal.lensTrough()))

			// The selected value is canonical for clicks and arrows. The watch
			// retargets the lens from wherever it is, never starting a second
			// flight, and hands the choice to the app.
			target := selected
			land := func(v int) {
				if v < 0 {
					return
				}
				target = v
				if ui.Current().Preferences().ReduceMotion {
					position.Jump(float32(v))
					glass.Jump(0)
					phase.Set(lensRest)
					return
				}
				// Rise at the old choice first: the lens appears where the
				// highlight was, then travels, then sinks into the new one.
				glass.Set(1)
				if glass.Settled() {
					// Animations are off: nothing rises, so the value is
					// already where it was asked to go.
					position.Set(float32(v))
					if position.Settled() {
						glass.Jump(0)
						phase.Set(lensRest)
					} else {
						phase.Set(lensTravel)
					}
					return
				}
				phase.Set(lensRise)
			}
			ui.Watch(func() int { return sig.Get() }, func(v, _ int) {
				if v == selected {
					return
				}
				selected = v
				land(v)
				onPick(i, v)
			})
			// When the lens arrives it contracts and hands the highlight back.
			ui.Watch(func() bool { return position.Settled() }, func(rest, _ bool) {
				if rest && phase.Get() == lensTravel {
					phase.Set(lensLanding)
					glass.Set(0)
				}
			})
			ui.Watch(func() bool { return glass.Settled() }, func(rest, _ bool) {
				if !rest {
					return
				}
				switch phase.Get() {
				case lensRise:
					position.Set(float32(target))
					if position.Settled() {
						glass.Jump(0)
						phase.Set(lensRest)
					} else {
						phase.Set(lensTravel)
					}
				case lensLanding:
					phase.Set(lensRest)
				}
			})
			// The lens is painted by the track itself; the animated values wake
			// the repaint each frame they move.
			ui.Effect(func() {
				position.Get()
				glass.Get()
				phase.Get()
				sig.Get()
				if track.Valid() {
					track.Repaint()
				}
			})

			// Drag: a press on a segment and a move across the track previews
			// the lens under the pointer, and the release commits the option
			// it ends on. The pressed segment keeps the pointer's moves, so
			// they arrive wherever it goes.
			drag := newLocal(func() lensDrag { return lensDrag{segment: -1} })
			track.Children(func() {
				for j, option := range row.options {
					chosen := j == selected
					seg := parts.Segment().Label(option.label).Group()
					j := j
					seg.OnPointer(func(ev ui.PointerEvent) {
						b := track.Bounds()
						switch ev.Kind {
						case ui.PointerPress:
							drag.segment = j
							drag.active = true
							phase.Set(lensTravel)
							position.Jump(lensPointerPosition(ev.Window.X-b.X, b.W, len(row.options)))
							glass.Set(1)
							track.Repaint()
						case ui.PointerMove:
							if !drag.active || drag.segment != j {
								return
							}
							position.Jump(lensPointerPosition(ev.Window.X-b.X, b.W, len(row.options)))
							glass.Set(1)
							track.Repaint()
						case ui.PointerRelease, ui.PointerCancel:
							if !drag.active || drag.segment != j {
								return
							}
							drag.active = false
							picked := int(math.Round(float64(position.Peek())))
							if ev.Kind == ui.PointerCancel || picked == sig.Peek() {
								land(sig.Peek())
								return
							}
							drag.segment = -1
							sig.Set(min(max(picked, 0), len(row.options)-1))
						}
					})
					seg.Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.NoShrink(true), s.MinHeight(a.actionSize()),
						s.Justify(s.Center), s.Align(s.Center), s.Radius(RadiusPill), s.Padding(0, Space4), s.Background(s.Transparent))
					if !chosen {
						seg.Style(s.Hover(s.Background(a.pal.Hover.Alpha(.58))))
					}
					seg.FocusRing(true)
					if seg.Focused() {
						focused = true
					}
					if chosen && row.focusSelected {
						seg.AutoFocus()
					}
					if option.tooltip != "" {
						seg.Tooltip(option.tooltip)
					}
					resting := func() bool { return phase.Get() == lensRest && glass.Get() <= .01 }
					chosenResting := func() bool { return sig.Get() == j && resting() }
					ink := s.Of(s.TextColor(a.pal.Text2), s.When(chosenResting, s.TextColor(a.pal.Text)), s.GroupHover(s.TextColor(a.pal.Text)))
					seg.Children(func() {
						if option.glyph != "" {
							ui.Icon(icon(option.glyph)).Style(s.Width(Space16), s.Height(Space16), ink)
							return
						}
						ui.Text(option.label).Style(s.FontSize(FontLabel), ink, s.MaxLines(1))
					})
				}
			})

			track.Draw(func(p *ui.Painter, r ui.Rect) {
				if phase.Peek() == lensRest && sig.Peek() >= 0 {
					a.paintLensHighlight(p, r, float32(sig.Peek()), len(row.options))
				}
			}).DrawOver(func(p *ui.Painter, r ui.Rect) {
				pos, g := position.Peek(), glass.Peek()
				if phase.Peek() != lensRest || g > .01 {
					a.paintLensGlass(p, r, pos, len(row.options), max(g, .01))
				}
			})
			// The overlay redraws labels after the Clear shader samples them.
			ui.Show(func() bool { return phase.Get() != lensRest || glass.Get() > .01 }, func() {
				a.lensLabelOverlay(row, true)
			})
		})
	}
	return focused
}

// lensLabelOverlay redraws labels after the Clear shader. The original labels stay in the
// interactive segments, so the shader samples real glyphs and produces the material's lens
// distortion; this pass restores crisp text on top of that sampled image. It is built only while
// moving, so the resting state has one copy of every label.
func (a *App) lensLabelOverlay(row lensRow, moving bool) {
	ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Gap(Space4), s.Padding(Space4), s.Align(s.Stretch)).
		PassThrough(true).IgnoreInput(true).AccessHidden(true).Children(func() {
		for _, option := range row.options {
			cell := ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Shrink(1), s.MinHeight(a.actionSize()), s.Radius(RadiusPill), s.Padding(0, Space4), s.Align(s.Center), s.Justify(s.Center))
			ink := a.pal.Text2
			if !moving {
				ink = a.pal.Text
			}
			cell.Children(func() {
				if option.glyph != "" {
					ui.Icon(icon(option.glyph)).Style(s.Width(Space16), s.Height(Space16), s.TextColor(ink))
					return
				}
				ui.Text(option.label).Style(s.FontSize(FontLabel), s.TextColor(ink), s.MaxLines(1))
			})
		}
	})
}

func (a *App) paintLensHighlight(p *ui.Painter, r ui.Rect, position float32, count int) {
	box, radius := lensBox(r, position, count, 0)
	p.Fill(box, a.pal.lensChosen(), radius)
}

func (a *App) paintLensGlass(p *ui.Painter, r ui.Rect, position float32, count int, amount float32) {
	box, radius := lensBox(r, position, count, amount)
	a.pal.lensGlass().PaintMaterial(p, box, [4]float32{radius, radius, radius, radius})
	// Clear glass is intentionally low-tint. On a small, uniform trough its shader
	// has little color variation to catch the eye, so add a restrained moving sheen
	// after the material. The backdrop, bezel and refraction still come from mygo's
	// Clear shader; this only makes the light traveling over the surface legible.
	alpha := float32(.10)
	if p.Theme().Dark {
		alpha = .075
	}
	p.FillGradient(box, ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: s.RGBA(255, 255, 255, alpha), At: 0},
			{Color: s.Transparent, At: .22},
			{Color: s.Transparent, At: 1},
		},
	}, radius)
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

func (p Palette) lensChosen() s.Color { return p.Selected }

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

func (p Palette) lensTrough() s.Color {
	if p.isLight() {
		return s.RGBA(0, 0, 0, .05)
	}
	return s.RGBA(255, 255, 255, .07)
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
