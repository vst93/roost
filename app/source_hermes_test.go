//go:build !js

package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	hermesapi "github.com/vst93/roost/internal/hermes"
)

// TestHermesSourceExplainsARefusedCredential is M26-H12's blind spot 3: the CLI
// has told the two 401s apart since then, but the desktop window shows the
// adapter's error verbatim, so on the same machine it said
//
//	hermes: GET /api/sessions: HTTP 401: Unauthorized (body: …)
//
// and stopped — while `roostd connect` printed the fix. The cause is a real one
// on this machine: the service is up, wants a password login, and roost has no
// token to send (`auth_providers: ["basic"]`, `reason: no_cookie`).
func TestHermesSourceExplainsARefusedCredential(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/status":
			_, _ = w.Write([]byte(`{"auth_required":true,"auth_providers":["basic"],"version":"0.23.1"}`))
		case "/api/sessions":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthenticated","detail":"Unauthorized","reason":"no_cookie","login_url":"/login"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	src, err := newHermesSource(endpoint{URL: srv.URL})
	if err != nil {
		t.Fatalf("newHermesSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = src.Sessions(ctx)
	if err == nil {
		t.Fatal("Sessions succeeded, want the service's 401")
	}
	for _, want := range []string{
		"HTTP 401",                 // the adapter's own words stay (rule 5/9: no paraphrasing a refusal)
		"interactive login",        // the cause, in the service's terms
		"auth_providers: basic",    // the fact it was read from
		"hermes serve --port 9120", // the copyable fix
		"login_url: /login",        // the service's own words
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q in it", err, want)
		}
	}

	// The wrapper must not swallow what the rest of the app reads off the error:
	// the connection verdict still needs the 401, and it must still be "the token
	// is the problem" rather than "nothing is listening".
	if !hermesapi.IsUnauthorized(err) {
		t.Errorf("IsUnauthorized(wrapped) = false; the hint must not lose the cause")
	}
	if got := connStateOfErr(err); got != connUnauthorized {
		t.Errorf("connStateOfErr(wrapped) = %v, want unauthorized", got)
	}
}

// TestHermesSourceAddsNothingToOtherFailures: a 502 with no credential problem
// keeps its own sentence. A hint that fires on every error would be noise, and a
// hint roost invented would be worse than none (PRINCIPLES.md rule 9).
func TestHermesSourceAddsNothingToOtherFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/status" {
			_, _ = w.Write([]byte(`{"auth_required":false}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":"upstream","detail":"chat exited 1"}`))
	}))
	defer srv.Close()

	src, err := newHermesSource(endpoint{URL: srv.URL})
	if err != nil {
		t.Fatalf("newHermesSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = src.Sessions(ctx)
	if err == nil {
		t.Fatal("Sessions succeeded, want the service's 502")
	}
	if strings.Contains(err.Error(), "interactive login") || strings.Contains(err.Error(), "the token was refused") {
		t.Errorf("error = %q, want no credential hint on a 502", err)
	}
	var he *hermesapi.HTTPError
	if !errors.As(err, &he) || he.Status != http.StatusBadGateway {
		t.Errorf("error = %v, want the adapter's 502 untouched", err)
	}
}
