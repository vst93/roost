package hermes

// The account + password login, programmatically (docs/HERMES-API.md §3.2).
//
// A Hermes dashboard configured with `dashboard.basic_auth` publishes the
// provider `basic` on its public /api/status and offers an RFC 8252 native-app
// flow next to the browser one. Four routes, no browser:
//
//	GET  /auth/native/authorize?provider=basic&code_challenge=<S256>
//	       &code_challenge_method=S256&redirect_uri=http://127.0.0.1:<port>/cb&state=<s>
//	     → 302 /login + Set-Cookie (a cookie jar is mandatory: the pending
//	       authorization is keyed by a value in that cookie)
//	POST /auth/password-login   {"provider","username","password","next":""}
//	     → {"ok":true,"next":"http://127.0.0.1:<port>/cb?code=<gw_code>&state=<s>"}
//	       401 {"detail":"Invalid credentials"} · 429 rate limited (10/60s per IP)
//	POST /auth/native/token     {"code","code_verifier"}
//	     → {access_token, refresh_token, token_type:"Bearer", expires_at, provider, user_id}
//	POST /auth/native/refresh   {"refresh_token","provider"}
//	     → the same body · 401 {"error":"session_expired"} means: log in again
//
// The access token is a Bearer credential and is used exactly like the
// deployment session token (§3.1): REST with `Authorization: Bearer`, and the
// WebSocket through a one-shot ticket. It is never put in a `?token=` query —
// that URL ends up in access logs, and the token is a person's login.
//
// Verified against the 0.23.1 source (`hermes_cli/dashboard_auth/routes.py`) on
// 2026-11-16; the shapes are the routes' own bodies.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ProviderBasic is the provider name a `dashboard.basic_auth` deployment
// registers. It is also what /auth/password-login wants in `provider`.
const ProviderBasic = "basic"

// refreshLead is how early an access token is renewed. One minute: the token is
// good for the length the deployment chose, and a request that starts a second
// before expiry must not be the one that fails.
const refreshLead = 60 * time.Second

// authTimeout bounds one login step. A login is three round trips to a service
// the user just typed the address of; ten seconds is "not answering".
const authTimeout = 10 * time.Second

// pkcePair is one PKCE verifier and its S256 challenge.
type pkcePair struct {
	Verifier  string
	Challenge string
}

// newPKCE mints a verifier (RFC 7636: 43–128 chars of the unreserved set) and
// its S256 challenge. 32 random bytes base64url-encoded is 43 characters, the
// shortest the RFC allows and what most clients use.
func newPKCE() (pkcePair, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return pkcePair{}, fmt.Errorf("hermes: pkce: %w", err)
	}
	v := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(v))
	return pkcePair{
		Verifier:  v,
		Challenge: base64.RawURLEncoding.EncodeToString(sum[:]),
	}, nil
}

// randomState is the CSRF value the flow echoes back through `next`.
func randomState() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("hermes: state: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// loopbackRedirect picks a free loopback port for the redirect_uri. Nothing
// listens on it: the flow hands the code back in the POST's JSON body, and the
// service only validates that the URI is a canonical loopback one (RFC 8252).
// Binding :0 and closing is how a free port is found without guessing.
func loopbackRedirect() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("hermes: pick a loopback port: %w", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return fmt.Sprintf("http://127.0.0.1:%d/cb", port), nil
}

// AuthTokens is the body of /auth/native/token and /auth/native/refresh.
type AuthTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresAt    int64  `json:"expires_at"`
	Provider     string `json:"provider"`
	UserID       string `json:"user_id"`
}

// Cool-off windows for a refused password login (see Session.loginErr). Short
// for "that credential is not accepted", the service's own minute for a rate
// limit: a burst of reads must not spend the login budget faster than the
// service's window can refill it.
const (
	loginRefusalCoolOff   = 20 * time.Second
	loginRateLimitCoolOff = 60 * time.Second
)

// refusalCoolOff is how long a failed login is remembered. Zero means "not a
// refusal": a service that did not answer is a transport problem, and caching
// it would keep roost from noticing it came back.
func refusalCoolOff(err error) time.Duration {
	var he *HTTPError
	if !errors.As(err, &he) {
		return 0
	}
	if he.Status == http.StatusTooManyRequests {
		return loginRateLimitCoolOff
	}
	return loginRefusalCoolOff
}

