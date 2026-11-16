package hermes

// The account + password login (M51-H23), against a fake dashboard that speaks
// the four routes' real shapes (docs/HERMES-API.md §3.2). What is pinned here is
// the *flow*, because that is what roost could not do before:
//
//	authorize → cookie set, challenge recorded
//	password-login → cookie carried, code handed back in `next`
//	native/token → verifier checked against the challenge, tokens returned
//	native/refresh → a rotated pair, or 401 session_expired
//
// The fake is a real HTTP server, not a stub: the cookie jar, the redirect URI,
// the state echo and the S256 check are all exercised the way the service does
// them.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDashboard is a Hermes instance with `dashboard.basic_auth` configured: the
// native PKCE flow, the password form, and a gated /api that wants Bearer.
type fakeDashboard struct {
	*httptest.Server

	user, pass string

	mu sync.Mutex
	// challenges maps broker state → the S256 challenge the authorize call sent.
	challenges map[string]string
	// redirects maps broker state → the loopback redirect_uri.
	redirects map[string]string
	// codes maps a minted gateway code → the challenge it must be redeemed with.
	codes map[string]string
	// access is the one token the gated API accepts; refresh rotates it.
	access   string
	refresh  string
	logins   int
	refreshN int
	// ttl is what native/token reports as expires_at (unix seconds).
	ttl time.Duration
	// rejectRefresh makes refresh answer 401 session_expired.
	rejectRefresh bool
	// denyAll refuses every gated request whatever the token is: the shape of a
	// credential the deployment revoked for good.
	denyAll bool
	// tickets counts ws-ticket mints, so a test can prove the WebSocket went
	// through the ticket route without standing up a real gateway.
	tickets int
	// pwAttempts counts every POST to /auth/password-login, accepted or refused.
	// That route is what the service rate-limits (10 per minute per address), so
	// a burst of reads must not turn into a burst of attempts (M56-H28).
	pwAttempts int
}

func newFakeDashboard(t *testing.T, user, pass string) *fakeDashboard {
	t.Helper()
	f := &fakeDashboard{
		user:       user,
		pass:       pass,
		challenges: map[string]string{},
		redirects:  map[string]string{},
		codes:      map[string]string{},
		ttl:        10 * time.Minute,
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.Server.Close)
	return f
}

func (f *fakeDashboard) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/status":
		_, _ = w.Write([]byte(`{"version":"0.23.1","auth_required":true,` +
			`"auth_providers":["basic"],"auth_flows":["cookie","native_pkce"]}`))
	case "/api/health":
		_, _ = w.Write([]byte(`{"ok":true,"version":"0.23.1","auth_required":true}`))
	case "/auth/native/authorize":
		f.authorize(w, r)
	case "/auth/password-login":
		f.passwordLogin(w, r)
	case "/auth/native/token":
		f.token(w, r)
	case "/auth/native/refresh":
		f.refreshToken(w, r)
	case "/api/auth/ws-ticket":
		if !f.accepts(r) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthenticated","detail":"Unauthorized","reason":"no_cookie","login_url":"/login"}`))
			return
		}
		f.mu.Lock()
		f.tickets++
		f.mu.Unlock()
		_, _ = w.Write([]byte(`{"ticket":"tk-1","ttl_seconds":30}`))
	case "/api/ws":
		// A real upgrade needs a real gateway; what matters here is that the
		// ticket was the credential (and that no token was in the URL).
		if r.URL.Query().Get("ticket") != "tk-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"Unauthorized"}`))
			return
		}
		w.WriteHeader(http.StatusUpgradeRequired)
	default:
		if !f.accepts(r) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthenticated","detail":"Unauthorized","reason":"no_cookie","login_url":"/login"}`))
			return
		}
		_, _ = w.Write([]byte(`{"sessions":[],"total":3}`))
	}
}

func (f *fakeDashboard) accepts(r *http.Request) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.denyAll {
		return false
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return f.access != "" && got == f.access
}

