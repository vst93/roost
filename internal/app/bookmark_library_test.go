package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func TestBookmarkLibraryInventoryFilterAndNoReads(t *testing.T) {
	a := searchScopeTestApp(t)
	at := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	keys := []core.SessionKey{{Source: "A", ID: "recent"}, {Source: "B", ID: "recent"}, {Source: "disabled", ID: "recent"}, {Source: "removed", ID: "missing"}}
	for i, k := range keys {
		if err := a.localBookmarks().Set(store.Bookmark{Key: k, Event: "4", Excerpt: "SAVED LABEL", SavedAt: at.Add(time.Duration(i) * time.Hour)}, true); err != nil {
			t.Fatal(err)
		}
	}
	before := a.local.All()
	a.openBookmarkLibrary()
	if a.hasSel || a.loading || !a.bookmarkPanel.all || len(a.savedBookmarks("")) != 4 {
		t.Fatal("inventory opened/fetched runtime or omitted refs")
	}
	if got := a.savedBookmarks("  removed  "); len(got) != 1 || got[0].Key != keys[3] {
		t.Fatal("unavailable hidden")
	}
	if got := a.savedBookmarks("same name"); len(got) != 3 || got[0].Key != keys[2] {
		t.Fatal("source name/newest first filter", got)
	}
	if len(a.savedBookmarks("SAVED LABEL")) != 4 || len(a.savedBookmarks("nonexistent")) != 0 {
		t.Fatal("label filter")
	}
	b := a.savedBookmarks("removed")[0]
	a.inspectSavedBookmark(a.bookmarkPanel, b)
	d := a.bookmarkPanel
	a.openBookmarkConversation(d)
	if a.hasSel || d.notice != "bookmarks.unlisted" || a.loading {
		t.Fatal("missing source opened or queued late action")
	}
	a.send()
	if !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("inventory leaked mutation")
	}
	a.closeBookmarks()
	a.openBookmarkConversation(d)
	a.inspectSavedBookmark(d, b)
	if a.bookmarkPanel != nil || a.hasSel {
		t.Fatal("stale panel reopened")
	}
}
func TestBookmarkLibraryOpenProtectsDraftAndRequiresNewGo(t *testing.T) {
	a := navigationTestApp(t)
	cfg := a.settings.Get()
	for _, conn := range a.client.Conns() {
		cfg.Sources = append(cfg.Sources, conn.Source)
	}
	if err := a.settings.Save(cfg); err != nil {
		t.Fatal(err)
	}
	// Exercise open's state changes synchronously; native observation covers
	// the actual async load. Do not race headless update with synthetic snapshots.
	ctx, cancel := context.WithCancel(a.ctx)
	a.ctx = ctx
	cancel()
	first := core.SessionKey{Source: "A", ID: "recent"}
	target := core.SessionKey{Source: "B", ID: "recent"}
	a.selected, a.hasSel = first, true
	a.composer = "UNSAVED A"
	if err := a.local.Update(first, func(s *store.SessionLocal) {
		s.Draft = "OLD A"
		s.Queue = []string{"UNKNOWN"}
		s.QueuePaused = true
		s.QueueSending = true
		s.QueueWait = true
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.local.Update(target, func(s *store.SessionLocal) { s.Draft = "TARGET B" }); err != nil {
		t.Fatal(err)
	}
	b := store.Bookmark{Key: target, Event: "4", Excerpt: "unrelated label"}
	if err := a.localBookmarks().Set(b, true); err != nil {
		t.Fatal(err)
	}
	a.openBookmarkLibrary()
	a.inspectSavedBookmark(a.bookmarkPanel, b)
	d := a.bookmarkPanel
	f := a.local.Path()
	os.Rename(f, f+".bak")
	os.Mkdir(f, 0700)
	a.openBookmarkConversation(d)
	if a.selected != first || a.composer != "UNSAVED A" || d.notice != "drafts.switchFailed" || a.bookmarkPanel != d {
		t.Fatal("failed save replaced editor or lost panel")
	}
	os.Remove(f)
	os.Rename(f+".bak", f)
	a.openBookmarkConversation(d)
	if a.selected != target || a.composer != "TARGET B" || a.bookmarkPanel != d || a.bookmarkID != "" || a.findTarget != nil || a.local.Get(first).Draft != "UNSAVED A" {
		t.Fatal("open lost data or installed jump")
	}
	// No wait-based navigation: a snapshot becoming available does not execute Go.
	a.loading = false
	a.loadErr = nil
	a.transcript = []core.Event{{ID: "7", Kind: core.EventMessage, Text: b.Excerpt}}
	a.goBookmark(d, "4")
	if d.notice != "bookmarks.missing" || a.bookmarkID != "" {
		t.Fatal("label guessed message")
	}
	a.transcript = []core.Event{{ID: "4", Kind: core.EventMessage, Text: "authoritative new text"}}
	if a.bookmarkID != "" {
		t.Fatal("arrival located automatically")
	}
	a.goBookmark(d, "4")
	if a.bookmarkID != "4" || a.bookmarkPanel != nil {
		t.Fatal("fresh Go failed")
	}
	st := a.local.Get(first)
	if !st.QueuePaused || !st.QueueSending || !st.QueueWait || len(st.Queue) != 1 {
		t.Fatal("open changed unknown queue")
	}
}
func TestBookmarkLibraryRemovalFailureAndClosedOwner(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	aBook := store.Bookmark{Key: core.SessionKey{Source: "A", ID: "same"}, Event: "4"}
	bBook := store.Bookmark{Key: core.SessionKey{Source: "B", ID: "same"}, Event: "4"}
	for _, b := range []store.Bookmark{aBook, bBook} {
		if err := a.localBookmarks().Set(b, true); err != nil {
			t.Fatal(err)
		}
	}
	a.openBookmarkLibrary()
	a.inspectSavedBookmark(a.bookmarkPanel, aBook)
	d := a.bookmarkPanel
	a.removeSavedBookmark(d, aBook)
	if !a.localBookmarks().Has(aBook.Key, "4") {
		t.Fatal("detail removed without confirm")
	}
	f := filepath.Join(filepath.Dir(a.settings.Path()), "bookmarks.json")
	os.Rename(f, f+".bak")
	os.Mkdir(f, 0700)
	d.remove = true
	a.removeSavedBookmark(d, aBook)
	if !a.localBookmarks().Has(aBook.Key, "4") || d.notice != "bookmarks.saveFailed" || !d.remove {
		t.Fatal("failed remove claimed success")
	}
	os.Remove(f)
	os.Rename(f+".bak", f)
	d.all = true
	a.removeSavedBookmark(d, aBook)
	if !a.localBookmarks().Has(aBook.Key, "4") {
		t.Fatal("old detail removed from library mode")
	}
	a.openBookmarkLibrary()
	a.removeSavedBookmark(d, aBook)
	if !a.localBookmarks().Has(aBook.Key, "4") {
		t.Fatal("closed owner removed")
	}
	a.inspectSavedBookmark(a.bookmarkPanel, aBook)
	a.bookmarkPanel.remove = true
	a.removeSavedBookmark(a.bookmarkPanel, aBook)
	if a.localBookmarks().Has(aBook.Key, "4") || !a.localBookmarks().Has(bBook.Key, "4") || !a.bookmarkPanel.all {
		t.Fatal("cross-source remove or missing return")
	}
}
func TestBookmarkLibraryUnreadableNotEmpty(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	dir := filepath.Dir(a.settings.Path())
	os.WriteFile(filepath.Join(dir, "bookmarks.json"), []byte("PRIVATE BROKEN LABEL"), 0600)
	a.openBookmarks() // no selection opens inventory, including empty/offline installations
	if a.bookmarkPanel == nil || !a.bookmarkPanel.all {
		t.Fatal("missing global path")
	}
	tt := ui.NewTester(a.bookmarksView, 520, 460)
	tt.Frame()
	if !tt.HasText(S("bookmarks.loadFailed")) || tt.HasText(S("bookmarks.libraryEmpty")) || tt.HasText("PRIVATE BROKEN LABEL") {
		t.Fatal("unreadable rendered as empty or leaked raw file")
	}
}
