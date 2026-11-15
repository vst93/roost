package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// REST is the read half of the service API: health, sessions, transcript and
// search. It never writes, so a roost hub pointed at somebody else's Hermes can
// only read.
type REST struct {
	base  string
	token string
	// session is the account + password login (M51-H23). When it is set the
	// Bearer credential comes from it, and the token above is ignored: one
	// endpoint has one credential mechanism, never two at once.
	session *Session
	// loopback decides how the token travels (M50-H22): a local instance takes
	// the legacy `X-Hermes-Session-Token` header it always took, a remote one
	// sits behind the dashboard gate and wants `Authorization: Bearer`.
	loopback bool
	hc       *http.Client
	// timeout bounds one request when the caller's context has no deadline.
	timeout time.Duration
}

// DefaultRESTTimeout bounds one REST call. A transcript page of a 600-message
// session took ~0.4 s locally; 20 s is slack, not a limit on the turn.
const DefaultRESTTimeout = 20 * time.Second

// NewREST builds a read client for cfg. The HTTP client is roost's own (no
// proxy environment juggling, no retries: a failed read is reported, not
// retried behind the user's back).
func NewREST(cfg Config) *REST {
	return &REST{
		base:     cfg.URL,
		token:    cfg.Token,
		session:  cfg.Session,
		loopback: cfg.IsLoopback(),
		timeout:  DefaultRESTTimeout,
		hc: &http.Client{
			Transport: &http.Transport{
				Proxy:               nil, // never route an agent's traffic through anything
				MaxIdleConnsPerHost: 4,
				IdleConnTimeout:     60 * time.Second,
			},
		},
	}
}

