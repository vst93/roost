// Package hermes is the Hermes adapter, v2 (M7-H1). It drives Hermes through
// the *official service interface only*: `hermes serve`'s REST surface for
// reads and its JSON-RPC 2.0 WebSocket for turns, events, interrupts and
// approvals.
//
// What changed in M7-H1, and why:
//   - the read side used to open the agent's private SQLite session store with
//     mode=ro. That file is an implementation detail (schema, `active/compacted`,
//     FTS5 index): Hermes is free to change it, and an upgrade would break roost
//     silently. Rule 9 in docs/PRINCIPLES.md forbids it outright — no read-only
//     fallback, no exception — so the whole path is deleted, not disabled: db.go
//     is gone and the SQLite driver is out of go.mod (docs/M7-H1.md §5);
//   - the write side used to spawn `hermes chat -q … --format stream-json` per
//     turn. A child process cannot see the user's live session, cannot be
//     interrupted, and cannot carry an approval request. `prompt.submit` on the
//     user's own gateway can;
//   - approvals, clarify, interrupts and streaming deltas only exist at runtime.
//     They are not in the database at all, which is the strongest argument for
//     this transport.
//
// When the service is not running, every method returns an error that says so
// and carries one copyable start command (docs/PRINCIPLES.md rule 9). Nothing
// degrades silently.
package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/proto"
)

// AgentName is the adapter id used with --agent.
const AgentName = "hermes"

const (
	// DefaultTimeout bounds one turn when the caller gives none. A turn with
	// tool calls is slow; 5 minutes is the same order as a human waiting.
	DefaultTimeout = 5 * time.Minute

	// DefaultSource is the creation label roost asks for. Hermes' create
	// contract lists cli/tui/gui/acp/tool/oneshot; "roost" is accepted by the
	// 0.23.1 gateway (verified) but is not in that closed set, so a refusal is
	// retried with SourceFallback rather than treated as a failure.
	DefaultSource = "roost"

	// SourceFallback is the gateway's own label for third-party integrations.
	SourceFallback = "tool"

	// DefaultApprovalWait is how long a server request (approval/clarify) waits
	// for a roost caller to answer it before it is declined. Declining is the
	// only safe default: roost must never approve a dangerous command on the
	// user's behalf (docs/PRINCIPLES.md rule 4).
	DefaultApprovalWait = 2 * time.Minute

	// eventBuffer is how many events one session may buffer for a Send reader
	// that has not drained yet.
	eventBuffer = 256
	// listenerBuffer is how many events a Watch subscriber may fall behind.
	listenerBuffer = 128
)

// Adapter is the Hermes adapter: a REST reader plus one supervised WebSocket.
type Adapter struct {
	cfg  hermes.Config
	rest *hermes.REST

	// client is the supervised connection. It is created lazily: constructing
	// an adapter must not require the service to be up (a hub starts even when
	// `hermes serve` is down, and says 503 until it is).
	once     sync.Once
	runCtx   context.Context
	runStop  context.CancelFunc
	client   *hermes.Client
	startErr error

	mu        sync.Mutex
	sessions  map[string]*sessionState // runtime id → state
	byStored  map[string]*sessionState // stored id → state
	listeners map[int]chan proto.Event
	nextSub   int
	pending   map[string]*pendingRequest

	// approvalWait bounds a pending server request (tests shorten it).
	approvalWait time.Duration
	// onConnect is a test hook: called after every successful handshake with
	// (reconnected, epochChanged).
	onConnect func(reconnected, epochChanged bool)
}

// sessionState is what roost knows about one session on this connection.
type sessionState struct {
	runtimeID string
	storedID  string
	lastSeq   int64
	epoch     string
	// A start/terminal event is stronger evidence than REST's recent-activity
	// flag. Unknown until this connection observes an actual turn boundary.
	turnStatus proto.Status
	// sink receives the mapped events of the turn a Send is currently reading.
	sink chan proto.SendEvent
}

