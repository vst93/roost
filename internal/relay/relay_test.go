package relay

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRelayRequiresAuthAndProxiesRPC(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "herdr.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				line, err := bufio.NewReader(nc).ReadBytes('\n')
				if err != nil {
					return
				}
				var req map[string]any
				_ = json.Unmarshal(line, &req)
				_ = json.NewEncoder(nc).Encode(map[string]any{
					"id":     req["id"],
					"result": map[string]any{"echo": req["method"]},
				})
			}(c)
		}
	}()

	srv := NewServer(Config{
		Token:   "secret-token",
		Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: sock}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unauthenticated request must be rejected.
	resp, err := http.Get(ts.URL + "/v1/targets")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", resp.StatusCode)
	}

	// Authenticated RPC over DialRPCStream round-trips JSON-RPC lines.
	conn, err := DialRPCStream(context.Background(), ts.URL, "secret-token", "herdr-tui", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(`{"id":"1","method":"pane.list","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ID     string            `json:"id"`
		Result map[string]string `json:"result"`
	}
	if err := json.Unmarshal(line, &out); err != nil {
		t.Fatal(err)
	}
	if out.ID != "1" || out.Result["echo"] != "pane.list" {
		t.Fatalf("unexpected rpc response: %+v", out)
	}
}

func TestRelayBinaryStreamProxiesHerdrClientSocket(t *testing.T) {
	dir := t.TempDir()
	apiSocket := filepath.Join(dir, "herdr.sock")
	clientSocket := filepath.Join(dir, "herdr-client.sock")
	ln, err := net.Listen("unix", clientSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		msg := make([]byte, 4)
		if _, err := io.ReadFull(conn, msg); err != nil {
			return
		}
		_, _ = conn.Write([]byte("pong"))
	}()

	srv := NewServer(Config{Token: "secret-token", Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: apiSocket}}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := DialBinaryStream(ctx, ts.URL, "secret-token", "herdr-tui", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != "pong" {
		t.Fatalf("binary stream response = %q, want pong", got)
	}
}

func TestRelayRefusesStartWithoutToken(t *testing.T) {
	srv := NewServer(Config{ListenAddr: "127.0.0.1:0"})
	if err := srv.Start(context.Background()); err == nil {
		t.Fatal("expected error starting relay without token")
	}
}

// A tunnel whose peer stops answering must be closed, not waited on. The fake
// relay here accepts the upgrade and then never reads, so it never answers a
// ping — which is what a suspended host or a dropped NAT entry looks like from
// this side.
func TestRelayStreamEndsWhenThePeerStopsAnswering(t *testing.T) {
	prevInterval, prevTimeout := streamPingInterval, streamPingTimeout
	streamPingInterval, streamPingTimeout = 40*time.Millisecond, 40*time.Millisecond
	defer func() { streamPingInterval, streamPingTimeout = prevInterval, prevTimeout }()

	release := make(chan struct{})
	defer close(release)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		// Accepted, connected, and silent: no Read, so no pong.
		<-release
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := DialBinaryStream(ctx, ts.URL, "secret-token", "herdr-tui", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	done := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case <-done:
		// Any error is the point: the read returned instead of hanging.
	case <-time.After(5 * time.Second):
		t.Fatal("a silent peer kept the reader blocked; the keepalive never closed the stream")
	}
}

// The ping loop itself: a peer that answers keeps the stream, one that does not
// ends it.
func TestPingStreamClosesOnlyASilentPeer(t *testing.T) {
	prevInterval, prevTimeout := streamPingInterval, streamPingTimeout
	streamPingInterval, streamPingTimeout = 40*time.Millisecond, 40*time.Millisecond
	defer func() { streamPingInterval, streamPingTimeout = prevInterval, prevTimeout }()

	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		<-r.Context().Done()
	}))
	defer silent.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(silent.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	dead := make(chan struct{})
	pingStream(ctx, ws, streamPingInterval, streamPingTimeout, func() { close(dead) })
	select {
	case <-dead:
	case <-time.After(3 * time.Second):
		t.Fatal("a peer that never answers a ping was never reported dead")
	}
}

// A relay with several Hermes targets is explicit about which one a request
// reaches, and a target update takes effect without restarting the listener.
func TestRelayHermesTargetSelectionAndUpdate(t *testing.T) {
	backend := func(body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body + " " + r.URL.Path))
		}))
	}
	a, b := backend("A"), backend("B")
	defer a.Close()
	defer b.Close()
	srv := NewServer(Config{Token: "secret-token", Targets: []Target{
		{ID: "a", Kind: "hermes", Addr: a.URL},
		{ID: "b", Kind: "hermes", Addr: b.URL},
	}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	get := func(path string) (int, string) {
		req, err := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	if code, _ := get("/v1/hermes/api/sessions"); code != http.StatusConflict {
		t.Fatalf("ambiguous Hermes proxy status = %d, want 409", code)
	}
	if code, body := get("/v1/hermes-target/a/api/sessions"); code != http.StatusOK || body != "A /api/sessions" {
		t.Fatalf("target a = %d %q", code, body)
	}
	if code, body := get("/v1/hermes-target/b/api/sessions"); code != http.StatusOK || body != "B /api/sessions" {
		t.Fatalf("target b = %d %q", code, body)
	}
	srv.SetTargets([]Target{{ID: "b", Kind: "hermes", Addr: b.URL}})
	if code, body := get("/v1/hermes/api/sessions"); code != http.StatusOK || body != "B /api/sessions" {
		t.Fatalf("single target after update = %d %q", code, body)
	}
}

func TestRelayAcceptsTicketStreamAuthAndSingleUse(t *testing.T) {
	dir := t.TempDir()
	apiSocket := filepath.Join(dir, "herdr.sock")
	clientSocket := filepath.Join(dir, "herdr-client.sock")
	ln, err := net.Listen("unix", clientSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				msg := make([]byte, 4)
				if _, err := io.ReadFull(c, msg); err != nil {
					return
				}
				_, _ = c.Write([]byte("pong"))
			}(conn)
		}
	}()

	const relayToken = "ticket-test-token"
	srv := NewServer(Config{
		Token:   relayToken,
		Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: apiSocket}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Authorization scheme is case-insensitive and accepts extra spaces.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/targets", nil)
	req.Header.Set("Authorization", "bearer   "+relayToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("lowercase bearer status = %d, want 200", resp.StatusCode)
	}

	// Mint a ticket with the bearer token.
	ticketReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/ticket", nil)
	ticketReq.Header.Set("Authorization", "Bearer "+relayToken)
	ticketResp, err := http.DefaultClient.Do(ticketReq)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(ticketResp.Body)
	ticketResp.Body.Close()
	if ticketResp.StatusCode != http.StatusOK {
		t.Fatalf("ticket status = %d %s", ticketResp.StatusCode, data)
	}
	var minted struct {
		Ticket    string `json:"ticket"`
		ExpiresIn int    `json:"expires_in"`
	}
	if err := json.Unmarshal(data, &minted); err != nil || minted.Ticket == "" || minted.ExpiresIn <= 0 {
		t.Fatalf("ticket answer = %q (%v)", data, err)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/stream?target_id=herdr-tui&ticket=" + minted.Ticket
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("ticket websocket dial: %v", err)
	}
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, got, err := ws.Read(ctx)
	if err != nil || string(got) != "pong" {
		t.Fatalf("ticket stream = %q, %v; want pong", got, err)
	}
	_ = ws.Close(websocket.StatusNormalClosure, "")

	// The ticket is single-use.
	if _, _, err := websocket.Dial(ctx, wsURL, nil); err == nil {
		t.Fatal("a reused stream ticket was accepted")
	}
	if _, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/v1/stream?target_id=herdr-tui&ticket=wrong", nil); err == nil {
		t.Fatal("an invalid stream ticket was accepted")
	}

	// Ticket minting requires POST and authentication.
	getReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/ticket", nil)
	getReq.Header.Set("Authorization", "Bearer "+relayToken)
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	getResp.Body.Close()
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET ticket status = %d, want 405", getResp.StatusCode)
	}
	ticketResp2, err := http.Post(ts.URL+"/v1/ticket", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	ticketResp2.Body.Close()
	if ticketResp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated ticket status = %d, want 401", ticketResp2.StatusCode)
	}
}

func TestRelayRejectsSocketOverridesAndUnsafePayloads(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "herdr.sock")
	const relayToken = "rpc-guard-token"
	srv := NewServer(Config{
		Token: relayToken,
		Targets: []Target{
			{ID: "herdr-tui", Kind: "herdr-tui", Addr: sock},
			{ID: "hermes", Kind: "hermes", Addr: "http://127.0.0.1:9119"},
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	post := func(path, body string) int {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+relayToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}
	if code := post("/v1/rpc", `{"socket":"/tmp/any.sock","payload":{"jsonrpc":"2.0"}}`); code != http.StatusBadRequest {
		t.Fatalf("socket override status = %d, want 400", code)
	}
	if code := post("/v1/rpc", `{"target_id":"hermes","payload":{"jsonrpc":"2.0"}}`); code != http.StatusBadRequest {
		t.Fatalf("hermes rpc status = %d, want 400", code)
	}
	if code := post("/v1/rpc", `{"target_id":"herdr-tui","payload":{"a":`+"\n"+`"b"}}`); code != http.StatusBadRequest {
		t.Fatalf("multiline payload status = %d, want 400", code)
	}

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/stream?target_id=herdr-tui&socket=/tmp/any.sock", nil)
	req.Header.Set("Authorization", "Bearer "+relayToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("stream socket override status = %d, want 400", resp.StatusCode)
	}
}

func TestRelayHermesProxyInjectsBackendTokenAndHidesIt(t *testing.T) {
	const (
		relayToken   = "relay-only-token"
		backendToken = "backend-only-token"
	)
	var gotAuth, gotSession, gotAttack, gotOrigin string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotSession = r.Header.Get("X-Hermes-Session-Token")
		gotAttack = r.Header.Get("X-Attack")
		gotOrigin = r.Header.Get("Origin")
		_, _ = w.Write([]byte("ok " + r.URL.Path))
	}))
	defer backend.Close()
	srv := NewServer(Config{Token: relayToken, Targets: []Target{
		{ID: "h", Kind: "hermes", Addr: backend.URL, Token: backendToken},
	}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/hermes/api/sessions", nil)
	req.Header.Set("Authorization", "Bearer "+relayToken)
	req.Header.Set("X-Hermes-Session-Token", "attacker-token")
	req.Header.Set("X-Attack", "kept")
	req.Header.Set("Origin", ts.URL)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok /api/sessions" {
		t.Fatalf("proxy response = %d %q", resp.StatusCode, body)
	}
	if gotAuth != "" {
		t.Fatalf("backend received Authorization %q, want relay credential stripped", gotAuth)
	}
	if gotSession != backendToken {
		t.Fatalf("backend session token = %q, want injected target token", gotSession)
	}
	if gotAttack != "kept" {
		t.Fatalf("ordinary header was not forwarded: %q", gotAttack)
	}
	if !strings.HasPrefix(gotOrigin, backend.URL) {
		t.Fatalf("backend Origin = %q, want rewritten to target origin %q", gotOrigin, backend.URL)
	}

	// /v1/targets reveals endpoints but never the backend credential.
	targetsReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/targets", nil)
	targetsReq.Header.Set("Authorization", "Bearer "+relayToken)
	targetsResp, err := http.DefaultClient.Do(targetsReq)
	if err != nil {
		t.Fatal(err)
	}
	targetsBody, _ := io.ReadAll(targetsResp.Body)
	targetsResp.Body.Close()
	if strings.Contains(string(targetsBody), backendToken) || strings.Contains(string(targetsBody), `"token"`) {
		t.Fatalf("/v1/targets leaked backend token: %s", targetsBody)
	}
}

func TestRelayCORSAllowListAndPreflight(t *testing.T) {
	srv := NewServer(Config{
		Token:          "cors-token",
		AllowedOrigins: []string{"https://web.example.com"},
		Targets:        []Target{{ID: "h", Kind: "hermes", Addr: "http://127.0.0.1:9119"}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	preflight, _ := http.NewRequest(http.MethodOptions, ts.URL+"/v1/rpc", nil)
	preflight.Header.Set("Origin", "https://web.example.com")
	preflight.Header.Set("Access-Control-Request-Method", "POST")
	preflight.Header.Set("Access-Control-Request-Headers", "authorization, content-type")
	resp, err := http.DefaultClient.Do(preflight)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("allowed preflight status = %d, want 204", resp.StatusCode)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "https://web.example.com" {
		t.Fatalf("allow-origin = %q", resp.Header.Get("Access-Control-Allow-Origin"))
	}
	if !strings.Contains(resp.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("allow-headers = %q", resp.Header.Get("Access-Control-Allow-Headers"))
	}

	authReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/targets", nil)
	authReq.Header.Set("Authorization", "Bearer cors-token")
	authReq.Header.Set("Origin", "https://web.example.com")
	authResp, err := http.DefaultClient.Do(authReq)
	if err != nil {
		t.Fatal(err)
	}
	authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK || authResp.Header.Get("Access-Control-Allow-Origin") != "https://web.example.com" {
		t.Fatalf("allowed CORS GET = %d, origin %q", authResp.StatusCode, authResp.Header.Get("Access-Control-Allow-Origin"))
	}

	evilReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/targets", nil)
	evilReq.Header.Set("Authorization", "Bearer cors-token")
	evilReq.Header.Set("Origin", "https://evil.example")
	evilResp, err := http.DefaultClient.Do(evilReq)
	if err != nil {
		t.Fatal(err)
	}
	evilResp.Body.Close()
	if evilResp.StatusCode != http.StatusForbidden {
		t.Fatalf("disallowed origin status = %d, want 403", evilResp.StatusCode)
	}
	if _, _, err := normalizeOrigins([]string{"*", "https://web.example.com"}); err == nil {
		t.Fatal("mixing * with explicit origins must fail")
	}
	if _, err := canonicalOrigin("https://web.example.com/path"); err == nil {
		t.Fatal("an origin with a path must fail")
	}
}

func TestRelayUnixSocketStartCloseAndValidation(t *testing.T) {
	ctx := context.Background()
	if err := ValidateConfig(Config{Token: "t"}); err == nil {
		t.Fatal("missing listen addr and socket must fail validation")
	}
	if err := ValidateConfig(Config{Token: "t", ListenAddr: "127.0.0.1:0", TLSKeyFile: "k"}); err == nil {
		t.Fatal("TLS key without certificate must fail validation")
	}
	if err := ValidateConfig(Config{Token: "t", ListenAddr: "127.0.0.1:0", Targets: []Target{{ID: "x", Kind: "bogus", Addr: "x"}}}); err == nil {
		t.Fatal("unknown target kind must fail validation")
	}
	if err := ValidateConfig(Config{Token: "t", ListenAddr: "127.0.0.1:0", Targets: []Target{{ID: "h", Kind: "hermes", Addr: "ftp://x"}}}); err == nil {
		t.Fatal("non-http hermes target must fail validation")
	}
	srv := NewServer(Config{Token: "t", ListenAddr: "127.0.0.1:0", TLSCertFile: filepath.Join(t.TempDir(), "missing.pem"), TLSKeyFile: filepath.Join(t.TempDir(), "missing.key")})
	if err := srv.Start(ctx); err == nil {
		t.Fatal("Start must fail on a missing TLS certificate")
	}

	dir := t.TempDir()
	sock := filepath.Join(dir, "relay.sock")
	srv = NewServer(Config{Token: "unix-token", SocketPath: sock, Version: "9.9.9"})
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("unix Start: %v", err)
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", sock)
		},
	}
	client := &http.Client{Transport: tr, Timeout: 3 * time.Second}
	defer tr.CloseIdleConnections()
	resp, err := client.Get("http://relay.local/health")
	if err != nil {
		t.Fatalf("unix health: %v", err)
	}
	var health map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&health)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || health["version"] != "9.9.9" || health["ok"] != true {
		t.Fatalf("unix health = %d %+v", resp.StatusCode, health)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket still exists after Close: %v", err)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestRelayHermesProxyAcceptsRelayTicketAndStripsIt(t *testing.T) {
	var gotQuery string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte("ok"))
	}))
	defer backend.Close()
	const relayToken = "hermes-ticket-token"
	srv := NewServer(Config{
		Token:   relayToken,
		Targets: []Target{{ID: "h", Kind: "hermes", Addr: backend.URL, Token: "backend"}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	mint := func() string {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/ticket", nil)
		req.Header.Set("Authorization", "Bearer "+relayToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct {
			Ticket string `json:"ticket"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Ticket == "" {
			t.Fatalf("ticket mint = %d %+v (%v)", resp.StatusCode, out, err)
		}
		return out.Ticket
	}
	ticket := mint()
	resp, err := http.Get(ts.URL + "/v1/hermes/api/sessions?keep=1&relay_ticket=" + ticket)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("proxy with relay_ticket status = %d, want 200", resp.StatusCode)
	}
	if gotQuery != "keep=1" {
		t.Fatalf("backend query = %q, want relay_ticket stripped", gotQuery)
	}
	// Same ticket cannot authenticate a second request.
	resp2, err := http.Get(ts.URL + "/v1/hermes/api/sessions?relay_ticket=" + ticket)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("reused relay_ticket status = %d, want 401", resp2.StatusCode)
	}
}

