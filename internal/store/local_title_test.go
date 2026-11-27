package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestLocalTitleIsolationRestartAndStatePreservation(t *testing.T) {
	dir := t.TempDir()
	l := OpenLocal(dir)
	a := core.SessionKey{Source: "A", ID: "same"}
	b := core.SessionKey{Source: "B", ID: "same"}
	st := SessionLocal{Draft: "KEEP DRAFT", Queue: []string{"UNCERTAIN"}, QueueSending: true, QueuePaused: true, QueueWait: true, Pinned: true, ScrollID: "7", Follow: false, Unread: 3}
	for _, k := range []core.SessionKey{a, b} {
		if err := l.Update(k, func(s *SessionLocal) { *s = st }); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.SetTitle(a, "", "  My local title  "); err != nil {
		t.Fatal(err)
	}
	want := st
	want.Title = "My local title"
	if !reflect.DeepEqual(l.Get(a), want) || !reflect.DeepEqual(l.Get(b), st) {
		t.Fatal("title changed delivery/source state")
	}
	l = OpenLocal(dir)
	if l.Err() != nil || !reflect.DeepEqual(l.Get(a), want) {
		t.Fatal("title restart", l.Err())
	}
	if err := l.SetTitle(a, "My local title", ""); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(l.Get(a), st) {
		t.Fatal("reset removed unrelated state")
	}
}
func TestLocalTitleValidationConflictAndWriteFailure(t *testing.T) {
	l := OpenLocal(t.TempDir())
	k := core.SessionKey{Source: "A", ID: "same"}
	if err := l.SetTitle(k, "", strings.Repeat("标", 64)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Repeat("标", 65), "a\nb", "a\tb", "a\x00b", "a\u2028b", string([]byte{0xff})} {
		if err := l.SetTitle(k, strings.Repeat("标", 64), bad); !errors.Is(err, ErrLocalTitle) {
			t.Fatal("invalid title accepted", err)
		}
	}
	if err := l.SetTitle(k, "old", "new"); !errors.Is(err, ErrLocalTitleChanged) {
		t.Fatal("conflict not rejected")
	}
	before := l.Get(k)
	file := l.Path()
	os.Rename(file, file+".bak")
	os.Mkdir(file, 0700)
	if err := l.SetTitle(k, before.Title, "new"); err == nil {
		t.Fatal("write failure reported success")
	}
	if !reflect.DeepEqual(l.Get(k), before) {
		t.Fatal("failed write published memory")
	}
	// Conflict and invalid values fail before I/O, even with an unwritable path.
	if err := l.SetTitle(k, "old", "new"); !errors.Is(err, ErrLocalTitleChanged) {
		t.Fatal("conflict attempted persistence")
	}
}
func TestLocalTitleConcurrentEditsCompareUnderLock(t *testing.T) {
	l := OpenLocal(t.TempDir())
	k := core.SessionKey{Source: "A", ID: "same"}
	ch := make(chan error, 2)
	var wg sync.WaitGroup
	for _, text := range []string{"one", "two"} {
		wg.Add(1)
		go func() { defer wg.Done(); ch <- l.SetTitle(k, "", text) }()
	}
	wg.Wait()
	close(ch)
	success, conflicts := 0, 0
	for err := range ch {
		if err == nil {
			success++
		} else if errors.Is(err, ErrLocalTitleChanged) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatal("two stale edits both succeeded")
	}
}
func TestLocalTitleMalformedLoadSealsOriginal(t *testing.T) {
	for _, raw := range []string{`{"A\u0000same":{"title":null}}`, `{"A\u0000same":{"title":"a\nb"}}`, `{"A\u0000same":{"title":" padded "}}`, `{"A\u0000same":{"title":"one","Title":"two"}}`} {
		dir := t.TempDir()
		p := filepath.Join(dir, "local.json")
		os.WriteFile(p, []byte(raw), 0600)
		l := OpenLocal(dir)
		if l.Err() == nil || l.SetTitle(core.SessionKey{Source: "A", ID: "same"}, "", "new") == nil {
			t.Fatal("bad title unsealed state")
		}
		data, _ := os.ReadFile(p)
		if string(data) != raw {
			t.Fatal("corruption overwritten")
		}
	}
}

func TestLocalTitleRecoveryRetainsOverrideAndSealsSending(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "local.json")
	os.WriteFile(file, []byte("bad"), 0600)
	l := OpenLocal(dir)
	k := core.SessionKey{Source: "A", ID: "same"}
	if l.SetTitle(k, "", "new") == nil {
		t.Fatal("sealed store accepted title")
	}
	os.WriteFile(file, []byte(`{"A\u0000same":{"title":"My label","draft":"KEEP","queue":["UNKNOWN"],"queueSending":true,"queueWait":true}}`), 0600)
	if err := l.RetryLoad(core.SessionKey{}, ""); err != nil {
		t.Fatal(err)
	}
	st := l.Get(k)
	if st.Title != "My label" || st.Draft != "KEEP" || !st.QueuePaused || !st.QueueSending || !st.QueueWait {
		t.Fatal("recovery changed alias or lost uncertainty")
	}
	if !reflect.DeepEqual(OpenLocal(dir).Get(k), st) {
		t.Fatal("recovery not persisted")
	}
}
