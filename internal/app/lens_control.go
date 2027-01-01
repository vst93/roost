package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// lensControl is the shared glass segmented control used by facets, settings
// and quick settings. It is the same liquid-glass switch as the phone's module
// dock: one translucent, faintly accent-tinted lens sits behind the segments
// at rest and springs to a newly chosen option while the choice changes,
// swelling as it travels. The track is the same segmented glass capsule.
//
// The control is also a slider. A press anywhere in the track (on a segment or
// in the gaps between them) can start a drag; once the pointer moves, the lens
// follows it with the stiff drag spring, and releasing picks the option under
// the pointer. A quick click still sends the lens travelling with the slide
// spring, so taps and drags share the same motion as a click.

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
	// shared and offset bind several wrapped rows of one facet to a single
	// selection: shared holds the selected option's index in the whole facet,
	// and this row covers [offset, offset+len(options)).
	shared *ui.Signal[int]
	offset int
}

const (
	// The reference proportions of the older panel lens, kept for geometry
	// helpers used by tests; the live control now uses the dock's proportions.
	lensTravelWidth  = float32(.12)
	lensTravelHeight = float32(.35)
	// The lens stays clear while it is farther than this share of an option
	// from its target.
	lensTravelEpsilon = float32(.06)
	// lensTravelSwell is the dock's travel mapping: a full segment of travel
	// is enough for the lens to reach its swollen size.
	lensTravelSwell = float32(1.35)
	// lensDragSlop is how far the pointer moves before a press becomes a drag.
	lensDragSlop = float32(4)
)

// Springs from the reference GlassLens (omega, zeta → k, c with mass 1):
// slide 14/0.75, drag 40/0.999, press 16/0.6.
var (
	lensSlideSpring = ui.Animation{Spring: ui.SpringOptions{Mass: 1, Stiffness: 196, Damping: 21}}
	lensDragSpring  = ui.Animation{Spring: ui.SpringOptions{Mass: 1, Stiffness: 1600, Damping: 79.92}}
	lensPressSpring = ui.Animation{Spring: ui.SpringOptions{Mass: 1, Stiffness: 256, Damping: 19.2}}
)

// lensHandoff carries a lens's last travel across a parent rebuild: a theme
// or language switch remakes the settings page, and the new control still
// starts its lens at the old option instead of flashing to the new one.
type lensHandoff struct {
	from float32
	to   int
	at   time.Time
}

// lensPointerState is the pointer state of a segmented glass control while a
// press is held. It is shared by the track and its segments so a drag that
// began in a gap or on a segment behaves the same way.
type lensPointerState struct {
	pressed  bool
	moved    bool
	dragging bool
	downX    float32
}

// bindLensPointer makes el part of the control's drag surface: a press starts
// tracking, moving past the slop drags the lens through onDrag, and release
// reports the pointer's x (in track coordinates) to onPick with whether this
// was a drag. Pressing the gaps, padding or any segment all take this path.
func bindLensPointer(el, track ui.Element, count int, st *lensPointerState, reduceMotion func() bool,
	onDrag func(position float32),
	onPick func(x float32, dragged bool),
	onCancel func(),
) ui.Element {
	return el.OnPointer(func(ev ui.PointerEvent) {
		b := track.Bounds()
		x := ev.Window.X - b.X
		switch ev.Kind {
		case ui.PointerPress:
			st.pressed, st.moved, st.dragging = true, false, false
			st.downX = x
		case ui.PointerMove:
			if !st.pressed {
				return
			}
			if !st.moved {
				if abs32(x-st.downX) < lensDragSlop {
					return
				}
				st.moved = true
			}
			st.dragging = true
			if reduceMotion() {
				return
			}
			onDrag(clamp(lensPointerPosition(x, b.W, count), 0, float32(count-1)))
		case ui.PointerRelease:
			if !st.pressed {
				return
			}
			dragged := st.moved && st.dragging
			st.pressed, st.moved, st.dragging = false, false, false
			onPick(x, dragged)
		case ui.PointerCancel:
			if !st.pressed {
				return
			}
			st.pressed, st.moved, st.dragging = false, false, false
			onCancel()
		}
	})
}

