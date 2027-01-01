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
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	// RelayBase is the Roost Relay root when BaseURL points at /v1/hermes...;
	// it lets a non-native WebSocket obtain a relay ticket for the handshake.
	RelayBase string
	// FetchFile streams a file that lives on the host running Hermes, matching
	// the herdrtui file callback. SSH connections set it so an attachment path
	// returned by image.attach_bytes/file.attach can be previewed locally.
	FetchFile func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (size, mod int64, remotePrefix string, err error)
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

// SharesFilesystem reports whether Hermes can open a path from this machine.
// A tunneled connection addresses the remote gateway as 127.0.0.1, so loopback
// alone is not enough: SSH dials through DialContext and a relay goes through
// RelayBase. In both cases attachments must travel as bytes through Hermes's
// own attach calls instead of naming a local path the remote host cannot see.
func (c Config) SharesFilesystem() bool {
	return c.IsLoopback() && c.DialContext == nil && c.RelayBase == ""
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
	// generation is the execution generation `session.resume` last reported per
	// runtime session. `session.interrupt` must name it: the gateway refuses a
	// control addressed at a generation that has already moved on, which is how
	// it keeps a stop from hitting the turn after the one the person meant.
	generation map[string]int64
	// lastSeq, seqStored and seqEpoch survive a reconnect: the gateway replays
	// on the same session sequence within an epoch, so the replayed tail is
	// de-duplicated instead of drawn twice.
	seqMu        sync.Mutex
	lastSeq      map[string]int64
	seqStored    map[string]string
	seqEpoch     string
	caps         core.Cap
	legacyPaging atomic.Bool
	// listTotal is how many conversations the last List found on the service,
	// before this window's own filters. It is what the sidebar's count says when
	// the list is not narrowed: "there are this many", not "this page holds this
	// many". Zero means the service did not say.
	listTotal atomic.Int64
	// listIgnoredFilter records that the service answered with sources the
	// request excluded, so later calls stop expecting the filter to work.
	listIgnoredFilter atomic.Bool
	// rooms remembers whether this gateway has the groups.* family, so a
	// runtime without group chats is asked once and then drawn without them.
	rooms roomSupport
	// listMu coalesces concurrent List calls: a ticker and a manual refresh
	// (or a reconnect and a settings test) share one page walk rather than
	// each starting their own.
	listMu     sync.Mutex
	listFlight *hermesListCall
	// listCache remembers the last full listing's first page and total. When
	// the head of a large listing is unchanged and the total matches, the
	// older pages are reused instead of walking every page again.
	listCacheValid    bool
	listCacheFiltered bool
	listCacheSig      string
	listCacheTotal    int
	listCacheRows     []sessionRow
	listCacheAt       time.Time
	// usage cache: switching between sessions should not re-read stats and
	// info that arrived seconds ago.
	usageMu sync.Mutex
	usageAt map[string]time.Time
	// activeListUnsupported remembers that this gateway has no
	// session.active_list, so a listing does not ask for it on every poll.
	activeListUnsupported atomic.Bool
	// rosterUnsupported remembers that this gateway has no subagent.roster:
	// its background processes and subagents cannot be told apart from an
	// idle turn, and asking again every poll would only cost a round trip.
	rosterUnsupported atomic.Bool
	// lastActiveStatuses and lastActiveWork are the last live state emitted
	// from the gateway's active session snapshot and live-work roster, so only
	// real changes reach the window.
	statusMu           sync.Mutex
	lastActiveStatuses map[string]core.Status
	lastActiveWork     map[string]core.BackgroundWork
	// room state cache reuses a room's state when groups.list reports the same
	// revision, sequence and timestamp; only changed rooms ask for state.
	roomCacheMu   sync.Mutex
	roomCacheConn *wsConn
	roomCache     map[string]cachedRoomState
	// dialing coalesces concurrent WebSocket dials on a reconnect.
	dialing *hermesDial
}

type hermesListCall struct {
	done     chan struct{}
	sessions []core.Session
	err      error
}

type hermesDial struct {
	done chan struct{}
	conn *wsConn
	err  error
}

type cachedRoomState struct {
	revision  int64
	latestSeq int64
	updatedAt float64
	state     groupState
	at        time.Time
}

