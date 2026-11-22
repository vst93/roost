package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// --- fake adapter ---------------------------------------------------------

// fakeAdapter is the whole backend in one value: it records what the hub asked
// for and returns whatever the test told it to. No database, no model.
type fakeAdapter struct {
	mu sync.Mutex

	sessions []proto.Session
	listErr  error

	transcript     map[string][]proto.Event
	transcriptNext map[string]int64
	transcriptErr  error
	unknownIDs     map[string]bool

	sendResult *agent.SendResult
	sendErr    error
	sendBlock  bool // block until the request context expires

	// search (M22-S1)
	hits      []proto.SearchHit
	searchErr error

	// hint (M30-H13): what AuthHint answers, and who it was asked about
	authHint  string
	hintCalls int
	hintErrs  []error

	// recorded calls
	listCalls   []agent.ListOptions
	transcripts []transcriptCall
	sends       []agent.SendRequest
	searches    []searchCall
}

type transcriptCall struct {
	ID     string
	Cursor agent.Cursor
	Limit  int
}

func (f *fakeAdapter) List(ctx context.Context, opt agent.ListOptions) ([]proto.Session, error) {
	f.mu.Lock()
	f.listCalls = append(f.listCalls, opt)
	f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := f.sessions
	if opt.Limit > 0 && opt.Limit < len(out) {
		out = out[:opt.Limit]
	}
	return append([]proto.Session(nil), out...), nil
}

func (f *fakeAdapter) Transcript(ctx context.Context, id string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	f.mu.Lock()
	f.transcripts = append(f.transcripts, transcriptCall{ID: id, Cursor: cur, Limit: limit})
	f.mu.Unlock()
	if f.transcriptErr != nil {
		return nil, cur, f.transcriptErr
	}
	if f.unknownIDs[id] {
		return nil, cur, fmt.Errorf("%w: unknown session %q", ErrNotFound, id)
	}
	events := f.transcript[id]
	if limit > 0 && limit < len(events) {
		events = events[:limit]
	}
	next := cur
	if n, ok := f.transcriptNext[id]; ok {
		next.SinceID = n
	}
	return append([]proto.Event(nil), events...), next, nil
}

func (f *fakeAdapter) Send(ctx context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	f.mu.Lock()
	f.sends = append(f.sends, req)
	block := f.sendBlock
	res, err := f.sendResult, f.sendErr
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if res != nil && res.SessionID == "" && !req.New {
		res.SessionID = req.SessionID
	}
	return res, nil
}

func (f *fakeAdapter) lastList(t *testing.T) agent.ListOptions {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.listCalls) == 0 {
		t.Fatal("adapter.List was never called")
	}
	return f.listCalls[len(f.listCalls)-1]
}

func (f *fakeAdapter) lastSend(t *testing.T) agent.SendRequest {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sends) == 0 {
		t.Fatal("adapter.Send was never called")
	}
	return f.sends[len(f.sends)-1]
}

// --- helpers --------------------------------------------------------------

const testToken = "test-token-value"

func newServer(t *testing.T, f *fakeAdapter, opt Options) *Server {
	t.Helper()
	if opt.Token == "" {
		opt.Token = testToken
	}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f}, opt)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	return s
}

func request(t *testing.T, h http.Handler, method, target, token, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	var req *http.Request
	if rdr != nil {
		req = httptest.NewRequest(method, target, rdr)
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

func wantCode(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	env := decode[errorEnvelope](t, rec)
	if env.Error.Code != want {
		t.Fatalf("error code = %q, want %q (body: %s)", env.Error.Code, want, rec.Body.String())
	}
	if env.Error.Message == "" {
		t.Fatal("error message is empty")
	}
}

func fixtureSessions() []proto.Session {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	return []proto.Session{
		{ID: "s1", Agent: "hermes", Title: "Fix the build", Source: "gui", UpdatedAt: &now, Status: proto.StatusDone},
		{ID: "s2", Agent: "hermes", Title: "", Source: "feishu", UpdatedAt: &now, Status: proto.StatusUnknown},
		{ID: "s3", Agent: "hermes", Title: "cron job", Source: "cron", UpdatedAt: &now, Status: proto.StatusIdle},
	}
}

// --- ① auth ---------------------------------------------------------------

func TestAuth(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	s := newServer(t, f, Options{})

	t.Run("no token", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/sessions", "", "", nil)
		wantStatus(t, rec, http.StatusUnauthorized)
		wantCode(t, rec, CodeUnauthorized)
		if got := rec.Header().Get("WWW-Authenticate"); got == "" {
			t.Error("WWW-Authenticate header missing")
		}
	})

	t.Run("wrong token", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/sessions", "not-the-token", "", nil)
		wantStatus(t, rec, http.StatusUnauthorized)
		wantCode(t, rec, CodeUnauthorized)
	})

	t.Run("non-bearer scheme", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/sessions", "", "", map[string]string{
			"Authorization": "Basic " + testToken,
		})
		wantStatus(t, rec, http.StatusUnauthorized)
	})

	t.Run("healthz needs no token", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/healthz", "", "", nil)
		wantStatus(t, rec, http.StatusOK)
		body := decode[healthResponse](t, rec)
		if !body.OK {
			t.Error("ok = false")
		}
		if body.Version == "" {
			t.Error("version is empty")
		}
		if body.Sessions != 3 {
			t.Errorf("sessions = %d, want 3", body.Sessions)
		}
	})

	t.Run("valid token", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil)
		wantStatus(t, rec, http.StatusOK)
	})
}

