package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// orbTone is the liquid inside the composer's one action button. The button
// is a clean glass marble with an etched caustic glyph inside: an upward arrow
// for Send and a rounded square for Stop. At rest it is quiet translucent
// grey-white smoke; once a turn runs its inner blocks drift and shuffle
// through the palette, and an interrupt already in flight is the quickest
// swirl of all.
type orbTone struct {
	base, deep, glow s.Color
	hues             [4]s.Color
	sparks           [8]s.Color // palette the live blobs pick random colours from
	shuffle          float32    // 0 keeps hues fixed, 1 recolours the blobs randomly
	flow             float32    // drift cycles per second
	spin             float32    // regular turns per second of the swirl
	energy           float32    // strength of the light, 0 to 1
	// glyph is the light-etched action symbol inside the glass, with its
	// alpha carrying the current emphasis. arrow is 1 for Send's upward arrow
	// and 0 for Stop's square, so a state change morphs one into the other.
	// hint and cadence drive the glyph's small demonstration motion: Send's
	// arrow rises with an echoing launch, Stop's square breathes; a disabled
	// or resting state keeps hint at zero and the glyph still.
	glyph   s.Color
	arrow   float32
	hint    float32
	cadence float32
	// body, edge and dim keep the glass readable on the small button: how
	// solid the tinted body is, how deep its edge goes and how much the rim
	// vignette darkens it.
	body, edge, dim float32
}

