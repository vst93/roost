package app

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/vst93/roost/internal/adapter"
)

var snapshotEscape = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\a]*(?:\a|\x1b\\))`)

// A pane read contains rendered rows. Local reflow and cursor positioning use
// the grid's dimensions. Preserve the terminal controls that carry emulator
// state (including alternate screen and mouse tracking), as well as SGR styles.
//
// Every row is placed with an absolute cursor move, never by writing a newline.
// A newline at the bottom of the screen scrolls the screen, and a scroll pushes
// the row that left into the scrollback — which is a scrollback the pane does not
// have. Herdr's blitter paints with CUP for the same reason, and the cost of
// getting this wrong is visible: a full-screen program grew a scroll bar down the
// right edge, pointing at rows the wheel cannot reach.
func snapshotVT(previous, current adapter.Screen, columns int) []byte {
	old, text := snapshotRows(previous), snapshotRows(current)
	var frame strings.Builder
	frame.WriteString("\x1b[0m")
	// Most typing changes only the last row. Keep the visible history in place.
	if end := strings.LastIndexByte(old, '\n'); columns > 0 && end >= 0 && strings.HasPrefix(text, old[:end+1]) && !strings.ContainsRune(text[end+1:], '\n') {
		oldRow := old[end+1:]
		newRow := text[end+1:]
		// In a wrapped row, clearing the current physical line would leave
		// fragments above it. Replay the snapshot when the row may wrap.
		if shortVTRow(oldRow, columns) && shortVTRow(newRow, columns) {
			frame.WriteString("\r\x1b[2K")
			text = newRow
			writeSnapshotRows(&frame, text)
			frame.WriteString("\x1b[0m")
			return []byte(frame.String())
		}
	}
	frame.WriteString("\x1b[H\x1b[2J\x1b[3J")
	writeSnapshotRows(&frame, text)
	frame.WriteString("\x1b[0m")
	return []byte(frame.String())
}

// writeSnapshotRows writes the rows of a snapshot, each one placed by CUP so that
// nothing scrolls. Controls the runtime put in the rows are passed through: they
// carry the program's styles and its modes, which this emulator must see.
func writeSnapshotRows(frame *strings.Builder, text string) {
	row := 0
	atLineStart := true
	writeText := func(part string) {
		for _, r := range part {
			switch r {
			case '\n':
				// A row's own line feed is the boundary between rows, which the
				// next CUP places. Written as a newline it would scroll the
				// screen once the rows reached the bottom.
				row++
				atLineStart = true
			case '\t':
				frame.WriteRune(r)
				atLineStart = false
			default:
				if unicode.IsControl(r) {
					continue
				}
				if atLineStart {
					// 1-based, as CUP is. Rows past the screen are dropped by
					// the emulator itself, which is what a pane read longer than
					// the pane should do.
					fmt.Fprintf(frame, "\x1b[%d;1H", row+1)
					atLineStart = false
				}
				frame.WriteRune(r)
			}
		}
	}
	pos := 0
	for _, control := range snapshotEscape.FindAllStringIndex(text, -1) {
		writeText(text[pos:control[0]])
		frame.WriteString(text[control[0]:control[1]])
		pos = control[1]
	}
	writeText(text[pos:])
}

func shortVTRow(row string, columns int) bool {
	plain := snapshotEscape.ReplaceAllString(row, "")
	// Byte count conservatively bounds cell count for Unicode. Tabs can span more cells.
	return len(plain) < columns && !strings.ContainsRune(plain, '\t')
}

func snapshotRows(screen adapter.Screen) string {
	text := screen.ANSI
	if text == "" {
		text = screen.Text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	// Herdr can pad rows to the remote terminal width. Discard unstyled
	// padding so those cells do not create phantom lines when the window shrinks.
	rows := strings.Split(text, "\n")
	for i, row := range rows {
		end := strings.TrimRight(row, " ")
		if len(row)-len(end) > 1 {
			rows[i] = end
		}
	}
	for len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	return strings.Join(rows, "\n")
}
