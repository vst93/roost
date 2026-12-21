package hermes

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// loginState is the account + password flow, done programmatically as RFC 8252
// describes, with no browser: the four steps are authorize (PKCE challenge and
// a cookie), password-login (credentials and the code), token (code and
// verifier), and refresh.
//
// The details that took a real instance to learn are kept here, next to the
// code that depends on them:
//
//   - the pending authorization lives in a cookie, so a jar shared by steps 1
//     and 2 is not optional;
//   - the redirect URI must be canonical loopback (127.0.0.1, not localhost);
//   - the access token is a gate credential, so it is Bearer everywhere and
//     never goes in a WebSocket query string.
type loginState struct {
	cfg Config

	mu      sync.Mutex
	access  string
	refresh string
	expires time.Time
	lastErr error
	// cooldown keeps a rejected login from being retried in a loop: the
	// password route is rate limited per address, and that budget belongs to
	// the person's own dashboard too.
	cooldown time.Time
	jar      *cookiejarHolder
}

type cookiejarHolder struct{ jar http.CookieJar }

// newLoginState prepares the account flow.
func newLoginState(cfg Config) *loginState {
	return &loginState{cfg: cfg}
}

// Token returns a usable access token, logging in or refreshing as needed.
func (l *loginState) Token(ctx context.Context) (string, error) {
	l.mu.Lock()
	if l.access != "" && time.Now().Before(l.expires.Add(-60*time.Second)) {
		tok := l.access
		l.mu.Unlock()
		return tok, nil
	}
	if l.access != "" && l.refresh != "" {
		l.mu.Unlock()
		if err := l.doRefresh(ctx); err == nil {
			l.mu.Lock()
			tok := l.access
			l.mu.Unlock()
			return tok, nil
		}
		l.mu.Lock()
		l.access, l.refresh = "", ""
		l.mu.Unlock()
	}
	l.mu.Unlock()
	if err := l.login(ctx); err != nil {
		return "", err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.access, nil
}

// Invalidate forgets the current token, so the next call logs in again.
func (l *loginState) Invalidate() {
	l.mu.Lock()
	l.access, l.expires = "", time.Time{}
	l.mu.Unlock()
}

// setErr records why a login attempt failed. The reason is re-reported while the
// cooldown lasts, so a settings screen that retries during it sees the same cause
// instead of a generic "cooling down".
func (l *loginState) setErr(err error) {
	l.mu.Lock()
	l.lastErr = err
	l.mu.Unlock()
}

func (l *loginState) login(ctx context.Context) error {
	l.mu.Lock()
	if time.Now().Before(l.cooldown) {
		err := l.lastErr
		l.mu.Unlock()
		if err != nil {
			return err
		}
		return fmt.Errorf("hermes: sign-in is cooling down after a rejection")
	}
	l.mu.Unlock()

	jar, _ := newJar()
	hc := &http.Client{Timeout: 25 * time.Second, Jar: jar, Transport: l.transport()}

	verifier, challenge, err := pkce()
	if err != nil {
		return err
	}
	state, err := randomState()
	if err != nil {
		return err
	}
	redirect, err := loopbackRedirect()
	if err != nil {
		return err
	}

	base := strings.TrimSuffix(l.cfg.BaseURL, "/")
	// Step 1: the authorize request sets the pending authorization cookie and
	// answers with a redirect to the login page, which the client does not
	// follow (there is nothing to see there).
	q := url.Values{}
	q.Set("provider", "basic")
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/auth/native/authorize?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return &Unreachable{Addr: l.cfg.BaseURL, Err: err}
	}
	drain(resp.Body)
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		if resp.StatusCode == 404 {
			return fmt.Errorf("hermes: this instance has no account sign-in (GET /auth/native/authorize: 404)")
		}
		return fmt.Errorf("hermes: authorize: HTTP %d", resp.StatusCode)
	}

	// Step 2: the credentials, with the cookie jar carrying the pending
	// authorization.
	payload, _ := json.Marshal(map[string]any{
		"provider": "basic",
		"username": l.cfg.User,
		"password": l.cfg.Pass,
		"next":     "",
	})
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, base+"/auth/password-login", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err = hc.Do(req)
	if err != nil {
		return &Unreachable{Addr: l.cfg.BaseURL, Err: err}
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	drain(resp.Body)
	if resp.StatusCode == http.StatusUnauthorized {
		l.cool(20 * time.Second)
		err := fmt.Errorf("hermes: the username or password was refused")
		l.setErr(err)
		return err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		l.cool(60 * time.Second)
		err := fmt.Errorf("hermes: too many sign-in attempts; wait a minute and try again")
		l.setErr(err)
		return err
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("hermes: sign-in: HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
		l.setErr(err)
		return err
	}
	var step2 struct {
		OK   bool   `json:"ok"`
		Next string `json:"next"`
	}
	if err := json.Unmarshal(body, &step2); err != nil {
		return fmt.Errorf("hermes: sign-in answer: %w", err)
	}
	code, gotState, err := codeFromNext(step2.Next)
	if err != nil {
		return err
	}
	if gotState != state {
		return fmt.Errorf("hermes: sign-in came back for a different request")
	}

	// Step 3: the code and the verifier become tokens.
	payload, _ = json.Marshal(map[string]any{"code": code, "code_verifier": verifier})
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, base+"/auth/native/token", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err = hc.Do(req)
	if err != nil {
		return &Unreachable{Addr: l.cfg.BaseURL, Err: err}
	}
	body, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	drain(resp.Body)
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("hermes: token exchange: HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
		l.setErr(err)
		return err
	}
	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return fmt.Errorf("hermes: token answer: %w", err)
	}
	if tok.AccessToken == "" {
		return fmt.Errorf("hermes: token answer carried no access token")
	}
	l.mu.Lock()
	l.access, l.refresh = tok.AccessToken, tok.RefreshToken
	l.expires = tok.expiry()
	l.lastErr = nil
	l.jar = &cookiejarHolder{jar: jar}
	l.mu.Unlock()
	return nil
}