// pendingRequest is one unanswered server request (approval, clarify, …).
// digest is the proto view Pending() hands out; it is built once, on arrival,
// so a caller never re-decodes params and cannot see a half-updated request.
type pendingRequest struct {
	request hermes.Request
	answer  chan any
	digest  proto.Approval
}

// Open validates the endpoint and builds the adapter. It does not connect: a
// hub must start (and answer /healthz) even while `hermes serve` is down, and
// the first call reports the outage with its hint.
//
// A remote endpoint is not refused here (M50-H22): a dashboard reachable over
// https accepts the same session token over `Authorization: Bearer`, and the
// WebSocket gets a one-shot ticket from /api/auth/ws-ticket (docs/HERMES-API.md
// §3). Since M51-H23 the account + password login works too: `AuthMode=password`
// builds one Session and both halves of the transport draw their Bearer from it.
func Open(cfg hermes.Config) (*Adapter, error) {
	if cfg.URL == "" {
		return nil, errors.New("hermes: no service URL configured")
	}
	mode := cfg.AuthMode
	if mode == "" {
		mode = hermes.AuthAuto
	}
	if mode == hermes.AuthPassword {
		if !cfg.HasPasswordCreds() && cfg.RefreshToken == "" {
			// Refused in one sentence rather than a 401 nobody can read: the
			// mode was chosen, the credential was not typed.
			return nil, errors.New("hermes: auth mode \"password\" needs a username and a password " +
				"(settings → Hermes → Account, or $ROOST_HERMES_USERNAME / $ROOST_HERMES_PASSWORD)")
		}
	}
	// Prepare builds the one Session both halves share, and clears the token
	// when the effective mode is the account + password one (M51-H23).
	cfg = cfg.Prepare()
	if cfg.AuthMode == hermes.AuthPassword && cfg.Session == nil {
		return nil, errors.New("hermes: auth mode \"password\" needs a username and a password " +
			"(settings → Hermes → Account, or $ROOST_HERMES_USERNAME / $ROOST_HERMES_PASSWORD)")
	}
	a := &Adapter{
		cfg:          cfg,
		rest:         hermes.NewREST(cfg),
		sessions:     make(map[string]*sessionState),
		byStored:     make(map[string]*sessionState),
		listeners:    make(map[int]chan proto.Event),
		pending:      make(map[string]*pendingRequest),
		approvalWait: DefaultApprovalWait,
	}
	a.runCtx, a.runStop = context.WithCancel(context.Background())
	return a, nil
}

// Name implements agent.Adapter.
func (a *Adapter) Name() string { return AgentName }

// Capabilities implements agent.Adapter. Everything here is honored by the
// service API, which is the point of M7-H1: Watch and Interrupt were impossible
// over a one-shot child process and impossible over SQLite.
func (a *Adapter) Capabilities() agent.Cap {
	return agent.CapList | agent.CapRead | agent.CapSearch | agent.CapUsage |
		agent.CapWatch | agent.CapSend | agent.CapResume | agent.CapNew |
		agent.CapInterrupt
}

// Close ends the connection and releases the REST pool.
func (a *Adapter) Close() error {
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	if a.runStop != nil {
		a.runStop()
	}
	if client != nil {
		client.Close()
	}
	a.rest.Close()
	return nil
}

// Config is the resolved endpoint (for banners and diagnostics).
func (a *Adapter) Config() hermes.Config { return a.cfg }

// Endpoint is the service URL roost talks to, printed by `roostd serve`.
func (a *Adapter) Endpoint() string { return a.cfg.URL }

// Health is GET /api/health, for `roostd connect`.
func (a *Adapter) Health(ctx context.Context) (hermes.Health, error) {
	return a.rest.Health(ctx)
}

// Hint is the guidance printed with an unreachable service.
func (a *Adapter) Hint() string { return hermes.Hint(a.cfg) }

