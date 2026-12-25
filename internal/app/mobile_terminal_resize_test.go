package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// failingResizeFixture is the phone terminal fixture with a programmable
// ResizeTerminal result and a captured read-stream error callback.
type failingResizeFixture struct {
	mobileTerminalFixture
	resizeErr error
	streamErr func(error)
}

func (f *failingResizeFixture) SetTerminalOutput(_ core.Session, onFrame func([]byte), onErr func(error)) {
	f.mu.Lock()
	f.frames = onFrame
	f.streamErr = onErr
	f.mu.Unlock()
}

func (f *failingResizeFixture) ResizeTerminal(ctx context.Context, s core.Session, cols, rows, cellW, cellH int) error {
	f.mu.Lock()
	reject := f.resizeErr
	if reject != nil {
		f.resizes = append(f.resizes, mobileResizeTarget{cols: cols, rows: rows, cellW: cellW, cellH: cellH})
	}
	f.mu.Unlock()
	if reject != nil {
		return reject
	}
	return f.mobileTerminalFixture.ResizeTerminal(ctx, s, cols, rows, cellW, cellH)
}

func newPhoneResizeApp(t *testing.T, f *failingResizeFixture) (*App, *ui.Tester) {
	t.Helper()
	f.mobileTerminalFixture = mobileTerminalFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 8)}}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	t.Cleanup(a.closeTerminal)
	a.platform = "android"
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	a.setInventory(inventoryHerdr)
	a.open(core.SessionKey{Source: "herdr", ID: "w1:p1"})
	waitTerminal(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	waitMobileCondition(t, a, "mobile terminal", func() bool { return a.term != nil && a.term.mobile != nil })
	return a, tt
}

func (f *failingResizeFixture) failResize(err error) {
	f.mu.Lock()
	f.resizeErr = err
	f.mu.Unlock()
}

func (s *mobileTerminal) resizeState() (fails int, busy bool, retryAt time.Time) {
	s.resizeMu.Lock()
	defer s.resizeMu.Unlock()
	return s.resizeFails, s.resizeBusy, s.resizeRetryAt
}

// retryOnce forces the backoff due and waits for one more failed attempt.
func retryOnce(t *testing.T, a *App, f *failingResizeFixture) {
	t.Helper()
	before := f.resizeCount()
	fails, _, _ := a.term.mobile.resizeState()
	a.term.mobile.resizeMu.Lock()
	a.term.mobile.resizeRetryAt = time.Now().Add(-time.Second)
	a.term.mobile.resizeMu.Unlock()
	a.term.mobile.retryResizeIfDue()
	waitMobileCondition(t, a, "another failed resize", func() bool {
		gotFails, gotBusy, _ := a.term.mobile.resizeState()
		return f.resizeCount() > before && gotFails > fails && !gotBusy
	})
}

func retryToasts(a *App) (count int, hadErr bool) {
	for _, m := range a.toasts {
		if strings.Contains(m.text, S("terminal.resizeRetrying")) {
			count++
			if m.err {
				hadErr = true
			}
		}
	}
	return count, hadErr
}

// Weak-network resize failures are a normal, recoverable condition: no error
// status line, no scary toast, just a quiet retry with backoff.
func TestPhoneResizeTimeoutIsQuietAndThrottled(t *testing.T) {
	f := &failingResizeFixture{resizeErr: errors.New("i/o timeout")}
	a, tt := newPhoneResizeApp(t, f)
	waitMobileCondition(t, a, "failed resize attempt", func() bool {
		fails, _, retryAt := a.term.mobile.resizeState()
		return f.resizeCount() > 0 && fails > 0 && !retryAt.IsZero()
	})
	if a.term.resizeErr != nil {
		t.Fatalf("resize timeout leaked into the status: %v", a.term.resizeErr)
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); strings.Contains(texts, "Could not resize") || strings.Contains(texts, "Cannot resize") || strings.Contains(texts, "i/o timeout") {
		t.Fatalf("resize timeout painted an error: %v", tt.Texts())
	}

	// Backoff grows with the failure streak, capped at 8s.
	a.term.mobile.resizeMu.Lock()
	a.term.mobile.resizeFails = 0
	a.term.mobile.lastResizeToast = time.Time{}
	a.term.mobile.resizeMu.Unlock()
	retryOnce(t, a, f) // 1
	if n, hadErr := retryToasts(a); n != 0 || hadErr {
		t.Fatalf("toast raised before three consecutive failures: %v", a.toasts)
	}
	retryOnce(t, a, f) // 2
	if n, _ := retryToasts(a); n != 0 {
		t.Fatalf("toast raised after two consecutive failures: %v", a.toasts)
	}
	a.term.mobile.resizeMu.Lock()
	backoff := a.term.mobile.resizeRetryAt.Sub(time.Now())
	a.term.mobile.resizeMu.Unlock()
	if backoff <= 0 || backoff > 8*time.Second {
		t.Fatalf("resize backoff %v is outside (0, 8s]", backoff)
	}

	retryOnce(t, a, f) // 3
	if n, hadErr := retryToasts(a); n != 1 || hadErr {
		t.Fatalf("third consecutive failure raised %d toasts (err=%v): %v", n, hadErr, a.toasts)
	}

	// Further failures inside the 30s window stay quiet.
	for i := 0; i < 4; i++ {
		retryOnce(t, a, f)
	}
	if n, _ := retryToasts(a); n != 1 {
		t.Fatalf("resize retry toasts were not throttled to one per 30s: %v", a.toasts)
	}
	a.term.mobile.resizeMu.Lock()
	fails := a.term.mobile.resizeFails
	a.term.mobile.resizeMu.Unlock()
	if fails < 7 {
		t.Fatalf("expected the failure streak to keep counting, got %d", fails)
	}
	if a.term.resizeErr != nil {
		t.Fatalf("resize timeout leaked into the status: %v", a.term.resizeErr)
	}

	// Past the 30s throttle, one more quiet toast is allowed.
	a.term.mobile.resizeMu.Lock()
	a.term.mobile.lastResizeToast = time.Now().Add(-31 * time.Second)
	a.term.mobile.resizeMu.Unlock()
	retryOnce(t, a, f)
	if n, _ := retryToasts(a); n != 2 {
		t.Fatalf("resize retry toast stayed quiet after the 30s window: %v", a.toasts)
	}

	// A later success clears the failure streak and the status.
	f.failResize(nil)
	a.term.mobile.resizeMu.Lock()
	a.term.mobile.resizeRetryAt = time.Now().Add(-time.Second)
	a.term.mobile.resizeMu.Unlock()
	a.term.mobile.retryResizeIfDue()
	waitMobileCondition(t, a, "resize recovery", func() bool {
		fails, busy, _ := a.term.mobile.resizeState()
		return fails == 0 && !busy
	})
	if a.term.resizeErr != nil {
		t.Fatalf("resize failure survived a successful resize: %v", a.term.resizeErr)
	}
}

