package app

import (
	"reflect"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// The app's tooltips are drawn by one host in the window instead of the
// toolkit's tooltip layer. That layer dismisses a tip when the element it was
// anchored to is rebuilt, which made a tooltip blink whenever the list or panel
// under a resting pointer refreshed. This host anchors one panel to a stable
// box in the window and keeps its content while the hovered element is
// remade, so a stationary pointer sees one steady tip.

const (
	tipShowDelay = 600 * time.Millisecond
	tipWarm      = 400 * time.Millisecond
	tipLinger    = 120 * time.Millisecond
	tipLiveCheck = 120 * time.Millisecond
)

const tipKindProgress = "progress"

// tipRich is the data a tooltip with content of its own shows: the progress
// popover. The zero value means a plain text tip.
type tipRich struct {
	Kind     string
	Progress taskProgress
	State    tasks.State
}

func readTipString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case func() string:
		return t()
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return rv.String()
	case reflect.Func:
		out := rv.Call(nil)
		if len(out) == 1 {
			return out[0].String()
		}
	case reflect.Ptr, reflect.Interface:
		if m, ok := v.(interface{ Peek() string }); ok {
			return m.Peek()
		}
		if m, ok := v.(interface{ Get() string }); ok {
			return m.Get()
		}
	}
	return ""
}

// tipSpec is one element's tooltip registration. It lives as long as the
// element; a remade element gets a new spec, and the host keeps the open tip
// when the new spec reports the same content.
type tipSpec struct {
	host *tipHost
	el   ui.Element
	text func() string
	rich func() tipRich

	// paint-side report cache, touched only by the paint thread.
	repHover bool
	repText  string
	repRich  tipRich
	repRect  ui.Rect
}

type tipEvent struct {
	spec  *tipSpec
	text  string
	rich  tipRich
	rect  ui.Rect
	hover bool
}

type tipHost struct {
	app *App

	open *ui.Signal[bool]
	text *ui.Signal[string]
	rich *ui.Signal[tipRich]
	rect *ui.Signal[ui.Rect]

	mu     sync.Mutex
	events []tipEvent
	queued bool

	// UI-thread state, updated by flush and the timers it schedules.
	cur        *tipSpec
	waitSpec   *tipSpec
	waitText   string
	waitRich   tipRich
	waitRect   ui.Rect
	waitCancel func()
	hideCancel func()
	liveCancel func()
	lastHide   time.Time
}

var (
	tipHostMu       sync.Mutex
	tipHostByWindow = map[any]*tipHost{}
	tipHostLast     *tipHost
)

func registerTipHost(h *tipHost) {
	tipHostMu.Lock()
	defer tipHostMu.Unlock()
	tipHostLast = h
	if k := ui.WindowKey(); k != nil {
		tipHostByWindow[k] = h
	}
}

func currentTipHost() *tipHost {
	tipHostMu.Lock()
	defer tipHostMu.Unlock()
	if k := ui.WindowKey(); k != nil {
		if h := tipHostByWindow[k]; h != nil {
			return h
		}
	}
	return tipHostLast
}

func newTipHost(a *App) *tipHost {
	return &tipHost{
		app:  a,
		open: ui.NewSignal(false),
		text: ui.NewSignal(""),
		rich: ui.NewSignal(tipRich{}),
		rect: ui.NewSignal(ui.Rect{}),
	}
}

func (h *tipHost) ctx() *ui.Context {
	if h == nil || h.app == nil {
		return nil
	}
	return h.app.viewCtx.Load()
}

// mount puts the stable anchor and the tooltip's own layer in the window.
func (a *App) mountTooltipHost() {
	h := newTipHost(a)
	registerTipHost(h)
	anchor := ui.Box().Style(
		s.Position(s.Absolute),
		s.Left(func() float32 { return h.rect.Get().X }),
		s.Top(func() float32 { return h.rect.Get().Y }),
		s.Width(func() float32 { return max(h.rect.Get().W, 1) }),
		s.Height(func() float32 { return max(h.rect.Get().H, 1) }),
	).IgnoreInput(true)
	ui.Show(func() bool { return h.open.Get() }, func() {
		ui.AttachTo(anchor, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: Space8}, func(panel ui.Element) {
			h.buildPanel(panel)
		})
	})
}

