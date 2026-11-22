// Package hub is the roost HTTP hub: the network face that lets Web (WASM) and
// mobile clients reach adapters that only exist on the machine. The browser
// cannot talk to an agent's local service directly (no loopback socket, no
// token), so every read the Web client does comes through here.
//
// The hub knows nothing about a specific agent. Its whole backend surface is
// three narrow interfaces (SessionsLister / TranscriptReader / Sender) that
// main.go satisfies with the Hermes adapter and tests satisfy with fakes. The
// package therefore imports internal/agent (the contract) and internal/proto
// (the wire shapes), never internal/agent/hermes.
//
// Transport (PLAN.md §2, D3): JSON over HTTP with SSE for the event stream. No
// WebSocket, because Go's net/http on js/wasm cannot speak it. Security (D6):
// loopback by default, bearer token required on everything except /healthz, and
// CORS off unless an origin is explicitly allowed.
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// Backend is the adapter surface the hub drives. Each field may be satisfied by
// the same value; tests often use one fake for all three.
//
// Watch is optional (M6-H3): nil means the adapter has no push channel and
// /api/v1/events stays a heartbeat, exactly as it was before the feed existed.
type Backend struct {
	Sessions   SessionsLister
	Transcript TranscriptReader
	// Sender is optional the same way (M94-S11): an adapter that cannot run a
	// turn of its own (claude is read-only by design: it has a Send method on
	// the adapter interface only because the CLI's own `send` calls it and gets
	// the refusal). A hub over it leaves this nil, /api/v1/agents says
	// `send:false`, and both send endpoints answer 501 instead of forwarding a
	// refusal as a 502 — which read as "the agent is broken" for a fact that is
	// permanent and true before anyone presses.
	Sender Sender
	Watch  Watcher
	// Approvals and Interrupter are optional: an adapter that cannot answer a
	// blocked agent simply leaves them nil, and the endpoints answer 501
	// instead of pretending success.
	Approvals   Approver
	Interrupter Interrupter
	// Replier is optional the same way: it answers a request whose answer is one
	// string (a sudo password or a secret), which has neither choices nor a
	// question id. Only the Hermes adapter sets it; nil answers 501.
	Replier Replier
	// Searcher is optional the same way (M22-S1): an adapter without indexed
	// text (codex, claude) leaves it nil and /api/v1/search answers 501. The
	// hub does not emulate search over the transcript it can read: a filtered
	// substring scan would answer a different question than the agent's own
	// index and call the difference a result.
	Searcher Searcher
	// AuthHinter is optional the same way (M26-H12's blind spot 2). A 401 from
	// the agent's service means two different things — "this instance wants a
	// browser login, so there is no token for you to send" versus "the token you
	// sent is wrong" — with two different fixes. A backend that can tell them
	// apart says so here, and the hub forwards the sentence it gets in the
	// envelope's hint. Nil means the hub adds nothing, which is the case for
	// every adapter with no credential of its own (codex, claude, herdr).
	AuthHinter AuthHinter
	// Expander is optional the same way (M60-B9). The hub always forwards
	// expand=1 to the adapter's read, but whether that second read returns
	// anything the plain one cut is a fact only the adapter knows: Codex,
	// Claude and herdr bound a tool body at 4000 runes, Hermes never cuts.
	// A client that offers a "full output" switch needs this answer to avoid
	// offering one that can only re-read the same text. Nil means "unknown",
	// and every client must keep what it did before rather than hide a control
	// on a hub too old to say.
	Expander Expander
	// Screener is optional: an adapter whose runtime can hand back what the
	// program drew (herdr's pane, herdr-core's terminal) answers
	// GET /api/v1/sessions/{id}/screen. Nil means the endpoint answers 501 —
	// an adapter with no terminal to show must not answer an empty screen that
	// would read as "the program printed nothing".
	Screener Screener
	// Keyser is optional: an adapter whose terminal takes keystrokes answers
	// POST /api/v1/sessions/{id}/keys. Nil means 501 — the same rule as
	// Screener, and for the same reason: a client that reads "sent" from an
	// endpoint nobody implemented would believe its typing landed.
	//
	// A backend may have a screener and no keyser (a runtime that shows a
	// screen but accepts no input), which is why this is its own field rather
	// than a method hung off Screener.
	Keyser Keyser
	// Runtime is the adapter's own word for which runtime it is, when its family
	// has more than one (M152-C4): "tui" for herdr's socket, "core" for
	// herdr-core's OpenRPC. Empty means "this adapter is the only runtime of its
	// kind" (hermes, codex, claude) — not "unknown", so /api/v1/agents omits the
	// key rather than writing an empty string a client would have to filter.
	//
	// It is copied from the adapter by the caller (agent.RuntimeNamer), not
	// guessed here: a hub that mapped names to runtimes would be inventing a
	// fact the adapter never stated.
	Runtime string
	// Newer is optional: a backend whose adapter can start a *new* session
	// (agent.CapNew) answers POST /api/v1/sessions. Nil means the endpoint
	// answers 501 — the same rule Sender follows, and for the same reason: an
	// adapter that can send into an existing conversation but refuses to start
	// one (herdr types into a pane that already exists, herdr-core refuses to
	// create a terminal in the user's workspace) must say so before the person
	// types a first message, not after a 502 that reads like a broken agent.
	//
	// It is a separate field rather than a second method on Sender because the
	// two are different promises: `send:true, new:false` is a channel you can
	// reply in and cannot open (M216-U15).
	Newer Newer
	// Err says this agent was named but could not be opened (M84-C18): the
	// directory it reads is gone, the binary is missing, its settings will not
	// parse. It is not an adapter fact like the fields above, it is the absence
	// of one — so a backend with Err set answers every request with that
	// explanation (503) and /api/v1/agents reports the error instead of
	// inventing capabilities. Without it, a hub that kept serving its other
	// agents had no honest way to list this one: the dead stand-in implements
	// Sender, and "this agent can send" would be a claim nobody can check.
	// Build one with Unavailable so the three required interfaces are present.
	Err error
}

// Expander reports whether this backend's transcript read truncates long tool
// bodies (agent.CapExpand). It is an interface rather than a bool so the hub
// keeps its "a backend that cannot be asked does not answer" shape, and so a
// backend built by hand in a test says nothing until it means it.
type Expander interface {
	ExpandsTranscript() bool
}

// Newer reports whether this backend can start a new session, i.e. whether its
// adapter carries agent.CapNew. A hub that wired Sender but not this leaves
// POST /api/v1/sessions answering 501 instead of forwarding an adapter refusal
// as a gateway error.
type Newer interface {
	StartsSessions() bool
}

// AuthHinter explains a refused credential (401/403) in the backend's own words.
// The answer is one copyable instruction or "", never a guess: an adapter that
// cannot tell the two cases apart returns "" rather than picking one
// (docs/PRINCIPLES.md rule 9). It may read the service (Hermes' public
// /api/status) and must bounded that read itself.
type AuthHinter interface {
	AuthHint(err error) string
}

// Unavailable is the backend of an agent that was named but could not be
// opened (M84-C18). Every read and write answers 503 service_unavailable with
// the opener's own words, and /api/v1/agents carries the same sentence, so a
// hub serving several agents keeps the ones that work and explains the one that
// does not (docs/PRINCIPLES.md rule 9: no silent degradation).
func Unavailable(err error) Backend {
	dead := deadBackend{err: err}
	return Backend{Sessions: dead, Transcript: dead, Sender: dead, Err: err}
}

