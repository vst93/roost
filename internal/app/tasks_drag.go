package app

import (
	"context"
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// taskMoveAllowed reports whether the board and list accept dropping a ticket
// from one stage onto another. The server still decides; refusing early lets
// the palette say why instead of posting a request that bounces.
func taskMoveAllowed(from, to tasks.State) bool {
	if from == to || to == "" {
		return false
	}
	switch from {
	case tasks.StateBacklog:
		return to == tasks.StateQueued || to == tasks.StateCanceled
	case tasks.StateQueued:
		return to == tasks.StateBacklog || to == tasks.StateCanceled
	case tasks.StateRunning, tasks.StateIntegrating:
		return to == tasks.StateCanceled
	case tasks.StateReview, tasks.StateBlocked:
		return to == tasks.StateDone || to == tasks.StateQueued || to == tasks.StateBacklog
	case tasks.StateDone:
		return to == tasks.StateReview
	}
	return false
}

// noteTaskDropSlot records the rectangle of one drop target as it is painted,
// so a drag can ask which stage sits under the pointer.
func (a *App) noteTaskDropSlot(st tasks.State, r ui.Rect) {
	if a.taskDropRect == nil {
		a.taskDropRect = map[tasks.State]ui.Rect{}
	}
	a.taskDropRect[st] = r
}

// noteTaskCardRect records where each card was painted, so the drop
// placeholder can sit after the cards already in the target stage.
func (a *App) noteTaskCardRect(id string, r ui.Rect) {
	if a.taskCardRect == nil {
		a.taskCardRect = map[string]ui.Rect{}
	}
	a.taskCardRect[id] = r
}

// taskDropTargetAt returns the stage whose drop rectangle holds the point.
func (a *App) taskDropTargetAt(x, y float32) tasks.State {
	for st, r := range a.taskDropRect {
		if x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
			return st
		}
	}
	return ""
}

// taskDragPointer is the drag gesture on a card: press, move past a small
// slop, then release over another stage to move the ticket there.
func (a *App) taskDragPointer(t *tasksOverview, tk tasks.Task) func(ui.PointerEvent) {
	return func(ev ui.PointerEvent) {
		if a.phone() {
			// A finger drag on a card fights the list's scroll; phones move
			// tickets from the card menu instead.
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			a.taskDragID = tk.ID
			a.taskDragFrom = tk.State
			a.taskDragStartX = ev.Window.X
			a.taskDragStartY = ev.Window.Y
			a.taskDragX = ev.Window.X
			a.taskDragY = ev.Window.Y
			// Where inside the card the pointer took hold, so the ghost sits
			// exactly over the card instead of jumping to the pointer.
			if r, ok := a.taskCardRect[tk.ID]; ok && r.W > 0 {
				a.taskDragGrabX = ev.Window.X - r.X
				a.taskDragGrabY = ev.Window.Y - r.Y
				a.taskDragW = r.W
				a.taskDragH = r.H
			} else {
				a.taskDragGrabX = 16
				a.taskDragGrabY = 16
			}
			a.taskDragActive = false
			a.taskDragTarget = ""
		case ui.PointerMove:
			if a.taskDragID != tk.ID {
				return
			}
			a.taskDragX = ev.Window.X
			a.taskDragY = ev.Window.Y
			if !a.taskDragActive {
				if abs32(ev.Window.X-a.taskDragStartX) < 8 && abs32(ev.Window.Y-a.taskDragStartY) < 8 {
					return
				}
				a.taskDragActive = true
				a.taskDragHint = ""
			}
			target := a.taskDropTargetAt(ev.Window.X, ev.Window.Y)
			if target != a.taskDragTarget {
				a.taskDragTarget = target
				a.refresh()
			}
		case ui.PointerRelease, ui.PointerCancel:
			if a.taskDragID != tk.ID {
				return
			}
			id, from, active, target := a.taskDragID, a.taskDragFrom, a.taskDragActive, a.taskDragTarget
			a.taskDragID = ""
			a.taskDragActive = false
			a.taskDragTarget = ""
			if !active {
				return
			}
			// A drag that ends on the same card still lands as a click, so
			// remember when one finished and let the card ignore that click.
			a.taskDragEndAt = time.Now()
			a.refresh()
			if target == "" || target == from {
				return
			}
			if !taskMoveAllowed(from, target) {
				a.showTaskDragHint(S("tasks.drag.blocked"))
				return
			}
			a.moveTaskState(id, target, from, true)
		}
	}
}

