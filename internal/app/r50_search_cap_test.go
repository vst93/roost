package app

import (
	"strings"
	"testing"

	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// R50: a capped result list has to say it is capped.
//
// roost asks each source for at most searchLimit matches. When a source returns
// exactly that many, the list is almost certainly cut off — and until this round
// the panel showed sixty rows with nothing to suggest there were more. A person
// reading a list of sixty as "all of them" is the defect; it is the same shape as
// a silent truncation in a transcript, which this project already treats as a
// lie.

// waitSearchDone runs the queued UI callbacks until the remote search settles.
func waitSearchDone(t *testing.T, a *App) {
	t.Helper()
	for i := 0; i < 600; i++ {
		if !a.palette.searching {
			return
		}
		waitTickOf(a)
	}
	t.Fatal("the search never settled")
}

// TestACappedSearchSaysItIsCapped is G0. The fixture has more matches than the
// limit, so the source returns exactly searchLimit hits and the panel must say so.
func TestACappedSearchSaysItIsCapped(t *testing.T) {
	a := newTest(t, func(w *fake.World) { w.CrowdHistory(20) })
	waitSessions(t, a)
	a.openPalette()
	a.setPaletteScope("", false)
	a.searchAll("needle")
	waitSearchDone(t, a)

	body := 0
	for _, h := range a.palette.hits {
		if h.body {
			body++
		}
	}
	if body != searchLimit {
		t.Fatalf("fixture is wrong: %d body hits, want exactly the limit %d", body, searchLimit)
	}
	if !a.palette.capped {
		t.Fatal("a source returned the full request size and the app did not notice")
	}
	if !r14Has(r14Texts(t, a, 1240, 820), "Showing the first 60 matches. Narrow the query to see the rest.") {
		t.Error("the panel does not say the list is capped")
	}
}

// TestAListBelowTheLimitClaimsNothing is G1, the control: a query with fewer
// matches than the request size must not show the notice. Without this clause the
// G0 assertion would pass on a panel that always printed it.
func TestAListBelowTheLimitClaimsNothing(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openPalette()
	a.setPaletteScope("", false)
	// The demo's own transcript has a handful of matches; the point of this clause
	// is that they are far below the request size.
	a.searchAll("upload")
	waitSearchDone(t, a)

	body := 0
	for _, h := range a.palette.hits {
		if h.body {
			body++
		}
	}
	if body == 0 || body >= searchLimit {
		t.Fatalf("fixture is wrong: %d body hits", body)
	}
	if a.palette.capped {
		t.Error("a short list was reported as capped")
	}
	for _, text := range r14Texts(t, a, 1240, 820) {
		if strings.Contains(text, "Narrow the query") || strings.Contains(text, "缩小查询范围") {
			t.Errorf("a short list shows the capped notice: %q", text)
		}
	}
}

// TestTheCapNoticeIsPerQuery is G2: the notice belongs to the query that produced
// it. A capped search followed by a narrow one must not keep claiming there is
// more, and the count is the current query's, not the previous one's.
func TestTheCapNoticeIsPerQuery(t *testing.T) {
	a := newTest(t, func(w *fake.World) { w.CrowdHistory(20) })
	waitSessions(t, a)
	a.openPalette()
	a.setPaletteScope("", false)

	a.searchAll("needle")
	waitSearchDone(t, a)
	if !a.palette.capped {
		t.Fatal("the wide query was not capped")
	}

	// "needle 3" matches one message per session: six, well under the limit.
	a.searchAll("needle 3")
	waitSearchDone(t, a)
	if a.palette.capped {
		t.Error("the narrow query inherited the previous query's cap notice")
	}
	for _, text := range r14Texts(t, a, 1240, 820) {
		if strings.Contains(text, "Narrow the query") {
			t.Errorf("stale cap notice after a narrow query: %q", text)
		}
	}

	// And back again: the notice must return for a query that is capped.
	a.searchAll("needle")
	waitSearchDone(t, a)
	if !a.palette.capped {
		t.Error("the cap notice did not come back")
	}
}

// TestTheCapNoticeIsNotAStop is G3: "capped" and "stopped" are different states
// and the panel must not confuse them. A stop keeps what arrived and says so; a
// cap keeps what arrived and offers narrowing. Both must not claim the other.
func TestTheCapNoticeIsNotAStop(t *testing.T) {
	a := newTest(t, func(w *fake.World) { w.CrowdHistory(20) })
	waitSessions(t, a)
	a.openPalette()
	a.setPaletteScope("", false)
	a.searchAll("needle")
	waitSearchDone(t, a)
	a.stopPaletteSearch()

	if !a.palette.stopped {
		t.Fatal("stop did not take effect")
	}
	texts := r14Texts(t, a, 1240, 820)
	if !r14Has(texts, S("palette.stopped")) {
		t.Errorf("a stopped search does not say it stopped; texts = %q", texts)
	}
	for _, text := range texts {
		if strings.Contains(text, "Narrow the query") {
			t.Errorf("a stopped search shows the cap notice as well: %q", text)
		}
	}
}

// TestAFullBatchFromOneSourceIsEnough is G4 at the unit level: the evidence that a
// list was cut off arrives per source, and one source filling the request is
// enough. This is the clause the fake cannot show on its own, because its search
// is aggregate.
func TestAFullBatchFromOneSourceIsEnough(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openPalette()
	a.setPaletteScope("", false)
	a.palette.searching = true
	seq, cl := a.palette.seq, a.client

	hits := make([]core.SearchHit, searchLimit)
	for i := range hits {
		hits[i] = core.SearchHit{Session: "demo\x00s4", Event: "e1", Snippet: "needle"}
	}
	a.appendPaletteSearch(cl, seq, "", client.SearchUpdate{Source: "demo", Completed: 1, Total: 1, Hits: hits})
	if !a.palette.capped {
		t.Fatal("a full batch did not mark the list capped")
	}

	// One hit short of the request is not evidence of anything.
	a.palette.capped = false
	a.palette.searching = true
	a.appendPaletteSearch(cl, seq, "", client.SearchUpdate{Source: "demo", Completed: 1, Total: 1, Hits: hits[:searchLimit-1]})
	if a.palette.capped {
		t.Error("a batch one short of the limit was reported as capped")
	}
	_ = a
}
