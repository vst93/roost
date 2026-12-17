package main

import (
	"bytes"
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
