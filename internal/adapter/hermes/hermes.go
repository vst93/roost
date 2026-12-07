// Package hermes connects roost to a `hermes serve` instance, local or remote,
// over the service's own interfaces: REST for reading, and the JSON-RPC
// WebSocket for everything that only exists at run time.
//
// Nothing here reads Hermes' database, starts a Hermes process, or edits its
// configuration. roost is a client of a service the person already runs.
package hermes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// Config is one Hermes connection.
type Config struct {
	// BaseURL is the instance's root, such as https://hermes.example.com or
	// http://127.0.0.1:9119.
	BaseURL string
	// Token is a deployment session token.
	Token string
	// User and Pass are an account login, used when Token is empty.
	User string
	Pass string
	// SourceID is the roost source this connection belongs to.
	SourceID core.SourceID
	// DialContext optionally overrides TCP dialing (used for SSH tunnels).
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)
}

// IsLoopback reports whether the instance is on this machine, which decides
// which credential header it takes and what the UI says about it.
func (c Config) IsLoopback() bool {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Adapter is a Hermes connection.
type Adapter struct {
	cfg Config
	// http is the REST client. No proxy: an agent's traffic must never be
	// routed through something roost set up.
	http *http.Client
	// login holds the account flow's tokens when cfg.User is set.
	login *loginState
	// ws is the runtime connection, opened on demand.
	mu     sync.Mutex
	ws     *wsConn
	emit   func(core.Notice)
	asks   map[string]core.Ask
	asksMu sync.Mutex
	// snapPrompts are the questions the runtime holds, by prompt id: a window
	// that connects after one was asked answers it through approval.respond,
	// which is a different call from replying to a live server request.
	snapPrompts map[string]snapshotPrompt
	// runtime maps a stored session id to the runtime id the gateway assigned,
	// which lasts only as long as the connection that minted it.
	runtime map[string]string
	// generation is the execution generation `session.resume` last reported per
	// runtime session. `session.interrupt` must name it: the gateway refuses a
	// control addressed at a generation that has already moved on, which is how
	// it keeps a stop from hitting the turn after the one the person meant.
	generation map[string]int64
	lastSeq    map[string]int64
	caps       core.Cap
}

// New builds a connection. It does not dial: List, Transcript or Watch do.
func New(cfg Config) *Adapter {
	jar, _ := cookiejar.New(nil)
	tr := &http.Transport{
		Proxy:               nil,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
	if cfg.DialContext != nil {
		tr.DialContext = cfg.DialContext
	}
	a := &Adapter{
		cfg: cfg,
		http: &http.Client{
			Timeout:   25 * time.Second,
			Transport: tr,
			Jar:       jar,
		},
		asks:        map[string]core.Ask{},
		snapPrompts: map[string]snapshotPrompt{},
		runtime:     map[string]string{},
		generation:  map[string]int64{},
		lastSeq:     map[string]int64{},
		caps: core.CapList | core.CapRead | core.CapWatch | core.CapSend |
			core.CapInterrupt | core.CapApprove | core.CapClarify |
			core.CapSearch | core.CapNew | core.CapResume | core.CapExpand,
	}
	if cfg.User != "" {
		a.login = newLoginState(cfg)
	}
	return a
}

// Caps implements adapter.Adapter.
func (a *Adapter) Caps() core.Cap { return a.caps }

// Close implements adapter.Adapter.
func (a *Adapter) Close() error {
	a.mu.Lock()
	ws := a.ws
	a.ws = nil
	a.mu.Unlock()
	if ws != nil {
		ws.close()
	}
	a.http.CloseIdleConnections()
	return nil
}

// --- errors ---------------------------------------------------------------

// HTTPError is a non-2xx answer, carrying the service's own words.
type HTTPError struct {
	Method string
	Path   string
	Status int
	Detail string
	Body   string
}

func (e *HTTPError) Error() string {
	msg := fmt.Sprintf("%s %s: HTTP %d", e.Method, e.Path, e.Status)
	if e.Detail != "" {
		return msg + ": " + e.Detail
	}
	if e.Body != "" {
		return msg + ": " + truncate(e.Body, 240)
	}
	return msg
}

// IsUnauthorized reports a 401 or 403.
func IsUnauthorized(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && (he.Status == 401 || he.Status == 403)
}

// IsNotFound reports a 404.
func IsNotFound(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && he.Status == 404
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// --- REST -----------------------------------------------------------------

func (a *Adapter) url(path string, q url.Values) string {
	base := strings.TrimSuffix(a.cfg.BaseURL, "/")
	u := base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// authorize adds the one credential this endpoint takes. Loopback instances
// take the legacy header the local dashboard has always accepted; remote ones
// sit behind the dashboard gate and want a Bearer token.
func (a *Adapter) authorize(req *http.Request) error {
	if a.login != nil {
		tok, err := a.login.Token(req.Context())
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		return nil
	}
	if a.cfg.Token == "" {
		return nil
	}
	if a.cfg.IsLoopback() {
		req.Header.Set("X-Hermes-Session-Token", a.cfg.Token)
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+a.cfg.Token)
	return nil
}

// get performs one REST read, with one retry after a fresh login when the
// credential expired.
func (a *Adapter) get(ctx context.Context, path string, q url.Values, out any) error {
	err := a.get1(ctx, path, q, out)
	if err != nil && a.login != nil && IsUnauthorized(err) {
		a.login.Invalidate()
		if err2 := a.get1(ctx, path, q, out); err2 == nil {
			return nil
		}
	}
	return err
}

func (a *Adapter) get1(ctx context.Context, path string, q url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url(path, q), nil)
	if err != nil {
		return err
	}
	if err := a.authorize(req); err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := a.http.Do(req)
	if err != nil {
		return &adapter.Unavailable{Addr: a.cfg.BaseURL, Err: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return &adapter.Unavailable{Addr: a.cfg.BaseURL, Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return httpError(http.MethodGet, path, resp.StatusCode, body)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

func httpError(method, path string, status int, body []byte) error {
	var e struct {
		Detail string `json:"detail"`
		Error  string `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	detail := e.Detail
	if detail == "" {
		detail = e.Error
	}
	if status == 404 {
		return &HTTPError{Method: method, Path: path, Status: status, Detail: detail, Body: string(body)}
	}
	return &HTTPError{Method: method, Path: path, Status: status, Detail: detail, Body: string(body)}
}

// Health probes the instance. The endpoint is public, so it answers even with
// a wrong token: that is what tells "down" apart from "bad credentials".
type Health struct {
	OK           bool     `json:"ok"`
	Version      string   `json:"version"`
	AuthRequired bool     `json:"auth_required"`
	Providers    []string `json:"auth_providers"`
	Flows        []string `json:"auth_flows"`
}

// Health implements the probe the settings screen's Test button runs.
func (a *Adapter) Health(ctx context.Context) (Health, error) {
	var h Health
	err := a.get(ctx, "/api/health", nil, &h)
	return h, err
}

// Status is GET /api/status: which credentials the instance accepts, which the
// settings screen uses to offer the right fields.
func (a *Adapter) Status(ctx context.Context) (Health, error) {
	var h Health
	if err := a.get(ctx, "/api/status", nil, &h); err != nil {
		return h, err
	}
	return h, nil
}

type sessionRow struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Source       string   `json:"source"`
	Cwd          string   `json:"cwd"`
	Profile      string   `json:"profile_name"`
	MessageCount int      `json:"message_count"`
	StartedAt    float64  `json:"started_at"`
	LastActivity *float64 `json:"last_activity_at"`
	LastActive   *float64 `json:"last_active"`
	Archived     bool     `json:"archived"`
	IsActive     bool     `json:"is_active"`
	Preview      string   `json:"preview"`
	Unread       bool     `json:"unread"`
	Model        string   `json:"model"`
	Provider     string   `json:"provider"`
}

// List implements adapter.Adapter.
func (a *Adapter) List(ctx context.Context) ([]core.Session, error) {
	q := url.Values{}
	q.Set("limit", "100")
	q.Set("order", "recent")
	q.Set("archived", "exclude")
	var body struct {
		Sessions []sessionRow `json:"sessions"`
		Total    int          `json:"total"`
	}
	if err := a.get(ctx, "/api/sessions", q, &body); err != nil {
		return nil, err
	}
	out := make([]core.Session, 0, len(body.Sessions))
	for _, r := range body.Sessions {
		s := core.Session{
			ID:       r.ID,
			Source:   a.cfg.SourceID,
			Title:    r.Title,
			Cwd:      r.Cwd,
			Model:    r.Model,
			Provider: r.Provider,
			Agent:    "hermes",
			// `last_active` is the field the service orders by (`order=recent`),
			// and it is the one that means "the person last touched this". Using
			// `last_activity_at` first gave a list whose order disagreed with the
			// service's own, which the live acceptance caught: a session that had
			// just been used sorted below one that had not.
			Updated:  unixTime(r.LastActive, r.LastActivity, r.StartedAt),
			Messages: r.MessageCount,
			Unread:   r.Unread,
			Writable: true,
			Status:   core.StatusIdle,
		}
		if s.Title == "" {
			s.Title = firstLine(r.Preview, 60)
		}
		out = append(out, s)
	}
	// The runtime's own status wins over the REST row's guess, when the
	// gateway is connected and knows better.
	a.asksMu.Lock()
	for i := range out {
		for _, ask := range a.asks {
			if ask.Session == out[i].ID {
				out[i].Status = core.StatusBlocked
				out[i].Pending++
			}
		}
	}
	a.asksMu.Unlock()
	return out, nil
}

func unixTime(vals ...any) time.Time {
	for _, v := range vals {
		switch x := v.(type) {
		case *float64:
			if x != nil && *x > 0 {
				return time.Unix(int64(*x), 0)
			}
		case float64:
			if x > 0 {
				return time.Unix(int64(x), 0)
			}
		}
	}
	return time.Time{}
}

type messageRow struct {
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

// Transcript implements adapter.Adapter. When limit <= 0 it walks all pages
// so long conversations are never silently truncated.
func (a *Adapter) Transcript(ctx context.Context, sessionID string, limit int) ([]core.Event, error) {
	if limit > 0 {
		page, err := a.TranscriptPage(ctx, sessionID, "", limit)
		return page.Events, err
	}
	var all []core.Event
	before := ""
	const pageSize = 200
	for range 50 {
		page, err := a.TranscriptPage(ctx, sessionID, before, pageSize)
		if err != nil {
			return nil, err
		}
		if len(page.Events) == 0 {
			break
		}
		all = append(page.Events, all...)
		if !page.HasMore || page.Cursor == "" || page.Cursor == before {
			break
		}
		before = page.Cursor
	}
	return all, nil
}

// TranscriptPage fetches one page of messages ordered oldest-first before cursor.
func (a *Adapter) TranscriptPage(ctx context.Context, sessionID, before string, limit int) (adapter.TranscriptPage, error) {
	if limit <= 0 {
		limit = 200
	}
	q := url.Values{}
	q.Set("order", "recent")
	q.Set("limit", strconv.Itoa(limit))
	if before != "" {
		q.Set("before", before)
	}
	var body struct {
		SessionID string       `json:"session_id"`
		Messages  []messageRow `json:"messages"`
		HasMore   bool         `json:"has_more"`
		Total     int          `json:"total"`
	}
	path := "/api/sessions/" + url.PathEscape(sessionID) + "/messages"
	if err := a.get(ctx, path, q, &body); err != nil {
		if IsNotFound(err) {
			return adapter.TranscriptPage{}, &adapter.NoSession{ID: sessionID, Err: err}
		}
		return adapter.TranscriptPage{}, err
	}
	rows := body.Messages
	// If order=recent returned newest-first, reverse so eventsOf runs oldest-first.
	if len(rows) >= 2 && rows[0].ID > rows[len(rows)-1].ID {
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
	}
	out := make([]core.Event, 0, len(rows))
	for _, m := range rows {
		out = append(out, a.eventsOf(m)...)
	}
	cursor := ""
	if len(rows) > 0 {
		cursor = strconv.FormatInt(rows[0].ID, 10)
	}
	hasMore := body.HasMore
	if !hasMore && before == "" && body.Total > len(rows) {
		hasMore = true
	}
	// Legacy servers that ignore order=recent/before and return oldest-first with
	// a full slice when limit was large won't loop because before==cursor is guarded.
	return adapter.TranscriptPage{Events: out, HasMore: hasMore, Cursor: cursor}, nil
}

// isSystemPrompt reports whether a user-role row is really the runtime's own
// instructions. The service stores a scheduled job's preamble under the user
// role, and the shapes it uses are few and stable.
func isSystemPrompt(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	for _, prefix := range []string{
		"[IMPORTANT: You are running as a scheduled cron job",
		"[IMPORTANT: You are running as a scheduled",
		"<system_reminder>",
		"<system>",
	} {
		if strings.HasPrefix(t, prefix) {
			return true
		}
	}
	return false
}

// eventsOf turns one stored message row into the events the transcript draws.
// A tool call row can hold several calls; each becomes its own folded line.
func (a *Adapter) eventsOf(m messageRow) []core.Event {
	at := time.Unix(int64(m.Timestamp), 0)
	if m.Timestamp <= 0 {
		at = time.Time{}
	}
	id := strconv.FormatInt(m.ID, 10)
	var out []core.Event

	if m.Reasoning != nil && strings.TrimSpace(*m.Reasoning) != "" {
		out = append(out, core.Event{
			ID: id + "-r", Kind: core.EventThinking, Role: core.RoleAssistant,
			Text: *m.Reasoning, At: at,
		})
	}
	text := ""
	if m.Content != nil {
		text = *m.Content
	}
	switch m.Role {
	case "user":
		// A scheduled job's turn begins with a system prompt stored under the
		// user role: "[IMPORTANT: You are running as a scheduled cron job…".
		// Showing that as something the person said is wrong twice — it is not
		// theirs, and it buries the real first message. It becomes a notice, so
		// the transcript still accounts for it.
		if isSystemPrompt(text) {
			out = append(out, core.Event{ID: id, Kind: core.EventNotice, Role: core.RoleSystem,
				Title: firstLine(text, 100), Text: text, At: at})
			break
		}
		if strings.TrimSpace(text) != "" {
			out = append(out, core.Event{ID: id, Kind: core.EventMessage, Role: core.RoleUser, Text: text, At: at})
		}
	case "session_meta":
		// A marker row the service keeps for its own bookkeeping, with no text
		// of its own: nothing to show, and nothing to guess at.
	case "assistant":
		if strings.TrimSpace(text) != "" {
			out = append(out, core.Event{ID: id, Kind: core.EventMessage, Role: core.RoleAssistant, Text: text, At: at})
		}
	case "tool":
		name := ""
		if m.ToolName != nil {
			name = *m.ToolName
		}
		out = append(out, core.Event{
			ID: id, Kind: core.EventTool, Role: core.RoleTool,
			Tool: name, Title: firstLine(text, 100), Text: text, At: at,
			Truncated: len(text) > 4000,
		})
	case "system":
		if strings.TrimSpace(text) != "" {
			out = append(out, core.Event{ID: id, Kind: core.EventNotice, Role: core.RoleSystem, Text: text, At: at})
		}
	}
	for i, call := range toolCalls(m.ToolCalls) {
		out = append(out, core.Event{
			ID:   fmt.Sprintf("%s-t%d", id, i),
			Kind: core.EventTool, Role: core.RoleTool, Tool: call.toolName(),
			Title: call.Summary(), Text: call.argText(), At: at,
		})
	}
	if len(out) == 0 && strings.TrimSpace(text) != "" {
		out = append(out, core.Event{ID: id, Kind: core.EventMessage, Role: core.RoleAssistant, Text: text, At: at})
	}
	return out
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

func (t toolCall) toolName() string {
	if t.Function.Name != "" {
		return t.Function.Name
	}
	return t.Name
}

// argText is the call's arguments as text. The service sends them as a JSON
// string holding JSON, which is unwrapped here so a person reads the arguments
// rather than their escaping.
func (t toolCall) argText() string {
	raw := ""
	if len(t.Function.Arguments) > 0 && string(t.Function.Arguments) != "null" {
		raw = string(t.Function.Arguments)
	} else if len(t.Args) > 0 && string(t.Args) != "null" {
		raw = string(t.Args)
	}
	if raw == "" {
		return ""
	}
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		return s
	}
	return raw
}

// Summary is the one-line gist of a call: the argument that names what it was
// pointed at, which is what a person scanning needs.
func (t toolCall) Summary() string {
	raw := t.argText()
	if raw == "" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) == nil {
		for _, k := range []string{"path", "file_path", "file", "command", "pattern", "query", "url", "prompt"} {
			if v, ok := m[k].(string); ok && v != "" {
				return firstLine(v, 90)
			}
		}
	}
	return firstLine(raw, 90)
}

func toolCalls(raw json.RawMessage) []toolCall {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var list []toolCall
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var one toolCall
	if json.Unmarshal(raw, &one) == nil && one.toolName() != "" {
		return []toolCall{one}
	}
	return nil
}

// Search implements adapter.Searcher.
func (a *Adapter) Search(ctx context.Context, query string, limit int) ([]core.SearchHit, error) {
	q := url.Values{}
	q.Set("q", query)
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var body struct {
		Results []struct {
			SessionID string `json:"session_id"`
			ID        string `json:"id"`
			Snippet   string `json:"snippet"`
		} `json:"results"`
	}
	if err := a.get(ctx, "/api/sessions/search", q, &body); err != nil {
		return nil, err
	}
	out := make([]core.SearchHit, 0, len(body.Results))
	for _, r := range body.Results {
		out = append(out, core.SearchHit{Session: r.SessionID, Event: r.ID, Snippet: r.Snippet})
	}
	return out, nil
}

// Expand implements adapter.Expander: a stored message holds the whole body
// already, so this re-reads the one row rather than asking for a bigger page.
func (a *Adapter) Expand(ctx context.Context, sessionID, eventID string) (string, error) {
	evs, err := a.Transcript(ctx, sessionID, 0)
	if err != nil {
		return "", err
	}
	for _, e := range evs {
		if e.ID == eventID {
			return e.Text, nil
		}
	}
	return "", &adapter.NoSession{ID: eventID}
}

// Pending implements adapter.Approver.
func (a *Adapter) Pending() []core.Ask {
	a.asksMu.Lock()
	defer a.asksMu.Unlock()
	out := make([]core.Ask, 0, len(a.asks))
	for _, ask := range a.asks {
		out = append(out, ask)
	}
	return out
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// jsonBody is a small helper for the WS calls' params.
func jsonBody(v any) ([]byte, error) { return json.Marshal(v) }

// drain closes a body, ignoring the error: the answer has been read already.
func drain(b io.ReadCloser) { _, _ = io.Copy(io.Discard, b); _ = b.Close() }

var _ = bytes.MinRead
