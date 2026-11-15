package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
)

// interruptFake is a Source that can interrupt and that stops the turn when it
// does: sessions are read under a lock, so the fake going idle is what the
// window's re-read finds — a window that painted the session idle by itself
// could not be told apart from one that asked.
type interruptFake struct {
	mu       sync.Mutex
	sessions []proto.Session
	events   []proto.Event
	asks     []string
	err      error
}

func (f *interruptFake) Sessions(context.Context) ([]proto.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.Session(nil), f.sessions...), nil
}

func (f *interruptFake) Transcript(context.Context, string) ([]proto.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.Event(nil), f.events...), nil
}

// Send is not what these tests are about: a turn in this fake answers nothing.
func (f *interruptFake) Send(context.Context, SendRequest) (SendResult, error) {
	return SendResult{}, errors.New("interruptFake: no turns")
}

func (f *interruptFake) Interrupt(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks = append(f.asks, id)
	if f.err != nil {
		return f.err
	}
	for i := range f.sessions {
		if f.sessions[i].ID == id {
			f.sessions[i].Status = proto.StatusIdle
		}
	}
	return nil
}

func (f *interruptFake) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asks...)
}

// workingFixture is one session running a turn (the interesting case: a turn
// this window did not start) and one that is idle.
func workingFixture() *interruptFake {
	at := time.Now().Add(-2 * time.Minute)
	return &interruptFake{
		sessions: []proto.Session{
			{ID: "s1", Agent: "hermes", Title: "Fix the build", Source: "cli", UpdatedAt: &at, Status: proto.StatusWorking},
			{ID: "s2", Agent: "hermes", Title: "Ship it", Source: "cli", UpdatedAt: &at, Status: proto.StatusIdle},
		},
		events: []proto.Event{
			{ID: 1, Type: proto.EventUserMessage, Text: "why is it red", Timestamp: at},
		},
	}
}

// TestHTTPSourceInterrupt is the client's half of the hub's endpoint: the id
// goes to the right path, a missing id never leaves the client, and the hub's
// capability answers land as errors the window can tell apart.
func TestHTTPSourceInterrupt(t *testing.T) {
	backend := hubFixture()
	backend.interruptable = true
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	if err := src.Interrupt(context.Background(), "s1"); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	if got := backend.stopped(); len(got) != 1 || got[0] != "s1" {
		t.Errorf("the adapter was asked to stop %v, want [s1]", got)
	}

	// An empty id is a client-side bug, not a request: the hub would 404.
	if err := src.Interrupt(context.Background(), "   "); err == nil {
		t.Error("Interrupt of an empty id succeeded")
	}
	if got := backend.stopped(); len(got) != 1 {
		t.Errorf("the adapter was asked %v; the empty id never went out", got)
	}

	// A hub whose adapter cannot interrupt answers 501, which is a capability
	// answer (errUnsupported), not a failure to retry.
	plain := hubFixture()
	plainServer := newHubServer(t, plain, "tok")
	plainSrc := newHTTPSource(hubConfig{URL: plainServer.URL, Token: "tok"})
	if err := plainSrc.Interrupt(context.Background(), "s1"); !errors.Is(err, errUnsupported) {
		t.Errorf("Interrupt over a hub without Interrupter = %v, want errUnsupported", err)
	}

	// The hub forwards the id without checking it (the session is the adapter's
	// to know), so a refusal is the adapter's words, and they reach the caller.
	failing := hubFixture()
	failing.interruptable = true
	failing.interruptErr = errors.New("hermes: no such session")
	failServer := newHubServer(t, failing, "tok")
	failSrc := newHTTPSource(hubConfig{URL: failServer.URL, Token: "tok"})
	err := failSrc.Interrupt(context.Background(), "nope")
	if err == nil || !strings.Contains(err.Error(), "no such session") {
		t.Errorf("Interrupt refused by the adapter = %v, want its sentence", err)
	}
}

// TestAppStopOnlyWhileWorking is the button's rule: it exists for the session
// that is running a turn, and not for the idle one next to it.
func TestAppStopOnlyWhileWorking(t *testing.T) {
	src := workingFixture()
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")

	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.Expect(stopLabel)

	a.Tap("Ship it")
	a.WaitGone(stopLabel)
}

// TestAppStopInterruptsTheSelectedSession is the press: the id is the selected
// session's, the status that follows is the source's (the re-read finds the
// fake idle), and no second press goes out on its own.
func TestAppStopInterruptsTheSelectedSession(t *testing.T) {
	src := workingFixture()
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor(stopLabel)

	a.Tap(stopLabel)
	// The turn stopped: the button is gone because the session is idle now, not
	// because the window decided it was.
	a.WaitGone(stopLabel)
	if got := src.asked(); len(got) != 1 || got[0] != "s1" {
		t.Errorf("the source was asked to stop %v, want [s1]", got)
	}
}

// TestAppNoStopWithoutAnInterrupter is the other side of the same rule: a source
// that cannot interrupt (Codex, Claude, herdr — and the desktop's read-only
// fixtures) gets no button, even with a working session on screen. A control
// that could only fail is not drawn (source.go).
func TestAppNoStopWithoutAnInterrupter(t *testing.T) {
	src := fixture()
	src.sessions[0].Status = proto.StatusWorking
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.ExpectNo(stopLabel)
}

// TestAppStopTakesTheButtonAwayOnA501 is the capability answer's half: a hub
// whose adapter cannot interrupt says so once, in words, and the button does not
// come back for another try.
func TestAppStopTakesTheButtonAwayOnA501(t *testing.T) {
	src := workingFixture()
	src.err = errUnsupported
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor(stopLabel)

	a.Tap(stopLabel)
	a.WaitGone(stopLabel)
	a.Expect(interruptUnsupportedText)
	if got := src.asked(); len(got) != 1 {
		t.Errorf("the source was asked to stop %v, want exactly one press", got)
	}
}
