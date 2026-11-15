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

// AuthProviders renders /api/status' `auth_providers` for a human: the list the
// service itself publishes, or "" when it published none.
func AuthProviders(st Status) string {
	if len(st.AuthProviders) == 0 {
		return ""
	}
	return strings.Join(st.AuthProviders, ", ")
}

// UnauthorizedHint explains a 401/403 with the service's own facts. ok is false
// when the service said nothing better than "refused" — a hint that cannot be
// acted on is worse than none (docs/PRINCIPLES.md rule 9).
//
// It does two public reads at most (the status endpoint, and nothing else): the
// refusal body is already in err.
//
// Three cases, and the third one is the whole point of M50-H22:
//
//  1. an interactive-login instance with no token configured → the session
//     token is the way in, and the hint hands over the command that starts a
//     token-mode instance beside it;
//  2. a token was sent and refused → say what the token must be;
//  3. a token was sent to a *remote* endpoint and refused → the same advice, but
//     it must not pretend the loopback rule applies (that was the old wall).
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

	// Password mode (M51-H23): the 401 is either the login itself failing (the
	// session recorded why) or an access token the service no longer honours.
	// Both have one actionable sentence, and it is not "paste a token".
	if cfg.Session != nil || cfg.AuthMode == AuthPassword {
		if cfg.Session != nil {
			if loginErr := cfg.Session.LastErr(); loginErr != nil {
				if hint := LoginHint(loginErr); hint != "" {
					return hint, true
				}
			}
		}
		msg := "the access token from the account + password login was refused by " + cfg.URL +
			". roost logs in once per process; if the password changed, update it in settings → " +
			"Hermes → Account (or $ROOST_HERMES_PASSWORD)."
		if p := AuthProviders(st); p != "" {
			msg += " (auth_providers: " + p + ")"
		}
		if refusal.Reason != "" {
			msg += " (reason: " + refusal.Reason + ")"
		}
		return msg, true
	}

	if interactive && !sentToken {
		cmd, url := TokenModeCommand(cfg)
		facts := "this service wants an interactive login"
		var detail []string
		if p := AuthProviders(st); p != "" {
			detail = append(detail, "auth_providers: "+p)
		}
		if refusal.LoginURL != "" {
			detail = append(detail, "login_url: "+refusal.LoginURL)
		}
		if len(detail) > 0 {
			facts += " (" + strings.Join(detail, " · ") + ")"
		}
		return fmt.Sprintf("%s, and no token is configured. Two ways in: paste the deployment's session "+
			"token (settings → Authentication → Token; the instance was started with "+
			"HERMES_DASHBOARD_SESSION_TOKEN=…), or start a second instance next to this one: %s  then "+
			"point roost at it: --hermes-url %s --hermes-token '<same token>'", facts, cmd, url), true
	}
	if sentToken {
		where := "the token was refused. It must be the value the service was started with " +
			"(HERMES_DASHBOARD_SESSION_TOKEN=… hermes serve --skip-build)"
		if !cfg.IsLoopback() {
			where = fmt.Sprintf("the token was refused by %s. A remote dashboard takes the same deployment "+
				"session token, sent as `Authorization: Bearer`; check that the value matches the one the "+
				"instance was started with (HERMES_DASHBOARD_SESSION_TOKEN=…)", cfg.URL)
		}
		var detail []string
		if p := AuthProviders(st); p != "" {
			detail = append(detail, "auth_providers: "+p)
		}
		if refusal.Reason != "" {
			detail = append(detail, "reason: "+refusal.Reason)
		}
		if len(detail) > 0 {
			where += " (" + strings.Join(detail, " · ") + ")"
		}
		if interactive {
			where += "; this instance also accepts an account + password login, which roost cannot drive yet " +
				"(settings → Authentication → Token for now)"
		}
		return where + ". Paste it in settings → Hermes → Token, or pass --hermes-token / $ROOST_HERMES_TOKEN", true
	}
	return "", false
}
