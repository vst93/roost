package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
)

// searchFixture is a hub whose agent has an index: one hit, in s1, whose text
// is not in the transcript the list already knows — so a test that sees it knows
// it came from the search endpoint and not from a substring scan.
func searchFixture() *hubFake {
	b := hubFixture()
	b.searchable = true
	b.hits = []proto.SearchHit{{
		SessionID: "s1",
		MessageID: 42,
		Role:      "assistant",
		Source:    "cli",
		Snippet:   "build log excerpt\nsecond line",
		// "just now" is what the row's meta line says, and it does not depend on
		// when the test runs.
		Timestamp: time.Now(),
	}}
	return b
}

// TestHTTPSourceSearch is the wire half of M22-S1's client: the field's text
// goes to /api/v1/search, the hits come back as proto values, and the two
// boundaries are the two facts a person can act on — an empty query asks nothing
// at all, and a channel with no index is errUnsupported, not a sentence to retry.
func TestHTTPSourceSearch(t *testing.T) {
	backend := searchFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	hits, err := src.Search(ctx, "  build  ", 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 || hits[0].SessionID != "s1" || hits[0].MessageID != 42 {
		t.Fatalf("hits = %+v, want the index's one", hits)
	}
	if hits[0].Snippet != "build log excerpt\nsecond line" || hits[0].Source != "cli" {
		t.Errorf("hit = %+v, want its snippet and source", hits[0])
	}
	// The query is trimmed on the way out, and limit 0 is "the hub's default"
	// (20), which is what the adapter was asked for — not a 0 the adapter would
	// have to interpret.
	if got := backend.asked(); len(got) != 1 || got[0] != "build|20" {
		t.Fatalf("adapter asked %v, want [build|20]", got)
	}

	if _, err := src.Search(ctx, "build", 7); err != nil {
		t.Fatalf("Search with a limit: %v", err)
	}
	if got := backend.asked(); len(got) != 2 || got[1] != "build|7" {
		t.Fatalf("adapter asked %v, want [build|20 build|7]", got)
	}

	// An empty query is not a request: the hub would 400, and the field already
	// says there is nothing to ask.
	if hits, err := src.Search(ctx, "   ", 0); err != nil || len(hits) != 0 {
		t.Fatalf(`Search("   ") = %v, %v; want nothing and no error`, hits, err)
	}
	if got := backend.asked(); len(got) != 2 {
		t.Fatalf("an empty query reached the adapter: %v", got)
	}

	// A hub over an adapter with no index answers 501, which is the capability
	// fact errUnsupported is for.
	plain := newHubServer(t, hubFixture(), "tok")
	noIndex := newHTTPSource(hubConfig{URL: plain.URL, Token: "tok"})
	if _, err := noIndex.Search(ctx, "build", 0); !errors.Is(err, errUnsupported) {
		t.Fatalf("Search over a hub with no index = %v, want errUnsupported", err)
	}
}

// TestAppSearchesAndOpensAHit is the UI half: the field exists over a channel
// that can search, Enter shows the hits, and a hit is a way into its session —
// the transcript loads beside the results, which stay put so the next hit is one
// press away. Clear goes back to the session list.
func TestAppSearchesAndOpensAHit(t *testing.T) {
	backend := searchFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Expect(searchPlaceholder)

	a.Type(searchPlaceholder, "build")
	a.Submit(searchPlaceholder)
	a.WaitFor("build log excerpt second line")
	// The row's second line: whose session, what role, where it came from. The
	// session list is replaced while a query is on screen, so this title is the
	// hit's own.
	a.Expect("Fix the build · assistant · cli · just now")
	// Searching is a read: it selects nothing by itself.
	a.ExpectNo("fixed it")

	a.Tap("build log excerpt second line")
	a.WaitFor("fixed it")
	a.Expect("Fix the build") // the transcript header, from the hit's session
	// The results are still the sidebar's list.
	a.Expect("build log excerpt second line", searchClearLabel)

	// The row the person pressed is the selected session's: the header names it,
	// and the results are still the sidebar's list.
	a.Expect("build log excerpt second line", searchClearLabel)

	a.Tap(searchClearLabel)
	a.WaitFor("Ship it") // the session list is back
	a.ExpectNo("build log excerpt second line")
	// Clear forgets the query: the field is empty again, so a second look does
	// not start from the old one.
	a.Expect(searchPlaceholder)
}

// TestAppSearchWithoutAnIndex is the hub's 501 reaching the window over a channel
// that had no /agents to ask: the field is there (this channel offers Searcher)
// but inert once the answer lands, and the line under it says what is true — no
// index behind it — instead of "failed, retry".
//
// Over a *hub* this answer now arrives before the press (M91-S8,
// app/caps_test.go): the hub says `search:false` for the agent. This fixture is
// the other road to the same state, which the field must still handle.
func TestAppSearchWithoutAnIndex(t *testing.T) {
	src := unsupportedSearch{fixture()}

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Expect(searchPlaceholder)
	if a.Disabled(searchPlaceholder) {
		t.Fatal("the field is disabled before anyone tried: 501 is a fact this window has not learned yet")
	}

	a.Type(searchPlaceholder, "build")
	a.Submit(searchPlaceholder)
	a.WaitFor(searchOffText)
	if !a.Disabled(searchPlaceholder) {
		t.Error("the field is still enabled over a channel with no index")
	}
	// No index is not "no matches": the session list is still the list.
	a.Expect("Fix the build")
	a.ExpectNo(searchNoHitsText, searchClearLabel)
}

// TestAppNoSearchFieldWithoutASearcher is the other side of the same rule: a
// source that does not implement Searcher has no field at all. A control that
// could only fail is not drawn (source.go).
func TestAppNoSearchFieldWithoutASearcher(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return AppWith(fixture()) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.ExpectNo(searchPlaceholder, searchOffText)
}

// TestSearchRowText is the row's own text: the snippet is folded to one line,
// and the meta line says only what the backend said — an unknown session keeps
// its id, a hit with no source shows no source, and a hit with no timestamp
// shows no time rather than 1970.
func TestSearchRowText(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	full := searchRow{
		Title: "Fix the build",
		Hit: proto.SearchHit{
			SessionID: "s1",
			Role:      "assistant",
			Source:    "cli",
			Snippet:   "  build log\n\texcerpt  ",
			Timestamp: now.Add(-3 * time.Minute),
		},
	}
	if got := hitSnippet(full); got != "build log excerpt" {
		t.Errorf("hitSnippet = %q, want the whitespace folded", got)
	}
	if got := hitMeta(full, now); got != "Fix the build · assistant · cli · 3m ago" {
		t.Errorf("hitMeta = %q", got)
	}

	bare := searchRow{Hit: proto.SearchHit{SessionID: "ses_123", Role: "user"}}
	if got := hitMeta(bare, now); got != "ses_123 · user" {
		t.Errorf("hitMeta of a hit with no title, source or time = %q, want only what it has", got)
	}

	// Nothing is invented: no parts, no line.
	if got := hitMeta(searchRow{Hit: proto.SearchHit{Snippet: "x"}}, now); got != "" {
		t.Errorf("hitMeta of an empty hit = %q, want \"\"", got)
	}
}

// TestAppSearchNoMatches is the empty result list: the index answered and
// nothing matched. That is a fact, so the field says so — and the session list
// stays out of the way, because a query is on screen.
func TestAppSearchNoMatches(t *testing.T) {
	backend := searchFixture()
	backend.hits = nil
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")

	a.Type(searchPlaceholder, "nothing-matches-this")
	a.Submit(searchPlaceholder)
	a.WaitFor(searchNoHitsText)
	a.Expect(searchClearLabel)
	a.ExpectNo("Ship it")
}

// unsupportedSearch is a channel that offers Searcher and answers the hub's 501
// shape: the capability is visible to the client, the backend refuses it. It is
// the direct-channel road to the inert field — no /api/v1/agents to ask first.
type unsupportedSearch struct{ fakeSource }

func (unsupportedSearch) Search(context.Context, string, int) ([]proto.SearchHit, error) {
	return nil, errUnsupported
}