// deadBackend answers every call with the reason the agent never opened. It
// implements the three required interfaces so the hub's validation and its
// handlers stay one shape; the optional ones stay nil, which is why
// /api/v1/agents must read Backend.Err rather than these methods — and why
// every handler that keys off an optional interface must ask deadAgent first
// (M85-S6): a nil Approvals means "this adapter has none" only when there was
// an adapter.
type deadBackend struct{ err error }

func (d deadBackend) unavailable() error {
	if d.err == nil {
		return &UnavailableError{Err: errors.New("this agent could not be opened")}
	}
	return &UnavailableError{Err: d.err}
}

func (d deadBackend) List(context.Context, agent.ListOptions) ([]proto.Session, error) {
	return nil, d.unavailable()
}

func (d deadBackend) Transcript(context.Context, string, agent.Cursor, int) ([]proto.Event, agent.Cursor, error) {
	return nil, agent.Cursor{}, d.unavailable()
}

func (d deadBackend) Send(context.Context, agent.SendRequest) (*agent.SendResult, error) {
	return nil, d.unavailable()
}

// SessionsLister lists sessions (GET /api/v1/sessions, GET /healthz).
type SessionsLister interface {
	List(ctx context.Context, opt agent.ListOptions) ([]proto.Session, error)
}

// TranscriptReader reads a transcript incrementally
// (GET /api/v1/sessions/{id}/transcript).
type TranscriptReader interface {
	Transcript(ctx context.Context, id string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error)
}

// Sender runs one headless turn (POST /api/v1/sessions, POST .../send).
type Sender interface {
	Send(ctx context.Context, req agent.SendRequest) (*agent.SendResult, error)
}

// Approver is the human-in-the-loop surface (GET /api/v1/approvals,
// POST /api/v1/approvals/{id}). It is the agent's own pending map, so it needs
// no round trip to the service.
type Approver interface {
	Pending() []proto.Approval
	Approve(requestID, choice string) error
	Answer(requestID string, answers map[string]string) error
}

// Interrupter stops the turn a session is running
// (POST /api/v1/sessions/{id}/interrupt).
type Interrupter interface {
	Interrupt(ctx context.Context, sessionID string) error
}

// Replier answers a request whose answer is one string — a sudo password or a
// secret value (Hermes' `_ask`: the service reads {"value": …}). It is separate
// from Approver for the same reason Interrupter is: an adapter that only knows
// choices must not grow a method it cannot honour. A backend that leaves it nil
// answers 501 to a value answer.
type Replier interface {
	Reply(requestID, value string) error
}

// Searcher is full-text search over the agent's own index
// (GET /api/v1/search?q=…&limit=…&source=…).
//
// The source filter is the adapter's job (agent.SearchOptions.Source): the
// service has no dependable source parameter, so a hub that re-filtered here
// would be filtering a window the adapter already cut.
type Searcher interface {
	Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error)
}

// Screener reads a session's terminal as a terminal (GET
// /api/v1/sessions/{id}/screen): the pane's text as the program drew it, which
// is not the transcript. The two are different documents — a transcript is
// roost's rendering of a conversation, a screen is what the program painted —
// and the experience axis' fourth item ("the terminal is still there") needs
// the second one.
//
// It is a read. Nothing here types: the pane is the user's live terminal, and
// Send's workspace gate stays the only write path (docs/PRINCIPLES.md rule 6).
type Screener interface {
	Screen(ctx context.Context, sessionID string, lines int) (agent.ScreenText, error)
}

// Keyser types into a session's terminal (POST /api/v1/sessions/{id}/keys): the
// write half of the same idea — the user is looking at the program's own
// screen, so the thing they need is a keystroke, not a message.
//
// It is a write, and the ones who gate it are the adapter and the assembly,
// not this package: the hub cannot tell a pane the user is working in from a
// probe pane, and a hub that guessed would be the one component that could type
// into the wrong terminal (docs/PRINCIPLES.md rule 6). internal/cli leaves
// Keyser nil unless the adapter declares CapKeys *and* a probe workspace was
// named, and the adapter checks the target against the runtime's own answer.
type Keyser interface {
	Keys(ctx context.Context, req agent.KeysRequest) (*agent.KeysResult, error)
}

// Watcher is the push feed behind GET /api/v1/events: one channel of events,
// already mapped to proto, closed when ctx is done.
//
// The hub does not care how the events are produced (a herdr subscription, a
// poll folded into a channel, a fake in a test). It only requires that
// cancelling ctx ends the producer: a disconnected SSE client must not leave a
// goroutine behind (docs/PRINCIPLES.md rule 8).
type Watcher interface {
	Watch(ctx context.Context) (<-chan proto.Event, error)
}

// Errors an adapter can wrap to steer the HTTP status code. Anything else is
// reported as 502 upstream_error, because "the agent failed" and "roost is
// broken" are different things and a client should not have to parse prose.
var (
	// ErrNotFound marks an unknown session (404).
	ErrNotFound = errors.New("not found")
	// ErrBadRequest marks a request the adapter itself refuses (400).
	ErrBadRequest = errors.New("bad request")
	// ErrTimeout marks a turn that ran out of time (504).
	ErrTimeout = errors.New("timed out")
)

// UnavailableError is "the agent's own service is not running" (M7-H1): the
// agent is fine, roost is fine, the thing in between is not. It is its own type
// because it carries the hint a client shows the user — one copyable command —
// and because 503 is the honest status for it (docs/PRINCIPLES.md rule 9).
type UnavailableError struct {
	Err  error
	Hint string
	// Command is the same fix as Hint, but bare: one line to paste into a
	// shell, with no sentence around it (M148-F6). A client can render Hint as
	// prose and Command in a block with a Copy button; a command that is only
	// prose in a 4-line error label is a fix nobody can copy.
	Command string
}

func (e *UnavailableError) Error() string {
	if e.Err == nil {
		return "service unavailable"
	}
	return e.Err.Error()
}

func (e *UnavailableError) Unwrap() error { return e.Err }

// Error codes used in the {"error":{"code","message"}} envelope.
const (
	CodeUnauthorized = "unauthorized"
	CodeNotFound     = "not_found"
	CodeBadRequest   = "bad_request"
	CodeUpstream     = "upstream_error"
	// CodeUnavailable is "the agent's service is not running" (503).
	CodeUnavailable = "service_unavailable"
	// CodeUnsupported is "this adapter cannot do that" (501): the endpoint is
	// real, the backend behind it just has no such capability.
	CodeUnsupported = "unsupported"
	// CodeInternal is "roost itself failed" (500): distinct from CodeUpstream,
	// which blames the agent. Token rotation that cannot persist the new token
	// is the current case.
	CodeInternal = "internal_error"
)

// Defaults for the two tunables that have a spec-mandated value.
const (
	// DefaultSendTimeout bounds a synchronous send (the spec's 600000 ms).
	DefaultSendTimeout = 600 * time.Second
	// DefaultHeartbeat is the SSE comment interval (the spec's 15 s).
	DefaultHeartbeat = 15 * time.Second
	// DefaultRetry is how long the stream asks a dropped client to wait before
	// reconnecting. Three seconds is the point where a restart of `roostd
	// serve` is picked up quickly without a reconnect storm.
	DefaultRetry = 3 * time.Second
	// DefaultLinger keeps the upstream subscription alive for 20 s after its
	// last client leaves. The app's first reconnect attempt is at 1 s, so a
	// flapping link resumes from the ring instead of re-reading everything;
	// 20 s is long enough for a backoff ramp and short enough that a closed
	// window leaves nothing running.
	DefaultLinger = 20 * time.Second
)