// Session is one account + password login, kept alive: the access token, the
// refresh token, and the cookie jar the flow needs between its first two steps.
//
// It is shared by the REST client and the WebSocket of one endpoint (Config's
// Session field), so a hub and its feed do not log in twice.
type Session struct {
	base     string
	provider string
	username string
	password string

	hc  *http.Client
	jar http.CookieJar

	mu        sync.Mutex
	access    string
	refresh   string
	expiresAt time.Time
	// lastLogin is when the last full login started, for the rate-limit note.
	lastLogin time.Time
	// lastErr is the most recent login/refresh failure, kept so a 401 that was
	// really a failed login can be explained with the login's own words instead
	// of "the token was refused".
	lastErr error
	// loginErr/loginFailedAt/loginCoolOff remember a login the service refused
	// (M56-H28). Without them, every authenticated request after a wrong password
	// ran the whole four-step flow again — and `REST.get`'s one 401 retry doubled
	// that — so a burst of reads spent Hermes' 10-logins-per-minute-per-address
	// budget in a second. Refused or not, a password-login POST counts against it,
	// and the user's own dashboard login shares the same address.
	loginErr      error
	loginFailedAt time.Time
	loginCoolOff  time.Duration
	// logins counts full logins on this session; a caller that sees it grow
	// knows a password was typed (by roost) again.
	logins int
}

// NewSession builds a session for cfg. The HTTP client is roost's own: no proxy
// (D0 rule 2), no redirect following past the first hop (the login page redirect
// is the answer, not a step to walk), and a cookie jar because the pending
// authorization lives in one.
func NewSession(cfg Config) *Session {
	jar, _ := cookiejar.New(nil)
	return &Session{
		base:     cfg.URL,
		provider: ProviderBasic,
		username: cfg.Username,
		password: cfg.Password,
		jar:      jar,
		hc: &http.Client{
			Jar: jar,
			Transport: &http.Transport{
				Proxy:               nil,
				MaxIdleConnsPerHost: 2,
				IdleConnTimeout:     30 * time.Second,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		refresh: cfg.RefreshToken,
	}
}

// Logins reports how many full password logins this session performed. It is a
// diagnostic (a CLI banner says "logged in"), never a secret.
func (s *Session) Logins() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logins
}

// setLastErr records why the most recent login or refresh failed. It is read by
// LastErr and never returned instead of a transport error.
func (s *Session) setLastErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastErr = err
}

// LastErr is the most recent login/refresh failure (nil after a success). A 401
// on an ordinary request can be the *symptom* of it, and the settings panel
// shows this one because it says what to fix.
func (s *Session) LastErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// Token returns a usable Bearer token, logging in or refreshing as needed. The
// returned token is safe to send; it is never logged by this package.
func (s *Session) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.access != "" && time.Now().Add(refreshLead).Before(s.expiresAt) {
		return s.access, nil
	}
	// A refused login stands until its cool-off is over: the next request asks
	// the same question with the same answer, and the question is rate-limited.
	if s.loginErr != nil {
		if time.Since(s.loginFailedAt) < s.loginCoolOff {
			return "", s.loginErr
		}
		s.loginErr = nil
	}
	if s.refresh != "" {
		tok, err := s.refreshLocked(ctx)
		if err == nil {
			return tok, nil
		}
		// A refresh that the service refuses (session_expired, revoked) is the
		// one case a password login fixes; an unreachable service is not.
		var he *HTTPError
		if !errors.As(err, &he) || (he.Status != http.StatusUnauthorized && he.Status != http.StatusForbidden) {
			return "", err
		}
	}
	tok, err := s.loginLocked(ctx)
	if err != nil {
		if cool := refusalCoolOff(err); cool > 0 {
			s.loginErr, s.loginFailedAt, s.loginCoolOff = err, time.Now(), cool
		}
	}
	return tok, err
}

// Invalidate drops the cached access token so the next Token() renews it. A
// 401 from an ordinary request is the caller's signal that this happened
// out of band (the token was revoked, or the deployment rotated its secret).
func (s *Session) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.access = ""
}

// RefreshToken is the token a settings file may store so a restart does not need
// the password again. "" when this session has none.
func (s *Session) RefreshToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refresh
}

