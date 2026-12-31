// Command roostd runs Roost's standalone headless remote relay server,
// exposing authenticated HTTP(S) and Unix-socket endpoints that proxy local
// Hermes, herdr-tui, and herdr-core runtimes to remote desktop clients.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/vst93/roost/internal/adapter/herdrcore"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/relay"
	"github.com/vst93/roost/internal/tasks"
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
	statusConfig string
	statusJSON   bool
	configPath   string

	tasks     bool
	tasksDir  string
	herdrSock string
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

	// A -config file supplies defaults for every serve flag; explicit flags
	// and environment variables still apply where the file leaves a field out.
	var fileCfg *configFile
	configPath := configArg(args)
	if configPath != "" {
		loaded, err := loadConfigFile(configPath)
		if err != nil {
			return opts, fmt.Errorf("config %s: %w", configPath, err)
		}
		fileCfg = loaded
	}

	listen := "127.0.0.1:9443"
	sock := ""
	token := getenv("ROOST_RELAY_TOKEN")
	hermesURL := "http://127.0.0.1:9119"
	hermesToken := getenv("ROOST_HERMES_TOKEN")
	herdrSock := herdrtui.Discover()
	herdrClient := ""
	hcSock := herdrcore.Discover()
	hcClient := ""
	tlsCert, tlsKey := "", ""
	tasksEnabled := false
	tasksDir := ""
	var allowedOrigins []string
	if fileCfg != nil {
		if fileCfg.Listen != nil {
			listen = *fileCfg.Listen
		}
		if fileCfg.Socket != nil {
			sock = *fileCfg.Socket
		}
		if fileCfg.Token != nil && *fileCfg.Token != "" {
			token = *fileCfg.Token
		}
		if fileCfg.Hermes != nil {
			hermesURL = *fileCfg.Hermes
		}
		if fileCfg.HermesToken != nil && *fileCfg.HermesToken != "" {
			hermesToken = *fileCfg.HermesToken
		}
		if fileCfg.HerdrTui != nil {
			herdrSock = *fileCfg.HerdrTui
		}
		if fileCfg.HerdrTuiClient != nil {
			herdrClient = *fileCfg.HerdrTuiClient
		}
		if fileCfg.HerdrCore != nil {
			hcSock = *fileCfg.HerdrCore
		}
		if fileCfg.HerdrCoreClient != nil {
			hcClient = *fileCfg.HerdrCoreClient
		}
		if fileCfg.TLSCert != nil {
			tlsCert = *fileCfg.TLSCert
		}
		if fileCfg.TLSKey != nil {
			tlsKey = *fileCfg.TLSKey
		}
		if fileCfg.Tasks != nil {
			tasksEnabled = *fileCfg.Tasks
		}
		if fileCfg.TasksDir != nil {
			tasksDir = *fileCfg.TasksDir
		}
		allowedOrigins = append([]string(nil), fileCfg.AllowOrigins...)
	}

	fs := flag.NewFlagSet("roostd", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.Usage = func() {
		fmt.Fprintf(output, "Usage: roostd [serve] [flags]\n       roostd status [flags]\n       roostd service <install|uninstall|enable|disable|start|stop|restart|status> [flags]\n       roostd update [flags]\n       roostd tasks <spaces|list|get|create|start|approve|cancel|retry|reopen|comment|steer|events> [flags]\n       roostd version\n\nStandalone Roost relay. Nothing runs until you start it or register it with\n`roostd service install`; it never checks for updates on its own.\n\nCommands:\n  serve     run the relay in the foreground (default)\n  status    binary version, service registration, config and live server facts\n  service   register the background service and manage it\n  update    download, verify and replace this binary\n  tasks     talk to a Tasks-enabled roostd (spaces, tasks, events)\n  version   print this binary's version\n\nFlags:\n")
		fs.PrintDefaults()
	}
	var (
		flConfig      = fs.String("config", configPath, "JSON config file supplying defaults for these flags")
		flListen      = fs.String("listen", listen, "HTTP(S) listen address (empty disables TCP)")
		flSock        = fs.String("socket", sock, "Optional Unix domain socket path (local IPC)")
		flToken       = fs.String("token", token, "Bearer token (or ROOST_RELAY_TOKEN; required unless -gen-token)")
		genToken      = fs.Bool("gen-token", false, "Generate a random bearer token and print it to stdout")
		flHermes      = fs.String("hermes", hermesURL, "Local Hermes base URL (empty disables)")
		flHermesToken = fs.String("hermes-token", hermesToken, "Token the relay uses to authenticate to Hermes")
		flHerdrSock   = fs.String("herdr-tui", herdrSock, "Local herdr TUI API socket path (empty disables)")
		flHerdrClient = fs.String("herdr-tui-client", herdrClient, "Optional herdr TUI terminal-control client socket (derived automatically when empty)")
		flHcSock      = fs.String("herdr-core", hcSock, "Local herdr-core API socket path (empty disables)")
		flHcClient    = fs.String("herdr-core-client", hcClient, "Optional herdr-core terminal-control client socket (derived automatically when empty)")
		flTLSCert     = fs.String("tls-cert", tlsCert, "TLS certificate PEM file (requires -tls-key)")
		flTLSKey      = fs.String("tls-key", tlsKey, "TLS private key PEM file (requires -tls-cert)")
		showVersion   = fs.Bool("version", false, "Print version and exit")
		flTasks       = fs.Bool("tasks", tasksEnabled, "Enable the opt-in Tasks module")
		flTasksDir    = fs.String("tasks-dir", tasksDir, "Tasks data directory (default: roost/tasks under the config dir)")
	)
	var originFlags stringList
	fs.Var(&originFlags, "allow-origin", "Allow a browser origin (scheme://host[:port] or *); repeatable")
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
	origins := allowedOrigins
	if len(originFlags) > 0 {
		origins = append([]string(nil), originFlags...)
	}
	cfg := relay.Config{
		ListenAddr:     *flListen,
		SocketPath:     *flSock,
		Token:          *flToken,
		TLSCertFile:    *flTLSCert,
		TLSKeyFile:     *flTLSKey,
		AllowedOrigins: origins,
		Version:        version,
		History:        history.NewHostHandler(history.HostHandlerConfig{}),
	}
	if fileCfg != nil && len(fileCfg.Targets) > 0 {
		fileTargets := make([]relay.Target, 0, len(fileCfg.Targets))
		for _, t := range fileCfg.Targets {
			fileTargets = append(fileTargets, relay.Target{ID: t.ID, Kind: t.Kind, Addr: t.Addr, ClientAddr: t.ClientAddr, Token: t.Token})
		}
		if err := validateTargets(fileTargets); err != nil {
			return opts, fmt.Errorf("config %s: %w", configPath, err)
		}
		cfg.Targets = fileTargets
		// Explicit legacy flags still work alongside a targets file.
		explicit := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
		if explicit["hermes"] && *flHermes != "" {
			cfg.Targets = upsertTarget(cfg.Targets, relay.Target{ID: "hermes", Kind: "hermes", Addr: *flHermes, Token: *flHermesToken})
		}
		if explicit["herdr-tui"] && *flHerdrSock != "" {
			cfg.Targets = upsertTarget(cfg.Targets, relay.Target{ID: "herdr-tui", Kind: "herdr-tui", Addr: *flHerdrSock, ClientAddr: *flHerdrClient})
		}
		if explicit["herdr-core"] && *flHcSock != "" {
			cfg.Targets = upsertTarget(cfg.Targets, relay.Target{ID: "herdr-core", Kind: "herdr-core", Addr: *flHcSock, ClientAddr: *flHcClient})
		}
		if err := validateTargets(cfg.Targets); err != nil {
			return opts, fmt.Errorf("config %s: %w", configPath, err)
		}
	} else {
		if *flHermes != "" {
			cfg.Targets = append(cfg.Targets, relay.Target{ID: "hermes", Kind: "hermes", Addr: *flHermes, Token: *flHermesToken})
		}
		if *flHerdrSock != "" {
			cfg.Targets = append(cfg.Targets, relay.Target{ID: "herdr-tui", Kind: "herdr-tui", Addr: *flHerdrSock, ClientAddr: *flHerdrClient})
		}
		if *flHcSock != "" {
			cfg.Targets = append(cfg.Targets, relay.Target{ID: "herdr-core", Kind: "herdr-core", Addr: *flHcSock, ClientAddr: *flHcClient})
		}
	}
	explicitTask := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "tasks" {
			explicitTask = true
		}
	})
	// Keep the Tasks module in the config file: an explicit -tasks, a value
	// already in the file, or a non-empty -tasks-dir all round-trip through
	// saveConfigFile, so `service install` never drops the module.
	fileHasTasks := fileCfg != nil && fileCfg.Tasks != nil
	savedTaskConfig = taskConfigState{dir: *flTasksDir}
	if explicitTask || fileHasTasks {
		t := *flTasks
		savedTaskConfig.enabled = &t
		savedTaskConfig.set = true
	}
	if *flTasksDir != "" {
		savedTaskConfig.set = true
	}
	opts.cfg = cfg
	opts.configPath = *flConfig
	opts.tasks = *flTasks
	opts.tasksDir = *flTasksDir
	opts.herdrSock = *flHerdrSock
	return opts, nil
}

