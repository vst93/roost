package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/vst93/roost/internal/proto"
)

// The HTTP source's two clocks (M4-H2 spec):
//
//   - a read (sessions, transcript) is bounded at 10 s: it is a database query
//     on the hub's machine, and a hub that cannot answer in ten seconds is
//     broken, not busy;
//   - a send is bounded at 11 minutes, one minute past the hub's own 10-minute
//     default (hub.DefaultSendTimeout). The client must never be the thing that
//     cuts a turn off: the hub's timeout is the one the agent's process group
//     gets, so the client's is only a backstop for a hub that died mid-turn.
const (
	hubReadTimeout = 10 * time.Second
	hubSendTimeout = 11 * time.Minute
	// hubMaxBody caps a decoded response. A 194-session list is ~100 KB and a
	// long transcript a few MB; 64 MB is "not a roost hub" territory.
	hubMaxBody = 64 << 20
	// hubMaxErrBody caps the error envelope read for a failed request.
	hubMaxErrBody = 4 << 10
)

// httpSource is the Source over the hub's HTTP API (docs/M4-H1.md §2). It is
// the only Source the web build has (a browser cannot open a local service, M3-H1
// §3.1) and the desktop build's opt-in one (ROOST_HUB).
//
// Every method blocks on the network, so the app calls them off the main
// thread and posts the result back, exactly as it does for the direct adapter.
type httpSource struct {
	base   string // no trailing slash
	token  string
	client *http.Client
	// agent is which of the hub's adapters this source reads (M20-H11). Empty
	// is the primary one, served at the bare /api/v1/* paths; a mounted agent
	// is served under /api/v1/agents/{agent}/* (M19-H10). It is set by
	// forAgent and never mutated in place: one Source is one view of one hub,
	// and the window replaces it instead of pointing it at another agent.
	agent string
}

// newHTTPSource is the hub-backed Source for a config. The caller has already
// resolved the config (hubconfig.go); an empty URL is a programming error there,
// not a runtime state here.
func newHTTPSource(cfg hubConfig) *httpSource {
	base := normalizeHubURL(cfg.URL)
	log.Printf("roost: source=http hub=%s", base)
	return &httpSource{
		base:  base,
		token: strings.TrimSpace(cfg.Token),
		// No Client.Timeout: each request carries its own context deadline, so
		// a slow turn is not cut off by a shared clock.
		client: &http.Client{},
	}
}

// apiRoot is the prefix every data path hangs off: the bare API for the primary
// agent, or /api/v1/agents/{name} for one mounted beside it. The hub routes both
// through the same handler, so nothing else about a source changes with it.
func (h *httpSource) apiRoot() string {
	if h.agent == "" {
		return "/api/v1"
	}
	return "/api/v1/agents/" + url.PathEscape(h.agent)
}

// forAgent is this hub read as one of its agents: same address, same token,
// same client, a different set of sessions. "" is the primary agent.
//
// It returns a copy so the live feed, which holds the source's base and prefix,
// cannot end up pointed at another agent mid-stream: a switch makes a new feed.
func (h *httpSource) forAgent(name string) *httpSource {
	next := *h
	next.agent = strings.TrimSpace(name)
	return &next
}