// --- ② sessions + transcript ---------------------------------------------

func TestListSessions(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	s := newServer(t, f, Options{Version: "test"})

	rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	body := decode[sessionsResponse](t, rec)
	if body.Count != 3 || len(body.Sessions) != 3 {
		t.Fatalf("count=%d len=%d, want 3/3", body.Count, len(body.Sessions))
	}
	if body.Sessions[0].ID != "s1" || body.Sessions[1].Title != "" {
		t.Errorf("unexpected sessions: %+v", body.Sessions)
	}
	if got := f.lastList(t); got.IncludeBackground || got.Limit != 0 {
		t.Errorf("default list options = %+v, want zero value", got)
	}

	rec = request(t, s, http.MethodGet, "/api/v1/sessions?include_background=1&limit=2", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	body = decode[sessionsResponse](t, rec)
	if body.Count != 2 {
		t.Errorf("count = %d, want 2 (limit applied)", body.Count)
	}
	if got := f.lastList(t); !got.IncludeBackground || got.Limit != 2 {
		t.Errorf("list options = %+v, want {Limit:2 IncludeBackground:true}", got)
	}

	// include_background=0 must reach the adapter as false.
	rec = request(t, s, http.MethodGet, "/api/v1/sessions?include_background=0", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	if got := f.lastList(t); got.IncludeBackground {
		t.Error("include_background=0 did not reach the adapter as false")
	}
}

func TestTranscript(t *testing.T) {
	f := &fakeAdapter{
		transcript: map[string][]proto.Event{
			"s1": {
				{ID: 8, Role: "user", Type: proto.EventUserMessage, Text: "why is it red"},
				{ID: 9, Role: "assistant", Type: proto.EventAssistantText, Text: "fixed it"},
			},
		},
		transcriptNext: map[string]int64{"s1": 9},
	}
	s := newServer(t, f, Options{})

	rec := request(t, s, http.MethodGet, "/api/v1/sessions/s1/transcript?since_id=7&limit=50", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	body := decode[transcriptResponse](t, rec)
	if len(body.Events) != 2 || body.Events[1].Text != "fixed it" {
		t.Fatalf("unexpected events: %+v", body.Events)
	}
	if body.NextCursor != 9 {
		t.Errorf("next_cursor = %d, want 9", body.NextCursor)
	}
	f.mu.Lock()
	call := f.transcripts[len(f.transcripts)-1]
	f.mu.Unlock()
	if call.ID != "s1" || call.Cursor.SinceID != 7 || call.Limit != 50 {
		t.Errorf("adapter call = %+v, want id=s1 since=7 limit=50", call)
	}

	// expand=1 must reach the adapter as Cursor.Expand, and it must not be
	// mistaken for a cursor position (M11-C3).
	rec = request(t, s, http.MethodGet, "/api/v1/sessions/s1/transcript?since_id=7&expand=1", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	f.mu.Lock()
	call = f.transcripts[len(f.transcripts)-1]
	f.mu.Unlock()
	if !call.Cursor.Expand || call.Cursor.SinceID != 7 {
		t.Errorf("expand call = %+v, want expand=true since=7", call.Cursor)
	}

	// limit must actually reach the adapter.
	rec = request(t, s, http.MethodGet, "/api/v1/sessions/s1/transcript?limit=1", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[transcriptResponse](t, rec); len(got.Events) != 1 {
		t.Errorf("limit=1 returned %d events", len(got.Events))
	}

	// URL-escaped ids are decoded before they reach the adapter.
	rec = request(t, s, http.MethodGet, "/api/v1/sessions/s%2D1/transcript", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	f.mu.Lock()
	call = f.transcripts[len(f.transcripts)-1]
	f.mu.Unlock()
	if call.ID != "s-1" {
		t.Errorf("decoded id = %q, want %q", call.ID, "s-1")
	}
}

// --- ③ send ---------------------------------------------------------------

func sendFixture() *fakeAdapter {
	return &fakeAdapter{
		sendResult: &agent.SendResult{
			SessionID:   "s1",
			SessionFrom: "request",
			Events: []proto.SendEvent{
				{Seq: 1, Type: proto.EventAssistantText, Frame: "text", Text: "HUB-OK"},
				{Seq: 2, Type: proto.EventTurnResult, Frame: "result", Text: "HUB-OK"},
			},
			Text: "HUB-OK",
		},
	}
}

func TestSend(t *testing.T) {
	f := sendFixture()
	s := newServer(t, f, Options{})

	rec := request(t, s, http.MethodPost, "/api/v1/sessions/s1/send", testToken, `{"text":"reply with exactly: HUB-OK"}`, nil)
	wantStatus(t, rec, http.StatusOK)
	body := decode[sendResponse](t, rec)
	if body.SessionID != "s1" {
		t.Errorf("session_id = %q, want s1", body.SessionID)
	}
	if len(body.Events) != 2 || body.Events[0].Text != "HUB-OK" {
		t.Fatalf("unexpected events: %+v", body.Events)
	}
	if got := f.lastSend(t); got.SessionID != "s1" || got.New || got.Text != "reply with exactly: HUB-OK" {
		t.Errorf("adapter request = %+v", got)
	}
	if got := f.lastSend(t); got.Timeout != DefaultSendTimeout {
		t.Errorf("timeout = %v, want %v", got.Timeout, DefaultSendTimeout)
	}

	// ?timeout_ms= overrides the default for both the context and the adapter.
	rec = request(t, s, http.MethodPost, "/api/v1/sessions/s1/send?timeout_ms=1500", testToken, `{"text":"hi"}`, nil)
	wantStatus(t, rec, http.StatusOK)
	if got := f.lastSend(t); got.Timeout != 1500*time.Millisecond {
		t.Errorf("timeout = %v, want 1.5s", got.Timeout)
	}
}

func TestSendUpstreamError(t *testing.T) {
	f := &fakeAdapter{sendErr: errors.New("hermes: chat exited 2: gateway exploded")}
	s := newServer(t, f, Options{})

	rec := request(t, s, http.MethodPost, "/api/v1/sessions/s1/send", testToken, `{"text":"hi"}`, nil)
	wantStatus(t, rec, http.StatusBadGateway)
	wantCode(t, rec, CodeUpstream)
	if !strings.Contains(rec.Body.String(), "gateway exploded") {
		t.Errorf("message lost the cause: %s", rec.Body.String())
	}
}

func TestSendTimeout(t *testing.T) {
	f := &fakeAdapter{sendBlock: true}
	s := newServer(t, f, Options{})

	start := time.Now()
	rec := request(t, s, http.MethodPost, "/api/v1/sessions/s1/send?timeout_ms=20", testToken, `{"text":"slow"}`, nil)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took %v", elapsed)
	}
	wantStatus(t, rec, http.StatusGatewayTimeout)
	wantCode(t, rec, CodeUpstream)
}

func TestSendTimeoutSentinel(t *testing.T) {
	// An adapter that reports its own timeout (the Hermes ChatError case) must
	// also map to 504, not 502.
	f := &fakeAdapter{sendErr: fmt.Errorf("%w: hermes: chat timed out", ErrTimeout)}
	s := newServer(t, f, Options{})
	rec := request(t, s, http.MethodPost, "/api/v1/sessions/s1/send", testToken, `{"text":"hi"}`, nil)
	wantStatus(t, rec, http.StatusGatewayTimeout)
	wantCode(t, rec, CodeUpstream)
}

// --- ④ create -------------------------------------------------------------

func TestCreateSession(t *testing.T) {
	f := &fakeAdapter{sendResult: &agent.SendResult{
		SessionID:   "new-42",
		SessionFrom: "frame",
		Events:      []proto.SendEvent{{Seq: 1, Type: proto.EventAssistantText, Text: "HUB-OK"}},
	}}
	s := newServer(t, f, Options{})

	rec := request(t, s, http.MethodPost, "/api/v1/sessions", testToken,
		`{"cwd":"/tmp/roost-probe","text":"reply with exactly: HUB-OK"}`, nil)
	wantStatus(t, rec, http.StatusCreated)
	body := decode[sendResponse](t, rec)
	if body.SessionID != "new-42" {
		t.Errorf("session_id = %q, want new-42", body.SessionID)
	}
	if len(body.Events) != 1 || body.Events[0].Text != "HUB-OK" {
		t.Errorf("events = %+v", body.Events)
	}
	got := f.lastSend(t)
	if !got.New || got.SessionID != "" || got.Cwd != "/tmp/roost-probe" {
		t.Errorf("adapter request = %+v, want New with cwd and no session id", got)
	}
}

func TestCreateSessionWithoutID(t *testing.T) {
	// A turn that yields no session id is a 502: the client cannot continue it.
	f := &fakeAdapter{sendResult: &agent.SendResult{Events: []proto.SendEvent{}}}
	s := newServer(t, f, Options{})
	rec := request(t, s, http.MethodPost, "/api/v1/sessions", testToken, `{"text":"hi"}`, nil)
	wantStatus(t, rec, http.StatusBadGateway)
	wantCode(t, rec, CodeUpstream)
}

// --- ⑤ bad input ----------------------------------------------------------

func TestBadRequests(t *testing.T) {
	f := &fakeAdapter{
		transcript: map[string][]proto.Event{"s1": {{ID: 1, Type: proto.EventUserMessage, Text: "x"}}},
		unknownIDs: map[string]bool{"ghost": true},
	}
	s := newServer(t, f, Options{})

	cases := []struct {
		name   string
		method string
		target string
		body   string
		status int
		code   string
	}{
		{"invalid JSON", http.MethodPost, "/api/v1/sessions", `{"text":`, http.StatusBadRequest, CodeBadRequest},
		{"empty body", http.MethodPost, "/api/v1/sessions", "", http.StatusBadRequest, CodeBadRequest},
		{"missing text", http.MethodPost, "/api/v1/sessions", `{"cwd":"/tmp"}`, http.StatusBadRequest, CodeBadRequest},
		{"blank text", http.MethodPost, "/api/v1/sessions/s1/send", `{"text":"   "}`, http.StatusBadRequest, CodeBadRequest},
		{"dotdot id", http.MethodGet, "/api/v1/sessions/../transcript", "", http.StatusBadRequest, CodeBadRequest},
		{"escaped dotdot id", http.MethodGet, "/api/v1/sessions/%2e%2e/transcript", "", http.StatusBadRequest, CodeBadRequest},
		{"dotdot in send", http.MethodPost, "/api/v1/sessions/../send", `{"text":"x"}`, http.StatusBadRequest, CodeBadRequest},
		{"empty id", http.MethodPost, "/api/v1/sessions//send", `{"text":"x"}`, http.StatusBadRequest, CodeBadRequest},
		{"encoded slash id", http.MethodGet, "/api/v1/sessions/a%2Fb/transcript", "", http.StatusBadRequest, CodeBadRequest},
		{"bad limit", http.MethodGet, "/api/v1/sessions?limit=-1", "", http.StatusBadRequest, CodeBadRequest},
		{"bad since_id", http.MethodGet, "/api/v1/sessions/s1/transcript?since_id=abc", "", http.StatusBadRequest, CodeBadRequest},
		{"bad expand", http.MethodGet, "/api/v1/sessions/s1/transcript?expand=maybe", "", http.StatusBadRequest, CodeBadRequest},
		{"bad include_background", http.MethodGet, "/api/v1/sessions?include_background=maybe", "", http.StatusBadRequest, CodeBadRequest},
		{"bad timeout", http.MethodPost, "/api/v1/sessions/s1/send?timeout_ms=0", `{"text":"x"}`, http.StatusBadRequest, CodeBadRequest},
		{"unknown session", http.MethodGet, "/api/v1/sessions/ghost/transcript", "", http.StatusNotFound, CodeNotFound},
		{"unknown endpoint", http.MethodGet, "/api/v1/nope", "", http.StatusNotFound, CodeNotFound},
		{"wrong method", http.MethodDelete, "/api/v1/sessions", "", http.StatusMethodNotAllowed, CodeBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := request(t, s, c.method, c.target, testToken, c.body, nil)
			wantStatus(t, rec, c.status)
			wantCode(t, rec, c.code)
		})
	}
}

func TestUpstreamErrors(t *testing.T) {
	f := &fakeAdapter{
		listErr:       errors.New("database is locked"),
		transcriptErr: fmt.Errorf("%w: unknown session", ErrNotFound),
	}
	s := newServer(t, f, Options{})
	rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil)
	wantStatus(t, rec, http.StatusBadGateway)
	wantCode(t, rec, CodeUpstream)

	rec = request(t, s, http.MethodGet, "/api/v1/sessions/s9/transcript", testToken, "", nil)
	wantStatus(t, rec, http.StatusNotFound)
}

// M92-S9: a session the adapter *lists* but cannot read (Claude Code writes
// history.jsonl before, and sometimes without, a transcript) used to fall into
// the catch-all — 502 upstream_error, which says the agent failed. The status is
// the only thing a client branches on, so the type, not the sentence, has to
// carry the fact; and the sentence itself is forwarded byte for byte (no
// "not found:" prefix, no "hub failed (404)" wrapper) because it names the
// files the adapter checked. The 502 case stays for real agent failures, which
// TestUpstreamErrors above keeps.
func TestAListedSessionWithNoBodyIsNotFound(t *testing.T) {
	const sentence = `claude: session "s-1" has no transcript: /home/u/.claude/transcripts/s-1.jsonl does not ` +
		`exist and no file of that name is under /home/u/.claude/projects (1 transcript file(s) in /home/u/.claude/transcripts); ` +
		`history.jsonl records the prompt, not the conversation body — that session is listable and readable-by-id only if Claude Code wrote one`
	f := &fakeAdapter{
		sessions:      fixtureSessions(),
		transcriptErr: &agent.NoBody{Msg: sentence},
	}
	s := newServer(t, f, Options{})

	rec := request(t, s, http.MethodGet, "/api/v1/sessions/s1/transcript", testToken, "", nil)
	wantStatus(t, rec, http.StatusNotFound)
	wantCode(t, rec, CodeNotFound)

	env := decode[errorEnvelope](t, rec)
	if env.Error.Message != sentence {
		t.Fatalf("message = %q, want the adapter's sentence verbatim: %q", env.Error.Message, sentence)
	}
	if env.Error.Hint != "" {
		t.Fatalf("hint = %q, want none: there is nothing to fix", env.Error.Hint)
	}

	// The prefixed route (a named agent) answers the same way: the mapping lives
	// in fail(), not in one handler.
	s2 := newServer(t, f, Options{})
	rec = request(t, s2, http.MethodGet, "/api/v1/agents/hermes/sessions/s1/transcript", testToken, "", nil)
	wantStatus(t, rec, http.StatusNotFound)
	wantCode(t, rec, CodeNotFound)
}

// --- ⑥ CORS ---------------------------------------------------------------

func TestCORS(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}

	t.Run("off by default", func(t *testing.T) {
		s := newServer(t, f, Options{})
		rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", map[string]string{
			"Origin": "http://localhost:5173",
		})
		wantStatus(t, rec, http.StatusOK)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("Access-Control-Allow-Origin = %q, want empty", got)
		}
		if got := rec.Header().Get("Vary"); got != "" {
			t.Errorf("Vary = %q, want no CORS headers at all", got)
		}
	})

	t.Run("allowed origin", func(t *testing.T) {
		s := newServer(t, f, Options{AllowedOrigins: []string{"http://localhost:5173"}})
		rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", map[string]string{
			"Origin": "http://localhost:5173",
		})
		wantStatus(t, rec, http.StatusOK)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
			t.Errorf("Access-Control-Allow-Origin = %q", got)
		}
		// The headers the app actually sends on each surface must all be
		// granted, or the browser blocks the request before it leaves.
		for _, want := range []string{"Authorization", "Content-Type", "Cache-Control", "Last-Event-ID"} {
			if got := rec.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(got, want) {
				t.Errorf("Access-Control-Allow-Headers = %q, want %s", got, want)
			}
		}

		// A different origin gets nothing.
		rec = request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", map[string]string{
			"Origin": "http://evil.example",
		})
		wantStatus(t, rec, http.StatusOK)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("unlisted origin got %q", got)
		}

		// Preflight: no Authorization header, must still be 204 with the grant.
		rec = request(t, s, http.MethodOptions, "/api/v1/sessions/s1/send", "", "", map[string]string{
			"Origin":                         "http://localhost:5173",
			"Access-Control-Request-Method":  "POST",
			"Access-Control-Request-Headers": "authorization,content-type",
		})
		wantStatus(t, rec, http.StatusNoContent)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
			t.Errorf("preflight Access-Control-Allow-Origin = %q", got)
		}
		if got := rec.Header().Get("Access-Control-Allow-Methods"); !strings.Contains(got, "POST") {
			t.Errorf("preflight methods = %q", got)
		}
	})
}

