package app

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
)

// The four states this file pins down were all shipped wrong once: each test
// fails on the build before the fix, and each one is a thing a person reads or
// sees, not an internal detail.

// With no session chosen, the window must say so and must not offer a composer.
// It used to show the session-empty copy ("This session has no messages yet")
// and a disabled composer labelled "read-only", which contradicted itself.
func TestNoSessionSaysChooseASession(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.hasSel = false
	a.transcript = nil

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	texts := tt.Texts()

	mustShow(t, texts, i18n.S("session.noneSelected"))
	mustNotShow(t, texts, i18n.S("state.emptyTitle"))
	mustNotShow(t, texts, i18n.S("composer.readonlyHint"))
	if _, ok := tt.Find(i18n.S("composer.label")); ok {
		t.Fatal("a composer is drawn with no session open")
	}
}

// A session open with nothing in it is the case that does own the empty-session
// copy, and it keeps its composer.
func TestEmptySessionKeepsItsComposer(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	a.open(g[1].Rows[0].Session.Key())
	waitLoad(t, a)
	a.transcript = nil

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	mustShow(t, tt.Texts(), i18n.S("state.emptyTitle"))
	if _, ok := tt.Find(i18n.S("composer.label")); !ok {
		t.Fatal("an open session with no messages lost its composer")
	}
}

// A source that is connected and reports nothing is not "no source connected".
func TestConnectedSourceWithNoSessionsSaysSo(t *testing.T) {
	a := newTest(t, func(w *fake.World) { w.Clear() })
	tt := ui.NewTester(a.View, 1240, 820)
	waitConnState(t, a, "demo", client.StateConnected)
	tt.Frame()
	texts := tt.Texts()

	mustShow(t, texts, i18n.S("state.noSessionsTitle"))
	mustNotShow(t, texts, i18n.S("state.noSourceTitle"))
}

// A toast must not take part in the layout.
//
// As a Fill() column in the flow it competed with the window's own column, so
// the interface was laid out shorter than the window and the toast itself was
// pushed past the bottom edge — in an 820-point window its text ended at 829.
// Drawing it absolutely, inside the pane it belongs to, keeps it in bounds and
// leaves the layout where it was.
func TestToastStaysInsideTheWindow(t *testing.T) {
	const w, h = 1240, 820
	const msg = "Queued: it will be sent when the agent finishes this turn"

	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	a.open(g[0].Rows[0].Session.Key())
	waitLoad(t, a)

	measure := func() (toastBottom, lowest float32) {
		tt := ui.NewTester(a.View, w, h)
		tt.Frame()
		for _, s := range tt.Texts() {
			r, ok := tt.Find(s)
			if !ok {
				continue
			}
			if s == msg {
				toastBottom = r.Y + r.H
				continue
			}
			if r.Y+r.H > lowest {
				lowest = r.Y + r.H
			}
		}
		return
	}

	_, quiet := measure()
	a.toast(msg)
	toastBottom, withToast := measure()

	if toastBottom == 0 {
		t.Fatal("the toast was not drawn")
	}
	if toastBottom > h {
		t.Fatalf("the toast runs past the window: its text ends at %.0f of %d", toastBottom, h)
	}
	if d := withToast - quiet; d < -1 {
		t.Fatalf("a toast shortened the layout by %.0f points (%.0f → %.0f)",
			-d, quiet, withToast)
	}
	if quiet < h-40 {
		t.Fatalf("the layout ends at %.0f of %d even with no toast", quiet, h)
	}
}

// "Jump to the latest" gets its own row. Drawn absolutely over the scroll
// viewport it covered whatever was at the bottom edge — in this transcript,
// the middle of a code block. The check is against every other piece of text,
// so it holds whatever the transcript happens to end with.
func TestJumpToLatestCoversNothing(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	a.open(g[0].Rows[0].Session.Key())
	waitLoad(t, a)
	a.following = false
	a.list.FollowEnd = false
	a.list.ScrollTo(0, ui.Start)

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	chip, ok := tt.Find(i18n.S("chat.latest"))
	if !ok {
		t.Fatal("the chip is not showing in this frame")
	}
	for _, s := range tt.Texts() {
		if s == i18n.S("chat.latest") {
			continue
		}
		r, ok := tt.Find(s)
		if !ok || !overlap(chip, r) {
			continue
		}
		t.Fatalf("the chip covers %q: chip %+v, text %+v", s, chip, r)
	}
}

func overlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// blockingAdapter is a source that has not answered yet.
type blockingAdapter struct{ adapter.Adapter }

func (blockingAdapter) List(ctx context.Context) ([]core.Session, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (blockingAdapter) Caps() core.Cap { return 0 }

func mustShow(t *testing.T, texts []string, want string) {
	t.Helper()
	for _, s := range texts {
		if s == want {
			return
		}
	}
	t.Fatalf("missing %q; shown: %v", want, texts)
}

func mustNotShow(t *testing.T, texts []string, unwanted string) {
	t.Helper()
	for _, s := range texts {
		if s == unwanted {
			t.Fatalf("showed %q, which does not belong in this state", unwanted)
		}
	}
}

// waitLoad waits for the open session's transcript to arrive.
func waitLoad(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !a.loading {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the transcript never finished loading")
}

// A source that cannot be reached must say so. It used to introduce itself as
// "This source is connected and has not reported any sessions", with an
// "Offline" line directly underneath it in the same sidebar.
func TestOfflineSourceSaysItCannotBeReached(t *testing.T) {
	a := newTestOffline(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	texts := tt.Texts()

	mustNotShow(t, texts, i18n.S("state.noSessionsTitle"))
	mustNotShow(t, texts, i18n.S("state.noSourceTitle"))
	mustNotShow(t, texts, i18n.S("session.noneHint"))
	if !tt.HasText("Hermes service unavailable") {
		t.Fatalf("the failure's own words are missing; shown: %v", texts)
	}
	// And it has to offer a way out, not just a diagnosis.
	if _, ok := tt.Find(i18n.S("conn.retry")); !ok {
		t.Fatal("no retry offered for an unreachable source")
	}
	if _, ok := tt.Find(i18n.S("state.openSettings")); !ok {
		t.Fatal("no way into settings offered for an unreachable source")
	}
}

// The connecting state says it is connecting, rather than claiming the source
// is connected before its first list has arrived.
func TestConnectingSourceSaysSo(t *testing.T) {
	a := newTestWith(t, func(core.Source) (adapter.Adapter, error) {
		// An adapter whose List never returns keeps the connection in
		// "connecting", which is the state a slow agent shows while it starts.
		return blockingAdapter{}, nil
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	mustShow(t, tt.Texts(), fmt.Sprintf(i18n.S("state.connectingTitle"), "Demo"))
}

// A real button click must re-list the same source, not merely clear its error.
func TestOfflineRetryRecovers(t *testing.T) {
	for _, width := range []int{1240, 640} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			source := &retrySource{}
			a := newTestWith(t, func(core.Source) (adapter.Adapter, error) { return source, nil })
			waitConnState(t, a, "demo", client.StateError)
			tt := ui.NewTester(a.View, width, 820)
			tt.Frame()
			if !tt.HasText(i18n.S("state.offlineBody")) {
				t.Fatal("missing recovery advice")
			}
			source.ready.Store(true)
			if err := tt.Click(i18n.S("conn.retry")); err != nil {
				t.Fatal(err)
			}
			waitConnState(t, a, "demo", client.StateConnected)
			tt.Frame()
			mustShow(t, tt.Texts(), i18n.S("state.noSessionsTitle"))
			mustNotShow(t, tt.Texts(), i18n.S("session.noneHint"))
		})
	}
}

type retrySource struct {
	blockingAdapter
	ready atomic.Bool
}

func (s *retrySource) List(context.Context) ([]core.Session, error) {
	if !s.ready.Load() {
		return nil, errors.New("service unavailable")
	}
	return nil, nil
}
