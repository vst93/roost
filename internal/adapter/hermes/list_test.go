package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vst93/roost/internal/core"
)

// listingServer is a `/api/sessions` that behaves like the dashboard route: it
// honours `exclude_sources`, back-fills pinned rows past the window, pages by
// `limit`/`offset`, and reports a `total` for the filtered set.
//
// The three states a real gateway can be in are all reachable from here: a
// server that applies the filter, one that predates the parameter and ignores
// it, and one whose set is larger than a single page.
type listingServer struct {
	rows          []map[string]any
	ignoreFilter  bool
	ignoreTotal   bool
	requests      atomic.Int32
	lastQuery     atomic.Value // url.Values
	pageSizeLimit int
}

func (s *listingServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.requests.Add(1)
	q := r.URL.Query()
	s.lastQuery.Store(q)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if s.pageSizeLimit > 0 && limit > s.pageSizeLimit {
		limit = s.pageSizeLimit
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	excluded := map[string]bool{}
	if !s.ignoreFilter {
		for _, src := range strings.Split(q.Get("exclude_sources"), ",") {
			if src = strings.TrimSpace(src); src != "" {
				excluded[src] = true
			}
		}
	}
	var matching []map[string]any
	for _, row := range s.rows {
		if src, _ := row["source"].(string); excluded[src] {
			continue
		}
		matching = append(matching, row)
	}
	total := len(matching)
	if s.ignoreTotal {
		total = len(s.rows)
	}
	// Pinned rows come first and are not counted against the window, which is
	// what the route documents ("back-filled pins arrive PAST the limit").
	var pinned, windowed []map[string]any
	for _, row := range matching {
		if p, _ := row["pinned"].(bool); p {
			pinned = append(pinned, row)
		} else {
			windowed = append(windowed, row)
		}
	}
	start := min(offset, len(windowed))
	end := min(start+limit, len(windowed))
	page := append(append([]map[string]any{}, pinned...), windowed[start:end]...)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"sessions": page,
		"total":    total,
		"limit":    limit,
		"offset":   offset,
	})
}

func listingRows(specs ...struct {
	id, source, title string
	pinned            bool
}) []map[string]any {
	out := make([]map[string]any, 0, len(specs))
	for i, s := range specs {
		out = append(out, map[string]any{
			"id": s.id, "source": s.source, "title": s.title,
			"message_count": 2, "last_active": 1700000000 - float64(i),
			"pinned": s.pinned,
		})
	}
	return out
}

type rowSpec = struct {
	id, source, title string
	pinned            bool
}

// The bug this fixes: the service holds 100 automated runs and 3 conversations,
// roost asked for one unfiltered page of 100, then hid 97 of them. The sidebar
// said "100" and showed three.
//
// The fix is to ask for the conversations: the filter is the service's, and the
// count is the number of rows that came back.
func TestListAsksForConversationsRatherThanFilteringThemOut(t *testing.T) {
	var specs []rowSpec
	for i := 0; i < 100; i++ {
		specs = append(specs, rowSpec{id: "run" + strconv.Itoa(i), source: core.OriginCron, title: "scheduled run"})
	}
	specs = append(specs,
		rowSpec{id: "c1", source: core.OriginGUI, title: "Set the project to public"},
		rowSpec{id: "c2", source: core.OriginGUI, title: "What day is it"},
		rowSpec{id: "c3", source: core.OriginGUI, title: "Pull vst93/v"},
	)
	srv := &listingServer{rows: listingRows(specs...)}
	server := httptest.NewServer(srv)
	defer server.Close()

	a := New(Config{BaseURL: server.URL, SourceID: "src"})
	sessions, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 3 {
		t.Fatalf("sessions = %d, want the 3 conversations", len(sessions))
	}
	if got := a.ListTotal(); got != 3 {
		t.Errorf("ListTotal = %d, want 3: the count must describe the conversations, not the runs", got)
	}
	for _, s := range sessions {
		if !s.StartedByPerson() {
			t.Errorf("%s is an automated run", s.Title)
		}
	}
	// The filter is asked of the service, not applied afterwards: that is what
	// makes the page hold three conversations instead of 100 runs.
	q := srv.lastQuery.Load().(url.Values)
	if got := q["exclude_sources"]; len(got) == 0 {
		t.Fatal("the request did not ask the service to leave automated runs out")
	} else {
		for _, want := range []string{core.OriginCron, core.OriginTool, core.OriginSubagent, core.OriginKanban} {
			if !strings.Contains(got[0], want) {
				t.Errorf("exclude_sources = %q, missing %q", got[0], want)
			}
		}
	}
}

// A set larger than one page is read to the end: a source with 250 conversations
// must list 250, not the first 100.
func TestListReadsEveryPage(t *testing.T) {
	var specs []rowSpec
	for i := 0; i < 250; i++ {
		specs = append(specs, rowSpec{id: "c" + strconv.Itoa(i), source: core.OriginGUI,
			title: "conversation " + strconv.Itoa(i)})
	}
	srv := &listingServer{rows: listingRows(specs...)}
	server := httptest.NewServer(srv)
	defer server.Close()

	a := New(Config{BaseURL: server.URL, SourceID: "src"})
	sessions, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 250 {
		t.Fatalf("sessions = %d, want 250 across three pages", len(sessions))
	}
	if got := a.ListTotal(); got != 250 {
		t.Errorf("ListTotal = %d, want 250", got)
	}
	if n := srv.requests.Load(); n < 3 {
		t.Errorf("the listing was read in %d request(s); 250 rows need three pages", n)
	}
	// No row may be listed twice: a page boundary that repeats a row would show
	// the same conversation twice in the sidebar.
	seen := map[string]bool{}
	for _, s := range sessions {
		if seen[s.ID] {
			t.Fatalf("%s was listed twice", s.ID)
		}
		seen[s.ID] = true
	}
}

