package app

import (
	"errors"
	"reflect"
	"testing"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func TestBookmarkRequiresRealLoadedUniqueMessageID(t *testing.T) {
	for _, kind := range []core.SourceKind{core.KindHermes, core.KindHerdrTUI, core.KindHerdrCore, core.KindCodex, core.KindClaude} {
		for _, id := range []string{"", "0", "-1", "01", "l4", "screen-pane", "4-r", "4-t0", "4"} {
			if bookmarkable(kind, core.Event{ID: id, Kind: core.EventMessage}) != (kind == core.KindHermes && id == "4") {
				t.Fatal(kind, id)
			}
		}
	}
	if bookmarkable(core.KindHermes, core.Event{ID: "4", Kind: core.EventMessage, Streaming: true}) {
		t.Fatal("a streaming preview was accepted")
	}
	// R29: a tool row is a stored row with its own number, so it is bookmarkable;
	// the derived IDs ("4-r", "4-t0") stay refused above, and so do kinds that
	// only ever appear under a derived ID.
	if !bookmarkable(core.KindHermes, core.Event{ID: "4", Kind: core.EventTool}) {
		t.Error("a Hermes tool row with a real row ID was refused")
	}
	if bookmarkable(core.KindHermes, core.Event{ID: "4", Kind: core.EventThinking}) ||
		bookmarkable(core.KindHermes, core.Event{ID: "4", Kind: core.EventNotice}) {
		t.Error("a row kind that has no stable ID of its own was accepted")
	}
	if bookmarkIndex([]core.Event{{ID: "4"}, {ID: "4"}}, "4") != -1 {
		t.Fatal("ambiguous ID accepted")
	}
	if bookmarkIndex([]core.Event{{ID: "7", Text: "same text"}}, "4") != -1 {
		t.Fatal("missing ID guessed")
	}
}
func TestBookmarkNavigationIsolationAndNoDeferredJump(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	cfg := a.settings.Get()
	cfg.Sources = []core.Source{{ID: "A", Kind: core.KindHermes}, {ID: "B", Kind: core.KindHermes}}
	if err := a.settings.Save(cfg); err != nil {
		t.Fatal(err)
	}
	k := core.SessionKey{Source: "A", ID: "same"}
	other := core.SessionKey{Source: "B", ID: "same"}
	a.selected, a.hasSel = k, true
	a.composer = "KEEP DRAFT"
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = a.composer
		s.Queue = []string{"UNCERTAIN"}
		s.QueueSending = true
		s.QueuePaused = true
	})
	before := a.local.All()
	a.transcript = []core.Event{{ID: "4", Kind: core.EventMessage, Text: "same text"}, {ID: "7", Kind: core.EventMessage, Text: "same text"}}
	a.preview = &core.Event{ID: "8", Kind: core.EventMessage, Text: "live only"}
	a.toggleBookmark(k, "8")
	if a.localBookmarks().Has(k, "8") {
		t.Fatal("preview saved")
	}
	a.toggleBookmark(k, "4")
	if !a.localBookmarks().Has(k, "4") || a.localBookmarks().Has(other, "4") {
		t.Fatal("source isolation")
	}
	a.openBookmarks()
	d := a.bookmarkPanel
	a.send()
	a.loading = true
	a.goBookmark(d, "4")
	if d.notice != "bookmarks.notLoaded" || a.bookmarkID != "" {
		t.Fatal("loading installed jump")
	}
	a.loading = false
	a.transcript = []core.Event{{ID: "7", Kind: core.EventMessage, Text: "same text"}}
	a.goBookmark(d, "4")
	if d.notice != "bookmarks.missing" || a.bookmarkID != "" {
		t.Fatal("text fallback used")
	}
	a.transcript = nil
	a.loadErr = errors.New("fixture failure")
	a.goBookmark(d, "4")
	if d.notice != "bookmarks.historyFailed" {
		t.Fatal("failed read not explained")
	}
	a.loadErr = nil
	a.transcript = []core.Event{{ID: "7", Kind: core.EventMessage, Text: "same text"}, {ID: "4", Kind: core.EventMessage, Text: "changed authoritative text"}}
	// Closing then late completion cannot act on an old panel pointer.
	a.closeBookmarks()
	a.goBookmark(d, "4")
	if a.bookmarkID != "" {
		t.Fatal("closed panel jumped")
	}
	a.openBookmarks()
	a.goBookmark(a.bookmarkPanel, "4")
	if a.bookmarkID != "4" || a.following || a.bookmarkPanel != nil {
		t.Fatal("exact ID not located")
	}
	a.selected = other
	a.openBookmarks()
	a.goBookmark(a.bookmarkPanel, "4")
	if a.bookmarkPanel == nil {
		t.Fatal("other source used bookmark")
	}
	if a.composer != "KEEP DRAFT" || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("bookmark changed draft/queue")
	}
}
