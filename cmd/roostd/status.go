package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/vst93/roost/internal/service"
)

// `roostd status` is the one place a person looks to answer "is it running,
// which build is running, and how is it configured". It merges three things
// that used to be reported separately and partially:
//
//   - the local binary (this file's version, os/arch);
//   - the registered background service, when there is one (manager, whether
//     it is installed/enabled/running, and where its unit/exec/config live);
//   - the live server at its address (its reported version, uptime and how
//     many targets it serves), probed with no credentials.
//
// `roostd service status` prints the same report, so the two commands cannot
// disagree and there is one implementation of the probe.

// statusTimeout bounds one live probe so a hung relay never blocks the CLI.
const statusTimeout = 3 * time.Second

// probeResult is the live server's answer from GET /health.
type probeResult struct {
	Where     string `json:"where"`
	Version   string `json:"version,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	UptimeS   int64  `json:"uptime_s,omitempty"`
	Targets   *int   `json:"targets,omitempty"`
}

// statusReport is everything `roostd status` knows: the local binary, the
// service registration, and the live probe. JSON tags make `-json` a stable
// script interface.
type statusReport struct {
	Version   string          `json:"version"`
	OS        string          `json:"os"`
	Arch      string          `json:"arch"`
	Config    *configSummary  `json:"config,omitempty"`
	Service   *service.Status `json:"service,omitempty"`
	Probe     *probeResult    `json:"probe,omitempty"`
	ProbeErr  string          `json:"probe_error,omitempty"`
	Address   string          `json:"probe_address,omitempty"`
	OutOfDate bool            `json:"version_mismatch,omitempty"`
}

// configSummary is what the config file says, with the token reduced to
// whether it is set: a status report is shown on a terminal or pasted into a
// bug report, and the bearer token must not be part of it.
type configSummary struct {
	Path        string `json:"path"`
	Listen      string `json:"listen,omitempty"`
	Socket      string `json:"socket,omitempty"`
	TLS         bool   `json:"tls,omitempty"`
	TokenSet    bool   `json:"token_set"`
	Targets     int    `json:"targets"`
	Tasks       *bool  `json:"tasks,omitempty"`
	SourceCount int    `json:"-"`
}

// parseStatusFlags reads `roostd status` (and `roostd service status`) flags.
// -listen/-socket override where the live probe goes; when they are empty the
// installed service's config supplies the address, falling back to the
// defaults a plain `roostd serve` uses.
func parseStatusFlags(args []string, output io.Writer) (options, error) {
	var opts options
	fs := flag.NewFlagSet("roostd status", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.Usage = func() {
		fmt.Fprintf(output, "Usage: roostd status [flags]\n\n"+
			"Report this binary's version, the background service registration (when one\n"+
			"is installed), and the live server's version and uptime. Exits 0 when the\n"+
			"relay answers its health probe, 1 otherwise.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	listen := fs.String("listen", "", "Relay address to probe (host:port or http(s):// URL; default: the service config, else 127.0.0.1:9443)")
	socket := fs.String("socket", "", "Probe a relay on this Unix domain socket instead of TCP")
	configPath := fs.String("config", "", "Config file to read defaults from (default: roostd service config, else ~/.config/roost/roostd.json when present)")
	asJSON := fs.Bool("json", false, "Print the report as JSON")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if fs.NArg() > 0 {
		return opts, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	opts.status = true
	opts.statusListen = *listen
	opts.statusSocket = *socket
	opts.statusConfig = *configPath
	opts.statusJSON = *asJSON
	return opts, nil
}

// statusConfigPath resolves which config file describes the installed service:
// the flag when given, else the one the registered service runs with, else the
// default path when it exists.
func statusConfigPath(flagValue string, svc *service.Status) string {
	if flagValue != "" {
		return flagValue
	}
	if svc != nil && svc.ConfigPath != "" {
		return svc.ConfigPath
	}
	if path, err := defaultConfigPath(); err == nil {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// probeAddress picks where the live probe goes: explicit flags first, then the
// config's listen/socket, then the serve defaults.
func probeAddress(listenFlag, socketFlag string, cfg *configFile) (listen, socket string, tls bool) {
	listen, socket = listenFlag, socketFlag
	if cfg != nil {
		if listen == "" && cfg.Listen != nil {
			listen = *cfg.Listen
		}
		if socket == "" && cfg.Socket != nil {
			socket = *cfg.Socket
		}
		tls = cfg.TLSCert != nil && *cfg.TLSCert != ""
	}
	if listen == "" && socket == "" {
		listen = "127.0.0.1:9443"
	}
	// A wildcard bind is reachable on loopback; probing 0.0.0.0 or :: fails on
	// some platforms, so swap in the loopback address of the same family.
	if socket == "" {
		listen = probeableListen(listen)
	}
	return listen, socket, tls
}

// probeableListen turns a wildcard bind address into the loopback address a
// client can dial: 0.0.0.0:port -> 127.0.0.1:port, [::]:port -> [::1]:port.
func probeableListen(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	switch host {
	case "", "0.0.0.0":
		return net.JoinHostPort("127.0.0.1", port)
	case "::":
		return net.JoinHostPort("::1", port)
	}
	return addr
}

// statusClient builds the health URL, the address to print, and the HTTP
// client for either a TCP address or a Unix domain socket relay.
func statusClient(listen, socket string, tls bool) (healthURL, where string, client *http.Client, err error) {
	client = &http.Client{Timeout: statusTimeout}
	if socket != "" {
		dialer := &net.Dialer{Timeout: statusTimeout}
		client.Transport = &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socket)
			},
		}
		return "http://roostd.invalid/health", "unix://" + socket, client, nil
	}
	base := strings.TrimSpace(listen)
	if base == "" {
		base = "127.0.0.1:9443"
	}
	if !strings.Contains(base, "://") {
		scheme := "http"
		if tls {
			scheme = "https"
		}
		base = scheme + "://" + base
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", nil, fmt.Errorf("invalid relay address %q (want host:port or http(s)://host:port)", listen)
	}
	where = u.Scheme + "://" + u.Host
	u.Path = strings.TrimRight(u.Path, "/") + "/health"
	u.RawQuery, u.Fragment = "", ""
	return u.String(), where, client, nil
}

// probeRelay reads GET /health and turns the answer into a probeResult. A
// non-relay answer or a transport failure is the caller's to report.
func probeRelay(listen, socket string, tls bool) (probeResult, error) {
	healthURL, where, client, err := statusClient(listen, socket, tls)
	if err != nil {
		return probeResult{}, err
	}
	resp, err := client.Get(healthURL)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return probeResult{}, fmt.Errorf("not running at %s (%v)", where, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return probeResult{}, fmt.Errorf("%s answered HTTP %d, not a roost relay", where, resp.StatusCode)
	}
	var health struct {
		OK        bool   `json:"ok"`
		Service   string `json:"service"`
		Version   string `json:"version"`
		StartedAt string `json:"started_at"`
		UptimeS   int64  `json:"uptime_s"`
		Targets   *int   `json:"targets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&health); err != nil || !health.OK || health.Service != "roost-relay" {
		return probeResult{}, fmt.Errorf("%s is not a roost relay", where)
	}
	if health.Version == "" {
		health.Version = "(unknown version)"
	}
	return probeResult{
		Where: where, Version: health.Version, StartedAt: health.StartedAt,
		UptimeS: health.UptimeS, Targets: health.Targets,
	}, nil
}