func TestRelayProxiesHermesWebSocketWithRelayTicket(t *testing.T) {
	const backendToken = "ws-backend-token"
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ws" || r.URL.Query().Get("ticket") != "hermes-ticket" ||
			r.Header.Get("X-Hermes-Session-Token") != backendToken {
			http.Error(w, "backend auth failed path="+r.URL.Path+" q="+r.URL.RawQuery, http.StatusForbidden)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		for {
			typ, data, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			if err := ws.Write(r.Context(), typ, append([]byte("echo:"), data...)); err != nil {
				return
			}
		}
	}))
	defer backend.Close()
	const relayToken = "ws-relay-token"
	srv := NewServer(Config{
		Token:   relayToken,
		Targets: []Target{{ID: "h", Kind: "hermes", Addr: backend.URL, Token: backendToken}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ticketReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/ticket", nil)
	ticketReq.Header.Set("Authorization", "Bearer "+relayToken)
	ticketResp, err := http.DefaultClient.Do(ticketReq)
	if err != nil {
		t.Fatal(err)
	}
	var minted struct {
		Ticket string `json:"ticket"`
	}
	_ = json.NewDecoder(ticketResp.Body).Decode(&minted)
	ticketResp.Body.Close()
	if minted.Ticket == "" {
		t.Fatal("no relay ticket minted")
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/hermes/api/ws?ticket=hermes-ticket&relay_ticket=" + minted.Ticket
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("proxied hermes websocket: %v", err)
	}
	defer ws.CloseNow()
	if err := ws.Write(ctx, websocket.MessageText, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	_, got, err := ws.Read(ctx)
	if err != nil || string(got) != "echo:hello" {
		t.Fatalf("proxied hermes websocket reply = %q, %v", got, err)
	}
}

// Relay RPC and stream connections to the same endpoint share one HTTP
// transport, so repeated herdr calls reuse keep-alive connections instead of
// paying a TCP/TLS handshake per request.
func TestRelayHTTPClientSharesTransportPerEndpoint(t *testing.T) {
	c1, base1, err := RelayHTTPClient("https://relay.example.test:9443/", "token-a")
	if err != nil {
		t.Fatal(err)
	}
	c2, base2, err := RelayHTTPClient("https://relay.example.test:9443", "token-b")
	if err != nil {
		t.Fatal(err)
	}
	if base1 != base2 {
		t.Fatalf("bases differ: %q and %q", base1, base2)
	}
	if c1.Transport == nil || c1.Transport != c2.Transport {
		t.Fatal("two clients for the same relay endpoint did not share a transport")
	}
}

// A relay-http remote source can read the tail of a session file on the relay
// host, so its herdr panes recognise model and context like SSH sources do.
func TestRelayFileTailReturnsLastBytesAndRequiresAuth(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	content := []byte("0123456789abcdefghij")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(Config{
		Token:   "secret-token",
		Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: filepath.Join(dir, "herdr.sock")}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/v1/file-tail?target_id=herdr-tui&path=" + path + "&max=8")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var tail strings.Builder
	size, mod, err := FetchRelayFileTail(ctx, ts.URL, "secret-token", "herdr-tui", path, 8, &tail)
	if err != nil {
		t.Fatalf("relay tail fetch: %v", err)
	}
	if size != int64(len(content)) || mod == 0 || tail.String() != "cdefghij" {
		t.Fatalf("tail = size %d mod %d body %q", size, mod, tail.String())
	}
	var missing strings.Builder
	if _, _, err := FetchRelayFileTail(ctx, ts.URL, "secret-token", "herdr-tui", filepath.Join(dir, "absent.jsonl"), 8, &missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file error = %v, want os.ErrNotExist", err)
	}
}

// A relay-http herdr pane mirrors the agent's own session file, not just the
// terminal screen: the whole transcript is streamed, later reads resume from
// the copied prefix, and a rewritten file is detected by the prefix digest.
func TestRelayFileStreamsAndResumesSessionTranscript(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	content := []byte("{\"type\":\"session\"}\n{\"type\":\"message\"}\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(Config{
		Token:   "secret-token",
		Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: filepath.Join(dir, "herdr.sock")}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/v1/file?target_id=herdr-tui&path=" + path)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var whole strings.Builder
	size, mod, prefix, err := FetchRelayFile(ctx, ts.URL, "secret-token", "herdr-tui", path, 0, "", &whole)
	if err != nil {
		t.Fatalf("relay file fetch: %v", err)
	}
	if size != int64(len(content)) || mod == 0 || prefix != "-" || whole.String() != string(content) {
		t.Fatalf("file = size %d mod %d prefix %q body %q", size, mod, prefix, whole.String())
	}

	const split = 18
	sum := sha256.Sum256(content[:split])
	prefixHex := hex.EncodeToString(sum[:])
	var rest strings.Builder
	size2, mod2, fetchedPrefix, err := FetchRelayFileKnown(ctx, ts.URL, "secret-token", "herdr-tui", path, split, prefixHex, mod, &rest)
	if err != nil {
		t.Fatalf("resumed fetch: %v", err)
	}
	if size2 != int64(len(content)) || mod2 != mod || fetchedPrefix != prefixHex || rest.String() != string(content[split:]) {
		t.Fatalf("resume = size %d mod %d prefix %q body %q", size2, mod2, fetchedPrefix, rest.String())
	}

	var empty strings.Builder
	_, _, samePrefix, err := FetchRelayFileKnown(ctx, ts.URL, "secret-token", "herdr-tui", path, int64(len(content)), prefixHex, mod, &empty)
	if err != nil || samePrefix != prefixHex || empty.Len() != 0 {
		t.Fatalf("unchanged resume = prefix %q body %q err %v", samePrefix, empty.String(), err)
	}

	if err := os.WriteFile(path, []byte("rewritten contents, same length!!"), 0o600); err != nil {
		t.Fatal(err)
	}
	var changed strings.Builder
	_, _, rewrittenPrefix, err := FetchRelayFile(ctx, ts.URL, "secret-token", "herdr-tui", path, split, prefixHex, &changed)
	if err != nil {
		t.Fatalf("rewritten fetch: %v", err)
	}
	sum2 := sha256.Sum256([]byte("rewritten contents, same length!!")[:split])
	if rewrittenPrefix != hex.EncodeToString(sum2[:]) {
		t.Fatalf("rewritten prefix = %q, want %q", rewrittenPrefix, hex.EncodeToString(sum2[:]))
	}
	if !strings.HasSuffix(changed.String(), string([]byte("rewritten contents, same length!!")[split:])) {
		t.Fatalf("rewritten body = %q", changed.String())
	}

	var missing strings.Builder
	if _, _, _, err := FetchRelayFile(ctx, ts.URL, "secret-token", "herdr-tui", filepath.Join(dir, "absent.jsonl"), 0, "", &missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file error = %v, want os.ErrNotExist", err)
	}
}

func TestRelayServerHooksExposeStatusAndUpdate(t *testing.T) {
	var statusCalls, updateCalls int
	srv := NewServer(Config{
		Token: "secret-token",
		ServerStatus: func() any {
			statusCalls++
			return map[string]any{"version": "1.2.3", "os": "linux"}
		},
		ServerUpdate: func(_ context.Context, version string) (string, bool, error) {
			updateCalls++
			if version == "bad" {
				return "", false, errors.New("no such release")
			}
			if version == "same" {
				return "1.2.3", false, nil
			}
			return "1.2.4", true, nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	do := func(method, path, token, body string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp, data
	}

	if resp, _ := do(http.MethodGet, "/v1/server/status", "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", resp.StatusCode)
	}
	if resp, _ := do(http.MethodPost, "/v1/server/update", "", "{}"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated update = %d, want 401", resp.StatusCode)
	}

	resp, data := do(http.MethodGet, "/v1/server/status", "secret-token", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), `"version":"1.2.3"`) {
		t.Fatalf("status = %d %s", resp.StatusCode, data)
	}
	if statusCalls != 1 {
		t.Fatalf("status hook calls = %d, want 1", statusCalls)
	}
	if resp, _ := do(http.MethodPost, "/v1/server/status", "secret-token", ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", resp.StatusCode)
	}

	resp, data = do(http.MethodPost, "/v1/server/update", "secret-token", `{"version":"1.2.4"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), `"restarting":true`) || !strings.Contains(string(data), `"version":"1.2.4"`) {
		t.Fatalf("update = %d %s", resp.StatusCode, data)
	}
	if updateCalls != 1 {
		t.Fatalf("update hook calls = %d, want 1", updateCalls)
	}
	// An empty body asks for the latest release.
	if resp, _ := do(http.MethodPost, "/v1/server/update", "secret-token", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("empty-body update = %d", resp.StatusCode)
	}
	if updateCalls != 2 {
		t.Fatalf("update hook calls = %d, want 2", updateCalls)
	}
	if resp, _ := do(http.MethodPost, "/v1/server/update", "secret-token", "not json"); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed body = %d, want 400", resp.StatusCode)
	}
	resp, data = do(http.MethodPost, "/v1/server/update", "secret-token", `{"version":"same"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), `"restarting":false`) {
		t.Fatalf("already-current update = %d %s", resp.StatusCode, data)
	}
	resp, data = do(http.MethodPost, "/v1/server/update", "secret-token", `{"version":"bad"}`)
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(data), "no such release") {
		t.Fatalf("failed update = %d %s", resp.StatusCode, data)
	}

	// The desktop app's built-in relay leaves the hooks nil: both endpoints say so.
	plain := NewServer(Config{Token: "secret-token"})
	pts := httptest.NewServer(plain.Handler())
	defer pts.Close()
	req, _ := http.NewRequest(http.MethodGet, pts.URL+"/v1/server/status", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	r1, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r1.Body.Close()
	if r1.StatusCode != http.StatusNotImplemented {
		t.Fatalf("built-in relay status = %d, want 501", r1.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodPost, pts.URL+"/v1/server/update", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer secret-token")
	r2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != http.StatusNotImplemented {
		t.Fatalf("built-in relay update = %d, want 501", r2.StatusCode)
	}
}

func TestTasksHookRequiresAuth(t *testing.T) {
	var hits int
	hook := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `"}`))
	})
	srv := NewServer(Config{Token: "secret-token", Tasks: hook})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/v1/capabilities")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || hits != 0 {
		t.Fatalf("unauthenticated status = %d hits = %d, want 401 and no hook call", resp.StatusCode, hits)
	}

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/capabilities", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || hits != 1 || !strings.Contains(string(body), `"/capabilities"`) {
		t.Fatalf("authenticated status = %d hits = %d body = %s", resp.StatusCode, hits, body)
	}
}

func TestTasksHookMountsAgentRoutes(t *testing.T) {
	hook := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `"}`))
	})
	srv := NewServer(Config{Token: "secret-token", Tasks: hook})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	for _, want := range []string{"/task-agents", "/task-agents/ag_1", "/task-spaces/models", "/task-host", "/task-runtime", "/inbox", "/inbox/ack", "/inbox/ack-all"} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1"+strings.TrimSuffix(want, "/ag_1"), nil)
		if want == "/task-agents/ag_1" {
			req, _ = http.NewRequest(http.MethodGet, ts.URL+"/v1/task-agents/ag_1", nil)
		}
		req.Header.Set("Authorization", "Bearer secret-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"path":"`+want+`"`) {
			t.Fatalf("%s: status = %d body = %s", want, resp.StatusCode, body)
		}
	}
}