// authorize is the RFC 8252 step 1: validate the request the way the service
// does (S256, canonical loopback redirect), remember the challenge keyed by a
// broker state, and set the PKCE cookie the next step needs.
func (f *fakeDashboard) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("code_challenge_method") != "S256" {
		http.Error(w, "code_challenge_method must be S256", http.StatusBadRequest)
		return
	}
	if q.Get("code_challenge") == "" {
		http.Error(w, "code_challenge required", http.StatusBadRequest)
		return
	}
	if q.Get("provider") != ProviderBasic {
		http.Error(w, "Unknown provider: "+q.Get("provider"), http.StatusNotFound)
		return
	}
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || redirect.Scheme != "http" || redirect.Hostname() != "127.0.0.1" || redirect.Path != "/cb" {
		http.Error(w, "native redirect_uri must use a canonical loopback authority", http.StatusBadRequest)
		return
	}
	broker := "brk-" + q.Get("state")
	f.mu.Lock()
	f.challenges[broker] = q.Get("code_challenge")
	f.redirects[broker] = q.Get("redirect_uri")
	f.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "hermes_session_pkce", Value: broker, Path: "/"})
	http.Redirect(w, r, "/login", http.StatusFound)
}

// passwordLogin checks the credentials and the cookie, then answers with the
// loopback redirect carrying a one-time code — the shape the real route returns.
func (f *fakeDashboard) passwordLogin(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.pwAttempts++
	f.mu.Unlock()
	var body struct {
		Provider string `json:"provider"`
		Username string `json:"username"`
		Password string `json:"password"`
		Next     string `json:"next"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	cookie, err := r.Cookie("hermes_session_pkce")
	if err != nil || cookie.Value == "" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"Invalid credentials"}`))
		return
	}
	f.mu.Lock()
	challenge, ok := f.challenges[cookie.Value]
	redirect := f.redirects[cookie.Value]
	f.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"This native sign-in was started for a different provider"}`))
		return
	}
	if body.Username != f.user || body.Password != f.pass {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"Invalid credentials"}`))
		return
	}
	code := "gw-" + body.Username
	f.mu.Lock()
	f.codes[code] = challenge
	f.logins++
	f.mu.Unlock()
	next := fmt.Sprintf("%s?code=%s&state=%s", redirect, code, strings.TrimPrefix(cookie.Value, "brk-"))
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "next": next})
}

