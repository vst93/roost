package app

import (
	"strings"
	"testing"

	"github.com/vst93/roost/internal/adapter"
)

func TestSnapshotVTPreservesTerminalModesAndStyles(t *testing.T) {
	current := adapter.Screen{ANSI: "\x1b[?1049h\x1b[?1006h\x1b[?1016h\x1b[38;5;6mvim\x1b[0m"}
	got := string(snapshotVT(adapter.Screen{}, current, 0))
	for _, want := range []string{"\x1b[?1049h", "\x1b[?1006h", "\x1b[?1016h", "\x1b[38;5;6m"} {
		if !strings.Contains(got, want) {
			t.Fatalf("snapshot lost %q: %q", want, got)
		}
	}
}

func TestSnapshotVTDoesNotTreatControlSequencesAsVisibleRows(t *testing.T) {
	current := adapter.Screen{ANSI: "\x1b[?1049h\x1b[?1000h\x1b[2J\x1b[Htop\nsecond"}
	got := string(snapshotVT(adapter.Screen{}, current, 80))
	visible := snapshotEscape.ReplaceAllString(got, "")
	if strings.Contains(visible, "1049h") || strings.Contains(visible, "1000h") {
		t.Fatalf("snapshot emitted control sequence bytes as text: %q", visible)
	}
	if !strings.Contains(got, "\x1b[?1049h") || !strings.Contains(got, "\x1b[?1000h") {
		t.Fatalf("snapshot did not preserve mouse/alternate-screen controls: %q", got)
	}
}
