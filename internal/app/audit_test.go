package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"sync/atomic"
	"testing"
	"time"
)

func TestNoSessionSaysChooseASession(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.hasSel.Set(false)
	a.transcript.Set(nil)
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

func TestEmptySessionKeepsItsComposer(t *testing.T) {
	a := r11App(t, 3)
	a.open(core.SessionKey{Source: "H", ID: "b"})
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	mustShow(t, tt.Texts(), i18n.S("state.emptyTitle"))
	if _, ok := tt.Find(i18n.S("composer.label")); !ok {
		t.Fatal("an open session with no messages lost its composer")
	}
}

func TestConnectedSourceWithNoSessionsSaysSo(t *testing.T) {
	a := newTest(t, func(w *fake.World) {
		w.Clear()
	})
	tt := ui.NewTester(a.View, 1240, 820)
	waitConnState(t, a, "demo", client.StateConnected)
	tt.Frame()
	texts := tt.Texts()
	mustShow(t, texts, i18n.S("state.noSessionsTitle"))
	mustNotShow(t, texts, i18n.S("state.noSourceTitle"))
}

func TestToastStaysInsideTheWindow(t *testing.T) {
	const w, h = 1240, 820
	const msg = "Queued: it will be sent when the agent finishes this turn"
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	a.open(g[0].Rows[0].Session.Key())
	waitLoad(t, a)
	measure := func() (toastBottom, lowest float32) {
		tt := ui.NewTester(a.View, float32(w), float32(h))
		tt.Frame()
		for _, s := range // The four states this file pins down were all shipped wrong once: each test
		// fails on the build before the fix, and each one is a thing a person reads or
		// sees, not an internal detail.
		// With no session chosen, the window must say so and must not offer a composer.
		// It used to show the session-empty copy ("This session has no messages yet")
		// and a disabled composer labelled "read-only", which contradicted itself.
		// A session open with nothing in it is the case that does own the empty-session
		// copy, and it keeps its composer.
		// A source that is connected and reports nothing is not "no source connected".
		// A toast must not take part in the layout.
		//
		// As a Fill() column in the flow it competed with the window's own column, so
		// the interface was laid out shorter than the window and the toast itself was
		// pushed past the bottom edge — in an 820-point window its text ended at 829.
		// Drawing it absolutely, inside the pane it belongs to, keeps it in bounds and
		// leaves the layout where it was.
		// The controls are checked over a transcript that is not at its
		// end, which is the state the floating header and the queue card
		// have to leave room for: scroll up, then return to it.
		// blockingAdapter is a source that has not answered yet.
		// waitLoad waits for the open session's transcript to arrive.
		// A source that cannot be reached must say so in its own classified words: the
		// category, the HTTP status, what to do next, and that loaded history is only a
		// cache. It used to introduce itself as "This source is connected and has not
		// reported any sessions", with an "Offline" line under it in the same sidebar.
		//
		// It must never echo the runtime's raw error body. Since 36c58a8 diagnostics
		// show a category instead, because raw bodies, URLs and wrapped Error() strings
		// may carry credentials (see source_diagnostics.go). This test used to demand
		// the opposite, which asked the product to undo that privacy decision.
		// Not a session list, not "no source", not "pick one on the left".
		// The generic advice belongs to the no-error offline state; once there is a
		// real error it must not stand in for the classified cause.
		// The classified cause carries the category and the status code, in roost's
		// own words rather than the server's sentence.
		// And it says what to do about that cause.
		// Retained history is a cache; drafts and paused deliveries still need a person.
		// It names the source that cannot be reached, not just "a source".
		// The hard line: whatever the runtime sent back stays out of the window.
		// Substring matching, because a leak would be part of a longer body.
		// And it has to offer a way out, not just a diagnosis.
		// everyKeyTranslated fails when a key is missing from a catalog or still renders
		// as its own name, which is how an untranslated string reaches a person.
		// The connecting state says it is connecting, rather than claiming the source
		// is connected before its first list has arrived.
		// An adapter whose List never returns keeps the connection in
		// "connecting", which is the state a slow agent shows while it starts.
		// A real button click must re-list the same source, not merely clear its error.
		// An offline state that carries an error renders the classified cause plus the
		// retained-cache note (view.go); the generic state.offlineBody is only for an
		// offline state without an error, so looking for it here was looking in the
		// wrong state, not catching a missing recovery advice.
		// Prove the button is there before relying on it, and prove the
		// state says what failed rather than only that something failed.
		// The fixture's own Error() string is not a diagnosis roost may show.
		tt.Texts() {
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
	if dockTop := h - a.composerOverlayHeight.Get(); toastBottom > dockTop {
		t.Fatalf("toast ends at %.0f and overlaps the composer at %.0f", toastBottom, dockTop)
	}
	if d := withToast - quiet; d < -1 {
		t.Fatalf("a toast shortened the layout by %.0f points (%.0f → %.0f)", -d, quiet, withToast)
	}
	if quiet < h-40 {
		t.Fatalf("the layout ends at %.0f of %d even with no toast", quiet, h)
	}
}
func TestJumpToLatestFloatsAboveTranscript(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{{"desktop", 1240, 820}, {"phone", 390, 844}} {
		t.Run(size.name, func(t *testing.T) {
			a := newTest(t, func(w *fake.World) {
				w.CrowdHistory(36)
			})
			t.Cleanup(a.client.Close)
			if size.name == "phone" {
				a.platform = "ios"
			}
			waitSessions(t, a)
			key := a.groups()[0].Rows[0].Session.Key()
			if err := a.local.Update(key, func(st *store.SessionLocal) {
				st.ScrollID = "s1e1"
				st.Follow = false
				st.Queue = []string{"first queued reply", "second queued reply"}
				st.QueuePaused = true
			}); err != nil {
				t.Fatal(err)
			}
			tt := ui.NewTester(a.View, float32(size.w), float32(size.h))
			if a.phone() {
				tt.SetInsets(24, 0, 28, 0)
			}
			tt.Frame()
			if err := tt.Click("Fix the flaky upload test"); err != nil {
				t.Fatal(err)
			}
			waitLoad(t, a)
			tt.Frame()
			a.following.Set(false)
			a.list.ScrollTo(len(a.transcript.Get())/2, style.Start)
			tt.Frame()
			tt.Frame()
			a.saveReading()
			a.open(key)
			waitLoad(t, a)
			tt.Frame()
			if a.list.AtEnd() || a.selected.Get() != key {
				t.Fatal("fixture did not restore the saved reading position")
			}
			control := func(role ui.AccessRole, label string) ui.Rect {
				t.Helper()
				n, ok := tt.AccessByRole(role, label)
				if !ok || !rectInside(n.Bounds, float32(size.w), float32(size.h)) {
					t.Fatalf("%q is missing or clipped: %+v", label, n.Bounds)
				}
				return n.Bounds
			}
			tap := func(label string) {
				t.Helper()
				if a.phone() {
					r := control(ui.RoleButton, label)
					if r.H < TouchTarget {
						t.Fatalf("%q has a small touch target: %+v", label, r)
					}
					x, y := r.X+r.W/2, r.Y+r.H/2
					tt.FingerDown(ui.Point{X: x, Y: y})
					tt.FingerUp(ui.Point{X: x, Y: y})
				} else if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			latest := S("chat.latest")
			behindChip, behindEditor := false, false
			for _, draft := range []string{"", "first\nsecond\nthird\nfourth\nfifth\nsixth\nseventh"} {
				a.composer.Set(draft)
				a.saveDraft()
				tt.Frame()
				chip := control(ui.RoleButton, latest)
				queue := control(ui.RoleButton, S("queue.showAll"))
				editor := control(ui.RoleTextField, S("composer.label"))
				if chip.Y+chip.H+Space8 > queue.Y || chip.Y+chip.H+Space8 > editor.Y {
					t.Fatalf("jump overlaps lower controls: jump=%+v queue=%+v editor=%+v", chip, queue, editor)
				}
				for _, n := range tt.AccessAll() {
					if n.Role == ui.RoleText {
						behindEditor = behindEditor || overlap(editor, n.Bounds)
					}
					if n.Name != latest && (n.Role == ui.RoleText || n.Role == ui.RoleButton) {
						behindChip = behindChip || overlap(chip, n.Bounds)
					}
				}
			}
			// The chip floats over the reading area, so rows pass behind it.
			// The composer's own glass reserves room at the end of the list,
			// so the last message clears the editor instead of sitting under
			// it: content behind the editor is not a guarantee the window
			// makes, and is not asked for here.
			if !behindChip {
				t.Fatalf("transcript should extend behind the chip: chip=%t", behindChip)
			}
			_ = behindEditor
			tap(S("queue.showAll"))
			if !a.queueExpanded {
				t.Fatal("queue action did not receive input beneath the jump button")
			}
			editorBefore := control(ui.RoleTextField, S("composer.label"))
			if a.phone() {
				tap(latest)
			} else {
				if tabTo(tt, latest, 60) == 0 {
					t.Fatal("jump button is not reachable by Tab")
				}
				tt.Key(0, ui.KeyEnter)
				tt.Frame()
				if !tt.Focused(S("composer.label")) {
					t.Fatal("focus did not return to the editor after the jump")
				}
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, latest); ok || !a.list.AtEnd() || !a.following.Get() {
				t.Fatal("jump did not reach the end and resume following")
			}
			if editorAfter := control(ui.RoleTextField, S("composer.label")); editorAfter != editorBefore {
				t.Fatalf("closing the jump button moved the editor from %+v to %+v", editorBefore, editorAfter)
			}
		})
	}
}
func overlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

type blockingAdapter struct{ adapter.Adapter }

func (blockingAdapter) List(ctx context.Context) ([]core.Session, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (blockingAdapter) Caps() core.Cap {
	return 0
}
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

func waitLoad(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !a.loading.Get() {
			return
		}
		waitTickOf(a)
	}
	t.Fatal("the transcript never finished loading")
}

func TestOfflineSourceSaysItCannotBeReached(t *testing.T) {
	a := newTestOffline(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	texts := tt.Texts()
	mustNotShow(t, texts, i18n.S("state.noSessionsTitle"))
	mustNotShow(t, texts, i18n.S("state.noSourceTitle"))
	mustNotShow(t, texts, i18n.S("session.noneHint"))
	if tt.HasText(i18n.S("state.offlineBody")) {
		t.Fatalf("generic offline advice replaced the classified cause; shown: %v", texts)
	}
	if want := fmt.Sprintf("%s · HTTP %d", S("source.server"), 503); !tt.HasText(want) {
		t.Fatalf("classified cause %q is missing; shown: %v", want, texts)
	}
	if !tt.HasText(S("source.serverHint")) {
		t.Fatalf("no next step for a failing runtime; shown: %v", texts)
	}
	if !tt.HasText(S("source.retainedHint")) {
		t.Fatalf("retained cache is not explained; shown: %v", texts)
	}
	if want := fmt.Sprintf(S("state.offlineTitle"), "Laptop"); !tt.HasText(want) {
		t.Fatalf("the unreachable source is not named (%q); shown: %v", want, texts)
	}
	rawBody := "Hermes service unavailable"
	if tt.HasText(rawBody) {
		t.Fatalf("the server's own error body was echoed: %q", rawBody)
	}
	if _, ok := tt.Find(i18n.S("conn.retry")); !ok {
		t.Fatal("no retry offered for an unreachable source")
	}
	if _, ok := tt.Find(i18n.S("state.openSettings")); !ok {
		t.Fatal("no way into settings offered for an unreachable source")
	}
	everyKeyTranslated(t, "source.server", "source.serverHint", "source.retainedHint", "state.offlineTitle", "conn.retry", "state.openSettings")
}

func everyKeyTranslated(t *testing.T, keys ...string) {
	t.Helper()
	previous := i18n.Get()
	t.Cleanup(func() {
		i18n.Set(previous)
	})
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		for _, key := range keys {
			if got := S(key); got == "" || got == key {
				t.Fatalf("%s: %q is untranslated (renders as %q)", lang, key, got)
			}
		}
	}
}

func TestConnectingSourceSaysSo(t *testing.T) {
	a := newTestWith(t, func(core.Source) (adapter.Adapter, error) {
		return blockingAdapter{}, nil
	})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	mustShow(t, tt.Texts(), fmt.Sprintf(i18n.S("state.connectingTitle"), "Demo"))
}

func TestOfflineRetryRecovers(t *testing.T) {
	for _, width := range []int{1240, 640} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			source := &retrySource{}
			a := newTestWith(t, func(core.Source) (adapter.Adapter, error) {
				return source, nil
			})
			waitConnState(t, a, "demo", client.StateError)
			tt := ui.NewTester(a.View, float32(width), 820)
			tt.Frame()
			if _, ok := tt.Find(S("conn.retry")); !ok {
				t.Fatal("no retry button to click in the offline state")
			}
			if !tt.HasText(S("source.unknown")) {
				t.Fatalf("the unclassified cause is not named; shown: %v", tt.Texts())
			}
			if !tt.HasText(S("source.unknownHint")) {
				t.Fatalf("no next step for an unclassified cause; shown: %v", tt.Texts())
			}
			if !tt.HasText(S("source.retainedHint")) {
				t.Fatalf("retained cache is not explained; shown: %v", tt.Texts())
			}
			if tt.HasText("service unavailable") {
				t.Fatalf("the adapter's raw error text was echoed; shown: %v", tt.Texts())
			}
			source.ready.Store(true)
			if err := tt.Click(i18n.S("conn.retry")); err != nil {
				t.Fatal(err)
			}
			waitConnState(t, a, "demo", client.StateConnected)
			// The retry's completion is handed to the UI thread; let it run
			// before the frame that should show the recovered state.
			waitTickOf(a)
			tt.Frame()
			mustShow(t, tt.Texts(), i18n.S("state.noSessionsTitle"))
			mustNotShow(t, tt.Texts(), i18n.S("session.noneHint"))
			everyKeyTranslated(t, "conn.retry", "source.unknown", "source.unknownHint", "source.retainedHint", "state.noSessionsTitle")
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
