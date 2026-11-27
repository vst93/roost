package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func TestBookmarksIsolationRestartAndRemoval(t *testing.T) {
	dir := t.TempDir()
	b := OpenBookmarks(dir)
	keys := []core.SessionKey{{Source: "A", ID: "same"}, {Source: "B", ID: "same"}, {Source: "A", ID: "other"}}
	at := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	for _, k := range keys {
		if err := b.Set(Bookmark{Key: k, Event: "4", Excerpt: "identical text", SavedAt: at}, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Set(Bookmark{Key: keys[0], Event: "4", Excerpt: "changed text", SavedAt: at.Add(time.Hour)}, true); err != nil {
		t.Fatal(err)
	}
	copy := b.For(keys[0])
	copy[0].Event = "wrong"
	for _, k := range keys {
		if !b.Has(k, "4") || len(b.For(k)) != 1 {
			t.Fatal("identity or snapshot alias")
		}
	}
	b = OpenBookmarks(dir)
	if b.Err() != nil || b.For(keys[0])[0].Excerpt != "identical text" || !b.For(keys[0])[0].SavedAt.Equal(at) {
		t.Fatal("duplicate/restart changed bookmark")
	}
	if err := b.Set(Bookmark{Key: keys[0], Event: "4"}, false); err != nil {
		t.Fatal(err)
	}
	if b.Has(keys[0], "4") || !b.Has(keys[1], "4") || !b.Has(keys[2], "4") {
		t.Fatal("remove crossed target")
	}
	if OpenBookmarks(dir).Has(keys[0], "4") {
		t.Fatal("remove not persisted")
	}
}
func TestBookmarksFailedWriteAndCorruptionPreserved(t *testing.T) {
	dir := t.TempDir()
	b := OpenBookmarks(dir)
	k := core.SessionKey{Source: "A", ID: "same"}
	one := Bookmark{Key: k, Event: "1"}
	if err := b.Set(one, true); err != nil {
		t.Fatal(err)
	}
	before := b.For(k)
	path := filepath.Join(dir, "bookmarks.json")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if b.Set(Bookmark{Key: k, Event: "2"}, true) == nil || b.Set(one, false) == nil {
		t.Fatal("write failure reported success")
	}
	if !reflect.DeepEqual(before, b.For(k)) {
		t.Fatal("failed write changed memory")
	}
	for _, raw := range []string{"broken json", `[{"session":{"Source":"A","ID":"same"},"event":"1"},{"session":{"Source":"A","ID":"same"},"event":"1"}]`, `[{"event":"1"}]`} {
		d := t.TempDir()
		f := filepath.Join(d, "bookmarks.json")
		os.WriteFile(f, []byte(raw), 0600)
		bad := OpenBookmarks(d)
		if bad.Err() == nil || bad.Set(one, true) == nil {
			t.Fatal("corrupt file accepted")
		}
		data, _ := os.ReadFile(f)
		if string(data) != raw {
			t.Fatal("corrupt file overwritten")
		}
	}
}

func TestBookmarksAllSnapshotIncludesUnavailable(t *testing.T) {
	b := OpenBookmarks(t.TempDir())
	for _, k := range []core.SessionKey{{Source: "A", ID: "same"}, {Source: "removed", ID: "old"}} {
		if err := b.Set(Bookmark{Key: k, Event: "4", Excerpt: "saved label"}, true); err != nil {
			t.Fatal(err)
		}
	}
	all := b.All()
	if len(all) != 2 {
		t.Fatal("inventory excluded unavailable reference")
	}
	all[0].Key.Source = "changed"
	all[1].Excerpt = "changed"
	if b.All()[0].Key.Source != "A" || b.All()[1].Excerpt != "saved label" {
		t.Fatal("snapshot aliases store")
	}
}
