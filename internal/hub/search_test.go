package hub

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// --- GET /api/v1/search (M22-S1) -----------------------------------------

// searchCall is one recorded Search invocation, so a test can assert what the
// hub actually asked the adapter instead of only what it answered the client.
type searchCall struct {
	Query string
	Opt   agent.SearchOptions
}

// Search makes fakeAdapter satisfy hub.Searcher. Whether the hub is *given* a
// searcher is the Backend field, and that is what the 501 test relies on: a
// value that can search is not the same as an endpoint that can.
func (f *fakeAdapter) Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	f.mu.Lock()
	f.searches = append(f.searches, searchCall{Query: query, Opt: opt})
	hits, err := f.hits, f.searchErr
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// Source is the adapter's filter (agent.SearchOptions.Source), so the fake
	// does what a real adapter does: cut the window it was given.
	if src := strings.ToLower(opt.Source); src != "" {
		kept := hits[:0:0]
		for _, h := range hits {
			if strings.ToLower(h.Source) == src {
				kept = append(kept, h)
			}
		}
		hits = kept
	}
	if opt.Limit > 0 && opt.Limit < len(hits) {
		hits = hits[:opt.Limit]
	}
	return append([]proto.SearchHit(nil), hits...), nil
}

func (f *fakeAdapter) lastSearch(t *testing.T) searchCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.searches) == 0 {
		t.Fatal("the adapter was never asked to search")
	}
	return f.searches[len(f.searches)-1]
}

func searchServer(t *testing.T, f *fakeAdapter) *Server {
	t.Helper()
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Searcher: f}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	return s
}

func searchFixture() *fakeAdapter {
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	return &fakeAdapter{hits: []proto.SearchHit{
		{SessionID: "s1", MessageID: 41, Role: "user", Source: "feishu", Snippet: "the build is red", Timestamp: now},
		{SessionID: "s2", MessageID: 42, Role: "assistant", Source: "cli", Snippet: "red build fixed", Timestamp: now},
	}}
}

