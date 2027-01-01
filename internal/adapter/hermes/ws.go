package hermes

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// The gateway's runtime half. Two shapes matter:
//
//   - an event is `{jsonrpc, method:"event", params:{type, session_id, payload,
//     seq, replay_epoch}}` with no id;
//   - a server request is `{jsonrpc, id, method:"approval" | "clarify" | "sudo"
//     | "secret", params:…}`, and the client answers with the same id.
//
// The handshake is: the server sends `gateway.ready`, and the client must
// answer `client.capabilities {server_requests:true}`. Without that answer the
// agent silently loses the ability to ask a person anything, which is exactly
// the failure this client exists to fix.

// wsReadTimeout is how long the read loop waits for any frame before deciding
// the runtime has stopped answering. The gateway sends heartbeats and a working
// session streams tokens, so silence this long is a dead link, not a quiet one.
var wsReadTimeout = 90 * time.Second

// wsConn is one JSON-RPC WebSocket connection.
type wsConn struct {
	c    *websocket.Conn
	mu   sync.Mutex
	next int64
	// pending maps a request id to the channel its answer arrives on.
	pending map[string]chan frame
	pendMu  sync.Mutex
	// emit is where events go; it is set before the read loop starts.
	emit func(core.Notice)
	// onBlockingTool is called when a tool that waits on a person starts: the
	// question itself is in the session snapshot, so the connection has to ask
	// its adapter to read it.
	onBlockingTool func(session string)
	// onUsage notes that the gateway pushed a usage reading, so a later open
	// does not spend two RPCs re-reading what just arrived.
	onUsage func(session string)
	// onGroupsChanged lets a change event drop cached room states, so the
	// re-read that follows event carries fresh driver status.
	onGroupsChanged func()
	// asks records pending server requests by id.
	asks  map[string]core.Ask
	askMu sync.Mutex
	// stored maps a runtime session id to the stored one, so an event can name
	// the session the sidebar knows.
	stored map[string]string
	stMu   sync.Mutex
	// lastSeq is the highest sequence seen per runtime session, for replay.
	lastSeq map[string]int64
	// baseSeq is the high-water mark inherited from the previous connection.
	// Anything at or below it was already delivered before the reconnect; a
	// sequence above it but below lastSeq is an out-of-order replay, not a
	// duplicate, and is still delivered.
	baseSeq map[string]int64
	seen    map[string]map[int64]bool
	seqMu   sync.Mutex
	epoch   string
	// knownStored maps runtime ids seen before a reconnect to their stored
	// session, so replayed events still name the conversation the sidebar has.
	knownStored map[string]string
	// eventMu serializes live and replayed frames on one connection.
	eventMu sync.Mutex
	// callbacks persist replay position and mappings on the adapter across a
	// reconnect.
	persistSeq    func(runtime string, seq int64, epoch string)
	persistStored func(runtime, stored string)
	persistEpoch  func(epoch string, reset bool)
	// snapshots holds the last route reading each resumed session answered
	// with, by runtime id: older gateways that lack session.info still give
	// model, provider and context in the resume snapshot.
	snapshots map[string]*core.SessionUsage
	// closed is closed when the read loop ends.
	closed chan struct{}
	errMu  sync.Mutex
	err    error
}

// fail records why the read loop ended. The loop writes it and every waiting
// caller reads it, so it is guarded rather than shared as a bare field.
func (w *wsConn) fail(err error) {
	w.errMu.Lock()
	w.err = err
	w.errMu.Unlock()
}

func (w *wsConn) cause() error {
	w.errMu.Lock()
	defer w.errMu.Unlock()
	return w.err
}

type frame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      string          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data,omitempty"`
	} `json:"error,omitempty"`
}

type eventParams struct {
	Type        string          `json:"type"`
	SessionID   string          `json:"session_id"`
	Seq         int64           `json:"seq"`
	Payload     json.RawMessage `json:"payload"`
	ReplayEpoch string          `json:"replay_epoch"`
}

// dial opens the runtime connection. A remote instance needs a ws ticket
// first, which is minted with the REST credential: an access token must never
// appear in a WebSocket query string, because that goes into access logs.
func (a *Adapter) dial(ctx context.Context) (*wsConn, error) {
	base := strings.TrimSuffix(a.cfg.BaseURL, "/")
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	default:
		u.Scheme = "ws"
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/api/ws"

	if a.cfg.IsLoopback() && a.cfg.Token != "" && a.login == nil {
		q := u.Query()
		q.Set("token", a.cfg.Token)
		u.RawQuery = q.Encode()
	} else {
		ticket, err := a.wsTicket(ctx)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("ticket", ticket)
		u.RawQuery = q.Encode()
	}

	hdr := http.Header{}
	hdr.Set("Origin", base)
	c, err := dialWebSocket(ctx, u.String(), hdr, a.http, a.cfg.RelayBase, a.cfg.Token)
	if err != nil {
		return nil, &adapter.Unavailable{Addr: a.cfg.BaseURL, Err: err}
	}
	c.SetReadLimit(32 << 20)
	w := &wsConn{
		c:       c,
		pending: map[string]chan frame{},
		asks:    map[string]core.Ask{},
		stored:  map[string]string{},
		lastSeq: map[string]int64{},
		closed:  make(chan struct{}),
	}
	return w, nil
}

// wsTicket mints the short-lived ticket a WebSocket upgrade takes.
func (a *Adapter) wsTicket(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.url("/api/auth/ws-ticket", nil), nil)
	if err != nil {
		return "", err
	}
	if err := a.authorize(req); err != nil {
		return "", err
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return "", &adapter.Unavailable{Addr: a.cfg.BaseURL, Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("hermes: ws ticket: HTTP %d", resp.StatusCode)
	}
	var body struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}
	if body.Ticket == "" {
		return "", fmt.Errorf("hermes: ws ticket answer carried no ticket")
	}
	return body.Ticket, nil
}

// conn returns the runtime connection, opening it if needed. Concurrent
// callers on a reconnect share one dial instead of each opening (and leaking)
// a gateway socket.
func (a *Adapter) conn(ctx context.Context) (*wsConn, error) {
	for {
		a.mu.Lock()
		if w := a.ws; w != nil {
			select {
			case <-w.closed:
				a.ws = nil
			default:
				a.mu.Unlock()
				return w, nil
			}
		}
		if d := a.dialing; d != nil {
			a.mu.Unlock()
			select {
			case <-d.done:
				if d.conn != nil {
					return d.conn, nil
				}
				return nil, d.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		d := &hermesDial{done: make(chan struct{})}
		a.dialing = d
		a.mu.Unlock()

		w, err := a.dial(ctx)
		if err == nil {
			w.emit = a.notice
			// A runtime session id lives only as long as the connection that
			// minted it. A reconnect gets a fresh map so an old id is never
			// addressed on the new gateway connection.
			w.stored = map[string]string{}
			a.seedSeqState(w)
			w.onBlockingTool = a.refreshPrompts
			w.onUsage = a.markUsage
			w.onGroupsChanged = a.invalidateRoomCache
		}
		a.mu.Lock()
		if a.dialing == d {
			a.dialing = nil
		}
		if err == nil {
			a.ws = w
			a.generation = map[string]int64{}
		}
		d.conn, d.err = w, err
		a.mu.Unlock()
		close(d.done)
		if err != nil {
			return nil, err
		}
		go w.readLoop()
		return w, nil
	}
}

func (w *wsConn) close() {
	w.c.CloseNow()
}

// call sends a request and waits for its answer.
func (w *wsConn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	w.mu.Lock()
	w.next++
	id := fmt.Sprintf("r%d", w.next)
	ch := make(chan frame, 1)
	w.pendMu.Lock()
	w.pending[id] = ch
	w.pendMu.Unlock()
	w.mu.Unlock()
	defer func() {
		w.pendMu.Lock()
		delete(w.pending, id)
		w.pendMu.Unlock()
	}()

	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	})
	if err != nil {
		return nil, err
	}
	if err := w.c.Write(ctx, websocket.MessageText, body); err != nil {
		return nil, &adapter.Unavailable{Err: err}
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-w.closed:
		if cause := w.cause(); cause != nil {
			return nil, cause
		}
		return nil, &adapter.Unavailable{Err: fmt.Errorf("the runtime connection closed")}
	case f := <-ch:
		if f.Error != nil {
			return nil, rpcFailure(method, f.Error)
		}
		return f.Result, nil
	}
}

