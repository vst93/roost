package client

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// A source that reports both by polling (List) and by pushing (Watch) can say
// two different things at once: the list it built a minute ago says "idle",
// while the push that arrived a second ago says "working". The client resolves
// that with liveStatus, and the resolution is the difference between a session
// that looks done while an agent is still writing, and one that looks busy after
// it finished.
//
// None of the four rules had a test.

// watchSource is a fake that can push notices, so a test can drive the push side
// without a network.
type watchSource struct {
	*fake.World
	mu   sync.Mutex
	emit func(core.Notice)
}

func (w *watchSource) Watch(ctx context.Context, emit func(core.Notice)) error {
	w.mu.Lock()
	w.emit = emit
	w.mu.Unlock()
	<-ctx.Done()
	return ctx.Err()
}

// push is the emit function, read under the lock the Watch goroutine writes it.
func (w *watchSource) push(n core.Notice) bool {
	w.mu.Lock()
	fn := w.emit
	w.mu.Unlock()
	if fn == nil {
		return false
	}
	fn(n)
	return true
}

func (w *watchSource) Caps() core.Cap { return w.World.Caps() | core.CapWatch }

// liveApp is a client over one watch-capable source whose sessions have arrived.
func liveApp(t *testing.T) (*Client, *watchSource) {
	t.Helper()
	c := New()
	src := &watchSource{World: fake.New()}
	c.Add(context.Background(), core.Source{ID: "demo", Kind: core.KindHermes}, func(s core.Source) (adapter.Adapter, error) {
		src.World.SetSource(s.ID)
		return src, nil
	})
	waitFor(t, func() bool {
		_, ok := c.Session(core.SessionKey{Source: "demo", ID: "s4"})
		src.mu.Lock()
		ready := src.emit != nil
		src.mu.Unlock()
		return ok && ready
	})
	return c, src
}

// mergeLikeRefresh feeds sessions through the path a poll takes: Refresh sets
// Pending/Blocked for any open request and then calls mergeLocked, so a test that
// calls mergeLocked alone is not exercising what a refresh does.
func mergeLikeRefresh(c *Client, src core.SourceID, sessions []core.Session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range sessions {
		sessions[i].Source = src
		if n := c.pendingForLocked(src, sessions[i].ID); n > 0 {
			sessions[i].Pending, sessions[i].Status = n, core.StatusBlocked
		}
	}
	c.mergeLocked(src, sessions)
}

func statusOf(c *Client, id string) core.Status {
	s, _ := c.Session(core.SessionKey{Source: "demo", ID: id})
	return s.Status
}

// TestPushedStatusSurvivesAPollThatDisagrees is G0: this is the whole reason
// liveStatus exists. The list says idle; the push said working; the session must
// show working until a push says otherwise.
func TestPushedStatusSurvivesAPollThatDisagrees(t *testing.T) {
	c, src := liveApp(t)
	defer c.Close()

	// The push side reports the turn started.
	src.push(core.Notice{Source: "demo", Session: "s4", Status: core.StatusWorking})
	waitFor(t, func() bool { return statusOf(c, "s4") == core.StatusWorking })

	// The list side refreshes and still says idle: a stale poll, which is the
	// normal case when a list was built before the turn started.
	mergeLikeRefresh(c, "demo", []core.Session{{
		ID: "s4", Title: "t", Status: core.StatusIdle, Updated: time.Now(),
	}})
	if got := statusOf(c, "s4"); got != core.StatusWorking {
		t.Errorf("a stale poll overwrote the pushed status: %q, want working", got)
	}

	// A push that says the turn ended is the authority for ending it.
	src.push(core.Notice{Source: "demo", Session: "s4", Status: core.StatusDone})
	waitFor(t, func() bool { return statusOf(c, "s4") == core.StatusDone })
}

func TestLiveContextSurvivesListRefreshAndClearsOnModelChange(t *testing.T) {
	c, src := liveApp(t)
	defer c.Close()
	k := core.SessionKey{Source: "demo", ID: "s4"}
	push := func(usage core.SessionUsage) {
		t.Helper()
		if !src.push(core.Notice{Session: k.ID, Usage: &usage}) {
			t.Fatal("watch unavailable")
		}
	}
	window := core.ContextUsage{Used: 42000, Size: 100000}
	push(core.SessionUsage{Model: "model-a", Provider: "openrouter", Context: &window})
	rows := []core.Session{{ID: k.ID, Status: core.StatusIdle, Model: "old-model"}}
	mergeLikeRefresh(c, k.Source, rows)
	s, _ := c.Session(k)
	if s.Model != "model-a" || s.Provider != "openrouter" || s.ContextUsage == nil || *s.ContextUsage != window || s.Status != core.StatusIdle {
		t.Fatalf("refresh lost live context or changed status: %+v", s)
	}
	push(core.SessionUsage{Model: "model-b"})
	mergeLikeRefresh(c, k.Source, []core.Session{{ID: k.ID, Model: "model-a"}})
	s, _ = c.Session(k)
	if s.Model != "model-b" || s.Provider != "" || s.ContextUsage != nil {
		t.Fatalf("model change retained previous route or context: %+v", s)
	}
}