// listCacheTTL bounds how long an unchanged first page is trusted to stand for
// the older pages too. A full walk still happens when the head or total moves
// or after this window, so a change deeper in the list is reconciled.
var listCacheTTL = 2 * time.Minute

const usageCacheTTL = 10 * time.Second

// ListTotal reports how many conversations the last List found, or 0 when the
// service did not say. It is a count of the filtered set, so a window showing
// only a person's conversations reports a person's conversations.
func (a *Adapter) ListTotal() int { return int(a.listTotal.Load()) }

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
		generation:  map[string]int64{},
		usageAt:     map[string]time.Time{},
		roomCache:   map[string]cachedRoomState{},
		lastSeq:     map[string]int64{},
		seqStored:   map[string]string{},
		caps: core.CapList | core.CapRead | core.CapWatch | core.CapSend |
			core.CapInterrupt | core.CapApprove | core.CapClarify |
			core.CapSearch | core.CapNew | core.CapResume | core.CapExpand |
			core.CapAttachments | core.CapCommands | core.CapModelSwitch,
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
	Pinned       bool     `json:"pinned"`
	IsActive     bool     `json:"is_active"`
	Preview      string   `json:"preview"`
	Unread       bool     `json:"unread"`
	Model        string   `json:"model"`
	Provider     string   `json:"provider"`
	// Cumulative token counters stored on the session row. They cover the
	// whole conversation even after its agent has gone idle or restarted.
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	ReasoningTokens  int64 `json:"reasoning_tokens"`
	// Cumulative spend the service's own accounting recorded. Actual cost is
	// a billed amount; estimated cost came from its own model price table.
	// Zero means the service had no price for the conversation's models.
	EstimatedCostUSD float64  `json:"estimated_cost_usd"`
	ActualCostUSD    *float64 `json:"actual_cost_usd"`
	CostSource       string   `json:"cost_source"`
	CostStatus       string   `json:"cost_status"`
	// Context window readings, when the listing carries them: some gateways
	// include the last known occupancy and window on the row itself, so a remote
	// conversation shows its context before any websocket stats call lands.
	ContextTokens *int64 `json:"context_tokens"`
	ContextLength int64  `json:"context_length"`
	ContextUsed   *int64 `json:"context_used"`
	ContextMax    int64  `json:"context_max"`
}

// reportedCost is the session's spend as the service itself recorded it: an
// actual billed amount wins over an estimate, and a zero estimate is unknown.
func (r sessionRow) reportedCost() (usd float64, estimated, ok bool) {
	if r.ActualCostUSD != nil && *r.ActualCostUSD > 0 {
		return *r.ActualCostUSD, false, true
	}
	if r.EstimatedCostUSD > 0 {
		return r.EstimatedCostUSD, true, true
	}
	return 0, false, false
}

// listPageSize is how many rows one `/api/sessions` request asks for. The
// dashboard route caps `limit` at 100, so this is its whole page.
const listPageSize = 100

// listMaxPages bounds a full walk of the listing. Fifty pages is five thousand
// conversations, far past what a sidebar is useful for, and it is what stops a
// store that keeps answering "there is more" from turning one refresh into an
// unbounded read.
const listMaxPages = 50

// listPage is one `/api/sessions` answer. Both shapes the service has used are
// read: the dashboard route answers `{"sessions": [...]}` with a `total`, and an
// older API-server route answers `{"data": [...]}` with `has_more`.
type listPage struct {
	Sessions []sessionRow `json:"sessions"`
	Data     []sessionRow `json:"data"`
	Total    int          `json:"total"`
	Limit    int          `json:"limit"`
	Offset   int          `json:"offset"`
	HasMore  bool         `json:"has_more"`
}

func (p listPage) rows() []sessionRow {
	if p.Sessions != nil {
		return p.Sessions
	}
	return p.Data
}

