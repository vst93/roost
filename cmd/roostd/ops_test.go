package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/relay"
)

func TestConfigFileSuppliesDefaultsAndFlagsOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "roostd.json")
	content := `{
  "listen": "0.0.0.0:9443",
  "token": "file-token",
  "hermes": "http://127.0.0.1:9119",
  "hermes_token": "file-hermes",
  "herdr_tui": "/tmp/herdr.sock",
  "herdr_core": "",
  "allow_origins": ["https://web.example.com"]
}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, err := parseFlags([]string{"serve", "-config", path}, &bytes.Buffer{}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	cfg := opts.cfg
	if cfg.ListenAddr != "0.0.0.0:9443" || cfg.Token != "file-token" || opts.configPath != path {
		t.Fatalf("config not applied: %+v path=%q", cfg, opts.configPath)
	}
	if len(cfg.Targets) != 2 || cfg.Targets[0].Addr != "http://127.0.0.1:9119" || cfg.Targets[0].Token != "file-hermes" ||
		cfg.Targets[1].Addr != "/tmp/herdr.sock" {
		t.Fatalf("targets = %+v", cfg.Targets)
	}
	if len(cfg.AllowedOrigins) != 1 || cfg.AllowedOrigins[0] != "https://web.example.com" {
		t.Fatalf("origins = %v", cfg.AllowedOrigins)
	}

	// Explicit flags win over the file, and -config=value is accepted too.
	opts, err = parseFlags([]string{"serve", "-config=" + path, "-listen", "127.0.0.1:9999", "-token", "flag-token", "-allow-origin", "http://localhost:5173"}, &bytes.Buffer{}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if opts.cfg.ListenAddr != "127.0.0.1:9999" || opts.cfg.Token != "flag-token" ||
		len(opts.cfg.AllowedOrigins) != 1 || opts.cfg.AllowedOrigins[0] != "http://localhost:5173" {
		t.Fatalf("flags did not override config: %+v", opts.cfg)
	}

	if _, err := parseFlags([]string{"-config", filepath.Join(dir, "missing.json")}, &bytes.Buffer{}, func(string) string { return "" }); err == nil {
		t.Fatal("missing config file must fail")
	}
	if got := configArg([]string{"serve", "--config", "/x/y.json"}); got != "/x/y.json" {
		t.Fatalf("configArg(--config) = %q", got)
	}
	if got := configArg([]string{"serve", "--config=/z.json"}); got != "/z.json" {
		t.Fatalf("configArg(--config=) = %q", got)
	}
}

func TestSaveConfigFileRoundTripsAndIsOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "roostd.json")
	cfg := relay.Config{
		ListenAddr:     "0.0.0.0:9443",
		SocketPath:     "/tmp/roostd.sock",
		Token:          "relay-token",
		TLSCertFile:    "/etc/roost/cert.pem",
		TLSKeyFile:     "/etc/roost/key.pem",
		AllowedOrigins: []string{"https://web.example.com"},
		Targets: []relay.Target{
			{ID: "hermes", Kind: "hermes", Addr: "http://127.0.0.1:9119", Token: "hermes-token"},
			{ID: "herdr-tui", Kind: "herdr-tui", Addr: "/tmp/herdr.sock", ClientAddr: "/tmp/herdr-client.sock"},
		},
	}
	if err := saveConfigFile(path, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
	}
	opts, err := parseFlags([]string{"serve", "-config", path}, &bytes.Buffer{}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	got := opts.cfg
	if got.ListenAddr != cfg.ListenAddr || got.SocketPath != cfg.SocketPath || got.Token != cfg.Token ||
		got.TLSCertFile != cfg.TLSCertFile || got.TLSKeyFile != cfg.TLSKeyFile ||
		strings.Join(got.AllowedOrigins, "|") != "https://web.example.com" {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if len(got.Targets) != 2 {
		t.Fatalf("targets = %+v, want hermes + herdr-tui only (herdr-core stays disabled)", got.Targets)
	}
	if got.Targets[0].Token != "hermes-token" || got.Targets[1].ClientAddr != "/tmp/herdr-client.sock" {
		t.Fatalf("targets = %+v", got.Targets)
	}
}

func TestServiceCommandValidation(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"service"}, &out, &errOut); code != 2 {
		t.Fatalf("bare service exit=%d, want 2", code)
	}
	errOut.Reset()
	if code := run([]string{"service", "bogus"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "unknown service action") {
		t.Fatalf("unknown service action exit=%d err=%q", code, errOut.String())
	}
	t.Setenv("ROOST_RELAY_TOKEN", "")
	errOut.Reset()
	if code := run([]string{"service", "install", "-listen", "", "-socket", "", "-hermes", "", "-herdr-tui", "", "-herdr-core", ""}, &out, &errOut); code != 1 ||
		!strings.Contains(errOut.String(), "refusing to install without") {
		t.Fatalf("install without token exit=%d err=%q", code, errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"service", "install", "-token", "t", "-hermes", "ftp://bad"}, &out, &errOut); code != 1 ||
		!strings.Contains(errOut.String(), "http(s) URL") {
		t.Fatalf("install with bad hermes exit=%d err=%q", code, errOut.String())
	}
}

func TestUpdateCommandCheckUsesMirror(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "releases.atom") {
			_, _ = w.Write([]byte(`<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom">` +
				`<entry><link href="https://github.com/vst93/roost/releases/tag/v9.9.9"/></entry></feed>`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	var out, errOut bytes.Buffer
	if code := run([]string{"update", "-check", "-mirror", srv.URL, "-skip-github"}, &out, &errOut); code != 0 {
		t.Fatalf("update -check exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "9.9.9 available") {
		t.Fatalf("update -check output = %q, want 9.9.9 available", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"update", "-h"}, &out, &errOut); code != 0 {
		t.Fatalf("update -h exit=%d", code)
	}
	errOut.Reset()
	if code := run([]string{"update", "extra"}, &out, &errOut); code != 2 {
		t.Fatalf("update with positional arg exit=%d, want 2", code)
	}
}

func TestServerStatusPayloadIncludesVersionAndService(t *testing.T) {
	payload, ok := serverStatusPayload().(map[string]any)
	if !ok {
		t.Fatalf("payload type = %T", serverStatusPayload())
	}
	if payload["version"] != version || payload["os"] == "" || payload["arch"] == "" {
		t.Fatalf("payload = %+v", payload)
	}
	if _, present := payload["service"]; !present {
		t.Fatalf("payload has no service section on a supported platform: %+v", payload)
	}
}

func TestRoostdUsageMentionsServiceAndUpdate(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"-h"}, &out, &errOut); code != 0 {
		t.Fatalf("-h exit=%d", code)
	}
	for _, want := range []string{"roostd service", "roostd update", "roostd status"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("usage missing %q:\n%s", want, errOut.String())
		}
	}
	_ = fmt.Sprint()
}