// Options configures a Server.
type Options struct {
	// Token is the bearer token clients must present. Required.
	Token string
	// AllowedOrigins is the CORS allow-list. Empty means CORS is off: no
	// Access-Control-* headers are ever emitted (the spec's default). Entries
	// are canonicalised and validated by New: a value that a browser could
	// never send (no scheme, a path, "null") is an error, not a rule that
	// silently matches nothing.
	AllowedOrigins []string
	// Version is reported by /healthz.
	Version string
	// SendTimeout bounds POST .../send when the caller gives no timeout_ms.
	SendTimeout time.Duration
	// Heartbeat is the SSE ping interval.
	Heartbeat time.Duration
	// TokenGrace is how long the replaced token keeps working after a rotation
	// (POST /api/v1/token/rotate). Zero means DefaultRotateGrace; a negative
	// value turns the grace window off, so a rotation is immediate.
	TokenGrace time.Duration
	// PersistToken writes a rotated token where the next start will find it
	// (~/.config/roost/token in `serve`). nil means "rotate in memory only":
	// the response then says persisted=false instead of pretending.
	PersistToken func(token string) error
	// Logf, when set, receives one line per rotation. It never sees the token.
	Logf func(format string, args ...any)
	// Now is the clock, for tests. Nil means time.Now.
	Now func() time.Time
	// Replay is how many recent event frames /api/v1/events keeps so a
	// reconnecting client can resume instead of re-reading the session list.
	// Zero means DefaultReplay; a negative value keeps none (ids still flow,
	// and a resumed stream always says continuity was lost).
	Replay int
	// Retry is the hint the stream gives a client for how long to wait before
	// reconnecting, in milliseconds (the SSE `retry:` field). Zero means
	// DefaultRetry.
	Retry time.Duration
	// Linger is how long the upstream subscription survives after its last
	// client disconnects, so a client that reconnects within that window can
	// resume without a hole. Zero means DefaultLinger; a negative value stops
	// the producer at once.
	Linger time.Duration
	// Agents are extra adapters served beside the primary one under
	// /api/v1/agents/{name}/… (M19-H10). The primary backend (the one passed to
	// New) keeps the bare /api/v1/* paths, so a one-agent hub is exactly what it
	// was. Each mounted agent gets its own event feed and its own cursor space;
	// the bearer token is shared, because one hub is one door.
	Agents map[string]Backend
	// PrimaryName names the agent served at the bare paths, so GET
	// /api/v1/agents can say which one that is and a client can reach it either
	// way (/api/v1/sessions and /api/v1/agents/hermes/sessions). Empty keeps the
	// bare paths anonymous, which is what a one-fake test wants.
	PrimaryName string
}

// surface is one served adapter: its backend and its own event feed. A hub with
// one agent has exactly one surface and it is the primary, mounted at the bare
// paths.
type surface struct {
	name    string // "" for the primary agent: it is not under /agents/{name}
	backend Backend
	feed    *feed
}

// Server implements http.Handler for the roost HTTP API.
type Server struct {
	primary      *surface
	agents       map[string]*surface
	agentOrder   []string
	tokens       *tokenRing
	tokenGrace   time.Duration
	persistToken func(token string) error
	logf         func(format string, args ...any)
	origins      map[string]bool
	allowAny     bool // --allow-origin '*' was passed
	version      string
	sendTimeout  time.Duration
	heartbeat    time.Duration
	now          func() time.Time
	feed         *feed
	retry        time.Duration
}

// validateBackend refuses a backend that cannot answer the two reads every agent
// must answer. prefix is "" for the primary so the message keeps its historical
// wording.
//
// Sender is deliberately not required (M94-S11): a read-only adapter is a real
// agent to observe, and requiring a write it can only refuse would either make
// `serve --agent claude` impossible or force the CLI to hand the hub a method
// that can only fail — which is how `send:true` got written about an adapter
// whose own Capabilities() has no send bit.
func validateBackend(prefix string, backend Backend) error {
	switch {
	case backend.Sessions == nil:
		return fmt.Errorf("hub: %sSessionsLister is required", prefix)
	case backend.Transcript == nil:
		return fmt.Errorf("hub: %sTranscriptReader is required", prefix)
	}
	return nil
}