// StartCommand is the bare copyable line that brings this service up, with no
// sentence around it (M148-F6). Hint wraps the same command in "start it with: …
// (then check: …)", which is right for a terminal and unreadable as a block the
// window draws with a Copy button: the reader would copy the wrapper too.
func (a *Adapter) StartCommand() string { return hermes.StartCommand(a.cfg) }

// AuthHint is the guidance printed with a *refused* credential (401/403). It is
// not Hint: the service is up and answering, and the two possible causes — an
// interactive-login instance with no token to send, or a wrong token — have
// different fixes. The facts come from the service's public /api/status, so the
// call is bounded and cannot block a shutdown.
func (a *Adapter) AuthHint(err error) string {
	if err == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), authHintTimeout)
	defer cancel()
	hint, ok := a.rest.UnauthorizedHint(ctx, a.cfg, err)
	if !ok {
		return ""
	}
	return hint
}

// authHintTimeout bounds the one public read behind AuthHint. It is short
// because it runs while reporting an error the user is already waiting for.
const authHintTimeout = 3 * time.Second

// --- connection -----------------------------------------------------------

// connect starts the supervisor on first use and returns it. Every method that
// needs the socket goes through here, so there is exactly one place where "not
// connected yet" is handled.
func (a *Adapter) connect() *hermes.Client {
	a.once.Do(func() {
		a.client = hermes.NewClient(a.cfg, hermes.Handlers{
			OnEvent:   a.onEvent,
			OnRequest: a.onRequest,
			OnConnect: a.onConnectHandshake,
		})
		go func() { _ = a.client.Run(a.runCtx) }()
	})
	return a.client
}

// waitConnected blocks until the socket is up, mapping a dead service onto the
// hint the user needs.
func (a *Adapter) waitConnected(ctx context.Context) (*hermes.Client, error) {
	c := a.connect()
	if err := c.WaitConnected(ctx); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("hermes: %s: %w", a.cfg.URL, ctx.Err())
		}
		return nil, &hermes.UnreachableError{URL: a.cfg.URL, Err: errors.New("websocket did not come up")}
	}
	return c, nil
}

// onConnectHandshake re-establishes every session roost knows about after a
// reconnect, and replays the events it missed:
//
//   - same replay_epoch → `session.events.since {session_id, last_seen}` gives
//     back the frames that were pushed while the socket was down, and the
//     service re-delivers any server request still waiting for an answer;
//   - different replay_epoch → the service restarted and its journal is gone, so
//     the events cannot be replayed: the session is rebuilt with
//     `session.resume` and roost starts its sequence numbers over.
func (a *Adapter) onConnectHandshake(ctx context.Context, conn *hermes.Conn, reconnected bool) error {
	epochChanged := false
	a.mu.Lock()
	sessions := make([]*sessionState, 0, len(a.sessions))
	for _, s := range a.sessions {
		sessions = append(sessions, s)
	}
	a.mu.Unlock()

	for _, s := range sessions {
		if !reconnected {
			continue // a fresh connection has no sessions yet
		}
		// A disconnected interval can hide a start or completion. Replay may
		// restore the boundary; an unavailable/truncated replay must not retain
		// stale idle/working evidence from the previous connection.
		a.mu.Lock()
		s.turnStatus = ""
		a.mu.Unlock()
		if s.epoch != "" && s.epoch != conn.Epoch() {
			epochChanged = true
			// The journal is gone: resume again so the runtime id is valid, and
			// accept that the gap cannot be filled from replay.
			var snap snapshot
			err := conn.CallInto(ctx, "session.resume", map[string]any{"session_id": s.storedID}, &snap)
			if err != nil {
				continue // a session that cannot be resumed is reported on use
			}
			a.mu.Lock()
			s.runtimeID = snap.RuntimeID()
			s.epoch = conn.Epoch()
			s.lastSeq = 0
			a.mu.Unlock()
			continue
		}
		rep, err := conn.Replay(ctx, s.runtimeID, s.lastSeq, s.epoch)
		if err != nil {
			if hermes.IsUnknownSession(err) {
				continue
			}
			continue
		}
		if rep.SnapshotRequired || rep.Truncated {
			// Too much was missed to replay: a client that renders a delta
			// stream cannot invent the gap, so it is dropped rather than
			// faked. The next resume carries the full transcript anyway.
			continue
		}
		for _, ev := range rep.Events {
			a.onEvent(ev)
		}
		for _, open := range rep.OpenRequests {
			a.onRequest(ctx, hermes.Request{
				ID: open.ID, Method: open.Method, SessionID: s.runtimeID, Params: open.Params,
			})
		}
	}
	if a.onConnect != nil {
		a.onConnect(reconnected, epochChanged)
	}
	return nil
}