func (h *tipHost) buildPanel(panel ui.Element) {
	a := h.app
	panel.Role(ui.RoleTooltip)
	panel.Style(
		s.Padding(Space8, Space12), s.MaxWidth(340), s.Radius(RadiusCard),
		s.Shadow(s.BoxShadow{}), s.BorderWidth(0), s.BorderColor(s.Transparent),
	).Material(a.pal.tooltipGlass())
	panel.Style(s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 12, Spread: 0, Color: a.pal.Shadow.Alpha(.22)}))
	ui.DynamicOn(func() tipRich { return h.rich.Get() }, func(rich tipRich) {
		if rich.Kind == tipKindProgress {
			a.taskProgressTipContent(rich.Progress, rich.State)
			return
		}
		ui.Text(func() string { return h.text.Get() }).Style(
			s.FontSize(12), s.TextColor(a.pal.Text), s.MaxWidth(316),
		)
	})
}

func (h *tipHost) enqueue(ev tipEvent) {
	h.mu.Lock()
	h.events = append(h.events, ev)
	if h.queued {
		h.mu.Unlock()
		return
	}
	h.queued = true
	h.mu.Unlock()
	c := h.ctx()
	if c == nil {
		return
	}
	c.Post(h.flush)
}

func (h *tipHost) flush() {
	h.mu.Lock()
	evs := h.events
	h.events = nil
	h.queued = false
	h.mu.Unlock()
	for _, ev := range evs {
		if ev.hover {
			h.hoverEvent(ev)
		} else {
			h.leaveEvent(ev)
		}
	}
}

func (h *tipHost) cancelWait() {
	if h.waitCancel != nil {
		h.waitCancel()
		h.waitCancel = nil
	}
	h.waitSpec = nil
}

func (h *tipHost) cancelHide() {
	if h.hideCancel != nil {
		h.hideCancel()
		h.hideCancel = nil
	}
}

func (h *tipHost) cancelLive() {
	if h.liveCancel != nil {
		h.liveCancel()
		h.liveCancel = nil
	}
}

func (h *tipHost) empty(text string, rich tipRich) bool {
	return text == "" && rich.Kind == ""
}

func (h *tipHost) hoverEvent(ev tipEvent) {
	if h.empty(ev.text, ev.rich) {
		return
	}
	h.cancelHide()
	if h.open.Peek() {
		h.cur = ev.spec
		if h.text.Peek() != ev.text {
			h.text.Set(ev.text)
		}
		if h.rich.Peek() != ev.rich {
			h.rich.Set(ev.rich)
		}
		if h.rect.Peek() != ev.rect {
			h.rect.Set(ev.rect)
		}
		return
	}
	if h.waitSpec != nil && h.waitText == ev.text && h.waitRich == ev.rich {
		// The same tip on a rebuilt element: keep the timer and move the box.
		h.waitSpec, h.waitRect = ev.spec, ev.rect
		return
	}
	h.cancelWait()
	h.cur = ev.spec
	h.waitSpec = ev.spec
	h.waitText = ev.text
	h.waitRich = ev.rich
	h.waitRect = ev.rect
	c := h.ctx()
	if c == nil {
		return
	}
	if !h.lastHide.IsZero() && c.Now().Sub(h.lastHide) <= tipWarm {
		h.show(ev.spec)
		return
	}
	spec := ev.spec
	h.waitCancel = c.After(tipShowDelay, func() {
		h.waitCancel = nil
		if h.waitSpec == spec && !h.open.Peek() {
			h.show(spec)
		}
	})
}

func (h *tipHost) leaveEvent(ev tipEvent) {
	if h.cur != ev.spec && h.waitSpec != ev.spec {
		return
	}
	if h.hideCancel != nil {
		return
	}
	c := h.ctx()
	if c == nil {
		return
	}
	spec := ev.spec
	h.hideCancel = c.After(tipLinger, func() {
		h.hideCancel = nil
		if h.cur != spec && h.waitSpec != spec {
			return
		}
		h.hide()
	})
}

