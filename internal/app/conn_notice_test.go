package app

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// blipFixture is a connected workspace whose list starts failing on demand,
// which is what a socket torn down in the background does on the next refresh.
type blipFixture struct {
	workspaceFixture
	fail atomic.Bool
}

func (f *blipFixture) List(ctx context.Context) ([]core.Session, error) {
	if f.fail.Load() {
		return nil, errors.New("network down")
	}
	return f.workspaceFixture.List(ctx)
}

func TestReconnectBlipStaysQuietThenShowsSustainedFailure(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	f := &blipFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}}
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitConnState(t, a, src.ID, client.StateConnected)
	a.setInventory(inventoryHerdr)
	k := core.SessionKey{Source: "herdr", ID: "w1:p2"}
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()

	// The link drops and the reconnect is retrying: inside the quiet window
	// neither the transcript nor the composer flashes an offline notice.
	f.fail.Store(true)
	if err := a.client.Refresh(t.Context(), src.ID); err == nil {
		t.Fatal("the fixture refresh was expected to fail")
	}
	waitForApp(t, a, func() bool { return a.connTroubleHidden(src.ID) })
	waitForApp(t, a, func() bool { return a.loadErr.Peek() != nil })
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")
	for _, flashed := range []string{S("source.unknown"), S("composer.offlineDraft"), S("conn.reconnecting")} {
		if strings.Contains(joined, flashed) {
			t.Errorf("a brief reconnect flashed %q on the page", flashed)
		}
	}

	// Once the outage outlasts the quiet window, the failure is shown as a
	// compact one-line chip, not a wrapping red paragraph.
	a.connErrMu.Lock()
	a.connDownSince[src.ID] = time.Now().Add(-connTroubleQuiet - time.Second)
	a.resumeAt = time.Time{}
	a.resumeHealthy = nil
	a.connErrMu.Unlock()
	a.refresh()
	tt.Frame()
	if a.visibleLoadErr() == nil {
		t.Fatal("a sustained connection failure never became visible")
	}
	joined = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, S("source.unknown")) {
		t.Errorf("sustained failure chip missing: %v", tt.Texts())
	}
}

func TestResumeQuietHidesTranscriptAndTerminalErrors(t *testing.T) {
	a, tt, _ := openPhoneTerminalApp(t)
	tt.Frame()
	tt.Frame()
	before, ok := tt.AccessNamed(S("terminal.grid"))
	if !ok || before.Bounds.W <= 0 || before.Bounds.H <= 0 {
		t.Fatalf("terminal grid missing before the simulated resume: %+v", before)
	}

	// Returning from the background: the source was connected a moment ago,
	// and its first reads fail while the reconnect lands.
	a.connErrMu.Lock()
	a.resumeAt = time.Now()
	a.resumeHealthy = map[core.SourceID]bool{"herdr": true}
	a.connErrMu.Unlock()
	terr := errors.New("dial tcp: i/o timeout")
	a.term.err = terr
	a.loadErr.Set(terr)
	a.refresh()
	tt.Frame()
	readFailed := S("terminal.readFailed") + " " + terr.Error()
	joined := strings.Join(tt.Texts(), "\n")
	if strings.Contains(joined, S("terminal.readFailed")) || strings.Contains(joined, S("source.unknown")) {
		t.Errorf("resume blip painted an error on the page: %v", tt.Texts())
	}
	if _, ok := tt.AccessNamed(oneLine(readFailed, 240)); ok {
		t.Error("resume blip painted the terminal status chip")
	}
	if grid, _ := tt.AccessNamed(S("terminal.grid")); grid.Bounds != before.Bounds {
		t.Errorf("terminal grid moved while the error was hidden: %+v -> %+v", before.Bounds, grid.Bounds)
	}

	// The outage persists past the resume quiet: the error shows, still inside
	// the same fixed status slot and clipped to the narrow window.
	a.connErrMu.Lock()
	a.resumeAt = time.Now().Add(-connResumeQuiet - time.Second)
	a.connErrMu.Unlock()
	a.refresh()
	tt.Frame()
	chip, ok := tt.AccessNamed(oneLine(readFailed, 240))
	if !ok {
		t.Fatalf("sustained terminal error chip missing: %v", tt.Texts())
	}
	if chip.Bounds.H > 22 {
		t.Errorf("terminal status chip is %g high, want one compact line", chip.Bounds.H)
	}
	if chip.Bounds.X < 0 || chip.Bounds.X+chip.Bounds.W > 390.5 {
		t.Errorf("terminal status chip %+v overflows the phone window", chip.Bounds)
	}
	if grid, _ := tt.AccessNamed(S("terminal.grid")); grid.Bounds != before.Bounds {
		t.Errorf("showing the terminal error changed the layout: %+v -> %+v", before.Bounds, grid.Bounds)
	}
}