func TestSearch(t *testing.T) {
	f := searchFixture()
	s := searchServer(t, f)

	t.Run("hits come back with a count", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/search?q=build", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
		body := decode[searchResponse](t, rec)
		if body.Count != 2 || len(body.Hits) != 2 {
			t.Fatalf("count=%d hits=%d, want 2/2 (%s)", body.Count, len(body.Hits), rec.Body.String())
		}
		if body.Hits[0].SessionID != "s1" || body.Hits[0].Snippet != "the build is red" {
			t.Fatalf("first hit = %+v", body.Hits[0])
		}
	})

	t.Run("the limit defaults to 20 and is passed through", func(t *testing.T) {
		// The default is the CLI's own (hermes.DefaultSearchLimit). A hub that
		// quietly asked for "no limit" would let one query walk the whole index.
		f := searchFixture()
		s := searchServer(t, f)
		rec := request(t, s, http.MethodGet, "/api/v1/search?q=build", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
		if got := f.lastSearch(t); got.Opt.Limit != defaultSearchLimit {
			t.Fatalf("limit sent to adapter = %d, want %d", got.Opt.Limit, defaultSearchLimit)
		}

		rec = request(t, s, http.MethodGet, "/api/v1/search?q=build&limit=1", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
		if got := f.lastSearch(t); got.Opt.Limit != 1 {
			t.Fatalf("limit sent to adapter = %d, want 1", got.Opt.Limit)
		}
		if body := decode[searchResponse](t, rec); body.Count != 1 {
			t.Fatalf("count = %d, want 1", body.Count)
		}
	})

	t.Run("q is trimmed and source is the adapter's filter", func(t *testing.T) {
		f := searchFixture()
		s := searchServer(t, f)
		rec := request(t, s, http.MethodGet, "/api/v1/search?q=%20%20build%20%20&source=feishu", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
		got := f.lastSearch(t)
		if got.Query != "build" {
			t.Fatalf("query sent = %q, want %q", got.Query, "build")
		}
		if got.Opt.Source != "feishu" {
			t.Fatalf("source sent = %q, want feishu", got.Opt.Source)
		}
	})

	t.Run("a hitless search is an empty list, not null", func(t *testing.T) {
		f := &fakeAdapter{} // hits == nil
		s := searchServer(t, f)
		rec := request(t, s, http.MethodGet, "/api/v1/search?q=nothing", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
		if body := rec.Body.String(); body != `{"hits":[],"count":0}`+"\n" {
			t.Fatalf("body = %q", body)
		}
	})
}

func TestSearchRefusals(t *testing.T) {
	f := searchFixture()
	s := searchServer(t, f)

	cases := []struct {
		name   string
		method string
		target string
		status int
		code   string
	}{
		{"missing q", http.MethodGet, "/api/v1/search", http.StatusBadRequest, CodeBadRequest},
		{"blank q", http.MethodGet, "/api/v1/search?q=%20%20", http.StatusBadRequest, CodeBadRequest},
		{"limit is not a number", http.MethodGet, "/api/v1/search?q=x&limit=ten", http.StatusBadRequest, CodeBadRequest},
		{"limit below zero", http.MethodGet, "/api/v1/search?q=x&limit=-1", http.StatusBadRequest, CodeBadRequest},
		{"POST is not a search", http.MethodPost, "/api/v1/search?q=x", http.StatusMethodNotAllowed, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(t, s, tc.method, tc.target, testToken, "", nil)
			wantStatus(t, rec, tc.status)
			if tc.code != "" {
				wantCode(t, rec, tc.code)
			}
		})
	}

	t.Run("a refused request never reaches the adapter", func(t *testing.T) {
		if n := len(f.searches); n != 0 {
			t.Fatalf("adapter searched %d times; refusals must not reach it", n)
		}
	})

	t.Run("no token is 401", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/search?q=x", "", "", nil)
		wantStatus(t, rec, http.StatusUnauthorized)
	})
}

func TestSearchUnsupported(t *testing.T) {
	// A hub over codex/claude: the adapter has a Search method that refuses, but
	// the hub was given no Searcher. The answer must be 501 unsupported, not 502.
	f := &fakeAdapter{}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	rec := request(t, s, http.MethodGet, "/api/v1/search?q=x", testToken, "", nil)
	wantStatus(t, rec, http.StatusNotImplemented)
	wantCode(t, rec, CodeUnsupported)
}

func TestSearchUpstreamError(t *testing.T) {
	f := searchFixture()
	f.searchErr = errors.New("hermes: search index is rebuilding")
	s := searchServer(t, f)
	rec := request(t, s, http.MethodGet, "/api/v1/search?q=build", testToken, "", nil)
	wantStatus(t, rec, http.StatusBadGateway)
	wantCode(t, rec, CodeUpstream)
	if want, got := "hermes: search index is rebuilding", decode[errorEnvelope](t, rec).Error.Message; want != got {
		t.Fatalf("message = %q, want the service's own words %q", got, want)
	}
}

func TestSearchOnMountedAgent(t *testing.T) {
	primary := &fakeAdapter{}
	mounted := searchFixture()
	s, err := New(Backend{Sessions: primary, Transcript: primary, Sender: primary}, Options{
		Token:       testToken,
		PrimaryName: "codex",
		Agents:      map[string]Backend{"hermes": {Sessions: mounted, Transcript: mounted, Sender: mounted, Searcher: mounted}},
	})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}

	rec := request(t, s, http.MethodGet, "/api/v1/agents/hermes/search?q=build&source=cli", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	if body := decode[searchResponse](t, rec); body.Count != 1 || body.Hits[0].SessionID != "s2" {
		t.Fatalf("mounted search = %+v", body)
	}
	if got := mounted.lastSearch(t); got.Opt.Source != "cli" {
		t.Fatalf("source sent = %q, want cli", got.Opt.Source)
	}

	// The primary has no searcher and must not borrow the mounted one.
	rec = request(t, s, http.MethodGet, "/api/v1/search?q=build", testToken, "", nil)
	wantStatus(t, rec, http.StatusNotImplemented)
	if len(primary.searches) != 0 {
		t.Fatalf("the primary searched %d times without a searcher", len(primary.searches))
	}

	// And the capability bit says so, per agent.
	rec = request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	agents := decode[agentsResponse](t, rec)
	want := map[string]bool{"codex": false, "hermes": true}
	for _, a := range agents.Agents {
		// The searcher question was asked of every agent that opened, so the
		// answer is written even when it is no (M90-S7).
		if a.Search == nil {
			t.Errorf("agent %q search capability is silent, want a written answer", a.Name)
			continue
		}
		if *a.Search != want[a.Name] {
			t.Errorf("agent %q search capability = %v, want %v", a.Name, *a.Search, want[a.Name])
		}
	}
}
