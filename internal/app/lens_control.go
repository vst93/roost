package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// lensControl is the shared control used by facets, settings and quick settings.
//
// It follows liquidglass's GlassLens: the resting state is a flat highlight;
// when the value changes the highlight becomes clear glass that springs to the
// new option while swelling by 12% in width and 35% in height, bending the
// labels it passes, then settles back into the flat pill. A press on the
// selected option opens the lens in place; a press held on another option (or
// dragged) grows glass out of the press, and dragging chooses the option under
// the pointer on release. The label under the glass reads in the selected ink,
// cut to the lens shape, while the selected option's label outside the lens
// takes the unselected ink.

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
	// The reference proportions: the lens swells while it travels.
	lensTravelWidth  = float32(.12)
	lensTravelHeight = float32(.35)
	// A press on another option waits this long before glass appears under it;
	// a quicker click sends the lens travelling instead.
	lensHold = 100 * time.Millisecond
	// The lens stays clear while it is farther than this share of an option
	// from its target.
	lensTravelEpsilon = float32(.06)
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

type lensPressState struct {
	pressed    bool
	segment    int
	moved      bool
	dragging   bool
	hasDrag    bool
	downX      float32
	dragX      float32
	apart      bool
	leaving    bool
	holdCancel func()
}

// lensControl builds one trough per row. A row whose selected value is -1 has
// no resting highlight; clicking one of its options starts the lens from the
// option that was pressed.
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
		press := ui.NewAnimated(0, lensPressSpring)
		bud := ui.NewAnimated(1, lensPressSpring)
		// active: the lens is drawn and the resting highlight is hidden.
		// open: the lens is travelling/held/apart, so the selected label reads
		// as unselected outside the lens.
		active := ui.NewSignal(false)
		open := ui.NewSignal(false)
		tick := ui.NewSignal(0)
		st := newLocal(func() lensPressState { return lensPressState{segment: -1} })

		setActive := func(v bool) {
			if active.Peek() != v {
				active.Set(v)
			}
			if track.Valid() {
				track.Repaint()
			}
		}
		setOpen := func(v bool) {
			if open.Peek() != v {
				open.Set(v)
			}
		}
		bump := func() {
			tick.Set(tick.Peek() + 1)
			if track.Valid() {
				track.Repaint()
			}
		}
		cancelHold := func() {
			if st.holdCancel != nil {
				st.holdCancel()
				st.holdCancel = nil
			}
		}
		stop := func() {
			cancelHold()
			st.pressed, st.segment, st.moved, st.dragging = false, -1, false, false
			st.hasDrag, st.apart, st.leaving = false, false, false
			setOpen(false)
			setActive(false)
			position.Jump(float32(max(sig.Peek(), 0)))
			press.Jump(0)
			bud.Jump(1)
			bump()
		}
		startLens := func() {
			if active.Peek() {
				return
			}
			position.Jump(float32(max(sig.Peek(), 0)))
			setActive(true)
			bump()
		}
		appear := func() {
			st.holdCancel = nil
			if !st.pressed || active.Peek() || !track.Valid() {
				return
			}
			b := track.Bounds()
			x := st.downX
			if st.hasDrag {
				x = st.dragX
			}
			pos := clamp(lensPointerPosition(x, b.W, count), 0, float32(count-1))
			position.Jump(pos)
			press.Jump(1)
			bud.Jump(0)
			bud.Animate(1, lensPressSpring)
			st.apart, st.leaving = true, false
			setActive(true)
			setOpen(true)
			bump()
		}
		leave := func() {
			if !st.apart || st.pressed {
				return
			}
			st.leaving = true
			setOpen(false)
			bud.Animate(0, lensPressSpring)
			bump()
		}
		ui.OnCleanup(cancelHold)

		// Pre-shape the labels once: the moving lens paints selected-ink copies
		// clipped to its shape, and dragging must not shape text each frame.
		drawFront := make([]func(*ui.Painter, ui.Rect), count)
		for k, option := range row.options {
			k, option := k, option
			if option.glyph != "" {
				drawFront[k] = func(p *ui.Painter, cell ui.Rect) {
					rect := ui.Rect{X: cell.X + (cell.W-Space16)/2, Y: cell.Y + (cell.H-Space16)/2, W: Space16, H: Space16}
					p.Icon(icon(option.glyph), rect, a.pal.Text)
				}
				continue
			}
			lay := ui.ShapeText(option.label, s.FontSize(FontLabel), 0)
			drawFront[k] = func(p *ui.Painter, cell ui.Rect) {
				p.Text(lay, cell.X+(cell.W-lay.Width)/2, cell.Y+(cell.H-lay.Height)/2, a.pal.Text)
			}
		}

		stack.Children(func() {
			parts = ui.SegmentedBase(sig)
			track = parts.Group.Key(row.key)
			track.Style(s.Width(s.Fill), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(Space4), s.Padding(Space4), s.Radius(RadiusPill), s.Background(a.pal.lensTrough()))

			target := max(selected, 0)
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
					stop()
					return
				}
				if reduceMotion() {
					stop()
					position.Jump(float32(v))
					bump()
					return
				}
				if prev < 0 {
					// This row had no resting highlight to leave: open the lens
					// at the new option and let it settle instead of flashing.
					position.Jump(float32(v))
					press.Jump(1)
					bud.Jump(0)
					bud.Animate(1, lensPressSpring)
					st.apart, st.leaving = false, false
					target = v
					setActive(true)
					bump()
					return
				}
				if st.apart || st.leaving {
					st.apart, st.leaving = false, false
					bud.Animate(1, lensPressSpring)
				}
				if !active.Peek() {
					setActive(true)
				}
				target = v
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
			type lensFrame struct {
				openForPress bool
				labelOpen    bool
				stop         bool
			}
			ui.Watch(func() lensFrame {
				pos := position.Get()
				press.Get()
				bu := bud.Get()
				tick.Get()
				if !active.Peek() {
					return lensFrame{}
				}
				traveling := !st.dragging && !st.apart && abs32(pos-float32(target)) > lensTravelEpsilon
				openForPress := st.pressed || traveling || st.apart
				labelOpen := openForPress && !st.leaving
				stopNow := st.leaving && bu < .02 ||
					!st.pressed && !st.apart && !st.leaving && position.Settled() && press.Settled() && bud.Settled()
				return lensFrame{openForPress: openForPress, labelOpen: labelOpen, stop: stopNow}
			}, func(f lensFrame, _ lensFrame) {
				if !active.Peek() {
					return
				}
				if f.labelOpen != open.Peek() {
					open.Set(f.labelOpen)
				}
				wantPress := float32(0)
				if f.openForPress {
					wantPress = 1
				}
				if press.Target() != wantPress {
					press.Animate(wantPress, lensPressSpring)
				}
				if f.stop {
					stop()
					return
				}
				if track.Valid() {
					track.Repaint()
				}
			})
			ui.Effect(func() {
				position.Get()
				press.Get()
				bud.Get()
				tick.Get()
				if active.Peek() && track.Valid() {
					track.Repaint()
				}
			})

			// Drag and press: the pressed segment keeps the pointer's moves.
			track.Children(func() {
				for j, option := range row.options {
					j := j
					seg := parts.Segment().Label(option.label).Group()
					seg.OnPointer(func(ev ui.PointerEvent) {
						b := track.Bounds()
						switch ev.Kind {
						case ui.PointerPress:
							if reduceMotion() {
								return
							}
							cancelHold()
							if st.leaving {
								stop()
							}
							st.pressed, st.segment, st.moved = true, j, false
							st.dragging, st.hasDrag = false, false
							st.downX = ev.Window.X - b.X
							if !active.Peek() && sig.Peek() != j {
								st.holdCancel = ctx.After(lensHold, appear)
							} else {
								startLens()
							}
							bump()
						case ui.PointerMove:
							if !st.pressed || st.segment != j || reduceMotion() {
								return
							}
							x := ev.Window.X - b.X
							if !st.moved {
								if abs32(x-st.downX) < 4 {
									return
								}
								st.moved = true
							}
							st.hasDrag, st.dragX, st.dragging = true, x, true
							if st.holdCancel != nil {
								cancelHold()
								appear()
							}
							if active.Peek() {
								pos := clamp(lensPointerPosition(x, b.W, count), 0, float32(count-1))
								position.Animate(pos, lensDragSpring)
							}
							bump()
						case ui.PointerRelease, ui.PointerCancel:
							if !st.pressed || st.segment != j {
								return
							}
							st.pressed = false
							cancelHold()
							st.dragging = false
							x := ev.Window.X - b.X
							switch {
							case ev.Kind == ui.PointerRelease && st.moved && st.hasDrag:
								picked := int(math.Round(float64(clamp(lensPointerPosition(x, b.W, count), 0, float32(count-1)))))
								if picked != sig.Peek() {
									sig.Set(picked)
								} else {
									st.apart, st.leaving = false, false
									position.Animate(float32(max(sig.Peek(), 0)), lensSlideSpring)
								}
							case ev.Kind == ui.PointerRelease && st.apart:
								if j != sig.Peek() {
									sig.Set(j)
								} else {
									st.apart, st.leaving = false, false
									position.Animate(float32(max(sig.Peek(), 0)), lensSlideSpring)
								}
							case ev.Kind == ui.PointerRelease:
								if j != sig.Peek() {
									sig.Set(j)
								}
							default: // cancel
								if st.apart {
									leave()
								} else if active.Peek() {
									position.Animate(float32(max(sig.Peek(), 0)), lensSlideSpring)
								}
							}
							st.hasDrag = false
							bump()
						}
					})
					seg.Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.NoShrink(true), s.MinHeight(a.actionSize()),
						s.Justify(s.Center), s.Align(s.Center), s.Radius(RadiusPill), s.Padding(0, Space4), s.Background(s.Transparent))
					if j != selected {
						seg.Style(s.Hover(s.Background(a.pal.Hover.Alpha(.58))))
					}
					seg.FocusRing(true)
					if seg.Focused() {
						focused = true
					}
					if j == selected && row.focusSelected {
						seg.AutoFocus()
					}
					if option.tooltip != "" {
						seg.Tooltip(option.tooltip)
					}
					chosenResting := func() bool { return sig.Get() == j && !open.Get() }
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

			if resume {
				if reduceMotion() {
					position.Jump(float32(max(selected, 0)))
				} else {
					setActive(true)
					position.Animate(float32(max(selected, 0)), lensSlideSpring)
					bump()
				}
			}
			track.Draw(func(p *ui.Painter, r ui.Rect) {
				if !active.Peek() && sig.Peek() >= 0 {
					a.paintLensHighlight(p, r, float32(sig.Peek()), count)
				}
			}).DrawOver(func(p *ui.Painter, r ui.Rect) {
				if !active.Peek() {
					return
				}
				scale := clamp(bud.Peek(), 0, 1.15)
				if scale < .02 {
					return
				}
				pr := clamp(press.Peek(), -.12, 1.15)
				box, radius := lensBoxScaled(r, position.Peek(), count, pr, scale)
				a.paintLensGlass(p, box, radius, pr)
				p.Clip(box, radius, func() {
					for k := range row.options {
						cell, _ := lensBox(r, float32(k), count, 0)
						drawFront[k](p, cell)
					}
				})
			})
		})
	}
	return focused
}

func (a *App) paintLensHighlight(p *ui.Painter, r ui.Rect, position float32, count int) {
	box, radius := lensBox(r, position, count, 0)
	p.Fill(box, a.pal.lensChosen(), radius)
}

func (a *App) paintLensGlass(p *ui.Painter, box ui.Rect, radius float32, press float32) {
	pc := clamp(press, 0, 1)
	g := a.pal.lensGlass()
	// The reference is frosty and barely refractive while it opens, clearing
	// and bending more as it travels.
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
// its centre by the reference's 12% width and 35% height.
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
// the moving shape reads as liquid, while lensControl paints it over the labels
// and redraws selected-ink copies clipped to its shape.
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