// showTaskDragHint flashes a one-line hint for a moment, then clears it.
func (a *App) showTaskDragHint(msg string) {
	a.taskDragHint = msg
	a.taskDragHintSeq++
	seq := a.taskDragHintSeq
	time.AfterFunc(1600*time.Millisecond, func() {
		a.updateQuiet(func() {
			if a.taskDragHintSeq == seq {
				a.taskDragHint = ""
				a.refresh()
			}
		})
	})
	a.refresh()
}

// taskDropBackground is the wash a stage shows while a dragged card hangs over
// it: the accent when the drop would be accepted, a soft danger when not.
func (a *App) taskDropBackground(st tasks.State) (s.Color, bool) {
	if !a.taskDragActive || a.taskDragTarget != st {
		return s.Color{}, false
	}
	if st == a.taskDragFrom {
		// The stage the card came from is where it already is: hovering it
		// is a no-op, not a refused drop, so it stays plain.
		return s.Color{}, false
	}
	if taskMoveAllowed(a.taskDragFrom, st) {
		return a.pal.AccentTint, true
	}
	return a.pal.Danger.Alpha(.14), true
}

// taskDragPulse is the breathing value (0..1) a drop placeholder shows while
// a card hangs over a stage, and it asks for the next frame so the pulse keeps
// moving for as long as the drag lasts.
func (a *App) taskDragPulse(p *ui.Painter) float32 {
	if p.ReduceMotion() {
		return 1
	}
	const period = 900 * time.Millisecond
	u := float64(p.Now().UnixMilli()%period.Milliseconds()) / float64(period.Milliseconds())
	p.RepaintAfter(time.Second / 30)
	return float32(0.5 + 0.5*math.Sin(u*2*math.Pi))
}

// taskDropSlot is where the breathing placeholder sits inside a drop target:
// after the cards already in that stage, or right under the heading when the
// stage is empty, and never past the bottom of the stage.
func taskDropSlot(r ui.Rect, ids []string, cards map[string]ui.Rect, header float32, dropH float32) ui.Rect {
	if dropH <= 0 {
		dropH = 56
	}
	bottom := r.Y + header
	for _, id := range ids {
		if cr, ok := cards[id]; ok && cr.Y+cr.H > bottom {
			bottom = cr.Y + cr.H
		}
	}
	maxY := r.Y + r.H - Space8 - dropH
	if maxY < r.Y+header {
		maxY = r.Y + header
	}
	y := bottom + Space8
	if y > maxY {
		y = maxY
	}
	if y+dropH > r.Y+r.H-Space8 {
		dropH = r.Y + r.H - Space8 - y
	}
	return ui.Rect{X: r.X + Space8, Y: y, W: r.W - 2*Space8, H: dropH}
}

// taskDropPlaceholder paints the slot the dragged card would land in: a
// card-sized dashed hole that breathes while the drag is over the stage.
func (a *App) taskDropPlaceholder(p *ui.Painter, r ui.Rect, ids []string, header float32, ink s.Color) {
	slot := taskDropSlot(r, ids, a.taskCardRect, header, a.taskDragH)
	pulse := a.taskDragPulse(p)
	p.Fill(slot, ink.Alpha(.08+.10*pulse), RadiusCard)
	p.StrokeDashed(ui.Rect{X: slot.X + 1, Y: slot.Y + 1, W: slot.W - 2, H: slot.H - 2}, ink.Alpha(.45+.40*pulse), RadiusCard, 1.5)
}

