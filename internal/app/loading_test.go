package app

import (
	"context"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
	"sync"
	"testing"
	"time"
)

type gatedTranscript struct {
	*fake.World
	mu        sync.Mutex
	calls     int
	entered   chan string
	release   chan struct{}
	cancelled chan string
}

func newGatedTranscript(t *testing.T) *gatedTranscript {
	t.Helper()
	g := &gatedTranscript{World: fake.New(), entered: make(chan string, 8), release: make(chan struct{}), cancelled: make(chan string, 8)}
	return g
}
func (g *gatedTranscript) TranscriptPage(ctx context.Context, sessionID, before string, limit int) (adapter.TranscriptPage, error) {
	g.mu.Lock()
	g.calls++
	release := g.release
	g.mu.Unlock()
	select {
	case g.entered <- sessionID:
	default:
	}
	select {
	case <-release:
	case <-ctx.Done():
		select {
		case g.cancelled <- sessionID:
		default:
		}
		return adapter.TranscriptPage{}, ctx.Err()
	}
	return pageOf(g.World, ctx, sessionID, before, limit)
}

func pageOf(w *fake.World, ctx context.Context, sessionID, before string, limit int) (adapter.TranscriptPage, error) {
	evs, err := w.Transcript(ctx, sessionID, 0)
	if err != nil {
		return adapter.TranscriptPage{}, err
	}
	if before != "" {
		for i, ev := range // Opening and switching sessions is the motion a person repeats all day. Three
		// things have to be true for it to feel like a native app rather than a client
		// waiting on a network:
		//
		//   - the UI thread never performs the read itself;
		//   - a read that belongs to the session you just left is cancelled, not left
		//     to finish behind the one you are waiting for;
		//   - coming back to a session shows its conversation immediately, while the
		//     read confirms it.
		// gatedTranscript is a source whose transcript reads block until released, so a
		// test can hold one in flight and observe what the app does meanwhile.
		// closed reports whether the context of a read was cancelled before the
		// test released it: that is the cancellation this task is about.
		// pageOf pages the fake's events the way the adapter contract describes, since
		// the fake itself only implements the unpaged Transcript.
		// The read for the session just left must be cancelled when another one opens:
		// otherwise every visit leaves a request running, and a remote connection
		// serves them in whatever order they finish.
		// Opening a session must not do the read on the caller's goroutine: the caller
		// is the UI thread, and a read there is a frozen window.
		// every read answers at once
		// Returning to a session shows what this window already read, immediately, and
		// the read that follows still replaces it. Without the cache the pane is blank
		// for as long as the round trip takes.
		// A read that will not answer yet: the only way the second visit can show
		// anything is from the cache.
		// sessionKeys lists the fixture's sessions in sidebar order.
		// A refresh that lands between two messages must not rebuild the transcript.
		// The identity of the slice is the observable proof: a long conversation that
		// reallocates its whole event list on a timer stutters, and no assertion about
		// content would notice.
		// A snapshot that does carry new output still replaces the tail: the shortcut
		// must not swallow a real change.
		evs {
			if ev.ID == before {
				evs = evs[:i]
				break
			}
		}
	}
	if limit <= 0 || len(evs) <= limit {
		return adapter.TranscriptPage{Events: evs}, nil
	}
	start := len(evs) - limit
	return adapter.TranscriptPage{Events: evs[start:], HasMore: true, Cursor: evs[start].ID}, nil
}
func (g *gatedTranscript) callCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

