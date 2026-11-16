package hermes

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// authServer is a Hermes that is up, refuses everything, and answers the public
// status endpoint the way the real one does on a basic-auth box (verified
// against hermes-agent 0.23.1: /api/status is public and lists auth_providers).
func authServer(t *testing.T, status string, refusal string) *testServer {
	t.Helper()
	return newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/status":
			if status == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(status))
		case "/api/sessions":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(refusal))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

const noCookieRefusal = `{"error":"unauthenticated","detail":"Unauthorized","reason":"no_cookie","login_url":"/login"}`

// TestAuthHintInteractiveLogin: the real failure on this machine — the service
// is up, wants a password login, and roost has no token to send. The hint must
// name that cause and the one command that gets a token-mode instance going,
// and must not fall back to "the token was refused" (there was no token).
func TestAuthHintInteractiveLogin(t *testing.T) {
	srv := authServer(t, `{"auth_required":true,"auth_providers":["basic"],"version":"0.23.1"}`, noCookieRefusal)
	cfg := Config{URL: srv.URL}
	_, err := NewREST(cfg).Sessions(context.Background(), 0, nil)
	if !IsUnauthorized(err) {
		t.Fatalf("Sessions error = %v, want a 401", err)
	}
	hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, err)
	if !ok {
		t.Fatal("UnauthorizedHint said nothing; the service documented both the provider and the login page")
	}
	for _, want := range []string{
		"interactive login",
		"auth_providers: basic",
		"login_url: /login",
		"HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --port 9120 --skip-build",
		"--hermes-url http://127.0.0.1:9120",
	} {
		if !strings.Contains(hint, want) {
			t.Errorf("hint is missing %q:\n%s", want, hint)
		}
	}
	if strings.Contains(hint, "the token was refused") {
		t.Errorf("no token was sent, so nothing was refused:\n%s", hint)
	}
	// M82-H36: "basic" is exactly the provider roost drives by itself, so the
	// hint must name that way (and first — see the ordering test below).
	for _, want := range []string{
		"settings → Hermes → Authentication = Account + password",
		"$ROOST_HERMES_USERNAME / $ROOST_HERMES_PASSWORD",
		"Three ways in",
	} {
		if !strings.Contains(hint, want) {
			t.Errorf("the hint does not offer the login roost can drive (%q missing):\n%s", want, hint)
		}
	}
}

// TestAuthHintRefusedToken: a token-mode instance said no because the token was
// wrong. That is the other 401, and the hint must say so instead of suggesting
// a second instance (the fix is to correct a value the user already has).
func TestAuthHintRefusedToken(t *testing.T) {
	srv := authServer(t, `{"auth_required":true,"auth_providers":["session-token"]}`,
		`{"error":"unauthenticated","detail":"bad token"}`)
	cfg := Config{URL: srv.URL, Token: "wrong"}
	_, err := NewREST(cfg).Sessions(context.Background(), 0, nil)
	if !IsUnauthorized(err) {
		t.Fatalf("Sessions error = %v, want a 401", err)
	}
	hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, err)
	if !ok {
		t.Fatal("UnauthorizedHint said nothing about a refused token")
	}
	if !strings.Contains(hint, "token was refused") {
		t.Errorf("hint does not say the token was refused:\n%s", hint)
	}
	if strings.Contains(hint, "start a second instance") {
		t.Errorf("the user has a token; sending them to a second instance is the wrong fix:\n%s", hint)
	}
}

// TestAuthHintFromTheRefusalAlone: /api/status missing or broken (older
// gateway), no token configured, and a body that names a login page. The
// refusal body is a fact too, so the hint still says "interactive login".
func TestAuthHintFromTheRefusalAlone(t *testing.T) {
	srv := authServer(t, "", noCookieRefusal)
	cfg := Config{URL: srv.URL}
	_, err := NewREST(cfg).Sessions(context.Background(), 0, nil)
	hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, err)
	if !ok || !strings.Contains(hint, "interactive login") {
		t.Fatalf("hint = %q, ok = %v; the refusal body named /login", hint, ok)
	}
	if strings.Contains(hint, "auth_providers") {
		t.Errorf("status could not be read, so providers must not be quoted:\n%s", hint)
	}
	// M82-H36: the provider list is exactly what decides whether the account +
	// password way exists, so without it the hint must not offer one either.
	if strings.Contains(hint, "Account + password") || strings.Contains(hint, "$ROOST_HERMES_USERNAME") {
		t.Errorf("status could not be read, so no login may be promised:\n%s", hint)
	}
}