// paintTaskDropTarget paints one stage while a card is dragged over it: the
// wash, and the breathing card-sized slot. A stage the drag may not reach
// turns red without a slot, so a refused drop is visible before the release.
func (a *App) paintTaskDropTarget(p *ui.Painter, r ui.Rect, st tasks.State, ids []string, header float32) {
	a.noteTaskDropSlot(st, r)
	if _, ok := a.taskDropBackground(st); !ok {
		return
	}
	ink := a.pal.AccentText
	if !taskMoveAllowed(a.taskDragFrom, st) {
		ink = a.pal.Danger
		p.Fill(r, ink.Alpha(.05), RadiusCard)
		p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, ink.Alpha(.6), RadiusCard, 1.5)
		return
	}
	p.Fill(r, ink.Alpha(.04), RadiusCard)
	a.taskDropPlaceholder(p, r, ids, header, ink)
}

// paintTaskDropWash is the same wash for a stage that makes room for the
// dragged card itself: the list puts a placeholder element in its column, so
// the painter only tints the group and marks a stage the drag cannot reach.
func (a *App) paintTaskDropWash(p *ui.Painter, r ui.Rect, st tasks.State) {
	a.noteTaskDropSlot(st, r)
	if _, ok := a.taskDropBackground(st); !ok {
		return
	}
	ink := a.pal.AccentText
	if !taskMoveAllowed(a.taskDragFrom, st) {
		ink = a.pal.Danger
		p.Fill(r, ink.Alpha(.05), RadiusCard)
		p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, ink.Alpha(.6), RadiusCard, 1.5)
		return
	}
	p.Fill(r, ink.Alpha(.04), RadiusCard)
}

// taskDropPlaceholderEl is the list's in-flow placeholder: a card-sized slot
// that breathes. It is a real child of the group, so the group grows to make
// room instead of the slot being painted across a card that is already there.
func (a *App) taskDropPlaceholderEl() ui.Element {
	h := a.taskDragH
	if h <= 0 {
		h = 44
	}
	el := ui.Box().Style(s.Width(s.Fill), s.Height(h), s.Radius(RadiusCard))
	el.DrawOver(func(p *ui.Painter, r ui.Rect) {
		pulse := a.taskDragPulse(p)
		ink := a.pal.AccentText
		p.Fill(r, ink.Alpha(.08+.10*pulse), RadiusCard)
		p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, ink.Alpha(.45+.40*pulse), RadiusCard, 1.5)
	})
	return el
}

// openTaskCard opens a card's detail unless the pointer was just dragging it:
// the click a card gets on release is part of the drag, not a request to open.
func (a *App) openTaskCard(id string) {
	if time.Since(a.taskDragEndAt) < 300*time.Millisecond {
		return
	}
	a.openTaskDetail(id)
}

// taskMovedFlash marks the card that just landed so it is lit for a moment
// in the stage it moved to.
type taskMovedFlash struct {
	ID string
	At time.Time
}

// taskUndoState is the move the toast still offers to take back.
type taskUndoState struct {
	ID    string
	Title string
	From  tasks.State
	To    tasks.State
	Seq   int
}

// paintTaskCardOver is the drag and settle painting every task card shares:
// the rect it was painted at (for the placeholder), the lifted look while it
// is the one being dragged, and a short accent ring when it just landed.
func (a *App) paintTaskCardOver(p *ui.Painter, r ui.Rect, tk tasks.Task) {
	a.noteTaskCardRect(tk.ID, r)
	if a.taskDragID == tk.ID {
		a.taskDragH = r.H
		a.taskDragW = r.W
		if a.taskDragActive {
			p.Fill(r, a.pal.Panel.Alpha(.55), RadiusCard)
			p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, a.pal.AccentText.Alpha(.55), RadiusCard, 1.5)
		}
	}
	if f := a.taskMovedFlash; f.ID == tk.ID && !f.At.IsZero() {
		if age := time.Since(f.At); age < 600*time.Millisecond {
			left := float32(age) / float32(600*time.Millisecond)
			p.Border(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1, H: r.H - 1}, a.pal.AccentText.Alpha(.9*(1-left)), 1.5, RadiusCard)
			p.RepaintAfter(time.Second / 30)
		}
	}
}

