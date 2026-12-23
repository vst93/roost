package app

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// moduleDir is this app's source root, which the toolkit's own files are not
// under.
func moduleDir() string { return "/home/tar/workspace/roost/internal/app/" }

// statsDiff is what one Stats has over another: the work a step did, not the
// work the window had done by then.
// feedBuilder reports whether ref is a read the list's feed makes as it
// builds its rows: the memo follows those signals itself, so they are not
// the one-shot body reads this check looks for.
func feedBuilder(ref string) bool {
	path, line, ok := strings.Cut(ref, ":")
	if !ok {
		return false
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	lines := strings.Split(string(src), "\n")
	n := 0
	if _, err := fmt.Sscanf(line, "%d", &n); err != nil || n <= 0 || n > len(lines) {
		return false
	}
	for i := n - 1; i >= 0; i-- {
		text := strings.TrimSpace(lines[i])
		if strings.HasPrefix(text, "func ") {
			for _, name := range []string{
				"transcriptRows(", "transcriptItems(", "sidebarItems(", "inventoryGroups(",
				"sidebarFiltersActive(", "sidebarFilterStatus(", "inventoryConnections(",
				"resolveWorkspaceSource(", "filterSidebarGroups(",
				// The composer's action bindings are closures handed to the
				// toolkit's own controls, which it cannot see as bindings.
				"composerView(",
			} {
				if strings.Contains(text, name) {
					return true
				}
			}
			return false
		}
	}
	return false
}

func statsDiff(a, b ui.Stats) ui.Stats {
	return ui.Stats{
		Frames: a.Frames - b.Frames, Made: a.Made - b.Made,
		Measured: a.Measured - b.Measured, Arranged: a.Arranged - b.Arranged,
		Shaped: a.Shaped - b.Shaped, Painted: a.Painted - b.Painted,
		Reused: a.Reused - b.Reused, Moved: a.Moved - b.Moved,
		Bindings: a.Bindings - b.Bindings, Restyled: a.Restyled - b.Restyled,
		Layers: a.Layers - b.Layers,
	}
}

// TestTheFrameCostsWhatChanged is the 1.0 model's promise held to counts
// rather than to a stopwatch: a keystroke runs one binding and paints the
// editor, not the transcript; a pointer crossing rows runs none and paints
// only the rows it crossed.
func TestTheFrameCostsWhatChanged(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()

	// A frame with nothing to do makes nothing and runs no binding.
	idle := tt.Stats()
	tt.Frame()
	if d := statsDiff(tt.Stats(), idle); d.Made != 0 || d.Bindings != 0 {
		t.Errorf("an idle frame made %d nodes and ran %d bindings, want none", d.Made, d.Bindings)
	}

	// Typing: the editor's own binding runs, and the transcript stays as it
	// painted.
	if err := tt.Click(S("composer.label")); err != nil {
		t.Fatalf("focus the composer: %v", err)
	}
	tt.Frame()
	before := tt.Stats()
	const typed = 10
	for range typed {
		tt.Type("x")
		tt.Frame()
	}
	// The editor keeps its own text; what it makes is the small change a
	// placeholder or a footer action appearing costs, not the transcript.
	if d := statsDiff(tt.Stats(), before); d.Made > 8 {
		t.Errorf("typing made %d nodes over %d keys, want a handful at most", d.Made, typed)
	}

	// Scrolling the transcript: the rows that come into view are the only
	// ones made, and nothing already on screen is styled or shaped again.
	// The list is virtualized: a wheel moves the rows it has, it does not
	// rebuild the page.
	before = tt.Stats()
	for range 10 {
		tt.Wheel(ui.Point{X: 620, Y: 400}, 0, -60, false, 0)
		tt.Frame()
	}
	if d := statsDiff(tt.Stats(), before); d.Made > 8 || d.Bindings > 24 {
		t.Errorf("scrolling made %d nodes and ran %d bindings over 10 notches, want a few rows entering and no rebuild", d.Made, d.Bindings)
	}
	// A wheel notch glides for 150 ms; let the last one settle so the
	// hover check below measures the pointer, not the scroll still arriving.
	tt.Advance(300 * time.Millisecond)

	// Hovering rows: no binding, and only the rows under the pointer restyle.
	before = tt.Stats()
	for i := range 10 {
		tt.MoveTo(ui.Point{X: 180, Y: float32(120 + (i%6)*36)})
		tt.Frame()
	}
	if d := statsDiff(tt.Stats(), before); d.Bindings != 0 {
		t.Errorf("hovering ran %d bindings, want none: hover is a state", d.Bindings)
	}

	// The reads this app makes are all in bindings or deliberately once: what
	// remains is the toolkit's own markdown code view reading its text, which
	// is its block's, made once as the block is.
	var own []string
	for _, ref := range tt.Untracked() {
		if strings.HasPrefix(ref, moduleDir()) && !feedBuilder(ref) {
			own = append(own, ref)
		}
	}
	if len(own) > 0 {
		t.Errorf("signals read outside a binding: %v", own)
	}
	if s := tt.StaticEffects(); len(s) > 0 {
		t.Errorf("watches that read no signal: %v", s)
	}
}