// Authorize adds the credential to one request. Two shapes, decided by the
// endpoint and nothing else (docs/HERMES-API.md §3):
//
//	loopback  X-Hermes-Session-Token: <token>   the header the local dashboard
//	                                            has always accepted
//	remote    Authorization: Bearer <token>     the dashboard gate's own scheme
//
// Sending the legacy header to a remote instance is what used to happen, and a
// gated deployment rejects it on most routes; sending Bearer to a loopback one
// happens to work on 0.23.1 but is not the documented local shape, so each
// endpoint gets exactly one.
//
// An account + password login (M51-H23) is always Bearer, on loopback too: the
// access token is a gate credential, not a deployment token, and the legacy
// header has no meaning for it.
func (c *REST) Authorize(req *http.Request) {
	if c.session != nil {
		tok, err := c.session.Token(req.Context())
		if err != nil {
			// The request goes out unauthenticated and comes back 401; the
			// login's own error is recorded on the session for the hint.
			c.session.setLastErr(err)
			return
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		return
	}
	if c.token == "" {
		return
	}
	if c.loopback {
		req.Header.Set("X-Hermes-Session-Token", c.token)
		return
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
}

// CredentialKind names, for a settings panel and a CLI banner, which mechanism
// this endpoint actually uses. It never contains the token itself.
func CredentialKind(cfg Config) string {
	switch {
	case cfg.Session != nil:
		return "account + password (Authorization: Bearer)"
	case cfg.Token == "":
		return "none"
	case cfg.IsLoopback():
		return "session token (X-Hermes-Session-Token, loopback)"
	default:
		return "session token (Authorization: Bearer, remote)"
	}
}

func (c *REST) SetTimeout(d time.Duration) {
	if d > 0 {
		c.timeout = d
	}
}

// BaseURL is the endpoint this client talks to.
func (c *REST) BaseURL() string { return c.base }

// Close releases idle connections.
func (c *REST) Close() {
	if c.hc != nil {
		c.hc.CloseIdleConnections()
	}
}

// Health is GET /api/health. The endpoint is public, so it answers even when
// the token is wrong — that is what makes it the right probe for "is the
// service up" as opposed to "is my token right".
type Health struct {
	OK           bool   `json:"ok"`
	Version      string `json:"version"`
	AuthRequired bool   `json:"auth_required"`
}

// SessionRow is one row of GET /api/sessions. Only the fields roost renders are
// decoded; everything else in the (very wide) row is ignored on purpose, so a
// field Hermes adds cannot break the mapping.
type SessionRow struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Source        string   `json:"source"`
	Cwd           string   `json:"cwd"`
	Profile       string   `json:"profile_name"`
	MessageCount  int      `json:"message_count"`
	ToolCallCount int      `json:"tool_call_count"`
	StartedAt     float64  `json:"started_at"`
	LastActivity  *float64 `json:"last_activity_at"`
	LastActive    *float64 `json:"last_active"`
	CostUSD       float64  `json:"estimated_cost_usd"`
	GitBranch     *string  `json:"git_branch"`
	Archived      bool     `json:"archived"`
	Hidden        int      `json:"hidden"`
	EndedAt       *float64 `json:"ended_at"`
	IsActive      bool     `json:"is_active"`
	Preview       string   `json:"preview"`
	EndReason     string   `json:"end_reason"`
}

// Message is one row of GET /api/sessions/{id}/messages. It is the same shape
// the state store uses, which is why the transcript renderer did not change in
// M7-H1 — only where the rows come from did.
type Message struct {
	ID         int64           `json:"id"`
	SessionID  string          `json:"session_id"`
	Role       string          `json:"role"`
	Content    *string         `json:"content"`
	ToolCalls  json.RawMessage `json:"tool_calls"`
	ToolName   *string         `json:"tool_name"`
	Reasoning  *string         `json:"reasoning"`
	Timestamp  float64         `json:"timestamp"`
	Active     int             `json:"active"`
	Compacted  int             `json:"compacted"`
	FinishReas string          `json:"finish_reason"`
}

// SearchResult is one row of GET /api/sessions/search.
type SearchResult struct {
	SessionID     string   `json:"session_id"`
	ID            string   `json:"id"`
	Snippet       string   `json:"snippet"`
	Role          string   `json:"role"`
	Source        string   `json:"source"`
	Title         string   `json:"title"`
	SessionStart  float64  `json:"session_started"`
	LastActive    *float64 `json:"last_active"`
	MessageCount  int      `json:"message_count"`
	StartedAt     float64  `json:"started_at"`
	EndedAt       *float64 `json:"ended_at"`
	ParentSession string   `json:"parent_session_id"`
}

// HTTPError is a non-2xx answer. It always carries the status and the first
// 300 characters of the body: "500" alone has never helped anyone.
type HTTPError struct {
	Method string
	Path   string
	Status int
	Body   string
	// Detail is the service's own `detail` field when the body had one.
	Detail string
}

func (e *HTTPError) Error() string {
	msg := fmt.Sprintf("hermes: %s %s: HTTP %d", e.Method, e.Path, e.Status)
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	if e.Body != "" && e.Body != e.Detail {
		msg += " (body: " + e.Body + ")"
	}
	return msg
}

// IsNotFound reports an HTTP 404 (an unknown session).
func IsNotFound(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && he.Status == http.StatusNotFound
}

// IsUnauthorized reports an HTTP 401/403 (missing or wrong token).
func IsUnauthorized(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && (he.Status == http.StatusUnauthorized || he.Status == http.StatusForbidden)
}

// UnreachableError is "nothing is listening (or it never answered)". It is a
// distinct type because it is the one failure the user can fix, and the caller
// turns it into a hint with the exact command (docs/PRINCIPLES.md rule 9).
type UnreachableError struct {
	URL string
	Err error
}

func (e *UnreachableError) Error() string {
	return fmt.Sprintf("hermes: cannot reach %s: %v", e.URL, e.Err)
}

func (e *UnreachableError) Unwrap() error { return e.Err }

// IsUnreachable reports whether err means "the service is not there".
func IsUnreachable(err error) bool {
	var ue *UnreachableError
	if errors.As(err, &ue) {
		return true
	}
	var he *HTTPError
	if errors.As(err, &he) {
		// 502/503/504 from something in front of the service is the same story.
		return he.Status == http.StatusBadGateway || he.Status == http.StatusServiceUnavailable
	}
	return false
}

// Hint is the guidance that goes with an unreachable service: what to run, and
// what to check afterwards.
func Hint(cfg Config) string {
	return fmt.Sprintf("start it with: %s  (then check: curl -s %s/api/health)", StartCommand(cfg), cfg.URL)
}

// Health implements GET /api/health. No token: the endpoint is public, and a
// public answer is exactly what tells "down" apart from "bad token".
func (c *REST) Health(ctx context.Context) (Health, error) {
	var h Health
	if err := c.get(ctx, "/api/health", nil, &h); err != nil {
		return Health{}, err
	}
	return h, nil
}

// Sessions implements GET /api/sessions.
//
// Query facts (verified against 0.23.1, hermes_cli/web_routers/sessions.py):
//   - limit defaults to 20 and is capped at 100, so roost always asks explicitly;
//   - order=recent sorts by latest activity across the compression chain, which
//     is the "newest activity first" contract proto.Session promises;
//   - sources/exclude_sources are comma lists, which is how the background
//     filter (cron, subagent) is expressed on this side instead of in SQL.
func (c *REST) Sessions(ctx context.Context, limit int, excludeSources []string) ([]SessionRow, error) {
	rows, _, err := c.SessionsPage(ctx, limit, excludeSources)
	return rows, err
}

// SessionsPage is Sessions plus the service's own total, which is what
// `roostd connect` reports: the page is capped at 100 rows, the total is not.
func (c *REST) SessionsPage(ctx context.Context, limit int, excludeSources []string) ([]SessionRow, int, error) {
	q := url.Values{}
	if limit > 0 {
		if limit > 100 {
			limit = 100
		}
		q.Set("limit", strconv.Itoa(limit))
	} else {
		q.Set("limit", "100")
	}
	q.Set("order", "recent")
	q.Set("archived", "exclude")
	if len(excludeSources) > 0 {
		q.Set("exclude_sources", strings.Join(excludeSources, ","))
	}
	var body struct {
		Sessions []SessionRow `json:"sessions"`
		Total    int          `json:"total"`
	}
	if err := c.get(ctx, "/api/sessions", q, &body); err != nil {
		return nil, 0, err
	}
	if body.Sessions == nil {
		body.Sessions = []SessionRow{}
	}
	total := body.Total
	if total == 0 {
		total = len(body.Sessions)
	}
	return body.Sessions, total, nil
}

// Messages implements GET /api/sessions/{id}/messages. order=oldest is the
// transcript's natural order; include_compacted stays false so compaction
// artifacts do not show up as duplicated turns.
func (c *REST) Messages(ctx context.Context, id string, limit, offset int) ([]Message, error) {
	q := url.Values{}
	q.Set("order", "oldest")
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	var body struct {
		SessionID string    `json:"session_id"`
		Messages  []Message `json:"messages"`
	}
	path := "/api/sessions/" + url.PathEscape(id) + "/messages"
	if err := c.get(ctx, path, q, &body); err != nil {
		return nil, err
	}
	if body.Messages == nil {
		body.Messages = []Message{}
	}
	return body.Messages, nil
}

// Search implements GET /api/sessions/search?q=.
func (c *REST) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	q := url.Values{}
	q.Set("q", query)
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var body struct {
		Results []SearchResult `json:"results"`
	}
	if err := c.get(ctx, "/api/sessions/search", q, &body); err != nil {
		return nil, err
	}
	if body.Results == nil {
		body.Results = []SearchResult{}
	}
	return body.Results, nil
}

