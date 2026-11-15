package main

// The settings panel's authentication picker (M51-H23), and the probe under it.
//
// Everything here runs against a real httptest service that speaks the four
// native PKCE routes (docs/HERMES-API.md §3.2), so "the account mode works" means
// roost logged in over HTTP and read a session list — not that a string appeared.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"
)

// basicAuthServer is a `dashboard.basic_auth` instance: the native flow, a gated
// /api that wants the Bearer it hands out, and one session to list.
type basicAuthServer struct {
	*httptest.Server

	user, pass string

	mu     sync.Mutex
	access string
	code   string
	state  string
	// logins counts password-login calls, so a test can prove the panel logged in
	// once rather than once per request.
	logins int
	// sawToken records whether any request carried a deployment session token.
	sawToken bool
}

func newBasicAuthServer(t *testing.T, user, pass string) *basicAuthServer {
	t.Helper()
	b := &basicAuthServer{user: user, pass: pass}
	b.Server = httptest.NewServer(http.HandlerFunc(b.handle))
	t.Cleanup(b.Server.Close)
	return b
}

func (b *basicAuthServer) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/status":
		_, _ = w.Write([]byte(`{"version":"0.23.1","auth_required":true,` +
			`"auth_providers":["basic"],"auth_flows":["cookie","native_pkce"]}`))
	case "/api/health":
		_, _ = w.Write([]byte(`{"ok":true,"version":"0.23.1","auth_required":true}`))
	case "/auth/native/authorize":
		q := r.URL.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("provider") != "basic" {
			http.Error(w, "bad authorize request", http.StatusBadRequest)
			return
		}
		b.mu.Lock()
		b.state = q.Get("state")
		b.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "hermes_session_pkce", Value: "brk-1", Path: "/"})
		w.Header().Set("Location", "/login")
		w.WriteHeader(http.StatusFound)
	case "/auth/password-login":
		var body struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, err := r.Cookie("hermes_session_pkce"); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"Invalid credentials"}`))
			return
		}
		if body.Username != b.user || body.Password != b.pass {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"Invalid credentials"}`))
			return
		}
		b.mu.Lock()
		b.logins++
		b.code = "gw-1"
		state := b.state
		b.mu.Unlock()
		// The state is echoed exactly as the flow sent it: the client refuses a
		// redirect that belongs to another flow, which is the point of it.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":   true,
			"next": "http://127.0.0.1:5555/cb?code=gw-1&state=" + url.QueryEscape(state),
		})
	case "/auth/native/token":
		b.mu.Lock()
		b.access = "at-1"
		b.mu.Unlock()
		_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","token_type":"Bearer",` +
			`"expires_at":4102444800,"provider":"basic","user_id":"u-1"}`))
	default:
		if r.Header.Get("X-Hermes-Session-Token") != "" {
			b.mu.Lock()
			b.sawToken = true
			b.mu.Unlock()
		}
		b.mu.Lock()
		ok := b.access != "" && r.Header.Get("Authorization") == "Bearer "+b.access
		b.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthenticated","detail":"Unauthorized","reason":"no_cookie","login_url":"/login"}`))
			return
		}
		_, _ = w.Write([]byte(`{"sessions":[],"total":12}`))
	}
}

// TestHermesProbeLogsInWithAccount: the panel's Test connection in account mode
// performs the login and reports which mechanism it used — and never sends a
// session token while doing it.
func TestHermesProbeLogsInWithAccount(t *testing.T) {
	srv := newBasicAuthServer(t, "alice", "hunter2")
	res := testHermes(context.Background(), endpoint{
		URL: srv.URL, Auth: authModePassword, Username: "alice", Password: "hunter2",
	})
	if !res.OK {
		t.Fatalf("probe failed: %s / %s", res.Text, res.Command)
	}
	for _, want := range []string{
		"ok · 0.23.1 · 12 sessions",
		"providers: basic",
		"sent: account + password (Bearer)",
		"logged in with the account",
	} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("text = %q, want it to contain %q", res.Text, want)
		}
	}
	if strings.Contains(res.Text, "hunter2") || strings.Contains(res.Text, "at-1") {
		t.Errorf("text = %q leaked a credential", res.Text)
	}
	srv.mu.Lock()
	logins, sawToken := srv.logins, srv.sawToken
	srv.mu.Unlock()
	if logins != 1 {
		t.Errorf("logins = %d, want 1 (one login, not one per request)", logins)
	}
	if sawToken {
		t.Error("the panel sent a deployment session token while in account mode")
	}
}

// TestHermesProbeAccountWrongPassword: the panel's sentence is the login's, not
// "start hermes serve" and not "paste a token".
func TestHermesProbeAccountWrongPassword(t *testing.T) {
	srv := newBasicAuthServer(t, "alice", "hunter2")
	res := testHermes(context.Background(), endpoint{
		URL: srv.URL, Auth: authModePassword, Username: "alice", Password: "wrong",
	})
	if res.OK {
		t.Fatal("the probe reported success with a wrong password")
	}
	if res.Command != "" {
		t.Errorf("command = %q, want none: the service is up and answering", res.Command)
	}
	for _, want := range []string{"refused that username and password", "settings → Hermes → Account"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("text = %q, want it to contain %q", res.Text, want)
		}
	}
}

