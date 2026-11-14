package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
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
