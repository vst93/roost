package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestNormalizeTitleOneLineRule(t *testing.T) {
	if got, err := NormalizeTitle("  New name  "); err != nil || got != "New name" {
		t.Fatalf("trim = %q err=%v", got, err)
	}
	if got, err := NormalizeTitle(strings.Repeat("标", 64)); err != nil || got != strings.Repeat("标", 64) {
		t.Fatalf("64 chars rejected: %v", err)
	}
	for _, bad := range []string{strings.Repeat("标", 65), "a\nb", "a\tb", "a\x00b", "a\u2028b", string([]byte{0xff})} {
		if _, err := NormalizeTitle(bad); !errors.Is(err, ErrTitle) {
			t.Fatalf("invalid name accepted: %q err=%v", bad, err)
		}
	}
	if got, err := NormalizeTitle(""); err != nil || got != "" {
		t.Fatalf("empty = %q err=%v", got, err)
	}
}

// Files written by older versions still carry a local title; loading one must
// keep accepting it rather than sealing the store, while nothing in the window
// shows it any more.
func TestLegacyLocalTitleStillLoads(t *testing.T) {
	dir := t.TempDir()
	k := core.SessionKey{Source: "A", ID: "same"}
	os.WriteFile(filepath.Join(dir, "local.json"), []byte(`{"A\u0000same":{"title":"Old local name","draft":"KEEP"}}`), 0600)
	l := OpenLocal(dir)
	if l.Err() != nil {
		t.Fatalf("legacy file sealed: %v", l.Err())
	}
	if st := l.Get(k); st.Title != "Old local name" || st.Draft != "KEEP" {
		t.Fatalf("legacy state = %+v", st)
	}
	if err := l.Update(k, func(s *SessionLocal) { s.Pinned = true }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(OpenLocal(dir).Get(k).Pinned, true) {
		t.Fatal("update not persisted")
	}
}

func TestLegacyLocalTitleMalformedLoadSealsOriginal(t *testing.T) {
	for _, raw := range []string{`{"A\u0000same":{"title":null}}`, `{"A\u0000same":{"title":"a\nb"}}`, `{"A\u0000same":{"title":" padded "}}`, `{"A\u0000same":{"title":"one","Title":"two"}}`} {
		dir := t.TempDir()
		p := filepath.Join(dir, "local.json")
		os.WriteFile(p, []byte(raw), 0600)
		l := OpenLocal(dir)
		if l.Err() == nil || l.Update(core.SessionKey{Source: "A", ID: "same"}, func(s *SessionLocal) { s.Pinned = true }) == nil {
			t.Fatal("bad title unsealed state")
		}
		data, _ := os.ReadFile(p)
		if string(data) != raw {
			t.Fatal("corruption overwritten")
		}
	}
}

func TestRecoveryRetainsStateAndSealsSending(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "local.json")
	os.WriteFile(file, []byte("bad"), 0600)
	l := OpenLocal(dir)
	k := core.SessionKey{Source: "A", ID: "same"}
	if l.Update(k, func(s *SessionLocal) { s.Pinned = true }) == nil {
		t.Fatal("sealed store accepted write")
	}
	os.WriteFile(file, []byte(`{"A\u0000same":{"title":"My label","draft":"KEEP","queue":["UNKNOWN"],"queueSending":true,"queueWait":true}}`), 0600)
	if err := l.RetryLoad(core.SessionKey{}, ""); err != nil {
		t.Fatal(err)
	}
	st := l.Get(k)
	if st.Title != "My label" || st.Draft != "KEEP" || !st.QueuePaused || !st.QueueSending || !st.QueueWait {
		t.Fatal("recovery changed state or lost uncertainty")
	}
	if !reflect.DeepEqual(OpenLocal(dir).Get(k), st) {
		t.Fatal("recovery not persisted")
	}
}