// TestAnAssistantEventMeansWorking is G1: a watch source that pushes a reply
// event without a status is reporting that a turn is running. Without this, a
// session would keep showing idle while its answer streams in.
func TestAnAssistantEventMeansWorking(t *testing.T) {
	c, src := liveApp(t)
	defer c.Close()
	src.push(core.Notice{Source: "demo", Session: "s4", Status: core.StatusDone})
	waitFor(t, func() bool { return statusOf(c, "s4") == core.StatusDone })

	src.push(core.Notice{Source: "demo", Session: "s4",
		Event: &core.Event{ID: "e1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "working"}})
	waitFor(t, func() bool { return statusOf(c, "s4") == core.StatusWorking })

	// The event itself sets the visible status, so the rule that matters is what
	// happens when the next list says idle: the event-derived "working" has to
	// survive it, which only works if it was recorded as a live status.
	mergeLikeRefresh(c, "demo", []core.Session{{
		ID: "s4", Title: "t", Status: core.StatusIdle, Updated: time.Now(),
	}})
	if got := statusOf(c, "s4"); got != core.StatusWorking {
		t.Errorf("a reply event did not survive the next poll: %q, want working", got)
	}
}

// TestAnAskMarksTheSessionBlockedUntilItIsAnswered is G2: a pushed request makes
// the session blocked; once the last one is answered it goes back to working,
// not to idle — the turn that asked the question continues.
func TestAnAskMarksTheSessionBlockedUntilItIsAnswered(t *testing.T) {
	c, src := liveApp(t)
	defer c.Close()
	ask := core.Ask{ID: "a1", Source: "demo", Session: "s4", Kind: core.AskApproval, Title: "Run?", At: time.Now()}
	src.push(core.Notice{Source: "demo", Session: "s4", Ask: &ask})
	waitFor(t, func() bool { return statusOf(c, "s4") == core.StatusBlocked })

	// A reply event while blocked must not claim the turn is running: the agent
	// cannot be writing while it waits for an answer.
	src.push(core.Notice{Source: "demo", Session: "s4",
		Event: &core.Event{ID: "e9", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "?"}})
	time.Sleep(20 * time.Millisecond)
	if got := statusOf(c, "s4"); got != core.StatusBlocked {
		t.Errorf("an event while blocked made the session %q, want blocked", got)
	}

	src.push(core.Notice{Source: "demo", Session: "s4", AskDone: "a1"})
	waitFor(t, func() bool { return statusOf(c, "s4") == core.StatusWorking })
	if n := len(c.AsksFor(core.SessionKey{Source: "demo", ID: "s4"})); n != 0 {
		t.Errorf("%d request(s) still pending after being answered", n)
	}
	// Answered means the turn continues: a list that says idle must not undo the
	// "working" the answered request restored.
	mergeLikeRefresh(c, "demo", []core.Session{{
		ID: "s4", Title: "t", Status: core.StatusIdle, Updated: time.Now(),
	}})
	if got := statusOf(c, "s4"); got != core.StatusWorking {
		t.Errorf("an answered request did not survive the next poll: %q, want working", got)
	}
}

// TestPolledSourcesDoNotKeepLiveStatus is G3: the rule applies only where the
// runtime pushes. A source that only polls has no live stream to trust, so its
// list is the truth — and the guard that enforces this is CapWatch, not the
// presence of the entry. Written first as "record a status, expect the list to
// win", which the CapWatch check satisfies trivially; this version also removes
// the capability from a source that *had* pushed, because the accepted-but-stale
// entry is what a downgrade leaves behind.
func TestPolledSourcesDoNotKeepLiveStatus(t *testing.T) {
	// Source A pushes: its status is recorded.
	c, src := liveApp(t)
	defer c.Close()
	src.push(core.Notice{Source: "demo", Session: "s4", Status: core.StatusWorking})
	waitFor(t, func() bool { return statusOf(c, "s4") == core.StatusWorking })

	// Source B only polls, and carries a stale entry a downgrade would leave.
	c.Add(context.Background(), core.Source{ID: "poll", Kind: core.KindHermes}, func(s core.Source) (adapter.Adapter, error) {
		w := fake.New()
		w.SetSource(s.ID)
		w.Limited = core.CapList | core.CapRead
		return w, nil
	})
	waitFor(t, func() bool { _, ok := c.Session(core.SessionKey{Source: "poll", ID: "s4"}); return ok })
	c.mu.Lock()
	c.liveStatus[core.SessionKey{Source: "poll", ID: "s4"}] = core.StatusWorking
	c.mergeLocked("poll", []core.Session{{
		ID: "s4", Source: "poll", Title: "t", Status: core.StatusIdle, Updated: time.Now(),
	}})
	c.mu.Unlock()
	if s, _ := c.Session(core.SessionKey{Source: "poll", ID: "s4"}); s.Status != core.StatusIdle {
		t.Errorf("a poll-only source ignored its own list: %q, want idle", s.Status)
	}

	// And a push source keeps honouring its own entry, so the guard above is not
	// passing because liveStatus is ignored everywhere.
	mergeLikeRefresh(c, "demo", []core.Session{{
		ID: "s4", Title: "t", Status: core.StatusIdle, Updated: time.Now(),
	}})
	if s, _ := c.Session(core.SessionKey{Source: "demo", ID: "s4"}); s.Status != core.StatusWorking {
		t.Errorf("a push source stopped honouring its pushed status: %q, want working", s.Status)
	}
}

// TestAFailureDropsThatSourcesLiveStatus is G4: when a source fails, its pushed
// statuses are discarded with it. Keeping them would let a dead source's last
// "working" outlive the connection and overwrite the list that a later, healthy
// reconnection brings — the window would show a turn that nothing is running.
func TestAFailureDropsThatSourcesLiveStatus(t *testing.T) {
	c, src := liveApp(t)
	defer c.Close()
	src.push(core.Notice{Source: "demo", Session: "s4", Status: core.StatusWorking})
	waitFor(t, func() bool { return statusOf(c, "s4") == core.StatusWorking })

	// A second source's status must not be collateral damage.
	c.Add(context.Background(), core.Source{ID: "other", Kind: core.KindHermes}, func(s core.Source) (adapter.Adapter, error) {
		w := &watchSource{World: fake.New()}
		w.World.SetSource(s.ID)
		return w, nil
	})
	waitFor(t, func() bool { _, ok := c.Session(core.SessionKey{Source: "other", ID: "s4"}); return ok })
	c.mu.Lock()
	c.liveStatus[core.SessionKey{Source: "other", ID: "s4"}] = core.StatusWorking
	demo := c.conns["demo"]
	c.mu.Unlock()

	// "demo" fails.
	c.fail(demo, errors.New("socket closed"), true)

	c.mu.Lock()
	_, demoKept := c.liveStatus[core.SessionKey{Source: "demo", ID: "s4"}]
	_, otherKept := c.liveStatus[core.SessionKey{Source: "other", ID: "s4"}]
	c.mu.Unlock()
	if demoKept {
		t.Error("a failed source kept its pushed status")
	}
	if !otherKept {
		t.Error("failing one source dropped another source's status")
	}
}

// TestARemovalDropsTheLiveStatus is G5: a pushed Removed notice forgets the
// entry. A session that is gone cannot have a live status, and keeping one means
// the next list that reports the ID at all would be overridden by a stale value.
func TestARemovalDropsTheLiveStatus(t *testing.T) {
	c, src := liveApp(t)
	defer c.Close()
	src.push(core.Notice{Source: "demo", Session: "s4", Status: core.StatusWorking})
	waitFor(t, func() bool { return statusOf(c, "s4") == core.StatusWorking })

	src.push(core.Notice{Source: "demo", Session: "s4", Removed: true})
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		_, kept := c.liveStatus[core.SessionKey{Source: "demo", ID: "s4"}]
		return !kept
	})

	// And the entry stays gone when the session comes back in a list: the list is
	// then the authority, not a value from before the removal.
	mergeLikeRefresh(c, "demo", []core.Session{{
		ID: "s4", Title: "t", Status: core.StatusIdle, Updated: time.Now(),
	}})
	if got := statusOf(c, "s4"); got != core.StatusIdle {
		t.Errorf("a removed session's old status came back: %q, want idle", got)
	}
}

// A push notice that only updates the pane's session reference must replace the
// session's AgentSession, otherwise /new or /clear leaves commands and context
// pinned to the previous conversation.
func TestNoticeCarriesANewAgentSessionReference(t *testing.T) {
	c, src := liveApp(t)
	t.Cleanup(c.Close)
	ref := &core.SessionRef{Source: "herdr:pi", Agent: "pi", Kind: "path", Value: "/tmp/new.jsonl"}
	if !src.push(core.Notice{Source: "demo", Session: "s4", AgentSession: ref}) {
		t.Fatal("watch source was not ready")
	}
	waitFor(t, func() bool {
		s, ok := c.Session(core.SessionKey{Source: "demo", ID: "s4"})
		return ok && s.AgentSession != nil && s.AgentSession.Value == "/tmp/new.jsonl"
	})
	if !src.push(core.Notice{Source: "demo", Session: "s4", AgentSession: &core.SessionRef{}}) {
		t.Fatal("watch source was not ready")
	}
	waitFor(t, func() bool {
		s, ok := c.Session(core.SessionKey{Source: "demo", ID: "s4"})
		return ok && s.AgentSession == nil
	})
}