func TestSwitchingSessionsCancelsTheReadItLeft(t *testing.T) {
	g := newGatedTranscript(t)
	a := newTestWith(t, func(core.Source) (adapter.Adapter, error) {
		return g, nil
	})
	defer a.client.Close()
	keys := sessionKeys(t, a)
	if len(keys) < 2 {
		t.Fatalf("the fixture needs two sessions, has %d", len(keys))
	}
	a.open(keys[0])
	waitForEntered(t, g, keys[0].ID)
	a.open(keys[1])
	select {
	case id := <-g.cancelled:
		if id != keys[0].ID {
			t.Fatalf("cancelled the read for %q, want %q", id, keys[0].ID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the read for the session that was left was never cancelled")
	}
}

func TestOpeningASessionDoesNotReadOnTheCallersGoroutine(t *testing.T) {
	g := newGatedTranscript(t)
	a := newTestWith(t, func(core.Source) (adapter.Adapter, error) {
		return g, nil
	})
	defer a.client.Close()
	close(g.release)
	keys := sessionKeys(t, a)
	done := make(chan struct{})
	go func() {
		a.open(keys[0])
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("open() blocked; the read is running on the caller's goroutine")
	}
}

func TestReturningToASessionShowsItsCachedConversationAtOnce(t *testing.T) {
	g := newGatedTranscript(t)
	a := newTestWith(t, func(core.Source) (adapter.Adapter, error) {
		return g, nil
	})
	defer a.client.Close()
	close(g.release)
	keys := sessionKeys(t, a)
	a.open(keys[0])
	waitLoaded(t, a)
	first := len(a.transcript.Get())
	if first == 0 {
		t.Fatal("the first session read nothing")
	}
	a.open(keys[1])
	waitLoaded(t, a)
	g.mu.Lock()
	g.release = make(chan struct{})
	fresh := g.release
	g.mu.Unlock()
	a.open(keys[0])
	waitForEntered(t, g, keys[0].ID)
	if len(a.transcript.Get()) == 0 {
		t.Fatal("returning to a session showed an empty pane while its read was in flight")
	}
	close(fresh)
}

func sessionKeys(t *testing.T, a *App) []core.SessionKey {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sessions := a.client.Sessions()
		if len(sessions) >= 2 {
			keys := make([]core.SessionKey, 0, len(sessions))
			for _, s := range sessions {
				keys = append(keys, s.Key())
			}
			return keys
		}
		waitTickOf(a)
	}
	t.Fatal("the fixture never produced two sessions")
	return nil
}
func waitForEntered(t *testing.T, g *gatedTranscript, id string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case got := <-g.entered:
			if got == id {
				return
			}
		case <-deadline:
			t.Fatalf("the read for %q never started", id)
		}
	}
}
func waitLoaded(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a.drainPending()
		if !a.loading.Get() && len(a.transcript.Get()) > 0 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("the transcript never loaded")
}

func TestAnUnchangedRefreshKeepsTheTranscriptSlice(t *testing.T) {
	events := []core.Event{{ID: "e1", Kind: core.EventMessage, Role: "user", Text: "hello"}, {ID: "e2", Kind: core.EventMessage, Role: "assistant", Text: "hi"}}
	got := mergeTranscriptSnapshot(events, append([]core.Event(nil), events...))
	if &got[0] != &events[0] {
		t.Fatal("an unchanged snapshot rebuilt the transcript instead of keeping it")
	}
}

func TestAChangedRefreshReplacesTheTail(t *testing.T) {
	events := []core.Event{{ID: "e1", Kind: core.EventMessage, Role: "user", Text: "hello"}, {ID: "e2", Kind: core.EventMessage, Role: "assistant", Text: "hi", Streaming: true}}
	latest := []core.Event{{ID: "e2", Kind: core.EventMessage, Role: "assistant", Text: "hi there", Streaming: true}, {ID: "e3", Kind: core.EventMessage, Role: "assistant", Text: "done"}}
	got := mergeTranscriptSnapshot(events, latest)
	if len(got) != 3 {
		t.Fatalf("merged transcript has %d events, want 3", len(got))
	}
	if got[1].Text != "hi there" || got[2].ID != "e3" {
		t.Fatalf("merged tail = %+v, want the new text and the new event", got[1:])
	}
	if got[0].ID != "e1" {
		t.Fatal("the prefix above the tail was dropped")
	}
}