// rpcFailure turns a JSON-RPC error frame into something a person can act on.
//
// The message alone is often all the service says ("invalid_params"), and the
// detail that explains it — which field, and what it expected — is in `data`.
// Dropping it turns a five-second fix into a guessing game, which is exactly
// what the live acceptance hit.
func rpcFailure(method string, e *struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}) error {
	out := &rpcFailureError{code: e.Code, message: describeRPCFailure(method, e), raw: e.Message}
	if len(e.Data) > 0 {
		var d struct {
			Reason string `json:"reason"`
			Field  string `json:"field"`
			Detail string `json:"detail"`
		}
		if json.Unmarshal(e.Data, &d) == nil {
			out.reason, out.field, out.detail = d.Reason, d.Field, d.Detail
		}
	}
	return out
}

// rpcFailureError keeps the code beside the text. The code is the only part
// that can be acted on without guessing: -32601 means the runtime does not have
// the method, which is a capability answer, while everything else is a failure
// the person should see. Parsing that out of the message text would be reading
// our own formatting back.
type rpcFailureError struct {
	code    int
	message string
	// raw is the service's own message before describeRPCFailure formatted it,
	// and reason/field/detail are its structured refusal data. A refusal that
	// means "this socket is not subscribed to the session" is recognised from
	// these, not by reading our own formatted sentence back.
	raw    string
	reason string
	field  string
	detail string
}

func (e *rpcFailureError) Error() string { return e.message }

// needsResume reports whether the gateway refused a session-scoped call
// because this socket holds no live attachment for the session. The socket
// stays open while the subscription can go away on its own: a reclaimed
// runtime (idle TTL, LRU cap, WS-orphan reap), a fan-out overflow that drops
// this peer's event mailbox, or a detach from another viewer. The gateway
// answers such a call with `permission_denied field=subscription detail=resume
// required` (older sidecars: `session not found` / `session no longer live;
// retry resume`), and its own clients fix it the same way: resume the stored
// id on this socket and repeat the call. The refusal is raised before anything
// is admitted, so repeating it cannot deliver a prompt twice.
func needsResume(err error) bool {
	var e *rpcFailureError
	if !errors.As(err, &e) {
		return false
	}
	switch e.code {
	case 4001:
		if e.reason == "permission_denied" && (e.field == "subscription" || strings.Contains(e.detail, "resume required")) {
			return true
		}
		return e.raw == "session not found"
	case 4007:
		return strings.Contains(e.raw, "retry resume")
	}
	return false
}

// forgetStored drops the cached runtime-id mapping for a stored session (both
// the live map and the reconnect-persisted names) so the next call resumes it
// again. Called when the gateway says the runtime is gone (session.reclaimed)
// or this peer's subscription overflowed (session.replay_gap), and before
// re-subscribing after a refusal.
func (w *wsConn) forgetStored(stored string) {
	if stored == "" {
		return
	}
	w.stMu.Lock()
	for rt, st := range w.stored {
		if st == stored {
			delete(w.stored, rt)
		}
	}
	for rt, st := range w.knownStored {
		if st == stored {
			delete(w.knownStored, rt)
		}
	}
	w.stMu.Unlock()
}

// attachedSession is one stored session addressed on one connection: its
// runtime id, kept current when a call has to resume again. Every
// session-scoped RPC goes through call, so a dropped subscription recovers
// instead of failing every later send as "delivery unconfirmed".
type attachedSession struct {
	a       *Adapter
	ctx     context.Context
	w       *wsConn
	stored  string
	runtime string
}

// attach resolves a stored session's runtime id, resuming when the connection
// does not hold one yet.
func (a *Adapter) attach(ctx context.Context, w *wsConn, stored string) (*attachedSession, error) {
	rt, err := a.ensure(ctx, w, stored)
	if err != nil {
		return nil, err
	}
	return &attachedSession{a: a, ctx: ctx, w: w, stored: stored, runtime: rt}, nil
}

func (s *attachedSession) id() string { return s.runtime }

// do runs one session-scoped step with the runtime id, resuming once and
// repeating the step when the gateway says the socket is not subscribed.
func (s *attachedSession) do(fn func(runtime string) error) error {
	err := fn(s.runtime)
	if err == nil || !needsResume(err) {
		return err
	}
	s.w.forgetStored(s.stored)
	rt, rerr := s.a.resumeSession(s.ctx, s.w, s.stored)
	if rerr != nil {
		return err
	}
	s.runtime = rt
	return fn(rt)
}

// call runs one JSON-RPC method against the session, re-subscribing once on a
// subscription refusal.
func (s *attachedSession) call(method string, params func(runtime string) map[string]any) (json.RawMessage, error) {
	var raw json.RawMessage
	err := s.do(func(runtime string) error {
		var e error
		raw, e = s.w.call(s.ctx, method, params(runtime))
		return e
	})
	return raw, err
}

// describeRPCFailure builds the sentence a person reads, including the detail
// the service put in `data`.
func describeRPCFailure(method string, e *struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}) string {
	msg := fmt.Sprintf("hermes: %s: %s", method, e.Message)
	if len(e.Data) == 0 {
		return msg
	}
	var d struct {
		Kind   string          `json:"kind"`
		Detail string          `json:"detail"`
		Field  string          `json:"field"`
		Fields json.RawMessage `json:"fields"`
		Hint   string          `json:"hint"`
	}
	if json.Unmarshal(e.Data, &d) == nil {
		var parts []string
		for _, v := range []string{d.Kind, d.Field, d.Detail, d.Hint} {
			if v != "" {
				parts = append(parts, v)
			}
		}
		if len(d.Fields) > 0 {
			parts = append(parts, string(d.Fields))
		}
		if len(parts) > 0 {
			return fmt.Sprintf("%s (%s)", msg, strings.Join(parts, "; "))
		}
	}
	return fmt.Sprintf("%s (%s)", msg, truncate(string(e.Data), 400))
}

// reply answers a server request, which takes the same id.
func (w *wsConn) reply(ctx context.Context, id string, result any) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	if err != nil {
		return err
	}
	return w.c.Write(ctx, websocket.MessageText, body)
}

func (w *wsConn) readLoop() {
	defer close(w.closed)
	for {
		// A WebSocket that stops answering — a suspended laptop, a NAT entry
		// that timed out, a runtime restarted behind the same address — never
		// reports an error of its own. The read would then block forever, and
		// every request would sit on its own timeout instead of the connection
		// being replaced. A read deadline turns that silence into an error the
		// caller can act on; the runtime answers the ping it is given, and a
		// busy session still sends frames.
		rctx, cancel := context.WithTimeout(context.Background(), wsReadTimeout)
		_, data, err := w.c.Read(rctx)
		cancel()
		if err != nil {
			if rctx.Err() != nil {
				err = fmt.Errorf("hermes: the runtime stopped answering for %s", wsReadTimeout)
			}
			w.fail(&adapter.Unavailable{Err: err})
			w.c.CloseNow()
			return
		}
		var f frame
		if err := json.Unmarshal(data, &f); err != nil {
			continue
		}
		switch {
		case f.Method == "event":
			w.handleEvent(f.Params)
		case f.Method != "" && f.ID != "":
			w.handleRequest(f)
		case f.ID != "":
			w.pendMu.Lock()
			ch := w.pending[f.ID]
			w.pendMu.Unlock()
			if ch != nil {
				select {
				case ch <- f:
				default:
				}
			}
		}
	}
}

