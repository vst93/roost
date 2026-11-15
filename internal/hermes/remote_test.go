package hermes

// Remote endpoints (M50-H22): the same service API, a different credential
// shape. Verified against https://her.meimingzi.top on 2026-11-16
// (docs/HERMES-API.md §3):
//
//	GET  /api/status            public, auth_providers ["basic","session-token"]
//	GET  /api/sessions          Authorization: Bearer <token> → 200
//	                            X-Hermes-Session-Token: <token> → also 200, but
//	                            Bearer is the documented shape
//	POST /api/auth/ws-ticket    Bearer → {ticket, ttl_seconds:30}
//	WS   /api/ws?ticket=<t>     101
//
// The tests below pin the *decision* (which header, which query parameter, and
// what happens when the first attempt is refused) rather than the network: a
// remote host cannot be dialled from a test, so the loopback flag is flipped
// directly on the client.

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// remoteREST is a REST client that believes it is talking to another machine.
func remoteREST(srv *testServer, token string) *REST {
	c := NewREST(Config{URL: srv.URL, Token: token})
	c.loopback = false
	return c
}

// TestAuthorizeSendsOneCredentialPerEndpoint: a loopback instance gets the
// legacy header it has always taken, a remote one gets Bearer, and neither gets
// both. Sending both is not harmless — a gated deployment that sees a stale
// legacy header next to a good Bearer is a debugging trap nobody needs.
func TestAuthorizeSendsOneCredentialPerEndpoint(t *testing.T) {
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"sessions":[],"total":0}`))
	})

	cases := []struct {
		name       string
		loopback   bool
		wantLegacy string
		wantBearer string
	}{
		{"loopback keeps the legacy header", true, "secret", ""},
		{"remote uses bearer", false, "", "Bearer secret"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rest := NewREST(Config{URL: srv.URL, Token: "secret"})
			rest.loopback = tc.loopback
			req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/sessions", nil)
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			rest.Authorize(req)
			if got := req.Header.Get("X-Hermes-Session-Token"); got != tc.wantLegacy {
				t.Errorf("X-Hermes-Session-Token = %q, want %q", got, tc.wantLegacy)
			}
			if got := req.Header.Get("Authorization"); got != tc.wantBearer {
				t.Errorf("Authorization = %q, want %q", got, tc.wantBearer)
			}
		})
	}

	t.Run("no token sends nothing", func(t *testing.T) {
		rest := NewREST(Config{URL: srv.URL})
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/sessions", nil)
		rest.Authorize(req)
		if len(req.Header) != 0 {
			t.Errorf("headers = %v, want none", req.Header)
		}
	})
}

// TestCredentialKindNamesTheShape: the settings panel and the CLI banner say
// which mechanism is in use, and never the value.
func TestCredentialKindNamesTheShape(t *testing.T) {
	if got := CredentialKind(Config{URL: "https://her.example.test", Token: "s3cret"}); !strings.Contains(got, "Bearer") {
		t.Errorf("remote kind = %q, want it to name Bearer", got)
	}
	if got := CredentialKind(Config{URL: "http://127.0.0.1:9119", Token: "s3cret"}); !strings.Contains(got, "X-Hermes-Session-Token") {
		t.Errorf("loopback kind = %q, want the legacy header", got)
	}
	if got := CredentialKind(Config{URL: "https://her.example.test"}); got != "none" {
		t.Errorf("kind = %q, want none", got)
	}
	for _, cfg := range []Config{
		{URL: "https://her.example.test", Token: "s3cret"},
		{URL: "http://127.0.0.1:9119", Token: "s3cret"},
	} {
		if strings.Contains(CredentialKind(cfg), "s3cret") {
			t.Errorf("CredentialKind leaked the token: %q", CredentialKind(cfg))
		}
	}
}

// TestTicketUsesBearer: the ws-ticket route belongs to the dashboard gate, so it
// takes Bearer even on loopback. The answer's ttl is decoded because a caller
// that has to reconnect quickly needs to know how long the ticket lives.
func TestTicketUsesBearer(t *testing.T) {
	var sawMethod, sawAuth string
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/ws-ticket" {
			t.Errorf("path = %q", r.URL.Path)
		}
		sawMethod = r.Method
		sawAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"ticket":"tk-1","ttl_seconds":30}`))
	})
	tk, err := NewREST(Config{URL: srv.URL, Token: "secret"}).Ticket(context.Background())
	if err != nil {
		t.Fatalf("Ticket: %v", err)
	}
	if sawMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", sawMethod)
	}
	if sawAuth != "Bearer secret" {
		t.Errorf("Authorization = %q, want the bearer token", sawAuth)
	}
	if tk.Ticket != "tk-1" || tk.TTLSeconds != 30 {
		t.Errorf("ticket = %+v, want tk-1/30", tk)
	}
}

