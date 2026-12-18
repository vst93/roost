//go:build !android && !ios && !js

package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// A terminal multiplexer running inside a pane (a nested herdr) is a copy path
// roost cannot see.
//
// The multiplexer selects text in its own emulator and writes it with OSC 52.
// The runtime that owns the pane forwards those writes to its foreground client
// only, and a client attached through the terminal control stream is never that
// client — so the write stops at the outer runtime and the clipboard keeps
// whatever it had. Nothing about the pane changes: the selection is drawn, the
// person drags, and nothing is copied.
//
// What can be read back is the text itself. The multiplexer paints the selected
// text into its own rows, those rows are the pane's rows, and the runtime will
// read any range of them on request. So a drag is followed here, and when it
// ends over a multiplexer the same range is read back and copied. Only the
// drag is followed: a click is not a selection, and every other copy path (a
// program's own OSC 52, the Copy keys, the header button) already arrives.

// cell is one character cell of the terminal grid: row from the top of the
// viewport, column from the left, both from zero.
type cell struct {
	row, col int
}

// selectionDrag follows one left-button drag over the grid. A press anchors it,
// motion moves its other end, and the release ends it with the range it covers.
type selectionDrag struct {
	active  bool
	dragged bool
	anchor  cell
	cursor  cell
}

// track feeds one pointer event and reports the range when a drag has just
// ended. A press and release on one cell selects nothing, so it reports
// nothing: a click is how a program is used, not how text is copied.
func (d *selectionDrag) track(ev adapter.PointerEvent) (anchor, cursor cell, done bool) {
	at := cell{row: max(ev.Row, 0), col: max(ev.Column, 0)}
	switch ev.Kind {
	case adapter.PointerDown:
		if ev.Button != adapter.PointerLeft {
			d.active = false
			return cell{}, cell{}, false
		}
		d.active, d.dragged = true, false
		d.anchor, d.cursor = at, at
	case adapter.PointerDrag:
		if !d.active {
			return cell{}, cell{}, false
		}
		d.cursor, d.dragged = at, true
	case adapter.PointerUp:
		if !d.active || ev.Button != adapter.PointerLeft {
			d.active = false
			return cell{}, cell{}, false
		}
		d.active = false
		if !d.dragged {
			return cell{}, cell{}, false
		}
		d.cursor = at
		return d.anchor, d.cursor, true
	}
	return cell{}, cell{}, false
}

// mirrorNestedSelection copies a selection a nested multiplexer made for itself.
//
// It runs off the frame because both halves are round trips to the runtime: one
// asking what the pane runs, one reading the range. The result goes through the
// same copy path as every other one, so the clipboard is written the same way
// and the toast says it once.
func (a *App) mirrorNestedSelection(t *termPane, cl *client.Client, anchor, cursor cell) {
	screen := t.native
	if screen == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
		defer cancel()
		if !isMultiplexer(screen.foregroundProgram(ctx, cl, t.pane)) {
			return
		}
		text, err := cl.ReadTerminalSelection(ctx, t.pane, anchor.row, anchor.col, cursor.row, cursor.col)
		if err != nil || strings.TrimSpace(text) == "" || ctx.Err() != nil {
			return
		}
		a.update(func() {
			// The deadline is checked above: by the time this runs the request
			// is over and its context is done, which is not a reason to drop a
			// copy that already came back.
			if !a.termLive(t) || a.client != cl || t.native != screen {
				return
			}
			if err := a.copyTerminalText(text); err != nil {
				t.copyErr = err
				return
			}
			t.copyErr = nil
		})
	}()
}

// foregroundCheckTTL is how long a pane's foreground program is remembered. A
// drag asks about it, and asking the runtime on every drag would put a round
// trip in front of every copy; the program behind a pane changes rarely, and
// what a stale answer costs is one drag read back a moment late.
const foregroundCheckTTL = 30 * time.Second

// foregroundProgram reports what the pane runs, remembering the last answer for
// a short while. A pane that is a multiplexer is remembered no longer than any
// other: a nested multiplexer that exits must stop being read back.
func (s *terminalScreen) foregroundProgram(ctx context.Context, cl *client.Client, pane core.Session) string {
	s.fgMu.Lock()
	if !s.fgAt.IsZero() && time.Since(s.fgAt) < foregroundCheckTTL {
		program := s.fgProgram
		s.fgMu.Unlock()
		return program
	}
	s.fgMu.Unlock()
	program := cl.ForegroundProgram(ctx, pane)
	s.fgMu.Lock()
	s.fgProgram, s.fgAt = program, time.Now()
	s.fgMu.Unlock()
	return program
}

// isMultiplexer reports whether a pane's foreground program is a terminal
// multiplexer: an emulator that owns the selection and hands the text on with
// OSC 52, where the runtime it runs inside will swallow it.
func isMultiplexer(program string) bool {
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(strings.TrimSpace(program))), ".exe")
	switch name {
	case "herdr", "tmux", "screen", "zellij":
		return true
	}
	return false
}
