package client

import (
	"context"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// A request that is already pending must survive a list refresh. The two paths
// that merge a list differ: Refresh marks blocked before merging, pump does not.
// So the merge itself has to apply the rule, or the pump path would show a
// blocked session as idle for as long as the request is open.
//
// R43 recorded this branch as redundant with Refresh's loop. That record was
// wrong — pump reaches mergeLocked without pre-setting anything — and this gate
// is what settles it.

// noPendingFake is a source whose Pending() reports nothing, so the only way a
// request can become visible is the notice that delivered it. The stock fake
// pre-seeds one, which would hide the difference.
type noPendingFake struct{ *fake.World }

func (w noPendingFake) Pending() []core.Ask { return nil }

func mergeTestClient(t *testing.T) (*Client, func(core.Ask)) {
	t.Helper()
	c := New()
	c.Add(context.Background(), core.Source{ID: "demo", Kind: core.KindHermes}, func(s core.Source) (adapter.Adapter, error) {
		w := fake.New()
		w.SetSource(s.ID)
		return noPendingFake{w}, nil
	})
	waitFor(t, func() bool { _, ok := c.Session(core.SessionKey{Source: "demo", ID: "s4"}); return ok })
	deliver := func(ask core.Ask) {
		c.apply(core.Notice{Source: "demo", Session: ask.Session, Ask: &ask})
	}
	return c, deliver
}

// TestAMergeKeepsAPendingRequestBlocked is G0: pump merges without pre-setting
// blocked, so mergeLocked itself must apply it.
func TestAMergeKeepsAPendingRequestBlocked(t *testing.T) {
	c, deliver := mergeTestClient(t)
	defer c.Close()
	deliver(core.Ask{ID: "a1", Source: "demo", Session: "s4", Kind: core.AskApproval, At: time.Now()})
	waitFor(t, func() bool {
		s, _ := c.Session(core.SessionKey{Source: "demo", ID: "s4"})
		return s.Status == core.StatusBlocked && s.Pending == 1
	})

	// The pump path: it sets Source/Writable on each row and then merges, with no
	// pre-set pending. Source matters here — Session() matches on it — so the
	// fixture has to set it the way pump does, or the assertion reads nothing.
	c.mu.Lock()
	c.mergeLocked("demo", []core.Session{{ID: "s4", Source: "demo", Title: "t", Status: core.StatusIdle, Updated: time.Now()}})
	c.mu.Unlock()

	s, _ := c.Session(core.SessionKey{Source: "demo", ID: "s4"})
	if s.Status != core.StatusBlocked {
		t.Errorf("a list refresh made a session with an open request %q, want blocked", s.Status)
	}
	if s.Pending != 1 {
		t.Errorf("the merge reported %d pending request(s), want 1", s.Pending)
	}
}

// TestAMergeClearsPendingOnceAnswered is the other direction: after the request
// is answered, a merge must not keep reporting it.
func TestAMergeClearsPendingOnceAnswered(t *testing.T) {
	c, deliver := mergeTestClient(t)
	defer c.Close()
	deliver(core.Ask{ID: "a1", Source: "demo", Session: "s4", Kind: core.AskApproval, At: time.Now()})
	waitFor(t, func() bool {
		s, _ := c.Session(core.SessionKey{Source: "demo", ID: "s4"})
		return s.Pending == 1
	})
	c.apply(core.Notice{Source: "demo", Session: "s4", AskDone: "a1"})
	c.mu.Lock()
	c.mergeLocked("demo", []core.Session{{ID: "s4", Source: "demo", Title: "t", Status: core.StatusIdle, Updated: time.Now()}})
	c.mu.Unlock()
	s, _ := c.Session(core.SessionKey{Source: "demo", ID: "s4"})
	if s.Pending != 0 {
		t.Errorf("an answered request is still reported pending: %d", s.Pending)
	}
}
