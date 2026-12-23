package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// orbTone is the liquid inside the composer's one action button. The button
// is a clean glass marble with no glyph: everything it says is colour and
// motion. Send rests in a slow cool swirl, a send in flight turns teal and
// speeds up, a running turn is a light honey-apricot swirl that rotates
// steadily, and an interrupt already in flight is the same warm swirl at its
// quickest.
type orbTone struct {
	base, deep, glow s.Color
	hues             [4]s.Color
	flow             float32 // wave/drift cycles per second
	spin             float32 // regular turns per second of the swirl
	energy           float32 // strength of the light, 0 to 1
	// body, edge and dim keep the glass readable on the small button: how
	// solid the tinted body is, how deep its edge goes and how much the rim
	// vignette darkens it.
	body, edge, dim float32
}

func (t orbTone) mix(o orbTone, k float32) orbTone {
	lerp := func(a, b float32) float32 { return a + (b-a)*k }
	out := orbTone{
		base:   t.base.Mix(o.base, k),
		deep:   t.deep.Mix(o.deep, k),
		glow:   t.glow.Mix(o.glow, k),
		flow:   lerp(t.flow, o.flow),
		spin:   lerp(t.spin, o.spin),
		energy: lerp(t.energy, o.energy),
		body:   lerp(t.body, o.body),
		edge:   lerp(t.edge, o.edge),
		dim:    lerp(t.dim, o.dim),
	}
	for i := range t.hues {
		out.hues[i] = t.hues[i].Mix(o.hues[i], k)
	}
	return out
}

// composerOrbTone reads the action state into the orb's colour and motion.
// Read it untracked from Draw, or inside a binding when its value is used.
func (a *App) composerOrbTone(k core.SessionKey) orbTone {
	kind, _, _, enabled, busy, stopping := a.composerActionState(k)
	return a.pal.orbTone(kind, enabled, busy, stopping)
}

func (p Palette) orbTone(kind composerActionKind, enabled, busy, stopping bool) orbTone {
	white := s.RGBA(255, 255, 255, 1)
	midnight := s.RGBA(6, 14, 28, 1)
	light := p.isLight()
	// Smoke sits on a dark tinted body in both themes; in the light theme the
	// palette's screen tones are deep, so lift them toward white just enough
	// that they still read as light inside the glass.
	lift := func(c s.Color) s.Color {
		if light {
			return c.Mix(white, .32)
		}
		return c.Mix(white, .18)
	}
	cool := [4]s.Color{
		lift(p.ScreenTones[1]), // violet
		lift(p.ScreenTones[2]), // teal
		lift(p.ScreenTones[4]), // pink
		lift(p.ScreenTones[5]), // green
	}
	switch {
	case kind == composerActionStop:
		// A light honey-apricot marble: golden amber, apricot and a touch of
		// soft lime smoke over a champagne body. No red: it stays clearly warm
		// beside the cool blue Send marble without looking like an alarm.
		gold, apricot, lime := p.ScreenTones[3], p.ScreenTones[6], p.ScreenTones[5]
		base := gold.Mix(apricot, .35)
		if light {
			base = base.Mix(white, .56)
		} else {
			base = base.Mix(white, .44)
		}
		soft := [4]s.Color{
			lift(gold).Mix(white, .20),
			lift(apricot).Mix(white, .24),
			lift(lime).Mix(white, .26),
			lift(gold.Mix(white, .30)).Mix(white, .18),
		}
		return orbTone{
			base:   base,
			deep:   base.Mix(midnight, .24),
			glow:   base.Mix(white, .74),
			hues:   soft,
			flow:   .54,
			spin:   .26,
			energy: .80,
			body:   .30,
			edge:   .32,
			dim:    .20,
		}
	case kind == composerActionStopping:
		gold, apricot, lime := p.ScreenTones[3], p.ScreenTones[6], p.ScreenTones[5]
		base := gold.Mix(apricot, .35)
		if light {
			base = base.Mix(white, .52)
		} else {
			base = base.Mix(white, .40)
		}
		soft := [4]s.Color{
			lift(gold).Mix(white, .28),
			lift(apricot).Mix(white, .32),
			lift(lime).Mix(white, .34),
			lift(gold.Mix(white, .36)).Mix(white, .26),
		}
		return orbTone{
			base:   base,
			deep:   base.Mix(midnight, .26),
			glow:   base.Mix(white, .70),
			hues:   soft,
			flow:   .78,
			spin:   .38,
			energy: .74,
			body:   .28,
			edge:   .30,
			dim:    .18,
		}
	case busy:
		base := p.Accent.Mix(p.Done, .46).Mix(white, .10)
		teal := lift(base.Mix(p.ScreenTones[2], .45))
		return orbTone{
			base: base,
			deep: base.Mix(midnight, .44),
			glow: base.Mix(white, .70),
			hues: [4]s.Color{
				teal,
				lift(p.ScreenTones[5]),
				lift(p.ScreenTones[1]),
				lift(p.ScreenTones[0]),
			},
			flow:   .74,
			spin:   .34,
			energy: .84,
			body:   .36,
			edge:   .44,
			dim:    .36,
		}
	case !enabled:
		// A light, quiet marble: pearl grey smoke in a clear glass shell, slow
		// enough to read as resting rather than off. It is deliberately a step
		// lighter than the neutral controls around it so it does not look like
		// a dark hole in the footer.
		var base s.Color
		if light {
			base = p.Text3.Mix(p.Elevated, .70)
		} else {
			base = p.Text3.Mix(white, .18)
		}
		muted := func(c s.Color) s.Color { return c.Mix(p.Text3, .55).Mix(white, .24) }
		body, edge, dim := float32(.40), float32(.28), float32(.20)
		if light {
			// Over a light window the quieter glass needs less body to stay
			// pearl-light instead of turning into a grey disc.
			body, edge, dim = .30, .26, .18
		}
		return orbTone{
			base: base,
			deep: base.Mix(midnight, .20),
			glow: base.Mix(white, .72),
			hues: [4]s.Color{
				muted(cool[0]),
				muted(cool[1]),
				muted(cool[2]),
				muted(cool[3]),
			},
			flow:   .12,
			spin:   .020,
			energy: .36,
			body:   body,
			edge:   edge,
			dim:    dim,
		}
	default:
		base := p.Accent.Mix(white, .08)
		return orbTone{
			base:   base,
			deep:   base.Mix(midnight, .44),
			glow:   base.Mix(white, .72),
			hues:   cool,
			flow:   .24,
			spin:   .055,
			energy: .84,
			body:   .36,
			edge:   .44,
			dim:    .36,
		}
	}
}

