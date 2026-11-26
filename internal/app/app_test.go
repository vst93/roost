package app

import (
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

// TestDraftsAreKeptPerSource is the rule that a draft typed against one
// connection never appears against another, even when both serve the same
// session id.
func TestDraftsAreKeptPerSource(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)

	aA := core.SessionKey{Source: "a", ID: "same"}
	aB := core.SessionKey{Source: "b", ID: "same"}

	a.selected, a.hasSel = aA, true
	a.composer = "half a reply for a"
	a.saveDraft()

	a.selected = aB
	a.restoreDraft(aB)
	if a.composer != "" {
		t.Fatalf("b saw a's draft: %q", a.composer)
	}
	a.composer = "b's own"
	a.saveDraft()

	a.selected = aA
	a.restoreDraft(aA)
	if a.composer != "half a reply for a" {
		t.Errorf("a's draft = %q", a.composer)
	}
	a.selected = aB
	a.restoreDraft(aB)
	if a.composer != "b's own" {
		t.Errorf("b's draft = %q", a.composer)
	}
}

// TestNewSessionStartsAndOpens checks the one write that is not a reply.
func TestNewSessionStartsAndOpens(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	before := len(a.client.Sessions())

	a.openNewChat()
	if !a.newChat.open {
		t.Fatal("the panel did not open on a source that can create")
	}
	if len(a.newChat.sources) == 0 {
		t.Fatal("no source offered")
	}
	a.newChat.text = "hello"
	a.newChat.cwd = "/tmp/x"
	a.startNewChat()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !a.newChat.open && a.hasSel {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if a.newChat.open {
		t.Fatalf("the panel stayed open: %v", a.newChat.err)
	}
	if !a.hasSel {
		t.Fatal("the new session was not opened")
	}
	if got := len(a.client.Sessions()); got <= before {
		t.Errorf("sessions = %d, want more than %d", got, before)
	}
}

// TestNewSessionIsNotOfferedWithoutCapability keeps the entry honest.
func TestNewSessionIsNotOfferedWithoutCapability(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	conn, _ := a.client.Conn("demo")
	conn.Caps = core.CapList | core.CapRead
	if got := a.client.Creatable(); len(got) != 0 {
		t.Errorf("a read-only source offered to start a session: %v", got)
	}
	a.openNewChat()
	if a.newChat.open {
		t.Error("the panel opened with no source that can create")
	}
}
