package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoostdVersionAndErrors(t *testing.T) {
	t.Setenv("ROOST_RELAY_TOKEN", "")
	var out, errOut bytes.Buffer
	if code := run([]string{"version"}, &out, &errOut); code != 0 || strings.TrimSpace(out.String()) != "roostd "+version {
		t.Fatalf("version exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := run([]string{"serve", "version"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), version) {
		t.Fatalf("serve version exit=%d out=%q", code, out.String())
	}
	out.Reset()
	if code := run([]string{"-version"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), version) {
		t.Fatalf("-version exit=%d out=%q", code, out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-h"}, &out, &errOut); code != 0 || !strings.Contains(errOut.String(), "Usage: roostd") {
		t.Fatalf("-h exit=%d err=%q", code, errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"-no-such-flag"}, &out, &errOut); code != 2 {
		t.Fatalf("unknown flag exit=%d, want 2", code)
	}
	errOut.Reset()
	if code := run([]string{"-listen", "", "-socket", ""}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "without -token") {
		t.Fatalf("missing token exit=%d err=%q", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-gen-token", "-listen", "", "-socket", ""}, &out, &errOut); code != 1 ||
		!strings.Contains(out.String(), "ROOST_RELAY_TOKEN=") || !strings.Contains(errOut.String(), "no listen address") {
		t.Fatalf("gen-token without listener exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"-token", "t", "-listen", "127.0.0.1:0", "-hermes", "ftp://bad"}, &out, &errOut); code != 1 ||
		!strings.Contains(errOut.String(), "http(s) URL") {
		t.Fatalf("invalid hermes flag exit=%d err=%q", code, errOut.String())
	}
}

func TestRoostdStatusReportsRunningRelay(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"service":"roost-relay","version":"9.9.9"}`)
	}))
	defer srv.Close()

	var out, errOut bytes.Buffer
	addr := strings.TrimPrefix(srv.URL, "http://")
	if code := run([]string{"status", "-listen", addr}, &out, &errOut); code != 0 {
		t.Fatalf("status exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if got, want := strings.TrimSpace(out.String()), "roostd 9.9.9 running at "+srv.URL; got != want {
		t.Fatalf("status output = %q, want %q", got, want)
	}

	// A full URL is accepted as well and must not double the scheme.
	out.Reset()
	if code := run([]string{"status", "-listen", srv.URL}, &out, &errOut); code != 0 {
		t.Fatalf("status by URL exit=%d err=%q", code, errOut.String())
	}
	if got, want := strings.TrimSpace(out.String()), "roostd 9.9.9 running at "+srv.URL; got != want {
		t.Fatalf("status by URL output = %q, want %q", got, want)
	}
}

func TestRoostdStatusFailsWhenNoRelayAnswers(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	var out, errOut bytes.Buffer
	if code := run([]string{"status", "-listen", addr}, &out, &errOut); code != 1 {
		t.Fatalf("status on closed port exit=%d, want 1; err=%q", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "not running at http://"+addr) {
		t.Fatalf("status err = %q", errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"status", "-listen", "::not-an-address"}, &out, &errOut); code != 2 {
		t.Fatalf("invalid address exit=%d, want 2", code)
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"status", "extra"}, &out, &errOut); code != 2 {
		t.Fatalf("status with positional arg exit=%d, want 2", code)
	}
}

func TestRoostdStatusRejectsSomethingElseOnThePort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true,"service":"another-service"}`)
	}))
	defer srv.Close()

	var out, errOut bytes.Buffer
	if code := run([]string{"status", "-listen", strings.TrimPrefix(srv.URL, "http://")}, &out, &errOut); code != 1 {
		t.Fatalf("non-relay status exit=%d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "is not a roost relay") {
		t.Fatalf("non-relay err = %q", errOut.String())
	}
}

func TestRoostdStatusProbesUnixSocket(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "relay.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true,"service":"roost-relay","version":"1.2.3"}`)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	var out, errOut bytes.Buffer
	if code := run([]string{"status", "-socket", sock}, &out, &errOut); code != 0 {
		t.Fatalf("socket status exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if got, want := strings.TrimSpace(out.String()), "roostd 1.2.3 running at unix://"+sock; got != want {
		t.Fatalf("socket status output = %q, want %q", got, want)
	}
}

func TestRoostdParseServerFlags(t *testing.T) {
	env := map[string]string{
		"ROOST_RELAY_TOKEN":  "env-relay-token",
		"ROOST_HERMES_TOKEN": "env-hermes-token",
	}
	opts, err := parseFlags([]string{
		"serve",
		"-listen", "127.0.0.1:9443",
		"-socket", "/tmp/roostd.sock",
		"-hermes", "http://127.0.0.1:9119",
		"-herdr-tui", "/tmp/herdr.sock",
		"-herdr-tui-client", "/tmp/herdr-client.sock",
		"-herdr-core", "/tmp/herdr-core.sock",
		"-herdr-core-client", "/tmp/herdr-core-client.sock",
		"-tls-cert", "/tmp/cert.pem",
		"-tls-key", "/tmp/key.pem",
		"-allow-origin", "https://web.example.com,http://localhost:5173",
		"-allow-origin", "https://second.example.com",
	}, &bytes.Buffer{}, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	cfg := opts.cfg
	if cfg.Token != "env-relay-token" || cfg.ListenAddr != "127.0.0.1:9443" || cfg.SocketPath != "/tmp/roostd.sock" ||
		cfg.TLSCertFile != "/tmp/cert.pem" || cfg.TLSKeyFile != "/tmp/key.pem" || cfg.Version != version {
		t.Fatalf("config = %+v", cfg)
	}
	if got := strings.Join(cfg.AllowedOrigins, "|"); got != "https://web.example.com,http://localhost:5173|https://second.example.com" {
		t.Fatalf("origins = %q", got)
	}
	if len(cfg.Targets) != 3 {
		t.Fatalf("targets = %+v", cfg.Targets)
	}
	if cfg.Targets[0].ID != "hermes" || cfg.Targets[0].Token != "env-hermes-token" ||
		cfg.Targets[1].ID != "herdr-tui" || cfg.Targets[1].ClientAddr != "/tmp/herdr-client.sock" ||
		cfg.Targets[2].ID != "herdr-core" || cfg.Targets[2].ClientAddr != "/tmp/herdr-core-client.sock" {
		t.Fatalf("targets = %+v", cfg.Targets)
	}

	opts, err = parseFlags([]string{
		"-gen-token",
		"-listen", "127.0.0.1:0",
		"-hermes", "",
		"-herdr-tui", "",
		"-herdr-core", "",
		"-token", "",
	}, &bytes.Buffer{}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if !opts.genToken || opts.cfg.Token != "" || len(opts.cfg.Targets) != 0 {
		t.Fatalf("gen-token parse = %+v", opts)
	}

	if _, err := parseFlags([]string{"-token", "t", "leftover"}, &bytes.Buffer{}, func(string) string { return "" }); err == nil {
		t.Fatal("positional argument after flags must fail")
	}
}
