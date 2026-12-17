package app

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

func TestSidebarSearchAppendDedupeAndSelection(t *testing.T) {
	a := searchScopeTestApp(t)
	a.sidebarNav.query = "needle"
	a.sidebarSearch.searching = true
	a.sidebarSearch.choice = 0
	seq, cl := a.sidebarSearch.seq, a.client
	a.appendSidebarSearch(cl, seq, client.SearchUpdate{Source: "A", Completed: 1, Total: 2, Hits: []core.SearchHit{{Session: "A\x00recent", Event: "4", Snippet: "first"}}})
	if len(a.sidebarSearch.hits) != 1 || !a.sidebarSearch.searching || a.sidebarSearch.completed != 1 || a.sidebarSearch.total != 2 {
		t.Fatal("first source did not append while the other is pending")
	}
	a.appendSidebarSearch(cl, seq, client.SearchUpdate{Source: "B", Completed: 2, Total: 2, Hits: []core.SearchHit{{Session: "A\x00recent", Event: "4", Snippet: "duplicate"}, {Session: "B\x00recent", Event: "4", Snippet: "second"}}, Err: errors.New("source failed")})
	if len(a.sidebarSearch.hits) != 2 || a.sidebarSearch.err == nil || a.sidebarSearch.hits[1].session.Source != "B" {
		t.Fatal("incremental dedupe/partial failure")
	}
	if a.sidebarSearch.choice != 0 {
		t.Fatal("appending moved the keyboard selection")
	}
	a.finishSidebarSearch(cl, seq, nil)
	if a.sidebarSearch.searching || a.sidebarSearch.cancel != nil {
		t.Fatal("finish did not settle the search")
	}
	// A late callback from the finished query is ignored.
	a.appendSidebarSearch(cl, seq, client.SearchUpdate{Source: "A", Hits: []core.SearchHit{{Session: "A\x00recent", Event: "10"}}})
	if len(a.sidebarSearch.hits) != 2 {
		t.Fatal("late completion changed settled hits")
	}
}

func TestSidebarSearchFailureDoesNotLeakRawError(t *testing.T) {
	a := searchScopeTestApp(t)
	a.sidebarNav.query = "needle"
	a.sidebarSearch.err = errors.New("PRIVATE PROVIDER URL TOKEN")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "PRIVATE PROVIDER URL TOKEN") {
		t.Fatal("raw search failure leaked")
	}
	if !tt.HasText(S("palette.failed")) {
		t.Fatalf("missing safe failure guidance: %v", tt.Texts())
	}
	if _, ok := tt.Find(S("action.retry")); !ok {
		t.Fatal("failed search offers no retry")
	}
}

func TestSidebarSearchChoiceFollowsArrowKeys(t *testing.T) {
	log := &searchCallLog{}
	a := searchableScopeApp(t, log)
	a.setSidebarQuery("needle")
	waitSidebarSearch(t, a)
	a.drainPending()
	// Add a second metadata match so there are two selectable rows.
	a.sidebarNav.query = "recent"
	a.refresh()
	items := a.sidebarSearchResultItems()
	if len(items) != 2 {
		t.Fatalf("fixture results = %d, want 2", len(items))
	}
	before := a.sidebarSearch.choice
	a.moveSidebarSearchChoice(1)
	if a.sidebarSearch.choice == before {
		t.Fatal("down did not move the selection")
	}
	a.moveSidebarSearchChoice(-1)
	if a.sidebarSearch.choice != before {
		t.Fatal("up did not return the selection")
	}
	a.sidebarSearch.hits = []searchHit{{session: core.SessionKey{Source: "A", ID: "recent"}, title: "Recent conversation", snippet: "needle", event: "e1"}}
	a.sidebarNav.query = "needle"
	a.refresh()
	items = a.sidebarSearchResultItems()
	if len(items) != 1 || !items[0].searchChosen {
		t.Fatalf("chosen result missing: %+v", items)
	}
	_ = reflect.DeepEqual
}