// lensControl builds one track per row. A row whose selected value is -1 has
// no resting lens; clicking one of its options grows one at the choice.
func (a *App) lensControl(rows []lensRow, onPick func(row, option int)) (focused bool) {
	for i := range rows {
		row := rows[i]
		count := len(row.options)
		if count == 0 {
			continue
		}
		selected := row.selected
		if row.shared != nil {
			selected = -1
			if g := row.shared.Peek(); g >= row.offset && g < row.offset+count {
				selected = g - row.offset
			}
		}
		ctx := ui.Current()
		reduceMotion := func() bool { return ctx.Preferences().ReduceMotion }

		stack := ui.Box().Style(s.Width(s.Fill), s.MinWidth(0))
		var parts *ui.SegmentedParts
		var track ui.Element

		sig := ui.NewSignal(selected)
		startPos := float32(max(selected, 0))
		resume := false
		if row.key != "" && a.lensHandoff != nil {
			if h, ok := a.lensHandoff[row.key]; ok && h.to == selected && time.Since(h.at) < 500*time.Millisecond {
				startPos = h.from
				resume = true
				delete(a.lensHandoff, row.key)
			}
		}
		position := ui.NewAnimated(startPos, lensSlideSpring)
		presence := ui.NewAnimated(1, lensPressSpring)
		visible := ui.NewSignal(selected >= 0)
		tick := ui.NewSignal(0)
		st := newLocal(func() lensPointerState { return lensPointerState{} })

		bump := func() {
			tick.Set(tick.Peek() + 1)
			if track.Valid() {
				track.Repaint()
			}
		}
		restPosition := func() float32 { return float32(max(sig.Peek(), 0)) }

		ui.Watch(func() int { return sig.Get() }, func(v, _ int) {
			if v == selected {
				return
			}
			prev := selected
			selected = v
			if row.key != "" && prev >= 0 && v >= 0 {
				if a.lensHandoff == nil {
					a.lensHandoff = map[string]lensHandoff{}
				}
				h := lensHandoff{from: float32(prev), to: v, at: time.Now()}
				a.lensHandoff[row.key] = h
				ctx.After(600*time.Millisecond, func() {
					if cur, ok := a.lensHandoff[row.key]; ok && cur.at == h.at {
						delete(a.lensHandoff, row.key)
					}
				})
			}
			onPick(i, v)
			if v < 0 {
				visible.Set(false)
				bump()
				return
			}
			visible.Set(true)
			if reduceMotion() {
				position.Jump(float32(v))
				presence.Jump(1)
				bump()
				return
			}
			if prev < 0 {
				// This row had no resting lens to leave: grow the glass at
				// the new option instead of flashing it into existence.
				position.Jump(float32(v))
				presence.Jump(0)
				presence.Animate(1, lensPressSpring)
				bump()
				return
			}
			presence.Animate(1, lensPressSpring)
			position.Animate(float32(v), lensSlideSpring)
			bump()
		})

		if row.shared != nil {
			ui.Watch(func() int { return row.shared.Get() }, func(global, _ int) {
				local := -1
				if global >= row.offset && global < row.offset+count {
					local = global - row.offset
				}
				if local != sig.Peek() {
					sig.Set(local)
				}
			})
		}
		ui.Effect(func() {
			position.Get()
			presence.Get()
			tick.Get()
			if track.Valid() {
				track.Repaint()
			}
		})

		dragTo := func(pos float32) {
			if !visible.Peek() {
				visible.Set(true)
				presence.Jump(0)
				presence.Animate(1, lensPressSpring)
			}
			position.Animate(pos, lensDragSpring)
			bump()
		}
		settle := func() {
			if sig.Peek() < 0 {
				visible.Set(false)
			} else {
				position.Animate(restPosition(), lensSlideSpring)
			}
			bump()
		}
		pickAt := func(x float32, dragged bool) {
			b := track.Bounds()
			picked := int(math.Round(float64(clamp(lensPointerPosition(x, b.W, count), 0, float32(count-1)))))
			switch {
			case picked != sig.Peek():
				sig.Set(picked)
				bump()
			case dragged && sig.Peek() >= 0:
				position.Animate(restPosition(), lensSlideSpring)
				bump()
			}
		}

		stack.Children(func() {
			parts = ui.SegmentedBase(sig)
			track = parts.Group.Key(row.key)
			track.Style(
				s.Width(s.Fill), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
				s.Gap(Space4), s.Padding(Space4), s.Radius(RadiusPill),
				s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: Space8, Spread: 0, Color: a.pal.Shadow.Alpha(.16)}),
			).Material(a.pal.segmentedTrack())

			bindLensPointer(track, track, count, st, reduceMotion, dragTo, pickAt, settle)

			track.Draw(func(p *ui.Painter, r ui.Rect) {
				if !visible.Peek() && sig.Peek() < 0 {
					return
				}
				scale := clamp(presence.Peek(), 0, 1.12)
				if scale < .02 {
					return
				}
				pos := position.Peek()
				target := restPosition()
				travel := clamp(abs32(pos-target)*lensTravelSwell, 0, 1)
				a.paintGlassSelectorLens(p, r, pos, count, travel, scale)
			})

			track.Children(func() {
				for j, option := range row.options {
					j, option := j, option
					isSelected := func() bool { return sig.Get() == j }
					seg := parts.Segment().Label(option.label).Group()
					bindLensPointer(seg, track, count, st, reduceMotion, dragTo, pickAt, settle)
					seg.Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.NoShrink(true), s.MinHeight(a.actionSize()),
						s.Justify(s.Center), s.Align(s.Center), s.Radius(RadiusPill), s.Padding(0, Space4),
						s.Background(s.Transparent), s.Pressed(s.Scale(.94)), ui.Animate(colourTransition()))
					seg.FocusRing(true)
					if seg.Focused() {
						focused = true
					}
					if j == selected && row.focusSelected {
						seg.AutoFocus()
					}
					if option.tooltip != "" {
						withTip(seg, option.tooltip)
					}
					ink := s.Of(s.TextColor(a.pal.Text2), s.When(isSelected, s.TextColor(a.pal.AccentText)), s.GroupHover(s.TextColor(a.pal.Text)))
					seg.Children(func() {
						if option.glyph != "" {
							ui.Icon(icon(option.glyph)).Style(s.Width(Space16), s.Height(Space16), ink)
							return
						}
						ui.Text(option.label).Style(s.FontSize(FontLabel), ink, s.MaxLines(1))
					})
				}
			})

			if resume {
				visible.Set(true)
				if reduceMotion() {
					presence.Jump(1)
					position.Jump(float32(max(selected, 0)))
				} else {
					presence.Jump(1)
					position.Animate(float32(max(selected, 0)), lensSlideSpring)
				}
				bump()
			}
		})
	}
	return focused
}

