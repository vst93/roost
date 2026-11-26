package client

import (
	"context"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

func build(src core.Source) (adapter.Adapter, error) {
	w := fake.New()
	w.SetSource(src.ID)
	return w, nil
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition never held")
}

func TestAddMergesAndSorts(t *testing.T) {
	c := New()
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Add(ctx, core.Source{ID: "demo", Kind: core.KindHermes}, build)
	waitFor(t, func() bool { return len(c.Sessions()) > 0 })
	ss := c.Sessions()
	for i := 1; i < len(ss); i++ {
		if ss[i-1].Updated.Before(ss[i].Updated) {
			t.Errorf("sessions not newest first at %d", i)
		}
	}
}

func TestPendingAsksShowUpBeforeAnyNotice(t *testing.T) {
	c := New()
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Add(ctx, core.Source{ID: "demo", Kind: core.KindHermes}, build)
	waitFor(t, func() bool { return len(c.Asks()) == 1 })
	ask := c.Asks()[0]
	if ask.Source != "demo" {
		t.Errorf("ask source = %q", ask.Source)
	}
	if got := c.AsksFor(core.SessionKey{Source: "demo", ID: ask.Session}); len(got) != 1 {
		t.Errorf("asks for the session = %d", len(got))
	}
	// The blocked session is marked so in the merged list.
	s, ok := c.Session(core.SessionKey{Source: "demo", ID: ask.Session})
	if !ok {
		t.Fatal("session missing")
	}
	if s.Status != core.StatusBlocked || s.Pending != 1 {
		t.Errorf("session = %+v, want blocked with 1 pending", s)
	}
}

func TestTwoSourcesWithTheSameIDStayApart(t *testing.T) {
	c := New()
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Both sources serve a session called s1, which is exactly the case a
	// draft must not leak across.
	c.Add(ctx, core.Source{ID: "a", Kind: core.KindHermes}, build)
	c.Add(ctx, core.Source{ID: "b", Kind: core.KindHermes}, build)
	waitFor(t, func() bool { return len(c.Sessions()) == 12 })

	ka := core.SessionKey{Source: "a", ID: "s1"}
	kb := core.SessionKey{Source: "b", ID: "s1"}
	if _, ok := c.Session(ka); !ok {
		t.Fatal("source a has no s1")
	}
	if _, ok := c.Session(kb); !ok {
		t.Fatal("source b has no s1")
	}
	evs, err := c.Transcript(ctx, ka, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) == 0 {
		t.Fatal("empty transcript")
	}
	// Answering through a removes only a's ask.
	asks := c.Asks()
	if len(asks) != 2 {
		t.Fatalf("asks = %d, want 2", len(asks))
	}
	if err := c.Answer(ctx, asks[0].Key(), "once", nil, ""); err != nil {
		t.Fatal(err)
	}
	if len(c.Asks()) != 1 {
		t.Errorf("answering one source's ask removed another's")
	}
}

func TestReadOnlySourceSaysSo(t *testing.T) {
	c := New()
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Add(ctx, core.Source{ID: "ro", Kind: core.KindCodex}, func(core.Source) (adapter.Adapter, error) {
		return &readOnly{}, nil
	})
	waitFor(t, func() bool { return len(c.Sessions()) > 0 })
	if c.Sessions()[0].Writable {
		t.Error("a read-only source's sessions claim to be writable")
	}
	conn, _ := c.Conn("ro")
	if conn.Caps.Has(core.CapSend) {
		t.Error("caps promise send")
	}
}

type readOnly struct{}

func (readOnly) Caps() core.Cap { return core.CapList | core.CapRead }
func (readOnly) List(context.Context) ([]core.Session, error) {
	return []core.Session{{ID: "h1", Title: "history", Updated: time.Now()}}, nil
}
func (readOnly) Transcript(context.Context, string, int) ([]core.Event, error) {
	return []core.Event{{ID: "e", Kind: core.EventMessage, Role: core.RoleUser, Text: "hi"}}, nil
}
func (readOnly) Close() error { return nil }

func TestFailureIsRecorded(t *testing.T) {
	c := New()
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Add(ctx, core.Source{ID: "bad", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return failing{}, nil
	})
	waitFor(t, func() bool { return c.Status()["bad"] != "" })
	conn, _ := c.Conn("bad")
	if conn.State != StateError {
		t.Errorf("state = %q", conn.State)
	}
}

type failing struct{}

func (failing) Caps() core.Cap { return core.CapList | core.CapRead }
func (failing) List(context.Context) ([]core.Session, error) {
	return nil, &adapter.Unavailable{Addr: "x", Err: context.DeadlineExceeded}
}
func (failing) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, &adapter.Unavailable{Addr: "x", Err: context.DeadlineExceeded}
}
func (failing) Close() error { return nil }

func TestSplitKeyRoundTrips(t *testing.T) {
	src, id := SplitKey("a\x00s1")
	if src != "a" || id != "s1" {
		t.Errorf("SplitKey = %q, %q", src, id)
	}
}
