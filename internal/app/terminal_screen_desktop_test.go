//go:build !android && !ios && !js

package app

import (
	"context"
	"errors"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPaneKeyboardQueuesRawInputUntilControlIsReady(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var sentMu sync.Mutex
	var sent []string // Input is queued for the writer goroutine, so the frame never waits on a
	// remote write. Order is the queue's order.
	// A regular shell echo updates in place and keeps the previous rows.
	// Refresh replaces the snapshot rather than appending a second copy.
	// The switch is the header's, near the top of the window; a herdr row carries
	// a little terminal mark with the same name further down. Find takes the first
	// match, so the check is that the thing it found is still in the same place.
	// The switch keeps its place: switching panes must not relayout the window
	// around it. A point of drift is the row it sits beside being a different
	// height, which is a layout that settled, not one that moved.
	// Typing must not wait for the link. The frame hands bytes to the queue and
	// returns; a slow write is the writer goroutine's problem, not the window's.
	// A queue that cannot keep up must drop input, not freeze the frame.

	failed := make(chan error, 1)
	conn := &paneKeyboard{ctx: ctx, stop: cancel, failed: func(err error) {
		failed <- err
	}}
	conn.rawCapable.Store(true)
	conn.sendBytes = func(_ context.Context, data []byte) error {
		sentMu.Lock()
		sent = append(sent, string(data))
		sentMu.Unlock()
		return nil
	}
	conn.Write([]byte("mouse-down"))
	conn.flushRaw()
	conn.Write([]byte("mouse-up"))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sentMu.Lock()
		got := strings.Join(sent, ",")
		sentMu.Unlock()
		if got == "mouse-down,mouse-up" {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	sentMu.Lock()
	got := strings.Join(sent, ",")
	sentMu.Unlock()
	t.Fatalf("raw input order = %q, want %q", got, "mouse-down,mouse-up")
	select {
	case err := <-failed:
		t.Fatalf("unexpected raw input failure: %v", err)
	default:
	}
}
func TestPaneKeyboardReportsNativeTerminalSize(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var got []int
	released := false
	conn := &paneKeyboard{ctx: ctx, stop: cancel, resize: func(_ context.Context, cols, rows, cellWidth, cellHeight int) error {
		got = []int{cols, rows, cellWidth, cellHeight}
		return nil
	}, release: func() {
		released = true
	}}
	if err := conn.ResizePixels(132, 42, 9, 18); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0] != 132 || got[1] != 42 || got[2] != 9 || got[3] != 18 {
		t.Fatalf("reported size = %v", got)
	}
	if err := conn.ResizePixels(132, 25, 9, 18); err != nil {
		t.Fatal(err)
	}
	got = nil
	conn.retryResize()
	if len(got) != 4 || got[0] != 132 || got[1] != 25 || got[2] != 9 || got[3] != 18 {
		t.Fatalf("reconnected terminal size = %v", got)
	}
	_ = conn.Close()
	if !released {
		t.Fatal("closing the terminal did not release the resize stream")
	}
}
func TestNativeTerminalRendersAndRoutesFocusedInput(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := attachKeyboardFixture(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if a.term.native == nil || !strings.Contains(a.term.native.view.Text(), "On branch main") {
		t.Fatal("snapshot did not render in the native terminal")
	}
	if snap := string(a.term.native.view.Snapshot()); !strings.Contains(snap, "\x1b[38;5;6m") {
		t.Fatalf("native snapshot did not retain the ANSI foreground: %q", snap)
	}
	if _, ok := tt.AccessNamed(S("terminal.input")); ok {
		t.Fatal("duplicate line input is visible on the native keyboard path")
	}
	if err := tt.Click(S("terminal.focus")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, pal := range []Palette{Dark(), Light()} {
		a.pal = pal
		a.theme = pal.Theme(!pal.isLight())
		tt.Frame()
		if snap := string(a.term.native.view.Snapshot()); strings.Contains(snap, "\x1b[?25l") || !a.term.native.cursor || len(f.sent) != 0 {
			t.Fatal("focused terminal should show a cursor before any input in either theme")
		}
	}
	grid, foundGrid := tt.AccessNamed(S("terminal.grid"))
	list, foundList := tt.AccessByRole(ui.RoleList, S("tab.sessions"))
	refresh, foundRefresh := tt.AccessNamed(S("terminal.copy"))
	if !foundGrid || !foundList || !foundRefresh || refresh.Bounds.Y+refresh.Bounds.H >= grid.Bounds.Y || abs32(grid.Bounds.Y+grid.Bounds.H-list.Bounds.Y-list.Bounds.H) > 1 {
		t.Fatalf("want header actions above terminal and aligned pane bottoms: grid=%+v list=%+v refresh=%+v", grid.Bounds, list.Bounds, refresh.Bounds)
	}
	if cols, rows := a.term.native.view.Size(); cols <= 0 || rows <= 0 {
		t.Fatalf("expected non-zero native terminal size: %dx%d", cols, rows)
	}
	a.setSettings(func(st *store.Settings) {
		st.TerminalCursor = "underline"
		st.TerminalFontSize = 15
	})
	tt.Frame()
	if a.term.native.cursorStyle != "underline" || a.term.native.fontSize != 15 {
		t.Fatalf("settings did not update terminal cursor/font: cursor=%q font=%g", a.term.native.cursorStyle, a.term.native.fontSize)
	}
	previous := a.term.native
	a.setSettings(func(st *store.Settings) {
		st.TerminalCopyOnSelect = false
		st.TerminalPaddingX, st.TerminalPaddingY = 12, 8
	})
	tt.Frame()
	if a.term.native == previous || a.term.native.copyOnSelect || !a.term.native.paddingMatches(12, 8) {
		t.Fatal("copy-on-select or terminal padding setting was not applied")
	}
	a.setSettings(func(st *store.Settings) {
		st.TerminalCopyOnSelect = true
	})
	tt.Frame()
	if !a.term.native.copyOnSelect {
		t.Fatal("copy-on-select did not update after terminal creation")
	}
	oldCols, _ := a.term.native.view.Size()
	tt.Resize(960, 820)
	tt.Frame()
	tt.Frame()
	if cols, _ := a.term.native.view.Size(); cols >= oldCols || cols != a.term.native.cols {
		t.Fatalf("grid did not reflow on resize: %d columns, was %d", cols, oldCols)
	}
	oldRows := a.term.native.rows
	tt.Resize(960, 560)
	tt.Frame()
	tt.Frame()
	if _, rows := a.term.native.view.Size(); rows >= oldRows || rows != a.term.native.rows {
		t.Fatalf("grid did not follow the shorter terminal pane: %d rows, was %d", rows, oldRows)
	}
	if err := tt.Click(S("terminal.focus")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.SetClipboard("first\nsecond")
	tt.Command("paste")
	tt.Frame()
	if a.term.pasteErr == nil || len(f.sent) != 0 {
		t.Fatal("multiline paste should show a recovery hint without sending")
	}
	tt.Type("好")
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	for _, want := range []string{"w1:p1:好:", "w1:p1::up", "w1:p1::Enter", "w1:p1::esc"} {
		select {
		case got := <-f.sent:
			if got != want {
				t.Fatalf("routed %q, want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing %q (focused=%v)", want, a.term != nil && a.term.nativeFocused)
		}
	}
	if a.term == nil || !a.termOpen.Get() {
		t.Fatal("Escape dismissed the terminal while its keyboard had focus")
	}
	a.term.screen.Text += "echo test"
	a.term.screen.ANSI = "\x1b[36m" + a.term.screen.Text + "\x1b[0m"
	a.refresh()
	tt.Frame()
	if text := a.term.native.view.Text(); strings.Count(text, "On branch main") != 1 || strings.Count(text, "$ echo test") != 1 {
		t.Fatalf("last-row update did not preserve the previous rows: %q", text)
	}
	a.term.screen.Text, a.term.screen.ANSI = "$ done", "\x1b[32m$ done\x1b[0m"
	a.refresh()
	tt.Frame()
	if text := a.term.native.view.Text(); !strings.Contains(text, "$ done") || strings.Contains(text, "On branch main") {
		t.Fatalf("snapshot update accumulated old rows: %q", text)
	}
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p2"})
	waitLoad(t, a)
	tt.Frame()
	before, ok := tt.Find(S("tab.terminal"))
	if !ok {
		t.Fatal("agent Chat has no Terminal switch")
	}
	if err := tt.Click(S("tab.terminal")); err != nil {
		t.Fatal(err)
	}
	waitTerminal(t, a)
	tt.Frame()
	after, ok := tt.Find(S("tab.terminal"))
	if !ok || absF(after.X-before.X) > 1 || absF(after.Y-before.Y) > 1 {
		t.Fatalf("pane switch moved: %+v to %+v", before, after)
	}
}

func TestPaneKeyboardWriteDoesNotWaitOnASlowLink(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	conn := &paneKeyboard{ctx: ctx, stop: cancel, failed: func(error) {
	}, sendBytes: func(context.Context, []byte) error {
		<-release
		return nil
	}}
	conn.rawCapable.Store(true)
	conn.rawReady.Store(true)
	done := make(chan struct{})
	go func() {
		for i := 0; i < 8; i++ {
			conn.Write([]byte("k"))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("writing terminal input blocked on the link")
	}
	close(release)
	_ = conn.Close()
}

func TestPaneKeyboardDropsInputWhenTheQueueIsFull(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	conn := &paneKeyboard{ctx: ctx, stop: cancel, failed: func(error) {
	}, sendBytes: func(context.Context, []byte) error {
		<-release
		return nil
	}}
	conn.rawCapable.Store(true)
	conn.rawReady.Store(true)
	done := make(chan struct{})
	go func() {
		for i := 0; i < outQueueDepth*4; i++ {
			conn.Write([]byte("k"))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a full input queue blocked the frame")
	}
	close(release)
	_ = conn.Close()
}
func TestPaneKeyboardPreservesMouseInputForLiveAndSnapshotPaths(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ready bool
	}{{name: "live", ready: true}, {name: "snapshot fallback", ready: false}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			got := make(chan string, 1)
			conn := &paneKeyboard{ctx: ctx, stop: cancel, sendBytes: func(_ context.Context, data []byte) error {
				got <- string(data)
				return nil
			}}
			conn.rawCapable.Store(true)
			conn.rawReady.Store(tc.ready)
			mouse := []byte("\x1b[<64;12;7M")
			if n, err := conn.Write(mouse); err != nil || n != len(mouse) {
				t.Fatalf("Write returned n=%d err=%v", n, err)
			}
			select {
			case value := <-got:
				if value != string(mouse) {
					t.Fatalf("raw mouse bytes = %q, want %q", value, mouse)
				}
			case <-time.After(time.Second):
				t.Fatal("mouse bytes were silently dropped")
			}
		})
	}
}

// Opening a terminal, returning to the same row after focus wandered, and
// switching to another session and back all leave the grid ready for typing.
// The focus request must reach an already-mounted grid even when the pane
// state did not change and its own draw is not rerun.
func TestTerminalFocusSurvivesOpeningRefocusAndWarmSwitch(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	f := attachKeyboardFixture(t, a)
	t.Cleanup(a.stopDiscovery)
	a.setInventory(inventoryHerdr)
	p1 := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	p2 := core.SessionKey{Source: "herdr", ID: "w1:p2"}

	// Opening a cold terminal directly (as the session shortcut does) takes
	// the keyboard instead of leaving it on whatever was focused before.
	a.open(p1)
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if a.term == nil || a.term.native == nil || !a.term.native.grid.Focused() {
		t.Fatalf("fresh terminal did not take the keyboard: focusGrid=%v focused=%v", a.term.focusGrid, a.term.native != nil && a.term.native.grid.Focused())
	}
	tt.Type("a")
	expectSent := func(want string) {
		t.Helper()
		select {
		case got := <-f.sent:
			if got != want {
				t.Fatalf("sent %q, want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing input %q (focused=%v)", want, a.term != nil && a.term.nativeFocused)
		}
	}
	expectSent("w1:p1:a:")

	// Clicking elsewhere and then the same row again restores the grid focus,
	// even though the terminal pane and its state are unchanged.
	if err := tt.Click(S("header.search")); err != nil {
		t.Fatalf("click search: %v", err)
	}
	tt.Frame()
	if a.term.native.grid.Focused() {
		t.Fatal("precondition: search kept the terminal grid focused")
	}
	label := ""
	for _, it := range a.sidebarItems() {
		if it.row.Session.ID == "w1:p1" {
			label = sidebarRowLabel(it.row, a.sourceName(it.row.Session.Source))
		}
	}
	if label == "" {
		t.Fatal("no sidebar row for w1:p1")
	}
	if err := tt.Click(label); err != nil {
		t.Fatalf("click shell row: %v", err)
	}
	tt.Frame()
	if !a.term.native.grid.Focused() {
		t.Fatalf("re-clicking the open terminal row left focus behind: focusGrid=%v", a.term.focusGrid)
	}
	tt.Type("b")
	expectSent("w1:p1:b:")

	// A paused keyboard and key error left by an earlier transient failure do
	// not follow a warm pane into its next visit.
	a.term.native.conn.paused.Store(true)
	a.term.keyErr = errors.New("transient")
	a.open(p2)
	waitLoad(t, a)
	tt.Frame()
	a.open(p1)
	waitTerminal(t, a)
	tt.Frame()
	if !a.term.native.grid.Focused() {
		t.Fatalf("warm terminal did not take the keyboard back: focusGrid=%v", a.term.focusGrid)
	}
	tt.Type("c")
	expectSent("w1:p1:c:")
}

// A failed write must not kill the input writer goroutine: once the pane is
// resumed, the next key still goes out instead of queueing forever.
func TestPaneKeyboardRecoversAfterATransientWriteFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failed := make(chan error, 1)
	got := make(chan string, 2)
	attempts := 0
	conn := &paneKeyboard{ctx: ctx, stop: cancel, failed: func(err error) {
		failed <- err
	}}
	conn.rawCapable.Store(true)
	conn.sendBytes = func(_ context.Context, data []byte) error {
		attempts++
		if attempts == 1 {
			return errors.New("stream closed")
		}
		got <- string(data)
		return nil
	}
	conn.Write([]byte("a"))
	select {
	case <-failed:
	case <-time.After(time.Second):
		t.Fatal("the failed write was not reported")
	}
	if !conn.paused.Load() {
		t.Fatal("a failed write did not pause input")
	}
	conn.paused.Store(false)
	conn.Write([]byte("b"))
	select {
	case v := <-got:
		if v != "b" {
			t.Fatalf("recovered input = %q, want b", v)
		}
	case <-time.After(time.Second):
		t.Fatal("input stayed dead after the write failure was cleared")
	}
}

type flakyResizeFixture struct {
	*splitRightFixture
	mu       sync.Mutex
	failures map[string]int
	attempts map[string]int
}

func (f *flakyResizeFixture) ResizeTerminal(ctx context.Context, s core.Session, cols, rows, cellWidth, cellHeight int) error {
	f.mu.Lock()
	if f.attempts == nil {
		f.attempts = map[string]int{}
	}
	f.attempts[s.ID]++
	fail := f.failures[s.ID] > 0
	if fail {
		f.failures[s.ID]--
	}
	f.mu.Unlock()
	if fail {
		return errors.New("transient remote resize failure")
	}
	return f.splitRightFixture.ResizeTerminal(ctx, s, cols, rows, cellWidth, cellHeight)
}

func (f *flakyResizeFixture) attemptCount(pane string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts[pane]
}

// A transient failure opening a split pane's control stream must retry and
// restore input on its own: the grid stays mounted while it fails, so a retry
// armed only inside the grid's draw would never run and every key would be
// held forever.
func TestSplitPaneRecoversInputAfterFailedTerminalControl(t *testing.T) {
	if err := loadTerminalRenderer(); err != nil {
		t.Skipf("native terminal library unavailable: %v", err)
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	base := &splitRightFixture{ratio: 0.5, sent: make(chan string, 8)}
	f := &flakyResizeFixture{splitRightFixture: base, failures: map[string]int{"w1:p2": 1}}
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitSessions(t, a)
	a.setInventory(inventoryHerdr)
	p1 := core.SessionKey{Source: "herdr", ID: "w1:p1"}
	a.open(p1)
	waitLoad(t, a)
	a.openTerminal()
	waitTerminal(t, a)
	s, _ := a.client.Session(p1)
	a.splitPane(s, adapter.SplitRight)
	waitForApp(t, a, func() bool { return len(a.terms) == 2 && a.deckActive() })
	for _, id := range []string{"w1:p1", "w1:p2"} {
		k := core.SessionKey{Source: "herdr", ID: id}
		waitForApp(t, a, func() bool { return a.terms[k] != nil && !a.terms[k].readAt.IsZero() && a.terms[k].native != nil })
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	waitForApp(t, a, func() bool { return f.attemptCount("w1:p2") >= 1 })
	// Advance past the retry delay; the retry must succeed without a click or
	// refocus, and typed bytes must reach the focused split pane again.
	tt.Advance(2 * time.Second)
	tt.Frame()
	for range 20 {
		a.drainPending()
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		if f.attemptCount("w1:p2") >= 2 {
			break
		}
	}
	if got := f.attemptCount("w1:p2"); got < 2 {
		t.Fatalf("terminal control retry attempts = %d, want >= 2", got)
	}
	if a.terms[core.SessionKey{Source: "herdr", ID: "w1:p2"}].keyErr != nil {
		t.Fatalf("input stayed in error after retry: %v", a.terms[core.SessionKey{Source: "herdr", ID: "w1:p2"}].keyErr)
	}
	tt.Type("z")
	tt.Frame()
	select {
	case got := <-base.sent:
		if got != "w1:p2:z:" {
			t.Fatalf("typed after recovery = %q, want w1:p2:z:", got)
		}
	case <-time.After(time.Second):
		t.Fatal("input stayed dead after the terminal control recovered")
	}
}