// List implements adapter.Adapter.
//
// The list a person browses is the conversations they started, so the service is
// asked for those directly: `exclude_sources` drops the labels it stores for
// scheduled, webhook, kanban, tool and subagent runs. Filtering here instead
// fetched a page of 100 automated runs and then hid 97 of them, which is why the
// sidebar said 100 and showed three.
//
// The listing is walked page by page because one page is 100 rows and the
// service's own `total` describes the filtered set: a source with 140
// conversations showed 100 and no way to reach the rest.
//
// Older gateways that do not understand `exclude_sources` answer with every
// source; those rows are filtered here as a fallback, and the count is taken
// from what is left rather than from the page size.
func (a *Adapter) List(ctx context.Context) ([]core.Session, error) {
	a.listMu.Lock()
	if call := a.listFlight; call != nil {
		a.listMu.Unlock()
		select {
		case <-call.done:
			return cloneSessions(call.sessions), call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &hermesListCall{done: make(chan struct{})}
	a.listFlight = call
	a.listMu.Unlock()

	sessions, err := a.listOnce(ctx)
	call.sessions, call.err = sessions, err
	a.listMu.Lock()
	if a.listFlight == call {
		a.listFlight = nil
	}
	a.listMu.Unlock()
	close(call.done)
	return cloneSessions(sessions), err
}

func cloneSessions(in []core.Session) []core.Session {
	if in == nil {
		return nil
	}
	out := make([]core.Session, len(in))
	copy(out, in)
	return out
}

func (a *Adapter) listOnce(ctx context.Context) ([]core.Session, error) {
	rows, total, err := a.listConversations(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]core.Session, 0, len(rows))
	for _, r := range rows {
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
			// The service reports what started the session; the sidebar uses it
			// to keep scheduled jobs out of the list a person browses.
			Origin: r.Source,
		}
		usage := core.TokenUsage{
			Input: r.InputTokens, Output: r.OutputTokens, CacheRead: r.CacheReadTokens,
			CacheWrite: r.CacheWriteTokens, Reasoning: r.ReasoningTokens,
		}
		if cost, estimated, ok := r.reportedCost(); ok {
			usage.CostUSD, usage.CostEstimated, usage.CostKnown, usage.CostComplete = cost, estimated, true, true
		}
		if usage.HasUsage() {
			s.TokenUsage = &usage
		}
		if ctx := (usageFrame{
			Used: r.ContextTokens, Size: r.ContextLength,
			Usage: struct {
				Model      string   `json:"model"`
				Used       *int64   `json:"context_used"`
				Size       int64    `json:"context_max"`
				Input      int      `json:"input"`
				Output     int      `json:"output"`
				Reasoning  int      `json:"reasoning"`
				Total      int      `json:"total"`
				CacheHit   *int     `json:"cache_hit_pct"`
				AvgTPS     *float64 `json:"avg_tps"`
				AvgLatency *float64 `json:"avg_latency_s"`
			}{Used: r.ContextUsed, Size: r.ContextMax},
		}).reading(); ctx != nil && ctx.Context != nil {
			s.ContextUsage = ctx.Context
		}
		if s.Title == "" {
			s.Title = firstLine(r.Preview, 60)
		}
		out = append(out, s)
	}
	// The listing's own total, when it is a count of the same filtered set. A
	// gateway that ignored the source filter answered with a total that counts
	// the runs this list leaves out, so it is only trusted when the filter was
	// actually applied.
	if total > 0 && total >= len(out) {
		a.listTotal.Store(int64(total))
	} else {
		a.listTotal.Store(int64(len(out)))
	}
	// The REST listing has no live status: a turn started from another client,
	// a TUI, or a phone is invisible there. The gateway's process-wide active
	// session snapshot names each stored conversation and its own status word,
	// which is what makes Working and Needs-you show up over a remote link too.
	// The live-work roster adds the work a turn left running: a background
	// process or a live subagent keeps the conversation in the running set even
	// though the turn itself is over.
	statuses, statusOK := a.activeStatuses(ctx, false)
	work, workOK := a.rosterWork(ctx, false)
	if statusOK || workOK {
		for i := range out {
			id := out[i].ID
			st := out[i].Status
			if statusOK {
				if live, found := statuses[id]; found {
					st = live
				}
			}
			if workOK {
				w := work[id]
				if !w.Empty() {
					out[i].Background = &w
				}
				st = statusWithWork(st, w)
			}
			out[i].Status = st
		}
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

// listConversations walks `/api/sessions` for the conversations a person
// started, page by page, and reports how many the service says there are.
//
// Two things about the route shape this walk: pinned rows are back-filled past
// the requested window, so the offset advances by the unpinned rows in the page
// rather than by the page's length; and a page that arrives exactly at `limit`
// rows is indistinguishable from the last full page, so the service's own
// `total` is what ends the walk without one extra request.
//
// The first page is the freshness probe for a large listing: when its rows,
// the total and the source filter are unchanged since the last complete walk,
// the remaining pages are reused from cache. That turns a periodic listing of
// hundreds of conversations from N requests into one while keeping the
// sidebar order, and a changed head or total triggers a full walk again.
func (a *Adapter) listConversations(ctx context.Context) ([]sessionRow, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	filtered := !a.listIgnoredFilter.Load()
	fetch := func(offset int) (listPage, error) {
		q := url.Values{}
		q.Set("limit", strconv.Itoa(listPageSize))
		q.Set("offset", strconv.Itoa(offset))
		q.Set("order", "recent")
		q.Set("archived", "exclude")
		if filtered {
			q.Set("exclude_sources", strings.Join(core.AutomatedOrigins, ","))
		}
		var body listPage
		if err := a.get(ctx, "/api/sessions", q, &body); err != nil {
			return listPage{}, err
		}
		return body, nil
	}
	first, err := fetch(0)
	if err != nil {
		return nil, 0, err
	}
	sig := listSignature(first, filtered)
	if a.listCacheValid && a.listCacheFiltered == filtered && a.listCacheTotal == first.Total &&
		a.listCacheSig == sig && time.Since(a.listCacheAt) < listCacheTTL {
		return append([]sessionRow(nil), a.listCacheRows...), a.listCacheTotal, nil
	}

	var rows []sessionRow
	seen := map[string]bool{}
	total := first.Total
	body := first
	offset := 0
	for page := 0; page < listMaxPages; page++ {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		page1 := body.rows()
		if len(page1) == 0 {
			break
		}
		windowed := 0
		for _, r := range page1 {
			if !r.Pinned {
				windowed++
			}
			if r.ID == "" || seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			rows = append(rows, r)
		}
		if windowed == 0 {
			// Only back-filled pins: there is no further window to read.
			break
		}
		offset += windowed
		if body.Total > 0 && offset >= body.Total {
			break
		}
		if windowed < listPageSize {
			break
		}
		if page+1 >= listMaxPages {
			break
		}
		next, err := fetch(offset)
		if err != nil {
			return nil, 0, err
		}
		body = next
	}
	// A gateway that does not understand `exclude_sources` answers with the runs
	// the request tried to leave out. Filtering here is the fallback, and it is
	// also what makes the count honest: the rows left are the conversations, and
	// the total is not a count of what was dropped.
	if filtered && anyAutomated(rows) {
		a.listIgnoredFilter.Store(true)
		kept := rows[:0]
		for _, r := range rows {
			if startedByPerson(r.Source) {
				kept = append(kept, r)
			}
		}
		rows = kept
		total = len(rows)
	}
	if total < len(rows) {
		// A total smaller than what was read is not a count of this set: a
		// pinned row past the window, or a service that counted differently.
		// The rows are what the window has, so they are the honest number.
		total = len(rows)
	}
	// Only store a cache when the filter mode has settled: a fallback that
	// flipped listIgnoredFilter would make the cached first signature a lie.
	if !a.listIgnoredFilter.Load() || !filtered {
		a.listCacheValid = true
		a.listCacheFiltered = filtered
		a.listCacheSig = sig
		a.listCacheTotal = total
		a.listCacheRows = append([]sessionRow(nil), rows...)
		a.listCacheAt = time.Now()
	}
	return rows, total, nil
}

// listSignature fingerprints the first page plus the reported total. The API's
// `order=recent` means a new message moves a conversation to this page, so an
// unchanged head and total are a sound signal that the tail did not change.
func listSignature(body listPage, filtered bool) string {
	h := fnv.New64a()
	if filtered {
		_, _ = h.Write([]byte{1})
	} else {
		_, _ = h.Write([]byte{0})
	}
	_, _ = fmt.Fprintf(h, "|%d|%d|", body.Total, body.Limit)
	for _, r := range body.rows() {
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\x00%v\x00%v\x00%s\x00%s\x00%.3f\x00%.3f||",
			r.ID, r.Title, r.Source, r.MessageCount, r.Pinned, r.Archived, r.Preview, r.Model, floatValue(r.LastActive), floatValue(r.LastActivity))
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

func floatValue(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// anyAutomated reports whether a page holds a session a schedule or another
// system started. An empty origin is a person's conversation, as it is in the
// sidebar: a runtime that does not say what started a session must not have it
// hidden.
func anyAutomated(rows []sessionRow) bool {
	for _, r := range rows {
		if r.Source != "" && !startedByPerson(r.Source) {
			return true
		}
	}
	return false
}

// startedByPerson asks the domain the same question the sidebar asks, through a
// value rather than a composite literal in an expression position.
func startedByPerson(origin string) bool {
	return core.Session{Origin: origin}.StartedByPerson()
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
	ID        int64           `json:"id"`
	SessionID string          `json:"session_id"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	ToolCalls json.RawMessage `json:"tool_calls"`
	ToolName  *string         `json:"tool_name"`
	// Name is the OpenAI-style field for the tool a result row answers. A
	// stored row carries one or the other, never reliably both.
	Name *string `json:"name"`
	// ToolCallID ties a result row to the call it answers. Without it the
	// result cannot be folded under its call, and shows as a bare body.
	ToolCallID string  `json:"tool_call_id"`
	Reasoning  *string `json:"reasoning"`
	Timestamp  float64 `json:"timestamp"`
	Active     int     `json:"active"`
	Compacted  int     `json:"compacted"`
	FinishReas string  `json:"finish_reason"`
	// DisplayKind marks a row the service keeps for presentation only. `hidden`
	// is its own scaffolding, which it asks readers not to draw.
	DisplayKind string `json:"display_kind"`
	// DisplayContent is what the service wants shown when it differs from the
	// stored body: a mid-turn steer's own words, or a prompt that a hook
	// replaced with a placeholder.
	DisplayContent json.RawMessage `json:"display_content"`
	// Truncated is set when the service shortened a large tool body and names
	// the row a GET /messages/{id} can expand.
	Truncated bool `json:"content_truncated"`
	// Summary marks a compaction summary, which replaced earlier rows rather
	// than being something either side said.
	Summary bool `json:"_compressed_summary"`
	// Model and Provider are recorded per assistant row by the service. They
	// are what a conversation read from history can report when the live
	// session is not the one on screen (a restored transcript, a relay).
	Model    string `json:"model"`
	Provider string `json:"provider"`
	// ReasoningEffort is the depth this row was produced with, when the service
	// recorded it. Older rows do not carry one.
	ReasoningEffort string `json:"reasoning_effort"`
}

// Transcript implements adapter.Adapter. When limit <= 0 it walks all pages
// so long conversations are never silently truncated.
func (a *Adapter) Transcript(ctx context.Context, sessionID string, limit int) ([]core.Event, error) {
	if limit > 0 {
		page, err := a.TranscriptPage(ctx, sessionID, "", limit)
		return page.Events, err
	}
	var pages [][]core.Event
	count := 0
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
		pages = append(pages, page.Events)
		count += len(page.Events)
		if !page.HasMore || page.Cursor == "" || page.Cursor == before {
			break
		}
		before = page.Cursor
	}
	if count == 0 {
		return nil, nil
	}
	all := make([]core.Event, 0, count)
	for i := len(pages) - 1; i >= 0; i-- {
		all = append(all, pages[i]...)
	}
	return all, nil
}

// TranscriptPage fetches one page of messages ordered oldest-first before cursor.
//
// Hermes 0.23 replaced offset-style paging with a keyset cursor: `order` accepts
// only `oldest`/`latest`, `before_cursor` names the previous page, and the answer
// carries `pagination.next_cursor`. Sending the old `order=recent` is a 400, which
// is why a 0.23 server showed an empty conversation. The older shape is still
// tried when a server rejects the new one, so a 0.22 instance keeps working.
func (a *Adapter) TranscriptPage(ctx context.Context, sessionID, before string, limit int) (adapter.TranscriptPage, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		// The service caps a page at 500 rows; asking for more would silently
		// disagree with its own `pagination.limit`.
		limit = 500
	}
	path := "/api/sessions/" + url.PathEscape(sessionID) + "/messages"
	var body transcriptPage
	err := a.transcriptPage(ctx, path, sessionID, before, limit, &body)
	if err != nil {
		return adapter.TranscriptPage{}, err
	}
	return body.page(sessionID, before), nil
}

type transcriptPagination struct {
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor"`
	Order      string `json:"order"`
}

type transcriptPage struct {
	SessionID  string                `json:"session_id"`
	Messages   []messageRow          `json:"messages"`
	Pagination *transcriptPagination `json:"pagination"`
	// Legacy fields, from before the cursor protocol.
	HasMore bool `json:"has_more"`
	Total   int  `json:"total"`
}

func (a *Adapter) transcriptPage(ctx context.Context, path, sessionID, before string, limit int, out *transcriptPage) error {
	legacy := a.legacyPaging.Load()
	for attempt := range 2 {
		order, cursor := "latest", "before_cursor"
		if legacy {
			order, cursor = "recent", "before"
		}
		q := url.Values{"order": {order}, "limit": {strconv.Itoa(limit)}}
		if before != "" {
			q.Set(cursor, before)
		}
		err := a.get(ctx, path, q, out)
		if err == nil {
			a.legacyPaging.Store(legacy)
			return nil
		}
		var httpErr *HTTPError
		if IsNotFound(err) {
			return &adapter.NoSession{ID: sessionID, Err: err}
		}
		if attempt == 1 || !errors.As(err, &httpErr) || httpErr.Status != http.StatusBadRequest {
			return err
		}
		legacy = !legacy
		*out = transcriptPage{}
	}
	panic("unreachable paging fallback")
}

func (p transcriptPage) page(sessionID, before string) adapter.TranscriptPage {
	rows := p.Messages
	// A page arrives oldest-first. An older server that ignored the order still
	// sends it newest-first, and the ids make that visible.
	if len(rows) >= 2 && rows[0].ID > rows[len(rows)-1].ID {
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
	}
	out := make([]core.Event, 0, len(rows))
	for _, m := range rows {
		out = append(out, eventsOf(m)...)
	}
	// A result row is stored separately from the call that asked for it, and
	// carries no tool name of its own. Folding it under its call is what keeps
	// a transcript reading as turns rather than as a run of bare bodies.
	out = adapter.FoldToolResults(out)
	cursor := ""
	if p.Pagination != nil && p.Pagination.NextCursor != "" {
		cursor = p.Pagination.NextCursor
	} else if len(rows) > 0 {
		// Legacy servers page by the oldest row id of the page.
		cursor = strconv.FormatInt(rows[0].ID, 10)
	}
	hasMore := p.HasMore
	if p.Pagination != nil {
		hasMore = p.Pagination.HasMore
	} else if !hasMore && before == "" && p.Total > len(rows) {
		hasMore = true
	}
	if cursor == "" || cursor == before {
		hasMore = false
	}
	return adapter.TranscriptPage{Events: out, HasMore: hasMore, Cursor: cursor}
}

// contentText flattens a stored message body. Hermes 0.23 keeps `content` as
// arbitrary JSON: a string for a plain turn, a list of typed parts for one with
// images or a multi-block reply. Decoding it as a string made a single such row
// fail the whole page, so the conversation appeared empty.
func contentText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		// A service that stores the body as a JSON string holding JSON hands
		// back the inner JSON as text. Unwrapping it is the difference between
		// reading a message and reading its escaping.
		if inner := strings.TrimSpace(text); strings.HasPrefix(inner, "[") || strings.HasPrefix(inner, "{") {
			var decoded json.RawMessage = []byte(inner)
			if decodedText := contentText(decoded); decodedText != "" {
				return decodedText
			}
		}
		return text
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		// Some providers name the body `content` inside the part.
		Content string `json:"content"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		out := make([]string, 0, len(parts))
		for _, part := range parts {
			switch part.Type {
			case "text", "input_text", "output_text", "":
				if part.Text != "" {
					out = append(out, part.Text)
				} else if part.Content != "" {
					out = append(out, part.Content)
				}
			case "image", "input_image", "image_url":
				out = append(out, "[image]")
			case "file", "input_file":
				out = append(out, "[file]")
			}
		}
		return strings.Join(out, "\n")
	}
	// Any other JSON value is still a body: show it as it was stored rather
	// than dropping the turn.
	var v any
	if json.Unmarshal(raw, &v) == nil {
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	return ""
}

// contentAttachments extracts image and file parts from a structured body.
// Hermes stores images either as a data URL or a provider image_url object,
// and files with a name/path/mime; the text flattening above keeps the short
// placeholders for tool output while the transcript draws the real attachment.
func contentAttachments(raw json.RawMessage) []core.Attachment {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if inner := strings.TrimSpace(text); strings.HasPrefix(inner, "[") || strings.HasPrefix(inner, "{") {
			return contentAttachments(json.RawMessage(inner))
		}
		return nil
	}
	var parts []map[string]any
	if json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	var out []core.Attachment
	for _, part := range parts {
		typ, _ := part["type"].(string)
		switch typ {
		case "image", "input_image", "image_url":
			att := core.Attachment{Kind: core.AttachmentImage, Name: firstString(part, "name", "filename")}
			att.MIME = firstString(part, "mime_type", "mime", "media_type")
			att.Path = firstString(part, "path")
			if u := firstString(part, "url"); u != "" {
				att.URL = u
			} else if obj, _ := part["image_url"].(map[string]any); obj != nil {
				att.URL = firstString(obj, "url")
			} else if s, _ := part["image_url"].(string); s != "" {
				att.URL = s
			} else if src, _ := part["source"].(map[string]any); src != nil {
				if att.MIME == "" {
					att.MIME = firstString(src, "media_type", "mime_type", "mime")
				}
				if data := firstString(src, "data"); data != "" {
					if att.MIME == "" {
						att.MIME = "image/png"
					}
					att.URL = "data:" + att.MIME + ";base64," + data
				} else {
					att.URL = firstString(src, "url")
				}
			}
			if att.MIME == "" && strings.HasPrefix(att.URL, "data:") {
				if i := strings.IndexByte(att.URL, ';'); i > 5 {
					att.MIME = att.URL[5:i]
				}
			}
			if att.Name == "" {
				att.Name = "image"
			}
			if att.URL != "" || att.Path != "" || len(att.Data) > 0 {
				out = append(out, att)
			}
		case "file", "input_file":
			att := core.Attachment{Kind: core.AttachmentFile, Name: firstString(part, "name", "filename")}
			att.MIME = firstString(part, "mime_type", "mime")
			att.Path = firstString(part, "path")
			if u := firstString(part, "url"); u != "" {
				att.URL = u
			} else if s, _ := part["file_url"].(string); s != "" {
				att.URL = s
			} else if f, _ := part["file"].(map[string]any); f != nil {
				if att.Name == "" {
					att.Name = firstString(f, "name", "filename")
				}
				if att.Path == "" {
					att.Path = firstString(f, "path")
				}
				if d := firstString(f, "file_data"); d != "" {
					att.URL = d
				}
			}
			if att.Name == "" && att.Path != "" {
				if i := strings.LastIndexAny(att.Path, "/\\"); i >= 0 {
					att.Name = att.Path[i+1:]
				} else {
					att.Name = att.Path
				}
			}
			if att.Name == "" {
				att.Name = "file"
			}
			if att.URL != "" || att.Path != "" || len(att.Data) > 0 {
				out = append(out, att)
			}
		}
	}
	return out
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// stripAttachmentPlaceholders removes the inline [image]/[file] markers the
// text flattening leaves when the real attachment rows are drawn beside it.
func stripAttachmentPlaceholders(text string) string {
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, line := range lines {
		switch strings.TrimSpace(line) {
		case "[image]", "[file]":
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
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
func eventsOf(m messageRow) []core.Event {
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
	if m.DisplayKind == "hidden" {
		return nil
	}
	rawContent := m.Content
	if len(m.DisplayContent) > 0 && string(m.DisplayContent) != "null" {
		rawContent = m.DisplayContent
	}
	text := contentText(rawContent)
	attachments := contentAttachments(rawContent)
	if len(attachments) == 0 && !bytes.Equal(rawContent, m.Content) {
		attachments = contentAttachments(m.Content)
	}
	if len(attachments) > 0 {
		text = stripAttachmentPlaceholders(text)
	}
	if m.Summary {
		// A compaction summary replaced earlier rows: it is history the person
		// did not write, and drawing it as a user turn attributes it to them.
		if strings.TrimSpace(text) != "" {
			out = append(out, core.Event{ID: id, Kind: core.EventNotice, Role: core.RoleSystem,
				Title: firstLine(text, 100), Text: text, At: at})
		}
		return out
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
		if strings.TrimSpace(text) != "" || len(attachments) > 0 {
			out = append(out, core.Event{ID: id, Kind: core.EventMessage, Role: core.RoleUser, Text: text, At: at, Attachments: attachments})
		}
	case "session_meta":
		// A marker row the service keeps for its own bookkeeping, with no text
		// of its own: nothing to show, and nothing to guess at.
	case "assistant":
		if strings.TrimSpace(text) != "" || len(attachments) > 0 {
			out = append(out, core.Event{
				ID: id, Kind: core.EventMessage, Role: core.RoleAssistant, Text: text, At: at,
				Model: m.Model, Provider: m.Provider,
				Reasoning:   core.ReasoningOf(m.ReasoningEffort),
				Attachments: attachments,
			})
		}
	case "tool":
		name := derefString(m.ToolName)
		if name == "" {
			name = derefString(m.Name)
		}
		out = append(out, core.Event{
			ID: id, Kind: core.EventTool, Role: core.RoleTool,
			Tool: name, Title: firstLine(text, 100), Text: text, At: at,
			ToolCallID: m.ToolCallID,
			// A result row is the answer to a call: marking it is what lets
			// folding attach it instead of treating it as another call.
			ToolStatus:  "completed",
			Truncated:   m.Truncated || len(text) > 4000,
			Attachments: attachments,
		})
	case "system":
		if strings.TrimSpace(text) != "" {
			out = append(out, core.Event{ID: id, Kind: core.EventNotice, Role: core.RoleSystem, Text: text, At: at})
		}
	case "error":
		if strings.TrimSpace(text) != "" {
			out = append(out, core.Event{ID: id, Kind: core.EventError, Role: core.RoleSystem, Text: text, At: at})
		}
	}
	for i, call := range toolCalls(m.ToolCalls) {
		out = append(out, core.Event{
			ID:   fmt.Sprintf("%s-t%d", id, i),
			Kind: core.EventTool, Role: core.RoleTool, Tool: call.toolName(),
			Title: call.Summary(), Text: call.argText(), At: at,
			// The call's own id is what a later result row answers to.
			ToolCallID: call.ID,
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
		// The keys that name what a call was pointed at, most specific first.
		// `action` and `name` cover the service's own tool vocabulary
		// (cronjob, skill_manage), which a path-or-command list misses.
		for _, k := range []string{
			"path", "file_path", "file", "command", "cmd", "code",
			"pattern", "query", "url", "prompt", "description", "task",
			"question", "name", "action", "category", "id",
		} {
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				return firstLine(v, 90)
			}
		}
		// Nothing names it: show the arguments as a compact object rather than
		// the raw JSON with its escaping.
		if compact, err := json.Marshal(m); err == nil {
			return firstLine(string(compact), 90)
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

// Expand implements adapter.Expander. A page may carry a shortened tool body
// (Hermes sets `content_truncated` and names the row), and the single-row read
// is the one call that returns the whole thing without re-reading the session.
func (a *Adapter) Expand(ctx context.Context, sessionID, eventID string) (string, error) {
	rowID, _, _ := strings.Cut(eventID, "-")
	if rowID != "" {
		var body struct {
			Message messageRow `json:"message"`
		}
		path := "/api/sessions/" + url.PathEscape(sessionID) + "/messages/" + url.PathEscape(rowID)
		if err := a.get(ctx, path, nil, &body); err == nil {
			if text := contentText(body.Message.Content); text != "" {
				return text, nil
			}
		} else if IsNotFound(err) {
			return "", &adapter.NoSession{ID: eventID, Err: err}
		}
	}
	// A server without the single-row read still has the whole transcript.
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

// derefString is a stored string field that may be absent, as an empty string.
func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