// hubAgent is one adapter a hub serves, as GET /api/v1/agents reports it
// (M19-H10). The capability bits are what the hub says the adapter can do; the
// window only needs the name and who is primary today, but reading the whole
// shape keeps the client honest about what it ignores.
//
// The bits are tri-state (M90-S7): true is an answer, false is an answer, nil is
// the hub saying it never got to ask (a dead agent, `Error` set). That is why
// they are pointers — decoding `"send":false` into a plain bool and treating it
// as "this adapter cannot send" invents a fact the hub never stated.
type hubAgent struct {
	Name    string `json:"name"`
	Primary bool   `json:"primary"`
	// Runtime is which runtime of this agent family answered (M152-C4): "tui"
	// for herdr's socket, "core" for herdr-core's OpenRPC. Empty for an adapter
	// that is the only runtime of its kind (hermes, codex, claude), and for a
	// hub built before the key existed — the row then shows the name alone
	// rather than a word the hub never said.
	Runtime   string `json:"runtime"`
	Send      *bool  `json:"send"`
	Watch     *bool  `json:"watch"`
	Approvals *bool  `json:"approvals"`
	Interrupt *bool  `json:"interrupt"`
	Search    *bool  `json:"search"`
	// Expand: the adapter behind this hub cuts long tool bodies, so the hub's
	// expand=1 is a second, whole read (M60-B9). Nil is silence, not "no": a
	// hub built before the field existed omits it, and the window must keep the
	// switch it always offered rather than hide a control on an unknown answer.
	Expand *bool `json:"expand"`
	// Error is why the hub could not open this adapter at all (M85-S6): the
	// opener's own words, e.g. "claude: config directory …: no such file or
	// directory". Every endpoint for it answers 503 with the same sentence, and
	// the capability bits above are **absent** from the hub's answer — which is
	// not "this adapter cannot send", it is "nobody got to ask it". Empty is the
	// ordinary case.
	Error string `json:"error"`
}

// dead reports whether the hub said it could not open this adapter. Such an
// agent is still mounted and still listed (that is the point of M84-C18), so the
// window must be able to say which row is only a name.
func (a hubAgent) dead() bool { return a.Error != "" }

// key is the row's identity in the sidebar (views.go), not the agent's name in
// the protocol: the primary agent may have no name, and an empty key would make
// every unnamed row the same row.
func (a hubAgent) key() string {
	if a.Name == "" {
		return "primary"
	}
	return a.Name
}

// label is what the sidebar shows for the agent: the hub's name, or the absence
// of one said out loud (defaultAgentLabel), followed by the runtime when the
// adapter named one.
//
// The runtime word matters only because herdr has two: `herdr` is the TUI's
// socket and `herdr-core` is the `hc` core, and two rows whose names differ by a
// suffix are exactly the pair a person must not mix up (D0 rule 8 — a "send" in
// the wrong one is the wrong program). A hub that serves both says "tui" and
// "core" next to them; an adapter that is the only one of its kind says
// nothing and keeps its bare name.
func (a hubAgent) label() string {
	name := a.Name
	if name == "" {
		name = defaultAgentLabel
	}
	if r := strings.TrimSpace(a.Runtime); r != "" {
		return name + " · " + r
	}
	return name
}

