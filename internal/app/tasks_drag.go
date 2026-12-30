package app

import (
	"context"
	"fmt"
	"math"
	"slices"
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
	case tasks.StateReview:
		return to == tasks.StateDone || to == tasks.StateQueued || to == tasks.StateBacklog || to == tasks.StateCanceled
	case tasks.StateBlocked:
		return to == tasks.StateQueued || to == tasks.StateBacklog || to == tasks.StateCanceled
	case tasks.StateDone:
		return to == tasks.StateReview
	case tasks.StateCanceled:
		return to == tasks.StateBacklog
	}
	return false
}

// taskDropTargetAt returns the stage whose drop rectangle holds the point.
func (a *App) taskDropTargetAt(x, y float32) tasks.State {
	if a.taskViewport.Valid() && !a.taskViewport.Bounds().Contains(ui.Point{X: x, Y: y}) {
		return ""
	}
	for st, group := range a.taskDropGroups {
		r := group.Bounds()
		if r.W > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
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
			if ev.Button != 0 || t.busy {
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
			if r := a.taskCards[tk.ID].Bounds(); r.W > 0 {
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
			a.updateTaskDrop(t)
			a.armTaskScroll(t)
		case ui.PointerRelease, ui.PointerCancel:
			if a.taskDragID != tk.ID {
				return
			}
			id, from, active := a.taskDragID, a.taskDragFrom, a.taskDragActive
			target := a.taskDropTargetAt(ev.Window.X, ev.Window.Y)
			preview := a.taskPreviewAt(t, target, ev.Window.Y)
			a.stopTaskScroll()
			a.taskDragID = ""
			a.taskDragActive = false
			a.taskDragTarget = ""
			if !active {
				return
			}
			// A drag that ends on the same card still lands as a click, so
			// remember when one finished and let the card ignore that click.
			a.taskDragEndAt = time.Now()
			a.taskGhost.Repaint()
			a.taskCards[tk.ID].Repaint()
			for _, group := range a.taskDropGroups {
				group.Repaint()
			}
			if a.taskDropPreview != nil {
				a.taskDropPreview.Set(taskDropPreview{})
			}
			a.refresh()
			if ev.Kind == ui.PointerCancel || target == "" {
				return
			}
			if preview.reorder {
				if preview.slot {
					a.moveTaskAt(id, from, from, false, &preview.before)
				}
				return
			}
			if !taskMoveAllowed(from, target) {
				a.showTaskDragHint(S("tasks.drag.blocked"))
				return
			}
			if target == tasks.StateDone {
				a.acceptTaskAction(id)
				return
			}
			a.moveTaskAt(id, target, from, taskMoveAllowed(target, from) && from != tasks.StateDone, &preview.before)
		}
	}
}

func (a *App) updateTaskDrop(t *tasksOverview) {
	target := a.taskDropTargetAt(a.taskDragX, a.taskDragY)
	a.taskGhost.Repaint()
	a.taskCards[a.taskDragID].Repaint()
	a.taskDropGroups[a.taskDragTarget].Repaint()
	a.taskDropGroups[target].Repaint()
	a.taskDragTarget = target
	if a.taskDropPreview != nil {
		a.taskDropPreview.Set(a.taskPreviewAt(t, target, a.taskDragY))
	}
}

func (a *App) stopTaskScroll() {
	if a.taskScrollCancel != nil {
		a.taskScrollCancel()
		a.taskScrollCancel = nil
	}
}

// Speed increases towards the viewport edge. Re-hit-test after each layout,
// even when the pointer is stationary and only the content moved.
func taskEdgeStep(offset, size float32) float32 {
	edge := min(float32(48), size/4)
	if edge <= 0 || offset < 0 || offset > size {
		return 0
	}
	if offset < edge {
		return -14 * (1 - offset/edge)
	}
	if size-offset < edge {
		return 14 * (1 - (size-offset)/edge)
	}
	return 0
}

func (a *App) armTaskScroll(t *tasksOverview) {
	if a.taskScrollCancel != nil || !a.taskViewport.Valid() {
		return
	}
	r := a.taskViewport.Bounds()
	if !r.Contains(ui.Point{X: a.taskDragX, Y: a.taskDragY}) {
		return
	}
	dx, dy := taskEdgeStep(a.taskDragX-r.X, r.W), taskEdgeStep(a.taskDragY-r.Y, r.H)
	vertical := t.cardsScroll
	if t.view == "board" {
		vertical = t.columnScroll[a.taskDragTarget]
		if dx != 0 && t.boardScroll != nil {
			old := t.boardScroll.X()
			next := max(0, min(old+dx, t.boardScroll.MaxX()))
			t.boardScroll.ScrollTo(next, 0)
			dx = next - old
		}
	} else {
		dx = 0
	}
	if vertical != nil && dy != 0 {
		old := vertical.Y()
		next := max(0, min(old+dy, vertical.MaxY()))
		vertical.ScrollTo(0, next)
		dy = next - old
	} else {
		dy = 0
	}
	if dx == 0 && dy == 0 {
		return
	}
	a.taskScrollCancel = ui.Current().After(time.Second/60, func() {
		a.taskScrollCancel = nil
		if !a.taskDragActive || a.tasks != t || !t.open {
			return
		}
		a.updateTaskDrop(t)
		a.armTaskScroll(t)
	})
}

// showTaskDragHint raises the refused-drop message as a toast. taskDragHint
// stays as the last message for callers and tests to read, but it is not a row
// in the board's layout: a hint must never push the board down for a moment.
func (a *App) showTaskDragHint(msg string) {
	a.taskDragHint = msg
	a.taskDragHintSeq++
	seq := a.taskDragHintSeq
	time.AfterFunc(1600*time.Millisecond, func() {
		a.updateQuiet(func() {
			if a.taskDragHintSeq == seq {
				a.taskDragHint = ""
			}
		})
	})
	a.toastErr(msg)
}

// taskDropBackground is the wash a stage shows while a dragged card hangs over
// it: the accent when the drop would be accepted, a soft danger when not.
func (a *App) taskDropBackground(st tasks.State) (s.Color, bool) {
	if !a.taskDragActive || a.taskDragTarget != st {
		return s.Color{}, false
	}
	if st == taskLane(a.tasks, a.taskDragFrom) {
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

// Only the drop slots follow this signal: rebuilding the source card loses capture.
type taskDropPreview struct {
	from, target  tasks.State
	before        string
	reorder, slot bool
}

func taskLane(t *tasksOverview, st tasks.State) tasks.State {
	if t != nil && t.view == "board" {
		switch st {
		case tasks.StateBlocked:
			return tasks.StateReview
		case tasks.StateIntegrating:
			return tasks.StateRunning
		}
	}
	return st
}

func (a *App) taskPreviewAt(t *tasksOverview, target tasks.State, y float32) taskDropPreview {
	d := taskDropPreview{from: a.taskDragFrom, target: target}
	d.reorder = target != "" && taskLane(t, d.from) == target
	if !d.reorder && !taskMoveAllowed(d.from, target) {
		return d
	}
	source := a.taskCards[a.taskDragID].Bounds()
	var closest float32
	for _, tk := range t.list {
		if tk.ID == a.taskDragID || taskLane(t, tk.State) != target {
			continue
		}
		r := a.taskCards[tk.ID].Bounds()
		if r.W <= 0 {
			continue
		}
		if d.reorder && (r.Center().Y > source.Center().Y) != (r.Center().Y > y) {
			d.slot = true
		}
		if r.Center().Y > y && (d.before == "" || r.Y < closest) {
			d.before, closest = tk.ID, r.Y
		}
	}
	d.slot = d.slot || !d.reorder
	return d
}

func (a *App) taskDropSlot(st tasks.State, before string) {
	ui.Show(func() bool {
		d := a.taskDropPreview.Get()
		return d.slot && d.target == st && d.before == before
	}, a.taskDropPlaceholderEl)
}

// paintTaskDropWash is the same wash for a stage that makes room for the
// dragged card itself: the list puts a placeholder element in its column, so
// the painter only tints the group and marks a stage the drag cannot reach.
func (a *App) paintTaskDropWash(p *ui.Painter, r ui.Rect, st tasks.State) {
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
func (a *App) taskDropPlaceholderEl() {
	h := a.taskDragH
	if h <= 0 {
		h = 44
	}
	el := ui.Box().Key("task-drop-slot").Style(s.Width(s.Fill), s.Height(h), s.NoShrink(true), s.Radius(RadiusCard))
	el.DrawOver(func(p *ui.Painter, r ui.Rect) {
		pulse := a.taskDragPulse(p)
		ink := a.pal.AccentText
		p.Fill(r, ink.Alpha(.08+.10*pulse), RadiusCard)
		p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, ink.Alpha(.45+.40*pulse), RadiusCard, 1.5)
	})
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
	if a.taskDragW > w {
		x = a.taskDragX - a.taskDragGrabX*w/a.taskDragW
	}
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
	if a.taskDragTarget != "" && a.taskDragTarget != taskLane(a.tasks, a.taskDragFrom) {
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
	if a.taskDragTarget != "" && a.taskDragTarget != taskLane(a.tasks, a.taskDragFrom) {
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
	a.moveTaskAt(id, to, from, undoable, nil)
}

func (a *App) moveTaskAt(id string, to, from tasks.State, undoable bool, before *string) {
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
		a.toastErr(t.actionErr)
		a.refresh()
		return
	}
	space, envID := t.space, t.env
	original := t.list
	position := 0
	if idx >= 0 {
		t.list = slices.Clone(original)
	}
	t.busy = true
	t.actionErr = ""
	if idx >= 0 {
		t.list[idx].State = to
		if before != nil {
			position = t.previewTaskOrder(idx, *before)
		}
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
		var err error
		if before != nil {
			_, err = cl.PlaceTask(ctx, id, from, to, *before, position)
		} else {
			_, _, err = cl.TaskAction(ctx, id, "move", string(to))
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur != t {
				return
			}
			cur.busy = false
			if cur.env != envID || cur.space != space {
				a.refresh()
				return
			}
			if err != nil {
				cur.list = original
				cur.actionErr = err.Error()
				a.toastErr(cur.actionErr)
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

// Mirror the drop locally while the request is in flight. Hidden siblings still
// occupy their places, even when the list is filtered.
func (t *tasksOverview) previewTaskOrder(index int, before string) int {
	moved := t.list[index]
	lane := taskLane(t, moved.State)
	var siblings []tasks.Task
	for i, tk := range t.list {
		if i != index && taskLane(t, tk.State) == lane {
			siblings = append(siblings, tk)
		}
	}
	sortTaskCards(siblings)
	pos := slices.IndexFunc(siblings, func(tk tasks.Task) bool { return tk.ID == before })
	if pos < 0 {
		pos = len(siblings)
	}
	siblings = slices.Insert(siblings, pos, moved)
	ranks := make(map[string]int, len(siblings))
	for i, tk := range siblings {
		ranks[tk.ID] = i
	}
	for i, tk := range t.list {
		if rank, ok := ranks[tk.ID]; ok {
			if lane == tasks.StateQueued {
				t.list[i].Position = rank
			} else {
				t.list[i].StageRank = rank + 1
			}
		}
	}
	return pos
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
