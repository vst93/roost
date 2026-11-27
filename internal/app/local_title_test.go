package app

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

func TestLocalTitleDisplayFilterAndOriginalRuntime(t *testing.T) {
	a := searchScopeTestApp(t)
	k := core.SessionKey{Source: "A", ID: "recent"}
	b := core.SessionKey{Source: "B", ID: "recent"}
	original, _ := a.client.Session(k)
	for _, key := range []core.SessionKey{k, b} {
		a.local.Update(key, func(s *store.SessionLocal) {
			s.Draft = "KEEP"
			s.Queue = []string{"UNKNOWN"}
			s.QueuePaused = true
			s.QueueSending = true
			s.QueueWait = true
		})
	}
	before := a.client.Sessions()
	a.openLocalTitle(k)
	p := a.titlePanel
	p.text = "  Review launch  "
	a.saveLocalTitle(p)
	if a.titlePanel != nil || a.titleForKey(k) != "Review launch" || a.titleForKey(b) == "Review launch" {
		t.Fatal("display/source isolation")
	}
	if !reflect.DeepEqual(before, a.client.Sessions()) || view.Title(original) == "Review launch" {
		t.Fatal("changed runtime model")
	}
	a.sidebarNav.query = "Review launch"
	groups := a.filteredGroups()
	count := 0
	for _, g := range groups {
		for _, row := range g.Rows {
			count++
			if row.Title != "Review launch" || row.Session.Key() != k {
				t.Fatal("row identity/title")
			}
		}
	}
	if count != 1 {
		t.Fatal("sidebar alias filter")
	}
	a.sidebarNav.query = original.Title
	if count := len(a.filteredGroups()[0].Rows); count != 2 {
		t.Fatal("original title no longer searchable", count)
	} // unknown queues belong to Needs
	a.openPalette()
	a.palette.query = "review launch"
	a.setPaletteScope("", true)
	if len(a.palette.hits) != 1 || a.palette.hits[0].session != k || a.palette.hits[0].title != "Review launch" {
		t.Fatal("metadata alias filter")
	}
	a.closePalette()
	if d := a.localDrafts("review launch"); len(d) != 1 || d[0].key != k {
		t.Fatal("draft alias")
	}
	if q := a.localQueues("review launch"); len(q) != 1 || q[0].key != k {
		t.Fatal("queue alias")
	}
	a.localBookmarks().Set(store.Bookmark{Key: k, Event: "4", Excerpt: "label"}, true)
	if got := a.savedBookmarks("review launch"); len(got) != 1 || got[0].Key != k {
		t.Fatal("bookmark alias filter")
	}
	a.openGroupManager(k)
	if a.groupManager.title != "Review launch" {
		t.Fatal("group alias")
	}
	a.closeGroupManager()
	a.openLocalTitle(k)
	p = a.titlePanel
	p.text = ""
	a.saveLocalTitle(p)
	if a.titleForKey(k) != view.Title(original) {
		t.Fatal("reset did not restore runtime title")
	}
}
func TestLocalTitleFailedSaveStaleAndNoSubmission(t *testing.T) {
	a := searchScopeTestApp(t)
	k := core.SessionKey{Source: "A", ID: "recent"}
	a.selected, a.hasSel = k, true
	a.composer = "UNSAVED EDITOR"
	a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = "OLD"
		s.Queue = []string{"UNCERTAIN"}
		s.QueueSending = true
		s.QueuePaused = true
		s.QueueWait = true
	})
	before := a.local.All()
	a.openLocalTitle(k)
	p := a.titlePanel
	p.text = "WORK LABEL"
	a.send()
	a.navigateConversation(-1)
	if a.composer != "UNSAVED EDITOR" || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("title modal leaked composer action")
	}
	f := a.local.Path()
	os.Rename(f, f+".bak")
	os.Mkdir(f, 0700)
	a.saveLocalTitle(p)
	if p.notice != "localTitle.saveFailed" || a.titlePanel != p || !reflect.DeepEqual(before, a.local.All()) {
		t.Fatal("failed save changed state")
	}
	os.Remove(f)
	os.Rename(f+".bak", f)
	a.local.SetTitle(k, "", "NEWER")
	a.saveLocalTitle(p)
	if !p.stale || p.notice != "localTitle.changed" || a.local.Get(k).Title != "NEWER" {
		t.Fatal("stale edit overwrote title")
	}
	a.local.SetTitle(k, "NEWER", "")
	a.saveLocalTitle(p)
	if a.local.Get(k).Title != "" {
		t.Fatal("observed stale intent resurrected")
	}
	a.closeLocalTitle()
	a.saveLocalTitle(p)
	if a.local.Get(k).Title != "" {
		t.Fatal("closed intent changed title")
	}
	a.openLocalTitle(k)
	a.titlePanel.text = strings.Repeat("界", 65)
	a.saveLocalTitle(a.titlePanel)
	if a.titlePanel.notice != "localTitle.invalid" {
		t.Fatal("missing validation")
	}
}
func TestLocalTitleLocalMissingTargetAndModalKeys(t *testing.T) {
	a := searchScopeTestApp(t)
	k := core.SessionKey{Source: "gone", ID: "same"}
	a.local.SetTitle(k, "", "Saved label for missing source")
	if a.titleForKey(k) != "Saved label for missing source" {
		t.Fatal("missing label unavailable")
	}
	a.openLocalTitle(k)
	if a.titlePanel != nil {
		t.Fatal("invented runtime selection")
	}
	key := core.SessionKey{Source: "A", ID: "recent"}
	a.openLocalTitle(key)
	tt := ui.NewTester(func(c *ui.Context) { a.shortcuts(c); a.localTitleView(c) }, 520, 460)
	tt.Frame()
	p := a.titlePanel
	p.text = "NO SUBMIT"
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyEnter)
	tt.Frame()
	if a.local.Get(key).Title != "" || a.titlePanel != p {
		t.Fatal("input Enter saved/submitted implicitly")
	}
	tt.Key(0, ui.KeyF1)
	tt.Frame()
	if a.shortcutPanel != nil {
		t.Fatal("stacked guide")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.titlePanel != nil {
		t.Fatal("Escape did not close")
	}
}