// handleEvent maps the gateway's vocabulary onto roost's.
func (w *wsConn) handleEvent(raw json.RawMessage) {
	var p eventParams
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	w.eventMu.Lock()
	defer w.eventMu.Unlock()
	if p.Type == "gateway.ready" {
		var ready struct {
			ReplayEpoch string `json:"replay_epoch"`
		}
		if json.Unmarshal(p.Payload, &ready) == nil && ready.ReplayEpoch != "" {
			w.setEpoch(ready.ReplayEpoch)
		}
	}
	if p.Seq > 0 && p.SessionID != "" {
		w.seqMu.Lock()
		if w.lastSeq == nil {
			w.lastSeq = map[string]int64{}
		}
		if w.seen == nil {
			w.seen = map[string]map[int64]bool{}
		}
		last := w.lastSeq[p.SessionID]
		if p.Seq <= last {
			base, hasBase := w.baseSeq[p.SessionID]
			if !hasBase && last > 0 {
				base, hasBase = last, true
			}
			if hasBase && p.Seq <= base || w.seen[p.SessionID][p.Seq] {
				w.seqMu.Unlock()
				return
			}
		}
		if w.seen[p.SessionID] == nil {
			w.seen[p.SessionID] = map[int64]bool{}
		}
		w.seen[p.SessionID][p.Seq] = true
		if p.Seq > last {
			w.lastSeq[p.SessionID] = p.Seq
		}
		epoch := w.epoch
		w.seqMu.Unlock()
		if w.persistSeq != nil {
			w.persistSeq(p.SessionID, p.Seq, epoch)
		}
	}
	stored := w.storedID(p.SessionID)
	at := time.Now()

	switch p.Type {
	case "gateway.ready":
		// The client must announce that it can answer server requests, or the
		// agent cannot ask anything.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			body, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0", "method": "client.capabilities",
				"params": map[string]any{"server_requests": true},
			})
			_ = w.c.Write(ctx, websocket.MessageText, body)
		}()
	case "message.delta":
		var d struct {
			Text *string `json:"text"`
		}
		if json.Unmarshal(p.Payload, &d) != nil || d.Text == nil || *d.Text == "" {
			return
		}
		w.emit(core.Notice{Session: stored, Event: &core.Event{
			ID: runtimeEventID(p.SessionID, p.Seq), Kind: core.EventMessage,
			Role: core.RoleAssistant, Text: *d.Text, Streaming: true, At: at,
		}})
	case "message.interim":
		var d struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(p.Payload, &d) != nil || d.Text == "" {
			return
		}
		w.emit(core.Notice{Session: stored, Event: &core.Event{
			ID: runtimeEventID(p.SessionID, p.Seq), Kind: core.EventMessage,
			Role: core.RoleAssistant, Text: d.Text, Streaming: true, At: at,
		}})
	case "message.start":
		w.emit(core.Notice{Session: stored, Status: core.StatusWorking})
	case "message.complete":
		var d struct {
			Text          *string `json:"text"`
			Content       *string `json:"content"`
			ContextTokens *int64  `json:"context_tokens"`
			ContextLength int64   `json:"context_length"`
			Usage         *struct {
				InputTokens      int      `json:"input_tokens"`
				OutputTokens     int      `json:"output_tokens"`
				CacheReadTokens  int      `json:"cache_read_tokens"`
				CacheWriteTokens int      `json:"cache_write_tokens"`
				ReasoningTokens  int      `json:"reasoning_tokens"`
				Input            int      `json:"input"`
				Output           int      `json:"output"`
				Reasoning        int      `json:"reasoning"`
				Prompt           int      `json:"prompt"`
				Completion       int      `json:"completion"`
				ContextUsed      *int64   `json:"context_used"`
				ContextMax       int64    `json:"context_max"`
				EstimatedCostUSD float64  `json:"estimated_cost_usd"`
				ActualCostUSD    *float64 `json:"actual_cost_usd"`
			} `json:"usage"`
			EstimatedCostUSD float64  `json:"estimated_cost_usd"`
			ActualCostUSD    *float64 `json:"actual_cost_usd"`
			Status           string   `json:"status"`
			Error            string   `json:"error"`
			FailureReason    string   `json:"failure_reason"`
		}
		_ = json.Unmarshal(p.Payload, &d)
		text := ""
		if d.Text != nil {
			text = *d.Text
		} else if d.Content != nil {
			text = *d.Content
		}
		errText := firstNonEmpty(d.Error, d.FailureReason)
		baseID := runtimeEventID(p.SessionID, p.Seq)
		var tokens *core.Tokens
		var context *core.ContextUsage
		if d.ContextLength > 0 || (d.Usage != nil && d.Usage.ContextMax > 0) {
			size, used := d.ContextLength, d.ContextTokens
			if d.Usage != nil && d.Usage.ContextMax > 0 {
				size, used = d.Usage.ContextMax, d.Usage.ContextUsed
			}
			if size > 0 {
				c := int64(-1)
				if used != nil && *used >= 0 {
					c = *used
				}
				context = &core.ContextUsage{Used: c, Size: size}
			}
		}
		if d.Usage != nil {
			in, out := d.Usage.InputTokens, d.Usage.OutputTokens
			if in == 0 {
				in = d.Usage.Input
			}
			if out == 0 {
				out = d.Usage.Output
			}
			if in == 0 && d.Usage.Prompt > 0 {
				in = max(0, d.Usage.Prompt-d.Usage.CacheReadTokens-d.Usage.CacheWriteTokens)
			}
			if out == 0 && d.Usage.Completion > 0 {
				out = d.Usage.Completion
			}
			reasoning := d.Usage.ReasoningTokens
			if reasoning == 0 {
				reasoning = d.Usage.Reasoning
			}
			if in > 0 || out > 0 || d.Usage.CacheReadTokens > 0 || d.Usage.CacheWriteTokens > 0 {
				// In/Out include cache and reasoning to match the transcript
				// metadata convention; the bucket fields keep the breakdown.
				tokens = &core.Tokens{
					In: in + d.Usage.CacheReadTokens + d.Usage.CacheWriteTokens, Out: out,
					CacheRead: d.Usage.CacheReadTokens, CacheWrite: d.Usage.CacheWriteTokens, Reasoning: reasoning,
				}
			}
			if cost, estimated, ok := hermesCost(d.Usage.ActualCostUSD, d.Usage.EstimatedCostUSD, d.ActualCostUSD, d.EstimatedCostUSD); ok && tokens != nil {
				tokens.CostUSD, tokens.CostEstimated = cost, estimated
			}
		}
		if context != nil {
			w.emit(core.Notice{Session: stored, Usage: &core.SessionUsage{Context: context}})
		}
		if text != "" || errText == "" {
			ev := core.Event{
				ID: baseID, Kind: core.EventMessage,
				Role: core.RoleAssistant, Text: text, At: at, Tokens: tokens,
			}
			if errText != "" {
				w.emit(core.Notice{Session: stored, Event: &ev})
			} else {
				// The turn is complete: the window can replace the streamed tail
				// with the service's own snapshot once, instead of waiting for a poll.
				w.emit(core.Notice{Session: stored, Event: &ev, Status: core.StatusDone, TranscriptChanged: true})
			}
		}
		if errText != "" {
			errEv := core.Event{
				ID: baseID + "-error", Kind: core.EventError,
				Role: core.RoleSystem, Text: errText, At: at, Tokens: tokens,
			}
			w.emit(core.Notice{Session: stored, Event: &errEv, Status: core.StatusDone, TranscriptChanged: true})
		}
	case "thinking.delta", "reasoning.delta":
		var d struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(p.Payload, &d) != nil || d.Text == "" {
			return
		}
		w.emit(core.Notice{Session: stored, Event: &core.Event{
			ID: runtimeEventID(p.SessionID, p.Seq), Kind: core.EventThinking,
			Role: core.RoleAssistant, Text: d.Text, Streaming: true, At: at,
		}})
	case "tool.start":
		// A clarify or an approval blocks the turn. The question itself is not
		// on the wire — it is in the session snapshot — so reading it is what
		// turns "working" into a card the person can answer.
		var probe struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(p.Payload, &probe) == nil && asksThePerson(probe.Name) {
			if w.onBlockingTool != nil {
				go w.onBlockingTool(stored)
			}
		}
		var d struct {
			Name     string          `json:"name"`
			Args     json.RawMessage `json:"args"`
			ArgsText string          `json:"args_text"`
			Preview  string          `json:"preview"`
			ToolID   string          `json:"tool_id"`
		}
		_ = json.Unmarshal(p.Payload, &d)
		text := d.ArgsText
		if text == "" && len(d.Args) > 0 && string(d.Args) != "null" {
			text = string(d.Args)
		}
		if text == "" {
			text = d.Preview
		}
		w.emit(core.Notice{Session: stored, Event: &core.Event{
			ID: runtimeEventID(p.SessionID, p.Seq), Kind: core.EventTool, Role: core.RoleTool,
			Tool: d.Name, Title: firstLine(text, 90), Text: text, At: at, Streaming: true,
		}})
	case "tool.complete":
		var d struct {
			Name       string          `json:"name"`
			Result     json.RawMessage `json:"result"`
			Summary    string          `json:"summary"`
			ResultText string          `json:"result_text"`
		}
		_ = json.Unmarshal(p.Payload, &d)
		text := d.ResultText
		if text == "" {
			text = d.Summary
		}
		if text == "" && len(d.Result) > 0 && string(d.Result) != "null" {
			text = string(d.Result)
		}
		w.emit(core.Notice{Session: stored, Event: &core.Event{
			ID: runtimeEventID(p.SessionID, p.Seq), Kind: core.EventTool, Role: core.RoleTool,
			Tool: d.Name, Title: firstLine(d.Summary, 90), Text: text, At: at,
		}})
	case "groups.changed":
		// A room's state and log changed. The event names which rooms, but the
		// sidebar re-reads the list rather than patching it from the payload:
		// the driver status is a snapshot, and a patch built from a partial
		// event would draw a room that is no longer there.
		if w.onGroupsChanged != nil {
			w.onGroupsChanged()
		}
		w.emit(core.Notice{RoomsChanged: true})
	case "session.reclaimed":
		// The backend reclaimed a runtime session out from under its clients
		// (idle TTL, LRU cap, or the WS-orphan reap). It is a broadcast, so the
		// ids ride in the payload rather than params. Drop the cached mapping:
		// the stored conversation is intact, and the next send has to resume it
		// again. Re-read the transcript so the window reflects where it ended.
		var d struct {
			SessionID       string `json:"session_id"`
			StoredSessionID string `json:"stored_session_id"`
		}
		_ = json.Unmarshal(p.Payload, &d)
		target := d.StoredSessionID
		if target == "" && d.SessionID != "" {
			target = w.storedID(d.SessionID)
		}
		if target == "" {
			target = d.SessionID
		}
		if d.SessionID != "" {
			w.stMu.Lock()
			delete(w.stored, d.SessionID)
			w.stMu.Unlock()
		}
		w.forgetStored(target)
		if target != "" {
			w.emit(core.Notice{Session: target, TranscriptChanged: true})
		}
	case "session.replay_gap":
		// This peer's event mailbox overflowed and the gateway dropped its
		// subscription to the session while the socket stayed healthy. Later
		// frames will not arrive and a submit would be refused as unsubscribed,
		// so forget the mapping and re-read the transcript.
		if p.SessionID != "" {
			w.forgetStored(stored)
			w.emit(core.Notice{Session: stored, TranscriptChanged: true})
		}
	case "session.usage":
		var d usageFrame
		if stored != "" && json.Unmarshal(p.Payload, &d) == nil {
			if usage := d.reading(); usage != nil {
				if w.onUsage != nil {
					w.onUsage(stored)
				}
				w.emit(core.Notice{Session: stored, Usage: usage})
			}
		}
	case "session.info":
		var d infoFrame
		if stored != "" && json.Unmarshal(p.Payload, &d) == nil {
			if usage := d.reading(); usage != nil {
				w.emit(core.Notice{Session: stored, Usage: usage})
			}
		}
	case "request.cancel":
		var d struct {
			RequestID string `json:"request_id"`
			ID        string `json:"id"`
		}
		_ = json.Unmarshal(p.Payload, &d)
		id := d.RequestID
		if id == "" {
			id = d.ID
		}
		if id != "" {
			w.forgetAsk(id)
			w.emit(core.Notice{Session: stored, AskDone: id})
		}
	}
}