// loginLocked runs the four-step flow. The caller holds the lock.
func (s *Session) loginLocked(ctx context.Context) (string, error) {
	if s.username == "" || s.password == "" {
		return "", errors.New("hermes: auth mode password needs a username and a password " +
			"(settings → Hermes → Account, or $ROOST_HERMES_USERNAME / $ROOST_HERMES_PASSWORD)")
	}
	if s.base == "" {
		return "", errors.New("hermes: no base URL configured")
	}
	s.lastLogin = time.Now()
	s.logins++

	redirect, err := loopbackRedirect()
	if err != nil {
		return "", err
	}
	state, err := randomState()
	if err != nil {
		return "", err
	}
	pkce, err := newPKCE()
	if err != nil {
		return "", err
	}
	if err := s.authorize(ctx, redirect, state, pkce.Challenge); err != nil {
		return "", err
	}
	gwCode, err := s.passwordLogin(ctx, state)
	if err != nil {
		return "", err
	}
	tok, err := s.exchange(ctx, gwCode, pkce.Verifier)
	if err != nil {
		return "", err
	}
	s.adopt(tok)
	s.lastErr = nil
	return s.access, nil
}

// authorize starts the native flow. A password provider answers 302 to /login
// and sets the PKCE cookie; a 200 (the provider chooser) is accepted too, because
// what matters is the cookie, and the flow is explicit about its provider.
func (s *Session) authorize(ctx context.Context, redirect, state, challenge string) error {
	q := url.Values{}
	q.Set("provider", s.provider)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		s.base+"/auth/native/authorize?"+q.Encode(), nil)
	if err != nil {
		return fmt.Errorf("hermes: build native authorize: %w", err)
	}
	req.Header.Set("Accept", "text/html,application/json")
	resp, err := s.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch resp.StatusCode {
	case http.StatusOK, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect:
		return nil
	}
	return httpError(http.MethodGet, "/auth/native/authorize", resp, nil)
}

