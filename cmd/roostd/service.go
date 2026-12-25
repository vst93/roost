package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/vst93/roost/internal/relay"
	"github.com/vst93/roost/internal/service"
)

const serviceUsage = "Usage: roostd service <install|uninstall|enable|disable|start|stop|restart|status> [flags]"

func runServiceCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, serviceUsage)
		return 2
	}
	action, rest := args[0], args[1:]
	switch action {
	case "install":
		return serviceInstallCommand(rest, stdout, stderr)
	case "uninstall":
		return serviceUninstallCommand(stdout, stderr)
	case "enable":
		return serviceAutostartCommand(true, stdout, stderr)
	case "disable":
		return serviceAutostartCommand(false, stdout, stderr)
	case "start":
		return serviceLifecycleCommand("start", rest, stdout, stderr)
	case "stop":
		return serviceLifecycleCommand("stop", rest, stdout, stderr)
	case "restart":
		return serviceLifecycleCommand("restart", rest, stdout, stderr)
	case "status":
		return serviceStatusCommand(rest, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "roostd: unknown service action %q\n%s\n", action, serviceUsage)
		return 2
	}
}

func serviceInstallCommand(args []string, stdout, stderr io.Writer) int {
	autostart := true
	filtered := make([]string, 0, len(args))
	for _, a := range args {
		switch a {
		case "-no-autostart", "--no-autostart":
			autostart = false
		case "-autostart", "--autostart":
			autostart = true
		default:
			filtered = append(filtered, a)
		}
	}
	opts, err := parseFlags(filtered, stderr, os.Getenv)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 2
	}
	if opts.version || opts.status {
		fmt.Fprintln(stderr, "roostd: service install takes the serve flags, not version/status")
		return 2
	}
	if opts.cfg.Token == "" && opts.genToken {
		opts.cfg.Token = relay.GenerateToken()
		fmt.Fprintf(stdout, "ROOST_RELAY_TOKEN=%s\n", opts.cfg.Token)
	}
	if opts.cfg.Token == "" {
		fmt.Fprintln(stderr, "roostd: refusing to install without -token, ROOST_RELAY_TOKEN, or -gen-token")
		return 1
	}
	if err := relay.ValidateConfig(opts.cfg); err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	cfgPath := opts.configPath
	if cfgPath == "" {
		cfgPath, err = defaultConfigPath()
		if err != nil {
			fmt.Fprintf(stderr, "roostd: cannot resolve config directory: %v\n", err)
			return 1
		}
	}
	if abs, err := filepath.Abs(cfgPath); err == nil {
		cfgPath = abs
	}
	if err := saveConfigFile(cfgPath, opts.cfg); err != nil {
		fmt.Fprintf(stderr, "roostd: writing %s: %v\n", cfgPath, err)
		return 1
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "roostd: cannot locate the executable: %v\n", err)
		return 1
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	b, err := service.Current()
	if err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	spec := service.Spec{ExecPath: exe, Args: []string{"serve", "-config", cfgPath}, ConfigDir: filepath.Dir(cfgPath)}
	if err := b.Install(spec, autostart); err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	state := "with autostart"
	if !autostart {
		state = "without autostart"
	}
	fmt.Fprintf(stdout, "roostd: service installed (%s, %s)\n", b.Manager(), state)
	fmt.Fprintf(stdout, "roostd: config written to %s\n", cfgPath)
	return 0
}

func serviceUninstallCommand(stdout, stderr io.Writer) int {
	b, err := service.Current()
	if err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	if err := b.Uninstall(); err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "roostd: service removed (%s); config kept\n", b.Manager())
	return 0
}

func serviceAutostartCommand(on bool, stdout, stderr io.Writer) int {
	b, err := service.Current()
	if err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	if err := b.SetAutostart(on); err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	state := "disabled"
	if on {
		state = "enabled"
	}
	fmt.Fprintf(stdout, "roostd: autostart %s (%s)\n", state, b.Manager())
	return 0
}

// serviceLifecycleCommand runs one of start/stop/restart against the installed
// service, refusing when nothing is registered so the person is told to run
// `roostd service install` rather than getting a manager error.
func serviceLifecycleCommand(action string, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "roostd: service %s takes no arguments\n", action)
		return 2
	}
	b, err := service.Current()
	if err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	st, err := b.Status()
	if err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	if !st.Installed {
		fmt.Fprintln(stderr, "roostd: no service installed (run roostd service install)")
		return 1
	}
	switch action {
	case "start":
		err = b.Start()
	case "stop":
		err = b.Stop()
	case "restart":
		err = b.Restart()
	}
	if err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	state := map[string]string{"start": "started", "stop": "stopped", "restart": "restarted"}[action]
	fmt.Fprintf(stdout, "roostd: service %s (%s)\n", state, b.Manager())
	return 0
}

// serviceStatusCommand prints the same report as `roostd status`, so the two
// commands can never disagree: the service view is the status view, which
// also carries the binary and live-server facts a person asking "is the
// service running and which build is it" needs.
func serviceStatusCommand(args []string, stdout, stderr io.Writer) int {
	opts, err := parseStatusFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 2
	}
	return runStatus(opts, stdout, stderr)
}
