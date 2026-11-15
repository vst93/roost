package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Why this file exists
//
// A 401 from `hermes serve` is two completely different problems wearing the
// same status code:
//
//	1. this instance wants an interactive login (basic auth / password + PKCE),
//	   so no session token exists for roost to send; or
//	2. this instance is a token-mode one and the token roost sent is wrong.
//
// The fix is different (start a token-mode instance / correct the token), and
// before this file the CLI printed the "start it with HERMES_DASHBOARD_SESSION_TOKEN=…"
// hint for both — which on a basic-auth box is advice the user cannot act on.
// The facts below come from the service itself (the public `GET /api/status`
// plus the refusal body's own `reason`/`login_url`), never from a guess.

// Status is the public half of `GET /api/status`. The endpoint needs no token
// (docs/HERMES-API.md §3), which is exactly what makes it usable to explain a
// 401: roost can read it while being refused everywhere else.
type Status struct {
	AuthRequired  bool     `json:"auth_required"`
	AuthProviders []string `json:"auth_providers"`
	Version       string   `json:"version"`
}

// InteractiveLogin reports whether any registered provider is a browser/desktop
// login rather than a bare token. The names are the provider registry's own
// (`hermes_cli/dashboard_auth/registry.py`): the deployment session token is
// called "session-token", and the interactive ones are basic/password/pkce.
func (s Status) InteractiveLogin() bool {
	for _, p := range s.AuthProviders {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "basic", "password", "pkce", "oauth":
			return true
		}
	}
	return false
}

// Status implements GET /api/status.
func (c *REST) Status(ctx context.Context) (Status, error) {
	var st Status
	if err := c.get(ctx, "/api/status", nil, &st); err != nil {
		return Status{}, err
	}
	return st, nil
}

// authError is the body Hermes answers a gated route with, verbatim:
//
//	{"error":"unauthenticated","detail":"Unauthorized","reason":"no_cookie","login_url":"/login"}
//
// reason/login_url are the service's own words about *why* it refused, so a
// hint can quote them instead of inventing a cause.
type authError struct {
	Error    string `json:"error"`
	Detail   string `json:"detail"`
	Reason   string `json:"reason"`
	LoginURL string `json:"login_url"`
}

// tokenModePort is the port the hint suggests for a second, token-mode instance.
// It only has to differ from the one in use: two dashboards on one port cannot
// both listen.
func tokenModePort(cfg Config) string {
	switch p := cfg.Port(); p {
	case "", "9120":
		if p == "" {
			return "9120"
		}
		return "9121"
	default:
		return "9120"
	}
}

// TokenModeCommand is the copyable command that starts a second Hermes next to
// the one in use, in token mode, on a port that is free. The token is a
// placeholder for the same reason StartCommand's is (no secrets in scrollback).
func TokenModeCommand(cfg Config) (command, url string) {
	port := tokenModePort(cfg)
	return fmt.Sprintf("HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --port %s --skip-build", port),
		"http://127.0.0.1:" + port
}

// UnauthorizedHint explains a 401/403 with the service's own facts. ok is false
// when the service said nothing better than "refused" — a hint that cannot be
// acted on is worse than none (docs/PRINCIPLES.md rule 9).
//
// It does two public reads at most (the status endpoint, and nothing else): the
// refusal body is already in err.
func (c *REST) UnauthorizedHint(ctx context.Context, cfg Config, err error) (string, bool) {
	if !IsUnauthorized(err) {
		return "", false
	}
	var refusal authError
	var he *HTTPError
	if errors.As(err, &he) && he.Body != "" {
		_ = json.Unmarshal([]byte(he.Body), &refusal)
	}
	st, stErr := c.Status(ctx)
	interactive := stErr == nil && st.InteractiveLogin()
	// A body that says "no_cookie" plus a login page is the interactive gate
	// answering, whether or not /api/status could be read.
	if !interactive && refusal.LoginURL != "" {
		interactive = true
	}
	if !interactive && refusal.Reason == "no_cookie" {
		interactive = true
	}
	sentToken := strings.TrimSpace(cfg.Token) != ""

	if interactive && !sentToken {
		cmd, url := TokenModeCommand(cfg)
		facts := "this service wants an interactive login"
		var detail []string
		if stErr == nil && len(st.AuthProviders) > 0 {
			detail = append(detail, "auth_providers: "+strings.Join(st.AuthProviders, ", "))
		}
		if refusal.LoginURL != "" {
			detail = append(detail, "login_url: "+refusal.LoginURL)
		}
		if len(detail) > 0 {
			facts += " (" + strings.Join(detail, " · ") + ")"
		}
		return fmt.Sprintf("%s, and no token is configured — roost only speaks the loopback session "+
			"token, which such an instance never hands out. The session token works on its own, so "+
			"start a second instance next to it: %s  then point roost at it: --hermes-url %s "+
			"--hermes-token '<same token>'", facts, cmd, url), true
	}
	if sentToken {
		return "the token was refused. It must be the value the service was started with " +
			"(HERMES_DASHBOARD_SESSION_TOKEN=… hermes serve --skip-build); pass the same value to " +
			"--hermes-token / $ROOST_HERMES_TOKEN / ~/.config/roost/settings.json", true
	}
	return "", false
}