// hermesCost picks the spend a message.complete frame reported: actual billed
// cost first, then estimated cost. Zero stays unknown.
func hermesCost(actual *float64, estimated float64, outerActual *float64, outerEstimated float64) (float64, bool, bool) {
	if actual != nil && *actual > 0 {
		return *actual, false, true
	}
	if outerActual != nil && *outerActual > 0 {
		return *outerActual, false, true
	}
	if estimated > 0 {
		return estimated, true, true
	}
	if outerEstimated > 0 {
		return outerEstimated, true, true
	}
	return 0, false, false
}

func runtimeEventID(session string, seq int64) string {
	return fmt.Sprintf("%s#%d", session, seq)
}

// handleRequest turns a server request into a pending ask, and tells the
// window about it. Answering happens through the same connection.
func (w *wsConn) handleRequest(f frame) {
	var params struct {
		SessionID string     `json:"session_id"`
		RequestID string     `json:"request_id"`
		Command   string     `json:"command"`
		Choices   []string   `json:"choices"`
		Prompt    string     `json:"prompt"`
		Message   string     `json:"message"`
		Questions []clarifyQ `json:"questions"`
	}
	_ = json.Unmarshal(f.Params, &params)
	id := params.RequestID
	if id == "" {
		id = f.ID
	}
	stored := w.storedID(params.SessionID)
	ask := core.Ask{
		ID:      id,
		Session: stored,
		At:      time.Now(),
	}
	switch f.Method {
	case "approval":
		ask.Kind = core.AskApproval
		ask.Title = firstLine(params.Command, 120)
		if ask.Title == "" {
			ask.Title = firstLine(params.Message, 120)
		}
		ask.Body = params.Command
		seen := map[string]bool{}
		for _, c := range params.Choices {
			if seen[c] {
				continue
			}
			seen[c] = true
			ask.Options = append(ask.Options, core.AskOpt{Value: c, Label: choiceLabel(c), Danger: c == "always" || c == "session"})
		}
		if len(ask.Options) == 0 {
			ask.Options = []core.AskOpt{
				{Value: "once", Label: choiceLabel("once")},
				{Value: "deny", Label: choiceLabel("deny")},
			}
		}
	case "clarify":
		ask.Kind = core.AskClarify
		ask.Title = firstLine(params.Prompt, 120)
		if ask.Title == "" {
			ask.Title = firstLine(params.Message, 120)
		}
		for _, q := range params.Questions {
			ask.Questions = append(ask.Questions, core.AskQ{ID: q.qid(), Question: q.Question, Options: q.Choices})
		}
	case "sudo", "secret":
		ask.Kind = core.AskSecret
		ask.Secret = true
		ask.Title = firstLine(params.Prompt, 120)
		if ask.Title == "" {
			ask.Title = firstLine(params.Message, 120)
		}
		ask.Body = params.Message
	default:
		return
	}
	// The id the reply must carry is the frame's own JSON-RPC id.
	w.askMu.Lock()
	w.asks[id] = ask
	w.askMu.Unlock()
	notice := ask
	w.emit(core.Notice{Session: stored, Ask: &notice, Status: core.StatusBlocked})
}

func (w *wsConn) forgetAsk(id string) {
	w.askMu.Lock()
	delete(w.asks, id)
	w.askMu.Unlock()
}