// collectStatus gathers the whole report. Every part degrades to absent
// rather than failing the command: a machine with no registered service still
// gets the binary version and, if something is listening, the live probe.
func collectStatus(opts options) statusReport {
	rep := statusReport{Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH}

	// An explicit address means "tell me about the server over there": the
	// local service registration describes this machine and would be noise, or
	// worse, mistaken for the far server's. A config file named by hand is
	// still read, because the caller asked for it.
	remote := opts.statusListen != "" || opts.statusSocket != ""
	var svc *service.Status
	if !remote {
		if b, err := service.Current(); err == nil {
			if st, err := b.Status(); err == nil {
				svc = &st
				rep.Service = svc
			}
		}
	}
	var cfg *configFile
	cfgPath := opts.statusConfig
	if cfgPath == "" && !remote {
		cfgPath = statusConfigPath("", svc)
	}
	if cfgPath != "" {
		if loaded, err := loadConfigFile(cfgPath); err == nil {
			cfg = loaded
			rep.Config = summarizeConfig(cfgPath, cfg)
		}
	}

	listen, socket, tls := probeAddress(opts.statusListen, opts.statusSocket, cfg)
	address := "http://" + listen
	if socket != "" {
		address = "unix://" + socket
	} else if tls {
		address = "https://" + listen
	}
	rep.Address = address
	probe, err := probeRelay(listen, socket, tls)
	if err != nil {
		rep.ProbeErr = err.Error()
	} else {
		rep.Probe = &probe
		if normalizeVersion(probe.Version) != normalizeVersion(version) {
			rep.OutOfDate = true
		}
	}
	return rep
}