// get performs one authenticated GET and decodes the JSON body into out.
//
// In password mode a 401 is retried exactly once with a fresh access token: an
// access token can expire between the session's own check and the service's
// validation, and that is not the user's problem to solve by hand. One retry,
// never a loop — a second 401 is a real refusal.
func (c *REST) get(ctx context.Context, path string, q url.Values, out any) error {
	err := c.getOnce(ctx, path, q, out)
	if c.session == nil || !IsUnauthorized(err) {
		return err
	}
	c.session.Invalidate()
	return c.getOnce(ctx, path, q, out)
}

// getOnce is one authenticated GET with no retry.
func (c *REST) getOnce(ctx context.Context, path string, q url.Values, out any) error {
	if c.base == "" {
		return errors.New("hermes: no base URL configured")
	}
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	if _, ok := ctx.Deadline(); !ok && c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("hermes: build %s: %w", path, err)
	}
	req.Header.Set("Accept", "application/json")
	c.Authorize(req)
	resp, err := c.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("hermes: GET %s: %w", path, ctx.Err())
		}
		var ne net.Error
		if errors.As(err, &ne) || isDialError(err) {
			return &UnreachableError{URL: c.base, Err: err}
		}
		return fmt.Errorf("hermes: GET %s: %w", path, err)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if readErr != nil {
		return fmt.Errorf("hermes: GET %s: read body: %w", path, readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &HTTPError{
			Method: http.MethodGet,
			Path:   path,
			Status: resp.StatusCode,
			Body:   truncateBody(body, 300),
			Detail: detailOf(body),
		}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("hermes: GET %s: decode: %w (body: %s)", path, err, truncateBody(body, 300))
	}
	return nil
}