// Agents asks the hub which adapters it serves. It is not part of the connect
// verdict: a hub too old to have /api/v1/agents answers 404 and the window keeps
// its single primary view, which is exactly what such a hub has.
func (h *httpSource) Agents(ctx context.Context) ([]hubAgent, error) {
	ctx, cancel := context.WithTimeout(ctx, hubReadTimeout)
	defer cancel()
	var resp struct {
		Agents  []hubAgent `json:"agents"`
		Count   int        `json:"count"`
		Primary string     `json:"primary"`
	}
	if err := h.do(ctx, http.MethodGet, "/api/v1/agents", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Agents, nil
}

// Sessions lists the hub's sessions. include_background is left at the hub's
// default (false), which is the same foreground view the direct adapter shows.
func (h *httpSource) Sessions(ctx context.Context) ([]proto.Session, error) {
	ctx, cancel := context.WithTimeout(ctx, hubReadTimeout)
	defer cancel()
	var resp struct {
		Sessions []proto.Session `json:"sessions"`
		Count    int             `json:"count"`
	}
	if err := h.do(ctx, http.MethodGet, h.apiRoot()+"/sessions", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Sessions, nil
}

// Transcript reads one session's whole transcript (the hub's cursor defaults to
// 0 = from the start).
func (h *httpSource) Transcript(ctx context.Context, id string) ([]proto.Event, error) {
	return h.transcript(ctx, id, false)
}

// TranscriptExpanded implements Expander: the same read with expand=1, which
// the hub passes to the adapter's agent.Cursor.Expand (hub.go handleTranscript,
// M11-C3) so the Codex, Claude and herdr adapters hand over the tool bodies they
// otherwise cut at 4000 runes. A hub too old for the query ignores it and
// answers the same trimmed read — which is why the window's switch says "ask for
// more", never "there is more".
func (h *httpSource) TranscriptExpanded(ctx context.Context, id string) ([]proto.Event, error) {
	return h.transcript(ctx, id, true)
}

func (h *httpSource) transcript(ctx context.Context, id string, expand bool) ([]proto.Event, error) {
	ctx, cancel := context.WithTimeout(ctx, hubReadTimeout)
	defer cancel()
	var resp struct {
		Events     []proto.Event `json:"events"`
		NextCursor int64         `json:"next_cursor"`
	}
	path := h.apiRoot() + "/sessions/" + url.PathEscape(id) + "/transcript"
	if expand {
		path += "?expand=1"
	}
	if err := h.do(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Events, nil
}

// Approvals lists what the hub's agent is blocked on: GET /api/v1/approvals
// (docs/M7-H2.md). The hub answers 501 when its adapter has no server→client
// requests, which is reported as errUnsupported: a fact about the backend, not a
// failure to retry.
func (h *httpSource) Approvals(ctx context.Context) ([]proto.Approval, error) {
	ctx, cancel := context.WithTimeout(ctx, hubReadTimeout)
	defer cancel()
	var resp struct {
		Approvals []proto.Approval `json:"approvals"`
		Count     int              `json:"count"`
	}
	if err := h.do(ctx, http.MethodGet, h.apiRoot()+"/approvals", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Approvals, nil
}

// Approve answers one pending request: POST /api/v1/approvals/{id} with
// {"choice": …}. A clarify's free text goes through Answer below (the hub takes
// {"answers": {"q1": "…"}} at the same path).
func (h *httpSource) Approve(ctx context.Context, requestID, choice string) error {
	if strings.TrimSpace(requestID) == "" {
		return errors.New("hub: no approval id to answer")
	}
	ctx, cancel := context.WithTimeout(ctx, hubReadTimeout)
	defer cancel()
	path := h.apiRoot() + "/approvals/" + url.PathEscape(requestID)
	return h.do(ctx, http.MethodPost, path, struct {
		Choice string `json:"choice"`
	}{Choice: choice}, nil)
}

// Answer answers a pending clarify: POST /api/v1/approvals/{id} with
// {"answers": {question id: text}} — never both keys, which the hub refuses
// because a body carrying both is a client that does not know what it is
// answering.
func (h *httpSource) Answer(ctx context.Context, requestID string, answers map[string]string) error {
	if strings.TrimSpace(requestID) == "" {
		return errors.New("hub: no request id to answer")
	}
	if len(answers) == 0 {
		return errors.New("hub: no answers to send")
	}
	ctx, cancel := context.WithTimeout(ctx, hubReadTimeout)
	defer cancel()
	path := h.apiRoot() + "/approvals/" + url.PathEscape(requestID)
	return h.do(ctx, http.MethodPost, path, struct {
		Answers map[string]string `json:"answers"`
	}{Answers: answers}, nil)
}

// Reply answers a sudo/secret prompt: POST /api/v1/approvals/{id} with
// {"value": "…"} — the third shape the same path takes (M58-H30). The value is
// never logged: it is a password or a secret, and the hub forwards it verbatim.
func (h *httpSource) Reply(ctx context.Context, requestID, value string) error {
	if strings.TrimSpace(requestID) == "" {
		return errors.New("hub: no request id to answer")
	}
	if value == "" {
		return errors.New("hub: no value to send")
	}
	ctx, cancel := context.WithTimeout(ctx, hubReadTimeout)
	defer cancel()
	path := h.apiRoot() + "/approvals/" + url.PathEscape(requestID)
	return h.do(ctx, http.MethodPost, path, struct {
		Value string `json:"value"`
	}{Value: value}, nil)
}

// Search asks the hub's agent for its own index's hits: GET
// /api/v1/search?q=…&limit=… (mounted agents go to
// /api/v1/agents/{name}/search, the same path rewrite as everything else).
//
// The hub answers 501 when the adapter behind it has no index (Codex, Claude),
// which statusError turns into errUnsupported: the window says so once and keeps
// the field out of the way, rather than showing a red line that will never clear.
func (h *httpSource) Search(ctx context.Context, query string, limit int) ([]proto.SearchHit, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil // nothing asked, nothing to say; the hub would 400
	}
	ctx, cancel := context.WithTimeout(ctx, hubReadTimeout)
	defer cancel()
	values := url.Values{"q": {q}}
	if limit > 0 {
		values.Set("limit", strconv.Itoa(limit))
	}
	var resp struct {
		Hits  []proto.SearchHit `json:"hits"`
		Count int               `json:"count"`
	}
	if err := h.do(ctx, http.MethodGet, h.apiRoot()+"/search?"+values.Encode(), nil, &resp); err != nil {
		return nil, err
	}
	return resp.Hits, nil
}

// Interrupt stops the turn a session is running: POST
// /api/v1/sessions/{id}/interrupt. Mounted agents go to
// /api/v1/agents/{name}/sessions/{id}/interrupt like every other path
// (apiRoot), so the button works whichever agent the window is reading.
//
// The hub answers 501 when its adapter cannot interrupt, which statusError
// reports as errUnsupported: a fact about the backend, not a failure to retry.
// The window stops offering the button on it rather than showing a red line
// that will never clear.
func (h *httpSource) Interrupt(ctx context.Context, sessionID string) error {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return errors.New("hub: no session to stop")
	}
	// An interrupt is one RPC to the service, not a turn: it gets the read
	// clock, not the send one.
	ctx, cancel := context.WithTimeout(ctx, hubReadTimeout)
	defer cancel()
	path := h.apiRoot() + "/sessions/" + url.PathEscape(id) + "/interrupt"
	return h.do(ctx, http.MethodPost, path, nil, nil)
}

// Send runs one turn: POST /api/v1/sessions for a new session, POST
// …/{id}/send to resume one.
//
// The hub answers a turn synchronously, so the turn's events arrive in one
// batch: OnEvent is called for each of them after the response lands, not as
// they are produced. That is the hub's shape in M4-H1 (no event stream yet);
// the composer therefore shows the answer when the turn ends, and the re-read
// that follows is still the authority.
func (h *httpSource) Send(ctx context.Context, req SendRequest) (SendResult, error) {
	ctx, cancel := context.WithTimeout(ctx, hubSendTimeout)
	defer cancel()

	var (
		method = http.MethodPost
		path   string
		body   any
	)
	if req.New {
		path = h.apiRoot() + "/sessions"
		body = struct {
			Cwd  string `json:"cwd"`
			Text string `json:"text"`
		}{Cwd: req.Cwd, Text: req.Text}
	} else {
		if strings.TrimSpace(req.SessionID) == "" {
			return SendResult{}, errors.New("hub: no session to send to")
		}
		path = h.apiRoot() + "/sessions/" + url.PathEscape(req.SessionID) + "/send"
		body = struct {
			Text string `json:"text"`
		}{Text: req.Text}
	}

	var resp struct {
		SessionID string            `json:"session_id"`
		Events    []proto.SendEvent `json:"events"`
	}
	if err := h.do(ctx, method, path, body, &resp); err != nil {
		return SendResult{}, err
	}

	// Hand the turn's frames to the UI in the order the hub reported them.
	if req.OnEvent != nil {
		for _, ev := range resp.Events {
			if err := req.OnEvent(ev); err != nil {
				break
			}
		}
	}
	if resp.SessionID == "" {
		return SendResult{}, errors.New("hub: the turn returned no session id")
	}
	return SendResult{SessionID: resp.SessionID, Text: turnText(resp.Events)}, nil
}

// turnText is the turn's whole reply: the terminal result frame's text when it
// has one, else the assistant_text frames joined. Same rule as the direct
// adapter (internal/agent/hermes/chat.go), so the two sources read alike.
func turnText(events []proto.SendEvent) string {
	var text strings.Builder
	result := ""
	for _, ev := range events {
		switch ev.Type {
		case proto.EventTurnResult:
			if ev.Text != "" {
				result = ev.Text
			}
		case proto.EventAssistantText:
			text.WriteString(ev.Text)
		}
	}
	if result != "" {
		return result
	}
	return text.String()
}

// do performs one request and decodes its JSON body into out (nil: no body
// expected). Every failure is translated into a sentence a person can act on:
// the raw Go error of a dial failure ("dial tcp 127.0.0.1:7799: connect:
// connection refused") is not something a UI should show.
func (h *httpSource) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("hub: cannot encode the request: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.base+path, reader)
	if err != nil {
		return fmt.Errorf("hub unreachable: %s", h.addr())
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}

	resp, err := h.client.Do(req)
	if err != nil {
		return h.transportError(ctx, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return h.statusError(resp)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, hubMaxBody)).Decode(out); err != nil {
		return fmt.Errorf("hub: %s %s did not answer with roost JSON (%v)", method, path, err)
	}
	return nil
}

// unreachableError is "nothing answered at addr": the hub is not there at all,
// or it did not answer in time (reason).
//
// It is a type, not a sentence, because the window tells this failure apart from
// every other one (M3-H6 §3): an unreachable endpoint shows the connect guidance
// — the command that starts it and a Retry — while a rejected token or a broken
// response gets its own answer. A string match on the message would make that
// decision depend on wording (conn.go, connStateOfErr).
type unreachableError struct {
	addr string
	// reason replaces the default "hub unreachable" when the connection was
	// made and then timed out: the sentence says which of the two happened.
	reason string
}

func (e *unreachableError) Error() string {
	if e.reason == "" {
		return "hub unreachable: " + e.addr
	}
	return e.reason + ": " + e.addr
}

// unauthorizedError is "the hub answered, and refused the token". It is a type
// for the same reason as unreachableError: it is the one failure the guidance
// describes in its own sentence instead of blaming the address (M3-H6 §3).
type unauthorizedError struct{ addr string }

func (e *unauthorizedError) Error() string { return "hub rejected the token" }

// unavailableError is "the hub answered, and the agent's own service behind it
// is not running" — the hub's 503 service_unavailable (M7-H1). The hub is up, so
// neither "start the hub" nor "fix the token" is true advice: the verdict stays
// connFailed and the sentence carries the one thing that helps, the copyable
// command the hub handed over (docs/PRINCIPLES.md rule 9). Before this type the
// hint was parsed and dropped, leaving the window saying "unavailable" with no
// advice at all.
type unavailableError struct {
	addr    string
	message string
	hint    string
	// command is the hub's own bare fix (M148-F6): the same thing hint says,
	// with the sentence taken off, so the window can draw it in a block with a
	// Copy button. "" when the hub offered only prose.
	command string
}

func (e *unavailableError) Error() string {
	msg := e.message
	if msg == "" {
		msg = "the agent's service behind the hub is not running"
	}
	if e.hint != "" {
		msg += " — " + e.hint
	}
	return msg
}

// transportError names the two transport failures a person can act on: the hub
// is not there, or it did not answer in time. Anything else keeps its Go text,
// because guessing would hide a real cause (a bad certificate, a proxy).
func (h *httpSource) transportError(ctx context.Context, err error) error {
	// A cancelled turn is the Cancel button, not a hub failure: pass the
	// context's own error through so the caller can tell them apart.
	if ctxErr := ctx.Err(); ctxErr != nil {
		switch {
		case errors.Is(ctxErr, context.Canceled):
			return ctxErr
		case errors.Is(ctxErr, context.DeadlineExceeded):
			return &unreachableError{addr: h.addr(), reason: "hub did not answer in time"}
		}
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return &unreachableError{addr: h.addr()}
	}
	return fmt.Errorf("hub unreachable: %s (%v)", h.addr(), err)
}

// statusError turns the hub's {"error":{"code","message"}} envelope into one
// short sentence (docs/M4-H1.md §4). 401 has its own words because it is the
// mistake a person actually makes (a stale or wrong token), and it is a type so
// the window can say "the hub is up but rejected the token" instead of showing
// the start command (conn.go).
func (h *httpSource) statusError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, hubMaxErrBody))
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Hint    string `json:"hint"`
			Command string `json:"command"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)
	message := strings.TrimSpace(envelope.Error.Message)
	hint := strings.TrimSpace(envelope.Error.Hint)
	command := strings.TrimSpace(envelope.Error.Command)

	// The status and the body together decide which failure this is: the hub
	// answers 401 with {"error":{"code":"unauthenticated",…}}, and a proxy in
	// front of it may turn that into a 403 that still says so.
	if connStateOfStatus(resp.StatusCode, body) == connUnauthorized {
		return &unauthorizedError{addr: h.addr()}
	}

	// The agent behind the hub, not the hub, is what is missing. Keeping the
	// hub's hint is the whole point of the 503 (roostd serve's own reply carries
	// "start it with: hermes serve"); the verdict is still connFailed because the
	// hub did answer (conn.go).
	if resp.StatusCode == http.StatusServiceUnavailable {
		return &unavailableError{addr: h.addr(), message: message, hint: hint, command: command}
	}

	// A capability answer, not a failure: the adapter behind the hub has no
	// pending requests to list (Codex, Claude, herdr) or cannot be interrupted.
	// The window hides the panel on this rather than showing a red line forever.
	if resp.StatusCode == http.StatusNotImplemented {
		return errUnsupported
	}

	switch resp.StatusCode {
	case http.StatusNotFound:
		if message == "" {
			return errors.New("hub: no such session")
		}
		return fmt.Errorf("hub: %s", message)
	case http.StatusBadRequest:
		if message == "" {
			return errors.New("hub rejected the request")
		}
		return fmt.Errorf("hub rejected the request: %s", message)
	case http.StatusGatewayTimeout:
		return errors.New("hub timed out waiting for the agent")
	}
	// Everything else is an upstream failure — 502 for an agent error, and the
	// only actionable part of the answer may be the hint the hub forwarded
	// (M30-H13: a refused credential in the backend's own words, e.g. "this
	// service wants an interactive login … start a second instance"). Without
	// it the line reads "HTTP 401: Unauthorized" and stops there, while
	// `roostd connect` on the same machine says what to do.
	if message == "" {
		message = resp.Status
	}
	if hint != "" {
		return fmt.Errorf("hub failed (%s): %s — %s", resp.Status, message, hint)
	}
	return fmt.Errorf("hub failed (%s): %s", resp.Status, message)
}

// addr is the hub's host:port, for error sentences: a URL with a token in it
// must never be echoed, and the host is what a person needs to check anyway.
func (h *httpSource) addr() string {
	u, err := url.Parse(h.base)
	if err != nil || u.Host == "" {
		return h.base
	}
	return u.Host
}

// sameAgents is the equality a []hubAgent signal needs (signal.NewFunc): two
// lists are the same list when every agent is the same agent, field for field.
// It exists because a slice is not comparable, and re-publishing an identical
// agent list would rebuild the sidebar's agent rows for nothing.
func sameAgents(a, b []hubAgent) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		// Expand is a pointer (nil = the hub did not say), so the structs are
		// not comparable field for field: two equal answers must be one answer.
		if a[i].Name != b[i].Name || a[i].Primary != b[i].Primary ||
			a[i].Send != b[i].Send || a[i].Watch != b[i].Watch ||
			a[i].Approvals != b[i].Approvals || a[i].Interrupt != b[i].Interrupt ||
			// The reason is part of the answer: an agent the hub has since
			// opened (or one that broke) is a different row, not the same one.
			a[i].Error != b[i].Error {
			return false
		}
		ax, bx := a[i].Expand, b[i].Expand
		if (ax == nil) != (bx == nil) || (ax != nil && *ax != *bx) {
			return false
		}
	}
	return true
}