func (t orbTone) mix(o orbTone, k float32) orbTone {
	lerp := func(a, b float32) float32 { return a + (b-a)*k }
	out := orbTone{
		base:    t.base.Mix(o.base, k),
		deep:    t.deep.Mix(o.deep, k),
		glow:    t.glow.Mix(o.glow, k),
		flow:    lerp(t.flow, o.flow),
		spin:    lerp(t.spin, o.spin),
		shuffle: lerp(t.shuffle, o.shuffle),
		energy:  lerp(t.energy, o.energy),
		glyph:   t.glyph.Mix(o.glyph, k),
		arrow:   lerp(t.arrow, o.arrow),
		hint:    lerp(t.hint, o.hint),
		cadence: lerp(t.cadence, o.cadence),
		body:    lerp(t.body, o.body),
		edge:    lerp(t.edge, o.edge),
		dim:     lerp(t.dim, o.dim),
	}
	for i := range t.hues {
		out.hues[i] = t.hues[i].Mix(o.hues[i], k)
	}
	for i := range t.sparks {
		out.sparks[i] = t.sparks[i].Mix(o.sparks[i], k)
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
	lift := func(c s.Color) s.Color {
		if light {
			return c.Mix(white, .32)
		}
		return c.Mix(white, .18)
	}
	var sparks [8]s.Color
	for i, c := range p.ScreenTones {
		sparks[i] = lift(c)
	}
	cool := [4]s.Color{
		lift(p.ScreenTones[1]), // violet
		lift(p.ScreenTones[2]), // teal
		lift(p.ScreenTones[4]), // pink
		lift(p.ScreenTones[5]), // green
	}
	// The resting marble is quiet grey-white smoke, translucent enough to
	// sit softly in the footer instead of reading as a dark hole.
	quietBase := p.Text3.Mix(p.Elevated, .45)
	if !light {
		quietBase = p.Text3.Mix(white, .28)
	}
	quiet := func(c s.Color) s.Color { return c.Mix(quietBase, .68).Mix(white, .26) }
	quietHues := [4]s.Color{
		quiet(cool[0]),
		quiet(cool[1]),
		quiet(cool[2]),
		quiet(cool[3]),
	}
	// The glyph is ink on the glass, not a second surface: light enough for
	// the tinted orb in dark mode, deep enough for the pale pastel orb in
	// light mode, and always present (only quieter) when Send is disabled so a
	// first-time reader can see what the marble will do before typing.
	sendInk := func(alpha float32) s.Color {
		if light {
			return p.AccentFill.Alpha(alpha)
		}
		return white.Alpha(alpha)
	}
	sendQuietInk := func(alpha float32) s.Color {
		if light {
			return p.Text3.Alpha(alpha)
		}
		return white.Alpha(alpha)
	}
	// Stop's mark is a neutral etched stone square rather than a red glyph:
	// it sits in the marble like the arrow does, without shouting over the
	// warm liquid.
	stoneInk := func(alpha float32) s.Color {
		if light {
			return p.Text3.Alpha(alpha)
		}
		return p.Text2.Alpha(alpha)
	}
	switch {
	case kind == composerActionStop:
		// Warm translucent honey glass; the live blobs inside shuffle through
		// the palette while the turn runs.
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
			base:    base,
			deep:    base.Mix(midnight, .24),
			glow:    base.Mix(white, .74),
			hues:    soft,
			sparks:  sparks,
			shuffle: 1,
			flow:    .54,
			spin:    .26,
			energy:  .80,
			glyph:   stoneInk(.24),
			arrow:   0,
			hint:    .35,
			cadence: .42,
			body:    .18,
			edge:    .20,
			dim:     .12,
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
			base:    base,
			deep:    base.Mix(midnight, .26),
			glow:    base.Mix(white, .70),
			hues:    soft,
			sparks:  sparks,
			shuffle: 1,
			flow:    .78,
			spin:    .38,
			energy:  .74,
			glyph:   stoneInk(.12),
			arrow:   0,
			hint:    .20,
			cadence: .42,
			body:    .16,
			edge:    .18,
			dim:     .10,
		}
	case busy:
		base := p.Accent.Mix(p.Done, .46).Mix(white, .10)
		teal := lift(base.Mix(p.ScreenTones[2], .45))
		return orbTone{
			base:   base,
			deep:   base.Mix(midnight, .44),
			glow:   base.Mix(white, .70),
			sparks: sparks,
			hues: [4]s.Color{
				teal,
				lift(p.ScreenTones[5]),
				lift(p.ScreenTones[1]),
				lift(p.ScreenTones[0]),
			},
			shuffle: 1,
			flow:    .74,
			spin:    .34,
			energy:  .84,
			glyph:   white.Alpha(.38),
			arrow:   1,
			hint:    .78,
			cadence: .85,
			body:    .18,
			edge:    .22,
			dim:     .14,
		}
	case !enabled:
		// Disabled is the quieter state: slightly more transparent pearl
		// glass, still with enough edge contrast to keep its place in the
		// footer visible in both themes.
		base := quietBase.Mix(p.Text3, .28)
		body, edge, dim := float32(.18), float32(.22), float32(.12)
		if light {
			base = p.Text3.Mix(p.Elevated, .58)
			body, edge, dim = .16, .20, .11
		}
		return orbTone{
			base:    base,
			deep:    base.Mix(midnight, .20),
			glow:    base.Mix(white, .84),
			hues:    quietHues,
			flow:    .06,
			spin:    .012,
			energy:  .38,
			glyph:   sendQuietInk(.16),
			arrow:   1,
			hint:    0,
			cadence: 0,
			body:    body,
			edge:    edge,
			dim:     dim,
		}
	default:
		return orbTone{
			base:    quietBase,
			deep:    quietBase.Mix(midnight, .24),
			glow:    quietBase.Mix(white, .90),
			hues:    quietHues,
			flow:    .14,
			spin:    .032,
			energy:  .54,
			glyph:   sendInk(.36),
			arrow:   1,
			hint:    1,
			cadence: .42,
			body:    .28,
			edge:    .32,
			dim:     .18,
		}
	}
}

