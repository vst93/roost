package app

import (
	"bytes"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"image/png"
	"testing"
	"time"
)

func TestUnreadCountsWhatArrivedElsewhere(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	open := core.SessionKey{Source: "demo", ID: "s1"}
	other := core.SessionKey{Source: "demo", ID: "s2"}
	a.selected.Set(open)
	a.hasSel.Set(true)
	a.markUnread(other)
	a.markUnread(other)
	a.markUnread(open)
	if got := a.unreadOf(other); got != 2 {
		t.Errorf("unread in the other session = %d, want 2", got)
	}
	if got := a.unreadOf(open); got != 0 {
		t.Errorf("the open session counted %d unread", got)
	}
	if got := a.unreadTotal(); got != 2 {
		t.Errorf("total = %d, want 2", got)
	}
}

func TestOpeningASessionClearsItsUnread(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s2"}
	a.markUnread(k)
	a.markUnread(k)
	if a.unreadOf(k) != 2 {
		t.Fatalf("setup: unread = %d", a.unreadOf(k))
	}
	a.open(k)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && a.unreadOf(k) != 0 {
		waitTickOf(a)
	}
	if got := a.unreadOf(k); got != 0 {
		t.Errorf("unread after opening = %d, want 0", got)
	}
}

// Clicking the row that is already open still counts as reading it: a stale
// unread left from an earlier run goes away on the click, even though open has
// no selection change to make.
func TestClickingTheOpenRowClearsItsUnread(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	k := core.SessionKey{Source: "demo", ID: "s4"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Unread = 2
	}); err != nil {
		t.Fatal(err)
	}
	a.open(k)
	if got := a.unreadOf(k); got != 0 {
		t.Errorf("unread after clicking the open row = %d, want 0", got)
	}
}

func TestUnreadIsPerSource(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	aA := core.SessionKey{Source: "a", ID: "same"}
	aB := core.SessionKey{Source: "b", ID: "same"}
	a.markUnread(aA)
	if got := a.unreadOf(aB); got != 0 {
		t.Errorf("b saw a's unread: %d", got)
	}
	a.clearUnread(aB)
	if got := a.unreadOf(aA); got != 1 {
		t.Errorf("clearing b cleared a: %d", got)
	}
}

func TestAnEventElsewhereMarksItUnread(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.selected.Set(core.SessionKey{Source: "demo", ID: "s1"})
	a.hasSel.Set(true)
	a.onNotice(core.Notice{Source: "demo", Session: "s2", Event: &core.Event{ID: "x", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "done"}})
	a.drainPending()
	if got := a.unreadOf(core.SessionKey{Source: "demo", ID: "s2"}); got != 1 {
		t.Errorf("unread = %d, want 1", got)
	}
	a.onNotice(core.Notice{Source: "demo", Session: "s3", Status: core.StatusDone})
	if got := a.unreadOf(core.SessionKey{Source: "demo", ID: "s3"}); got != 0 {
		t.Errorf("a status change counted as unread: %d", got)
	}
}
func TestTrayIconIsAPNG(t *testing.T) {
	icon, err := png.Decode(bytes.NewReader(trayIcon()))
	if err != nil {
		t.Fatal(err)
	}
	if b := icon.Bounds(); b.Dx() != 32 || b.Dy() != 32 {
		t.Fatalf("tray icon bounds = %v", b)
	}
	var solid, transparent bool
	for y := range // TestUnreadCountsWhatArrivedElsewhere is the rule the sidebar's badge and the
	// window title both rest on.
	// What arrives in the session being read is read, not unread.
	// TestOpeningASessionClearsItsUnread: looking at it is the act of reading it.
	// TestUnreadIsPerSource is the isolation rule everything else keeps too.
	// TestAnEventElsewhereMarksItUnread ties the count to the notice path, which is
	// what actually happens when an agent answers in a session nobody is reading.
	// Without a window the notice is queued for the frame's goroutine; the
	// window would have run it already.
	// A status change alone is not a message, and must not light the badge.
	32 {
		for x := range 32 {
			r, g, b, alpha := icon.At(x, y).RGBA()
			if r != 0 || g != 0 || b != 0 {
				t.Fatalf("tray icon is not monochrome at %d,%d", x, y)
			}
			solid = solid || alpha == 0xffff
			transparent = transparent || alpha == 0
		}
	}
	if !solid || !transparent {
		t.Fatal("tray icon must have an opaque mark and a transparent background")
	}
}