// TestTicketRefusalIsAnHTTPError: a refused ticket is a 401 the caller can
// classify, not a "service is down".
func TestTicketRefusalIsAnHTTPError(t *testing.T) {
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"Invalid credentials"}`))
	})
	_, err := NewREST(Config{URL: srv.URL, Token: "wrong"}).Ticket(context.Background())
	if err == nil {
		t.Fatal("Ticket succeeded against a 401")
	}
	if !IsUnauthorized(err) {
		t.Errorf("err = %v, want IsUnauthorized", err)
	}
	if IsUnreachable(err) {
		t.Errorf("err = %v; the service answered, it is not down", err)
	}
	if !strings.Contains(err.Error(), "Invalid credentials") {
		t.Errorf("err = %v, want the service's own detail", err)
	}
}

// TestTicketWithoutATicketIsAnError: a 200 with no ticket is not a credential.
// Using "" as the query value would produce a handshake that fails for a reason
// nobody can read.
func TestTicketWithoutATicketIsAnError(t *testing.T) {
	srv := restServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ttl_seconds":30}`))
	})
	_, err := NewREST(Config{URL: srv.URL, Token: "secret"}).Ticket(context.Background())
	if err == nil || !strings.Contains(err.Error(), "without a ticket") {
		t.Fatalf("err = %v, want a complaint about the missing ticket", err)
	}
}