// orbShell is the clear glass around the liquid. The state colour lives in
// the liquid, so the shell stays neutral and the same in every state.
func (p Palette) orbShell() chromeGlass {
	surface := p.glassSurface(.20, .16)
	surface.rim = p.glassRim().Alpha(.70)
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
	elapsed  float64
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
			st.elapsed += dt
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
	e := t.energy * (1 + .10*h)
	if pressed {
		e *= .86
	}
	// Hovering lifts the opacity of the liquid and its inner blocks so the
	// resting marble reads as ready to pick rather than inert.
	op := float32(1 + .40*h)
	if pressed {
		op *= .88
	}
	box := ui.Rect{X: cx - rad, Y: cy - rad, W: 2 * rad, H: 2 * rad}
	flowAng := phase * 2 * math.Pi
	spinAng := spin * 2 * math.Pi
	white := s.RGBA(255, 255, 255, 1)
	// While a turn runs the inner blocks pick new palette colours every beat,
	// cross-fading into the next choice instead of snapping.
	blobColor := func(i int) s.Color {
		base := t.hues[i%len(t.hues)]
		if t.shuffle <= 0 {
			return base
		}
		slot := int64(st.elapsed / orbColourPeriod)
		k := float32(1)
		if still {
			slot = 0
		} else {
			frac := st.elapsed/orbColourPeriod - float64(slot)
			k = float32(min(1, frac/orbColourBlend))
			k = k * k * (3 - 2*k)
		}
		a := t.sparks[orbSparkIndex(i, slot-1, len(t.sparks))]
		b := t.sparks[orbSparkIndex(i, slot, len(t.sparks))]
		return base.Mix(a.Mix(b, k), t.shuffle)
	}
	c0, c1, c2, c3 := blobColor(0), blobColor(1), blobColor(2), blobColor(3)

	p.Clip(box, rad, func() {
		// The liquid body: a tinted sphere with a deep edge so the glass has
		// volume even before the smoke moves over it.
		p.FillRadialGradient(box, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .46},
			Radius: rad * 1.04,
			Stops: []ui.GradientStop{
				{Color: t.base.Alpha(min(1, t.body*(1+.30*h))), At: 0},
				{Color: t.base.Alpha(min(1, t.body*.56*(1+.30*h))), At: .46},
				{Color: t.deep.Alpha(min(1, t.edge*.62*op)), At: .78},
				{Color: t.deep.Alpha(min(1, t.edge*op)), At: 1},
			},
		}, rad)

		// A rotating sweep of the state's hues. In the resting state it turns
		// slowly; while a turn runs it makes a regular, quicker rotation.
		angle := float32(math.Mod(spin*360, 360))
		p.FillConicGradient(box, ui.ConicGradient{
			Angle: angle,
			Stops: []ui.GradientStop{
				{Color: c0.Alpha(min(1, .22*e*op)), At: 0},
				{Color: c1.Alpha(min(1, .30*e*op)), At: .18},
				{Color: c2.Alpha(min(1, .18*e*op)), At: .36},
				{Color: c3.Alpha(min(1, .30*e*op)), At: .55},
				{Color: c0.Alpha(min(1, .22*e*op)), At: .74},
				{Color: c2.Alpha(min(1, .26*e*op)), At: .89},
				{Color: c0.Alpha(min(1, .22*e*op)), At: 1},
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

		// Soft billows of coloured smoke: five moderate lobes, each in one of
		// the state's hues (the last warmed by the glow), orbiting at their own
		// radius as the swirl turns. Five keeps every hue distinct at the
		// button's small size instead of blending into muddy colour.
		for i := 0; i < 5; i++ {
			col := blobColor(i)
			if i >= len(t.hues) {
				col = col.Mix(t.glow, .45)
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
					{Color: col.Alpha(min(1, .34*e*op)), At: 0},
					{Color: col.Alpha(min(1, .20*e*op)), At: .42},
					{Color: col.Alpha(min(1, .07*e*op)), At: .74},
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

		// The etched action glyph sits above the liquid and under the rim:
		// a familiar arrow for Send / a square for Stop so a first-time reader
		// knows the marble's job without a label, with a small launch or
		// breathing hint to show that it answers a press.
		var wave, echo float32
		echo = -1
		if !still && t.hint > 0 && t.cadence > 0 {
			cyc := math.Mod(st.elapsed*float64(t.cadence), 1)
			wave = float32(math.Sin(cyc * 2 * math.Pi))
			if cyc < .55 {
				echo = float32(cyc / .55)
			}
		}
		st.paintActionGlyph(p, cx, cy, rad, t, h, wave, echo, still)

		// Inner rim light and the hue catching the bottom lip: the edge of the
		// glass ball itself.
		st.path.Reset()
		st.path.Circle(cx, cy, rad-.8)
		p.StrokePathGradient(&st.path, 1.4, ui.LinearGradient{
			Stops: []ui.GradientStop{
				{Color: white.Alpha(min(1, .72+.18*h)), At: 0},
				{Color: white.Alpha(min(1, .16+.10*h)), At: .38},
				{Color: t.glow.Alpha(min(1, .32*e+.18*h)), At: .72},
				{Color: c1.Alpha(min(1, (.50*e+.16*h)*op)), At: 1},
			},
			Angle: 180,
		})
	})
}

// paintActionGlyph draws the etched symbol inside the glass. The arrow and
// square cross-fade while the state changes, so the marble morphs from "send"
// to "stop" in the same liquid rather than swapping a flat icon. The motion is
// deliberately small: Send's arrow drifts upward and leaves a fading echo once
// per beat to suggest launching, and Stop's square breathes in place. Reduce
// Motion keeps the glyph visible with no drift, echo or pulse.
func (st *composerOrbPaint) paintActionGlyph(p *ui.Painter, cx, cy, rad float32, t orbTone, h, wave, echo float32, still bool) {
	if t.glyph.A == 0 {
		return
	}
	ink := t.glyph.Alpha(1 + .14*h)
	shadow := float32(.18)
	if t.arrow > .01 {
		weight := t.arrow
		lift := h * rad * .035
		if !still && t.hint > 0 {
			lift += t.hint * rad * .045 * (.55 + .45*wave)
		}
		if !still && echo >= 0 && t.hint > 0 {
			ga := .24 * (1 - echo) * min(1, echo*4) * t.hint
			gy := cy - rad*(.06+.58*echo) - h*rad*.02
			st.drawOrbArrow(p, cx, gy, rad*.92, max(1.4, rad*.145), t.glyph.Alpha(ga), 0)
		}
		st.drawOrbArrow(p, cx, cy-lift, rad, max(1.6, rad*.165), ink.Alpha(weight), shadow*weight)
	}
	if t.arrow < .99 {
		weight := 1 - t.arrow
		scale := float32(1 + h*.025)
		if !still && t.hint > 0 {
			// Stop breathes only a breath: enough to feel alive in the glass,
			// not a pulsing block in the middle of the marble.
			scale += t.hint * .015 * wave
		}
		st.drawOrbSquare(p, cx, cy, rad, scale, ink.Alpha(weight), shadow*weight)
	}
}

// drawOrbArrow carves the upward send arrow into the glass: a soft dark
// shadow below, a faint light lip above, and a translucent ink stroke that
// lets the liquid behind read through the impression.
func (st *composerOrbPaint) drawOrbArrow(p *ui.Painter, cx, cy, rad, stroke float32, col s.Color, shadowAlpha float32) {
	build := func(x, y float32) {
		halfW := rad * .30
		top := y - rad*.30
		bottom := y + rad*.31
		shoulder := top + rad*.30
		st.path.Reset()
		st.path.MoveTo(x, bottom).LineTo(x, top)
		st.path.MoveTo(x-halfW, shoulder).LineTo(x, top).LineTo(x+halfW, shoulder)
		st.path.Cap(ui.RoundCap).Join(ui.RoundJoin)
	}
	if shadowAlpha > 0 {
		build(cx+rad*.02, cy+rad*.06)
		p.StrokePath(&st.path, stroke, s.RGBA(6, 14, 28, shadowAlpha*.85))
	}
	build(cx-rad*.01, cy-rad*.03)
	p.StrokePath(&st.path, stroke*.75, s.RGBA(255, 255, 255, .10))
	build(cx, cy)
	p.StrokePath(&st.path, stroke*1.8, col.Alpha(.07))
	p.StrokePath(&st.path, stroke, col)
}

// drawOrbSquare carves the rounded stop square into the glass: a quiet dark
// shadow below, a faint light lip above and a translucent outline with only
// a whisper of wash inside, so the liquid stays visible through the mark.
func (st *composerOrbPaint) drawOrbSquare(p *ui.Painter, cx, cy, rad, scale float32, col s.Color, shadowAlpha float32) {
	half := rad * .285 * scale
	radius := half * .42
	box := ui.Rect{X: cx - half, Y: cy - half, W: 2 * half, H: 2 * half}
	if shadowAlpha > 0 {
		p.Fill(ui.Rect{X: box.X + rad*.02, Y: box.Y + rad*.06, W: box.W, H: box.H}, s.RGBA(6, 14, 28, shadowAlpha*.50), radius)
	}
	pad := rad * .055
	p.Fill(ui.Rect{X: box.X - pad, Y: box.Y - pad, W: box.W + 2*pad, H: box.H + 2*pad}, col.Alpha(.06), radius+pad*.6)
	// The interior stays glassy: a faint tinted wash that never becomes a
	// flat solid square.
	p.FillRadialGradient(box, ui.RadialGradient{
		Center: ui.Point{X: .42, Y: .38},
		Radius: half * 1.35,
		Stops: []ui.GradientStop{
			{Color: col.Alpha(.14), At: 0},
			{Color: col.Alpha(.08), At: .56},
			{Color: col.Alpha(.04), At: 1},
		},
	}, radius)
	// Thin rounded outline, drawn as the same etched line as the Send arrow.
	x0, y0, x1, y1 := box.X, box.Y, box.X+box.W, box.Y+box.H
	st.path.Reset()
	st.path.MoveTo(x0+radius, y0).LineTo(x1-radius, y0)
	st.path.QuadTo(x1, y0, x1, y0+radius).LineTo(x1, y1-radius)
	st.path.QuadTo(x1, y1, x1-radius, y1).LineTo(x0+radius, y1)
	st.path.QuadTo(x0, y1, x0, y1-radius).LineTo(x0, y0+radius)
	st.path.QuadTo(x0, y0, x0+radius, y0).Close()
	st.path.Cap(ui.RoundCap).Join(ui.RoundJoin)
	stroke := max(1.1, rad*.095)
	// Top-light lip, as if the outline were cut into the glass.
	p.Fill(ui.Rect{X: box.X + radius*.4, Y: box.Y - rad*.012, W: box.W - radius*.8, H: max(1, rad*.035)}, s.RGBA(255, 255, 255, .09), rad*.02)
	p.StrokePath(&st.path, stroke*1.8, col.Alpha(.05))
	p.StrokePath(&st.path, stroke, col)
}

const (
	orbColourPeriod = .85 // seconds each randomly chosen blob colour holds
	orbColourBlend  = .28 // share of the period spent cross-fading
)

// orbSparkIndex is the deterministic random pick for one blob in one colour
// beat. The hash keeps the painting pure and device-independent, and avoids
// repeating the previous beat's colour so the change stays visible.
func orbSparkIndex(blob int, slot int64, n int) int {
	if n <= 1 {
		return 0
	}
	hash := func(s int64) int {
		x := uint64(s)*0x9e3779b97f4a7c15 ^ uint64(blob+1)*0xbf58476d1ce4e5b9
		x ^= x >> 30
		x *= 0xbf58476d1ce4e5b9
		x ^= x >> 27
		x *= 0x94d049bb133111eb
		x ^= x >> 31
		return int(x % uint64(n))
	}
	idx := hash(slot)
	if slot > 0 && idx == hash(slot-1) {
		idx = (idx + 1 + blob%(n-1)) % n
	}
	return idx
}
