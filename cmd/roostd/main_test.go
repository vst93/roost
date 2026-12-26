package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/relay"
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
	for _, want := range []string{"roostd " + version, "Server", "address    " + srv.URL, "version    9.9.9"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("status output missing %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Service") {
		t.Fatalf("an explicit -listen must not describe this machine's own service:\n%s", out.String())
	}

	// A full URL is accepted as well and must not double the scheme.
	out.Reset()
	if code := run([]string{"status", "-listen", srv.URL}, &out, &errOut); code != 0 {
		t.Fatalf("status by URL exit=%d err=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "address    "+srv.URL) {
		t.Fatalf("status by URL output = %q", out.String())
	}
	// JSON is a stable script interface: the probe's facts are all there.
	out.Reset()
	if code := run([]string{"status", "-json", "-listen", srv.URL}, &out, &errOut); code != 0 {
		t.Fatalf("status -json exit=%d err=%q", code, errOut.String())
	}
	var report struct {
		Version string `json:"version"`
		Probe   *struct {
			Where   string `json:"where"`
			Version string `json:"version"`
		} `json:"probe"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("status -json output is not JSON: %v\n%s", err, out.String())
	}
	if report.Version != version || report.Probe == nil || report.Probe.Version != "9.9.9" || report.Probe.Where != srv.URL {
		t.Fatalf("status -json report = %+v", report)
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
	if !strings.Contains(out.String(), "not answering") {
		t.Fatalf("status report did not say the server is not answering:\n%s", out.String())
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
	if !strings.Contains(out.String(), "address    unix://"+sock) || !strings.Contains(out.String(), "version    1.2.3") {
		t.Fatalf("socket status output = %q", out.String())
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
		"-tasks",
		"-tasks-dir", "/tmp/roost-tasks-data",
	}, &bytes.Buffer{}, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if !opts.tasks || opts.tasksDir != "/tmp/roost-tasks-data" {
		t.Fatalf("tasks flags = %v %q, want true and /tmp/roost-tasks-data", opts.tasks, opts.tasksDir)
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
	if opts.tasks || opts.tasksDir != "" {
		t.Fatalf("tasks default = %v %q, want false and empty", opts.tasks, opts.tasksDir)
	}

	if _, err := parseFlags([]string{"-token", "t", "leftover"}, &bytes.Buffer{}, func(string) string { return "" }); err == nil {
		t.Fatal("positional argument after flags must fail")
	}
}

func TestRoostdConfigFileTargets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "roostd.json")
	in := relay.Config{
		ListenAddr: "127.0.0.1:9443",
		SocketPath: "",
		Token:      "relay-token",
		Targets: []relay.Target{
			{ID: "hermes", Kind: "hermes", Addr: "http://127.0.0.1:9119", Token: "hermes-token"},
			{ID: "herdr-tui-a", Kind: "herdr-tui", Addr: "/tmp/a.sock", ClientAddr: "/tmp/a-client.sock"},
			{ID: "herdr-tui-b", Kind: "herdr-tui", Addr: "/tmp/b.sock"},
		},
	}
	if err := saveConfigFile(path, in); err != nil {
		t.Fatal(err)
	}
	read, err := loadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []targetConfig{
		{ID: "hermes", Kind: "hermes", Addr: "http://127.0.0.1:9119", Token: "hermes-token"},
		{ID: "herdr-tui-a", Kind: "herdr-tui", Addr: "/tmp/a.sock", ClientAddr: "/tmp/a-client.sock"},
		{ID: "herdr-tui-b", Kind: "herdr-tui", Addr: "/tmp/b.sock"},
	}
	if len(read.Targets) != len(want) {
		t.Fatalf("targets = %+v, want %+v", read.Targets, want)
	}
	for i := range want {
		if read.Targets[i] != want[i] {
			t.Fatalf("target[%d] = %+v, want %+v", i, read.Targets[i], want[i])
		}
	}
	// Legacy fields stay populated from the first target of each kind.
	if read.Hermes == nil || *read.Hermes != "http://127.0.0.1:9119" || read.HermesToken == nil || *read.HermesToken != "hermes-token" {
		t.Fatalf("legacy hermes fields = %v %v", read.Hermes, read.HermesToken)
	}
	if read.HerdrTui == nil || *read.HerdrTui != "/tmp/a.sock" || read.HerdrTuiClient == nil || *read.HerdrTuiClient != "/tmp/a-client.sock" {
		t.Fatalf("legacy herdr_tui fields = %v %v", read.HerdrTui, read.HerdrTuiClient)
	}
	if read.HerdrCore == nil || *read.HerdrCore != "" {
		t.Fatalf("legacy herdr_core field = %v", read.HerdrCore)
	}
}

func TestRoostdConfigFileLegacyAndTargetsPrecedence(t *testing.T) {
	dir := t.TempDir()
	noEnv := func(string) string { return "" }
	cases := []struct {
		name string
		body string
		want []relay.Target
	}{
		{
			name: "legacy fields only",
			body: `{"hermes":"http://127.0.0.1:9119","hermes_token":"tok","herdr_tui":"/tmp/tui.sock","herdr_core":""}`,
			want: []relay.Target{
				{ID: "hermes", Kind: "hermes", Addr: "http://127.0.0.1:9119", Token: "tok"},
				{ID: "herdr-tui", Kind: "herdr-tui", Addr: "/tmp/tui.sock"},
			},
		},
		{
			name: "targets override legacy",
			body: `{"hermes":"http://127.0.0.1:9119","herdr_tui":"/tmp/tui.sock","herdr_core":"","targets":[{"id":"h1","kind":"hermes","addr":"http://127.0.0.1:9200","token":"t1"},{"id":"h2","kind":"hermes","addr":"http://127.0.0.1:9201","token":"t2"}]}`,
			want: []relay.Target{
				{ID: "h1", Kind: "hermes", Addr: "http://127.0.0.1:9200", Token: "t1"},
				{ID: "h2", Kind: "hermes", Addr: "http://127.0.0.1:9201", Token: "t2"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "-")+".json")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			opts, err := parseFlags([]string{"-config", path, "-token", "relay-token"}, &bytes.Buffer{}, noEnv)
			if err != nil {
				t.Fatal(err)
			}
			if len(opts.cfg.Targets) != len(tc.want) {
				t.Fatalf("targets = %+v, want %+v", opts.cfg.Targets, tc.want)
			}
			for i := range tc.want {
				if opts.cfg.Targets[i] != tc.want[i] {
					t.Fatalf("target[%d] = %+v, want %+v", i, opts.cfg.Targets[i], tc.want[i])
				}
			}
		})
	}
}

func TestRoostdConfigFileRejectsBadTargets(t *testing.T) {
	dir := t.TempDir()
	noEnv := func(string) string { return "" }
	cases := []struct {
		name    string
		targets string
		wantErr string
	}{
		{
			name:    "duplicate id",
			targets: `[{"id":"x","kind":"hermes","addr":"http://127.0.0.1:1"},{"id":"x","kind":"herdr-tui","addr":"/tmp/a.sock"}]`,
			wantErr: `duplicate target id "x"`,
		},
		{
			name:    "empty id",
			targets: `[{"id":"","kind":"hermes","addr":"http://127.0.0.1:1"}]`,
			wantErr: "empty id",
		},
		{
			name:    "empty addr",
			targets: `[{"id":"x","kind":"hermes","addr":""}]`,
			wantErr: "empty addr",
		},
		{
			name:    "invalid kind",
			targets: `[{"id":"x","kind":"bogus","addr":"/tmp/a"}]`,
			wantErr: "x",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "-")+".json")
			if err := os.WriteFile(path, []byte(`{"targets":`+tc.targets+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := parseFlags([]string{"-config", path, "-token", "relay-token"}, &bytes.Buffer{}, noEnv)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}