// pendingAsks returns a copy of the unanswered requests.
func (w *wsConn) pendingAsks() []core.Ask {
	w.askMu.Lock()
	defer w.askMu.Unlock()
	out := make([]core.Ask, 0, len(w.asks))
	for _, a := range w.asks {
		out = append(out, a)
	}
	return out
}

func (w *wsConn) storedID(runtime string) string {
	w.stMu.Lock()
	s, ok := w.stored[runtime]
	if !ok || s == "" {
		s = w.knownStored[runtime]
	}
	w.stMu.Unlock()
	if s != "" {
		return s
	}
	return runtime
}

type clarifyQ struct {
	QID      string   `json:"qid"`
	Question string   `json:"question"`
	Choices  []string `json:"choices"`
	Multi    bool     `json:"multi_select"`
}

func (q clarifyQ) qid() string {
	if q.QID != "" {
		return q.QID
	}
	return q.Question
}

func choiceLabel(v string) string {
	switch v {
	case "once":
		return "Allow once"
	case "session":
		return "Allow for this session"
	case "always":
		return "Always allow"
	case "deny":
		return "Don't allow"
	}
	return v
}

// --- replay state ---------------------------------------------------------

// seedSeqState copies the adapter's replay position and runtime-to-stored map
// into a fresh connection.
func (a *Adapter) seedSeqState(w *wsConn) {
	a.seqMu.Lock()
	if len(a.lastSeq) > 0 {
		w.lastSeq = make(map[string]int64, len(a.lastSeq))
		w.baseSeq = make(map[string]int64, len(a.lastSeq))
		for k, v := range a.lastSeq {
			w.lastSeq[k] = v
			w.baseSeq[k] = v
		}
	}
	if len(a.seqStored) > 0 {
		w.knownStored = make(map[string]string, len(a.seqStored))
		for k, v := range a.seqStored {
			w.knownStored[k] = v
		}
	}
	w.epoch = a.seqEpoch
	a.seqMu.Unlock()
	w.persistSeq = a.recordSeq
	w.persistStored = a.recordStored
	w.persistEpoch = a.recordEpoch
}

func (a *Adapter) recordSeq(runtime string, seq int64, epoch string) {
	if runtime == "" || seq <= 0 {
		return
	}
	a.seqMu.Lock()
	if a.lastSeq == nil {
		a.lastSeq = map[string]int64{}
	}
	if seq > a.lastSeq[runtime] {
		a.lastSeq[runtime] = seq
	}
	if epoch != "" {
		a.seqEpoch = epoch
	}
	a.seqMu.Unlock()
}

func (a *Adapter) recordStored(runtime, stored string) {
	if runtime == "" || stored == "" {
		return
	}
	a.seqMu.Lock()
	if a.seqStored == nil {
		a.seqStored = map[string]string{}
	}
	a.seqStored[runtime] = stored
	a.seqMu.Unlock()
}

func (a *Adapter) recordEpoch(epoch string, reset bool) {
	if epoch == "" {
		return
	}
	a.seqMu.Lock()
	a.seqEpoch = epoch
	if reset {
		a.lastSeq = map[string]int64{}
		a.seqStored = map[string]string{}
	}
	a.seqMu.Unlock()
}

func (w *wsConn) setEpoch(epoch string) {
	if epoch == "" {
		return
	}
	w.seqMu.Lock()
	changed := w.epoch != "" && w.epoch != epoch
	if changed {
		w.lastSeq = map[string]int64{}
		w.baseSeq = map[string]int64{}
		w.seen = map[string]map[int64]bool{}
	}
	w.epoch = epoch
	w.seqMu.Unlock()
	if w.persistEpoch != nil {
		w.persistEpoch(epoch, changed)
	}
}

// replayMissed asks the gateway for the events after each session's last seen
// sequence. Their sequence numbers pass through handleEvent, so an overlapping
// live frame or a duplicate replay is dropped rather than emitted twice.
func (a *Adapter) replayMissed(ctx context.Context, w *wsConn) {
	type replayTarget struct {
		runtime string
		last    int64
	}
	a.seqMu.Lock()
	epoch := a.seqEpoch
	targets := make([]replayTarget, 0, len(a.lastSeq))
	for runtime, last := range a.lastSeq {
		if runtime != "" && last > 0 {
			targets = append(targets, replayTarget{runtime: runtime, last: last})
		}
	}
	a.seqMu.Unlock()
	if len(targets) == 0 || ctx.Err() != nil {
		return
	}
	for _, t := range targets {
		if ctx.Err() != nil {
			return
		}
		params := map[string]any{"session_id": t.runtime, "last_seen": t.last}
		if epoch != "" {
			params["replay_epoch"] = epoch
		}
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		raw, err := w.call(callCtx, "session.events.since", params)
		cancel()
		if err != nil {
			continue
		}
		var rep struct {
			Events           []json.RawMessage `json:"events"`
			Truncated        bool              `json:"truncated"`
			SnapshotRequired bool              `json:"snapshot_required"`
			Epoch            string            `json:"epoch"`
			ReplayEpoch      string            `json:"replay_epoch"`
		}
		if json.Unmarshal(raw, &rep) != nil || rep.Truncated || rep.SnapshotRequired {
			continue
		}
		if epoch != "" && (rep.Epoch != "" && rep.Epoch != epoch || rep.ReplayEpoch != "" && rep.ReplayEpoch != epoch) {
			continue
		}
		for _, ev := range rep.Events {
			w.handleEvent(ev)
		}
	}
}

// --- the adapter's write surface -----------------------------------------

// notice is where a runtime notice enters the adapter, before it reaches the
// window: the source id is added here, once, so the mapping code above does not
// have to repeat it.
func (a *Adapter) notice(n core.Notice) {
	n.Source = a.cfg.SourceID
	if n.Ask != nil {
		n.Ask.Source = a.cfg.SourceID
	}
	if n.Event != nil {
		// An event from the runtime names its session; the transcript merges
		// deltas by id, so the id must be stable across reconnects, which the
		// sequence number makes it.
	}
	if a.emit != nil {
		a.emit(n)
	}
}

// Watch implements adapter.Watcher.
func (a *Adapter) Watch(ctx context.Context, emit func(core.Notice)) error {
	a.mu.Lock()
	a.emit = emit
	w := a.ws
	a.mu.Unlock()
	if w != nil {
		w.emit = emit
	}
	w, err := a.conn(ctx)
	if err != nil {
		return err
	}
	w.emit = emit
	// A reconnect replays what the gateway buffered since the last sequence
	// seen, and de-duplicates any overlap with live frames.
	go a.replayMissed(ctx, w)
	// Seed the pending requests from the runtime's own replay, so a window that
	// opens after a request was asked still shows it.
	for _, ask := range w.pendingAsks() {
		ask.Source = a.cfg.SourceID
		emit(core.Notice{Source: a.cfg.SourceID, Session: ask.Session, Ask: &ask})
	}
	// An already-running or waiting session has no live event left to replay
	// here, so read the gateway's process-wide active snapshot once now and
	// keep reconciling it while the watch stays open.
	a.syncActiveStatuses(ctx, emit)
	ticker := time.NewTicker(activeListInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-w.closed:
			if cause := w.cause(); cause != nil {
				return cause
			}
			return nil
		case <-ticker.C:
			a.syncActiveStatuses(ctx, emit)
		}
	}
}

// refreshGeneration re-reads a session's execution generation, which moves every
// time a turn starts. A stop must name the generation the person is looking at,
// so it is read again right before the stop rather than trusted from an earlier
// frame.
func (a *Adapter) refreshGeneration(ctx context.Context, w *wsConn, runtime, stored string) {
	var snap struct {
		SessionID           string `json:"session_id"`
		ExecutionGeneration int64  `json:"execution_generation"`
	}
	res, err := w.call(ctx, "session.resume", map[string]any{"session_id": stored})
	if err != nil {
		return
	}
	if json.Unmarshal(res, &snap) != nil {
		return
	}
	a.mu.Lock()
	a.generation[runtime] = snap.ExecutionGeneration
	a.mu.Unlock()
}