// TestAuthHintSaysNothingWhenItKnowsNothing: a bare 401 with no status endpoint
// and no login page tell and no token configured. Inventing "start the service"
// here is exactly the advice this file exists to stop.
func TestAuthHintSaysNothingWhenItKnowsNothing(t *testing.T) {
	srv := authServer(t, "", `{"error":"unauthenticated"}`)
	cfg := Config{URL: srv.URL}
	_, err := NewREST(cfg).Sessions(context.Background(), 0, nil)
	if hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, err); ok {
		t.Errorf("hint = %q, ok = true; nothing in the answers justified it", hint)
	}
}

// TestAuthHintIgnoresOtherErrors: only 401/403 get this treatment. A dead
// service keeps the start-it hint it has always had.
func TestAuthHintIgnoresOtherErrors(t *testing.T) {
	srv := authServer(t, `{"auth_required":true,"auth_providers":["basic"]}`, noCookieRefusal)
	cfg := Config{URL: srv.URL}
	_, err := NewREST(cfg).Sessions(context.Background(), 0, nil)
	if err == nil {
		t.Fatal("expected an error from the refusing server")
	}
	other := &UnreachableError{URL: cfg.URL}
	if hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, other); ok {
		t.Errorf("hint = %q for a non-auth error", hint)
	}
}

// TestTokenModeCommandAvoidsTheBusyPort: the suggestion must not name a port the
// instance in use already owns.
func TestTokenModeCommandAvoidsTheBusyPort(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:9119": "--port 9120",
		"http://127.0.0.1:9120": "--port 9121",
		"http://127.0.0.1:9121": "--port 9120",
	}
	for url, want := range cases {
		cmd, gotURL := TokenModeCommand(Config{URL: url})
		if !strings.Contains(cmd, want) {
			t.Errorf("%s: command = %q, want %q", url, cmd, want)
		}
		if strings.Contains(cmd, url[len("http://127.0.0.1:"):]) {
			t.Errorf("%s: the URL roost is already using cannot be the suggestion: %q", url, cmd)
		}
		if !strings.HasPrefix(gotURL, "http://127.0.0.1:") {
			t.Errorf("url = %q", gotURL)
		}
	}
}

// TestAuthHintPutsTheDrivableLoginFirst: on a box that offers basic auth,
// "paste a token" is the way that needs a secret the user may not have — the
// account they log into the dashboard with needs nothing. Ordering is the
// judgement: the first suggestion is the one people try (M82-H36).
func TestAuthHintPutsTheDrivableLoginFirst(t *testing.T) {
	srv := authServer(t, `{"auth_required":true,"auth_providers":["basic","session-token"]}`, noCookieRefusal)
	cfg := Config{URL: srv.URL}
	_, err := NewREST(cfg).Sessions(context.Background(), 0, nil)
	hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, err)
	if !ok {
		t.Fatal("UnauthorizedHint said nothing about a login-only instance")
	}
	account := strings.Index(hint, "Authentication = Account + password")
	token := strings.Index(hint, "Authentication = Token")
	if account < 0 || token < 0 {
		t.Fatalf("both ways must be named (account=%d token=%d):\n%s", account, token, hint)
	}
	if account > token {
		t.Errorf("the account comes after the token (%d > %d):\n%s", account, token, hint)
	}
}