// onEvent is the read loop's callback: map the event once, remember its
// sequence number, hand it to the turn that is reading the session, and fan it
// out to watchers.
func (a *Adapter) onEvent(ev hermes.Event) error {
	a.mu.Lock()
	sess := a.sessions[ev.SessionID]
	storedID := ""
	if sess != nil {
		if ev.Seq > sess.lastSeq {
			sess.lastSeq = ev.Seq
		}
		storedID = sess.storedID
	}
	a.mu.Unlock()

	out, ok := mapEvent(ev, storedID)
	if !ok {
		return nil // a type roost does not model: ignored on purpose
	}
	pe := proto.Event{
		ID:        ev.Seq,
		Role:      roleFor(out.Type),
		Type:      out.Type,
		Text:      out.Text,
		ToolName:  out.ToolName,
		Timestamp: out.Timestamp,
		SessionID: storedID,
		RequestID: out.RequestID,
	}

	// The fan-out happens under the lock: a listener's channel is closed (and
	// removed) under the same lock, so a send can never race a close. Every send
	// is non-blocking, so holding it costs nothing.
	a.mu.Lock()
	defer a.mu.Unlock()
	if sess != nil {
		switch ev.Type {
		case "message.start":
			sess.turnStatus = proto.StatusWorking
		case "message.complete":
			sess.turnStatus = proto.StatusIdle
		}
	}
	if sess != nil && sess.sink != nil {
		select {
		case sess.sink <- out:
		default:
			// The reader is not draining; dropping is better than blocking the
			// whole connection. The terminal message.complete still arrives, so
			// a turn never hangs on a lost delta.
		}
	}
	for _, ch := range a.listeners {
		select {
		case ch <- pe:
		default:
		}
	}
	return nil
}

