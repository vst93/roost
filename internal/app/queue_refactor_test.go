package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

type queueFixture struct {
	mu          sync.Mutex
	sessions    []core.Session
	requests    []core.SendRequest
	reply       chan error
	interrupted int
}

func (f *queueFixture) Close() error { return nil }
func (f *queueFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapInterrupt | core.CapAttachments
}
func (f *queueFixture) List(context.Context) ([]core.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]core.Session, len(f.sessions))
	copy(out, f.sessions)
	return out, nil
}
func (f *queueFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}
func (f *queueFixture) Send(ctx context.Context, req core.SendRequest) error {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	reply := f.reply
	f.mu.Unlock()
	if reply != nil {
		select {
		case err := <-reply:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
func (f *queueFixture) Interrupt(context.Context, string) error {
	f.mu.Lock()
	f.interrupted++
	f.mu.Unlock()
	return nil
}
func (f *queueFixture) texts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.requests))
	for i, r := range f.requests {
		out[i] = r.Text
	}
	return out
}

func queueTestApp(t *testing.T, kind core.SourceKind, session core.Session, reply chan error) (*App, *queueFixture, core.SessionKey) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := &queueFixture{sessions: []core.Session{session}, reply: reply}
	a.client.Add(t.Context(), core.Source{ID: "q", Kind: kind, Name: "Queue"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "q", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "q", ID: session.ID}
	a.open(k)
	waitLoad(t, a)
	return a, f, k
}

func queueSession(id string, status core.Status) core.Session {
	return core.Session{ID: id, Source: "q", Title: id, Status: status, Writable: true, Agent: "hermes", Updated: time.Now().Add(-time.Second)}
}

func queueStatus(a *App, k core.SessionKey, status core.Status) {
	a.client.Apply(core.Notice{Source: k.Source, Session: k.ID, Status: status})
	a.drainPending()
	a.pumpQueues()
}

func TestQueuedSendFailureKeepsMessageAndRetries(t *testing.T) {
	reply := make(chan error, 2)
	a, f, k := queueTestApp(t, core.KindHermes, queueSession("one", core.StatusWorking), reply)
	a.composer.Set("keep me")
	a.send()
	if got := a.queuedOf(k); len(got) != 1 || got[0].state != queueWaiting {
		t.Fatalf("waiting queue = %+v", got)
	}
	queueStatus(a, k, core.StatusIdle)
	waitForApp(t, a, func() bool { return len(f.texts()) == 1 && a.draining[k] })
	if got := a.queuedOf(k); len(got) != 1 || got[0].state != queueSending {
		t.Fatalf("in-flight row vanished: %+v", got)
	}
	reply <- errors.New("connection reset")
	waitForApp(t, a, func() bool {
		got := a.queuedOf(k)
		return !a.draining[k] && len(got) == 1 && got[0].state == queueFailed && got[0].err == "connection reset"
	})
	if a.sent[k] != nil {
		t.Fatal("failed row left a phantom transcript echo")
	}
	if len(a.toasts) == 0 || !a.toasts[len(a.toasts)-1].err {
		t.Fatal("failed queued send did not report an error")
	}
	// Retry from the failed card sends the same text and clears it only on success.
	reply <- nil
	a.sendQueuedNow(k, 0)
	waitForApp(t, a, func() bool { return len(f.texts()) == 2 && len(a.queuedOf(k)) == 0 && !a.draining[k] })
	if got := f.texts(); len(got) != 2 || got[0] != "keep me" || got[1] != "keep me" {
		t.Fatalf("retried sends = %v", got)
	}
}

func TestQueuedBacklogDrainsOneTurnAtATime(t *testing.T) {
	a, f, k := queueTestApp(t, core.KindHermes, queueSession("one", core.StatusWorking), nil)
	for _, text := range []string{"one", "two", "three"} {
		a.composer.Set(text)
		a.send()
	}
	if len(a.queuedOf(k)) != 3 {
		t.Fatalf("queue = %+v", a.queuedOf(k))
	}
	queueStatus(a, k, core.StatusIdle)
	waitForApp(t, a, func() bool { return len(f.texts()) == 1 && len(a.queuedOf(k)) == 2 })
	if got := a.queuedOf(k); got[0].text != "two" || got[0].state != queueWaiting {
		t.Fatalf("after first turn queue = %+v", got)
	}
	// The next message waits for the turn started by "one"; no burst.
	time.Sleep(50 * time.Millisecond)
	if len(f.texts()) != 1 {
		t.Fatalf("burst sent mid-turn: %v", f.texts())
	}
	queueStatus(a, k, core.StatusWorking)
	queueStatus(a, k, core.StatusDone)
	waitForApp(t, a, func() bool { return len(f.texts()) == 2 && len(a.queuedOf(k)) == 1 })
	queueStatus(a, k, core.StatusWorking)
	queueStatus(a, k, core.StatusDone)
	waitForApp(t, a, func() bool { return len(f.texts()) == 3 && len(a.queuedOf(k)) == 0 })
	if got := f.texts(); strings.Join(got, ",") != "one,two,three" {
		t.Fatalf("order = %v", got)
	}
}