// submitParams is the shape `prompt.submit` takes.
//
// `input_id` is not optional on a real gateway: it is the admission's identity,
// and the reply's frames are stamped from it. The clients that ship with Hermes
// always send a fresh uuid, and a submit without one is refused with
// invalid_params — which is what the live acceptance hit.
func submitParams(runtime, text string) map[string]any {
	return map[string]any{
		"session_id": runtime,
		"input_id":   newInputID(),
		"text":       text,
	}
}

// newInputID is a uuid v4 in the hex form the gateway's own clients send.
func newInputID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// snapshotPrompt is one entry of a session snapshot's `prompts`: a question the
// runtime is holding for this session.
//
// This is the shape a client that connects *after* the question was asked sees.
// It is not a server request — nothing arrives on the wire — which is why a
// window that only listened for live frames showed a running turn and no card:
// the agent was blocked on a clarify nobody could see. Found by asking a real
// agent to call the clarify tool.
type snapshotPrompt struct {
	PromptID            string   `json:"prompt_id"`
	Kind                string   `json:"kind"`
	Question            string   `json:"question"`
	Choices             []string `json:"choices"`
	MultiSelect         bool     `json:"multi_select"`
	ExecutionGeneration int64    `json:"execution_generation"`
	TimeoutS            int      `json:"timeout_s"`
	Command             string   `json:"command"`
}

// askOf turns a snapshot prompt into the ask the window shows.
func (a *Adapter) askOf(p snapshotPrompt, session string) core.Ask {
	ask := core.Ask{
		ID:       p.PromptID,
		Source:   a.cfg.SourceID,
		Session:  session,
		At:       time.Now(),
		Question: p.Question,
	}
	switch p.Kind {
	case "approval", "command":
		ask.Kind = core.AskApproval
		ask.Title = firstLine(p.Command, 120)
		if ask.Title == "" {
			ask.Title = firstLine(p.Question, 120)
		}
		ask.Body = p.Command
	default:
		ask.Kind = core.AskClarify
		ask.Title = firstLine(p.Question, 120)
	}
	// The runtime's own choices, in its own order. A clarify's choices are the
	// answers it will accept from a button; keeping the label as sent is what
	// makes the answer map back to the value the model sees.
	seen := map[string]bool{}
	for _, c := range p.Choices {
		if seen[c] || c == "" {
			continue
		}
		seen[c] = true
		ask.Options = append(ask.Options, core.AskOpt{
			Value:  c,
			Label:  c,
			Danger: c == "always" || c == "session",
		})
	}
	if ask.Kind == core.AskClarify {
		q := core.AskQ{ID: p.PromptID, Question: p.Question, Options: p.Choices, Multi: p.MultiSelect}
		ask.Questions = []core.AskQ{q}
	}
	return ask
}

// takePrompts folds a snapshot's held questions into the adapter's pending set,
// and tells the listener about each one it did not already know.
func (a *Adapter) takePrompts(session string, prompts []snapshotPrompt, emit func(core.Notice)) {
	for _, p := range prompts {
		if p.PromptID == "" {
			continue
		}
		ask := a.askOf(p, session)
		a.asksMu.Lock()
		_, known := a.asks[p.PromptID]
		a.asks[p.PromptID] = ask
		a.snapPrompts[p.PromptID] = p
		a.asksMu.Unlock()
		if known || emit == nil {
			continue
		}
		shown := ask
		emit(core.Notice{Source: a.cfg.SourceID, Session: session, Ask: &shown, Status: core.StatusBlocked})
	}
}

// asksThePerson reports whether a tool blocks the turn on an answer.
func asksThePerson(name string) bool {
	switch strings.ToLower(name) {
	case "clarify", "approval", "ask", "confirm", "sudo", "secret":
		return true
	}
	return false
}

// refreshPrompts re-reads a session's held questions, after a tool that blocks
// on one started.
func (a *Adapter) refreshPrompts(session string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	w, err := a.conn(ctx)
	if err != nil {
		return
	}
	if _, err := a.resumeSession(ctx, w, session); err != nil {
		return
	}
}

// respondPrompt answers one of the runtime's held questions.
func (a *Adapter) respondPrompt(ctx context.Context, w *wsConn, key core.AskKey, p snapshotPrompt,
	choice string, answers map[string]string, secret string) error {
	// The answer is one string for every kind: a choice's label for a clarify,
	// the chosen option for an approval, the typed value for a secret.
	value := choice
	if value == "" {
		for _, v := range answers {
			value = v
			break
		}
	}
	if value == "" {
		value = secret
	}
	if value == "" && len(p.Choices) > 0 {
		value = p.Choices[0]
	}
	// The session the prompt belongs to, and the generation it was taken at.
	a.asksMu.Lock()
	ask := a.asks[key.ID]
	a.asksMu.Unlock()
	s, err := a.attach(ctx, w, ask.Session)
	if err != nil {
		return err
	}
	// The runtime's own answer call: `session_id`, `choice`, and the id of the
	// question it is answering. Not `prompt_id`, not `execution_generation` —
	// the dispatcher refuses unknown keys outright, which is how the live run
	// found this shape.
	// A clarify and an approval are two different calls with two different
	// parameter sets, which is why answering one with the other's shape is
	// refused as invalid_params:
	//
	//	clarify.respond   {session_id, execution_generation, prompt_id, answer}
	//	approval.respond  {session_id, prompt_id, choice}
	//
	// Both were found by reading the gateway's own contracts after the live run
	// refused the guesses.
	return s.do(func(rt string) error {
		gen := p.ExecutionGeneration
		if gen == 0 {
			a.refreshGeneration(ctx, w, rt, ask.Session)
			a.mu.Lock()
			gen = a.generation[rt]
			a.mu.Unlock()
		}
		switch p.Kind {
		case "clarify":
			_, err := w.call(ctx, "clarify.respond", map[string]any{
				"session_id":           rt,
				"execution_generation": gen,
				"prompt_id":            p.PromptID,
				"answer":               value,
			})
			return err
		default:
			_, err := w.call(ctx, "approval.respond", map[string]any{
				"session_id": rt,
				"prompt_id":  p.PromptID,
				"choice":     value,
			})
			return err
		}
	})
}

// ensure returns the runtime id of a stored session on this connection,
// resuming it once when first needed. Subsequent operations reuse the cached
// mapping without another session.resume round trip.
func (a *Adapter) ensure(ctx context.Context, w *wsConn, stored string) (string, error) {
	w.stMu.Lock()
	for rt, st := range w.stored {
		if st == stored {
			w.stMu.Unlock()
			return rt, nil
		}
	}
	w.stMu.Unlock()
	return a.resumeSession(ctx, w, stored)
}

// resumeSession calls session.resume and folds the returned snapshot (runtime
// id, execution generation, held prompts) into the connection's maps.
func (a *Adapter) resumeSession(ctx context.Context, w *wsConn, stored string) (string, error) {
	var snap struct {
		SessionID           string           `json:"session_id"`
		StoredSessionID     string           `json:"stored_session_id"`
		SessionKey          string           `json:"session_key"`
		Resumed             string           `json:"resumed"`
		Status              string           `json:"status"`
		ExecutionGeneration int64            `json:"execution_generation"`
		Prompts             []snapshotPrompt `json:"prompts"`
		Info                infoFrame        `json:"info"`
	}
	res, err := w.call(ctx, "session.resume", map[string]any{"session_id": stored})
	if err != nil {
		return "", &adapter.NoSession{ID: stored, Err: err}
	}
	_ = json.Unmarshal(res, &snap)
	// A question the runtime is already holding has to be shown, or a window
	// that connects late says "working" about an agent that is waiting.
	a.takePrompts(stored, snap.Prompts, a.emit)
	rt := snap.SessionID
	if rt == "" {
		rt = stored
	}
	w.stMu.Lock()
	for old, st := range w.stored {
		if st == stored && old != rt {
			delete(w.stored, old)
		}
	}
	w.stored[rt] = stored
	w.stMu.Unlock()
	if w.persistStored != nil {
		w.persistStored(rt, stored)
	}
	a.mu.Lock()
	a.generation[rt] = snap.ExecutionGeneration
	a.mu.Unlock()
	if route := snap.Info.reading(); route != nil {
		w.stMu.Lock()
		if w.snapshots == nil {
			w.snapshots = map[string]*core.SessionUsage{}
		}
		w.snapshots[rt] = route
		w.stMu.Unlock()
		if route.Context != nil {
			// The snapshot is a fresher reading of the same session: publish it
			// so a conversation opened before the stats call lands still shows
			// its route and context.
			a.notice(core.Notice{Session: stored, Usage: route})
		}
	}
	if st := activeStatusOf(snap.Status); st == core.StatusWorking || st == core.StatusBlocked {
		a.notice(core.Notice{Session: stored, Status: st})
	}
	return rt, nil
}