// passwordLogin posts the credentials on the jar's cookie. The service answers
// `{"ok":true,"next":"<redirect_uri>?code=…&state=…"}`; a 401 is the service's
// generic "Invalid credentials" (no username oracle), a 429 is the per-IP rate
// limit, which is a thing to say out loud rather than retry.
func (s *Session) passwordLogin(ctx context.Context, state string) (string, error) {
	body, err := json.Marshal(map[string]string{
		"provider": s.provider,
		"username": s.username,
		"password": s.password,
		"next":     "",
	})
	if err != nil {
		return "", fmt.Errorf("hermes: encode login: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/auth/password-login", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("hermes: build password login: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := s.do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if readErr != nil {
		return "", fmt.Errorf("hermes: password login: read body: %w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", httpError(http.MethodPost, "/auth/password-login", resp, raw)
	}
	var out struct {
		OK   bool   `json:"ok"`
		Next string `json:"next"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("hermes: password login: decode: %w (body: %s)", err, truncateBody(raw, 300))
	}
	if !out.OK || out.Next == "" {
		return "", fmt.Errorf("hermes: password login: the service accepted the credentials but "+
			"returned no authorization code (body: %s)", truncateBody(raw, 300))
	}
	return codeFromNext(out.Next, state)
}

// codeFromNext pulls the gateway code out of the loopback redirect the service
// built, and checks the state it echoed is the one we sent. A mismatch means the
// answer belongs to another flow (or someone is guessing), and is refused rather
// than redeemed.
func codeFromNext(next, wantState string) (string, error) {
	u, err := url.Parse(next)
	if err != nil {
		return "", fmt.Errorf("hermes: password login: unparsable redirect %q: %w", next, err)
	}
	code := u.Query().Get("code")
	if code == "" {
		return "", fmt.Errorf("hermes: password login: the redirect %q carries no code", next)
	}
	if got := u.Query().Get("state"); got != wantState {
		return "", fmt.Errorf("hermes: password login: state mismatch (sent %q, got %q)", wantState, got)
	}
	return code, nil
}

// exchange redeems the one-time code for the token pair.
func (s *Session) exchange(ctx context.Context, code, verifier string) (AuthTokens, error) {
	var tok AuthTokens
	raw, err := s.postJSON(ctx, "/auth/native/token", map[string]string{
		"code":          code,
		"code_verifier": verifier,
	})
	if err != nil {
		return tok, err
	}
	if err := json.Unmarshal(raw, &tok); err != nil {
		return tok, fmt.Errorf("hermes: native token: decode: %w (body: %s)", err, truncateBody(raw, 300))
	}
	if tok.AccessToken == "" {
		return tok, fmt.Errorf("hermes: native token: the service answered without an access token (body: %s)",
			truncateBody(raw, 300))
	}
	return tok, nil
}

// refreshLocked rotates the refresh token. The caller holds the lock.
func (s *Session) refreshLocked(ctx context.Context) (string, error) {
	var tok AuthTokens
	raw, err := s.postJSON(ctx, "/auth/native/refresh", map[string]string{
		"refresh_token": s.refresh,
		"provider":      s.provider,
	})
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(raw, &tok); err != nil {
		return "", fmt.Errorf("hermes: native refresh: decode: %w (body: %s)", err, truncateBody(raw, 300))
	}
	if tok.AccessToken == "" {
		return "", fmt.Errorf("hermes: native refresh: the service answered without an access token (body: %s)",
			truncateBody(raw, 300))
	}
	s.adopt(tok)
	s.lastErr = nil
	return s.access, nil
}

// adopt installs a token pair. An answer without expires_at (or with 0) is
// treated as short-lived: renewing early costs one request, using an expired
// token costs a confusing 401.
func (s *Session) adopt(tok AuthTokens) {
	s.access = tok.AccessToken
	if tok.RefreshToken != "" {
		s.refresh = tok.RefreshToken
	}
	if tok.ExpiresAt > 0 {
		s.expiresAt = time.Unix(tok.ExpiresAt, 0)
	} else {
		s.expiresAt = time.Now().Add(refreshLead)
	}
	// A token is in hand: whatever was refused before is no longer the answer.
	s.loginErr = nil
}

// postJSON posts one JSON object with the session's jar and returns the body of
// a 2xx answer; a non-2xx becomes an *HTTPError, which the auth hint and the
// settings panel already know how to explain.
func (s *Session) postJSON(ctx context.Context, path string, payload any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("hermes: encode %s: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("hermes: build %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := s.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if readErr != nil {
		return nil, fmt.Errorf("hermes: POST %s: read body: %w", path, readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, httpError(http.MethodPost, path, resp, raw)
	}
	return raw, nil
}

// do performs one request with the auth timeout, mapping a transport failure
// onto the unreachable error every caller already understands.
func (s *Session) do(req *http.Request) (*http.Response, error) {
	if _, ok := req.Context().Deadline(); !ok {
		ctx, cancel := context.WithTimeout(req.Context(), authTimeout)
		defer cancel()
		req = req.WithContext(ctx)
	}
	resp, err := s.hc.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return nil, fmt.Errorf("hermes: %s %s: %w", req.Method, req.URL.Path, req.Context().Err())
		}
		return nil, &UnreachableError{URL: s.base, Err: err}
	}
	return resp, nil
}

// httpError builds the error shape the rest of the package reports, with the
// service's own detail preserved (a 429's "Too many login attempts" is the whole
// point of the message).
func httpError(method, path string, resp *http.Response, body []byte) error {
	return &HTTPError{
		Method: method,
		Path:   path,
		Status: resp.StatusCode,
		Body:   truncateBody(body, 300),
		Detail: detailOf(body),
	}
}

// LoginHint explains a failed password login with the service's own words. It is
// deliberately narrow: only the failures a person can act on get their own
// sentence, everything else keeps the transport's text (guessing hides a real
// cause).
func LoginHint(err error) string {
	if err == nil {
		return ""
	}
	var he *HTTPError
	if errors.As(err, &he) {
		switch he.Status {
		case http.StatusUnauthorized:
			return "the service refused that username and password (dashboard.basic_auth in the " +
				"instance's config); check them in settings → Hermes → Account"
		case http.StatusTooManyRequests:
			return "the service is rate limiting logins (10 attempts per minute per address); " +
				"wait a minute and try again"
		case http.StatusNotFound:
			return "this instance has no password provider: its /api/status does not list `basic`, " +
				"so use the deployment session token instead (settings → Hermes → Token)"
		}
	}
	if IsUnreachable(err) {
		return ""
	}
	return ""
}

// HasPasswordCreds reports whether cfg carries what a password login needs.
func (c Config) HasPasswordCreds() bool {
	return strings.TrimSpace(c.Username) != "" && c.Password != ""
}
