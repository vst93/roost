package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent/codex"
	hermesagent "github.com/vst93/roost/internal/agent/hermes"
	hermesapi "github.com/vst93/roost/internal/hermes"
)

// captureStdout runs fn with os.Stdout redirected, and returns what it printed.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	orig := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	runErr := fn()
	w.Close()
	out := <-done
	return out, runErr
}

// closedPort returns an address nothing is listening on.
func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return "http://" + addr
}

// TestConnectUnreachableExitsNonZero is the M7-H1 onboarding contract: no
// service → an error (so main exits 1) whose text carries the one copyable
// command. There is no read-only fallback to fall into.
func TestConnectUnreachableExitsNonZero(t *testing.T) {
	url := closedPort(t)
	out, err := captureStdout(t, func() error {
		return run([]string{"connect", "--agent", "hermes",
			"--hermes-url", url, "--hermes-token", "roost-test"})
	})
	if err == nil {
		t.Fatal("connect to a closed port returned no error (exit code would be 0)")
	}
	msg := err.Error()
	for _, want := range []string{"hermes serve", "HERMES_DASHBOARD_SESSION_TOKEN", "--skip-build"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not mention %q", msg, want)
		}
	}
	if !strings.Contains(msg, url) {
		t.Errorf("error %q does not name the endpoint it tried", msg)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("stdout = %q, want nothing on a failed connect", out)
	}
}

// TestConnectReportsHealthAndCount is the happy path: the three answers a person
// wants before trusting the connection (is it up, does it want a token, how many
// sessions).
func TestConnectReportsHealthAndCount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/health":
			_, _ = w.Write([]byte(`{"ok":true,"version":"0.23.1","auth_required":true}`))
		case "/api/sessions":
			if r.Header.Get("X-Hermes-Session-Token") != "roost-test" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"detail":"invalid session token"}`))
				return
			}
			_, _ = w.Write([]byte(`{"sessions":[{"id":"s1","source":"gui"}],"total":194}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	out, err := captureStdout(t, func() error {
		return run([]string{"connect", "--agent", "hermes", "--json",
			"--hermes-url", srv.URL, "--hermes-token", "roost-test"})
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	var got struct {
		OK           bool   `json:"ok"`
		URL          string `json:"url"`
		AuthRequired bool   `json:"auth_required"`
		Sessions     int    `json:"sessions"`
		Version      string `json:"version"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output %q is not JSON: %v", out, err)
	}
	if !got.OK || !got.AuthRequired || got.Sessions != 194 || got.Version != "0.23.1" {
		t.Errorf("connect reported %+v", got)
	}
	if got.URL != srv.URL {
		t.Errorf("url = %q, want %q", got.URL, srv.URL)
	}
}

// TestConnectRefusedTokenSaysSo: a 401 is "your token is wrong", which is a
// different instruction from "start the service".
func TestConnectRefusedTokenSaysSo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/health":
			_, _ = w.Write([]byte(`{"ok":true,"version":"0.23.1","auth_required":true}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"invalid session token"}`))
		}
	}))
	defer srv.Close()

	_, err := captureStdout(t, func() error {
		return run([]string{"connect", "--agent", "hermes",
			"--hermes-url", srv.URL, "--hermes-token", "wrong"})
	})
	if err == nil {
		t.Fatal("connect with a refused token returned no error")
	}
	if !strings.Contains(err.Error(), "token was refused") {
		t.Errorf("error = %v, want it to name the token as the problem", err)
	}
}

// TestSearchSourceFlag: the CLI passes --source down to the adapter and the
// JSON it prints carries each hit's source, so a filtered list is auditable
// from the terminal instead of silently shorter.
func TestSearchSourceFlag(t *testing.T) {
	var sawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions/search" {
			http.NotFound(w, r)
			return
		}
		sawQuery = r.URL.Query().Get("q")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[
			{"session_id":"cli-1","id":"cli-1","snippet":"…roost…","role":"user","source":"cli"},
			{"session_id":"fs-1","id":"fs-1","snippet":"…roost…","role":"user","source":"feishu"}
		]}`))
	}))
	defer srv.Close()

	out, err := captureStdout(t, func() error {
		return cmdSearch(context.Background(), []string{
			"--q", "roost", "--source", "feishu",
			"--hermes-url", srv.URL, "--json",
		})
	})
	if err != nil {
		t.Fatalf("cmdSearch: %v", err)
	}
	if sawQuery != "roost" {
		t.Errorf("service saw q=%q, want roost", sawQuery)
	}
	var hits []struct {
		SessionID string `json:"session_id"`
		Source    string `json:"source"`
	}
	if err := json.Unmarshal([]byte(out), &hits); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if len(hits) != 1 || hits[0].SessionID != "fs-1" || hits[0].Source != "feishu" {
		t.Fatalf("hits = %+v, want only the feishu row", hits)
	}

	// Without the flag both rows come back and each still names its source.
	out, err = captureStdout(t, func() error {
		return cmdSearch(context.Background(), []string{
			"--q", "roost", "--hermes-url", srv.URL, "--json",
		})
	})
	if err != nil {
		t.Fatalf("cmdSearch (unfiltered): %v", err)
	}
	hits = nil
	if err := json.Unmarshal([]byte(out), &hits); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if len(hits) != 2 {
		t.Fatalf("hits = %+v, want both rows", hits)
	}
}