// snapshotFor returns the route reading a session's resume snapshot carried.
func (w *wsConn) snapshotFor(runtime string) *core.SessionUsage {
	w.stMu.Lock()
	defer w.stMu.Unlock()
	return w.snapshots[runtime]
}

// Interrupt implements adapter.Interrupter.
func (a *Adapter) Interrupt(ctx context.Context, sessionID string) error {
	w, err := a.conn(ctx)
	if err != nil {
		return err
	}
	s, err := a.attach(ctx, w, sessionID)
	if err != nil {
		return err
	}
	return s.do(func(rt string) error {
		// A stop names the generation the person is looking at, so it is read
		// again right before the stop rather than trusted from an earlier frame.
		a.refreshGeneration(ctx, w, rt, sessionID)
		a.mu.Lock()
		gen := a.generation[rt]
		a.mu.Unlock()

		params := map[string]any{"session_id": rt}
		if gen > 0 {
			params["execution_generation"] = gen
		}
		if _, err := w.call(ctx, "session.interrupt", params); err != nil {
			// `stale_generation` means the turn the stop was meant for is already
			// over: the gateway refuses a control addressed at a generation that
			// moved on, and refusing is right. From the person's side the thing they
			// asked for has happened, so this is not a failure to show them.
			if isStaleGeneration(err) {
				return nil
			}
			return err
		}
		return nil
	})
}

// isStaleGeneration reports the gateway's "that turn is already over".
func isStaleGeneration(err error) bool {
	return err != nil && strings.Contains(err.Error(), "stale_generation")
}

// Answer implements adapter.Approver.
func (a *Adapter) Answer(ctx context.Context, key core.AskKey, choice string, answers map[string]string, secret string) error {
	w, err := a.conn(ctx)
	if err != nil {
		return err
	}
	// A question the runtime is holding is answered through its own call, with
	// the generation it named: that is what the snapshot's `prompts` entry is
	// for, and what a live server request is not.
	a.asksMu.Lock()
	sp, isSnapshot := a.snapPrompts[key.ID]
	a.asksMu.Unlock()
	if isSnapshot {
		if err := a.respondPrompt(ctx, w, key, sp, choice, answers, secret); err != nil {
			return err
		}
		a.asksMu.Lock()
		delete(a.asks, key.ID)
		delete(a.snapPrompts, key.ID)
		a.asksMu.Unlock()
		return nil
	}
	w.askMu.Lock()
	ask, ok := w.asks[key.ID]
	w.askMu.Unlock()
	if !ok {
		return adapter.NoAsk
	}
	var result any
	switch ask.Kind {
	case core.AskApproval:
		result = map[string]any{"choice": choice}
	case core.AskClarify:
		result = map[string]any{"answers": answers}
	case core.AskSecret:
		result = map[string]any{"value": secret}
	}
	if err := w.reply(ctx, key.ID, result); err != nil {
		return err
	}
	w.forgetAsk(key.ID)
	a.asksMu.Lock()
	delete(a.asks, key.ID)
	a.asksMu.Unlock()
	return nil
}

// Create implements adapter.Creator: the gateway mints a session, and the first
// prompt goes through the same path a reply does.
func (a *Adapter) Create(ctx context.Context, opts adapter.CreateOptions) (core.Session, error) {
	w, err := a.conn(ctx)
	if err != nil {
		return core.Session{}, err
	}
	// The gateway validates `source` against its own vocabulary
	// (cli / tui / gui / acp / tool / oneshot), so an invented label is refused
	// with invalid_params. roost is a GUI client, and that is what it says.
	source := opts.Source
	if source == "" {
		source = "gui"
	}
	params := map[string]any{"source": source}
	if opts.Title != "" {
		params["title"] = opts.Title
	}
	// Only when the caller said so: an absent field means the runtime's own
	// configuration decides, which is what "run as the person set it up" means.
	if opts.Yolo != nil {
		params["yolo"] = *opts.Yolo
	}
	if opts.Cwd != "" {
		params["cwd"] = opts.Cwd
	}
	var snap struct {
		SessionID       string           `json:"session_id"`
		StoredSessionID string           `json:"stored_session_id"`
		SessionKey      string           `json:"session_key"`
		Prompts         []snapshotPrompt `json:"prompts"`
		Info            infoFrame        `json:"info"`
	}
	res, err := w.call(ctx, "session.create", params)
	if err != nil {
		return core.Session{}, err
	}
	_ = json.Unmarshal(res, &snap)
	stored := snap.StoredSessionID
	if stored == "" {
		stored = snap.SessionKey
	}
	if stored == "" {
		return core.Session{}, fmt.Errorf("hermes: session.create answered without an id")
	}
	if snap.SessionID != "" {
		w.stMu.Lock()
		w.stored[snap.SessionID] = stored
		w.stMu.Unlock()
		if w.persistStored != nil {
			w.persistStored(snap.SessionID, stored)
		}
	}
	a.takePrompts(stored, snap.Prompts, a.emit)
	if opts.Text != "" {
		rt := snap.SessionID
		if rt == "" {
			rt = stored
		}
		s := &attachedSession{a: a, ctx: ctx, w: w, stored: stored, runtime: rt}
		rawSubmit, err := s.call("prompt.submit", func(runtime string) map[string]any {
			return submitParams(runtime, opts.Text)
		})
		if err != nil {
			return core.Session{}, err
		}
		a.noteSubmitStatus(stored, rawSubmit)
	}
	session := core.Session{
		ID:       stored,
		Source:   a.cfg.SourceID,
		Title:    opts.Title,
		Status:   core.StatusWorking,
		Cwd:      opts.Cwd,
		Agent:    "hermes",
		Updated:  time.Now(),
		Writable: true,
	}
	// session.create already answers the new session's route (the profile's
	// default model/provider, or the override the client sent). Carry it on the
	// returned session so the composer shows what the first turn will run on
	// before any usage frame or list refresh arrives.
	if route := snap.Info.reading(); route != nil {
		if route.Model != "" {
			session.Model = route.Model
		}
		if route.Provider != "" {
			session.Provider = route.Provider
		}
		if route.Cwd != "" {
			session.Cwd = route.Cwd
		}
		if route.Context != nil {
			session.ContextUsage = route.Context
		}
		if route.Reasoning.Raw != "" || route.Reasoning.Level != "" {
			session.ThinkingEffort, session.ThinkingRaw = route.Reasoning.Level, route.Reasoning.Raw
		}
		if route.Agent != "" {
			session.Agent = route.Agent
		}
	}
	// A fresh session has nothing filling the window yet, but session.info may
	// already name its size. Zero occupancy is truthful here and lets the
	// session card show the window before the first turn.
	if session.ContextUsage == nil {
		size := snap.Info.ContextLength
		if size <= 0 {
			size = snap.Info.Usage.ContextMax
		}
		if size <= 0 {
			size = snap.Info.Usage.ContextLength
		}
		if size > 0 {
			session.ContextUsage = &core.ContextUsage{Used: 0, Size: size}
		}
	}
	return session, nil
}