// summarizeConfig counts the config's targets and whether a token is set.
func summarizeConfig(path string, cfg *configFile) *configSummary {
	out := &configSummary{Path: path}
	if cfg.Listen != nil {
		out.Listen = *cfg.Listen
	}
	if cfg.Socket != nil {
		out.Socket = *cfg.Socket
	}
	out.TLS = cfg.TLSCert != nil && *cfg.TLSCert != ""
	out.TokenSet = cfg.Token != nil && strings.TrimSpace(*cfg.Token) != ""
	out.Targets = len(cfg.Targets)
	out.SourceCount = out.Targets
	if cfg.Tasks != nil {
		out.Tasks = cfg.Tasks
	}
	if out.Targets == 0 {
		// A legacy config (no targets array) names targets as fields.
		for _, pair := range []struct {
			addr  *string
			kind  bool
			valid bool
		}{
			{cfg.Hermes, cfg.Hermes != nil, cfg.Hermes != nil && *cfg.Hermes != ""},
			{cfg.HerdrTui, true, cfg.HerdrTui != nil && *cfg.HerdrTui != ""},
			{cfg.HerdrCore, true, cfg.HerdrCore != nil && *cfg.HerdrCore != ""},
		} {
			if pair.valid {
				out.Targets++
			}
		}
	}
	return out
}

func normalizeVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

// homeShort abbreviates the home directory prefix as `~` so a report is read
// on a terminal or pasted into an issue stays legible.
func homeShort(path string) string {
	if path == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if strings.HasPrefix(path, home+string(filepath.Separator)) {
		return "~" + path[len(home):]
	}
	return path
}