// paintGlassSelectorLens is the one liquid-glass lens shared by the phone's
// module dock and every panel switching control. It is a clear pane that
// swells slightly as it travels between choices and settles into a faintly
// accent-tinted lens; scale grows it from nothing for a row whose choice was
// just made.
func (a *App) paintGlassSelectorLens(p *ui.Painter, r ui.Rect, position float32, count int, travel, scale float32) {
	box, radius := phoneDockLensBox(r, position, count, travel)
	a.paintGlassLensAt(p, box, radius, travel, scale)
}

// paintPhoneSwitchLens draws the phone header switch's travelling lens inside
// the header capsule. It reuses the same clear glass lens as the module dock,
// sized to the capsule's 44-point segments without the dock's own padding.
func (a *App) paintPhoneSwitchLens(p *ui.Painter, r ui.Rect, position float32, count int, travel float32) {
	box, radius := phoneSwitchLensBox(r, position, count, travel)
	a.paintGlassLensAt(p, box, radius, travel, 1)
}

// phoneSwitchLensBox fills the selected segment inside the capsule: the track
// is already inset by the capsule's padding, so the lens needs no inset of its
// own and rests at the same 44-point face as the button it marks.
func phoneSwitchLensBox(r ui.Rect, position float32, count int, travel float32) (ui.Rect, float32) {
	if count <= 0 {
		return ui.Rect{}, 0
	}
	inset := float32(2)
	slot := r.W / float32(count)
	width := max(0, slot-2*inset)
	height := max(0, r.H-2*inset)
	centerX := r.X + (position+.5)*slot
	centerY := r.Y + r.H/2
	w := width * (1 + .09*travel)
	h := height * (1 + .16*travel)
	box := ui.Rect{X: centerX - w/2, Y: centerY - h/2, W: w, H: h}
	return box, h / 2
}