// TestAuthHintDoesNotInventAnAccount: a token-only instance has no account the
// hint could offer. Promising one would send the reader looking for a login that
// is not registered.
func TestAuthHintDoesNotInventAnAccount(t *testing.T) {
	srv := authServer(t, `{"auth_required":true,"auth_providers":["session-token"]}`, noCookieRefusal)
	cfg := Config{URL: srv.URL}
	_, err := NewREST(cfg).Sessions(context.Background(), 0, nil)
	hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, err)
	if !ok {
		t.Fatal("UnauthorizedHint said nothing")
	}
	for _, not := range []string{"Account + password", "$ROOST_HERMES_USERNAME", "Three ways in"} {
		if strings.Contains(hint, not) {
			t.Errorf("hint offers %q on a token-only instance:\n%s", not, hint)
		}
	}
	if !strings.Contains(hint, "Authentication = Token") {
		t.Errorf("hint lost the one way that exists:\n%s", hint)
	}
}

// TestAuthHintRefusedTokenAlsoNamesTheAccount: the same instance refuses the
// token and takes the account. Before M82-H36 the sentence here was "which roost
// cannot drive yet" — written before the mode existed (M51-H23) and never
// revisited, so the one place a 401 is explained denied a feature roost has.
func TestAuthHintRefusedTokenAlsoNamesTheAccount(t *testing.T) {
	srv := authServer(t, `{"auth_required":true,"auth_providers":["basic","session-token"]}`,
		`{"error":"unauthenticated","detail":"bad token"}`)
	cfg := Config{URL: srv.URL, Token: "wrong"}
	_, err := NewREST(cfg).Sessions(context.Background(), 0, nil)
	hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, err)
	if !ok {
		t.Fatal("UnauthorizedHint said nothing about a refused token")
	}
	if !strings.Contains(hint, "token was refused") {
		t.Errorf("hint does not say the token was refused:\n%s", hint)
	}
	for _, want := range []string{
		"also accepts an account + password login, which needs no token",
		"settings → Hermes → Authentication = Account + password",
		"$ROOST_HERMES_USERNAME / $ROOST_HERMES_PASSWORD",
	} {
		if !strings.Contains(hint, want) {
			t.Errorf("hint is missing %q:\n%s", want, hint)
		}
	}
	if strings.Contains(hint, "cannot drive") {
		t.Errorf("hint claims roost cannot drive a login it implements:\n%s", hint)
	}
}

// TestAuthHintDoesNotPromiseABrowserFlow: pkce/oauth are browser flows roost
// genuinely cannot drive. With no drivable account the hint must say so rather
// than repeat the old over-promise in the other direction.
func TestAuthHintDoesNotPromiseABrowserFlow(t *testing.T) {
	srv := authServer(t, `{"auth_required":true,"auth_providers":["pkce","session-token"]}`,
		`{"error":"unauthenticated","detail":"bad token"}`)
	cfg := Config{URL: srv.URL, Token: "wrong"}
	_, err := NewREST(cfg).Sessions(context.Background(), 0, nil)
	hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, err)
	if !ok {
		t.Fatal("UnauthorizedHint said nothing about a refused token")
	}
	if !strings.Contains(hint, "browser login, which roost cannot drive") {
		t.Errorf("hint does not name the browser flow it cannot drive:\n%s", hint)
	}
	if strings.Contains(hint, "Account + password") || strings.Contains(hint, "$ROOST_HERMES_USERNAME") {
		t.Errorf("hint offers an account this instance does not register:\n%s", hint)
	}
}

// TestPasswordLoginFollowsTheProviderList: the predicate the hint keys on. It
// has to be narrower than InteractiveLogin — "basic"/"password" are the
// programmatic login roost posts to, the rest are browsers.
func TestPasswordLoginFollowsTheProviderList(t *testing.T) {
	cases := []struct {
		providers []string
		want      bool
	}{
		{[]string{"basic"}, true},
		{[]string{"Basic", " session-token "}, true},
		{[]string{"password"}, true},
		{[]string{"pkce"}, false},
		{[]string{"oauth"}, false},
		{[]string{"session-token"}, false},
		{nil, false},
	}
	for _, c := range cases {
		st := Status{AuthProviders: c.providers}
		if got := st.PasswordLogin(); got != c.want {
			t.Errorf("%v: PasswordLogin = %v, want %v", c.providers, got, c.want)
		}
	}
}
