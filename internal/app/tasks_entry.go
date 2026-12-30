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

// refreshTasksRunning reads the active run count from every usable host and
// publishes the total for the sidebar entry. A failed read leaves the last
// known count alone rather than making the glow flicker off.
func (a *App) refreshTasksRunning() {
	if a.tasksRunning == nil {
		return
	}
	if a.settings != nil && a.settings.Get().TasksOff {
		if a.tasksRunning.Peek() != 0 {
			a.tasksRunning.Set(0)
		}
		return
	}
	envs := a.usableTaskEnvs()
	if len(envs) == 0 {
		if a.tasksRunning.Peek() != 0 {
			a.tasksRunning.Set(0)
		}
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
		total, read := 0, false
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
				total += host.Active
				read = true
				mu.Unlock()
			}()
		}
		wg.Wait()
		if !read {
			return
		}
		a.updateQuiet(func() {
			if a.tasksRunning == nil {
				return
			}
			if a.tasksRunning.Peek() != total {
				a.tasksRunning.Set(total)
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

// paintTasksEntryGlow paints the liquid-glass breathing light behind the
// sidebar Tasks entry while a task runs in the background: a soft halo around
// the pill, two drifting blooms of light inside the glass, and a lit rim, all
// breathing together. Reduce Motion rests at a steady glow.
func (a *App) paintTasksEntryGlow(p *ui.Painter, r ui.Rect) {
	if r.W <= 2 || r.H <= 2 || !a.tasksEntryRunning() {
		return
	}
	still := p.ReduceMotion()
	level := float32(.58)
	phase := float64(0)
	if !still {
		const period = 2400 * time.Millisecond
		phase = float64(p.Now().UnixMilli()%period.Milliseconds()) / float64(period.Milliseconds())
		breath := .5 + .5*math.Cos(2*math.Pi*phase)
		level = .30 + .70*float32(math.Pow(breath, 1.4))
		p.AnimationFrameRate(30)
	}
	col := a.pal.Accent
	hot := col.Mix(s.RGBA(255, 255, 255, 1), .72)
	rad := r.H / 2
	// Outer halo: the breathing light spills past the glass edge.
	p.Shadow(r, rad, 0, 0, 10+8*level, 1.5*level, col.Alpha(.34*level))
	drift := float32(math.Sin(2 * math.Pi * phase))
	p.Clip(r, rad, func() {
		cy := r.Y + r.H*.5
		// A broad bloom drifting one way across the pill.
		cx := r.X + r.W*(.5+.28*drift)
		bw, bh := r.W*.62, r.H*1.5
		p.FillRadialGradient(ui.Rect{X: cx - bw/2, Y: cy - bh/2, W: bw, H: bh}, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .5},
			Radius: max(bw, bh) / 2,
			Stops: []ui.GradientStop{
				{Color: hot.Alpha(.22 * level), At: 0},
				{Color: col.Alpha(.16 * level), At: .45},
				{Color: col.Alpha(0), At: 1},
			},
		}, rad)
		// A narrower counter-drifting bloom keeps the light liquid rather than
		// a single dot sliding from side to side.
		cx2 := r.X + r.W*(.5-.32*drift)
		bw2 := r.W * .42
		p.FillRadialGradient(ui.Rect{X: cx2 - bw2/2, Y: cy - r.H*.9, W: bw2, H: r.H * 1.8}, ui.RadialGradient{
			Center: ui.Point{X: .5, Y: .5},
			Radius: max(bw2, r.H*1.8) / 2,
			Stops: []ui.GradientStop{
				{Color: col.Alpha(.20 * level), At: 0},
				{Color: col.Alpha(0), At: 1},
			},
		}, rad)
		// The rim catches the light as it breathes.
		p.Border(r, hot.Alpha(.36*level), 1.1, rad)
	})
}
