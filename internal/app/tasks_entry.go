package app

import (
	"context"
	"math"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// tasksRunningPollInterval is how often the closed Tasks entry asks usable
// hosts whether any task is running, so its glass can breathe with background
// work even while the Tasks window is shut.
var tasksRunningPollInterval = 3 * time.Second

// refreshTasksRunning reads the active run count and the review count from
// every usable host and publishes the totals for the Tasks entry. A failed
// read leaves the last known counts alone rather than making the glow or the
// badge flicker off.
func (a *App) refreshTasksRunning() {
	if a.tasksRunning == nil && a.tasksReview == nil {
		return
	}
	clear := func() {
		if a.tasksRunning != nil && a.tasksRunning.Peek() != 0 {
			a.tasksRunning.Set(0)
		}
		if a.tasksReview != nil && a.tasksReview.Peek() != 0 {
			a.tasksReview.Set(0)
		}
	}
	if a.settings != nil && a.settings.Get().TasksOff {
		clear()
		return
	}
	envs := a.usableTaskEnvs()
	if len(envs) == 0 {
		clear()
		return
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 4*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		var mu sync.Mutex
		active, review, read := 0, 0, false
		for _, env := range envs {
			env := env
			wg.Add(1)
			go func() {
				defer wg.Done()
				host, err := tasks.NewClient(env.Base, env.hc, env.Token).HostStatus(ctx)
				if err != nil {
					return
				}
				mu.Lock()
				active += host.Active
				review += host.Review
				read = true
				mu.Unlock()
			}()
		}
		wg.Wait()
		if !read {
			return
		}
		a.updateQuiet(func() {
			if a.tasksRunning != nil && a.tasksRunning.Peek() != active {
				a.tasksRunning.Set(active)
			}
			if a.tasksReview != nil && a.tasksReview.Peek() != review {
				a.tasksReview.Set(review)
			}
		})
	}()
}

// tasksEntryRunning reports whether background task work should light the
// sidebar entry: the polled count, or the open overview's host status.
func (a *App) tasksEntryRunning() bool {
	if a.tasksRunning != nil && a.tasksRunning.Peek() > 0 {
		return true
	}
	if t := a.tasks; t != nil && t.host != nil && t.host.Active > 0 {
		return true
	}
	return false
}

// watchTasksRunning keeps the entry's active count fresh while the sidebar is
// on screen. The poll lives on the window's clock, so it stops with the
// component and follows the tester's clock in tests.
func (a *App) watchTasksRunning() {
	c := ui.Current()
	stopped := false
	var cancel func()
	var schedule func()
	schedule = func() {
		cancel = c.After(tasksRunningPollInterval, func() {
			if stopped {
				return
			}
			a.refreshTasksRunning()
			schedule()
		})
	}
	started := false
	ui.Effect(func() {
		if a.tasksRunning != nil {
			a.tasksRunning.Get()
		}
		if started {
			return
		}
		started = true
		a.refreshTasksRunning()
		schedule()
	})
	ui.OnCleanup(func() {
		stopped = true
		if cancel != nil {
			cancel()
		}
	})
}

// tasksEntryReview returns how many tasks wait for acceptance, for the Tasks
// entry's red count badge: the polled host total, or the open overview's host
// status when that knows of more.
func (a *App) tasksEntryReview() int {
	n := 0
	if a.tasksReview != nil {
		n = a.tasksReview.Peek()
	}
	if t := a.tasks; t != nil && t.host != nil && t.host.Review > n {
		n = t.host.Review
	}
	return n
}

// tasksEntryReviewBadge renders the red pending-acceptance count on the Tasks
// entry when one or more tasks are waiting in review. The caller anchors it over
// the entry with placement attributes.
func (a *App) tasksEntryReviewBadge(placement ...s.Attr) {
	n := a.tasksEntryReview()
	if n <= 0 {
		return
	}
	attrs := []s.Attr{
		s.FontSize(10), s.FontWeight(s.Bold), s.FixedLineHeight(14),
		s.TextColor(a.pal.Bg), s.Background(a.pal.Blocked),
		s.Padding(0, Space4), s.Radius(RadiusPill), s.NoShrink(true),
	}
	attrs = append(attrs, placement...)
	ui.Text(attentionBadgeText(n)).Style(attrs...)
}

// paintTasksEntryGlow paints the liquid-glass light behind the sidebar Tasks
// entry while a task runs in the background. Instead of one bloom sliding back
// and forth, the pill holds a slow swirl of tinted liquid: a turning wash of
// the accent and its cooler edge, drifting blooms at their own tempos, a soft
// sheen crossing the glass, and a lit arc travelling the rim. The halo and the
// liquid swell with an irregular breath so the motion never falls into an even
// mechanical pulse. Reduce Motion rests at a steady glow.
func (a *App) paintTasksEntryGlow(p *ui.Painter, r ui.Rect) {
	if r.W <= 2 || r.H <= 2 || !a.tasksEntryRunning() {
		return
	}
	still := p.ReduceMotion()
	energy, flow, spin, rimDeg, sheen, sheenEnv := .66, .9, .65, 210.0, .45, .55
	if !still {
		t := float64(p.Now().UnixNano()) / 1e9
		// Two incommensurate swells make an irregular breath rather than an
		// even heartbeat.
		swell := .5 + .5*(.62*math.Sin(t*2*math.Pi/5.9+.4)+.38*math.Sin(t*2*math.Pi/3.7+2.1))
		energy = .38 + .62*swell
		flow = t * 2 * math.Pi / 6.4
		spin = t * 2 * math.Pi / 12.5
		rimDeg = math.Mod(t*360/10.5+16*math.Sin(t*2*math.Pi/6.9), 360)
		raw := math.Mod(t/4.3+.18, 1)
		sheen = -.32 + 1.64*(raw*raw*(3-2*raw))
		sheenEnv = math.Pow(math.Sin(math.Pi*raw), 1.2)
		p.AnimationFrameRate(30)
	}
	e := float32(energy)
	rad := r.H / 2
	cx := r.X + r.W/2
	white := s.RGBA(255, 255, 255, 1)
	col := a.pal.Accent
	hot := col.Mix(white, .82)
	aqua := col.Mix(a.pal.ScreenTones[2], .42)
	deep := col.Mix(a.pal.AccentFill, .55)
	weight := float32(.86)
	if a.pal.isLight() {
		hot = col.Mix(white, .55)
		deep = col
		weight = .74
	}
	// Outer halo: a close coloured breath and a wider, softer spill.
	p.Shadow(r, rad, 0, 1, 6+4*e, .3+.4*e, col.Alpha(.18*e))
	p.Shadow(r, rad, 0, 0, 16+7*e, 0, col.Alpha(.11*e))
	p.Clip(r, rad, func() {
		// The liquid body: a conic turn of accent, its cooler edge and a
		// deeper blue, so the glass reads as tinted liquid even where no
		// bloom sits.
		ang := float32(math.Mod(spin*180/math.Pi, 360))
		p.FillConicGradient(r, ui.ConicGradient{
			Angle: ang,
			Stops: []ui.GradientStop{
				{Color: hot.Alpha(.10 * e * weight), At: 0},
				{Color: col.Alpha(.16 * e * weight), At: .17},
				{Color: aqua.Alpha(.12 * e * weight), At: .35},
				{Color: deep.Alpha(.17 * e * weight), At: .54},
				{Color: col.Alpha(.11 * e * weight), At: .72},
				{Color: hot.Alpha(.15 * e * weight), At: .88},
				{Color: hot.Alpha(.10 * e * weight), At: 1},
			},
		}, rad)
		// Drifting blooms: each wanders the pill on its own slow orbit, so
		// the light folds into itself instead of sweeping side to side.
		for i := 0; i < 4; i++ {
			fi := float64(i)
			th := flow*(.86+.13*fi) + fi*2.17
			ph := flow*(.58+.07*fi) + fi*1.39
			lx := cx + r.W*.33*float32(math.Sin(th))
			ly := r.Y + r.H*.5 + r.H*.27*float32(math.Sin(ph+th*.35))
			br := r.H * float32(.66+.20*math.Sin(th*.83+fi*1.9))
			c := col
			boost := float32(1)
			switch i {
			case 0:
				c, boost = hot, 1.15
			case 1:
				c = aqua
			case 2:
				c = deep
			case 3:
				c, boost = hot, 1.05
			}
			alpha := float32((.26+.05*math.Sin(ph*1.4))*energy*float64(weight)) * boost
			p.FillRadialGradient(ui.Rect{X: lx - br, Y: ly - br, W: 2 * br, H: 2 * br}, ui.RadialGradient{
				Center: ui.Point{X: .5, Y: .5},
				Radius: br,
				Stops: []ui.GradientStop{
					{Color: c.Alpha(alpha), At: 0},
					{Color: c.Alpha(alpha * .42), At: .48},
					{Color: c.Alpha(0), At: 1},
				},
			}, 0)
		}
		// Lit from above and tinted from below, the way the liquid sits in
		// the glass rather than floating flat in it.
		p.FillGradient(r, ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: white.Alpha(.13 * e), At: 0},
				{Color: white.Alpha(.03 * e), At: .34},
				{Color: col.Alpha(0), At: .58},
				{Color: col.Alpha(.12 * e), At: 1},
			},
		}, rad)
		// A narrow sheen slides across the glass, fading in and out at the
		// ends so it reads as light moving, not a white bar looping.
		if sheenEnv > .002 {
			clamp := func(v float64) float32 {
				return float32(math.Max(0, math.Min(1, v)))
			}
			band := .15
			env := float32(sheenEnv) * e * weight
			p.FillGradient(r, ui.LinearGradient{
				Angle: 24,
				Stops: []ui.GradientStop{
					{Color: white.Alpha(0), At: 0},
					{Color: hot.Alpha(.08 * env), At: clamp(sheen - band)},
					{Color: white.Alpha(.24 * env), At: clamp(sheen)},
					{Color: hot.Alpha(.08 * env), At: clamp(sheen + band)},
					{Color: white.Alpha(0), At: 1},
				},
			}, rad)
		}
		// A soft specular bead wanders along the upper edge.
		hx := cx + r.W*.30*float32(math.Sin(flow*.9+1.1))
		hy := r.Y + r.H*.28 + r.H*.08*float32(math.Sin(flow*1.3+.6))
		gr := r.H * .42
		p.FillRadialGradient(ui.Rect{X: hx - gr*1.4, Y: hy - gr*.55, W: gr * 2.8, H: gr * 1.1}, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .5},
			Radius: gr * .55,
			Stops: []ui.GradientStop{
				{Color: white.Alpha(.32 * e * weight), At: 0},
				{Color: hot.Alpha(.12 * e * weight), At: .5},
				{Color: hot.Alpha(0), At: 1},
			},
		}, gr*.4)
	})
	// The rim catches a travelling arc of light, with the rest of the edge
	// staying softly tinted.
	var outline ui.Path
	pillOutline(&outline, r)
	p.StrokePathConicGradient(&outline, 1.2, ui.ConicGradient{
		Angle: float32(rimDeg),
		Stops: []ui.GradientStop{
			{Color: hot.Alpha(.58 * e * weight), At: 0},
			{Color: hot.Alpha(.18 * e * weight), At: .10},
			{Color: col.Alpha(.10 * e * weight), At: .32},
			{Color: col.Alpha(.04 * e * weight), At: .58},
			{Color: col.Alpha(.14 * e * weight), At: .80},
			{Color: hot.Alpha(.24 * e * weight), At: .92},
			{Color: hot.Alpha(.58 * e * weight), At: 1},
		},
	})
}

// pillOutline traces the rounded ends of a pill into path, in the pill's own
// coordinates, for a gradient stroke around its rim.
func pillOutline(path *ui.Path, r ui.Rect) {
	rad := r.H / 2
	k := rad * .5522848
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	cy := y0 + rad
	path.Reset()
	path.MoveTo(x0+rad, y0)
	path.LineTo(x1-rad, y0)
	path.CubeTo(x1-rad+k, y0, x1, cy-k, x1, cy)
	path.CubeTo(x1, cy+k, x1-rad+k, y1, x1-rad, y1)
	path.LineTo(x0+rad, y1)
	path.CubeTo(x0+rad-k, y1, x0, cy+k, x0, cy)
	path.CubeTo(x0, cy-k, x0+rad-k, y0, x0+rad, y0)
	path.Close()
}