// Input stays local-first while the remote size is failing.
func TestPhoneResizeFailureKeepsInputLive(t *testing.T) {
	f := &failingResizeFixture{resizeErr: errors.New("i/o timeout")}
	a, _ := newPhoneResizeApp(t, f)
	waitMobileCondition(t, a, "failed resize attempt", func() bool {
		fails, _, _ := a.term.mobile.resizeState()
		return f.resizeCount() > 0 && fails > 0
	})
	s := a.term.mobile
	s.mu.Lock()
	s.rawInput, s.keyInput, s.pointerInput = true, true, true
	s.mu.Unlock()
	s.emuMu.Lock()
	s.emu.Write([]byte("$ "))
	s.emuMu.Unlock()
	before := len(f.sentText())
	if !s.keyDown(ui.KeyEvent{Key: ui.KeyEnter}) {
		t.Fatal("keyDown rejected Enter while resize was failing")
	}
	waitMobileCondition(t, a, "raw key after resize failure", func() bool {
		return len(f.sentText()) > before && strings.HasSuffix(f.sentText(), "\r")
	})
}

// A remote that cannot resize says so once, in plain ink, and stops trying.
func TestPhoneResizeUnsupportedIsInformational(t *testing.T) {
	f := &failingResizeFixture{resizeErr: &adapter.Unsupported{}}
	a, tt := newPhoneResizeApp(t, f)
	waitMobileCondition(t, a, "unsupported resize", func() bool {
		return a.term != nil && a.term.mobile != nil && a.term.resizeErr != nil
	})
	if a.term.mobile.canResize.Load() {
		t.Fatal("unsupported resize left canResize enabled")
	}
	tt.Frame()
	info, ok := tt.AccessNamed(S("terminal.resizeUnsupported"))
	if !ok {
		t.Fatalf("unsupported resize status missing: %v", tt.Texts())
	}
	for _, run := range info.TextRuns {
		if run.Color == a.pal.Blocked {
			t.Fatalf("unsupported resize painted the blocked alert color: %+v", info.TextRuns)
		}
	}
	resizes := f.resizeCount()
	a.term.mobile.resizeMu.Lock()
	a.term.mobile.resizeRetryAt = time.Time{}
	a.term.mobile.resizeMu.Unlock()
	a.term.mobile.retryResizeIfDue()
	if f.resizeCount() != resizes {
		t.Fatal("unsupported resize kept retrying")
	}
}

// A dropped read stream is not a resize failure and must never wear its text.
func TestPhoneReadStreamErrorIsNotAResizeError(t *testing.T) {
	f := &failingResizeFixture{}
	a, tt := newPhoneResizeApp(t, f)
	f.mu.Lock()
	onErr := f.streamErr
	f.mu.Unlock()
	if onErr == nil {
		t.Fatal("fixture did not capture the read stream error callback")
	}
	f.emit([]byte("hi"))
	waitMobileCondition(t, a, "live frame", func() bool { return a.term.mobile.live.Load() })
	waitMobileCondition(t, a, "initial resize settled", func() bool {
		_, busy, _ := a.term.mobile.resizeState()
		return f.resizeCount() > 0 && !busy
	})
	onErr(errors.New("control stream closed"))
	waitMobileCondition(t, a, "read stream error settled", func() bool { return !a.term.mobile.live.Load() })
	// Give any queued update a chance to run before inspecting the pane.
	for i := 0; i < 20; i++ {
		waitTickOf(a)
	}
	if a.term.resizeErr != nil {
		t.Fatalf("read stream error became a resize error: %v", a.term.resizeErr)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "remote terminal") || strings.Contains(texts, "control stream closed") {
		t.Fatalf("read stream error painted a resize message: %v", tt.Texts())
	}
}
