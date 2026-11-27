package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestLocalUnreadableBlocksEveryWrite(t *testing.T) {
	for _, raw := range []string{
		`broken private draft`, `null`, `[]`, `{} {}`, `{"A\u0000same":null}`,
		`{"A\u0000same":{"queuePaused":true,"queuePaused":false}}`,
		`{"A\u0000same":{"queuePaused":true,"QueuePaused":false}}`,
		`{"A\u0000same":{"queuePaused":null}}`, `{"A\u0000same":{"queue":[""]}}`,
		`{"A\u0000same":{},"A\u0000same":{}}`, `{"same":{}}`,
		`{"A\u0000same":{"futureDeliveryState":true}}`,
	} {
		t.Run(raw, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "local.json")
			os.WriteFile(p, []byte(raw), 0600)
			l := OpenLocal(dir)
			if l.Err() == nil {
				t.Fatal("invalid state accepted")
			}
			called := false
			k := core.SessionKey{Source: "A", ID: "same"}
			if l.Update(k, func(s *SessionLocal) { called = true; s.Draft = "replacement" }) == nil || called {
				t.Fatal("callback/write ran despite seal")
			}
			if l.Forget(k) == nil {
				t.Fatal("forget allowed")
			}
			if l.RetryLoad(k, "") == nil {
				t.Fatal("invalid retry accepted")
			}
			data, _ := os.ReadFile(p)
			if string(data) != raw {
				t.Fatal("original file changed")
			}
			if len(l.All()) != 0 {
				t.Fatal("partial state published")
			}
		})
	}
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "local.json"), 0700)
	l := OpenLocal(dir)
	if !errors.Is(l.Err(), ErrLocalUnreadable) {
		t.Fatal("directory treated as fresh state")
	}
	os.Remove(l.Path())
	if l.RetryLoad(core.SessionKey{}, "") == nil {
		t.Fatal("missing file silently reset")
	}
	if l.Err() == nil {
		t.Fatal("failure cleared seal")
	}
}
func TestLocalRecoveryPausesQueuesAndPreservesBothDrafts(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "local.json")
	os.WriteFile(p, []byte("broken"), 0600)
	l := OpenLocal(dir)
	a := core.SessionKey{Source: "A", ID: "same"}
	b := core.SessionKey{Source: "B", ID: "same"}
	repaired := map[string]SessionLocal{key(a): {Draft: "SAVED A", Queue: []string{"UNCERTAIN A"}, QueueSending: true, QueueWait: true, Pinned: true}, key(b): {Draft: "SAVED B", Queue: []string{"HELD B"}}}
	data, _ := json.Marshal(repaired)
	os.WriteFile(p, data, 0600)
	if !errors.Is(l.RetryLoad(a, "CURRENT UNSAVED"), ErrLocalDraftConflict) {
		t.Fatal("conflict lost")
	}
	after, _ := os.ReadFile(p)
	if !reflect.DeepEqual(data, after) || l.Err() == nil {
		t.Fatal("conflict modified file or published state")
	}
	if err := l.RetryLoad(a, ""); err != nil {
		t.Fatal(err)
	}
	if l.Err() != nil {
		t.Fatal("successful retry still sealed")
	}
	x, y := l.Get(a), l.Get(b)
	if x.Draft != "SAVED A" || y.Draft != "SAVED B" || !x.QueuePaused || !y.QueuePaused || !x.QueueSending || !x.QueueWait || !x.Pinned {
		t.Fatal("state lost during pause")
	}
	if !reflect.DeepEqual(l.All(), OpenLocal(dir).All()) {
		t.Fatal("paused state not durable")
	}
	// No healthy-store reload may replace state while a send is in flight.
	os.WriteFile(p, []byte("external edit"), 0600)
	before := l.All()
	if l.RetryLoad(a, "different") != nil || !reflect.DeepEqual(l.All(), before) {
		t.Fatal("healthy store reloaded")
	}
}
func TestLocalRecoveryMergesOnlyNonconflictingDraft(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "local.json")
	os.WriteFile(p, []byte("broken"), 0600)
	l := OpenLocal(dir)
	os.WriteFile(p, []byte(`{"B\u0000same":{"draft":"OTHER"}}`), 0600)
	a := core.SessionKey{Source: "A", ID: "same"}
	text := "  draft\n  indentation\n\n"
	if err := l.RetryLoad(a, text); err != nil {
		t.Fatal(err)
	}
	if l.Get(a).Draft != text || l.Get(core.SessionKey{Source: "B", ID: "same"}).Draft != "OTHER" {
		t.Fatal("draft crossed source")
	}
}

func TestLocalRecoveryPauseSaveFailureAndLegacyMigration(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "local.json")
	os.WriteFile(p, []byte("broken"), 0600)
	l := OpenLocal(dir)
	raw := `{"A\u0000same":{"draft":"LEGACY FAILED","failed":"LEGACY FAILED","failErr":"fixture failure"},"B\u0000same":{"draft":"DIFFERENT","failed":"OLD FAILED","queue":["LATER"]}}`
	os.WriteFile(p, []byte(raw), 0600)
	if os.Geteuid() != 0 {
		os.Chmod(dir, 0500)
		err := l.RetryLoad(core.SessionKey{}, "")
		os.Chmod(dir, 0700)
		if err == nil || l.Err() == nil || len(l.All()) != 0 {
			t.Fatal("failed pause write published state")
		}
		data, _ := os.ReadFile(p)
		if string(data) != raw {
			t.Fatal("failed pause write changed file")
		}
	}
	if err := l.RetryLoad(core.SessionKey{}, ""); err != nil {
		t.Fatal(err)
	}
	a, b := l.Get(core.SessionKey{Source: "A", ID: "same"}), l.Get(core.SessionKey{Source: "B", ID: "same"})
	if a.Draft != "" || !reflect.DeepEqual(a.Queue, []string{"LEGACY FAILED"}) || !a.QueuePaused {
		t.Fatal("legacy same draft migration changed")
	}
	if b.Draft != "DIFFERENT" || !reflect.DeepEqual(b.Queue, []string{"OLD FAILED", "LATER"}) || !b.QueuePaused {
		t.Fatal("legacy different draft lost")
	}
}
