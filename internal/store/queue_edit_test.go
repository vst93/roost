package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestQueueEditExactSnapshotDurabilityAndIsolation(t *testing.T) {
	dir := t.TempDir()
	l := OpenLocal(dir)
	k := core.SessionKey{Source: "H", ID: "same"}
	other := core.SessionKey{Source: "J", ID: "same"}
	original := SessionLocal{Title: "Review", Draft: "KEEP", Pinned: true, Queue: []string{"SAME", "SAME", "LAST"}, QueuePaused: true, ScrollID: "8", Follow: true, Unread: 2}
	for _, key := range []core.SessionKey{k, other} {
		if err := l.Update(key, func(s *SessionLocal) { *s = original }); err != nil {
			t.Fatal(err)
		}
	}
	text := "  edited\n    exact\n\n"
	if err := l.ReplaceQueued(k, original.Queue, 1, text); err != nil {
		t.Fatal(err)
	}
	want := original
	want.Queue = []string{"SAME", text, "LAST"}
	if !reflect.DeepEqual(l.Get(k), want) || !reflect.DeepEqual(l.Get(other), original) || !reflect.DeepEqual(OpenLocal(dir).Get(k), want) {
		t.Fatal("payload/order/persistence/target mismatch")
	}
	if err := l.ReplaceQueued(k, original.Queue, 0, "WRONG"); !errors.Is(err, ErrQueueEditChanged) {
		t.Fatal("stale full snapshot", err)
	}
	if !reflect.DeepEqual(l.Get(k), want) {
		t.Fatal("stale write changed queue")
	}
}

func TestQueueEditRejectsUnsafeInvalidAndFailedWrites(t *testing.T) {
	l := OpenLocal(t.TempDir())
	k := core.SessionKey{Source: "H", ID: "one"}
	base := SessionLocal{Draft: "KEEP", Queue: []string{"ORIGINAL", "TAIL"}, QueuePaused: true}
	for _, change := range []func(*SessionLocal){func(s *SessionLocal) { s.QueuePaused = false }, func(s *SessionLocal) { s.QueueSending = true }, func(s *SessionLocal) { s.QueueWait = true }, func(s *SessionLocal) { s.Failed = "UNKNOWN" }, func(s *SessionLocal) { s.FailErr = "uncertain" }} {
		st := base
		change(&st)
		l.Update(k, func(s *SessionLocal) { *s = st })
		if err := l.ReplaceQueued(k, base.Queue, 1, "TAIL EDIT"); !errors.Is(err, ErrQueueEditUnsafe) || !reflect.DeepEqual(l.Get(k), st) {
			t.Fatal("unsafe tail accepted", err)
		}
	}
	l.Update(k, func(s *SessionLocal) { *s = base })
	for _, text := range []string{"", " \n\t ", string([]byte{0xff})} {
		if err := l.ReplaceQueued(k, base.Queue, 0, text); !errors.Is(err, ErrQueueEditText) {
			t.Fatal("invalid text", err)
		}
	}
	for _, index := range []int{-1, 2} {
		if err := l.ReplaceQueued(k, base.Queue, index, "NEW"); !errors.Is(err, ErrQueueEditChanged) {
			t.Fatal("invalid index", err)
		}
	}
	file := l.Path()
	os.Rename(file, file+".saved")
	os.Mkdir(file, 0700)
	if err := l.ReplaceQueued(k, base.Queue, 0, "NEW"); err == nil || !reflect.DeepEqual(l.Get(k), base) {
		t.Fatal("failed write changed memory")
	}
	os.Remove(file)
	os.Rename(file+".saved", file)
	if err := l.ReplaceQueued(k, base.Queue, 0, "NEW"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(file, []byte("not json"), 0600)
	sealed := OpenLocal(filepath.Dir(file))
	if err := sealed.ReplaceQueued(k, []string{"NEW", "TAIL"}, 0, "OTHER"); err == nil {
		t.Fatal("sealed edit succeeded")
	}
}

func TestQueueEditConcurrentChangesPreservedAndOnlyOneSnapshotWins(t *testing.T) {
	l := OpenLocal(t.TempDir())
	k := core.SessionKey{Source: "H", ID: "one"}
	l.Update(k, func(s *SessionLocal) { s.Queue = []string{"ORIGINAL"}; s.QueuePaused = true })
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, text := range []string{"ONE", "TWO"} {
		wg.Go(func() { errs <- l.ReplaceQueued(k, []string{"ORIGINAL"}, 0, text) })
	}
	wg.Go(func() {
		if err := l.Update(k, func(s *SessionLocal) { s.Draft = "CONCURRENT DRAFT"; s.Pinned = true }); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	close(errs)
	success, conflict := 0, 0
	for err := range errs {
		if err == nil {
			success++
		} else if errors.Is(err, ErrQueueEditChanged) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	st := l.Get(k)
	if success != 1 || conflict != 1 || st.Draft != "CONCURRENT DRAFT" || !st.Pinned || !st.QueuePaused {
		t.Fatal("lost concurrent update", success, conflict, st)
	}
}