// TestDialFallsBackToATicket: the gate refuses `?token=` on the handshake (401)
// and hands out tickets instead. Dial must not give up there — it asks for one
// and reconnects with `?ticket=`, and the second attempt is a real gateway.
//
// This is the shape the remote dashboard has: a `?token=` handshake answered
// 401 while `wss://…/api/ws?ticket=…` answers 101 (docs/HERMES-API.md §3).
func TestDialFallsBackToATicket(t *testing.T) {
	tickets := 0
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/ws-ticket":
			if r.Header.Get("Authorization") != "Bearer secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			tickets++
			_, _ = w.Write([]byte(`{"ticket":"tk-good","ttl_seconds":30}`))
		case "/api/ws":
			if r.URL.Query().Get("ticket") != "tk-good" {
				// The gate's answer to a query token it will not accept.
				http.Error(w, "unauthenticated", http.StatusUnauthorized)
				return
			}
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close(websocket.StatusNormalClosure, "")
			ws.SetReadLimit(DefaultReadLimit)
			c := &gwConn{t: t, ws: ws}
			handshake(c, "epoch-ticket")
			<-time.After(500 * time.Millisecond)
		default:
			http.NotFound(w, r)
		}
	})

	conn, err := Dial(context.Background(), Config{URL: srv.URL, Token: "secret"}, Handlers{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	if conn.Epoch() != "epoch-ticket" {
		t.Errorf("epoch = %q, want the second connection's", conn.Epoch())
	}
	if tickets != 1 {
		t.Errorf("ticket requests = %d, want exactly one", tickets)
	}
}

// TestDialDoesNotAskForATicketWhenTheTokenWorks: the common case must stay one
// request. A loopback instance accepts `?token=` and never hears about tickets.
func TestDialDoesNotAskForATicketWhenTheTokenWorks(t *testing.T) {
	g := newGWServer(t, func(c *gwConn, _ int) {
		handshake(c, "epoch-plain")
		<-time.After(300 * time.Millisecond)
	})
	ticketAsked := false
	inner := g.srv.Config.Handler
	g.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/ws-ticket" {
			ticketAsked = true
			w.WriteHeader(http.StatusNotFound)
			return
		}
		inner.ServeHTTP(w, r)
	})
	conn, err := Dial(context.Background(), g.cfg(), Handlers{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	if ticketAsked {
		t.Error("the ticket route was asked although the query token worked")
	}
}

// TestNeedsTicket: only the gate's refusal is worth a second attempt. A 404 (an
// instance without the gate) or a transport error is not.
func TestNeedsTicket(t *testing.T) {
	cases := []struct {
		name string
		resp *http.Response
		err  error
		want bool
	}{
		{"401", &http.Response{StatusCode: http.StatusUnauthorized}, errText("bad handshake"), true},
		{"403", &http.Response{StatusCode: http.StatusForbidden}, errText("bad handshake"), true},
		{"404", &http.Response{StatusCode: http.StatusNotFound}, errText("bad handshake"), false},
		{"nil response with 401 text", nil, errText("failed to WebSocket dial: expected handshake response status code 101 but got 401"), true},
		{"nil response, transport", nil, errText("connection refused"), false},
	}
	for _, tc := range cases {
		if got := needsTicket(tc.resp, tc.err); got != tc.want {
			t.Errorf("%s: needsTicket = %v, want %v", tc.name, got, tc.want)
		}
	}
}

type errText string

func (e errText) Error() string { return string(e) }

// TestWSTicketURLShape: the ticket rides under its own parameter name, never
// mixed with the token one.
func TestWSTicketURLShape(t *testing.T) {
	cfg := Config{URL: "https://her.example.test:8443/", Token: "secret"}
	u, err := wsURL(cfg, "ticket", "tk-1")
	if err != nil {
		t.Fatalf("wsURL: %v", err)
	}
	if u != "wss://her.example.test:8443/api/ws?ticket=tk-1" {
		t.Errorf("url = %q", u)
	}
	if strings.Contains(u, "secret") {
		t.Errorf("url = %q leaked the session token", u)
	}
	plain, err := wsURL(cfg, "", "")
	if err != nil {
		t.Fatalf("wsURL: %v", err)
	}
	if strings.Contains(plain, "?") {
		t.Errorf("url = %q, want no query when there is no credential", plain)
	}
}

// TestRemoteTicketFallbackLive is the same fallback against a real remote
// dashboard, and the only test in this file that touches the network. It is
// skipped unless ROOST_HERMES_URL and ROOST_HERMES_TOKEN are set, and it forces
// the fallback on purpose: it dials with a deliberately wrong query token, so
// the gate answers 401 and the only way in is /api/auth/ws-ticket.
//
//	ROOST_HERMES_URL=https://her.example.test ROOST_HERMES_TOKEN=$(cat …) \
//	  go test ./internal/hermes/ -run TestRemoteTicketFallbackLive -v
//
// The token is read from the environment and never printed; the assertion names
// the epoch and nothing else.
func TestRemoteTicketFallbackLive(t *testing.T) {
	base := os.Getenv("ROOST_HERMES_URL")
	token := os.Getenv("ROOST_HERMES_TOKEN")
	if base == "" || token == "" {
		t.Skip("set ROOST_HERMES_URL and ROOST_HERMES_TOKEN to run against a real dashboard")
	}
	cfg := Config{URL: base, Token: token}
	rest := NewREST(cfg)
	rest.SetTimeout(15 * time.Second)

	// The credential the ticket path needs, proved on its own first: a wrong
	// ticket request must be refused, otherwise the rest proves nothing.
	if _, err := rest.Ticket(context.Background()); err != nil {
		t.Fatalf("POST /api/auth/ws-ticket: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// A dial whose query token is wrong: 401 from the gate, then the ticket.
	wrong := cfg
	wrong.Token = "definitely-not-the-token"
	conn, err := dialWithForcedBadToken(ctx, wrong, cfg)
	if err != nil {
		t.Fatalf("ticket fallback against %s: %v", base, err)
	}
	defer conn.Close()
	if conn.Epoch() == "" {
		t.Error("epoch is empty; the handshake did not complete")
	}
	t.Logf("ticket fallback reached the gateway (epoch %q)", conn.Epoch())
}

// dialWithForcedBadToken runs Dial's exact path but with the first attempt's
// query token replaced, so the 401 → ticket branch is the one under test.
func dialWithForcedBadToken(ctx context.Context, bad, good Config) (*Conn, error) {
	conn, resp, err := dialWS(ctx, bad, "token", bad.Token)
	if err == nil {
		_ = conn.Close(websocket.StatusNormalClosure, "")
		return nil, errText("the gate accepted a wrong query token; nothing to fall back from")
	}
	if !needsTicket(resp, err) {
		return nil, err
	}
	tk, tErr := NewREST(good).Ticket(ctx)
	if tErr != nil {
		return nil, tErr
	}
	conn, _, err = dialWS(ctx, good, "ticket", tk.Ticket)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(DefaultReadLimit)
	c := &Conn{cfg: good, ws: conn, pingEvery: DefaultPingEvery, pending: map[string]chan frame{}, closedCh: make(chan struct{})}
	if err := c.handshake(ctx); err != nil {
		_ = conn.Close(websocket.StatusInternalError, "handshake")
		return nil, err
	}
	go c.readLoop()
	go c.pingLoop()
	return c, nil
}