// orbShell is the clear glass around the liquid. The state colour lives in
// the liquid, so the shell stays neutral and the same in every state.
func (p Palette) orbShell() chromeGlass {
	surface := p.glassSurface(.18, .14)
	surface.rim = p.glassRim().Alpha(.55)
	return surface
}

// orbShellMaterial carries the state that last painted it. The shell itself
// does not change colour, but keeping the tone in the material makes a state
// change repaint the button even under Reduce Motion, where the liquid rests.
type orbShellMaterial struct {
	shell chromeGlass
	tone  orbTone
}

func (m orbShellMaterial) PaintMaterial(p *ui.Painter, bounds ui.Rect, radii [4]float32) {
	m.shell.PaintMaterial(p, bounds, radii)
}

// composerOrbPaint keeps the orb's small amount of paint state: the colours
// it is leaving and settling on, the drift of the liquid and the turn of the
// swirl. It paints without running a binding or laying anything out.
type composerOrbPaint struct {
	ready    bool
	from, to orbTone
	start    time.Time
	clock    time.Time
	phaseAt  time.Time
	phase    float64
	spin     float64
	hover    float32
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

	hovered, pressed := p.Hovered(), p.Pressed()
	targetHover := float32(0)
	if hovered {
		targetHover = 1
	}
	if pressed {
		targetHover = .45
	}
	var dt float64
	if !still {
		p.AnimationFrameRate(30)
		if st.clock.IsZero() {
			st.clock, st.phaseAt = now, now
		} else {
			dt = now.Sub(st.phaseAt).Seconds()
			st.phaseAt = now
			if dt < 0 || dt >= .25 {
				dt = 0
			}
		}
		if dt > 0 {
			st.hover += (targetHover - st.hover) * float32(1-math.Exp(-dt*16))
		}
	} else {
		st.hover = targetHover
	}
	h := st.hover
	rate := 1 + .8*h
	phase, spin := 0.22, 0.08
	if !still {
		if dt > 0 {
			st.phase += dt * float64(t.flow*rate)
			st.spin += dt * float64(t.spin*rate)
		}
		phase, spin = st.phase, st.spin
	}

	d := min(r.W, r.H)
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	rad := d / 2
	e := t.energy * (1 + .18*h)
	if pressed {
		e *= .86
	}
	box := ui.Rect{X: cx - rad, Y: cy - rad, W: 2 * rad, H: 2 * rad}
	flowAng := phase * 2 * math.Pi
	spinAng := spin * 2 * math.Pi
	white := s.RGBA(255, 255, 255, 1)

	p.Clip(box, rad, func() {
		// The liquid body: a tinted sphere with a deep edge so the glass has
		// volume even before the smoke moves over it.
		p.FillRadialGradient(box, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .46},
			Radius: rad * 1.04,
			Stops: []ui.GradientStop{
				{Color: t.base.Alpha(t.body), At: 0},
				{Color: t.base.Alpha(t.body * .56), At: .46},
				{Color: t.deep.Alpha(t.edge * .62), At: .78},
				{Color: t.deep.Alpha(t.edge), At: 1},
			},
		}, rad)

		// A rotating sweep of the state's hues. In the resting state it turns
		// slowly; while a turn runs it makes a regular, quicker rotation.
		angle := float32(math.Mod(spin*360, 360))
		p.FillConicGradient(box, ui.ConicGradient{
			Angle: angle,
			Stops: []ui.GradientStop{
				{Color: t.hues[0].Alpha(.24 * e), At: 0},
				{Color: t.hues[1].Alpha(.34 * e), At: .18},
				{Color: t.hues[2].Alpha(.20 * e), At: .36},
				{Color: t.hues[3].Alpha(.34 * e), At: .55},
				{Color: t.hues[0].Alpha(.24 * e), At: .74},
				{Color: t.hues[2].Alpha(.30 * e), At: .89},
				{Color: t.hues[0].Alpha(.24 * e), At: 1},
			},
		}, rad)

		// Under the pointer a second, narrower light sweep orbits the glass:
		// the extra glint that says the marble is awake and answers the hand.
		if h > .01 {
			sweep := float32(math.Mod(spin*600+phase*240, 360))
			p.FillConicGradient(box, ui.ConicGradient{
				Angle: sweep,
				Stops: []ui.GradientStop{
					{Color: t.glow.Alpha(0), At: 0},
					{Color: t.glow.Alpha(0), At: .56},
					{Color: t.glow.Alpha(.24 * h), At: .68},
					{Color: white.Alpha(.30 * h), At: .72},
					{Color: t.glow.Alpha(.18 * h), At: .77},
					{Color: t.glow.Alpha(0), At: .88},
					{Color: t.glow.Alpha(0), At: 1},
				},
			}, rad)
		}

		// Two liquid waves drift across the orb, the front one counter to the
		// back, each colored by two of the state's hues.
		st.paintWave(p, cx, cy, rad, .10, .085, flowAng+spinAng*.8, ui.LinearGradient{
			Stops: []ui.GradientStop{
				{Color: t.hues[0].Alpha(.36 * e), At: 0},
				{Color: t.hues[2].Alpha(.22 * e), At: .54},
				{Color: t.deep.Alpha(.28 * e), At: 1},
			},
			Angle: 180,
		})
		st.paintWave(p, cx, cy, rad, .36, .10, -flowAng*1.35+spinAng*1.25+.9, ui.LinearGradient{
			Stops: []ui.GradientStop{
				{Color: t.hues[1].Alpha(.40 * e), At: 0},
				{Color: t.hues[3].Alpha(.24 * e), At: .48},
				{Color: t.deep.Alpha(.34 * e), At: 1},
			},
			Angle: 180,
		})

		// Soft billows of coloured smoke: five moderate lobes, each in one of
		// the state's hues (the last warmed by the glow), orbiting at their own
		// radius as the swirl turns. Five keeps every hue distinct at the
		// button's small size instead of blending into muddy colour.
		for i := 0; i < 5; i++ {
			col := t.hues[i%len(t.hues)]
			if i >= len(t.hues) {
				col = col.Mix(t.glow, .55)
			}
			ang := spinAng*(.60+.10*float64(i)) + flowAng*(.45+.12*float64(i)) + float64(i)*1.43
			orbit := rad * float32(.38+.09*math.Sin(flowAng*.9+float64(i)*1.7))
			bx := cx + orbit*float32(math.Cos(ang))
			by := cy + orbit*float32(math.Sin(ang))*.9
			br := rad * (.35 + .08*float32(math.Sin(ang*1.3+float64(i)*.8)))
			p.FillRadialGradient(ui.Rect{X: bx - br, Y: by - br, W: 2 * br, H: 2 * br}, ui.RadialGradient{
				Center: ui.Point{X: .5, Y: .5},
				Radius: br,
				Stops: []ui.GradientStop{
					{Color: col.Alpha(.54 * e), At: 0},
					{Color: col.Alpha(.30 * e), At: .42},
					{Color: col.Alpha(.10 * e), At: .74},
					{Color: col.Alpha(0), At: 1},
				},
			}, 0)
		}

		// The glass sphere darkens toward its rim, then takes a soft glow of
		// liquid at the bottom and a clean highlight at the upper left.
		p.FillRadialGradient(box, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .48},
			Radius: rad * 1.02,
			Stops: []ui.GradientStop{
				{Color: t.deep.Alpha(0), At: .56},
				{Color: t.deep.Alpha(t.dim * .38 * e), At: .82},
				{Color: t.deep.Alpha(t.dim * e), At: 1},
			},
		}, rad)

		// Hovering lights a soft halo just inside the rim, so the whole marble
		// looks lifted without adding a flat box or an outer shadow.
		if h > .01 {
			p.FillRadialGradient(box, ui.RadialGradient{
				Center: ui.Point{X: .5, Y: .48},
				Radius: rad * 1.02,
				Stops: []ui.GradientStop{
					{Color: t.glow.Alpha(0), At: .58},
					{Color: t.glow.Alpha(.18 * h), At: .82},
					{Color: white.Alpha(.16 * h), At: .92},
					{Color: t.glow.Alpha(0), At: 1},
				},
			}, rad)
		}

		gx, gy := cx+rad*.10, cy+rad*.58
		p.FillRadialGradient(ui.Rect{X: gx - rad*.55, Y: gy - rad*.36, W: rad * 1.10, H: rad * .72}, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .5},
			Radius: rad * .52,
			Stops: []ui.GradientStop{
				{Color: t.glow.Alpha(min(1, .26*e+.08*h)), At: 0},
				{Color: t.glow.Alpha(min(1, .09*e+.03*h)), At: .55},
				{Color: t.glow.Alpha(0), At: 1},
			},
		}, rad*.34)

		hx := cx - rad*.36
		hy := cy - rad*.43 + rad*.035*float32(math.Sin(flowAng*.9))
		p.FillRadialGradient(ui.Rect{X: hx - rad*.36, Y: hy - rad*.26, W: rad * .72, H: rad * .52}, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .5},
			Radius: rad * .36,
			Stops: []ui.GradientStop{
				{Color: white.Alpha(min(1, .66*e*(1+.20*h))), At: 0},
				{Color: white.Alpha(min(1, .18*e*(1+.35*h))), At: .48},
				{Color: white.Alpha(0), At: 1},
			},
		}, rad*.26)
		p.FillRadialGradient(ui.Rect{X: hx - rad*.12, Y: hy - rad*.10, W: rad * .30, H: rad * .24}, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .5},
			Radius: rad * .16,
			Stops: []ui.GradientStop{
				{Color: white.Alpha(min(1, .88*e*(1+.12*h))), At: 0},
				{Color: white.Alpha(min(1, .30*e*(1+.25*h))), At: .52},
				{Color: white.Alpha(0), At: 1},
			},
		}, rad*.11)

		// A small orbiting glint on hover, opposite the main highlight.
		if h > .01 {
			ga := spinAng*1.6 - flowAng*.9 + 2.1
			ggx := cx + rad*.58*float32(math.Cos(ga))
			ggy := cy + rad*.52*float32(math.Sin(ga))
			gr := rad * .16
			p.FillRadialGradient(ui.Rect{X: ggx - gr, Y: ggy - gr, W: 2 * gr, H: 2 * gr}, ui.RadialGradient{
				Center: ui.Point{X: .5, Y: .5},
				Radius: gr,
				Stops: []ui.GradientStop{
					{Color: white.Alpha(.72 * h), At: 0},
					{Color: t.glow.Alpha(.30 * h), At: .46},
					{Color: t.glow.Alpha(0), At: 1},
				},
			}, 0)
		}

		// Inner rim light and the hue catching the bottom lip: the edge of the
		// glass ball itself.
		st.path.Reset()
		st.path.Circle(cx, cy, rad-.8)
		p.StrokePathGradient(&st.path, 1.4, ui.LinearGradient{
			Stops: []ui.GradientStop{
				{Color: white.Alpha(min(1, .72+.18*h)), At: 0},
				{Color: white.Alpha(min(1, .16+.10*h)), At: .38},
				{Color: t.glow.Alpha(min(1, .32*e+.18*h)), At: .72},
				{Color: t.hues[1].Alpha(min(1, .58*e+.18*h)), At: 1},
			},
			Angle: 180,
		})
	})
}

// paintWave fills the orb below a flowing wave line, from its bright crest
// down to the deep body of the liquid.
func (st *composerOrbPaint) paintWave(p *ui.Painter, cx, cy, rad, level, amp float32, phase float64, g ui.LinearGradient) {
	const steps = 26
	width := rad * 2.25
	left := cx - width/2
	top := func(x float32) float32 {
		u := float64((x - cx) / rad)
		w := math.Sin(u*2.9+phase) + .45*math.Sin(u*5.4-phase*1.6+1.15)
		return cy + rad*(level+amp*float32(w))
	}
	st.path.Reset()
	st.path.MoveTo(left, cy+rad*1.15)
	st.path.LineTo(left, top(left))
	for i := 1; i <= steps; i++ {
		x := left + width*float32(i)/steps
		st.path.LineTo(x, top(x))
	}
	st.path.LineTo(left+width, cy+rad*1.15)
	st.path.Close()
	p.FillPathGradient(&st.path, g)
}