// taskDragCard is the ticket currently in the air.
func (a *App) taskDragCard() (tasks.Task, bool) {
	t := a.tasks
	if t == nil || a.taskDragID == "" {
		return tasks.Task{}, false
	}
	for _, tk := range t.list {
		if tk.ID == a.taskDragID {
			return tk, true
		}
	}
	return tasks.Task{}, false
}

// clipText shapes text to fit maxW on one line, dropping runes until the
// ellipsis fits. It is used for the drag ghost, which is painted, not laid
// out, so the toolkit's own ellipsis does not apply.
func clipText(p *ui.Painter, text string, st s.Attr, maxW float32) *ui.TextLayout {
	lay := ui.ShapeText(text, st, 0)
	if lay.Width <= maxW {
		return lay
	}
	runes := []rune(text)
	lo, hi := 1, len(runes)
	best := ui.ShapeText("…", st, 0)
	for lo <= hi {
		mid := (lo + hi) / 2
		lay = ui.ShapeText(string(runes[:mid])+"…", st, 0)
		if lay.Width <= maxW {
			best = lay
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best
}

// paintTaskDragGhost draws the card that follows the pointer while a ticket
// is dragged: the same size and content as the card it was lifted from, with
// its outline in the accent when the stage under the pointer would take it
// and in red when it would not.
func (a *App) paintTaskDragGhost(p *ui.Painter) {
	if !a.taskDragActive || a.taskDragID == "" {
		return
	}
	tk, ok := a.taskDragCard()
	if !ok {
		return
	}
	w, h := a.taskDragW, a.taskDragH
	if w <= 0 {
		w = 240
	}
	// A list card is as wide as the list; carried by the pointer it would
	// read as a slab across the window, so the ghost keeps a card's width.
	if w > 380 {
		w = 380
	}
	if h <= 0 {
		h = 56
	}
	x, y := a.taskDragX-a.taskDragGrabX, a.taskDragY-a.taskDragGrabY
	// The ghost never leaves the window it belongs to: its edge stops at the
	// window's, so a card dragged past the side stays whole and readable.
	if ww, wh := windowSize(); ww > 0 && wh > 0 {
		if x < Space8 {
			x = Space8
		}
		if x+w > ww-Space8 {
			x = ww - Space8 - w
		}
		if y < Space8 {
			y = Space8
		}
		if y+h > wh-Space8 {
			y = wh - Space8 - h
		}
	}
	body := ui.Rect{X: x, Y: y, W: w, H: h}
	ink := a.pal.AccentText
	if a.taskDragTarget != "" && a.taskDragTarget != a.taskDragFrom {
		if !taskMoveAllowed(a.taskDragFrom, a.taskDragTarget) {
			ink = a.pal.Danger
		}
	} else {
		ink = a.pal.Stroke
	}
	p.Fill(ui.Rect{X: x + 1, Y: y + 6, W: w, H: h}, s.RGBA(0, 0, 0, .16), RadiusCard)
	p.Fill(ui.Rect{X: x, Y: y + 3, W: w, H: h}, s.RGBA(0, 0, 0, .14), RadiusCard)
	p.Fill(body, a.pal.Elevated, RadiusCard)
	p.Border(ui.Rect{X: x + 0.5, Y: y + 0.5, W: w - 1, H: h - 1}, ink.Alpha(.85), 1.5, RadiusCard)

	pad := float32(Space12)
	title := clipText(p, tk.Title, s.FontSize(12), w-2*pad)
	p.Text(title, x+pad, y+9, a.pal.Text)

	meta := taskNumberLabel(tk)
	if meta != "" {
		meta += " · "
	}
	meta += a.taskStateLabel(tk.State)
	if a.taskDragTarget != "" && a.taskDragTarget != a.taskDragFrom {
		meta += "  →  " + a.taskStateLabel(a.taskDragTarget)
	}
	metaInk := a.pal.Text3
	if ink != a.pal.Stroke {
		metaInk = ink
	}
	p.Text(clipText(p, meta, s.FontSize(11), w-2*pad), x+pad, y+h-22, metaInk)
	p.RepaintAfter(time.Second / 60)
}

// moveTaskState moves a ticket to another stage right away in the list, then
// tells the server and reconciles: the card lands where it was dropped instead
// of snapping back to its old stage until the next read comes in. A failure
// puts it back and says why. With undoable, the toast offers to take it back.
func (a *App) moveTaskState(id string, to, from tasks.State, undoable bool) {
	t := a.tasks
	if t == nil || t.busy || id == "" || to == "" {
		return
	}
	idx := -1
	for i := range t.list {
		if t.list[i].ID == id {
			idx = i
			break
		}
	}
	title := shortTaskID(id)
	if idx >= 0 {
		if from == "" {
			from = t.list[idx].State
		}
		title = taskNumberLabel(t.list[idx])
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.actionErr = S("tasks.noEnv")
		a.refresh()
		return
	}
	t.busy = true
	t.actionErr = ""
	if idx >= 0 {
		t.list[idx].State = to
	}
	a.taskMovedFlash = taskMovedFlash{ID: id, At: time.Now()}
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		_, _, err := cl.TaskAction(ctx, id, "move", string(to))
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.busy = false
			if err != nil {
				for i := range cur.list {
					if cur.list[i].ID == id {
						cur.list[i].State = from
						break
					}
				}
				cur.actionErr = err.Error()
				a.refresh()
				return
			}
			if undoable {
				a.armTaskUndo(id, title, from, to)
			}
			a.refresh()
			a.refreshTasks()
		})
	}()
}