// onRequest answers a server→client request. Approval and clarify are the two
// that matter here:
//
//   - the request is surfaced as a `status` event carrying its request_id, so a
//     UI can render it later (M7-H1 ships the event, not the button);
//   - it then waits for Approve/Answer from a roost caller, and *declines* when
//     nobody answers in time. Declining is the safe direction: the agent refuses
//     the command and says so, instead of roost approving something on the
//     user's behalf (docs/PRINCIPLES.md rule 4).
func (a *Adapter) onRequest(ctx context.Context, req hermes.Request) (any, error) {
	p := &pendingRequest{request: req, answer: make(chan any, 1)}
	a.mu.Lock()
	sess := a.sessions[req.SessionID]
	storedID := ""
	if sess != nil {
		storedID = sess.storedID
	}
	p.digest = digestRequest(req, storedID)
	// Two ids, on purpose: the JSON-RPC frame id (srq-…) is what the answer must
	// echo, and `params.request_id` is what the service and its UI call the same
	// request. A caller may use either (the status event carries the latter).
	a.pending[req.ID] = p
	if svcID := requestIDOf(req.Params); svcID != "" {
		a.pending[svcID] = p
	}
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		delete(a.pending, req.ID)
		if svcID := requestIDOf(req.Params); svcID != "" {
			delete(a.pending, svcID)
		}
		a.mu.Unlock()
	}()

	if ev, ok := approvalEvent(req, storedID); ok {
		pe := proto.Event{
			ID:        int64(ev.Seq),
			Role:      "assistant",
			Type:      ev.Type,
			Text:      ev.Text,
			Timestamp: ev.Timestamp,
			SessionID: storedID,
			RequestID: ev.RequestID,
		}
		// Same rule as onEvent: the fan-out is under the lock so a closing
		// subscriber cannot race a send.
		a.mu.Lock()
		if sess != nil && sess.sink != nil {
			select {
			case sess.sink <- ev:
			default:
			}
		}
		for _, ch := range a.listeners {
			select {
			case ch <- pe:
			default:
			}
		}
		a.mu.Unlock()
	}

	wait := a.approvalWait
	if wait <= 0 {
		wait = DefaultApprovalWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case v := <-p.answer:
		return v, nil
	case <-timer.C:
		return nil, fmt.Errorf("no roost client answered %s %s within %s", req.Method, req.ID, wait)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Approve answers a pending approval request with one of the service's choices
// (once / session / always / deny). It is the hook a later approval UI calls;
// M7-H1 only guarantees the request is surfaced, never silently accepted.
func (a *Adapter) Approve(requestID, choice string) error {
	return a.answer(requestID, map[string]any{"choice": choice})
}

// Answer answers a pending clarify request with {qid: answer}.
func (a *Adapter) Answer(requestID string, answers map[string]string) error {
	return a.answer(requestID, map[string]any{"answers": answers})
}

// Reply answers a pending request whose answer is one string — a sudo password
// or a secret value (M58-H30). Hermes' `_ask` bridge reads {"value": …}; the
// probe that roost surfaced but could not answer before was exactly this one.
func (a *Adapter) Reply(requestID, value string) error {
	return a.answer(requestID, map[string]any{"value": value})
}

// clarifyQuestion is one entry of a clarify request's `questions` array, with
// the wire's own field name for its id.
//
// Why this exists as a named type with two tags: Hermes' clarify tool mints
// `qid` (`tools/clarify_tool.py` → `f"q{index}"`, and `tui_gateway/server.py`
// copies it verbatim into the frame). roost read `id` and so decoded every
// question as `{ID:"", Question:"…"}` — the words showed up on the card and
// the id was dropped, which is exactly the state in which a client can see the
// question but cannot answer it (found by M49-H21 against a real instance: the
// card carried `"prompt":"2 questions: …"` and no `questions` at all). `id` is
// still accepted because it is the field name proto.Question uses and a future
// Hermes may settle on it; `qid` wins when both are present.
//
// `choices` and `multi_select` are the same batch wire's fields
// (`gateway/session_clarify_batch.py`): a clarify question may offer 1–4
// options instead of an open answer. They were dropped before, so a person saw
// a free-text box for a question the service had already narrowed to buttons.
type clarifyQuestion struct {
	QID         string   `json:"qid"`
	ID          string   `json:"id"`
	Question    string   `json:"question"`
	Choices     []string `json:"choices"`
	MultiSelect bool     `json:"multi_select"`
}

// key is the id an answer must carry, under the name the service gave it.
func (q clarifyQuestion) key() string {
	if q.QID != "" {
		return q.QID
	}
	return q.ID
}

// clarifyQuestions decodes a clarify request's params. It never fails: a request
// whose shape we do not recognise still gets its prompt line, and an empty
// result is honest (no ids → no answer button).
func clarifyQuestions(params json.RawMessage) []clarifyQuestion {
	var p struct {
		Questions []clarifyQuestion `json:"questions"`
	}
	if len(params) == 0 {
		return nil
	}
	_ = json.Unmarshal(params, &p)
	return p.Questions
}

// requestIDOf reads the service-side id an approval/clarify request carries in
// its params ("" when the request has none, e.g. sudo).
func requestIDOf(params json.RawMessage) string {
	var p struct {
		RequestID string `json:"request_id"`
	}
	if len(params) == 0 {
		return ""
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return ""
	}
	return p.RequestID
}

func (a *Adapter) answer(requestID string, result any) error {
	a.mu.Lock()
	p, ok := a.pending[requestID]
	a.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: hermes has no pending request %q (answered, timed out, or a typo)", agent.ErrNoRequest, requestID)
	}
	select {
	case p.answer <- result:
		return nil
	default:
		return fmt.Errorf("%w: hermes request %q was already answered", agent.ErrNoRequest, requestID)
	}
}

