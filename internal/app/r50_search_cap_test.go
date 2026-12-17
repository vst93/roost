package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// R50: a capped result list has to say it is capped. The sidebar asks each
// source for at most searchLimit matches; a full batch is the only evidence
// that the list was cut off.
func TestACappedSearchSaysItIsCapped(t *testing.T) {
	a := newTest(t, func(w *fake.World) { w.CrowdHistory(20) })
	waitSessions(t, a)
	a.setSidebarQuery("needle")
	waitSidebarSearch(t, a)

	body := 0
	for _, h := range a.sidebarSearch.hits {
		if h.event != "" {
			body++
		}
	}
	if body != searchLimit {
		t.Fatalf("fixture is wrong: %d body hits, want exactly the limit %d", body, searchLimit)
	}
	if !a.sidebarSearch.capped {
		t.Fatal("a source returned the full request size and the app did not notice")
	}
	if !r14Has(r14Texts(t, a, 1240, 820), "Showing the first 60 matches. Narrow the query to see the rest.") {
		t.Error("the sidebar does not say the result list is capped")
	}
}

func TestAListBelowTheLimitClaimsNothing(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.setSidebarQuery("upload")
	waitSidebarSearch(t, a)
	body := 0
	for _, h := range a.sidebarSearch.hits {
		if h.event != "" {
			body++
		}
	}
	if body == 0 || body >= searchLimit {
		t.Fatalf("fixture is wrong: %d body hits", body)
	}
	if a.sidebarSearch.capped {
		t.Error("a short list was reported as capped")
	}
	for _, text := range r14Texts(t, a, 1240, 820) {
		if strings.Contains(text, "Narrow the query") || strings.Contains(text, "缩小查询范围") {
			t.Errorf("a short list shows the capped notice: %q", text)
		}
	}
}

func TestTheCapNoticeIsPerQuery(t *testing.T) {
	a := newTest(t, func(w *fake.World) { w.CrowdHistory(20) })
	waitSessions(t, a)
	a.setSidebarQuery("needle")
	waitSidebarSearch(t, a)
	if !a.sidebarSearch.capped {
		t.Fatal("the wide query was not capped")
	}
	a.setSidebarQuery("needle 3")
	waitSidebarSearch(t, a)
	if a.sidebarSearch.capped {
		t.Error("the narrow query inherited the previous query's cap notice")
	}
	for _, text := range r14Texts(t, a, 1240, 820) {
		if strings.Contains(text, "Narrow the query") {
			t.Errorf("stale cap notice after a narrow query: %q", text)
		}
	}
	a.setSidebarQuery("needle")
	waitSidebarSearch(t, a)
	if !a.sidebarSearch.capped {
		t.Error("the cap notice did not come back")
	}
}

func TestAFullBatchFromOneSourceIsEnough(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.sidebarNav.query = "needle"
	a.sidebarSearch.searching = true
	seq, cl := a.sidebarSearch.seq, a.client
	hits := make([]core.SearchHit, searchLimit)
	for i := range hits {
		hits[i] = core.SearchHit{Session: "demo\x00s4", Event: "e1", Snippet: "needle"}
	}
	a.appendSidebarSearch(cl, seq, client.SearchUpdate{Source: "demo", Completed: 1, Total: 1, Hits: hits})
	if !a.sidebarSearch.capped {
		t.Fatal("a full batch did not mark the list capped")
	}
	a.sidebarSearch.capped = false
	a.sidebarSearch.searching = true
	a.appendSidebarSearch(cl, seq, client.SearchUpdate{Source: "demo", Completed: 1, Total: 1, Hits: hits[:searchLimit-1]})
	if a.sidebarSearch.capped {
		t.Error("a batch one short of the limit was reported as capped")
	}
}

func TestCappedNoticeIsNotAFailure(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.sidebarNav.query = "needle"
	a.sidebarSearch.hits = []searchHit{{session: core.SessionKey{Source: "demo", ID: "s4"}, title: "Add dark mode to the settings page", snippet: "needle", event: "e1"}}
	a.sidebarSearch.capped = true
	a.refresh()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("Showing the first 60 matches. Narrow the query to see the rest.") {
		t.Fatal("capped result does not say so")
	}
	if tt.HasText(S("palette.failed")) {
		t.Fatal("capped result is reported as a failed search")
	}
}