// --- ⑦ SSE ----------------------------------------------------------------

func TestEventsHeartbeat(t *testing.T) {
	f := &fakeAdapter{sessions: fixtureSessions()}
	s := newServer(t, f, Options{Heartbeat: 50 * time.Millisecond})
	srv := httptest.NewServer(s)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}

	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()

	deadline := time.After(time.Second)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("stream closed before a heartbeat")
			}
			if line == ": ping" {
				return // got it well inside 1s
			}
		case <-deadline:
			t.Fatal("no ': ping' heartbeat within 1s")
		}
	}
}

func TestEventsRequiresAuth(t *testing.T) {
	f := &fakeAdapter{}
	s := newServer(t, f, Options{})
	rec := request(t, s, http.MethodGet, "/api/v1/events", "", "", nil)
	wantStatus(t, rec, http.StatusUnauthorized)

	// EventSource cannot set headers, so ?token= is accepted on this endpoint.
	srv := httptest.NewServer(s)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events?token="+testToken, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	// The placeholder comment may arrive in the same chunk; wait for the ping
	// line itself rather than assuming a chunk boundary.
	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	deadline := time.After(time.Second)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("stream closed before a ping")
			}
			if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "retry:") ||
				(strings.HasPrefix(line, ":") && line != ": ping") {
				continue // blank frame separators, the placeholder comment, the retry hint
			}
			if line != ": ping" {
				t.Fatalf("line = %q, want \": ping\"", line)
			}
			return
		case <-deadline:
			t.Fatal("no ': ping' within 1s on the ?token= path")
		}
	}
}