// Pending implements agent.Approver: everything the agent is blocked on right
// now. It is a read of the adapter's own map, so it works with or without a
// live socket — with none, the list is simply empty.
func (a *Adapter) Pending() []proto.Approval {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]proto.Approval, 0, len(a.pending))
	seen := make(map[*pendingRequest]bool, len(a.pending))
	for _, p := range a.pending {
		// Both ids (frame id and service request id) key the same request.
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p.digest)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}

// digestRequest turns a server request into the one line a human needs. A
// request whose answer is one string (sudo, secret) is marked WantsValue so a
// client offers a masked field instead of "open the agent's window"; anything
// else roost cannot answer keeps empty Choices so callers say so honestly.
func digestRequest(req hermes.Request, storedID string) proto.Approval {
	out := proto.Approval{
		RequestID: req.ID,
		SessionID: storedID,
		Kind:      req.Method,
		Since:     time.Now().UTC(),
	}
	if svcID := requestIDOf(req.Params); svcID != "" {
		out.RequestID = svcID
	}
	switch req.Method {
	case "approval":
		var p struct {
			Command     string   `json:"command"`
			Description string   `json:"description"`
			Choices     []string `json:"choices"`
		}
		_ = json.Unmarshal(req.Params, &p)
		out.Prompt = p.Command
		if out.Prompt == "" {
			out.Prompt = p.Description
		}
		out.Choices = p.Choices
	case "clarify":
		qs := clarifyQuestions(req.Params)
		out.Prompt = plural(len(qs), "question")
		if len(qs) > 0 && qs[0].Question != "" {
			out.Prompt += ": " + qs[0].Question
		}
		// The ids travel with the question: an answer is {qid: text}, and a
		// client that only saw the words could not answer at all
		// (proto.Question).
		for _, q := range qs {
			id := q.key()
			if id == "" {
				continue
			}
			out.Questions = append(out.Questions, proto.Question{
				ID: id, Question: q.Question, Choices: q.Choices, MultiSelect: q.MultiSelect,
			})
		}
	case "sudo", "secret":
		// The two `_ask` prompts that want one string (tui_gateway/server.py
		// `_ask` reads {"value": …}). They are not approvals (nothing to choose)
		// and not clarifies (no per-question id), so they get their own shape:
		// a line a person reads and one masked value to type. The adapter's
		// params are the service's own (sudo: command; secret: prompt + env).
		var p struct {
			Command string `json:"command"`
			Prompt  string `json:"prompt"`
			EnvVar  string `json:"env_var"`
		}
		_ = json.Unmarshal(req.Params, &p)
		out.WantsValue = true
		switch req.Method {
		case "sudo":
			out.Prompt = p.Command
		case "secret":
			out.Prompt = p.Prompt
			if p.EnvVar != "" {
				out.Prompt = strings.TrimSpace(out.Prompt + " (" + p.EnvVar + ")")
			}
		}
	}
	return out
}

// --- sessions -------------------------------------------------------------

// snapshot is the answer to session.create / session.resume. Only the fields
// roost uses are decoded; `messages` (the whole transcript, megabytes on a long
// session) is ignored on purpose.
type snapshot struct {
	SessionID       string `json:"session_id"`
	StoredSessionID string `json:"stored_session_id"`
	SessionKey      string `json:"session_key"`
	Resumed         string `json:"resumed"`
	Status          string `json:"status"`
	Running         bool   `json:"running"`
	MessageCount    int    `json:"message_count"`
	Info            struct {
		Model string `json:"model"`
		Cwd   string `json:"cwd"`
	} `json:"info"`
}

