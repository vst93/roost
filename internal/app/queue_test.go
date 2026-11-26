package app

import (
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func openBlocked(t *testing.T, a *App) core.SessionKey {
	t.Helper()
	waitSessions(t, a)
	g := a.groups()
	k := g[0].Rows[0].Session.Key()
	a.open(k)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && a.loading {
		time.Sleep(5 * time.Millisecond)
	}
	return k
}

// TestAWorkingAgentQueuesTheReply is the behaviour that makes the sidebar's
// count mean something: a reply typed during a turn is kept, not lost and not
// raced into the running turn.
func TestAWorkingAgentQueuesTheReply(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	// Find a session the fixture says is working.
	var k core.SessionKey
	for _, g := range a.groups() {
		for _, r := range g.Rows {
			if r.Session.Status == core.StatusWorking {
				k = r.Session.Key()
			}
		}
	}
	if k.ID == "" {
		t.Fatal("the fixture has no working session")
	}
	a.open(k)
	a.composer = "the next thing"
	a.send()

	if got := a.queueOf(k); len(got) != 1 || got[0] != "the next thing" {
		t.Fatalf("queue = %v, want the reply kept", got)
	}
	if a.composer != "" {
		t.Errorf("the composer kept the text after queuing: %q", a.composer)
	}
	// And the sidebar says so.
	st := a.localOf(k)
	if st.Queued != 1 {
		t.Errorf("sidebar queued = %d", st.Queued)
	}
}

// TestABlockedAgentQueuesToo: talking over a question it asked would be worse
// than waiting.
func TestABlockedAgentQueuesToo(t *testing.T) {
	a := newTest(t)
	k := openBlocked(t, a)
	a.composer = "an answer typed early"
	a.send()
	if got := a.queueOf(k); len(got) != 1 {
		t.Fatalf("queue = %v", got)
	}
}

// TestTakingItBackRestoresTheText is the undo a person expects.
func TestTakingItBackRestoresTheText(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s2"}
	a.enqueue(k, "one")
	a.enqueue(k, "two")
	if got := a.queueOf(k); len(got) != 2 {
		t.Fatalf("queue = %v", got)
	}
	back := a.dequeue(k)
	if back != "one" {
		t.Errorf("took back %q, want the first", back)
	}
	if got := a.queueOf(k); len(got) != 1 || got[0] != "two" {
		t.Errorf("queue after taking one back = %v", got)
	}
}

// TestAQueuedReplyIsNotSentToAWorkingSession: the queue releases only when the
// session is quiet, which is what stops it racing the turn it waits for.
func TestAQueuedReplyIsNotSentToAWorkingSession(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s2"}
	a.enqueue(k, "later")
	a.drainQueue(k)
	// The fixture's s2 is working, so nothing may go.
	if got := a.queueOf(k); len(got) != 1 {
		t.Errorf("a working session released its queue: %v", got)
	}
}

// TestQueuesArePerSource is the isolation rule the drafts already keep.
func TestQueuesArePerSource(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	aA := core.SessionKey{Source: "a", ID: "same"}
	aB := core.SessionKey{Source: "b", ID: "same"}
	a.enqueue(aA, "for a")
	if got := a.queueOf(aB); len(got) != 0 {
		t.Errorf("b saw a's queue: %v", got)
	}
	if got := a.queueOf(aA); len(got) != 1 {
		t.Errorf("a lost its queue: %v", got)
	}
}
