package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// orbTone is the liquid light inside the composer's one action button. Each
// action state has its own hue: Send carries the accent, a send in flight
// turns teal, Stop is danger red, an interrupt already in flight is the same
// red calmed down, and an unavailable Send rests in neutral grey.
type orbTone struct {
	base, bright, caustic, deep s.Color
	// bed sits behind the glyph so the liquid never washes its contrast away.
	bed    s.Color
	bedA   float32
	flow   float32 // turn of the liquid per second, in cycles
	energy float32 // strength of the light and the waves, 0 to 1
}

func (t orbTone) mix(o orbTone, k float32) orbTone {
	lerp := func(a, b float32) float32 { return a + (b-a)*k }
	return orbTone{
		base:    t.base.Mix(o.base, k),
		bright:  t.bright.Mix(o.bright, k),
		caustic: t.caustic.Mix(o.caustic, k),
		deep:    t.deep.Mix(o.deep, k),
		bed:     t.bed.Mix(o.bed, k),
		bedA:    lerp(t.bedA, o.bedA),
		flow:    lerp(t.flow, o.flow),
		energy:  lerp(t.energy, o.energy),
	}
}

// composerOrbTone reads the action state into the orb's colours. Read it
// untracked from Draw, or inside a binding when a colour is displayed.
func (a *App) composerOrbTone(k core.SessionKey) orbTone {
	kind, _, _, enabled, busy, stopping := a.composerActionState(k)
	return a.pal.orbTone(kind, enabled, busy, stopping)
}

func (p Palette) orbTone(kind composerActionKind, enabled, busy, stopping bool) orbTone {
	white := s.RGBA(255, 255, 255, 1)
	midnight := s.RGBA(6, 14, 28, 1)
	light := p.isLight()
	// withBed puts a calm disc behind the glyph so the moving light never
	// washes its contrast out. darkBed is for a light glyph (Send, the busy
	// spinner, and both glyphs in the dark theme): it deepens the hue toward
	// midnight. paleBed is for a dark glyph in the light theme (disabled Send,
	// Stop): it keeps the centre pale so the ink stays dark and readable.
	withBed := func(t orbTone, paleBed bool) orbTone {
		if light && paleBed {
			t.bed = t.base.Mix(white, .93)
			t.bedA = .64
			return t
		}
		t.bed = t.base.Mix(midnight, .58)
		t.bedA = .64
		return t
	}
	switch {
	case kind == composerActionStop:
		t := orbTone{
			base:    p.Danger,
			bright:  p.Danger.Mix(white, .58),
			caustic: p.Danger.Mix(s.RGBA(255, 208, 150, 1), .62),
			deep:    p.Danger.Mix(midnight, .55),
			flow:    .30,
			energy:  .96,
		}
		if light {
			t.energy = .64
			return withBed(t, true)
		}
		t.bed = t.base.Mix(midnight, .76)
		t.bedA = .78
		return t
	case kind == composerActionStopping:
		base := p.Danger.Mix(p.Text3, .34)
		t := orbTone{
			base:    base,
			bright:  base.Mix(white, .56),
			caustic: base.Mix(s.RGBA(255, 225, 190, 1), .58),
			deep:    base.Mix(midnight, .50),
			flow:    .48,
			energy:  .68,
		}
		if light {
			t.energy = .48
			return withBed(t, true)
		}
		t.bed = t.base.Mix(midnight, .70)
		t.bedA = .72
		return t
	case busy:
		base := p.Accent.Mix(p.Done, .46)
		t := orbTone{
			base:    base,
			bright:  base.Mix(white, .70),
			caustic: base.Mix(s.RGBA(180, 255, 238, 1), .68),
			deep:    base.Mix(midnight, .56),
			flow:    .66,
			energy:  .98,
		}
		return withBed(t, false)
	case !enabled:
		base := p.Text3.Mix(p.Panel, .22)
		t := orbTone{
			base:    base,
			bright:  base.Mix(white, .50),
			caustic: base.Mix(white, .66),
			deep:    base.Mix(midnight, .48),
			flow:    .14,
			energy:  .46,
		}
		return withBed(t, true)
	default:
		t := orbTone{
			base:    p.Accent,
			bright:  p.Accent.Mix(white, .72),
			caustic: p.Accent.Mix(s.RGBA(140, 236, 255, 1), .70),
			deep:    p.Accent.Mix(midnight, .58),
			flow:    .36,
			energy:  .96,
		}
		return withBed(t, false)
	}
}

