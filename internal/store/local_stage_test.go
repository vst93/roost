package store

import (
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestLocalStageKeepsFramesOffDiskUntilFlush(t *testing.T) {
	dir := t.TempDir()
	l := OpenLocal(dir)
	k := core.SessionKey{Source: "A", ID: "same"}
	if err := l.Stage(k, func(s *SessionLocal) {
		s.Unread = 2
		s.ScrollID = "event-7"
		s.Follow = false
	}); err != nil {
		t.Fatal(err)
	}
	st := l.Get(k)
	if st.Unread != 2 || st.ScrollID != "event-7" || st.Follow {
		t.Fatalf("memory after stage = %+v", st)
	}
	if disk := OpenLocal(dir).Get(k); disk.Unread != 0 || disk.ScrollID != "" {
		t.Fatalf("stage wrote to disk before flush: %+v", disk)
	}
	// A later durable update carries staged state with it.
	if err := l.Update(k, func(s *SessionLocal) { s.Draft = "typed" }); err != nil {
		t.Fatal(err)
	}
	disk := OpenLocal(dir).Get(k)
	if disk.Unread != 2 || disk.ScrollID != "event-7" || disk.Draft != "typed" {
		t.Fatalf("update lost staged state: %+v", disk)
	}
	if err := l.Stage(k, func(s *SessionLocal) { s.Unread = 5 }); err != nil {
		t.Fatal(err)
	}
	if err := l.Flush(); err != nil {
		t.Fatal(err)
	}
	if disk := OpenLocal(dir).Get(k); disk.Unread != 5 {
		t.Fatalf("flush did not persist stage: %+v", disk)
	}
}

func TestLocalStageRefusesSealedStore(t *testing.T) {
	dir := t.TempDir()
	l := OpenLocal(dir)
	k := core.SessionKey{Source: "A", ID: "same"}
	l.err = ErrLocalUnreadable
	called := false
	if err := l.Stage(k, func(*SessionLocal) { called = true }); err == nil || called {
		t.Fatal("sealed store accepted staged state")
	}
	if err := l.Flush(); err == nil {
		t.Fatal("sealed store flush reported success")
	}
}
