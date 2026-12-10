package app

import (
	"testing"

	"github.com/vst93/roost/internal/adapter"
)

// The native terminal is fed rendered rows, so its emulator never sees the
// program's mouse modes in the output. It is told them instead (setMouseTracking)
// and then encodes clicks as SGR reports. Those reports are the bytes that used
// to be forwarded verbatim, which put escape sequences on a shell prompt; they
// are decoded here into events the runtime encodes for the program's real mode.

func TestParsePointerReportsReadsSGRPressAndRelease(t *testing.T) {
	events, rest := parsePointerReports([]byte("\x1b[<0;10;5M\x1b[<0;10;5m"))
	if len(rest) != 0 {
		t.Fatalf("report bytes were left over: %q", rest)
	}
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2: %+v", len(events), events)
	}
	press, release := events[0], events[1]
	if press.Kind != adapter.PointerDown || press.Button != adapter.PointerLeft {
		t.Fatalf("press = %+v", press)
	}
	// SGR counts from one, a pointer event from zero.
	if press.Column != 9 || press.Row != 4 {
		t.Fatalf("press cell = %d,%d, want 9,4", press.Column, press.Row)
	}
	if release.Kind != adapter.PointerUp || release.Button != adapter.PointerLeft {
		t.Fatalf("release = %+v", release)
	}
}

func TestParsePointerReportsReadsWheelAsScroll(t *testing.T) {
	events, _ := parsePointerReports([]byte("\x1b[<64;3;4M\x1b[<65;3;4M"))
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	if events[0].Kind != adapter.PointerScrollUp {
		t.Fatalf("wheel up = %+v", events[0])
	}
	if events[1].Kind != adapter.PointerScrollDown {
		t.Fatalf("wheel down = %+v", events[1])
	}
	// A wheel notch is not a button event, so no button may leak through.
	if events[0].Kind == adapter.PointerDown || events[1].Kind == adapter.PointerDown {
		t.Fatal("a wheel notch was read as a button press")
	}
}

func TestParsePointerReportsReadsButtonsAndModifiers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		bytes string
		kind  adapter.PointerKind
		btn   adapter.PointerButton
		mods  int
	}{
		{"right press", "\x1b[<2;1;1M", adapter.PointerDown, adapter.PointerRight, 0},
		{"middle press", "\x1b[<1;1;1M", adapter.PointerDown, adapter.PointerMiddle, 0},
		{"shift click", "\x1b[<4;1;1M", adapter.PointerDown, adapter.PointerLeft, 1},
		{"ctrl click", "\x1b[<16;1;1M", adapter.PointerDown, adapter.PointerLeft, 2},
		{"alt click", "\x1b[<8;1;1M", adapter.PointerDown, adapter.PointerLeft, 4},
		{"drag", "\x1b[<32;1;1M", adapter.PointerDrag, adapter.PointerLeft, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events, _ := parsePointerReports([]byte(tc.bytes))
			if len(events) != 1 {
				t.Fatalf("events = %d, want 1", len(events))
			}
			got := events[0]
			if got.Kind != tc.kind || got.Button != tc.btn || got.Modifiers != tc.mods {
				t.Fatalf("event = %+v, want kind=%v button=%v mods=%d", got, tc.kind, tc.btn, tc.mods)
			}
		})
	}
}

// A key and a click travel the same queue. Only the report is decoded; every
// other byte is forwarded untouched, which is what keeps application key
// sequences and the Kitty keyboard protocol intact.
func TestParsePointerReportsLeavesKeysAlone(t *testing.T) {
	events, rest := parsePointerReports([]byte("\x1b[<0;2;3Ma\x1b[A\x1b[27;5;13~"))
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if want := "a\x1b[A\x1b[27;5;13~"; string(rest) != want {
		t.Fatalf("rest = %q, want %q", rest, want)
	}
}

func TestParsePointerReportsIgnoresMalformedInput(t *testing.T) {
	for _, in := range []string{"", "\x1b", "\x1b[<", "\x1b[<0;1", "\x1b[<0;1;1", "\x1b[<;1;1M"} {
		events, rest := parsePointerReports([]byte(in))
		if len(events) != 0 {
			t.Fatalf("%q decoded as %+v", in, events)
		}
		if string(rest) != in {
			t.Fatalf("%q left over as %q, want it untouched", in, rest)
		}
	}
}

// X10 is the older encoding. A program can still ask for it by mode, so both
// shapes are read; the emulator prefers SGR once it is told the mouse is taken.
func TestParsePointerReportsReadsX10(t *testing.T) {
	// Button 0 at cell 1,1 is bytes 32, 33, 33; the release is button 3.
	events, rest := parsePointerReports([]byte("\x1b[M\x20\x21\x21"))
	if len(rest) != 0 {
		t.Fatalf("left over: %q", rest)
	}
	if len(events) != 1 || events[0].Kind != adapter.PointerDown || events[0].Column != 0 || events[0].Row != 0 {
		t.Fatalf("events = %+v", events)
	}
}