// activeSessionRow is one entry of `session.active_list`: the gateway's own
// process-wide view of live conversations. `id` is the runtime id minted for
// the connection and `session_key` is the stored id the listing and transcript
// use; `status` is the service's word (waiting, working, starting, idle).
type activeSessionRow struct {
	ID         string `json:"id"`
	SessionKey string `json:"session_key"`
	Status     string `json:"status"`
	Title      string `json:"title"`
}

// activeStatusOf maps the gateway's live status vocabulary onto roost's. An
// unknown word answers "" rather than guessing, so the list keeps whatever the
// REST row already said.
func activeStatusOf(word string) core.Status {
	switch strings.ToLower(strings.TrimSpace(word)) {
	case "waiting", "blocked":
		return core.StatusBlocked
	case "working", "starting", "streaming", "running":
		return core.StatusWorking
	case "idle":
		return core.StatusIdle
	}
	return ""
}

// activeStatuses reads session.active_list and returns stored session id ->
// status. It also records each runtime-id to stored-id mapping in the
// connection so live events for a session this client never resumed still name
// the row the sidebar knows. A gateway without the method answers "not found"
// once; the caller keeps the listing's own statuses.
func (a *Adapter) activeStatuses(ctx context.Context, connect bool) (map[string]core.Status, bool) {
	if a.activeListUnsupported.Load() {
		return nil, false
	}
	var w *wsConn
	if connect {
		var err error
		w, err = a.conn(ctx)
		if err != nil {
			return nil, false
		}
	} else {
		// A listing does not dial the runtime socket just to ask for statuses:
		// Watch opens it right after the list and reads the active snapshot
		// immediately. When a watch is already open, the listing still overlays
		// the fresh statuses without another connection.
		a.mu.Lock()
		w = a.ws
		a.mu.Unlock()
		if w == nil {
			return nil, false
		}
		select {
		case <-w.closed:
			return nil, false
		default:
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	raw, err := w.call(callCtx, "session.active_list", map[string]any{})
	if err != nil {
		if isMethodNotFound(err) || isMethodUnavailable(err) {
			a.activeListUnsupported.Store(true)
		}
		return nil, false
	}
	var payload struct {
		Sessions []activeSessionRow `json:"sessions"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil, false
	}
	out := map[string]core.Status{}
	var learned [][2]string
	w.stMu.Lock()
	for _, row := range payload.Sessions {
		if row.ID != "" && row.SessionKey != "" {
			w.stored[row.ID] = row.SessionKey
			learned = append(learned, [2]string{row.ID, row.SessionKey})
		}
		stored := row.SessionKey
		if stored == "" && row.ID != "" {
			stored = w.stored[row.ID]
		}
		if stored == "" {
			stored = row.ID
		}
		if stored == "" {
			continue
		}
		if st := activeStatusOf(row.Status); st != "" {
			out[stored] = st
		}
	}
	w.stMu.Unlock()
	if w.persistStored != nil {
		for _, pair := range learned {
			w.persistStored(pair[0], pair[1])
		}
	}
	return out, true
}

// activeListInterval is how often an open watch re-reads the gateway's live
// session snapshot. Push events only stream a session this connection holds,
// so a turn running in another client or terminal would otherwise never change
// its row; the interval is a variable so tests can shorten it.
var activeListInterval = 3 * time.Second

// syncActiveStatuses reconciles the two live feeds separately so a slow or
// missing one never holds the other's notices back:
//
//   - `session.active_list` says whether a turn is running or waiting;
//   - `subagent.roster` says what work the turn left running (background
//     processes and subagents), which the active list reports as idle the
//     moment the turn writes its reply.
//
// Each read is folded into the last known state and only real changes reach
// the window.
func (a *Adapter) syncActiveStatuses(ctx context.Context, emit func(core.Notice)) {
	// Each feed is read and folded in on its own. The active list is answered
	// by every gateway and the roster is not, so a gateway that keeps the
	// roster unanswered must not hold the turn's own status back.
	if statuses, ok := a.activeStatuses(ctx, true); ok {
		a.applyLiveState(emit, statuses, nil, false)
	}
	if work, ok := a.rosterWork(ctx, true); ok {
		a.applyLiveState(emit, nil, work, true)
	}
}

// applyLiveState folds one feed's reading into the adapter's last known live
// state and emits a notice for every session whose effective status or live
// work changed.
//
// statuses is the active list's reading (nil when this call did not read it);
// work is the roster's reading, authoritative — including zero — when
// workRead is true. A conversation the active list no longer mentions has an
// idle turn; if the roster still counts work for it, it is background, which
// is the ordinary shape of a long background job whose turn is long over.
func (a *Adapter) applyLiveState(emit func(core.Notice), statuses map[string]core.Status, work map[string]core.BackgroundWork, workRead bool) {
	a.statusMu.Lock()
	if a.lastActiveStatuses == nil {
		a.lastActiveStatuses = map[string]core.Status{}
	}
	if a.lastActiveWork == nil {
		a.lastActiveWork = map[string]core.BackgroundWork{}
	}
	prevStatus := a.lastActiveStatuses
	prevWork := a.lastActiveWork
	nextWork := make(map[string]core.BackgroundWork, len(work))
	if workRead {
		for id, w := range work {
			if !w.Empty() {
				nextWork[id] = w
			}
		}
	} else {
		for id, w := range prevWork {
			nextWork[id] = w
		}
	}
	ids := map[string]bool{}
	for id := range prevStatus {
		ids[id] = true
	}
	for id := range prevWork {
		ids[id] = true
	}
	for id := range statuses {
		ids[id] = true
	}
	for id := range nextWork {
		ids[id] = true
	}
	nextStatus := make(map[string]core.Status, len(ids))
	var notices []core.Notice
	for id := range ids {
		base := prevStatus[id]
		if statuses != nil {
			if st, ok := statuses[id]; ok {
				base = st
			} else {
				base = core.StatusIdle
			}
		}
		if base == "" {
			base = core.StatusIdle
		}
		oldWork := prevWork[id]
		newWork := nextWork[id]
		oldSt := prevStatus[id]
		newSt := base.WithBackground(newWork)
		if newSt == "" {
			newSt = core.StatusIdle
		}
		nextStatus[id] = newSt
		if oldSt == newSt && oldWork == newWork {
			continue
		}
		// A quiet conversation staying quiet (or going from unknown to idle) is
		// not news; a busy one, or a count that moved, is.
		quiet := func(st core.Status) bool { return st == "" || st == core.StatusIdle || st == core.StatusDone }
		if quiet(oldSt) && quiet(newSt) && oldWork == newWork {
			continue
		}
		if oldWork == newWork && quiet(newSt) && !quiet(oldSt) {
			// Work ended and the turn is not running: back to idle.
			notices = append(notices, core.Notice{Session: id, Status: core.StatusIdle})
			continue
		}
		n := core.Notice{Session: id, Status: newSt}
		if workRead {
			w := newWork
			n.Background = &w
		}
		notices = append(notices, n)
	}
	a.lastActiveStatuses = nextStatus
	a.lastActiveWork = nextWork
	a.statusMu.Unlock()
	for _, n := range notices {
		n.Source = a.cfg.SourceID
		if emit != nil {
			emit(n)
		} else {
			a.notice(n)
		}
	}
}

// noteSubmitStatus reflects the status prompt.submit answers with (usually
// "streaming") on the stored session right away, before the first streamed
// message arrives over a remote link.
func (a *Adapter) noteSubmitStatus(stored string, raw json.RawMessage) {
	if stored == "" {
		return
	}
	var reply struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return
	}
	if st := activeStatusOf(reply.Status); st == core.StatusWorking || st == core.StatusBlocked {
		a.notice(core.Notice{Session: stored, Status: st})
	}
}
