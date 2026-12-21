package client

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// idleSource reports only a finished session, so a refresh can be identical
// without a live turn making the transcript eligible to change.
type idleSource struct{ *fake.World }

func (s idleSource) List(ctx context.Context) ([]core.Session, error) {
	ss, err := s.World.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, session := range ss {
		if session.ID == "s4" {
			return []core.Session{session}, nil
		}
	}
	return nil, nil
}

// A re-list that returns exactly the same sessions tells the window nothing
// changed: its notice carries Unchanged so the open transcript is not re-read.
func TestRefreshMarksAnUnchangedList(t *testing.T) {
	c := New()
	defer c.Close()
	w := idleSource{World: fake.New()}
	w.SetSource("demo")
	w.Limited = core.CapList | core.CapRead
	c.Add(context.Background(), core.Source{ID: "demo", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return w, nil
	})
	waitFor(t, func() bool { return len(c.Sessions()) > 0 })

	var mu sync.Mutex
	var notices []core.Notice
	c.Subscribe(func(n core.Notice) {
		mu.Lock()
		notices = append(notices, n)
		mu.Unlock()
	})
	c.mu.Lock()
	conn := c.conns["demo"]
	c.mu.Unlock()

	changed, err := c.refresh(context.Background(), conn, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("an identical list was reported as changed")
	}
	mu.Lock()
	last := notices[len(notices)-1]
	mu.Unlock()
	if !last.Unchanged {
		t.Fatalf("unchanged refresh notice = %+v, want Unchanged", last)
	}

	w.Retitle("s4", "Renamed elsewhere")
	changed, err = c.refresh(context.Background(), conn, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("a renamed session did not mark the list changed")
	}
	mu.Lock()
	last = notices[len(notices)-1]
	mu.Unlock()
	if last.Unchanged {
		t.Fatalf("changed refresh notice = %+v, want it not Unchanged", last)
	}
}

type roomCounter struct {
	*fake.World
	mu    sync.Mutex
	calls int
	rooms []core.Room
}

func (r *roomCounter) Rooms(context.Context) ([]core.Room, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return append([]core.Room(nil), r.rooms...), nil
}

func (r *roomCounter) RoomTranscript(context.Context, core.SessionKey, int) (adapter.TranscriptPage, error) {
	return adapter.TranscriptPage{}, nil
}

func (r *roomCounter) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// Room state is expensive (one call per room): a background reconciliation
// poll is throttled, while a runtime's change event forces an immediate read.
func TestRoomRefreshIsThrottledUntilForced(t *testing.T) {
	w := &roomCounter{World: fake.New(), rooms: []core.Room{{ID: "r1", Name: "Room", Updated: time.Unix(10, 0)}}}
	c := New()
	defer c.Close()
	c.Add(context.Background(), core.Source{ID: "demo", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return w, nil
	})
	waitFor(t, func() bool { return len(c.Rooms()) == 1 })
	if got := w.count(); got != 1 {
		t.Fatalf("initial room reads = %d, want 1", got)
	}
	c.mu.Lock()
	conn := c.conns["demo"]
	c.mu.Unlock()

	c.refreshRooms(context.Background(), conn, false)
	if got := w.count(); got != 1 {
		t.Fatalf("unforced room poll inside the reconcile window read %d time(s), want 1", got)
	}
	c.refreshRooms(context.Background(), conn, true)
	if got := w.count(); got != 2 {
		t.Fatalf("forced room read = %d, want 2", got)
	}
}

// While a turn is running, an identical session list still cannot skip the
// transcript read: file-backed agents append intermediate output without
// changing any session field. The refresh notice must therefore stay marked
// changed for an active source.
func TestRefreshWhileActiveIsNotUnchanged(t *testing.T) {
	c := New()
	defer c.Close()
	w := fake.New()
	w.SetSource("demo")
	c.Add(context.Background(), core.Source{ID: "demo", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return w, nil
	})
	waitFor(t, func() bool { return len(c.Sessions()) > 0 })

	var mu sync.Mutex
	var notices []core.Notice
	c.Subscribe(func(n core.Notice) {
		mu.Lock()
		notices = append(notices, n)
		mu.Unlock()
	})
	c.mu.Lock()
	conn := c.conns["demo"]
	c.mu.Unlock()

	if _, err := c.refresh(context.Background(), conn, false, false); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	last := notices[len(notices)-1]
	mu.Unlock()
	if last.Unchanged {
		t.Fatalf("active refresh notice = %+v, want the transcript re-read while working", last)
	}
}