// AgentNameOK accepts what a URL segment can carry and a person can type: lower
// case letters, digits, '-' and '_', 1 to 32 of them. It refuses the two names
// the path itself uses as segments, because /api/v1/agents/agents/sessions would
// otherwise be a hub serving an agent called "agents" — legal but a trap.
//
// Exported because a client that builds the mounted path by hand (roostd's
// --agent) has to refuse exactly what New refuses: two rules that drift apart
// turn a typo into a 404 from the hub instead of a sentence from the CLI.
func AgentNameOK(name string) bool {
	if name == "" || len(name) > 32 || name == "agents" {
		return false
	}
	for i, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case (c == '-' || c == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}

// New validates the backend and options and returns a ready handler.
func New(backend Backend, opt Options) (*Server, error) {
	if err := validateBackend("", backend); err != nil {
		return nil, err
	}
	if opt.Token == "" {
		// Refusing an empty token is the whole point of D6: an unauthenticated
		// hub on a LAN is an open remote-control port.
		return nil, errors.New("hub: token is required")
	}
	for name, b := range opt.Agents {
		if !AgentNameOK(name) {
			return nil, fmt.Errorf("hub: agent name %q is not a URL-safe name (lower case letters, digits, '-' and '_', at most 32)", name)
		}
		if err := validateBackend("agent "+name+": ", b); err != nil {
			return nil, err
		}
	}
	if opt.PrimaryName != "" {
		if !AgentNameOK(opt.PrimaryName) {
			return nil, fmt.Errorf("hub: primary agent name %q is not a URL-safe name (lower case letters, digits, '-' and '_', at most 32)", opt.PrimaryName)
		}
		if _, clash := opt.Agents[opt.PrimaryName]; clash {
			return nil, fmt.Errorf("hub: agent %q is both the primary and a mounted agent", opt.PrimaryName)
		}
	}
	s := &Server{
		agents:       make(map[string]*surface, len(opt.Agents)),
		tokens:       newTokenRing(opt.Token),
		tokenGrace:   opt.TokenGrace,
		persistToken: opt.PersistToken,
		logf:         opt.Logf,
		origins:      make(map[string]bool, len(opt.AllowedOrigins)),
		version:      opt.Version,
		sendTimeout:  opt.SendTimeout,
		heartbeat:    opt.Heartbeat,
		now:          opt.Now,
	}
	origins, allowAny, err := parseOrigins(opt.AllowedOrigins)
	if err != nil {
		return nil, fmt.Errorf("hub: %w", err)
	}
	s.origins, s.allowAny = origins, allowAny
	if s.version == "" {
		s.version = "dev"
	}
	if s.sendTimeout <= 0 {
		s.sendTimeout = DefaultSendTimeout
	}
	if s.heartbeat <= 0 {
		s.heartbeat = DefaultHeartbeat
	}
	switch {
	case s.tokenGrace == 0:
		s.tokenGrace = DefaultRotateGrace
	case s.tokenGrace < 0:
		s.tokenGrace = 0 // explicit "no grace window"
	}
	if s.now == nil {
		s.now = time.Now
	}
	linger := opt.Linger
	switch {
	case linger == 0:
		linger = DefaultLinger
	case linger < 0:
		linger = 0 // explicit "stop the feed as soon as the last client leaves"
	}
	replay := opt.Replay
	if replay == 0 {
		replay = DefaultReplay
	}
	s.primary = newSurface(opt.PrimaryName, backend, replay, linger)
	// A stable order makes GET /api/v1/agents the same list twice in a row.
	s.agentOrder = make([]string, 0, len(opt.Agents))
	for name := range opt.Agents {
		s.agentOrder = append(s.agentOrder, name)
	}
	sort.Strings(s.agentOrder)
	for _, name := range s.agentOrder {
		s.agents[name] = newSurface(name, opt.Agents[name], replay, linger)
	}
	s.retry = opt.Retry
	if s.retry <= 0 {
		s.retry = DefaultRetry
	}
	return s, nil
}

func (s *Server) surfaceFor(name string) (*surface, bool) {
	if sv, ok := s.agents[name]; ok {
		return sv, true
	}
	if s.primary.name != "" && s.primary.name == name {
		return s.primary, true
	}
	return nil, false
}

func newSurface(name string, b Backend, replay int, linger time.Duration) *surface {
	return &surface{name: name, backend: b, feed: newFeed(b.Watch, replay, linger)}
}

// ServeHTTP routes the /api/v1 surface. It parses the path itself instead of
// using http.ServeMux, because ServeMux cleans paths: "/api/v1/sessions/.." is
// answered with a 301 redirect, while the spec requires a 400 and a session id
// is never allowed to be a dot segment.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// CORS preflight first: a browser never sends Authorization on OPTIONS.
	if s.applyCORS(w, r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	segs, ok := splitPath(r.URL.EscapedPath())
	if !ok {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "malformed path")
		return
	}

	// /healthz is the only unauthenticated endpoint (liveness probes).
	if len(segs) == 1 && segs[0] == "healthz" {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		s.handleHealth(w, r)
		return
	}

	if !s.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="roost"`)
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "missing or invalid bearer token")
		return
	}

	isAPI := len(segs) >= 3 && segs[0] == "api" && segs[1] == "v1"
	if !isAPI {
		writeError(w, http.StatusNotFound, CodeNotFound, "no such endpoint")
		return
	}

	// /api/v1/agents names the adapters this hub serves; /api/v1/agents/{name}/…
	// is that agent's own /api/v1/… (M19-H10). Rewriting the segments rather than
	// duplicating the switch is what keeps one- and many-agent hubs identical
	// below this line.
	sv := s.primary
	if segs[2] == "agents" {
		if len(segs) == 3 {
			if r.Method != http.MethodGet {
				methodNotAllowed(w, "GET")
				return
			}
			s.handleAgents(w, r)
			return
		}
		mounted, ok := s.surfaceFor(segs[3])
		if !ok {
			writeError(w, http.StatusNotFound, CodeNotFound, "no such agent")
			return
		}
		if len(segs) == 4 {
			// /api/v1/agents/{name} on its own is not an endpoint: the
			// agent's surface is named by what follows.
			writeError(w, http.StatusNotFound, CodeNotFound, "no such endpoint")
			return
		}
		sv = mounted
		segs = append([]string{"api", "v1"}, segs[4:]...)
	}

	switch {
	case len(segs) == 3 && segs[2] == "sessions":
		switch r.Method {
		case http.MethodGet:
			s.handleListSessions(w, r, sv)
		case http.MethodPost:
			s.handleCreateSession(w, r, sv)
		default:
			methodNotAllowed(w, "GET, POST")
		}
	case len(segs) == 3 && segs[2] == "events":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		s.handleEvents(w, r, sv)
	case len(segs) == 5 && segs[2] == "sessions" && segs[4] == "transcript":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		s.handleTranscript(w, r, sv, segs[3])
	case len(segs) == 5 && segs[2] == "sessions" && segs[4] == "screen":
		// The terminal as a terminal (the experience axis' fourth item): the
		// same read the transcript's fallback uses, answered as a screen
		// instead of as a message. A hub whose adapter has no terminal to read
		// answers 501 rather than an empty screen, which would read as "the
		// program printed nothing" (D0 rule 8).
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		s.handleScreen(w, r, sv, segs[3])
	case len(segs) == 5 && segs[2] == "sessions" && segs[4] == "keys":
		// The write half of the terminal view: keystrokes into the pane the
		// screen read just showed. A hub whose adapter has no keys to give
		// answers 501 — reading "sent" from an unimplemented endpoint would
		// make a person believe their typing landed.
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		s.handleKeys(w, r, sv, segs[3])
	case len(segs) == 5 && segs[2] == "sessions" && segs[4] == "interrupt":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		s.handleInterrupt(w, r, sv, segs[3])
	case len(segs) == 4 && segs[2] == "token" && segs[3] == "rotate":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		s.handleRotate(w, r)
	case len(segs) == 3 && segs[2] == "search":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		s.handleSearch(w, r, sv)
	case len(segs) == 3 && segs[2] == "approvals":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		s.handleApprovals(w, r, sv)
	case len(segs) == 4 && segs[2] == "approvals":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		s.handleApprovalAnswer(w, r, sv, segs[3])
	case len(segs) == 5 && segs[2] == "sessions" && segs[4] == "send":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		s.handleSend(w, r, sv, segs[3])
	default:
		writeError(w, http.StatusNotFound, CodeNotFound, "no such endpoint")
	}
}

// splitPath turns an escaped URL path into decoded segments. It rejects empty,
// "." and ".." segments and any segment that decodes to a separator, which is
// what stops an id from escaping its route (".." → 400, not a redirect).
func splitPath(escaped string) ([]string, bool) {
	if !strings.HasPrefix(escaped, "/") {
		return nil, false
	}
	trimmed := strings.TrimPrefix(escaped, "/")
	if trimmed == "" {
		return nil, true
	}
	trimmed = strings.TrimSuffix(trimmed, "/")
	if trimmed == "" {
		return nil, true
	}
	raw := strings.Split(trimmed, "/")
	out := make([]string, len(raw))
	for i, part := range raw {
		dec, err := url.PathUnescape(part)
		if err != nil {
			return nil, false
		}
		switch {
		case dec == "":
			return nil, false
		case dec == "." || dec == "..":
			return nil, false
		case strings.ContainsAny(dec, "/\\"):
			// %2F inside an id would otherwise smuggle a path separator past
			// the segment split.
			return nil, false
		case strings.ContainsRune(dec, 0):
			return nil, false
		}
		out[i] = dec
	}
	return out, true
}

// authorized checks the bearer token in constant time. The SSE endpoint also
// accepts ?token= because the browser EventSource API cannot set headers; every
// other endpoint is header-only.
func (s *Server) authorized(r *http.Request) bool {
	got := bearerToken(r.Header.Get("Authorization"))
	if got == "" && isEventsPath(r.URL.EscapedPath()) {
		got = r.URL.Query().Get("token")
	}
	if got == "" {
		return false
	}
	ok, _ := s.tokens.check(got, s.now())
	return ok
}

func isEventsPath(escaped string) bool {
	segs, ok := splitPath(escaped)
	if !ok {
		return false
	}
	switch {
	case len(segs) == 3 && segs[0] == "api" && segs[1] == "v1":
		return segs[2] == "events"
	case len(segs) == 5 && segs[0] == "api" && segs[1] == "v1" && segs[2] == "agents":
		// A mounted agent's stream takes ?token= for the same reason the
		// primary one does: EventSource cannot set a header.
		return segs[4] == "events"
	}
	return false
}

func bearerToken(header string) string {
	const prefix = "bearer "
	if len(header) < len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(header[len(prefix):])
}

// applyCORS emits Access-Control-* headers only for an allowed origin and
// reports whether the request was a preflight. With no --allow-origin the hub
// emits no CORS headers at all (not even Vary), which is the spec's default.
func (s *Server) applyCORS(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	allowed := false
	if origin != "" {
		if s.allowAny {
			allowed = true
		} else if c, err := canonicalOrigin(origin); err == nil && s.origins[c] {
			allowed, origin = true, c
		}
	}
	if allowed {
		h := w.Header()
		h.Add("Vary", "Origin")
		if s.allowAny {
			h.Set("Access-Control-Allow-Origin", "*")
		} else {
			h.Set("Access-Control-Allow-Origin", origin)
		}
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		// Cache-Control and Last-Event-ID are what app/live.go sends on the SSE
		// stream; neither is CORS-safelisted, so leaving them off makes every
		// browser preflight fail and the Web build silently lose live updates.
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Cache-Control, Last-Event-ID")
		h.Set("Access-Control-Max-Age", "600")
	}
	return r.Method == http.MethodOptions
}

// --- handlers -------------------------------------------------------------

type sessionsResponse struct {
	Sessions []proto.Session `json:"sessions"`
	Count    int             `json:"count"`
}

type transcriptResponse struct {
	Events     []proto.Event `json:"events"`
	NextCursor int64         `json:"next_cursor"`
}

type sendResponse struct {
	SessionID string            `json:"session_id"`
	Events    []proto.SendEvent `json:"events"`
}

type healthResponse struct {
	OK       bool   `json:"ok"`
	Version  string `json:"version"`
	Sessions int    `json:"sessions"`
	// SessionsError is present only when the session count could not be read;
	// the process is still alive, so ok stays true.
	SessionsError string `json:"sessions_error,omitempty"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	resp := healthResponse{OK: true, Version: s.version}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	sessions, err := s.primary.backend.Sessions.List(ctx, agent.ListOptions{Limit: 0})
	if err != nil {
		resp.SessionsError = err.Error()
	} else {
		resp.Sessions = len(sessions)
	}
	writeJSON(w, http.StatusOK, resp)
}

