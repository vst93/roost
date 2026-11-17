package main

// "Test connection", for both sections of the settings panel (M3-H6).
//
// Two requests, in this order, for each service:
//
//	Hermes  GET {url}/api/health                      (public: no token)
//	        GET {url}/api/sessions?limit=1&order=recent  (the token)
//	Hub     GET {hub}/healthz                          (public: no token)
//	        GET {hub}/api/v1/sessions?limit=1           (the bearer token)
//
// The public first request is what tells "the service is not there" apart from
// "the token is wrong" — a distinction the user acts on differently, and the one
// that decides which sentence the panel shows.
//
// The count in the success line is the *service's* total, never the number of
// rows asked for: Hermes caps a page at 100 rows and roost asks for one, so a
// window that said "1 session" would be lying about 207 (docs/M7-H1.md §2).
//
// Nothing here retries and nothing caches: a Test is two requests to the address
// in the field, and it says what happened.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	hermesapi "github.com/vst93/roost/internal/hermes"
)

// probeTimeout bounds one Test connection. It is two requests to a service on
// this machine (or a hub on the LAN): five seconds is "not answering", not
// "slow", and the panel says so instead of spinning.
const probeTimeout = 5 * time.Second

// probeResult is one Test connection's outcome: the success line, or the reason
// it failed plus the command that fixes it.
type probeResult struct {
	// Testing is true while the two requests are on their way.
	Testing bool
	// OK is true when both requests answered 2xx.
	OK bool
	// Text is the one line the panel shows: "ok · 0.23.1 · 207 sessions", or why
	// it failed.
	Text string
	// Command is the copyable command that fixes a failure ("" when it worked).
	Command string
}

// message is the whole result as text: the line, and under it the command. It is
// what the log says and what a test asserts on — a failure that does not say
// which command to run is not guidance, it is a complaint (D0 rule 9).
func (r probeResult) message() string {
	if r.Command == "" {
		return r.Text
	}
	return r.Text + "\n" + r.Command
}

// testHermes is the Hermes section's Test connection. It goes through the same
// REST client roostd uses (internal/hermes), so the panel cannot disagree with
// the command line about what the service answered.
//
// Three requests, and the third one is the point (M50-H22): `/api/status` is
// public and lists the `auth_providers` the instance accepts. That is what turns
// "the token was refused" into "this instance wants an account + password", and
// what lets the panel say which mechanism roost actually used instead of leaving
// the user to guess why a remote dashboard answered 200 for someone else.
func testHermes(ctx context.Context, c endpoint) probeResult {
	cfg := hermesConfig(c).Prepare()
	rest := hermesapi.NewREST(cfg)
	defer rest.Close()
	// A remote probe makes three HTTPS round trips (and may log in first).
	// Use the connection's normal REST budget; the local five-second budget
	// can expire before /sessions even though the remote service is healthy.
	timeout := probeTimeout
	if !cfg.IsLoopback() {
		timeout = hermesapi.DefaultRESTTimeout
	}
	rest.SetTimeout(timeout)

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	health, err := rest.Health(ctx)
	if err != nil {
		return hermesFailed(c, err)
	}
	// Status is public, so a failure here is not the user's problem: an older
	// gateway without the route simply gets no providers line.
	status, statusErr := rest.Status(ctx)
	_, total, err := rest.SessionsPage(ctx, 1, nil)
	if err != nil {
		return hermesFailedWith(c, cfg, status, err)
	}
	return probeResult{OK: true, Text: hermesOK(health.Version, total, cfg, status, statusErr == nil)}
}

// hermesOK is the success line: what answered, how many sessions it has, which
// credentials it accepts, and which one roost sent.
func hermesOK(version string, sessions int, cfg hermesapi.Config, st hermesapi.Status, haveStatus bool) string {
	line := probeOK(version, sessions)
	if haveStatus {
		if p := hermesapi.AuthProviders(st); p != "" {
			line += " · providers: " + p
		}
	}
	line += " · sent: " + credentialShort(cfg)
	// M51-H23: the account + password flow does four round trips before the
	// first read. Saying so is what turns "it worked" into "it worked without a
	// token", which is the whole point of the mode.
	if cfg.Session != nil {
		line += fmt.Sprintf(" (logged in with the account, %d login(s))", cfg.Session.Logins())
	}
	return line
}

// credentialShort names the mechanism without the long parenthetical
// hermesapi.CredentialKind carries for a CLI banner.
func credentialShort(cfg hermesapi.Config) string {
	switch {
	case cfg.Session != nil:
		return "account + password (Bearer)"
	case cfg.Token == "":
		return "no credential"
	case cfg.IsLoopback():
		return "session token (local header)"
	default:
		return "session token (Bearer)"
	}
}

