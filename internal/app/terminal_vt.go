package app

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/vst93/roost/internal/adapter"
)

var snapshotStyle = regexp.MustCompile(`\x1b\[[0-9:;]*m`)

// A pane read returns rendered rows. Replay the rows and their SGR colors,
// dropping unrelated control characters such as OSC, BEL and cursor reports.
func snapshotVT(screen adapter.Screen) []byte {
	var frame strings.Builder
	frame.WriteString("\x1b[0m\x1b[?25l\x1b[H\x1b[2J\x1b[3J")
	writeRows := func(text string) {
		for _, r := range text {
			switch r {
			case '\n':
				frame.WriteString("\r\n")
			case '\t':
				frame.WriteRune(r)
			default:
				if !unicode.IsControl(r) {
					frame.WriteRune(r)
				}
			}
		}
	}
	if screen.ANSI == "" {
		writeRows(screen.Text)
	} else {
		pos := 0
		for _, style := range snapshotStyle.FindAllStringIndex(screen.ANSI, -1) {
			writeRows(screen.ANSI[pos:style[0]])
			frame.WriteString(screen.ANSI[style[0]:style[1]])
			pos = style[1]
		}
		writeRows(screen.ANSI[pos:])
	}
	frame.WriteString("\x1b[0m")
	return []byte(frame.String())
}