// armTaskUndo shows the toast for a move that just went through and clears it
// after a few seconds unless it has been replaced by a newer move.
func (a *App) armTaskUndo(id, title string, from, to tasks.State) {
	a.taskUndoSeq++
	seq := a.taskUndoSeq
	a.taskUndo = &taskUndoState{ID: id, Title: title, From: from, To: to, Seq: seq}
	time.AfterFunc(8*time.Second, func() {
		a.updateQuiet(func() {
			if a.taskUndo != nil && a.taskUndo.Seq == seq {
				a.taskUndo = nil
				a.taskUndoSeq++
				a.refresh()
			}
		})
	})
}

// undoTaskMove takes back the move the toast is showing.
func (a *App) undoTaskMove() {
	u := a.taskUndo
	if u == nil {
		return
	}
	a.taskUndo = nil
	a.taskUndoSeq++
	a.moveTaskState(u.ID, u.From, u.To, false)
}

// tasksUndoToast floats the last move and its Undo button over the bottom of
// the window for a few seconds. It is placed by measurement rather than
// stretched across the window, so the empty space beside it stays clickable.
func (a *App) tasksUndoToast() {
	u := a.taskUndo
	if u == nil {
		return
	}
	msg := fmt.Sprintf(S("tasks.undo.moved"), u.Title, a.taskStateLabel(u.To))
	undoLabel := S("tasks.undo")
	textW := ui.ShapeText(msg, s.FontSize(12), 0).Width
	undoW := ui.ShapeText(undoLabel, s.FontSize(12), 0).Width + Space12 + Space16
	toastW := Space16 + textW + Space12 + undoW + Space8
	w, _ := windowSize()
	pw := w * 0.9
	left := (pw - toastW) / 2
	if left < Space16 {
		left = Space16
	}
	ui.Box().Style(
		s.Position(s.Absolute), s.Left(left), s.Bottom(Space16), s.ZIndex(30),
	).Children(func() {
		bar := ui.Row().Style(
			s.Gap(Space12), s.Align(s.Center), s.Padding(Space8, Space12, Space8, Space16),
			s.Radius(RadiusPill), s.Background(a.pal.Elevated), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
			s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, .28)}),
		)
		bar.Children(func() {
			ui.Text(msg).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.SingleLine(true), s.MaxLines(1))
			undo := a.button(undoLabel).Style(s.FontSize(12), s.MinHeight(0), s.Padding(Space4, Space12))
			undo.OnClick(func() { a.undoTaskMove() })
		})
	})
}