// hermesFailed is the Hermes section's failure: one sentence, and the command
// that starts the service on the port the field names.
func hermesFailed(c endpoint, err error) probeResult {
	return hermesFailedWith(c, hermesConfig(c).Prepare(), hermesapi.Status{}, err)
}

// hermesFailedWith is hermesFailed with the service's own facts in hand, so a
// refused credential gets the explanation that matches *this* instance
// (internal/hermes/authmode.go) instead of the start-it command.
func hermesFailedWith(c endpoint, cfg hermesapi.Config, st hermesapi.Status, err error) probeResult {
	if hermesapi.IsUnauthorized(err) {
		// The adapter's own words: providers, login page, and the fix that fits
		// (a token, or the account + password credentials).
		rest := hermesapi.NewREST(cfg)
		defer rest.Close()
		rest.SetTimeout(probeTimeout)
		ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
		defer cancel()
		if hint, ok := rest.UnauthorizedHint(ctx, cfg, err); ok {
			return probeResult{Text: hint}
		}
	}
	// A login that never got as far as a 401 has its own sentence (a wrong
	// password, a rate limit, no password provider at all).
	if cfg.Session != nil {
		if loginErr := cfg.Session.LastErr(); loginErr != nil {
			if hint := hermesapi.LoginHint(loginErr); hint != "" {
				return probeResult{Text: hint}
			}
		}
	}
	return probeResult{Text: hermesReason(c.URL, err), Command: hermesStartCommand(c.URL)}
}

// hermesReason turns the transport's error into a sentence. The two failures a
// person can act on get their own words; anything else keeps the service's own
// text, because guessing would hide a real cause (a bad certificate, a proxy).
func hermesReason(rawURL string, err error) string {
	addr := endpointAddr(rawURL)
	switch {
	case hermesapi.IsUnreachable(err):
		return fmt.Sprintf("no service is listening at %s", addr)
	case hermesapi.IsUnauthorized(err):
		return fmt.Sprintf("the service at %s rejected the token", addr)
	}
	return err.Error()
}

// testHub is the Hub section's Test connection: /healthz (public) and then one
// session with the bearer token.
func testHub(ctx context.Context, c endpoint) probeResult {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	base := normalizeHubURL(c.URL)
	addr := endpointAddr(base)
	// roost's own client: no proxy, no retries (D0 rule 2).
	hc := &http.Client{Transport: &http.Transport{Proxy: nil}}

	var health struct {
		OK       bool   `json:"ok"`
		Version  string `json:"version"`
		Sessions int    `json:"sessions"`
	}
	if err := probeGet(ctx, hc, base+"/healthz", "", &health); err != nil {
		return probeResult{Text: hubReason(addr, err), Command: hubStartCommand}
	}
	var page struct {
		Sessions []json.RawMessage `json:"sessions"`
		Count    int               `json:"count"`
	}
	if err := probeGet(ctx, hc, base+"/api/v1/sessions?limit=1", c.Token, &page); err != nil {
		return probeResult{Text: hubReason(addr, err), Command: hubStartCommand}
	}
	total := health.Sessions
	if total == 0 {
		total = page.Count
	}
	return probeResult{OK: true, Text: probeOK(health.Version, total)}
}

// probeOK is the success line both sections show: the service's version and its
// own session total.
func probeOK(version string, sessions int) string {
	version = strings.TrimSpace(version)
	if version == "" {
		version = "unknown"
	}
	return fmt.Sprintf("ok · %s · %d sessions", version, sessions)
}

// probeHTTPError is a non-2xx answer during a Test connection. The status is all
// the sentence needs: the panel names the hub, the code and the address.
type probeHTTPError struct{ Status int }

func (e *probeHTTPError) Error() string {
	return fmt.Sprintf("HTTP %d", e.Status)
}

// hubReason is the Hub section's sentence for a failed probe.
func hubReason(addr string, err error) string {
	var he *probeHTTPError
	switch {
	case errors.As(err, &he) && (he.Status == http.StatusUnauthorized || he.Status == http.StatusForbidden):
		return fmt.Sprintf("the hub at %s rejected the token", addr)
	case errors.As(err, &he):
		return fmt.Sprintf("the hub at %s answered %s", addr, he.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("the hub at %s did not answer in time", addr)
	}
	return fmt.Sprintf("no hub is listening at %s", addr)
}

// probeMaxBody caps one probe response: a health document and one session row.
const probeMaxBody = 1 << 20

// probeGet performs one authenticated GET and decodes its JSON body into out.
func probeGet(ctx context.Context, hc *http.Client, u, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// Drain a little, so the connection can be reused, and keep nothing: the
		// status is the sentence.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return &probeHTTPError{Status: resp.StatusCode}
	}
	return json.NewDecoder(io.LimitReader(resp.Body, probeMaxBody)).Decode(out)
}