// agentsResponse is the body of GET /api/v1/agents: the adapters this hub
// serves and what each can actually do (M19-H10). A client reads the same names
// it is about to put in /api/v1/agents/{name}/…, and one that cannot send or
// watch is marked so instead of failing later.
type agentsResponse struct {
	Agents []agentInfo `json:"agents"`
	Count  int         `json:"count"`
	// Primary is the agent served at the bare /api/v1/* paths (empty when the
	// caller did not name it, as in a test with a fake backend).
	Primary string `json:"primary"`
}

type agentInfo struct {
	Name    string `json:"name"`
	Primary bool   `json:"primary"`
	// Runtime is which runtime of this family answered (M152-C4): "tui" or
	// "core" for the two herdr runtimes, absent for an adapter that is the only
	// one of its kind. A client prints it next to the name so a person can tell
	// `herdr` from `herdr-core` by channel, not by suffix. An unavailable agent
	// omits it for the same reason it omits the capability bits: nobody got to
	// ask the adapter.
	Runtime string `json:"runtime,omitempty"`
	// The capability bits are tri-state on the wire (M90-S7): true is "the hub
	// asked the adapter and it can", false is "asked and it cannot", and the
	// key being absent is "nobody got to ask". The third case is the whole
	// reason they are pointers — an unavailable agent (Error below) has no
	// adapter behind it, and a plain bool would have written `"send":false`,
	// which is a claim about an adapter nobody has seen.
	Send      *bool `json:"send,omitempty"`
	Watch     *bool `json:"watch,omitempty"`
	Approvals *bool `json:"approvals,omitempty"`
	Interrupt *bool `json:"interrupt,omitempty"`
	Search    *bool `json:"search,omitempty"`
	// Terminal: this adapter can hand back its runtime's screen, so a client
	// may offer "switch to the terminal". Absent for an adapter whose runtime
	// has no terminal to read (hermes, codex, claude), for the same tri-state
	// reason as the bits above.
	Terminal *bool `json:"terminal,omitempty"`
	// New: this adapter can start a session of its own, so a client may offer
	// "new conversation". Absent when nobody asked; false is the answer for a
	// channel that only types into something that already exists (herdr's pane,
	// herdr-core's terminal). `send:true` with `new:false` is the common case
	// and the one a client must not guess (M216-U15).
	New *bool `json:"new,omitempty"`
	// Keys: this adapter's terminal takes keystrokes, so a client may offer an
	// input line on the terminal view (the write half of the fourth item).
	// Absent when nobody asked, false when the adapter said no — and nil for a
	// channel with no terminal at all is the *absence* of the question rather
	// than an answer, which is why the key is a pointer like its neighbours.
	Keys *bool `json:"keys,omitempty"`
	// Expand: this adapter's reads cut long tool bodies, so expand=1 is a
	// second, different read rather than the same one twice (M60-B9). For an
	// agent that opened it is always written (true or false): a hub that answers
	// /api/v1/agents says what it knows, and the absence of the key is what a
	// client reads as "no answer to this question". An unavailable agent omits
	// it for exactly that reason (M84-C18).
	Expand *bool `json:"expand,omitempty"`
	// Error is set when the agent was named but could not be opened (M84-C18).
	// An agent with this set carries **no capability key at all** — not one of
	// them is false, because there is no adapter to ask. A client that reads a
	// flag before this field sees silence, which is the truth.
	Error string `json:"error,omitempty"`
}

// capability is how a bit that *was* asked gets onto the wire: false is an
// answer and must be written, so the pointer is never nil for an open adapter.
func capability(v bool) *bool { return &v }

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	list := make([]agentInfo, 0, len(s.agents)+1)
	list = append(list, infoOf(s.primary, true))
	for _, name := range s.agentOrder {
		list = append(list, infoOf(s.agents[name], false))
	}
	writeJSON(w, http.StatusOK, agentsResponse{Agents: list, Count: len(list), Primary: s.primary.name})
}

