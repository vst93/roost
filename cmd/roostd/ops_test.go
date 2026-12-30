package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/relay"
	"github.com/vst93/roost/internal/service"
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

// `roostd update` defaults to the stable channel; -pre-release opts into
// GitHub's preview releases while pinned versions still work for previews.
func TestUpdateCommandDefaultsStableAndAcceptsPreRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "releases.atom") {
			_, _ = w.Write([]byte(`<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom">` +
				`<entry><link href="https://github.com/vst93/roost/releases/tag/v9.9.9"/></entry>` +
				`<entry><link href="https://github.com/vst93/roost/releases/tag/v9.9.10-preview.1"/></entry>` +
				`</feed>`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	var out, errOut bytes.Buffer
	if code := run([]string{"update", "-check", "-mirror", srv.URL, "-skip-github"}, &out, &errOut); code != 0 {
		t.Fatalf("default update -check exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "9.9.9 available") || strings.Contains(out.String(), "preview") {
		t.Fatalf("default update -check output = %q, want stable 9.9.9", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"update", "-check", "-pre-release", "-mirror", srv.URL, "-skip-github"}, &out, &errOut); code != 0 {
		t.Fatalf("preview update -check exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "9.9.10-preview.1 available") {
		t.Fatalf("preview update -check output = %q, want 9.9.10-preview.1", out.String())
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

// The status report is one implementation for `roostd status` and
// `roostd service status`: the binary, the registered service (when there is
// one), the config it reads, and the live server's own version and uptime.
// A person asking "is it running, and which build is it" gets the whole answer
// from either command, and an explicit -listen describes the server over there
// instead of this machine's registration.
func TestStatusReportMergesServiceConfigAndLiveProbe(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "roostd.json")
	cfg := relay.Config{
		ListenAddr: "127.0.0.1:9443",
		Token:      "secret-relay-token",
		Targets:    []relay.Target{{ID: "hermes", Kind: "hermes", Addr: "http://127.0.0.1:9119"}},
	}
	if err := saveConfigFile(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	rep := collectStatus(options{statusConfig: cfgPath, statusListen: "127.0.0.1:1"})
	if rep.Version != version || rep.OS == "" || rep.Arch == "" {
		t.Fatalf("binary part = %+v", rep)
	}
	if rep.Config == nil || rep.Config.Path != cfgPath || !rep.Config.TokenSet || rep.Config.Targets != 1 {
		t.Fatalf("config part = %+v", rep.Config)
	}
	if strings.Contains(rep.Config.Path, "secret-relay-token") {
		t.Fatal("the report carries the bearer token")
	}
	if rep.Probe != nil || rep.ProbeErr == "" {
		t.Fatalf("a closed port must be a probe error, got probe=%+v err=%q", rep.Probe, rep.ProbeErr)
	}
}

// The live probe talks to the server and takes its version, uptime and target
// count from the server's own answer, not from the local binary.
func TestProbeRelayReadsHealthFacts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"service":"roost-relay","version":"9.9.9","started_at":"2026-01-02T03:04:05Z","uptime_s":3725,"targets":3}`))
	}))
	defer srv.Close()

	probe, err := probeRelay(srv.URL, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if probe.Version != "9.9.9" || probe.UptimeS != 3725 || probe.Targets == nil || *probe.Targets != 3 {
		t.Fatalf("probe = %+v", probe)
	}
	if probe.Where != srv.URL {
		t.Fatalf("probe where = %q, want %q", probe.Where, srv.URL)
	}
	rep := collectStatus(options{statusListen: srv.URL})
	if rep.Probe == nil || !rep.OutOfDate {
		t.Fatalf("a server on another version must be flagged: %+v", rep)
	}

	// humanDuration and localTime are what the report prints for uptime.
	if got := humanDuration(3725 * time.Second); got != "1h2m" {
		t.Errorf("humanDuration(3725s) = %q, want 1h2m", got)
	}
	if got := humanDuration(90 * time.Second); got != "1m" {
		t.Errorf("humanDuration(90s) = %q, want 1m", got)
	}
	if got := humanDuration(26 * time.Hour); got != "1d2h" {
		t.Errorf("humanDuration(26h) = %q, want 1d2h", got)
	}
}

// Rendering is plain text without a terminal: no ANSI escapes leak into pipes
// or test output, and every section a person reads is present.
func TestRenderStatusIsPlainTextWithoutATerminal(t *testing.T) {
	rep := statusReport{
		Version: "0.3.17", OS: "linux", Arch: "amd64",
		Service: &service.Status{Manager: "systemd-user", Installed: true, Autostart: true, Running: true,
			Unit: "/home/tar/.config/systemd/user/roostd.service", Exec: "/usr/local/bin/roostd",
			ConfigPath: "/home/tar/.config/roost/roostd.json"},
		Config: &configSummary{Path: "/home/tar/.config/roost/roostd.json", Listen: "0.0.0.0:1198", TokenSet: true, Targets: 3},
		Probe:  &probeResult{Where: "http://127.0.0.1:1198", Version: "0.3.17", UptimeS: 7200, Targets: intPtr(3)},
	}
	var buf bytes.Buffer
	renderStatus(&buf, rep, false)
	out := buf.String()
	for _, want := range []string{"roostd 0.3.17", "linux/amd64", "systemd-user", "running", "enabled",
		"~/.config/systemd/user/roostd.service", "targets", "http://127.0.0.1:1198", "2h", "0.0.0.0:1198"} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Errorf("plain-text report carries ANSI escapes:\n%q", out)
	}
	if strings.Contains(out, "secret") {
		t.Errorf("report leaks a secret:\n%s", out)
	}
}

func intPtr(v int) *int { return &v }

// `roostd service start|stop|restart` refuse an argument list and refuse to
// run when nothing is installed, so the person is told what to run instead of
// getting a manager error.
func TestServiceLifecycleCommandsValidate(t *testing.T) {
	var out, errOut bytes.Buffer
	for _, action := range []string{"start", "stop", "restart"} {
		errOut.Reset()
		if code := run([]string{"service", action, "extra"}, &out, &errOut); code != 2 ||
			!strings.Contains(errOut.String(), "takes no arguments") {
			t.Fatalf("service %s with arg exit=%d err=%q", action, code, errOut.String())
		}
	}
	errOut.Reset()
	if code := run([]string{"service", "status", "extra"}, &out, &errOut); code != 2 {
		t.Fatalf("service status with positional arg exit=%d, want 2", code)
	}
}

func TestServiceInstallKeepsTasksInConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "roostd.json")
	content := `{"listen":"127.0.0.1:9443","token":"x","tasks":true}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Tasks == nil || !*loaded.Tasks {
		t.Fatalf("loaded tasks = %v, want true", loaded.Tasks)
	}
	cfg := relay.Config{ListenAddr: "127.0.0.1:9443", Token: "x"}
	if err := saveConfigFile(path, cfg); err != nil {
		t.Fatal(err)
	}
	saved, err := loadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Tasks == nil || !*saved.Tasks {
		t.Fatalf("saved tasks = %v, want true", saved.Tasks)
	}
	opts, err := parseFlags([]string{"-config", path, "-token", "x"}, io.Discard, os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.tasks {
		t.Fatal("opts.tasks = false, want true from the config file")
	}
	if savedTaskConfig.enabled == nil || !*savedTaskConfig.enabled {
		t.Fatalf("saved tasks = %v, want true", savedTaskConfig.enabled)
	}
}
