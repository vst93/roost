// Command roostd runs Roost's standalone headless remote relay server,
// exposing authenticated HTTP(S) and Unix-socket endpoints that proxy local
// Hermes, herdr-tui, and herdr-core runtimes to remote desktop clients.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/vst93/roost/internal/adapter/herdrcore"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/relay"
	"github.com/vst93/roost/internal/version/fallback"
)

// version is set by the build: -X main.version=… It falls back to the shared
// source-tree version, the same value mygo.json carries.
var version = fallback.Version

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type options struct {
	version  bool
	status   bool
	genToken bool
	cfg      relay.Config

	statusListen string
	statusSocket string
}

func parseFlags(args []string, output io.Writer, getenv func(string) string) (options, error) {
	var opts options
	if len(args) > 0 && args[0] == "status" {
		return parseStatusFlags(args[1:], output)
	}
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	if len(args) > 0 && args[0] == "version" {
		opts.version = true
		return opts, nil
	}
	fs := flag.NewFlagSet("roostd", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.Usage = func() {
		fmt.Fprintf(output, "Usage: roostd [serve] [flags]\n       roostd status [flags]\n       roostd version\n\nStandalone Roost relay. Start it yourself; roostd never installs a service.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	var (
		listen      = fs.String("listen", "127.0.0.1:9443", "HTTP(S) listen address (empty disables TCP)")
		sock        = fs.String("socket", "", "Optional Unix domain socket path (local IPC)")
		token       = fs.String("token", getenv("ROOST_RELAY_TOKEN"), "Bearer token (or ROOST_RELAY_TOKEN; required unless -gen-token)")
		genToken    = fs.Bool("gen-token", false, "Generate a random bearer token and print it to stdout")
		hermesURL   = fs.String("hermes", "http://127.0.0.1:9119", "Local Hermes base URL (empty disables)")
		hermesToken = fs.String("hermes-token", getenv("ROOST_HERMES_TOKEN"), "Token the relay uses to authenticate to Hermes")
		herdrSock   = fs.String("herdr-tui", herdrtui.Discover(), "Local herdr TUI API socket path (empty disables)")
		herdrClient = fs.String("herdr-tui-client", "", "Optional herdr TUI terminal-control client socket (derived automatically when empty)")
		hcSock      = fs.String("herdr-core", herdrcore.Discover(), "Local herdr-core API socket path (empty disables)")
		hcClient    = fs.String("herdr-core-client", "", "Optional herdr-core terminal-control client socket (derived automatically when empty)")
		tlsCert     = fs.String("tls-cert", "", "TLS certificate PEM file (requires -tls-key)")
		tlsKey      = fs.String("tls-key", "", "TLS private key PEM file (requires -tls-cert)")
		showVersion = fs.Bool("version", false, "Print version and exit")
	)
	var origins stringList
	fs.Var(&origins, "allow-origin", "Allow a browser origin (scheme://host[:port] or *); repeatable")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if fs.NArg() > 0 {
		return opts, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *showVersion {
		opts.version = true
		return opts, nil
	}
	opts.genToken = *genToken
	cfg := relay.Config{
		ListenAddr:     *listen,
		SocketPath:     *sock,
		Token:          *token,
		TLSCertFile:    *tlsCert,
		TLSKeyFile:     *tlsKey,
		AllowedOrigins: append([]string(nil), origins...),
		Version:        version,
	}
	if *hermesURL != "" {
		cfg.Targets = append(cfg.Targets, relay.Target{ID: "hermes", Kind: "hermes", Addr: *hermesURL, Token: *hermesToken})
	}
	if *herdrSock != "" {
		cfg.Targets = append(cfg.Targets, relay.Target{ID: "herdr-tui", Kind: "herdr-tui", Addr: *herdrSock, ClientAddr: *herdrClient})
	}
	if *hcSock != "" {
		cfg.Targets = append(cfg.Targets, relay.Target{ID: "herdr-core", Kind: "herdr-core", Addr: *hcSock, ClientAddr: *hcClient})
	}
	opts.cfg = cfg
	return opts, nil
}

func parseStatusFlags(args []string, output io.Writer) (options, error) {
	var opts options
	fs := flag.NewFlagSet("roostd status", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.Usage = func() {
		fmt.Fprintf(output, "Usage: roostd status [flags]\n\nProbe a running Roost relay and report its version.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	listen := fs.String("listen", "127.0.0.1:9443", "Relay address to probe (host:port or http(s):// URL)")
	socket := fs.String("socket", "", "Probe a relay on this Unix domain socket instead of TCP")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if fs.NArg() > 0 {
		return opts, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	opts.status = true
	opts.statusListen = *listen
	opts.statusSocket = *socket
	return opts, nil
}

// statusTimeout bounds one status probe so a hung relay never blocks the CLI.
const statusTimeout = 3 * time.Second

type relayHealth struct {
	OK      bool   `json:"ok"`
	Service string `json:"service"`
	Version string `json:"version"`
}

// statusClient builds the health URL, the address to print, and the HTTP
// client for either a TCP address or a Unix domain socket relay.
func statusClient(listen, socket string) (healthURL, where string, client *http.Client, err error) {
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
		base = "http://" + base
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

func runStatus(opts options, stdout, stderr io.Writer) int {
	healthURL, where, client, err := statusClient(opts.statusListen, opts.statusSocket)
	if err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 2
	}
	resp, err := client.Get(healthURL)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		fmt.Fprintf(stderr, "roostd: not running at %s (%v)\n", where, err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "roostd: %s answered HTTP %d, not a roost relay\n", where, resp.StatusCode)
		return 1
	}
	var health relayHealth
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&health); err != nil || !health.OK || health.Service != "roost-relay" {
		fmt.Fprintf(stderr, "roostd: %s is not a roost relay\n", where)
		return 1
	}
	reported := health.Version
	if reported == "" {
		reported = "(unknown version)"
	}
	fmt.Fprintf(stdout, "roostd %s running at %s\n", reported, where)
	return 0
}

func listenIsLoopback(addr string) bool {
	if addr == "" {
		return true
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func run(args []string, stdout, stderr io.Writer) int {
	opts, err := parseFlags(args, stderr, os.Getenv)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 2
	}
	if opts.version {
		fmt.Fprintf(stdout, "roostd %s\n", version)
		return 0
	}
	if opts.status {
		return runStatus(opts, stdout, stderr)
	}
	if opts.cfg.Token == "" && opts.genToken {
		opts.cfg.Token = relay.GenerateToken()
		fmt.Fprintf(stdout, "ROOST_RELAY_TOKEN=%s\n", opts.cfg.Token)
	}
	if opts.cfg.Token == "" {
		fmt.Fprintln(stderr, "roostd: refusing to start without -token, ROOST_RELAY_TOKEN, or -gen-token")
		return 1
	}
	if err := relay.ValidateConfig(opts.cfg); err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	srv := relay.NewServer(opts.cfg)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := srv.Start(ctx); err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	scheme := "http"
	if opts.cfg.TLSCertFile != "" {
		scheme = "https"
	}
	if opts.cfg.ListenAddr != "" {
		log.Printf("roostd %s listening on %s://%s (targets=%d)", version, scheme, opts.cfg.ListenAddr, len(opts.cfg.Targets))
		if scheme == "http" && !listenIsLoopback(opts.cfg.ListenAddr) {
			log.Printf("roostd: warning: serving plaintext HTTP on a non-loopback address; use -tls-cert/-tls-key or a TLS reverse proxy")
		}
	}
	if opts.cfg.SocketPath != "" {
		log.Printf("roostd %s listening on unix://%s (targets=%d)", version, opts.cfg.SocketPath, len(opts.cfg.Targets))
	}
	<-ctx.Done()
	_ = srv.Close()
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