func infoOf(sv *surface, primary bool) agentInfo {
	if sv.backend.Err != nil {
		// The opener's own words, nothing invented: no capability key at all
		// (not even a false one), no expand answer. Every endpoint for this
		// agent answers 503 with it.
		return agentInfo{Name: sv.name, Primary: primary, Error: sv.backend.Err.Error()}
	}
	expand := false
	if e, ok := sv.backend.Expander.(Expander); ok {
		expand = e.ExpandsTranscript()
	}
	// A pointer, not a bool: false is an answer ("this adapter never cuts"),
	// nil would be silence, and the two mean different things to a client.
	cut := expand
	return agentInfo{
		Name:      sv.name,
		Primary:   primary,
		Runtime:   sv.backend.Runtime,
		Send:      capability(sv.backend.Sender != nil),
		New:       capability(newable(sv.backend)),
		Watch:     capability(sv.backend.Watch != nil),
		Approvals: capability(sv.backend.Approvals != nil),
		Interrupt: capability(sv.backend.Interrupter != nil),
		Search:    capability(sv.backend.Searcher != nil),
		Terminal:  capability(sv.backend.Screener != nil),
		Keys:      capability(sv.backend.Keyser != nil),
		Expand:    &cut,
	}
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request, sv *surface) {
	q := r.URL.Query()
	includeBackground, err := queryBool(q, "include_background", false)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	limit, err := queryInt(q, "limit", 0, 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	sessions, err := sv.backend.Sessions.List(r.Context(), agent.ListOptions{
		Limit:             limit,
		IncludeBackground: includeBackground,
	})
	if err != nil {
		s.fail(w, sv, err)
		return
	}
	if sessions == nil {
		sessions = []proto.Session{}
	}
	writeJSON(w, http.StatusOK, sessionsResponse{Sessions: sessions, Count: len(sessions)})
}

func (s *Server) handleTranscript(w http.ResponseWriter, r *http.Request, sv *surface, id string) {
	q := r.URL.Query()
	sinceID, err := queryInt64(q, "since_id", 0, 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	limit, err := queryInt(q, "limit", 0, 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	// expand=1 asks for untruncated tool bodies (M11-C3). It is the same
	// read, only more of it, so it cannot change the cursor.
	expand, err := queryBool(q, "expand", false)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	events, next, err := sv.backend.Transcript.Transcript(r.Context(), id, agent.Cursor{SinceID: sinceID, Expand: expand}, limit)
	if err != nil {
		s.fail(w, sv, err)
		return
	}
	if events == nil {
		events = []proto.Event{}
	}
	writeJSON(w, http.StatusOK, transcriptResponse{Events: events, NextCursor: next.SinceID})
}

// screenResponse is GET /api/v1/sessions/{id}/screen. The fields are the
// runtime's own (agent.ScreenText), forwarded rather than derived: a client
// that shows a caption above the text needs to know which party said it.
type screenResponse struct {
	Text     string `json:"text"`
	Lines    int    `json:"lines,omitempty"`
	How      string `json:"how,omitempty"`
	Complete *bool  `json:"complete,omitempty"`
	Why      string `json:"why,omitempty"`
}

func (s *Server) handleScreen(w http.ResponseWriter, r *http.Request, sv *surface, id string) {
	// A backend with no terminal to read says so before anything else: 501 is
	// "this adapter has no such surface", which is a permanent fact, not a
	// gateway failure (same shape as send/interrupt/approvals above).
	if sv.backend.Screener == nil {
		writeError(w, http.StatusNotImplemented, CodeUnsupported, "this adapter has no terminal to read")
		return
	}
	lines, err := queryInt(r.URL.Query(), "lines", 0, 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	screen, err := sv.backend.Screener.Screen(r.Context(), id, lines)
	if err != nil {
		s.fail(w, sv, err)
		return
	}
	writeJSON(w, http.StatusOK, screenResponse{
		Text:     screen.Text,
		Lines:    screen.Lines,
		How:      screen.How,
		Complete: screen.Complete,
		Why:      screen.Why,
	})
}

// keysResponse is one keystroke call's answer: the screen after the keys
// landed, in the same shape /screen answers, so a client can replace what it is
// showing without a second request.
type keysResponse struct {
	SessionID string         `json:"session_id"`
	Text      string         `json:"text,omitempty"`
	Keys      []string       `json:"keys,omitempty"`
	Screen    screenResponse `json:"screen"`
}

func (s *Server) handleKeys(w http.ResponseWriter, r *http.Request, sv *surface, id string) {
	if sv.backend.Keyser == nil {
		writeError(w, http.StatusNotImplemented, CodeUnsupported, "this adapter has no terminal to type into")
		return
	}
	var body struct {
		Text string   `json:"text"`
		Keys []string `json:"keys"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	if body.Text == "" && len(body.Keys) == 0 {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "text or keys is required")
		return
	}
	res, err := sv.backend.Keyser.Keys(r.Context(), agent.KeysRequest{
		SessionID: id,
		Text:      body.Text,
		Keys:      body.Keys,
	})
	if err != nil {
		s.fail(w, sv, err)
		return
	}
	writeJSON(w, http.StatusOK, keysResponse{
		SessionID: res.SessionID,
		Text:      res.Text,
		Keys:      res.Keys,
		Screen: screenResponse{
			Text:     res.Screen.Text,
			Lines:    res.Screen.Lines,
			How:      res.Screen.How,
			Complete: res.Screen.Complete,
			Why:      res.Screen.Why,
		},
	})
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request, sv *surface, id string) {
	// A read-only adapter (M94-S11): the answer is the same whatever the body
	// says, and it must not read as a gateway failure — the adapter is fine, it
	// just has no turn to run. The CLI's own `send` refuses on the same
	// capability bit, so both the terminal and the wire say one thing.
	if sv.backend.Sender == nil {
		writeError(w, http.StatusNotImplemented, CodeUnsupported, "this adapter cannot send a turn")
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "text is required")
		return
	}
	timeoutMS, err := queryInt(r.URL.Query(), "timeout_ms", int(s.sendTimeout/time.Millisecond), 1)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	timeout := time.Duration(timeoutMS) * time.Millisecond
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	res, err := sv.backend.Sender.Send(ctx, agent.SendRequest{
		SessionID: id,
		Text:      body.Text,
		Timeout:   timeout,
	})
	if err != nil {
		s.fail(w, sv, err)
		return
	}
	s.writeSendResult(w, http.StatusOK, res)
}

// newable is the `new` bit. A backend that wired Newer is asked; one that did
// not (a hub built by hand in a test, from before this bit existed) keeps the
// older answer — Sender alone decided whether a session could be started. The
// real hub always wires it (internal/cli servedBackend), so no served channel
// falls into that fallback.
func newable(b Backend) bool {
	if n, ok := b.Newer.(Newer); ok {
		return n.StartsSessions()
	}
	return b.Sender != nil
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request, sv *surface) {
	if sv.backend.Sender == nil {
		writeError(w, http.StatusNotImplemented, CodeUnsupported, "this adapter cannot start a turn")
		return
	}
	// A channel that can send but not start says 501, not the adapter's own
	// refusal as a 502: "herdr: --new is not supported" is a permanent fact
	// about the channel, and a gateway error reads like a retry might work.
	if !newable(sv.backend) {
		writeError(w, http.StatusNotImplemented, CodeUnsupported,
			"this adapter cannot start a new session; open one in its own runtime and reply there")
		return
	}
	var body struct {
		Cwd  string `json:"cwd"`
		Text string `json:"text"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "text is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.sendTimeout)
	defer cancel()

	res, err := sv.backend.Sender.Send(ctx, agent.SendRequest{
		New:     true,
		Cwd:     body.Cwd,
		Text:    body.Text,
		Timeout: s.sendTimeout,
	})
	if err != nil {
		s.fail(w, sv, err)
		return
	}
	s.writeSendResult(w, http.StatusCreated, res)
}

// defaultSearchLimit is what GET /api/v1/search asks for when the client names
// no limit: the same 20 roostd search uses (hermes.DefaultSearchLimit), spelled
// here so the hub package does not import an adapter for a number. limit=0 is
// passed through as "adapter default": the hub does not invent a ceiling the
// adapter does not have, and it never widens one either.
const defaultSearchLimit = 20

// searchResponse is the body of GET /api/v1/search. Like approvalsResponse,
// `hits` is always a list: a hitless search is a real answer, not a null.
type searchResponse struct {
	Hits  []proto.SearchHit `json:"hits"`
	Count int               `json:"count"`
}

// handleSearch runs the agent's own full-text search (M22-S1: the Web and
// mobile builds reach the agent only through a hub, so until this endpoint
// existed search was the one read surface a browser could not have).
//
// The query is required and is not trimmed to nothing: "" would be either an
// error from the service or a match on everything, and both are worse than a
// 400 that says which parameter is missing. Everything else is the adapter's
// business — including Source, which is filtered inside the adapter because the
// service has no parameter for it (see agent.SearchOptions.Source).
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request, sv *surface) {
	if s.deadAgent(w, sv) {
		return
	}
	if sv.backend.Searcher == nil {
		writeError(w, http.StatusNotImplemented, CodeUnsupported, "this adapter does not support search")
		return
	}
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	if query == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "q is required")
		return
	}
	limit, err := queryInt(q, "limit", defaultSearchLimit, 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	hits, err := sv.backend.Searcher.Search(r.Context(), query, agent.SearchOptions{
		Limit:  limit,
		Source: strings.TrimSpace(q.Get("source")),
	})
	if err != nil {
		s.fail(w, sv, err)
		return
	}
	if hits == nil {
		hits = []proto.SearchHit{}
	}
	writeJSON(w, http.StatusOK, searchResponse{Hits: hits, Count: len(hits)})
}

// approvalsResponse is the body of GET /api/v1/approvals. Count is redundant but
// saves a client a length call, and `approvals` is always a list (never null),
// because a Web client that has to special-case null is a client that draws
// "undefined".
type approvalsResponse struct {
	Approvals []proto.Approval `json:"approvals"`
	Count     int              `json:"count"`
}

// handleApprovals lists what the agent is blocked on. It reads the adapter's
// local map: no request goes to the service, so an empty answer does not mean
// "the service is down".
func (s *Server) handleApprovals(w http.ResponseWriter, r *http.Request, sv *surface) {
	if s.deadAgent(w, sv) {
		return
	}
	if sv.backend.Approvals == nil {
		writeError(w, http.StatusNotImplemented, CodeUnsupported, "this adapter does not surface pending approvals")
		return
	}
	list := sv.backend.Approvals.Pending()
	if list == nil {
		list = []proto.Approval{}
	}
	writeJSON(w, http.StatusOK, approvalsResponse{Approvals: list, Count: len(list)})
}

// handleApprovalAnswer answers one pending request. The body is exactly one of
// {"choice":"once"} (approval), {"answers":{"q1":"…"}} (clarify) or
// {"value":"…"} (a sudo/secret prompt); sending more than one is refused rather
// than guessed at, because answering an approval with a clarify payload
// silently denies the command.
func (s *Server) handleApprovalAnswer(w http.ResponseWriter, r *http.Request, sv *surface, id string) {
	if s.deadAgent(w, sv) {
		return
	}
	if sv.backend.Approvals == nil {
		writeError(w, http.StatusNotImplemented, CodeUnsupported, "this adapter cannot answer approvals")
		return
	}
	var body struct {
		Choice  string            `json:"choice"`
		Answers map[string]string `json:"answers"`
		Value   *string           `json:"value"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	set := 0
	if body.Choice != "" {
		set++
	}
	if len(body.Answers) > 0 {
		set++
	}
	if body.Value != nil {
		set++
	}
	switch {
	case set == 0:
		writeError(w, http.StatusBadRequest, CodeBadRequest,
			"one of choice (approval), answers (clarify) or value (sudo/secret) is required")
		return
	case set > 1:
		writeError(w, http.StatusBadRequest, CodeBadRequest, "choice, answers and value are mutually exclusive")
		return
	}
	var err error
	switch {
	case body.Choice != "":
		err = sv.backend.Approvals.Approve(id, body.Choice)
	case body.Value != nil:
		if sv.backend.Replier == nil {
			writeError(w, http.StatusNotImplemented, CodeUnsupported, "this adapter cannot answer a value request")
			return
		}
		// An empty value already means "skip" on the wire; a client that sends it
		// is answering nothing, so it is a bad request rather than a silent skip.
		if *body.Value == "" {
			writeError(w, http.StatusBadRequest, CodeBadRequest, "value is empty")
			return
		}
		err = sv.backend.Replier.Reply(id, *body.Value)
	default:
		err = sv.backend.Approvals.Answer(id, body.Answers)
	}
	if err != nil {
		s.fail(w, sv, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "request_id": id})
}

// handleInterrupt stops the running turn. It is the one write that does not
// carry text: the point is to make the agent stop, not to say something.
func (s *Server) handleInterrupt(w http.ResponseWriter, r *http.Request, sv *surface, id string) {
	if s.deadAgent(w, sv) {
		return
	}
	if sv.backend.Interrupter == nil {
		writeError(w, http.StatusNotImplemented, CodeUnsupported, "this adapter cannot interrupt a turn")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := sv.backend.Interrupter.Interrupt(ctx, id); err != nil {
		s.fail(w, sv, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session_id": id})
}

func (s *Server) writeSendResult(w http.ResponseWriter, status int, res *agent.SendResult) {
	if res == nil || res.SessionID == "" {
		// A turn that produced no session id cannot be continued, so it is an
		// upstream failure rather than a success with a missing field.
		writeError(w, http.StatusBadGateway, CodeUpstream, "upstream returned no session id")
		return
	}
	events := res.Events
	if events == nil {
		events = []proto.SendEvent{}
	}
	writeJSON(w, status, sendResponse{SessionID: res.SessionID, Events: events})
}

// handleEvents is the SSE endpoint: the push feed when the adapter has one
// (M6-H3), a heartbeat-only stream when it does not. Since M17-H8 it is
// resumable: every frame carries an id, and a client that reconnects with that
// id (Last-Event-ID, or ?last_id=) is sent the frames it missed instead of
// having to re-read the session list.
//
// Wire format (the comment lines and the `: ping` heartbeat are unchanged since
// M4-H1, so a client written then still works; `id:` and `retry:` are new lines
// that an old client ignores):
//
//	: roost hub events
//	retry: 3000
//	: ping
//	id: 7
//	event: status
//	data: {"type":"status","session_id":"w3B:p1","text":"idle→working", …}
//
// The comment line is a heartbeat: `: ping` every Heartbeat (15 s by default)
// and one immediately, so a client knows the stream is alive without waiting
// for the first event. Comments are ignored by EventSource and by curl -N shows
// them, which is exactly what an operator wants while debugging.
//
// The client is bound to r.Context(), so one that disconnects is unsubscribed
// and, when it was the last one, the upstream subscription is cancelled with
// it: nothing is left running (docs/PRINCIPLES.md rule 8).
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, sv *surface) {
	// Before any header is written: a dead agent's stream must not open as a
	// healthy heartbeat. A client reads 200 + ": ping" as "the feed is up" and
	// would wait forever for events that can never come.
	if s.deadAgent(w, sv) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, CodeUpstream, "streaming unsupported by this server")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
	w.WriteHeader(http.StatusOK)

	// Subscribe before the preamble is written, so the first real event cannot
	// slip between "headers sent" and "watch started", and so the replay is
	// computed against the same point in the stream the client will see.
	lastID := resumeID(r.Header.Get("Last-Event-ID"), r.URL.Query().Get("last_id"))
	header := ": roost hub events\n\n"
	sub, err := sv.feed.subscribe(lastID)
	if err != nil {
		// A feed that cannot start is not a broken hub: the stream stays
		// useful as a heartbeat and the reason is visible in the stream.
		header = ": watch unavailable: " + oneLine(err.Error()) + "\n\n"
	} else {
		defer sub.exit()
	}

	if _, err := io.WriteString(w, header); err != nil {
		return
	}
	// The reconnect hint applies to this connection: a browser's EventSource
	// honours it on the next drop.
	if _, err := io.WriteString(w, "retry: "+strconv.FormatInt(int64(s.retry/time.Millisecond), 10)+"\n\n"); err != nil {
		return
	}
	// The ping goes before the replay, so the preamble is a fixed shape:
	// comment, retry hint, heartbeat, then frames (replayed ones first).
	if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
		return
	}
	if sub != nil {
		for _, fr := range sub.replay {
			if err := writeFrame(w, fr); err != nil {
				return
			}
		}
	}
	flusher.Flush()
	if sub == nil {
		// No producer: keep the connection alive with heartbeats only.
		s.heartbeatOnly(w, r, flusher)
		return
	}

	ticker := time.NewTicker(s.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case fr, ok := <-sub.ch:
			if !ok {
				// The producer ended (adapter closed, or this client fell
				// behind and was dropped). Say so and stop rather than
				// holding the connection open with no feed behind it.
				_, _ = io.WriteString(w, ": watch closed\n\n")
				flusher.Flush()
				return
			}
			if err := writeFrame(w, fr); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// heartbeatOnly keeps a stream alive when there is no push feed behind it.
func (s *Server) heartbeatOnly(w io.Writer, r *http.Request, flusher http.Flusher) {
	ticker := time.NewTicker(s.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// writeFrame writes one SSE frame with its id, so a client can resume from it.
func writeFrame(w io.Writer, fr frame) error {
	var b strings.Builder
	if fr.id != 0 {
		b.WriteString("id: ")
		b.WriteString(strconv.FormatUint(fr.id, 10))
		b.WriteByte('\n')
	}
	b.WriteString("event: ")
	b.WriteString(fr.typ)
	b.WriteString("\ndata: ")
	b.Write(fr.data)
	b.WriteString("\n\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// oneLine makes a value safe for one SSE field: a newline inside `event:` or
// `data:` would split the frame.
func oneLine(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

// --- error + body helpers -------------------------------------------------

// fail maps an adapter error to the spec's status codes: 404 not_found (unknown
// session, or a listed session with no body), 400 bad_request, 503
// service_unavailable (with a hint), 504 on timeout, 502 for everything else.
//
// sv is the surface whose backend produced the error: only it can explain a
// refused credential, and only the primary agent's own words are true when two
// agents are mounted (M19-H10).
// deadAgent answers with the reason a named agent never opened, and reports
// whether it did. It belongs at the top of every handler that keys off an
// optional interface (search, approvals, interrupt, events): those otherwise
// answer 501 "this adapter cannot do that", which claims something about an
// adapter nobody has, or (for events) a 200 heartbeat that looks healthy.
// The 503 is the same shape deadBackend gives the required three, so a client
// sees one answer for one cause no matter which endpoint it asked.
func (s *Server) deadAgent(w http.ResponseWriter, sv *surface) bool {
	if sv == nil || sv.backend.Err == nil {
		return false
	}
	s.fail(w, sv, &UnavailableError{Err: sv.backend.Err})
	return true
}

func (s *Server) fail(w http.ResponseWriter, sv *surface, err error) {
	var unavailable *UnavailableError
	if errors.As(err, &unavailable) {
		writeErrorCommand(w, http.StatusServiceUnavailable, CodeUnavailable,
			err.Error(), unavailable.Hint, unavailable.Command)
		return
	}
	// A listed session with no readable body (Claude Code writes history.jsonl
	// before — and sometimes without — a transcript) is 404, not 502 (M92-S9).
	// The adapter's sentence is forwarded byte for byte: it names the files it
	// checked, and prefixing it with "not found:" would push that off the line a
	// person reads first.
	var noBody *agent.NoBody
	if errors.As(err, &noBody) {
		writeError(w, http.StatusNotFound, CodeNotFound, err.Error())
		return
	}
	// A session that is not there is 404 too, and it is a type rather than a
	// phrase for the same reason (M93-S10): each adapter searched something
	// different (a pane list, a rollout glob, a terminal table) and the sentence
	// names it. `roostd serve` already turns this type into ErrNotFound on its
	// way in (classifyUpstream), so the case below was unreachable *through the
	// CLI* — but a hub used as a library gets the adapter's error verbatim, and
	// a missing pane then read as "the agent is broken" (502). The mapping
	// belongs here, next to NoBody's, where every endpoint shares it.
	var noSession *agent.NoSession
	if errors.As(err, &noSession) {
		writeError(w, http.StatusNotFound, CodeNotFound, err.Error())
		return
	}
	switch {
	case errors.Is(err, agent.ErrNoRequest):
		writeError(w, http.StatusNotFound, CodeNotFound, err.Error())
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, err.Error())
	case errors.Is(err, ErrBadRequest):
		writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error())
	case errors.Is(err, ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, CodeUpstream, err.Error())
	case errors.Is(err, context.Canceled):
		// The client hung up; nothing useful to send.
		writeError(w, http.StatusGatewayTimeout, CodeUpstream, "client canceled the request")
	default:
		// An upstream 401 stays a 502 on purpose. 401 from *this* server means
		// "your hub token was refused", and clients act on that (M18-H9 offers
		// "Use the hub's token"): turning a refused agent credential into a hub
		// 401 would make the window offer a fix that cannot work. What travels
		// instead is the backend's own explanation, as the envelope's hint.
		writeErrorHint(w, http.StatusBadGateway, CodeUpstream, err.Error(), authHint(sv, err))
	}
}

// authHint asks the backend to explain a refused credential. A backend without
// anything to say returns "" and the hint field is omitted, so the envelope
// looks exactly as it did before this existed (M30-H13).
func authHint(sv *surface, err error) string {
	if sv == nil || sv.backend.AuthHinter == nil {
		return ""
	}
	return strings.TrimSpace(sv.backend.AuthHinter.AuthHint(err))
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Hint is the one thing the user can do about it (M7-H1: "start it with:
	// HERMES_DASHBOARD_SESSION_TOKEN=… hermes serve --skip-build"). Omitted when
	// there is nothing actionable to say.
	Hint string `json:"hint,omitempty"`
	// Command is that same fix as a bare command line (M148-F6), so a client can
	// put it in a block with a Copy button instead of only quoting prose. Omitted
	// when the adapter has no single command to offer.
	Command string `json:"command,omitempty"`
}

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{Code: code, Message: message}})
}

// writeErrorHint is writeError with the actionable hint attached.
func writeErrorHint(w http.ResponseWriter, status int, code, message, hint string) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{Code: code, Message: message, Hint: hint}})
}

// writeErrorCommand is writeErrorHint with the copyable command beside the prose
// (M148-F6). An empty command is omitted, so an envelope that has no command
// looks exactly as it did before this existed.
func writeErrorCommand(w http.ResponseWriter, status int, code, message, hint, command string) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{
		Code: code, Message: message, Hint: hint, Command: command,
	}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeError(w, http.StatusMethodNotAllowed, CodeBadRequest, "method not allowed")
}

func decodeBody(r *http.Request, v any) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid JSON body: %v", err)
	}
	return nil
}

func queryInt(q url.Values, key string, def, min int) (int, error) {
	raw := q.Get(key)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min {
		return 0, fmt.Errorf("%s must be an integer >= %d", key, min)
	}
	return n, nil
}

func queryInt64(q url.Values, key string, def int64, min int64) (int64, error) {
	raw := q.Get(key)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < min {
		return 0, fmt.Errorf("%s must be an integer >= %d", key, min)
	}
	return n, nil
}

func queryBool(q url.Values, key string, def bool) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(q.Get(key))) {
	case "":
		return def, nil
	case "1", "true":
		return true, nil
	case "0", "false":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be 0 or 1", key)
	}
}