func (h *tipHost) show(spec *tipSpec) {
	text, rich, rect := h.waitText, h.waitRich, h.waitRect
	h.cancelWait()
	h.cancelHide()
	if spec != nil {
		h.cur = spec
	}
	if h.cur == nil {
		return
	}
	if h.open.Peek() {
		h.startLive()
		return
	}
	if h.text.Peek() != text {
		h.text.Set(text)
	}
	if h.rich.Peek() != rich {
		h.rich.Set(rich)
	}
	if h.rect.Peek() != rect {
		h.rect.Set(rect)
	}
	h.open.Set(true)
	h.startLive()
}

func (h *tipHost) hide() {
	h.cancelWait()
	h.cancelHide()
	h.cancelLive()
	if h.open.Peek() {
		h.open.Set(false)
	}
	h.cur = nil
	if c := h.ctx(); c != nil {
		h.lastHide = c.Now()
	}
}

func (h *tipHost) startLive() {
	h.cancelLive()
	c := h.ctx()
	if c == nil {
		return
	}
	var tick func()
	tick = func() {
		h.liveCancel = nil
		if !h.open.Peek() {
			return
		}
		if h.cur == nil || !h.cur.el.Valid() {
			h.hide()
			return
		}
		if r := h.cur.el.Bounds(); r.W <= 0 || r.H <= 0 {
			h.hide()
			return
		} else if r != h.rect.Peek() {
			h.rect.Set(r)
		}
		h.liveCancel = c.After(tipLiveCheck, tick)
	}
	h.liveCancel = c.After(tipLiveCheck, tick)
}

func (s *tipSpec) report(p *ui.Painter, r ui.Rect, text string, rich tipRich) {
	hovered := p.Hovered() && !p.Pressed()
	if hovered {
		if !s.repHover || s.repText != text || s.repRich != rich || s.repRect != r {
			s.repHover, s.repText, s.repRich, s.repRect = true, text, rich, r
			s.host.enqueue(tipEvent{spec: s, text: text, rich: rich, rect: r, hover: true})
		}
		return
	}
	if s.repHover {
		s.repHover = false
		s.host.enqueue(tipEvent{spec: s, hover: false})
	}
}

func attachTipSpec(el ui.Element, spec *tipSpec) ui.Element {
	h := currentTipHost()
	if !el.Valid() || h == nil {
		return el
	}
	spec.host = h
	spec.el = el
	return el.DrawOver(func(p *ui.Painter, r ui.Rect) {
		text := spec.text()
		var rich tipRich
		if spec.rich != nil {
			rich = spec.rich()
		}
		spec.report(p, r, text, rich)
	})
}

// withTip gives el a tooltip drawn by the app's tooltip host, with the same
// accessible description Tooltip gives it.
func withTip[V ui.StringValue](el ui.Element, v V) ui.Element {
	if !el.Valid() {
		return el
	}
	el = el.Description(v)
	spec := &tipSpec{text: func() string { return readTipString(v) }}
	return attachTipSpec(el, spec)
}

// withTipOverlay gives el a tooltip while keeping a drawing of its own, for
// elements that paint themselves in DrawOver.
func withTipOverlay[V ui.StringValue](el ui.Element, v V, draw func(p *ui.Painter, r ui.Rect)) ui.Element {
	if !el.Valid() {
		return el
	}
	el = el.Description(v)
	h := currentTipHost()
	if h == nil {
		return el
	}
	spec := &tipSpec{host: h, el: el, text: func() string { return readTipString(v) }}
	return el.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if draw != nil {
			draw(p, r)
		}
		spec.report(p, r, spec.text(), tipRich{})
	})
}

// withProgressTip gives the progress ring its staged hover card.
func withProgressTip(el ui.Element, label string, p taskProgress, st tasks.State) ui.Element {
	if !el.Valid() {
		return el
	}
	el = el.Description(label)
	rich := tipRich{Kind: tipKindProgress, Progress: p, State: st}
	spec := &tipSpec{
		text: func() string { return label },
		rich: func() tipRich { return rich },
	}
	return attachTipSpec(el, spec)
}
