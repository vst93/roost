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

// testHub is the Hub section's Test connection with no settings path in hand
// (a build that cannot read the hub's token file).
func testHub(ctx context.Context, c endpoint) probeResult {
	return testHubWith(ctx, c, "")
}

// testHubWith is the Hub section's Test connection: /healthz (public) and then
// one session with the bearer token. It takes roost's own settings path, which is what
// makes the 401's fix the *right* one (M157-U4).
//
// The two failures the panel can see here have different fixes, and until this
// round both got "start the hub": a hub that answered 401 is up and talking, so
// starting it again is advice that can only waste the reader's time — what fixes
// it is reading the token it wrote (the same rule M148-F6 applied to the main
// area's guidance). tokenPath is that file; "" on a build with no disk, and then
// there is no command, because there is nothing to read.
//
// The third failure, 503, is the hub saying the agent behind it is not running.
// Its envelope carries the adapter's own repair command (internal/hub's
// errorBody.command), which this used to discard: the panel now shows the hub's
// command rather than a generic one, because the hub is the only party that
// knows what it could not reach.
func testHubWith(ctx context.Context, c endpoint, tokenPath string) probeResult {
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
		return hubFailure(addr, tokenPath, err)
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

// probeHTTPError is a non-2xx answer during a Test connection: the status, and
// whatever the hub's own error envelope said (M157-U4). Before this the body was
// drained into io.Discard, so a 503's repair command — the one thing a person
// could act on — was read off the wire and thrown away.
type probeHTTPError struct {
	Status int
	// Code is the envelope's machine word ("service_unavailable", …), "" when
	// the answer was not roost's own envelope.
	Code string
	// Message and Hint are the hub's sentences, kept verbatim: they name the
	// service it could not reach and the command that starts it.
	Message string
	Hint    string
	// Command is the hub's bare fix (errorBody.command): the line a person
	// pastes, not prose about it.
	Command string
}

func (e *probeHTTPError) Error() string {
	return fmt.Sprintf("HTTP %d", e.Status)
}

// hubFailure is the Hub section's answer to a refused read: which state it is in
// (401 / 503 / nothing listening), and the command that fixes *that* state.
//
// The three states are the contract's (§2.6) and each has its own fix:
//
//	401  the hub is up and refused the token  → read the token it wrote
//	503  the hub is up, the agent behind it is not  → the hub's own repair line
//	—    nothing answered  → start the hub
//
// A hub too old to send a bare command still sends prose (hint); the sentence
// then carries it, so the panel never shows an empty Copy block.
func hubFailure(addr, tokenPath string, err error) probeResult {
	var he *probeHTTPError
	if errors.As(err, &he) {
		switch {
		case he.Status == http.StatusUnauthorized || he.Status == http.StatusForbidden:
			res := probeResult{Text: fmt.Sprintf("the hub at %s rejected the token", addr)}
			if cmd := hubTokenCommand(tokenPath); cmd != "" {
				res.Text += " — this is the token it wrote"
				res.Command = cmd
			} else {
				res.Text += " — paste the one it wrote (roostd token rotate rewrites it)"
			}
			return res
		case he.Status == http.StatusServiceUnavailable:
			res := probeResult{Text: fmt.Sprintf("the hub at %s is up, but the agent behind it is not", addr)}
			if he.Message != "" {
				res.Text = fmt.Sprintf("the hub at %s cannot reach its agent: %s", addr, he.Message)
			}
			// The hub's command is the fix; its prose is the fallback for a hub
			// too old to send one.
			res.Command = he.Command
			if res.Command == "" && he.Hint != "" {
				res.Text += " — " + he.Hint
			}
			return res
		}
	}
	return probeResult{Text: hubReason(addr, err), Command: hubStartCommand}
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
		// Read the envelope, not the whole body: a hub's error carries the fix
		// (code/message/hint/command) and that is what the panel shows. Anything
		// that is not roost's envelope decodes to zero values, which is the
		// "the status is all we know" case.
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Hint    string `json:"hint"`
				Command string `json:"command"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, probeMaxBody)).Decode(&envelope)
		return &probeHTTPError{
			Status:  resp.StatusCode,
			Code:    envelope.Error.Code,
			Message: envelope.Error.Message,
			Hint:    envelope.Error.Hint,
			Command: envelope.Error.Command,
		}
	}
	return json.NewDecoder(io.LimitReader(resp.Body, probeMaxBody)).Decode(out)
}
