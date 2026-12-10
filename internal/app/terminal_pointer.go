package app

import (
	"strconv"

	"github.com/vst93/roost/internal/adapter"
)

// The native terminal is a client of a pane whose terminal lives elsewhere: it
// is fed rendered rows, never the program's own output, so its emulator never
// learns that the program asked for the mouse. Left alone it treats a click as
// a selection and a wheel notch as a scroll of a scrollback it does not have —
// which is why clicks, wheel and touch did nothing on a full-screen program.
//
// The fix is the same one Herdr's own client makes, and it needs both halves:
//
//   - the local emulator is told the program takes the mouse, so it encodes a
//     click as a report instead of selecting (terminalScreen.setMouseTracking);
//   - those reports are translated back into structured pointer events, which
//     the runtime encodes for the program's real mouse mode and drops when the
//     program asked for none (parsePointerReports and SendTerminalPointer).
//
// Only the second half would leave the click a selection; only the first would
// put SGR bytes on a shell prompt.

// sgrModShift, sgrModAlt and sgrModCtrl are the modifier bits of an SGR (1006)
// mouse report's button byte.
const (
	sgrModShift = 4
	sgrModAlt   = 8
	sgrModCtrl  = 16
)

// sgrWheel is the button byte's wheel flag, and sgrMotion its drag flag.
const (
	sgrWheel  = 64
	sgrMotion = 32
)

// pointerModifiers maps an SGR button byte's modifier bits onto the runtime's
// own, which are crossterm's: shift 1, control 2, alt 4.
func pointerModifiers(b int) int {
	mods := 0
	if b&sgrModShift != 0 {
		mods |= 1
	}
	if b&sgrModCtrl != 0 {
		mods |= 2
	}
	if b&sgrModAlt != 0 {
		mods |= 4
	}
	return mods
}

// parsePointerReports splits the emulator's input into pointer events and the
// bytes that are not one.
//
// The emulator encodes a click as an SGR report once it is told the program
// takes the mouse, and a key as its own bytes. The two travel the same queue,
// so they are separated here: a report becomes a structured event for the
// runtime, everything else is forwarded byte for byte, which is what keeps
// application key sequences and the Kitty keyboard protocol intact.
func parsePointerReports(data []byte) (events []adapter.PointerEvent, rest []byte) {
	rest = make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		ev, n, ok := parseOnePointerReport(data[i:])
		if !ok {
			rest = append(rest, data[i])
			i++
			continue
		}
		events = append(events, ev)
		i += n
	}
	return events, rest
}

// parseOnePointerReport reads one SGR or X10 report at the start of data.
func parseOnePointerReport(data []byte) (adapter.PointerEvent, int, bool) {
	if len(data) < 3 || data[0] != 0x1b || data[1] != '[' {
		return adapter.PointerEvent{}, 0, false
	}
	if data[2] == '<' {
		return parseSGRReport(data)
	}
	if data[2] == 'M' {
		return parseX10Report(data)
	}
	return adapter.PointerEvent{}, 0, false
}

// parseSGRReport reads "\x1b[<b;x;yM" or "\x1b[<b;x;ym".
func parseSGRReport(data []byte) (adapter.PointerEvent, int, bool) {
	i := 3
	var fields [3]int
	for f := range fields {
		start := i
		for i < len(data) && data[i] >= '0' && data[i] <= '9' {
			i++
		}
		if i == start {
			return adapter.PointerEvent{}, 0, false
		}
		value, err := strconv.Atoi(string(data[start:i]))
		if err != nil {
			return adapter.PointerEvent{}, 0, false
		}
		fields[f] = value
		if f < 2 {
			if i >= len(data) || data[i] != ';' {
				return adapter.PointerEvent{}, 0, false
			}
			i++
		}
	}
	if i >= len(data) || (data[i] != 'M' && data[i] != 'm') {
		return adapter.PointerEvent{}, 0, false
	}
	release := data[i] == 'm'
	i++
	// An SGR report counts cells from one; a pointer event counts from zero.
	ev := pointerEventFor(fields[0], fields[1]-1, fields[2]-1, release)
	return ev, i, true
}

// parseX10Report reads "\x1b[M" and its three bytes, which are the button and
// the coordinates with 32 added. The emulator prefers SGR once it is told the
// program takes the mouse, but a program can still ask for X10 by mode, so both
// are read.
func parseX10Report(data []byte) (adapter.PointerEvent, int, bool) {
	if len(data) < 6 {
		return adapter.PointerEvent{}, 0, false
	}
	b := int(data[3]) - 32
	x := int(data[4]) - 32
	y := int(data[5]) - 32
	// X10 reports the release as button 3 with the coordinates kept.
	release := b&3 == 3 && b&sgrWheel == 0
	return pointerEventFor(b, x-1, y-1, release), 6, true
}

// pointerEventFor turns a report's button byte and cell into an event.
func pointerEventFor(b, column, row int, release bool) adapter.PointerEvent {
	ev := adapter.PointerEvent{Column: column, Row: row, Modifiers: pointerModifiers(b), Lines: 1}
	if column < 0 {
		ev.Column = 0
	}
	if row < 0 {
		ev.Row = 0
	}
	if b&sgrWheel != 0 {
		// A wheel notch is not a button: its low two bits pick the direction.
		switch b & 3 {
		case 0:
			ev.Kind = adapter.PointerScrollUp
		case 1:
			ev.Kind = adapter.PointerScrollDown
		case 2:
			ev.Kind = adapter.PointerScrollLeft
		default:
			ev.Kind = adapter.PointerScrollRight
		}
		return ev
	}
	button := adapter.PointerLeft
	switch b & 3 {
	case 1:
		button = adapter.PointerMiddle
	case 2:
		button = adapter.PointerRight
	}
	ev.Button = button
	switch {
	case release:
		ev.Kind = adapter.PointerUp
	case b&sgrMotion != 0:
		// Motion with the button still down is a drag; without one it is the
		// pointer moving over the grid, which mode 1003 asks for.
		ev.Kind = adapter.PointerDrag
	default:
		ev.Kind = adapter.PointerDown
	}
	return ev
}
