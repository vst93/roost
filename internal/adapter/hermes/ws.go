package hermes

import (
	"context"
	"crypto/rand"
	"encoding/json"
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
	// asks records pending server requests by id.
	asks map[string]core.Ask
	askMu sync.Mutex
	// stored maps a runtime session id to the stored one, so an event can name
	// the session the sidebar knows.
	stored map[string]string
	stMu   sync.Mutex
	// lastSeq is the highest sequence seen per runtime session, for replay.
	lastSeq map[string]int64
	seqMu   sync.Mutex
	// closed is closed when the read loop ends.
	closed chan struct{}
	err    error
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
	c, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPHeader: hdr})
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

// conn returns the runtime connection, opening it if needed.
func (a *Adapter) conn(ctx context.Context) (*wsConn, error) {
	a.mu.Lock()
	w := a.ws
	a.mu.Unlock()
	if w != nil {
		select {
		case <-w.closed:
			a.mu.Lock()
			a.ws = nil
			a.mu.Unlock()
		default:
			return w, nil
		}
	}
	w, err := a.dial(ctx)
	if err != nil {
		return nil, err
	}
	w.emit = a.notice
	w.stored = a.runtime
	a.mu.Lock()
	a.ws = w
	a.mu.Unlock()
	go w.readLoop()
	return w, nil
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
		if w.err != nil {
			return nil, w.err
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
	msg := fmt.Sprintf("hermes: %s: %s", method, e.Message)
	if len(e.Data) == 0 {
		return fmt.Errorf("%s", msg)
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
			return fmt.Errorf("%s (%s)", msg, strings.Join(parts, "; "))
		}
	}
	return fmt.Errorf("%s (%s)", msg, truncate(string(e.Data), 400))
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
		_, data, err := w.c.Read(context.Background())
		if err != nil {
			w.err = &adapter.Unavailable{Err: err}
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
	w.seqMu.Lock()
	if p.Seq > w.lastSeq[p.SessionID] {
		w.lastSeq[p.SessionID] = p.Seq
	}
	w.seqMu.Unlock()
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
			Text     *string `json:"text"`
			Content  *string `json:"content"`
			Usage    *struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
		}
		_ = json.Unmarshal(p.Payload, &d)
		text := ""
		if d.Text != nil {
			text = *d.Text
		} else if d.Content != nil {
			text = *d.Content
		}
		ev := core.Event{
			ID: runtimeEventID(p.SessionID, p.Seq), Kind: core.EventMessage,
			Role: core.RoleAssistant, Text: text, At: at,
		}
		if d.Usage != nil {
			ev.Tokens = &core.Tokens{In: d.Usage.InputTokens, Out: d.Usage.OutputTokens}
		}
		w.emit(core.Notice{Session: stored, Event: &ev, Status: core.StatusDone})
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
		var d struct {
			Name      string          `json:"name"`
			Args      json.RawMessage `json:"args"`
			ArgsText  string          `json:"args_text"`
			Preview   string          `json:"preview"`
			ToolID    string          `json:"tool_id"`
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
	case "session.usage":
		// Accounting only; the transcript shows it as small metadata when the
		// turn's own event carries it, so nothing to emit here.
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

func runtimeEventID(session string, seq int64) string {
	return fmt.Sprintf("%s#%d", session, seq)
}

// handleRequest turns a server request into a pending ask, and tells the
// window about it. Answering happens through the same connection.
func (w *wsConn) handleRequest(f frame) {
	var params struct {
		SessionID string          `json:"session_id"`
		RequestID string          `json:"request_id"`
		Command   string          `json:"command"`
		Choices   []string        `json:"choices"`
		Prompt    string          `json:"prompt"`
		Message   string          `json:"message"`
		Questions []clarifyQ      `json:"questions"`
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
	defer w.stMu.Unlock()
	if s, ok := w.stored[runtime]; ok && s != "" {
		return s
	}
	return runtime
}

type clarifyQ struct {
	QID       string   `json:"qid"`
	Question  string   `json:"question"`
	Choices   []string `json:"choices"`
	Multi     bool     `json:"multi_select"`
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
	// Seed the pending requests from the runtime's own replay, so a window that
	// opens after a request was asked still shows it.
	for _, ask := range w.pendingAsks() {
		ask.Source = a.cfg.SourceID
		emit(core.Notice{Source: a.cfg.SourceID, Session: ask.Session, Ask: &ask})
	}
	select {
	case <-ctx.Done():
		return nil
	case <-w.closed:
		if w.err != nil {
			return w.err
		}
		return nil
	}
}

// Send implements adapter.Sender: resume the session, then submit the prompt.
func (a *Adapter) Send(ctx context.Context, req core.SendRequest) error {
	w, err := a.conn(ctx)
	if err != nil {
		return err
	}
	runtime, err := a.ensure(ctx, w, req.Session)
	if err != nil {
		return err
	}
	if _, err := w.call(ctx, "prompt.submit", submitParams(runtime, req.Text)); err != nil {
		return err
	}
	return nil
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

// ensure resumes a stored session into the current connection and returns its
// runtime id, which only lasts as long as that connection.
func (a *Adapter) ensure(ctx context.Context, w *wsConn, stored string) (string, error) {
	w.stMu.Lock()
	for rt, st := range w.stored {
		if st == stored {
			w.stMu.Unlock()
			a.refreshGeneration(ctx, w, rt, stored)
			return rt, nil
		}
	}
	w.stMu.Unlock()
	var snap struct {
		SessionID           string `json:"session_id"`
		StoredSessionID     string `json:"stored_session_id"`
		SessionKey          string `json:"session_key"`
		Resumed             string `json:"resumed"`
		ExecutionGeneration int64  `json:"execution_generation"`
	}
	res, err := w.call(ctx, "session.resume", map[string]any{"session_id": stored})
	if err != nil {
		return "", &adapter.NoSession{ID: stored, Err: err}
	}
	_ = json.Unmarshal(res, &snap)
	rt := snap.SessionID
	if rt == "" {
		rt = stored
	}
	w.stMu.Lock()
	w.stored[rt] = stored
	w.stMu.Unlock()
	a.mu.Lock()
	a.runtime[rt] = stored
	a.generation[rt] = snap.ExecutionGeneration
	a.mu.Unlock()
	return rt, nil
}

// Interrupt implements adapter.Interrupter.
func (a *Adapter) Interrupt(ctx context.Context, sessionID string) error {
	w, err := a.conn(ctx)
	if err != nil {
		return err
	}
	rt, err := a.ensure(ctx, w, sessionID)
	if err != nil {
		return err
	}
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
	params := map[string]any{"source": "gui"}
	if opts.Title != "" {
		params["title"] = opts.Title
	}
	if opts.Cwd != "" {
		params["cwd"] = opts.Cwd
	}
	var snap struct {
		SessionID       string `json:"session_id"`
		StoredSessionID string `json:"stored_session_id"`
		SessionKey      string `json:"session_key"`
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
	}
	if opts.Text != "" {
		rt := snap.SessionID
		if rt == "" {
			rt = stored
		}
		if _, err := w.call(ctx, "prompt.submit", submitParams(rt, opts.Text)); err != nil {
			return core.Session{}, err
		}
	}
	return core.Session{
		ID:       stored,
		Source:   a.cfg.SourceID,
		Title:    opts.Title,
		Status:   core.StatusWorking,
		Cwd:      opts.Cwd,
		Agent:    "hermes",
		Updated:  time.Now(),
		Writable: true,
	}, nil
}