// composerOrbPaint keeps the orb's own small amount of paint state: the
// colour it is leaving and the one it is settling on, and the turn of its
// liquid. It paints without running a binding or laying anything out.
type composerOrbPaint struct {
	ready    bool
	from, to orbTone
	start    time.Time
	clock    time.Time
	phaseAt  time.Time
	phase    float64
	path     ui.Path
}

func (st *composerOrbPaint) toneNow(now time.Time, target orbTone, still bool) orbTone {
	if !st.ready {
		st.ready, st.from, st.to, st.start = true, target, target, now
		return target
	}
	if still {
		st.from, st.to, st.start = target, target, now
		return target
	}
	if target != st.to {
		current := st.to
		if k := float32(now.Sub(st.start)) / float32(MotionOverlay); k < 1 {
			if k < 0 {
				k = 0
			}
			k = k * k * (3 - 2*k)
			current = st.from.mix(st.to, k)
		}
		st.from, st.to, st.start = current, target, now
	}
	k := float32(now.Sub(st.start)) / float32(MotionOverlay)
	if k >= 1 {
		return st.to
	}
	if k < 0 {
		k = 0
	}
	k = k * k * (3 - 2*k)
	return st.from.mix(st.to, k)
}

func (st *composerOrbPaint) paint(p *ui.Painter, r ui.Rect, a *App, k core.SessionKey) {
	if r.W <= 6 || r.H <= 6 {
		return
	}
	still := p.ReduceMotion()
	now := p.Now()
	target := ui.Untrack(func() orbTone { return a.composerOrbTone(k) })
	t := st.toneNow(now, target, still)

	phase := 0.32
	if !still {
		p.AnimationFrameRate(30)
		if st.clock.IsZero() {
			st.clock, st.phaseAt = now, now
		} else {
			dt := now.Sub(st.phaseAt).Seconds()
			st.phaseAt = now
			if dt > 0 && dt < .25 {
				st.phase += dt * float64(t.flow)
			}
		}
		phase = st.phase
	}

	d := min(r.W, r.H)
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	rad := d / 2
	e := t.energy
	box := ui.Rect{X: cx - rad, Y: cy - rad, W: 2 * rad, H: 2 * rad}

	p.Clip(box, rad, func() {
		// Sphere shading: a lit upper-left shoulder, the tinted body and a
		// deep lower-right edge, all under the glass material.
		p.FillRadialGradient(box, ui.RadialGradient{
			Center: ui.Point{X: .34, Y: .27},
			Radius: rad * 1.18,
			Stops: []ui.GradientStop{
				{Color: t.bright.Alpha(.52 * e), At: 0},
				{Color: t.caustic.Alpha(.18 * e), At: .28},
				{Color: t.base.Alpha(.04), At: .55},
				{Color: t.deep.Alpha(.56 * e), At: 1},
			},
		}, rad)

		// Two liquid waves fill the lower half and drift across it. They are
		// the body of the liquid, not a highlight laid over a flat disc.
		st.paintWave(p, cx, cy, rad, phase, .10, .075, .95, ui.LinearGradient{
			Stops: []ui.GradientStop{
				{Color: t.bright.Alpha(.20 * e), At: 0},
				{Color: t.caustic.Alpha(.10 * e), At: .55},
				{Color: t.deep.Alpha(.42 * e), At: 1},
			},
			Angle: 180,
		})
		st.paintWave(p, cx, cy, rad, phase+.8, .34, .095, 1.32, ui.LinearGradient{
			Stops: []ui.GradientStop{
				{Color: t.bright.Alpha(.28 * e), At: 0},
				{Color: t.base.Alpha(.10 * e), At: .50},
				{Color: t.deep.Alpha(.52 * e), At: 1},
			},
			Angle: 180,
		})

		// Caustic light travelling inside the liquid: three soft blobs on
		// lissajous paths, each a radial falloff rather than a hard circle.
		for i := 0; i < 3; i++ {
			ang := phase*(1.05+.17*float64(i)) + float64(i)*2.13
			bx := cx + rad*.46*float32(math.Cos(ang*.93+float64(i)*1.7))
			by := cy + rad*.40*float32(math.Sin(ang*1.16+float64(i)*.9))
			br := rad * (.36 + .075*float32(math.Sin(ang*.71+float64(i))))
			col := t.caustic
			if i == 1 {
				col = t.bright
			}
			p.FillRadialGradient(ui.Rect{X: bx - br, Y: by - br, W: 2 * br, H: 2 * br}, ui.RadialGradient{
				Center: ui.Point{X: .5, Y: .5},
				Radius: br,
				Stops: []ui.GradientStop{
					{Color: col.Alpha(.32 * e), At: 0},
					{Color: col.Alpha(.13 * e), At: .52},
					{Color: col.Alpha(0), At: 1},
				},
			}, 0)
		}

		// A calm bed behind the glyph keeps its contrast in both themes while
		// the liquid keeps moving around the rim and through the centre.
		p.FillRadialGradient(box, ui.RadialGradient{
			Center: ui.Point{X: .50, Y: .52},
			Radius: rad * .94,
			Stops: []ui.GradientStop{
				{Color: t.bed.Alpha(t.bedA), At: 0},
				{Color: t.bed.Alpha(t.bedA * .86), At: .58},
				{Color: t.bed.Alpha(0), At: 1},
			},
		}, rad)

		// Inner rim light: bright where the overhead light enters, a caustic
		// reflection at the bottom, and a breath of light on the opposite lip.
		st.path.Reset()
		st.path.Circle(cx, cy, rad-.75)
		p.StrokePathGradient(&st.path, 1.35, ui.LinearGradient{
			Stops: []ui.GradientStop{
				{Color: s.RGBA(255, 255, 255, float32(max(.50, .58*e))), At: 0},
				{Color: s.RGBA(255, 255, 255, .14), At: .40},
				{Color: t.caustic.Alpha(.34 * e), At: .78},
				{Color: t.bright.Alpha(.42 * e), At: 1},
			},
			Angle: 180,
		})

		// The specular highlight sits at the upper left, breathing a little
		// with the flow, and is the one crisp point of white in the glass.
		hx := cx - rad*.38
		hy := cy - rad*.44 + rad*.035*float32(math.Sin(phase*.8))
		p.FillRadialGradient(ui.Rect{X: hx - rad*.34, Y: hy - rad*.25, W: rad * .68, H: rad * .50}, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .5},
			Radius: rad * .34,
			Stops: []ui.GradientStop{
				{Color: s.RGBA(255, 255, 255, float32(.68*e)), At: 0},
				{Color: s.RGBA(255, 255, 255, float32(.20*e)), At: .48},
				{Color: s.RGBA(255, 255, 255, 0), At: 1},
			},
		}, rad*.25)
	})
}

// paintWave fills the orb below a flowing wave line: the top of the wave is
// t.bright by the gradient, the body toward the bottom t.deep.
func (st *composerOrbPaint) paintWave(p *ui.Painter, cx, cy, rad float32, phase float64, level, amp, speed float32, g ui.LinearGradient) {
	const steps = 24
	width := rad * 2.2
	left := cx - width/2
	top := func(x float32) float32 {
		u := float64((x - cx) / rad)
		w := math.Sin(u*2.85+float64(speed)*phase) + .42*math.Sin(u*5.3-float64(speed)*phase*1.37+1.2)
		return cy + rad*(level+amp*float32(w))
	}
	st.path.Reset()
	st.path.MoveTo(left, cy+rad*1.12)
	st.path.LineTo(left, top(left))
	for i := 1; i <= steps; i++ {
		x := left + width*float32(i)/steps
		st.path.LineTo(x, top(x))
	}
	st.path.LineTo(left+width, cy+rad*1.12)
	st.path.Close()
	p.FillPathGradient(&st.path, g)
}