// TestHermesSectionPickerShowsTheChosenFields is the panel's structure: two
// segments, and the fields of the chosen one — never both credential fields at
// once, because a password typed into a token field is a mistake the layout
// should not invite.
func TestHermesSectionPickerShowsTheChosenFields(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: fixture(), channel: channelDirectHermes, endpoint: "http://127.0.0.1:9119", showHermes: true})
	}, uitest.Platform(ui.PlatformMacOS))

	a.Tap(settingsLabel)
	hermes := a.In(uitest.Under(a.Get(hermesSectionName)))
	hermes.Expect(hermesURLLabel, hermesAuthLabel, testLabel, saveLabel)
	// Token mode is what an endpoint with no explicit choice means: the token
	// field is there and the account fields are not.
	hermes.Expect(hermesTokenLabel, hermesAuthNote)
	if hermes.Has(hermesUserLabel) {
		t.Error("the username field is showing in token mode")
	}
	if hermes.Has(hermesPassLabel) {
		t.Error("the password field is showing in token mode")
	}

	hermes.Select(authModePasswordSegment)
	hermes.Expect(hermesUserLabel, hermesPassLabel)
	if hermes.Has(hermesTokenLabel) {
		t.Error("the token field is still showing in account mode")
	}
	if hermes.Has(hermesAuthNote) != true {
		t.Error("the note that explains which mechanism to pick went away")
	}

	hermes.Select(authModeTokenSegment)
	hermes.Expect(hermesTokenLabel)
	if hermes.Has(hermesUserLabel) {
		t.Error("the username field came back in token mode")
	}
}

// TestHermesSectionSavesBothMechanisms is the settings document: a Save writes the
// mode and the credential that belongs to it, and a Save in the other mode does
// not erase the one it is not using.
func TestHermesSectionSavesBothMechanisms(t *testing.T) {
	var saved []appSettings
	cfg := appConfig{
		src:          fixture(),
		channel:      channelDirectHermes,
		endpoint:     "http://127.0.0.1:9119",
		showHermes:   true,
		saveSettings: func(s appSettings) error { saved = append(saved, s); return nil },
	}
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformMacOS))

	a.Tap(settingsLabel)
	hermes := a.In(uitest.Under(a.Get(hermesSectionName)))
	hermes.Select(authModePasswordSegment)
	hermes.Type(hermesUserLabel, "alice")
	hermes.Type(hermesPassLabel, "hunter2")
	hermes.Tap(saveLabel)

	if len(saved) == 0 {
		t.Fatal("Save wrote nothing")
	}
	got := saved[len(saved)-1].Hermes
	if got.Auth != authModePassword {
		t.Errorf("auth = %q, want %q", got.Auth, authModePassword)
	}
	if got.Username != "alice" || got.Password != "hunter2" {
		t.Errorf("account = %q/%q, want alice/hunter2", got.Username, got.Password)
	}

	// Back to token mode: the account stays in the document (so switching back
	// does not lose it), and the token is what Save records. A Save closes the
	// sheet (the window switches channels), so it is reopened here.
	a.Tap(settingsLabel)
	hermes = a.In(uitest.Under(a.Get(hermesSectionName)))
	hermes.Select(authModeTokenSegment)
	hermes.Type(hermesTokenLabel, "tok-1")
	hermes.Tap(saveLabel)
	got = saved[len(saved)-1].Hermes
	if got.Auth != authModeToken || got.Token != "tok-1" {
		t.Errorf("auth/token = %q/%q, want token/tok-1", got.Auth, got.Token)
	}
	if got.Username != "alice" {
		t.Errorf("username = %q, want it kept while token mode is selected", got.Username)
	}
}

// TestHermesSectionRefusesHalfAnAccount: Save and Test both say what is missing
// instead of storing a mode with no credential behind it.
func TestHermesSectionRefusesHalfAnAccount(t *testing.T) {
	var saved []appSettings
	cfg := appConfig{
		src:          fixture(),
		channel:      channelDirectHermes,
		endpoint:     "http://127.0.0.1:9119",
		showHermes:   true,
		saveSettings: func(s appSettings) error { saved = append(saved, s); return nil },
	}
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformMacOS))

	a.Tap(settingsLabel)
	hermes := a.In(uitest.Under(a.Get(hermesSectionName)))
	hermes.Select(authModePasswordSegment)
	hermes.Type(hermesUserLabel, "alice")
	hermes.Tap(saveLabel)
	hermes.Expect(hermesAuthIncomplete)
	if len(saved) != 0 {
		t.Fatalf("Save stored %d document(s) with half an account", len(saved))
	}

	// With both fields the same Save goes through, and the sentence goes away.
	hermes.Type(hermesPassLabel, "hunter2")
	hermes.Tap(saveLabel)
	if len(saved) != 1 {
		t.Fatalf("Save stored %d document(s), want 1", len(saved))
	}
	if got := saved[0].Hermes; got.Username != "alice" || got.Password != "hunter2" {
		t.Errorf("stored account = %q/%q, want alice/hunter2", got.Username, got.Password)
	}
}

// TestAuthModeIndexRoundTrip: the picker's index and the settings value are
// inverses, and "auto" opens on Token — what an endpoint with no explicit choice
// has always meant.
func TestAuthModeIndexRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want int
	}{
		{"", 0},
		{"auto", 0},
		{"token", 0},
		{"password", 1},
		{"basic", 1},
	} {
		if got := authModeIndex(tc.mode); got != tc.want {
			t.Errorf("authModeIndex(%q) = %d, want %d", tc.mode, got, tc.want)
		}
	}
	for i, want := range map[int]string{0: authModeToken, 1: authModePassword} {
		if got := authModeAt(i); got != want {
			t.Errorf("authModeAt(%d) = %q, want %q", i, got, want)
		}
	}
}