// token redeems a code with its verifier, checking the S256 challenge the way the
// service does (the code is consumed on every path, so a second attempt fails).
func (f *fakeDashboard) token(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code     string `json:"code"`
		Verifier string `json:"code_verifier"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	challenge, ok := f.codes[body.Code]
	delete(f.codes, body.Code)
	f.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"Invalid or expired authorization code."}`))
		return
	}
	sum := sha256.Sum256([]byte(body.Verifier))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"Invalid or expired authorization code."}`))
		return
	}
	f.mu.Lock()
	f.access = "at-" + body.Code
	f.refresh = "rt-" + body.Code
	f.mu.Unlock()
	f.writeTokens(w, body.Code)
}

func (f *fakeDashboard) refreshToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RefreshToken string `json:"refresh_token"`
		Provider     string `json:"provider"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	bad := f.rejectRefresh || body.RefreshToken == "" || body.RefreshToken != f.refresh
	if !bad {
		f.refreshN++
		f.access = fmt.Sprintf("at-refreshed-%d", f.refreshN)
		f.refresh = fmt.Sprintf("rt-refreshed-%d", f.refreshN)
	}
	f.mu.Unlock()
	if bad {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"session_expired","detail":"Refresh token expired or invalid; start a new sign-in."}`))
		return
	}
	f.writeTokens(w, fmt.Sprintf("refreshed-%d", f.refreshN))
}

func (f *fakeDashboard) writeTokens(w http.ResponseWriter, name string) {
	f.mu.Lock()
	body := map[string]any{
		"access_token":  f.access,
		"refresh_token": f.refresh,
		"token_type":    "Bearer",
		"expires_at":    time.Now().Add(f.ttl).Unix(),
		"provider":      ProviderBasic,
		"user_id":       "u-1",
	}
	f.mu.Unlock()
	_ = json.NewEncoder(w).Encode(body)
}

// passwordConfig is a Config in password mode pointing at the fake.
func passwordConfig(f *fakeDashboard, user, pass string) Config {
	return Config{URL: f.URL, AuthMode: AuthPassword, Username: user, Password: pass}
}

// TestPasswordLoginWalksTheFourRoutes: the whole flow, with the S256 challenge
// checked by the fake. A token that came out of it must be a Bearer the gated API
// accepts — that is what "the login worked" means.
func TestPasswordLoginWalksTheFourRoutes(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	cfg := passwordConfig(f, "alice", "hunter2")
	s := NewSession(cfg)

	tok, err := s.Token(context.Background())
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok == "" {
		t.Fatal("Token returned an empty access token")
	}
	if s.Logins() != 1 {
		t.Errorf("logins = %d, want 1", s.Logins())
	}
	if got := s.RefreshToken(); got == "" {
		t.Error("no refresh token was kept; a restart would need the password again")
	}
	// The gated API accepts it.
	rest := NewREST(Config{URL: f.URL, Session: s})
	if _, total, err := rest.SessionsPage(context.Background(), 1, nil); err != nil {
		t.Fatalf("SessionsPage with the login's token: %v", err)
	} else if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	// The token is cached: a second call must not log in again.
	if _, err := s.Token(context.Background()); err != nil {
		t.Fatalf("Token (cached): %v", err)
	}
	if s.Logins() != 1 {
		t.Errorf("logins = %d, want 1 (the token was cached)", s.Logins())
	}
}

// TestPasswordLoginRefusedCredentials: a wrong password is the service's own 401,
// and the hint says which setting to fix — not "paste a token".
func TestPasswordLoginRefusedCredentials(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	s := NewSession(passwordConfig(f, "alice", "wrong"))
	_, err := s.Token(context.Background())
	if err == nil {
		t.Fatal("Token succeeded with a wrong password")
	}
	if !IsUnauthorized(err) {
		t.Errorf("err = %v, want a 401", err)
	}
	hint := LoginHint(err)
	for _, want := range []string{"refused that username and password", "settings → Hermes → Account"} {
		if !strings.Contains(hint, want) {
			t.Errorf("hint = %q, want it to contain %q", hint, want)
		}
	}
	if strings.Contains(hint, "hunter2") || strings.Contains(hint, "wrong") {
		t.Errorf("hint leaked a credential: %q", hint)
	}
}

// TestPasswordLoginRateLimited: 429 is a thing to say out loud, not to retry.
func TestPasswordLoginRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/password-login" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"detail":"Too many login attempts. Try again shortly."}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	s := NewSession(Config{URL: srv.URL, Username: "a", Password: "b"})
	_, err := s.Token(context.Background())
	if err == nil {
		t.Fatal("Token succeeded under a rate limit")
	}
	if hint := LoginHint(err); !strings.Contains(hint, "rate limiting logins") {
		t.Errorf("hint = %q, want the rate-limit sentence", hint)
	}
}

// TestSessionRefreshesBeforeExpiry: a token near its expiry is renewed instead of
// sent, and a renewal rotates the pair.
func TestSessionRefreshesBeforeExpiry(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	f.ttl = 10 * time.Second // inside refreshLead (60s): every call renews
	s := NewSession(passwordConfig(f, "alice", "hunter2"))
	first, err := s.Token(context.Background())
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	second, err := s.Token(context.Background())
	if err != nil {
		t.Fatalf("Token (refresh): %v", err)
	}
	if first == second {
		t.Errorf("token did not rotate (%q both times)", first)
	}
	if s.Logins() != 1 {
		t.Errorf("logins = %d, want 1 (the refresh must not re-login)", s.Logins())
	}
	if f.refreshN != 1 {
		t.Errorf("refreshes = %d, want 1", f.refreshN)
	}
}

// TestSessionRelogsInWhenTheRefreshTokenIsRefused: session_expired means "start a
// new sign-in", which is exactly one more password login — not an infinite loop.
func TestSessionRelogsInWhenTheRefreshTokenIsRefused(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	f.ttl = 10 * time.Second
	s := NewSession(passwordConfig(f, "alice", "hunter2"))
	if _, err := s.Token(context.Background()); err != nil {
		t.Fatalf("Token: %v", err)
	}
	f.mu.Lock()
	f.rejectRefresh = true
	f.mu.Unlock()
	if _, err := s.Token(context.Background()); err != nil {
		t.Fatalf("Token after a refused refresh: %v", err)
	}
	if s.Logins() != 2 {
		t.Errorf("logins = %d, want 2 (one more login after the refusal)", s.Logins())
	}
}

// attempts is the number of password-login POSTs the service saw. Every request
// to it counts against Hermes' 10-per-minute-per-address budget, refused or not.
func (f *fakeDashboard) attempts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pwAttempts
}

// TestARefusedLoginIsNotRetriedPerRequest: with a wrong password, a burst of
// reads must cost the service ONE refusal, not one per request. Each read is a
// get + the 401 retry, so the pre-M56 shape spent two logins per call — eight
// for these four — and the user's own dashboard login shares that budget.
func TestARefusedLoginIsNotRetriedPerRequest(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	// Prepare is what the adapter's Open does: one Session for the endpoint, the
	// shape the CLI and the hub actually run.
	rest := NewREST(passwordConfig(f, "alice", "wrong").Prepare())
	for i := 0; i < 4; i++ {
		if _, _, err := rest.SessionsPage(context.Background(), 1, nil); err == nil {
			t.Fatalf("read %d succeeded with a wrong password", i)
		}
	}
	if got := f.attempts(); got != 1 {
		t.Errorf("password-login attempts = %d, want 1 (a refused login is remembered, not repeated)", got)
	}
}

// TestATransportFailureIsNotRememberedAsARefusal: a service that did not answer
// is not a credential that was refused. Caching it would keep roost from
// recovering when the service comes back.
func TestATransportFailureIsNotRememberedAsARefusal(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	s := NewSession(Config{URL: "http://127.0.0.1:1", AuthMode: AuthPassword, Username: "alice", Password: "hunter2"})
	_, err := s.Token(context.Background())
	if err == nil {
		t.Fatal("Token succeeded against a closed port")
	}
	if !IsUnreachable(err) {
		t.Errorf("failure = %v, want an unreachable service", err)
	}
	// The service is up now: the very next call must use it.
	s.base = f.URL
	if _, err := s.Token(context.Background()); err != nil {
		t.Fatalf("Token after the service came back: %v", err)
	}
}

// TestRefusalCoolOffWindows: a refused credential waits a short window; a rate
// limit waits the service's own minute. Both are decisions about the error, so
// they are testable without a clock.
func TestRefusalCoolOffWindows(t *testing.T) {
	unauthorized := &HTTPError{Status: http.StatusUnauthorized}
	limited := &HTTPError{Status: http.StatusTooManyRequests}
	if got := refusalCoolOff(unauthorized); got != loginRefusalCoolOff {
		t.Errorf("401 cool-off = %v, want %v", got, loginRefusalCoolOff)
	}
	if got := refusalCoolOff(limited); got != loginRateLimitCoolOff {
		t.Errorf("429 cool-off = %v, want %v", got, loginRateLimitCoolOff)
	}
	if got := refusalCoolOff(&UnreachableError{URL: "http://x"}); got != 0 {
		t.Errorf("unreachable cool-off = %v, want 0 (nothing was refused)", got)
	}
	if got := refusalCoolOff(nil); got != 0 {
		t.Errorf("nil cool-off = %v, want 0", got)
	}
}

// TestRESTRetriesOnceOn401InPasswordMode: an access token that expired between
// the check and the service's validation is renewed once, not surfaced.
func TestRESTRetriesOnceOn401InPasswordMode(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	s := NewSession(passwordConfig(f, "alice", "hunter2"))
	if _, err := s.Token(context.Background()); err != nil {
		t.Fatalf("Token: %v", err)
	}
	// Revoke out of band: the next request's token is refused.
	f.mu.Lock()
	f.access = "at-rotated-by-someone-else"
	f.mu.Unlock()
	rest := NewREST(Config{URL: f.URL, Session: s})
	if _, _, err := rest.SessionsPage(context.Background(), 1, nil); err != nil {
		t.Fatalf("SessionsPage after a stale token: %v", err)
	}
	// And a permanently refused credential is still an error after the one retry
	// (a refresh that also fails must not become an endless loop).
	f.mu.Lock()
	f.denyAll = true
	f.mu.Unlock()
	if _, _, err := rest.SessionsPage(context.Background(), 1, nil); err == nil {
		t.Fatal("SessionsPage succeeded with a credential the service never honours")
	}
}

// refusalStatus is the HTTP status the WebSocket handshake was refused with, or
// 0 when the error is not a status refusal.
//
// Why not strings.Contains(err.Error(), "401"): the message carries the URL, and
// a fake server on port 40167 makes that substring match a perfectly green dial
// failure (426). The gate caught it exactly once, on a random port, as
// "want the ticket route to have accepted the login" for an error that said
// "got 426" — a criterion that was wrong about the product (M77-D9).
func refusalStatus(err error) int {
	if err == nil {
		return 0
	}
	m := refusalStatusRe.FindStringSubmatch(err.Error())
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

var refusalStatusRe = regexp.MustCompile(`but got (\d{3})\b`)

// TestRefusalStatusIsNotFooledByAPort pins the difference: the whole reason the
// helper exists is one 100-port window of the ephemeral range.
func TestRefusalStatusIsNotFooledByAPort(t *testing.T) {
	cases := []struct {
		err  string
		want int
	}{
		{"hermes: cannot reach http://127.0.0.1:40167: failed to WebSocket dial: expected handshake response status code 101 but got 426 (HTTP 426)", 426},
		{"hermes: cannot reach http://127.0.0.1:9119: failed to WebSocket dial: expected handshake response status code 101 but got 401 (HTTP 401)", 401},
		{"hermes: cannot reach http://127.0.0.1:40167: context deadline exceeded", 0},
	}
	for _, c := range cases {
		if got := refusalStatus(errors.New(c.err)); got != c.want {
			t.Errorf("refusalStatus(%q) = %d, want %d", c.err, got, c.want)
		}
	}
	if got := refusalStatus(nil); got != 0 {
		t.Errorf("refusalStatus(nil) = %d, want 0", got)
	}
}

// TestDialUsesATicketInPasswordMode: an access token is a login and never goes in
// a query string, so the WebSocket always goes through the ticket route.
func TestDialUsesATicketInPasswordMode(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	s := NewSession(passwordConfig(f, "alice", "hunter2"))
	cfg := Config{URL: f.URL, Session: s}
	// No gateway behind the fake: the upgrade fails, but the ticket was minted,
	// which is the decision this pins.
	_, err := Dial(context.Background(), cfg, Handlers{})
	if err == nil {
		t.Fatal("Dial succeeded against a server with no WebSocket route")
	}
	if refusalStatus(err) == 401 {
		t.Errorf("err = %v, want the ticket route to have accepted the login", err)
	}
	f.mu.Lock()
	minted := f.tickets
	f.mu.Unlock()
	if minted != 1 {
		t.Errorf("tickets minted = %d, want 1 (the WebSocket must go through the ticket route)", minted)
	}
	if got, want := cfg.Session.Logins(), 1; got != want {
		t.Errorf("logins = %d, want %d (one login for both halves)", got, want)
	}
}

// TestWsURLNeverCarriesAnAccessToken is the structural version of the rule: the
// ticket parameter is what password mode uses, and the URL it builds has no
// token in it.
func TestWsURLNeverCarriesAnAccessToken(t *testing.T) {
	cfg := Config{URL: "https://her.example.test", Session: NewSession(Config{URL: "https://her.example.test"})}
	got, err := wsURL(cfg, "ticket", "tk-1")
	if err != nil {
		t.Fatalf("wsURL: %v", err)
	}
	if strings.Contains(got, "token=") {
		t.Errorf("url = %q, want no token parameter", got)
	}
	if !strings.Contains(got, "ticket=tk-1") {
		t.Errorf("url = %q, want the ticket", got)
	}
}

// TestLoginNeedsBothFields: a mode without a credential is refused in one
// sentence that names the setting, before any request is made.
func TestLoginNeedsBothFields(t *testing.T) {
	s := NewSession(Config{URL: "https://her.example.test", Username: "alice"})
	_, err := s.Token(context.Background())
	if err == nil {
		t.Fatal("Token succeeded with no password")
	}
	for _, want := range []string{"needs a username and a password", "settings → Hermes → Account"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to contain %q", err, want)
		}
	}
}

// TestCodeFromNextChecksState: the answer must be the flow we started. A state
// that does not match is refused before the code is redeemed (an attacker who
// can post a login cannot hand us someone else's code).
func TestCodeFromNextChecksState(t *testing.T) {
	code, err := codeFromNext("http://127.0.0.1:5555/cb?code=gw-1&state=abc", "abc")
	if err != nil {
		t.Fatalf("codeFromNext: %v", err)
	}
	if code != "gw-1" {
		t.Errorf("code = %q, want gw-1", code)
	}
	for _, tc := range []struct{ next, want string }{
		{"http://127.0.0.1:5555/cb?code=gw-1&state=other", "state mismatch"},
		{"http://127.0.0.1:5555/cb?state=abc", "carries no code"},
		{"://bad", "unparsable"},
	} {
		_, err := codeFromNext(tc.next, "abc")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("codeFromNext(%q) = %v, want %q", tc.next, err, tc.want)
		}
	}
}

// TestPKCEPairIsS256: the challenge must be the S256 of the verifier, and the
// verifier must be the RFC's 43 characters.
func TestPKCEPairIsS256(t *testing.T) {
	p, err := newPKCE()
	if err != nil {
		t.Fatalf("newPKCE: %v", err)
	}
	if len(p.Verifier) != 43 {
		t.Errorf("verifier length = %d, want 43", len(p.Verifier))
	}
	sum := sha256.Sum256([]byte(p.Verifier))
	if want := base64.RawURLEncoding.EncodeToString(sum[:]); p.Challenge != want {
		t.Errorf("challenge = %q, want %q", p.Challenge, want)
	}
	q, err := newPKCE()
	if err != nil {
		t.Fatalf("newPKCE: %v", err)
	}
	if q.Verifier == p.Verifier {
		t.Error("two PKCE pairs used the same verifier")
	}
}

// TestUnauthorizedHintInPasswordModeSaysWhatToFix: a 401 while the login itself
// failed explains the login, and a 401 with a login that worked explains the
// token — the two are different mistakes.
func TestUnauthorizedHintInPasswordModeSaysWhatToFix(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	t.Run("the login failed", func(t *testing.T) {
		s := NewSession(passwordConfig(f, "alice", "wrong"))
		_, loginErr := s.Token(context.Background())
		if loginErr == nil {
			t.Fatal("the wrong password was accepted")
		}
		s.setLastErr(loginErr)
		cfg := Config{URL: f.URL, AuthMode: AuthPassword, Session: s}
		hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, loginErr)
		if !ok {
			t.Fatal("no hint for a failed login")
		}
		if !strings.Contains(hint, "refused that username and password") {
			t.Errorf("hint = %q, want the credentials sentence", hint)
		}
	})
	t.Run("the login worked and the token is stale", func(t *testing.T) {
		s := NewSession(passwordConfig(f, "alice", "hunter2"))
		if _, err := s.Token(context.Background()); err != nil {
			t.Fatalf("Token: %v", err)
		}
		cfg := Config{URL: f.URL, AuthMode: AuthPassword, Session: s}
		refusal := &HTTPError{Method: "GET", Path: "/api/sessions", Status: 401,
			Body: `{"error":"session_expired","reason":"invalid_or_expired_session"}`}
		hint, ok := NewREST(cfg).UnauthorizedHint(context.Background(), cfg, refusal)
		if !ok {
			t.Fatal("no hint for a refused access token")
		}
		for _, want := range []string{"account + password login was refused", "auth_providers: basic"} {
			if !strings.Contains(hint, want) {
				t.Errorf("hint = %q, want it to contain %q", hint, want)
			}
		}
		if strings.Contains(hint, "at-") {
			t.Errorf("hint leaked a token: %q", hint)
		}
	})
}

// TestPasswordModeSendsBearerEvenOnLoopback: an access token is a gate
// credential, so the legacy header has no meaning for it.
func TestPasswordModeSendsBearerEvenOnLoopback(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	s := NewSession(passwordConfig(f, "alice", "hunter2"))
	rest := NewREST(Config{URL: f.URL, Session: s})
	if !rest.loopback {
		t.Fatal("httptest is loopback; the test is not exercising the local shape")
	}
	req, err := http.NewRequest(http.MethodGet, f.URL+"/api/sessions", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	rest.Authorize(req)
	if got := req.Header.Get("X-Hermes-Session-Token"); got != "" {
		t.Errorf("X-Hermes-Session-Token = %q, want none in password mode", got)
	}
	if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "Bearer at-") {
		t.Errorf("Authorization = %q, want the session's Bearer", got)
	}
}

// TestCredentialKindNamesPasswordMode: the banner and the panel say "account +
// password" instead of claiming a session token.
func TestCredentialKindNamesPasswordMode(t *testing.T) {
	cfg := Config{URL: "https://her.example.test", Session: NewSession(Config{URL: "https://her.example.test"})}
	if got := CredentialKind(cfg); !strings.Contains(got, "account + password") {
		t.Errorf("kind = %q, want account + password", got)
	}
}

// TestLoginErrorsAreNotUnreachable is the one distinction the settings panel acts
// on: a refused credential is the service answering, not a service that is down.
func TestLoginErrorsAreNotUnreachable(t *testing.T) {
	f := newFakeDashboard(t, "alice", "hunter2")
	s := NewSession(passwordConfig(f, "alice", "wrong"))
	_, err := s.Token(context.Background())
	if err == nil {
		t.Fatal("the wrong password was accepted")
	}
	if IsUnreachable(err) {
		t.Errorf("err = %v, want a refusal, not an unreachable service", err)
	}
	var he *HTTPError
	if !errors.As(err, &he) {
		t.Fatalf("err = %T, want an *HTTPError", err)
	}
	if he.Status != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", he.Status)
	}
	if !strings.Contains(he.Detail, "Invalid credentials") {
		t.Errorf("detail = %q, want the service's own words", he.Detail)
	}
}
