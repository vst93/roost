package hub

import (
	"net/http"
	"strings"
	"testing"
)

// TestParseOrigins pins the accept/refuse decision for --allow-origin values.
// Every refused value is one that a browser could never send as an Origin, so
// accepting it quietly would be a hub that looks configured and grants nothing.
func TestParseOrigins(t *testing.T) {
	t.Run("accepted", func(t *testing.T) {
		cases := []struct{ in, want string }{
			{"http://localhost:5173", "http://localhost:5173"},
			{"https://Example.COM/", "https://example.com"},
			{"  http://127.0.0.1:47810  ", "http://127.0.0.1:47810"},
			{"https://roost.example.com", "https://roost.example.com"},
			{"http://[::1]:8080", "http://[::1]:8080"},
		}
		for _, c := range cases {
			set, allowAny, err := parseOrigins([]string{c.in})
			if err != nil {
				t.Fatalf("parseOrigins(%q) errored: %v", c.in, err)
			}
			if allowAny || !set[c.want] || len(set) != 1 {
				t.Errorf("parseOrigins(%q) = %v (any=%v), want {%q}", c.in, set, allowAny, c.want)
			}
		}
	})

	t.Run("duplicates collapse", func(t *testing.T) {
		set, _, err := parseOrigins([]string{"http://localhost:5173", "http://LOCALHOST:5173/"})
		if err != nil {
			t.Fatalf("duplicates errored: %v", err)
		}
		if len(set) != 1 {
			t.Errorf("set = %v, want one entry", set)
		}
	})

	t.Run("wildcard alone", func(t *testing.T) {
		_, allowAny, err := parseOrigins([]string{" * "})
		if err != nil {
			t.Fatalf("wildcard errored: %v", err)
		}
		if !allowAny {
			t.Error(`"*" did not set allowAny`)
		}
	})

	t.Run("empty list is CORS off", func(t *testing.T) {
		set, allowAny, err := parseOrigins(nil)
		if err != nil || allowAny || len(set) != 0 {
			t.Fatalf("nil list = %v any=%v err=%v, want empty and no error", set, allowAny, err)
		}
	})

	t.Run("refused", func(t *testing.T) {
		cases := []struct{ in, want string }{
			{"localhost:5173", "no scheme"},
			{"//localhost:5173", "no scheme"},
			{"http://localhost:5173/app", "path"},
			{"http://localhost:5173/?x=1", "query"},
			{"http://localhost:5173/#f", "fragment"},
			{"null", "opaque"},
			{"NULL", "opaque"},
			{"ws://localhost:5173", "http or https"},
			{"http://", "no host"},
			{"http://user:pw@localhost:5173", "origin"},
			{"   ", "empty origin"},
		}
		for _, c := range cases {
			_, _, err := parseOrigins([]string{c.in})
			if err == nil {
				t.Errorf("parseOrigins(%q) accepted; want an error mentioning %q", c.in, c.want)
				continue
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(c.want)) {
				t.Errorf("parseOrigins(%q) error = %v, want it to mention %q", c.in, err, c.want)
			}
		}
	})

	t.Run("wildcard plus explicit", func(t *testing.T) {
		if _, _, err := parseOrigins([]string{"*", "http://localhost:5173"}); err == nil {
			t.Error(`"*" alongside an explicit origin was accepted`)
		}
	})
}

// TestCORSCanonicalMatch proves the normalisation is used on both sides: an
// operator who pastes a trailing slash still matches the browser's header, and
// a header that differs only in case matches too.
func TestCORSCanonicalMatch(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	s := newServer(t, f, Options{AllowedOrigins: []string{"https://Example.COM/"}})

	for _, header := range []string{"https://example.com", "https://EXAMPLE.com", "https://example.com/"} {
		rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", map[string]string{"Origin": header})
		wantStatus(t, rec, http.StatusOK)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://example.com" {
			t.Errorf("Origin %q -> Access-Control-Allow-Origin %q, want the canonical origin", header, got)
		}
	}

	// A neighbouring subdomain is still not the origin.
	rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", map[string]string{"Origin": "https://a.example.com"})
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("subdomain got %q, want no grant", got)
	}

	// "Origin: null" (sandboxed iframe, file://) cannot be written into the
	// allow-list at all. The explicit "*" escape hatch still answers "*",
	// which is what "*" means — the flag help says so.
	any := newServer(t, f, Options{AllowedOrigins: []string{"*"}})
	rec = request(t, any, http.MethodGet, "/api/v1/sessions", testToken, "", map[string]string{"Origin": "null"})
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf(`wildcard hub answered "null" with %q`, got)
	}
}