// renderStatus writes the human report. color controls whether ANSI styling is
// used; callers pass false when stdout is not a terminal, so pipes and tests
// see plain text.
func renderStatus(w io.Writer, rep statusReport, color bool) {
	style := func(codes string, s string) string {
		if !color || s == "" {
			return s
		}
		return "\x1b[" + codes + "m" + s + "\x1b[0m"
	}
	dim, bold, green, red, amber := func(s string) string { return style("2", s) },
		func(s string) string { return style("1", s) },
		func(s string) string { return style("32", s) },
		func(s string) string { return style("31", s) },
		func(s string) string { return style("33", s) }

	fmt.Fprintf(w, "%s %s %s\n", bold("roostd"), rep.Version, dim("· "+rep.OS+"/"+rep.Arch))

	if rep.Service != nil {
		st := rep.Service
		fmt.Fprintf(w, "\n%s\n", bold("Service"))
		line := func(label, value string) { fmt.Fprintf(w, "  %-10s %s\n", label, value) }
		line("manager", st.Manager)
		state, stateColor := "stopped", red
		if st.Running {
			state, stateColor = "running", green
		}
		if !st.Installed {
			state = "not installed"
			stateColor = dim
		}
		line("state", stateColor(state))
		autostart := "disabled"
		if st.Autostart {
			autostart = "enabled"
		}
		line("autostart", autostart)
		if st.Unit != "" {
			line("unit", homeShort(st.Unit))
		}
		if st.Exec != "" {
			line("exec", homeShort(st.Exec))
		}
		if st.ConfigPath != "" {
			line("config", homeShort(st.ConfigPath))
		}
		if st.Log != "" {
			line("log", homeShort(st.Log))
		}
	} else if rep.Config == nil {
		// No service registration and no config to describe (usually a probe
		// of another machine): say nothing rather than an empty section.
	} else {
		fmt.Fprintf(w, "\n%s\n  %s\n", bold("Service"), dim("not installed"))
	}

	if rep.Config != nil {
		c := rep.Config
		fmt.Fprintf(w, "\n%s\n", bold("Config"))
		line := func(label, value string) { fmt.Fprintf(w, "  %-10s %s\n", label, value) }
		line("path", homeShort(c.Path))
		if c.Listen != "" {
			line("listen", c.Listen)
		}
		if c.Socket != "" {
			line("socket", homeShort(c.Socket))
		}
		if c.TLS {
			line("tls", "on")
		}
		token := "missing"
		if c.TokenSet {
			token = "set"
		}
		line("token", token)
		line("targets", fmt.Sprintf("%d", c.Targets))
		tasks := "off (restart with -tasks or set \"tasks\": true in the config file)"
		if c.Tasks != nil && *c.Tasks {
			tasks = "on"
		}
		line("tasks", tasks)
	}

	fmt.Fprintf(w, "\n%s\n", bold("Server"))
	line := func(label, value string) { fmt.Fprintf(w, "  %-10s %s\n", label, value) }
	switch {
	case rep.Probe != nil:
		p := rep.Probe
		line("address", p.Where)
		ver := p.Version
		if rep.OutOfDate {
			ver += " " + amber("(binary is "+rep.Version+"; restart to switch)")
		}
		line("version", ver)
		if p.UptimeS > 0 {
			line("uptime", humanDuration(time.Duration(p.UptimeS)*time.Second))
		}
		if p.StartedAt != "" {
			line("started", localTime(p.StartedAt))
		}
		if p.Targets != nil {
			line("targets", fmt.Sprintf("%d", *p.Targets))
		}
	case rep.ProbeErr != "":
		if rep.Address != "" {
			line("address", rep.Address)
		}
		line("state", red("not answering"))
		fmt.Fprintf(w, "  %s\n", dim(rep.ProbeErr))
	}
}

// humanDuration says how long something has been up in the units a person
// reads: 45s, 12m, 2h14m, 3d4h.
func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		h := int(d.Hours())
		m := int(d.Minutes()) - h*60
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh%dm", h, m)
	default:
		days := int(d.Hours()) / 24
		h := int(d.Hours()) % 24
		if h == 0 {
			return fmt.Sprintf("%dd", days)
		}
		return fmt.Sprintf("%dd%dh", days, h)
	}
}

// localTime formats an RFC3339 timestamp in local time for the report; an
// unparseable value is passed through rather than dropped.
func localTime(rfc3339 string) string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(rfc3339))
	if err != nil {
		return rfc3339
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

// stdoutIsTerminal reports whether w is a character device, which is how this
// CLI decides whether ANSI styling is safe to emit. A test buffer or a pipe
// gets plain text.
func stdoutIsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// runStatus implements `roostd status` and `roostd service status`.
func runStatus(opts options, stdout, stderr io.Writer) int {
	// An unusable address is a usage error, not a report: fail before printing
	// anything, and say so on stderr.
	if opts.statusSocket == "" && opts.statusListen != "" {
		if _, _, _, err := statusClient(opts.statusListen, "", false); err != nil {
			fmt.Fprintf(stderr, "roostd: %v\n", err)
			return 2
		}
	}
	rep := collectStatus(opts)
	if opts.statusJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(stderr, "roostd: %v\n", err)
			return 1
		}
	} else {
		renderStatus(stdout, rep, stdoutIsTerminal(stdout))
	}
	if rep.Probe != nil {
		return 0
	}
	if rep.ProbeErr != "" {
		fmt.Fprintf(stderr, "roostd: %s\n", rep.ProbeErr)
	}
	return 1
}