// WSTicket is one short-lived credential for the WebSocket, from
// `POST /api/auth/ws-ticket` (docs/HERMES-API.md §3, verified against the
// remote dashboard on 2026-11-16: 200 `{ticket, ttl_seconds:30}`).
//
// Why a ticket exists at all: a browser cannot put a header on a WebSocket
// handshake, and a long-lived token in a URL ends up in access logs and
// `Referer`. The ticket is the service's own answer to that, so roost uses it
// instead of building a `?token=` URL out of an account credential.
type WSTicket struct {
	Ticket     string `json:"ticket"`
	TTLSeconds int    `json:"ttl_seconds"`
}

// Ticket implements POST /api/auth/ws-ticket with the token as Bearer.
// It always sends Bearer, on loopback too: this route is part of the dashboard
// gate, and the gate speaks Bearer (the legacy header is accepted there as a
// courtesy, not as the documented shape).
//
// In password mode the Bearer is the session's access token (M51-H23), minted by
// the four native routes; a ticket is the only way that token ever reaches the
// WebSocket, because a login in a query string is a login in a log file.
func (c *REST) Ticket(ctx context.Context) (WSTicket, error) {
	var out WSTicket
	if c.base == "" {
		return out, errors.New("hermes: no base URL configured")
	}
	if _, ok := ctx.Deadline(); !ok && c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/auth/ws-ticket", nil)
	if err != nil {
		return out, fmt.Errorf("hermes: build ws-ticket request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if c.session != nil {
		tok, tErr := c.session.Token(ctx)
		if tErr != nil {
			c.session.setLastErr(tErr)
			return out, tErr
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	} else if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return out, fmt.Errorf("hermes: POST /api/auth/ws-ticket: %w", ctx.Err())
		}
		var ne net.Error
		if errors.As(err, &ne) || isDialError(err) {
			return out, &UnreachableError{URL: c.base, Err: err}
		}
		return out, fmt.Errorf("hermes: POST /api/auth/ws-ticket: %w", err)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if readErr != nil {
		return out, fmt.Errorf("hermes: POST /api/auth/ws-ticket: read body: %w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return out, &HTTPError{
			Method: http.MethodPost,
			Path:   "/api/auth/ws-ticket",
			Status: resp.StatusCode,
			Body:   truncateBody(body, 300),
			Detail: detailOf(body),
		}
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return out, fmt.Errorf("hermes: POST /api/auth/ws-ticket: decode: %w (body: %s)", err, truncateBody(body, 300))
	}
	if out.Ticket == "" {
		return out, fmt.Errorf("hermes: POST /api/auth/ws-ticket: the service answered without a ticket (body: %s)",
			truncateBody(body, 300))
	}
	return out, nil
}

// isDialError reports a transport-level failure (refused, unreachable, DNS)
// as opposed to a protocol one. net.OpError covers "connection refused"; the
// string check covers the wrapped *net.DNSError cases on some platforms.
func isDialError(err error) bool {
	var op *net.OpError
	if errors.As(err, &op) {
		return true
	}
	msg := err.Error()
	for _, needle := range []string{"connection refused", "no such host", "connect: network is unreachable", "i/o timeout"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// truncateBody keeps the first n characters of a response body, on one line, so
// an error message stays readable in a terminal and a log.
func truncateBody(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// detailOf extracts the service's `detail` field from an error body (FastAPI
// puts the reason there; it may be a string or an object).
func detailOf(body []byte) string {
	var env struct {
		Detail json.RawMessage `json:"detail"`
	}
	if err := json.Unmarshal(body, &env); err != nil || len(env.Detail) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(env.Detail, &s); err == nil {
		return s
	}
	return truncateBody(env.Detail, 300)
}