// TestTokenRotateCLI is the M15-H6 operator path: `roostd token rotate` posts to
// the hub with the current bearer token and prints the new one as JSON, so a
// script can read it with jq -r .token.
func TestTokenRotateCLI(t *testing.T) {
	const current = "old-token"
	var sawMethod, sawPath, sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawMethod, sawPath, sawAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"` + strings.Repeat("ab", 32) + `",
			"previous_valid_until":"2026-11-15T12:05:00Z","grace_seconds":300,"persisted":true}`))
	}))
	defer srv.Close()

	out, err := captureStdout(t, func() error {
		return run([]string{"token", "rotate", "--hub", srv.URL, "--token", current})
	})
	if err != nil {
		t.Fatalf("token rotate: %v", err)
	}
	if sawMethod != http.MethodPost || sawPath != "/api/v1/token/rotate" {
		t.Errorf("hub saw %s %s, want POST /api/v1/token/rotate", sawMethod, sawPath)
	}
	if sawAuth != "Bearer "+current {
		t.Errorf("Authorization = %q, want the current token", sawAuth)
	}
	var rot struct {
		Token              string `json:"token"`
		PreviousValidUntil string `json:"previous_valid_until"`
		Persisted          bool   `json:"persisted"`
	}
	if err := json.Unmarshal([]byte(out), &rot); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if len(rot.Token) != 64 || !rot.Persisted || rot.PreviousValidUntil == "" {
		t.Fatalf("rotation = %+v, want a 64-char persisted token with a grace window", rot)
	}

	// A hub that refuses the rotation must fail the command (exit 1), with the
	// hub's own words rather than a generic message.
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"rotation requires the current token"}}`))
	}))
	defer denied.Close()
	_, err = captureStdout(t, func() error {
		return run([]string{"token", "rotate", "--hub", denied.URL, "--token", "stale"})
	})
	if err == nil || !strings.Contains(err.Error(), "current token") {
		t.Fatalf("err = %v, want the hub's refusal text", err)
	}

	// `token` with no action, and `token --hub`, are usage errors, not silence.
	if err := run([]string{"token"}); err == nil || !strings.Contains(err.Error(), "rotate") {
		t.Errorf("bare token err = %v, want it to name the actions", err)
	}
}

// TestServeAgentFlagIsRepeatable covers the flag shape of M19-H10: one hub can
// serve several adapters, written either as repeated flags or one comma list.
func TestServeAgentFlagIsRepeatable(t *testing.T) {
	var m multiAgent
	for _, v := range []string{"hermes,herdr", "codex"} {
		if err := m.Set(v); err != nil {
			t.Fatalf("Set(%q): %v", v, err)
		}
	}
	want := []string{"hermes", "herdr", "codex"}
	if len(m) != len(want) {
		t.Fatalf("agents = %v, want %v", []string(m), want)
	}
	for i, name := range want {
		if m[i] != name {
			t.Fatalf("agents = %v, want %v", []string(m), want)
		}
	}
	if err := m.Set(" , "); err == nil {
		t.Error("an empty agent name was accepted")
	}
	if got := m.String(); got != "hermes,herdr,codex" {
		t.Errorf("String() = %q", got)
	}
}

func TestServeRefusesDuplicateAgent(t *testing.T) {
	// Two surfaces with one name would make /api/v1/agents/{name} ambiguous, so
	// the command refuses before opening anything.
	err := run([]string{"serve", "--agent", "codex", "--token", "t",
		"--agent", "codex", "--listen", "127.0.0.1:0"})
	if err == nil || !strings.Contains(err.Error(), "given twice") {
		t.Fatalf("err = %v, want a duplicate-agent refusal", err)
	}
}

// TestVersionIsAnswerable: a downloaded binary has to say which build it is,
// because scripts/dist.sh stamps version with -X main.version and /healthz, the
// serve banner and `roostd version` must all agree on it.
func TestVersionIsAnswerable(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		out, err := captureStdout(t, func() error { return run([]string{arg}) })
		if err != nil {
			t.Fatalf("run(%q): %v", arg, err)
		}
		want := "roostd " + version + "\n"
		if out != want {
			t.Errorf("run(%q) printed %q, want %q", arg, out, want)
		}
	}
}

// TestVersionIsStampedAtLinkTime holds the release path: the variable must not
// be a const, or -X main.version would silently do nothing and every shipped
// binary would report the source's dev string.
func TestVersionIsStampedAtLinkTime(t *testing.T) {
	before := version
	version = "9.9.9-stamped"
	defer func() { version = before }()
	out, err := captureStdout(t, func() error { return run([]string{"version"}) })
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out, "9.9.9-stamped") {
		t.Fatalf("version is not overridable at build time: %q", out)
	}
}

// TestServedBackendWiresTheCredentialHint is the wiring half of M30-H13: the
// hub can only forward an agent's explanation of a refused credential if
// `serve` handed it the value that can produce one. Hermes can (it reads the
// service's public /api/status); codex and claude have no credential of their
// own to explain, so their backend stays without it and their 502s keep the
// envelope they had.
func TestServedBackendWiresTheCredentialHint(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ha, err := hermesagent.Open(hermesapi.Config{URL: "http://127.0.0.1:9120"})
	if err != nil {
		t.Fatalf("hermes.Open: %v", err)
	}
	hb, _ := servedBackend(ctx, ha)
	if hb.AuthHinter == nil {
		t.Fatal("serve did not wire the hermes adapter's hint: a browser would read the bare 401")
	}

	ca, err := codex.Open(t.TempDir())
	if err != nil {
		t.Fatalf("codex.Open: %v", err)
	}
	hbc, _ := servedBackend(ctx, ca)
	if hbc.AuthHinter != nil {
		t.Errorf("codex was given a credential hinter (%T); it has no credential to explain", hbc.AuthHinter)
	}
}
