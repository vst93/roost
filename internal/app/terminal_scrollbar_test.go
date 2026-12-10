package app

import (
	"context"

	"github.com/vst93/roost/internal/client"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// A pane read that is longer than the screen must not push rows into the
// scrollback.
//
// What arrives from the runtime is a stream of painted rows, not the program's
// output. A full-screen program paints its whole screen, and the read can be
// longer than the pane it is shown in — a narrower window wraps a row into two,
// a resize leaves an extra line. Replayed with newlines, the rows past the bottom
// scroll the screen, and every scrolled row lands in the emulator's scrollback.
// A scrollback is exactly what makes the emulator draw a bar down the right edge,
// and that bar is the one a person sees over a TUI: it points at rows the wheel
// cannot reach, because the pane's real history lives in the runtime.
//
// Each row is placed by an absolute cursor move instead, so nothing scrolls.
func TestAReplayedPaneReadDoesNotGrowAScrollback(t *testing.T) {
	// The emulator is given a real scrollback limit: the point is that nothing
	// scrolls into it, not that it is switched off.
	vt, err := terminal.New(terminal.Options{Scrollback: 10 << 20})
	if err != nil {
		t.Fatal(err)
	}
	vt.Resize(80, 36)
	_, screenRows := vt.Size()

	rows := make([]string, 0, screenRows*2)
	for i := 0; i < screenRows*2; i++ {
		rows = append(rows, "row "+strings.Repeat("x", 4)+" of a full-screen program")
	}
	vt.Feed(snapshotVT(adapter.Screen{}, adapter.Screen{Text: strings.Join(rows, "\r\n")}, 80))

	// The snapshot holds the screen and nothing above it. A taller snapshot is
	// scrollback, and scrollback is what draws the bar.
	if got := strings.Count(string(vt.Snapshot()), "\r\n") + 1; got > screenRows {
		t.Errorf("the emulator holds %d rows for a %d-row screen: %d rows of scrollback",
			got, screenRows, got-screenRows)
	}
}

// The same read replayed twice is still one screen: a replay replaces what is
// shown rather than appending to it.
func TestReplayingAPaneReadTwiceKeepsOneScreen(t *testing.T) {
	vt, err := terminal.New(terminal.Options{Scrollback: 10 << 20})
	if err != nil {
		t.Fatal(err)
	}
	vt.Resize(80, 36)
	_, screenRows := vt.Size()
	rows := make([]string, 0, screenRows+10)
	for i := 0; i < screenRows+10; i++ {
		rows = append(rows, "row of a full-screen program")
	}
	screen := adapter.Screen{Text: strings.Join(rows, "\r\n")}
	var prev adapter.Screen
	for i := 0; i < 5; i++ {
		vt.Feed(snapshotVT(prev, screen, 80))
		prev = screen
	}
	if got := strings.Count(string(vt.Snapshot()), "\r\n") + 1; got > screenRows {
		t.Errorf("five replays left %d rows for a %d-row screen", got, screenRows)
	}
}

// A pane whose program paints a full screen shows no scroll bar, which is what
// the person sees: the bar above is the reason for it.
func TestAFullScreenPaneShowsNoScrollBar(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return fullScreenFixture{}, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	if a.term.native == nil {
		t.Fatal("the pane did not open a native terminal")
	}
	_, screenRows := a.term.native.view.Size()
	if got := strings.Count(string(a.term.native.view.Snapshot()), "\r\n") + 1; got > screenRows {
		t.Errorf("the open pane holds %d rows for a %d-row screen", got, screenRows)
	}
}

// fullScreenFixture is a pane whose program paints more rows than the pane
// shows, as a TUI does when the read is taken at another width.
type fullScreenFixture struct{}

func (fullScreenFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapKeys | core.CapTerminal
}

func (fullScreenFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{{
		ID: "w1:p1", Title: "htop", Status: core.StatusIdle, Runtime: "tui",
		Workspace: "w1", WorkspaceLabel: "Roost", Tab: "w1:t1", TabLabel: "Shell",
		TerminalOnly: true,
	}}, nil
}

func (fullScreenFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}

func (fullScreenFixture) ReadScreen(context.Context, string) (adapter.Screen, error) {
	rows := make([]string, 0, 90)
	rows = append(rows, "htop  1  2  3  load average: 0.10")
	for i := 0; i < 88; i++ {
		rows = append(rows, "  CPU  0.0%  mem  1.2G/16G")
	}
	rows = append(rows, "status line")
	return adapter.Screen{Target: "w1:p1", Workspace: "w1", Tab: "w1:t1",
		Text: strings.Join(rows, "\r\n")}, nil
}

func (fullScreenFixture) SendTerminalKeys(context.Context, core.Session, string, ...string) error {
	return nil
}

func (fullScreenFixture) Close() error { return nil }