func TestQueueDrainsInBackgroundSessionWhenTurnEnds(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := &queueFixture{sessions: []core.Session{
		queueSession("one", core.StatusWorking),
		queueSession("two", core.StatusIdle),
	}}
	a.client.Add(t.Context(), core.Source{ID: "q", Kind: core.KindHermes, Name: "Queue"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "q", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "q", ID: "one"}
	a.open(k)
	waitLoad(t, a)
	a.composer.Set("background")
	a.send()
	other := core.SessionKey{Source: "q", ID: "two"}
	a.open(other)
	waitLoad(t, a)
	if len(f.texts()) != 0 {
		t.Fatal("sent while running")
	}
	queueStatus(a, k, core.StatusIdle)
	waitForApp(t, a, func() bool { return len(f.texts()) == 1 && len(a.queuedOf(k)) == 0 })
	if a.selected.Get() != other {
		t.Fatal("background drain changed selection")
	}
}

func TestSendQueuedNowFailureKeepsItsPlaceAndOthers(t *testing.T) {
	reply := make(chan error, 1)
	a, f, k := queueTestApp(t, core.KindHermes, queueSession("one", core.StatusWorking), reply)
	for _, text := range []string{"first", "second", "third"} {
		a.composer.Set(text)
		a.send()
	}
	a.sendQueuedNow(k, 1)
	waitForApp(t, a, func() bool { return len(f.texts()) == 1 && a.draining[k] })
	if got := a.queuedOf(k); len(got) != 3 || got[1].state != queueSending {
		t.Fatalf("while sending = %+v", got)
	}
	reply <- errors.New("denied")
	waitForApp(t, a, func() bool {
		got := a.queuedOf(k)
		return !a.draining[k] && len(got) == 3 && got[1].state == queueFailed
	})
	a.takeQueuedMessage(k, 1)
	if got := a.queuedOf(k); len(got) != 2 || got[0].text != "first" || got[1].text != "third" {
		t.Fatalf("after taking failed row = %+v", got)
	}
	if a.composer.Get() != "second" {
		t.Fatalf("composer = %q", a.composer.Get())
	}
}

func TestACPWorkingSessionQueuesFollowUp(t *testing.T) {
	a, _, k := queueTestApp(t, core.KindACP, queueSession("one", core.StatusWorking), nil)
	a.composer.Set("next please")
	a.send()
	if got := a.queuedOf(k); len(got) != 1 || got[0].text != "next please" {
		t.Fatalf("ACP follow-up was not queued: %+v", got)
	}
	if a.composer.Get() != "" {
		t.Fatal("composer kept a queued follow-up")
	}
}

func TestStoppingPausesQueueAndResumeContinues(t *testing.T) {
	a, f, k := queueTestApp(t, core.KindHermes, queueSession("one", core.StatusWorking), nil)
	a.composer.Set("after stop")
	a.send()
	a.stopTurn()
	waitForApp(t, a, func() bool { return a.queuePausedAt(k) && len(a.queuedOf(k)) == 1 })
	queueStatus(a, k, core.StatusIdle)
	time.Sleep(30 * time.Millisecond)
	if len(f.texts()) != 0 {
		t.Fatalf("paused queue sent: %v", f.texts())
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("queue.pausedAfterStop")) {
		t.Fatalf("paused queue explanation missing: %v", tt.Texts())
	}
	if err := tt.Click(S("queue.resume")); err != nil {
		t.Fatalf("resume queue control missing: %v", err)
	}
	waitForApp(t, a, func() bool { return len(f.texts()) == 1 && len(a.queuedOf(k)) == 0 })
}

func TestQueueBacklogShowsNewestAndExpands(t *testing.T) {
	a, _, _ := queueTestApp(t, core.KindHermes, queueSession("one", core.StatusWorking), nil)
	for _, text := range []string{"first", "second", "third", "fourth", "fifth"} {
		a.composer.Set(text)
		a.send()
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	waitingBars := func() []ui.AccessInfo {
		var out []ui.AccessInfo
		for _, n := range tt.AccessAll() {
			if strings.HasPrefix(n.Name, S("queue.waiting")+": ") {
				out = append(out, n)
			}
		}
		return out
	}
	bars := waitingBars()
	if len(bars) != 3 {
		t.Fatalf("visible queue rows = %d, want 3", len(bars))
	}
	if !tt.HasText("fifth") {
		t.Fatalf("newest queued message is hidden: %v", tt.Texts())
	}
	more := fmt.Sprintf(S("queue.more"), 2)
	if err := tt.Click(more); err != nil {
		t.Fatalf("overflow control %q missing: %v", more, err)
	}
	tt.Frame()
	if len(waitingBars()) != 5 {
		t.Fatalf("expanded rows = %d, want 5", len(waitingBars()))
	}
	if err := tt.Click(S("queue.collapse")); err != nil {
		t.Fatalf("collapse missing: %v", err)
	}
	tt.Frame()
	if len(waitingBars()) != 3 {
		t.Fatalf("collapsed rows = %d, want 3", len(waitingBars()))
	}
}

func TestPendingQueueSurvivesRestartAndUncertainSendBecomesFailed(t *testing.T) {
	a, _, k := queueTestApp(t, core.KindHermes, queueSession("one", core.StatusWorking), nil)
	img := mediaPNG(t)
	if a.attachments == nil {
		a.attachments = map[core.SessionKey][]core.Attachment{}
	}
	a.attachments[k] = []core.Attachment{{Kind: core.AttachmentImage, Name: "queued.png", MIME: "image/png", Size: int64(len(img)), Data: img}}
	a.composer.Set("durable text")
	a.send()
	st := a.local.Get(k)
	if len(st.Pending) != 1 || st.Pending[0].Text != "durable text" || st.Pending[0].State != "waiting" || len(st.Pending[0].Attachments) != 1 {
		t.Fatalf("persisted queue = %+v", st.Pending)
	}
	if disk := storeOpen(t, a).Get(k); len(disk.Pending) != 1 || !reflect.DeepEqual(disk.Pending[0].Attachments[0].Data, img) {
		t.Fatalf("disk queue = %+v", disk.Pending)
	}
	// Simulate a fresh window loading the durable state.
	a.queued = nil
	a.queueGates = nil
	a.queuePaused = nil
	a.queueSeq = 0
	a.restorePendingQueues()
	if got := a.queuedOf(k); len(got) != 1 || got[0].text != "durable text" || len(got[0].attachments) != 1 || !reflect.DeepEqual(got[0].attachments[0].Data, img) {
		t.Fatalf("restored queue = %+v", got)
	}
	// A row that was in flight when the app died is not retried blindly.
	a.queued[k][0].state = queueSending
	a.persistPendingQueue(k)
	a.queued = nil
	a.queueGates = nil
	a.queuePaused = nil
	a.queueSeq = 0
	a.restorePendingQueues()
	got := a.queuedOf(k)
	if len(got) != 1 || got[0].state != queueFailed || got[0].err != S("queue.restartUncertain") || !a.queuePausedAt(k) {
		t.Fatalf("uncertain restored row = %+v paused=%v", got, a.queuePausedAt(k))
	}
	if disk := storeOpen(t, a).Get(k); len(disk.Pending) != 1 || disk.Pending[0].State != "failed" || !disk.PendingPaused {
		t.Fatalf("normalized disk queue = %+v", disk.Pending)
	}
}

func TestSendingQueuedRowStaysVisibleAndLocked(t *testing.T) {
	reply := make(chan error, 1)
	a, f, k := queueTestApp(t, core.KindHermes, queueSession("one", core.StatusWorking), reply)
	a.composer.Set("visible while sending")
	a.send()
	queueStatus(a, k, core.StatusIdle)
	waitForApp(t, a, func() bool { return len(f.texts()) == 1 && a.draining[k] })
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	found := false
	for _, n := range tt.AccessAll() {
		if strings.HasPrefix(n.Name, S("queue.sending")+": ") && strings.Contains(n.Name, "visible while sending") {
			found = true
		}
	}
	if !found {
		t.Fatalf("sending row is not visible: %v", tt.Texts())
	}
	a.takeQueuedMessage(k, 0)
	if got := a.queuedOf(k); len(got) != 1 || got[0].state != queueSending || a.composer.Get() != "" {
		t.Fatalf("in-flight row was withdrawn: %+v composer=%q", got, a.composer.Get())
	}
	reply <- nil
	waitForApp(t, a, func() bool { return len(a.queuedOf(k)) == 0 && !a.draining[k] })
}

func TestSecondDirectSendQueuesBehindJustStartedTurn(t *testing.T) {
	a, f, k := queueTestApp(t, core.KindHermes, queueSession("one", core.StatusIdle), nil)
	a.composer.Set("first")
	a.send()
	waitForApp(t, a, func() bool { return len(f.texts()) == 1 && !a.draining[k] })
	a.composer.Set("second")
	a.send()
	if got := a.queuedOf(k); len(got) != 1 || got[0].text != "second" {
		t.Fatalf("second send was not queued behind the first turn: %+v", got)
	}
	if len(f.texts()) != 1 {
		t.Fatalf("second send went straight to the runtime: %v", f.texts())
	}
	queueStatus(a, k, core.StatusWorking)
	queueStatus(a, k, core.StatusDone)
	waitForApp(t, a, func() bool { return len(f.texts()) == 2 && len(a.queuedOf(k)) == 0 })
}

func storeOpen(t *testing.T, a *App) *store.Local {
	t.Helper()
	return store.OpenLocal(filepath.Dir(a.local.Path()))
}