// RuntimeID is the 8-hex id the gateway uses for events and prompts.
func (s snapshot) RuntimeID() string { return s.SessionID }

// StoredID is the id the REST surface, the sidebar and the transcript use.
// create answers `stored_session_id`; resume answers `session_key` (and
// `resumed`) instead — both were observed on 0.23.1.
func (s snapshot) StoredID() string {
	switch {
	case s.StoredSessionID != "":
		return s.StoredSessionID
	case s.SessionKey != "":
		return s.SessionKey
	default:
		return s.Resumed
	}
}

// ensureSession makes sure a runtime session exists for req and returns its
// state. An existing stored id is resumed; a new session is created with the
// requested source label (falling back when the gateway refuses it).
func (a *Adapter) ensureSession(ctx context.Context, conn *hermes.Conn, req agent.SendRequest) (*sessionState, error) {
	if !req.New {
		if s := a.lookupStored(req.SessionID); s != nil {
			return s, nil
		}
		var snap snapshot
		err := conn.CallInto(ctx, "session.resume", map[string]any{"session_id": req.SessionID}, &snap)
		if err != nil {
			if hermes.IsUnknownSession(err) {
				return nil, &agent.NoSession{Msg: fmt.Sprintf("hermes: unknown session %q: %v", req.SessionID, err), Err: err}
			}
			return nil, err
		}
		return a.remember(snap, req.SessionID), nil
	}

	var lastErr error
	for _, source := range sourceCandidates(req.Source) {
		params := map[string]any{"source": source}
		if req.Cwd != "" {
			params["cwd"] = req.Cwd
		}
		var snap snapshot
		if err := conn.CallInto(ctx, "session.create", params, &snap); err != nil {
			lastErr = err
			if isUnsupportedSource(err) {
				continue
			}
			return nil, err
		}
		return a.remember(snap, snap.StoredID()), nil
	}
	if lastErr == nil {
		lastErr = errors.New("no source label was accepted")
	}
	return nil, lastErr
}

// remember records a session's ids so events and later calls can find it.
func (a *Adapter) remember(snap snapshot, storedID string) *sessionState {
	if storedID == "" {
		storedID = snap.StoredID()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[snap.RuntimeID()]
	if s == nil {
		s = &sessionState{runtimeID: snap.RuntimeID()}
		a.sessions[snap.RuntimeID()] = s
	}
	if storedID != "" {
		s.storedID = storedID
		a.byStored[storedID] = s
	}
	if a.client != nil {
		if conn, err := a.client.Conn(); err == nil {
			s.epoch = conn.Epoch()
		}
	}
	return s
}

func (a *Adapter) lookupStored(storedID string) *sessionState {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.byStored[storedID]
	if s == nil {
		return nil
	}
	// A runtime id only survives as long as the connection that minted it; after
	// a service restart the old one is meaningless, so a stale state is dropped
	// and the caller resumes again.
	if a.client != nil {
		if conn, err := a.client.Conn(); err == nil && s.epoch != "" && s.epoch != conn.Epoch() {
			delete(a.sessions, s.runtimeID)
			delete(a.byStored, storedID)
			return nil
		}
	}
	return s
}

// sourceCandidates is the label ladder for a new session: the requested one,
// then the gateway's own integration label.
func sourceCandidates(first string) []string {
	if first == "" {
		first = DefaultSource
	}
	if first == SourceFallback {
		return []string{first}
	}
	return []string{first, SourceFallback}
}

func isUnsupportedSource(err error) bool {
	var re *hermes.RPCError
	if errors.As(err, &re) {
		msg := strings.ToLower(re.Message)
		return strings.Contains(msg, "does not support source") ||
			(strings.Contains(msg, "source") && strings.Contains(msg, "invalid"))
	}
	return false
}