// --- token resolution -----------------------------------------------------

func TestResolveTokenPrecedence(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "explicit-token")
	if err := os.WriteFile(filePath, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(TokenEnv, "from-env")

	got, err := ResolveToken("from-flag", filePath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Value != "from-flag" || got.Source != "--token" {
		t.Errorf("explicit = %+v, want --token", got)
	}

	got, err = ResolveToken("", filePath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Value != "from-file" {
		t.Errorf("file = %q, want from-file", got.Value)
	}

	got, err = ResolveToken("", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Value != "from-env" {
		t.Errorf("env = %q, want from-env", got.Value)
	}

	if _, err := ResolveToken("", filepath.Join(dir, "missing")); err == nil {
		t.Error("missing --token-file was accepted")
	}
}

func TestResolveTokenGeneratesFile(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("config dir layout differs on this OS")
	}
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv(TokenEnv, "")

	got, err := ResolveToken("", "")
	if err != nil {
		t.Fatalf("ResolveToken: %v", err)
	}
	if !got.Generated {
		t.Error("Generated = false, want true on first run")
	}
	if len(got.Value) != 64 {
		t.Errorf("token length = %d, want 64 hex chars", len(got.Value))
	}
	path := filepath.Join(cfg, "roost", "token")
	if got.Path != path {
		t.Errorf("path = %q, want %q", got.Path, path)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("token file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("token file mode = %04o, want 0600", perm)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Errorf("token dir mode = %04o, want 0700", perm)
	}
	if warn := PermWarning(path); warn != "" {
		t.Errorf("PermWarning on a 0600 file = %q", warn)
	}

	// A second run reuses the file: restarting must not invalidate clients.
	again, err := ResolveToken("", "")
	if err != nil {
		t.Fatal(err)
	}
	if again.Generated {
		t.Error("second run regenerated the token")
	}
	if again.Value != got.Value {
		t.Error("second run returned a different token")
	}
	if !strings.Contains(again.Source, "file") {
		t.Errorf("source = %q, want a file source", again.Source)
	}
}

func TestNewRejectsIncompleteBackend(t *testing.T) {
	f := &fakeAdapter{}
	if _, err := New(Backend{Transcript: f, Sender: f}, Options{Token: testToken}); err == nil {
		t.Error("missing SessionsLister was accepted")
	}
	if _, err := New(Backend{Sessions: f, Transcript: f, Sender: f}, Options{}); err == nil {
		t.Error("empty token was accepted")
	}
}

// TestUnavailableService is M7-H1's onboarding failure seen from the hub: the
// agent's own service is not running, so the answer is 503 with a hint, not a
// blanket 502. A client shows the hint; the user runs it; nothing degrades
// silently (docs/PRINCIPLES.md rule 9).
func TestUnavailableService(t *testing.T) {
	hint := "start it with: HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build"
	f := &fakeAdapter{listErr: &UnavailableError{
		Err:  errors.New("hermes: cannot reach http://127.0.0.1:9120: connection refused"),
		Hint: hint,
	}}
	s := newServer(t, f, Options{})

	rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil)
	wantStatus(t, rec, http.StatusServiceUnavailable)
	wantCode(t, rec, CodeUnavailable)
	if !strings.Contains(rec.Body.String(), "hermes serve") {
		t.Errorf("body lost the hint: %s", rec.Body.String())
	}

	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Hint    string `json:"hint"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if env.Error.Hint != hint {
		t.Errorf("hint = %q, want %q", env.Error.Hint, hint)
	}
	if !strings.Contains(env.Error.Message, "connection refused") {
		t.Errorf("message = %q, want the transport's own words", env.Error.Message)
	}
}

// --- approval/interrupt surface (M7-H2) ----------------------------------

// approvalAdapter is fakeAdapter plus the optional human-in-the-loop surface,
// so the hub tests can exercise it without a fake WebSocket behind it.
type approvalAdapter struct {
	*fakeAdapter
	pending   []proto.Approval
	apprErr   error
	intrErr   error
	approved  []string
	answered  []map[string]string
	replied   []string // "id=value" for a sudo/secret answer (M58-H30)
	interrupt []string
}

func (a *approvalAdapter) Pending() []proto.Approval { return a.pending }

func (a *approvalAdapter) Approve(id, choice string) error {
	if a.apprErr != nil {
		return a.apprErr
	}
	a.approved = append(a.approved, id+"="+choice)
	return nil
}

func (a *approvalAdapter) Answer(id string, answers map[string]string) error {
	if a.apprErr != nil {
		return a.apprErr
	}
	a.answered = append(a.answered, map[string]string{"id": id, "q1": answers["q1"]})
	return nil
}

func (a *approvalAdapter) Interrupt(ctx context.Context, id string) error {
	if a.intrErr != nil {
		return a.intrErr
	}
	a.interrupt = append(a.interrupt, id)
	return nil
}

// Reply is the one-string answer (M58-H30): a sudo password or a secret value.
func (a *approvalAdapter) Reply(id, value string) error {
	if a.apprErr != nil {
		return a.apprErr
	}
	a.replied = append(a.replied, id+"="+value)
	return nil
}

func newApprovalServer(t *testing.T, a *approvalAdapter) *Server {
	t.Helper()
	s, err := New(Backend{Sessions: a, Transcript: a, Sender: a, Approvals: a, Replier: a, Interrupter: a}, Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	return s
}

func TestApprovalsList(t *testing.T) {
	since := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
	a := &approvalAdapter{fakeAdapter: &fakeAdapter{}, pending: []proto.Approval{{
		RequestID: "appr-1", SessionID: "s1", Kind: "approval",
		Prompt: "rm -rf /tmp/x", Choices: []string{"once", "deny"}, Since: since,
	}}}
	s := newApprovalServer(t, a)

	rec := request(t, s, http.MethodGet, "/api/v1/approvals", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	body := decode[approvalsResponse](t, rec)
	if body.Count != 1 || len(body.Approvals) != 1 {
		t.Fatalf("body = %+v, want one approval", body)
	}
	if got := body.Approvals[0]; got.RequestID != "appr-1" || got.Prompt != "rm -rf /tmp/x" || len(got.Choices) != 2 {
		t.Errorf("approval = %+v", got)
	}
}

func TestApprovalsListEmptyIsAList(t *testing.T) {
	s := newApprovalServer(t, &approvalAdapter{fakeAdapter: &fakeAdapter{}})
	rec := request(t, s, http.MethodGet, "/api/v1/approvals", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "\"approvals\":[]") {
		t.Errorf("empty list = %s, want [] not null", rec.Body.String())
	}
}

func TestApprovalAnswer(t *testing.T) {
	a := &approvalAdapter{fakeAdapter: &fakeAdapter{}}
	s := newApprovalServer(t, a)

	t.Run("choice", func(t *testing.T) {
		rec := request(t, s, http.MethodPost, "/api/v1/approvals/appr-1", testToken, `{"choice":"once"}`, nil)
		wantStatus(t, rec, http.StatusOK)
		if len(a.approved) != 1 || a.approved[0] != "appr-1=once" {
			t.Errorf("approved = %v", a.approved)
		}
	})

	t.Run("answers", func(t *testing.T) {
		rec := request(t, s, http.MethodPost, "/api/v1/approvals/clar-1", testToken, `{"answers":{"q1":"postgres"}}`, nil)
		wantStatus(t, rec, http.StatusOK)
		if len(a.answered) != 1 || a.answered[0]["q1"] != "postgres" {
			t.Errorf("answered = %v", a.answered)
		}
	})

	t.Run("value", func(t *testing.T) {
		rec := request(t, s, http.MethodPost, "/api/v1/approvals/sudo-1", testToken, `{"value":"hunter2"}`, nil)
		wantStatus(t, rec, http.StatusOK)
		if len(a.replied) != 1 || a.replied[0] != "sudo-1=hunter2" {
			t.Errorf("replied = %v", a.replied)
		}
	})

	t.Run("empty value is refused", func(t *testing.T) {
		rec := request(t, s, http.MethodPost, "/api/v1/approvals/sudo-1", testToken, `{"value":""}`, nil)
		wantStatus(t, rec, http.StatusBadRequest)
		wantCode(t, rec, CodeBadRequest)
	})

	t.Run("value and choice is refused", func(t *testing.T) {
		rec := request(t, s, http.MethodPost, "/api/v1/approvals/appr-1", testToken, `{"choice":"once","value":"x"}`, nil)
		wantStatus(t, rec, http.StatusBadRequest)
		wantCode(t, rec, CodeBadRequest)
	})

	t.Run("value without a replier is 501", func(t *testing.T) {
		// Approvals wired, Replier left nil: exactly what a hub over a non-hermes
		// adapter looks like. The endpoint must say so rather than 500.
		plain, err := New(Backend{Sessions: a, Transcript: a, Sender: a, Approvals: a}, Options{Token: testToken})
		if err != nil {
			t.Fatalf("hub.New: %v", err)
		}
		rec := request(t, plain, http.MethodPost, "/api/v1/approvals/sudo-1", testToken, `{"value":"x"}`, nil)
		wantStatus(t, rec, http.StatusNotImplemented)
		wantCode(t, rec, CodeUnsupported)
	})

	t.Run("both is refused", func(t *testing.T) {
		rec := request(t, s, http.MethodPost, "/api/v1/approvals/appr-1", testToken, `{"choice":"once","answers":{"q1":"x"}}`, nil)
		wantStatus(t, rec, http.StatusBadRequest)
		wantCode(t, rec, CodeBadRequest)
	})

	t.Run("empty is refused", func(t *testing.T) {
		rec := request(t, s, http.MethodPost, "/api/v1/approvals/appr-1", testToken, `{}`, nil)
		wantStatus(t, rec, http.StatusBadRequest)
		wantCode(t, rec, CodeBadRequest)
	})

	t.Run("unknown id is 404", func(t *testing.T) {
		a.apprErr = fmt.Errorf("%w: appr-9", agent.ErrNoRequest)
		defer func() { a.apprErr = nil }()
		rec := request(t, s, http.MethodPost, "/api/v1/approvals/appr-9", testToken, `{"choice":"deny"}`, nil)
		wantStatus(t, rec, http.StatusNotFound)
		wantCode(t, rec, CodeNotFound)
	})

	t.Run("wrong method", func(t *testing.T) {
		rec := request(t, s, http.MethodGet, "/api/v1/approvals/appr-1", testToken, "", nil)
		wantStatus(t, rec, http.StatusMethodNotAllowed)
	})
}

func TestInterrupt(t *testing.T) {
	a := &approvalAdapter{fakeAdapter: &fakeAdapter{}}
	s := newApprovalServer(t, a)
	rec := request(t, s, http.MethodPost, "/api/v1/sessions/sess-1/interrupt", testToken, "", nil)
	wantStatus(t, rec, http.StatusOK)
	if len(a.interrupt) != 1 || a.interrupt[0] != "sess-1" {
		t.Errorf("interrupted = %v", a.interrupt)
	}
}

// An adapter without the optional surface must say so, not 200 with nothing
// done: a client that believes it approved a command is worse than an error.
func TestApprovalsUnsupported(t *testing.T) {
	f := &fakeAdapter{}
	s := newServer(t, f, Options{})

	rec := request(t, s, http.MethodGet, "/api/v1/approvals", testToken, "", nil)
	wantStatus(t, rec, http.StatusNotImplemented)
	wantCode(t, rec, CodeUnsupported)

	rec = request(t, s, http.MethodPost, "/api/v1/approvals/appr-1", testToken, `{"choice":"once"}`, nil)
	wantStatus(t, rec, http.StatusNotImplemented)
	wantCode(t, rec, CodeUnsupported)

	rec = request(t, s, http.MethodPost, "/api/v1/sessions/s1/interrupt", testToken, "", nil)
	wantStatus(t, rec, http.StatusNotImplemented)
	wantCode(t, rec, CodeUnsupported)
}

// TestUnavailableCarriesTheBareCommand is M148-F6 from the hub's side: the
// envelope has to carry the fix twice — as the sentence a terminal prints, and
// as the bare command a window draws in a block with a Copy button. Before this
// the command existed only inside the sentence, so a client could quote it and
// nothing more.
//
// The two fields are also checked apart: a hint with no command (every adapter
// that has no single line to offer) must not grow an empty `"command":""` key,
// because "the hub said nothing" and "the hub said an empty command" have to
// stay distinguishable for a client that draws a block on one and not the other.
func TestUnavailableCarriesTheBareCommand(t *testing.T) {
	const bare = "HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build --port 9120"
	f := &fakeAdapter{listErr: &UnavailableError{
		Err:     errors.New("hermes: cannot reach http://127.0.0.1:9120"),
		Hint:    "start it with: " + bare + "  (then check: curl -s http://127.0.0.1:9120/api/health)",
		Command: bare,
	}}
	s := newServer(t, f, Options{})

	rec := request(t, s, http.MethodGet, "/api/v1/sessions", testToken, "", nil)
	wantStatus(t, rec, http.StatusServiceUnavailable)
	var env struct {
		Error struct {
			Hint    string `json:"hint"`
			Command string `json:"command"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if env.Error.Command != bare {
		t.Errorf("command = %q, want the bare line %q", env.Error.Command, bare)
	}
	if !strings.Contains(env.Error.Hint, bare) {
		t.Errorf("hint = %q, want the same command inside the sentence", env.Error.Hint)
	}

	// The prose-only shape keeps the key out of the document entirely.
	f2 := &fakeAdapter{listErr: &UnavailableError{
		Err:  errors.New("hermes: cannot reach http://127.0.0.1:9120"),
		Hint: "start it with: hermes serve",
	}}
	rec2 := request(t, newServer(t, f2, Options{}), http.MethodGet, "/api/v1/sessions", testToken, "", nil)
	wantStatus(t, rec2, http.StatusServiceUnavailable)
	if strings.Contains(rec2.Body.String(), `"command"`) {
		t.Errorf("prose-only envelope grew a command key: %s", rec2.Body.String())
	}
}

// TestCreateSessionNeedsTheNewBit is M216-U15 on the wire: a channel that can
// send into an existing conversation but cannot start one (herdr types into a
// pane that already exists, herdr-core refuses to create a terminal) must answer
// 501 to POST /api/v1/sessions — not the adapter's own refusal forwarded as a
// 502, which reads like a broken agent and invites a retry that cannot work.
func TestCreateSessionNeedsTheNewBit(t *testing.T) {
	// Sender wired, Newer says no: the shape of every herdr channel.
	f := &fakeAdapter{sendResult: &agent.SendResult{SessionID: "s1"}}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Newer: saysNew(false)},
		Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	rec := request(t, s, http.MethodPost, "/api/v1/sessions", testToken, `{"text":"hi"}`, nil)
	wantStatus(t, rec, http.StatusNotImplemented)
	wantCode(t, rec, CodeUnsupported)
	// The sentence says what to do instead, not only what failed.
	if msg := decode[errorEnvelope](t, rec).Error.Message; !strings.Contains(msg, "cannot start a new session") {
		t.Errorf("message = %q, want it to say the channel cannot start one", msg)
	}
	// And nothing reached the adapter: the refusal is the hub's, decided before
	// a turn was attempted.
	if got := len(f.sends); got != 0 {
		t.Errorf("adapter.Send was called %d time(s) for a refused create", got)
	}

	// The same hub still sends into an existing session: `new:false` is not
	// `send:false`, and a channel that cannot open a conversation is still a
	// channel you can reply in.
	rec = request(t, s, http.MethodPost, "/api/v1/sessions/s1/send", testToken, `{"text":"hi"}`, nil)
	wantStatus(t, rec, http.StatusOK)

	// The bit itself is on /api/v1/agents, and it is written (false is an
	// answer), because a client that reads silence would keep offering "new".
	rec = request(t, s, http.MethodGet, "/api/v1/agents", testToken, "", nil)
	var body struct {
		Agents []map[string]any `json:"agents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("agents body: %v", err)
	}
	if len(body.Agents) != 1 {
		t.Fatalf("agents = %v", body.Agents)
	}
	if got, present := body.Agents[0]["new"]; !present || got != false {
		t.Errorf("new = %v (present %v), want a written false", got, present)
	}
	if got, present := body.Agents[0]["send"]; !present || got != true {
		t.Errorf("send = %v (present %v), want true", got, present)
	}
}

// TestCreateSessionWithTheNewBit covers the other half: the bit is an answer,
// not a permission the hub invents. An adapter that says it can start sessions
// gets the create endpoint, and the turn reaches it as New with no session id.
func TestCreateSessionWithTheNewBit(t *testing.T) {
	f := &fakeAdapter{sendResult: &agent.SendResult{SessionID: "fresh"}}
	s, err := New(Backend{Sessions: f, Transcript: f, Sender: f, Newer: saysNew(true)},
		Options{Token: testToken})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	rec := request(t, s, http.MethodPost, "/api/v1/sessions", testToken, `{"cwd":"/tmp/x","text":"hi"}`, nil)
	wantStatus(t, rec, http.StatusCreated)
	if got := f.lastSend(t); !got.New || got.SessionID != "" {
		t.Errorf("adapter request = %+v, want New", got)
	}
}

// saysNew is the smallest backend that answers the Newer interface.
type saysNew bool

func (s saysNew) StartsSessions() bool { return bool(s) }