// validateTargets rejects empty ids or addresses, duplicate ids, and targets
// relay.ValidateTarget does not accept.
func validateTargets(targets []relay.Target) error {
	seen := map[string]bool{}
	for _, t := range targets {
		if strings.TrimSpace(t.ID) == "" {
			return fmt.Errorf("target %q has an empty id", t.Kind)
		}
		if strings.TrimSpace(t.Addr) == "" {
			return fmt.Errorf("target %q has an empty addr", t.ID)
		}
		if seen[t.ID] {
			return fmt.Errorf("duplicate target id %q", t.ID)
		}
		seen[t.ID] = true
		if err := relay.ValidateTarget(t); err != nil {
			return fmt.Errorf("target %q: %w", t.ID, err)
		}
	}
	return nil
}

func upsertTarget(targets []relay.Target, t relay.Target) []relay.Target {
	for i := range targets {
		if targets[i].ID == t.ID {
			targets[i] = t
			return targets
		}
	}
	return append(targets, t)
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
	if len(args) > 0 {
		switch args[0] {
		case "service":
			return runServiceCommand(args[1:], stdout, stderr)
		case "update":
			return runUpdateCommand(args[1:], stdout, stderr)
		case "tasks":
			return runTasksCommand(args[1:], stdout, stderr)
		}
	}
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
	var tasksMod *tasks.Module
	if opts.tasks {
		dir := opts.tasksDir
		if dir == "" {
			base, err := os.UserConfigDir()
			if err != nil {
				fmt.Fprintf(stderr, "roostd: tasks: %v\n", err)
				return 1
			}
			dir = filepath.Join(base, "roost", "tasks")
		}
		st, err := tasks.Open(filepath.Join(dir, "tasks.db"))
		if err != nil {
			fmt.Fprintf(stderr, "roostd: tasks: %v\n", err)
			return 1
		}
		defer st.Close()
		tasksMod = tasks.NewModule(st, dir, opts.herdrSock)
		opts.cfg.Tasks = tasksMod.Handler()
	}
	opts.cfg.ServerStatus = serverStatusPayload
	opts.cfg.ServerUpdate = remoteServerUpdate
	srv := relay.NewServer(opts.cfg)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if tasksMod != nil {
		tasksMod.Start(ctx)
		defer tasksMod.Close()
	}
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