func (l *loginState) doRefresh(ctx context.Context) error {
	l.mu.Lock()
	refresh := l.refresh
	l.mu.Unlock()
	if refresh == "" {
		return fmt.Errorf("hermes: no refresh token")
	}
	base := strings.TrimSuffix(l.cfg.BaseURL, "/")
	payload, _ := json.Marshal(map[string]any{"refresh_token": refresh, "provider": "basic"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/auth/native/refresh", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := l.http().Do(req)
	if err != nil {
		return &Unreachable{Addr: l.cfg.BaseURL, Err: err}
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	drain(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hermes: refresh: HTTP %d", resp.StatusCode)
	}
	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return err
	}
	if tok.AccessToken == "" {
		return fmt.Errorf("hermes: refresh carried no access token")
	}
	l.mu.Lock()
	l.access = tok.AccessToken
	if tok.RefreshToken != "" {
		l.refresh = tok.RefreshToken
	}
	l.expires = tok.expiry()
	l.mu.Unlock()
	return nil
}

func (l *loginState) transport() *http.Transport {
	tr := &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 2, IdleConnTimeout: 60 * time.Second}
	// The sign-in flow uses the same tunnel as the connection it signs in to:
	// building a plain transport here would dial 127.0.0.1 locally over SSH or
	// a relay instead of asking the remote gateway.
	if l.cfg.DialContext != nil {
		tr.DialContext = l.cfg.DialContext
	}
	return tr
}

func (l *loginState) http() *http.Client {
	l.mu.Lock()
	jar := l.jar
	l.mu.Unlock()
	c := &http.Client{Timeout: 25 * time.Second, Transport: l.transport()}
	if jar != nil {
		c.Jar = jar.jar
	}
	return c
}

func (l *loginState) cool(d time.Duration) {
	l.mu.Lock()
	l.cooldown = time.Now().Add(d)
	l.mu.Unlock()
}

type tokenResponse struct {
	AccessToken  string  `json:"access_token"`
	RefreshToken string  `json:"refresh_token"`
	TokenType    string  `json:"token_type"`
	ExpiresAt    float64 `json:"expires_at"`
	ExpiresIn    float64 `json:"expires_in"`
}

func (t tokenResponse) expiry() time.Time {
	if t.ExpiresAt > 0 {
		return time.Unix(int64(t.ExpiresAt), 0)
	}
	if t.ExpiresIn > 0 {
		return time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
	}
	return time.Now().Add(30 * time.Minute)
}

// Unreachable is "nothing answered at this address".
type Unreachable struct {
	Addr string
	Err  error
}

func (e *Unreachable) Error() string { return fmt.Sprintf("cannot reach %s: %v", e.Addr, e.Err) }
func (e *Unreachable) Unwrap() error { return e.Err }

// newJar is a cookie jar for the two-step login.
func newJar() (http.CookieJar, error) {
	return cookiejarNew()
}

// pkce makes a verifier and its S256 challenge.
func pkce() (verifier, challenge string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func randomState() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// loopbackRedirect builds the canonical loopback redirect URI RFC 8252 wants:
// an address, not the name localhost, and a port that was free a moment ago.
func loopbackRedirect() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return fmt.Sprintf("http://127.0.0.1:%d/cb", port), nil
}

// codeFromNext pulls the code and state out of the URL the login answered with.
func codeFromNext(next string) (code, state string, err error) {
	if next == "" {
		return "", "", fmt.Errorf("hermes: sign-in answered without a redirect")
	}
	u, err := url.Parse(next)
	if err != nil {
		return "", "", fmt.Errorf("hermes: sign-in redirect: %w", err)
	}
	q := u.Query()
	code = q.Get("code")
	state = q.Get("state")
	if code == "" {
		return "", "", fmt.Errorf("hermes: sign-in redirect carried no code")
	}
	return code, state, nil
}