func (a *App) paintGlassLensAt(p *ui.Painter, box ui.Rect, radius, travel, scale float32) {
	if scale != 1 {
		cx, cy := box.X+box.W/2, box.Y+box.H/2
		box.W *= scale
		box.H *= scale
		box.X, box.Y = cx-box.W/2, cy-box.H/2
		radius *= scale
	}
	if box.W <= .5 || box.H <= .5 {
		return
	}
	radii := [4]float32{radius, radius, radius, radius}
	if p.Preferences().ReduceTransparency {
		p.FillRadii(box, radii, a.pal.Selected)
		return
	}
	g := a.pal.lensGlass()
	g.tint = a.pal.AccentFill.Alpha(.10 + .07*travel)
	g.clarity = .64 + .28*travel
	g.PaintMaterial(p, box, radii)
	alpha := float32(.05 + .08*travel)
	if p.Theme().Dark {
		alpha *= .78
	}
	p.FillGradient(box, ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: s.RGBA(255, 255, 255, alpha), At: 0},
			{Color: s.Transparent, At: .24},
			{Color: s.Transparent, At: 1},
		},
	}, radius)
}

func (a *App) paintLensHighlight(p *ui.Painter, r ui.Rect, position float32, count int) {
	box, radius := lensBox(r, position, count, 0)
	p.Fill(box, a.pal.lensChosen(), radius)
}

func (a *App) paintLensGlass(p *ui.Painter, box ui.Rect, radius float32, press float32) {
	pc := clamp(press, 0, 1)
	g := a.pal.lensGlass()
	g.clarity = .55 + .37*pc
	g.rim = a.pal.glassRim().Alpha(.16 + .12*pc)
	g.PaintMaterial(p, box, [4]float32{radius, radius, radius, radius})
	alpha := .04 + .07*pc
	if p.Theme().Dark {
		alpha *= .78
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

// lensBox uses the segment's center and size. The resting highlight and the
// travelling glass share that geometry; while moving the lens swells around
// its centre.
func lensBox(r ui.Rect, position float32, count int, amount float32) (ui.Rect, float32) {
	return lensBoxScaled(r, position, count, amount, 1)
}

func lensBoxScaled(r ui.Rect, position float32, count int, press, scale float32) (ui.Rect, float32) {
	inset, gap := Space4, Space4
	width := max(0, (r.W-2*inset-gap*float32(count-1))/float32(count))
	height := max(0, r.H-2*inset)
	left := r.X + inset + position*(width+gap)
	centerX := left + width/2
	centerY := r.Y + inset + height/2
	w := width * (1 + lensTravelWidth*press) * scale
	h := height * (1 + lensTravelHeight*press) * scale
	box := ui.Rect{X: centerX - w/2, Y: centerY - h/2, W: w, H: h}
	return box, h / 2
}

func (p Palette) lensChosen() s.Color { return p.Selected }

// lensGlass is transparent Clear glass. It keeps the shader's bezel and rim so
// the moving shape reads as liquid, while the lens controls paint it over the
// labels and redraw selected-ink copies clipped to its shape.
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

func clamp(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