// A gateway that predates `exclude_sources` ignores it and answers with every
// source. Those rows are filtered here as a fallback, and the count is what is
// left — not the service's total, which counts the runs.
func TestListFallsBackWhenTheServiceIgnoresTheSourceFilter(t *testing.T) {
	var specs []rowSpec
	for i := 0; i < 20; i++ {
		specs = append(specs, rowSpec{id: "run" + strconv.Itoa(i), source: core.OriginCron, title: "run"})
	}
	specs = append(specs,
		rowSpec{id: "c1", source: core.OriginGUI, title: "a conversation"},
		rowSpec{id: "c2", source: core.OriginGUI, title: "another"},
	)
	srv := &listingServer{rows: listingRows(specs...), ignoreFilter: true}
	server := httptest.NewServer(srv)
	defer server.Close()

	a := New(Config{BaseURL: server.URL, SourceID: "src"})
	sessions, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Fatalf("sessions = %d, want the 2 conversations the fallback keeps", len(sessions))
	}
	if got := a.ListTotal(); got != 2 {
		t.Errorf("ListTotal = %d, want 2: a total that counts the runs is not a count of this list", got)
	}
}

// A session with no reported origin is a person's conversation, as it is
// everywhere else: a runtime that does not say what started a session must not
// have it hidden by the fallback filter.
func TestListKeepsSessionsWithNoReportedOrigin(t *testing.T) {
	srv := &listingServer{rows: listingRows(
		rowSpec{id: "c1", source: core.OriginGUI, title: "known"},
		rowSpec{id: "c2", source: "", title: "unknown origin"},
		rowSpec{id: "run", source: core.OriginCron, title: "run"},
	), ignoreFilter: true}
	server := httptest.NewServer(srv)
	defer server.Close()

	a := New(Config{BaseURL: server.URL, SourceID: "src"})
	sessions, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, s := range sessions {
		got[s.ID] = true
	}
	if !got["c2"] {
		t.Error("a session with no reported origin was hidden")
	}
	if got["run"] {
		t.Error("a scheduled run survived the fallback")
	}
}

// A pinned row arrives past the window; it must not be read twice on the next
// page, and it must not advance the offset past a row nobody has seen.
func TestListPinnedRowsDoNotDuplicateOrSkip(t *testing.T) {
	var specs []rowSpec
	specs = append(specs, rowSpec{id: "pin", source: core.OriginGUI, title: "pinned", pinned: true})
	for i := 0; i < 150; i++ {
		specs = append(specs, rowSpec{id: "c" + strconv.Itoa(i), source: core.OriginGUI,
			title: "conversation " + strconv.Itoa(i)})
	}
	srv := &listingServer{rows: listingRows(specs...)}
	server := httptest.NewServer(srv)
	defer server.Close()

	a := New(Config{BaseURL: server.URL, SourceID: "src"})
	sessions, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, s := range sessions {
		seen[s.ID]++
	}
	if seen["pin"] != 1 {
		t.Errorf("the pinned row was listed %d times, want 1", seen["pin"])
	}
	for i := 0; i < 150; i++ {
		id := "c" + strconv.Itoa(i)
		if seen[id] != 1 {
			t.Errorf("%s was listed %d times", id, seen[id])
		}
	}
}

// The dashboard route caps a page at 100 rows. A client that asks for more gets
// a page it did not ask for and mis-reads its own offset, so the request asks
// for the cap.
func TestListAsksForTheRoutesPageCap(t *testing.T) {
	srv := &listingServer{rows: listingRows(rowSpec{id: "c1", source: core.OriginGUI, title: "one"})}
	server := httptest.NewServer(srv)
	defer server.Close()

	a := New(Config{BaseURL: server.URL, SourceID: "src"})
	if _, err := a.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	q := srv.lastQuery.Load().(url.Values)
	if got := q["limit"][0]; got != "100" {
		t.Errorf("limit = %s, want the route's cap of 100", got)
	}
	if got := q["order"][0]; got != "recent" {
		t.Errorf("order = %s, want recent", got)
	}
	if got := q["archived"][0]; got != "exclude" {
		t.Errorf("archived = %s, want exclude", got)
	}
}

// A source that cannot say how many it holds still reports what it listed: the
// sidebar's count is never invented.
func TestListTotalWithoutAServiceCount(t *testing.T) {
	srv := &listingServer{rows: listingRows(
		rowSpec{id: "c1", source: core.OriginGUI, title: "one"},
		rowSpec{id: "c2", source: core.OriginGUI, title: "two"},
	), ignoreTotal: true}
	server := httptest.NewServer(srv)
	defer server.Close()

	a := New(Config{BaseURL: server.URL, SourceID: "src"})
	sessions, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := a.ListTotal(); got != len(sessions) {
		t.Errorf("ListTotal = %d, want the %d rows it listed", got, len(sessions))
	}
}

var _ = http.MethodGet
