package main

// The Hermes settings section under M50-H22: the sentence that says which
// credential mechanisms exist, and what Test connection reports about the
// instance in front of it.
//
// Everything here is a real exchange with an httptest service: the probe goes
// through app/probe.go → internal/hermes, so the assertion is about what roost
// says after talking to a service, not about a string someone typed.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"
)

// remoteStatusServer is a gated dashboard: /api/status is public and lists both
// providers, everything else wants Bearer, and a wrong token is refused with the
// dashboard's own body. It is the shape https://her.meimingzi.top has
// (docs/HERMES-API.md §3).
func remoteStatusServer(t *testing.T, wantToken string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/status":
			_, _ = w.Write([]byte(`{"version":"0.23.1","auth_required":true,` +
				`"auth_providers":["basic","session-token"],"auth_flows":["cookie","native_pkce"]}`))
		case "/api/health":
			_, _ = w.Write([]byte(`{"ok":true,"version":"0.23.1","auth_required":true}`))
		default:
			// Both credential shapes are accepted, the way a real deployment's
			// gate does: which one roost sends is decided by the endpoint
			// (internal/hermes/rest.go Authorize), and that decision is asserted
			// in internal/hermes/remote_test.go. Here the point is the panel's
			// words after a real exchange.
			if r.Header.Get("Authorization") != "Bearer "+wantToken &&
				r.Header.Get("X-Hermes-Session-Token") != wantToken {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthenticated","detail":"Unauthorized","reason":"no_cookie","login_url":"/login"}`))
				return
			}
			_, _ = w.Write([]byte(`{"sessions":[],"total":207}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestHermesProbeNamesProvidersAndCredential: a working remote endpoint reports
// the providers the service published and the mechanism roost actually used.
// Before M50-H22 the success line was "ok · 0.23.1 · 207 sessions" and nothing
// said whether a token had been sent at all.
func TestHermesProbeNamesProvidersAndCredential(t *testing.T) {
	srv := remoteStatusServer(t, "good")
	res := testHermes(context.Background(), endpoint{URL: srv.URL, Token: "good"})
	if !res.OK {
		t.Fatalf("probe failed: %s / %s", res.Text, res.Command)
	}
	// httptest is loopback, so the credential roost uses here is the legacy
	// header — the same line says "Bearer" for a remote URL, which
	// internal/hermes/remote_test.go pins.
	for _, want := range []string{"ok · 0.23.1 · 207 sessions", "providers: basic, session-token", "sent: session token (local header)"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("text = %q, want it to contain %q", res.Text, want)
		}
	}
	if strings.Contains(res.Text, "good") {
		t.Errorf("text = %q leaked the token", res.Text)
	}
	if !strings.Contains(res.Text, "sent: session token") {
		t.Errorf("text = %q, want the credential named", res.Text)
	}
	if res.Command != "" {
		t.Errorf("command = %q, want none on success", res.Command)
	}
}

// TestHermesProbeNoCredential: a service that needs no token says so instead of
// claiming a credential it did not send.
func TestHermesProbeNoCredential(t *testing.T) {
	srv := remoteStatusServer(t, "")
	res := testHermes(context.Background(), endpoint{URL: srv.URL})
	if !res.OK {
		t.Fatalf("probe failed: %s", res.Text)
	}
	if !strings.Contains(res.Text, "sent: no credential") {
		t.Errorf("text = %q, want it to say no credential was sent", res.Text)
	}
}

// TestHermesProbeRefusedTokenExplainsInsteadOfStarting: a 401 on a *remote*
// endpoint must not answer with "start hermes serve here". The adapter's own
// explanation quotes the providers and says which value to paste.
func TestHermesProbeRefusedTokenExplainsInsteadOfStarting(t *testing.T) {
	srv := remoteStatusServer(t, "good")
	res := testHermes(context.Background(), endpoint{URL: srv.URL, Token: "wrong"})
	if res.OK {
		t.Fatal("probe reported success for a refused token")
	}
	if strings.Contains(res.Text, "start it with") || res.Command != "" {
		t.Errorf("text = %q / command = %q; the service is up, so starting one is not the fix",
			res.Text, res.Command)
	}
	for _, want := range []string{"token was refused", "auth_providers: basic, session-token"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("text = %q, want it to contain %q", res.Text, want)
		}
	}
}

// TestHermesSectionSaysWhichCredentialsWork is the panel itself: the note under
// the token field names both mechanisms and the one that is not there yet, so
// the field is not a mystery.
func TestHermesSectionSaysWhichCredentialsWork(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: fixture(), channel: channelDirectHermes, endpoint: "http://127.0.0.1:9119", showHermes: true})
	}, uitest.Platform(ui.PlatformMacOS))

	a.Tap(settingsLabel)
	hermes := a.In(uitest.Under(a.Get(hermesSectionName)))
	hermes.Expect(hermesURLLabel, hermesTokenLabel, testLabel, saveLabel)
	hermes.Expect(hermesAuthNote)
	// The note is the authentication picker's own line (M157-U4 puts every
	// field's explanation directly under it): under the picker, above the
	// credential field it decides.
	picker := hermes.Get(hermesAuthLabel).Frame
	note := hermes.Get(hermesAuthNote).Frame
	token := hermes.Get(hermesTokenLabel).Frame
	if note[1] < picker[1] {
		t.Errorf("the note is at %v, above the picker at %v", note, picker)
	}
	if note[1] > token[1] {
		t.Errorf("the note is at %v, below the token field at %v", note, token)
	}
}
