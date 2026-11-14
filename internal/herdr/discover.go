// Package herdr is the herdr *socket* transport (M6-H2): how roost finds
// herdr's own API socket, and how it speaks JSON-RPC 2.0 over it.
//
// herdr's CLI is a thin client of exactly this API, so talking to the socket
// directly grants no new privilege — it is the same channel `herdr agent list`
// uses, minus the child process. What it buys:
//
//   - no process per call (nothing to spawn, nothing to reap);
//   - errors arrive as JSON-RPC error objects (code + message) instead of an
//     exit code plus whatever the CLI printed on stderr;
//   - the socket is discoverable from the environment, so a roostd started by a
//     GUI (Dock / launchd / a systemd user unit with a minimal environment) can
//     still find a server whose variables it never inherited.
//
// This package is transport only. What a call *means* (list, transcript,
// prompt, probe-workspace policy) belongs to internal/agent/herdr.
//
// Discovery order (first match wins, docs/M6-H2.md §1):
//
//  1. $HERDR_SOCKET_PATH           explicit path, used verbatim
//  2. $HERDR_SOCKET                explicit path, used verbatim
//  3. $HERDR_SESSION=<name>        <config>/herdr/sessions/<name>/herdr.sock
//  4. (nothing set)                <config>/herdr/herdr.sock, if it exists
//  5. login shell fallback         $SHELL -lc 'printf %s "$HERDR_SOCKET_PATH"'
//
// <config> is $XDG_CONFIG_HOME, %APPDATA% on Windows, else ~/.config.
//
// The login-shell fallback (Alma's trick) exists for one reason: a GUI launch
// does not source the user's shell profile, so the variables herdr's own
// integration exports are simply absent. It is read-only — it prints one
// variable and exits; it writes no file, installs nothing and is bounded by a
// 2 s timeout.
package herdr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Environment variables herdr's own integration exports.
const (
	EnvSocketPath = "HERDR_SOCKET_PATH"
	EnvSocket     = "HERDR_SOCKET"
	EnvSession    = "HERDR_SESSION"
)

// loginShellTimeout bounds the one login-shell probe. A shell that has not
// printed one variable in 2 s is not going to.
const loginShellTimeout = 2 * time.Second

// ErrUnavailable means "there is no herdr socket to talk to right now". Callers
// treat it as "fall back to the CLI", not as a failure of the user's setup: a
// GUI launch with no environment, a server that is not running, or a platform
// this transport cannot dial all land here.
var ErrUnavailable = errors.New("herdr: socket unavailable")

// Endpoint is one resolved socket.
type Endpoint struct {
	// Path is a unix socket path, or a Windows named pipe name.
	Path string
	// Source is the discovery rule that produced Path: "HERDR_SOCKET_PATH",
	// "HERDR_SOCKET", "HERDR_SESSION", "default" or "login-shell". It is
	// reported so a log can say *why* a given socket was used.
	Source string
	// Explicit is true when the path came from an environment variable. An
	// explicit path is authoritative: it is never replaced by the default
	// socket, because silently talking to a different session than the one the
	// caller named would be worse than failing.
	Explicit bool
	// Missing is true when an explicit path does not exist on disk. It matters
	// for the CLI fallback: handing herdr's own client a path that is not there
	// reproduces the same failure, so the variable is dropped for that child
	// (see Adapter.cliEnv).
	Missing bool
}

func (e Endpoint) String() string {
	if e.Path == "" {
		return "(none)"
	}
	return e.Path + " (" + e.Source + ")"
}

// Discover resolves the socket path. It returns ErrUnavailable (wrapped) when
// nothing answers, and the error names every path that was tried.
func Discover(ctx context.Context) (Endpoint, error) {
	if ep, ok := explicitEndpoint(); ok {
		return ep, nil
	}

	def, err := defaultSocketPath()
	if err != nil {
		return Endpoint{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if fileExists(def) {
		return Endpoint{Path: def, Source: "default"}, nil
	}

	// Nothing on disk: the one login-shell attempt (Alma's approach for a GUI
	// launch that did not inherit the environment).
	if path := loginShellSocket(ctx); path != "" && fileExists(path) {
		return Endpoint{Path: path, Source: "login-shell"}, nil
	}

	return Endpoint{}, fmt.Errorf("%w: no socket at %s and %s is not set in a login shell",
		ErrUnavailable, def, EnvSocketPath)
}

// explicitEndpoint applies rules 1-3: an environment variable names the socket
// and wins outright.
func explicitEndpoint() (Endpoint, bool) {
	for _, env := range []string{EnvSocketPath, EnvSocket} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return Endpoint{Path: v, Source: env, Explicit: true, Missing: !fileExists(v)}, true
		}
	}
	if name := strings.TrimSpace(os.Getenv(EnvSession)); name != "" {
		if runtime.GOOS == "windows" {
			// Untested here (this transport only dials unix sockets); a wrong
			// guess fails at Dial and the adapter falls back to the CLI, which
			// is what herdr's own Windows support uses.
			return Endpoint{Path: `\\.\pipe\herdr-` + name, Source: EnvSession, Explicit: true}, true
		}
		cfg, err := configDir()
		if err != nil {
			return Endpoint{}, false
		}
		path := filepath.Join(cfg, "herdr", "sessions", name, "herdr.sock")
		return Endpoint{
			Path:     path,
			Source:   EnvSession,
			Explicit: true,
			Missing:  !fileExists(path),
		}, true
	}
	return Endpoint{}, false
}

// defaultSocketPath is herdr's default session socket.
func defaultSocketPath() (string, error) {
	if runtime.GOOS == "windows" {
		return `\\.\pipe\herdr`, nil
	}
	cfg, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfg, "herdr", "herdr.sock"), nil
}

// configDir is herdr's config root: $XDG_CONFIG_HOME, %APPDATA% on Windows,
// else ~/.config.
func configDir() (string, error) {
	if v := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); v != "" && filepath.IsAbs(v) {
		return v, nil
	}
	if runtime.GOOS == "windows" {
		if v := strings.TrimSpace(os.Getenv("APPDATA")); v != "" {
			return v, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate config dir: %w", err)
	}
	return filepath.Join(home, ".config"), nil
}

// loginShellSocket asks the user's login shell what HERDR_SOCKET_PATH is.
//
// Read-only by construction: the command prints one variable, the child gets no
// stdin, its stderr is discarded, and the whole thing is killed after 2 s. No
// file is read or written beyond what the shell's own profile does when the
// user opens a terminal.
func loginShellSocket(ctx context.Context) string {
	if runtime.GOOS == "windows" {
		return "" // no $SHELL / -lc convention to rely on
	}
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		shell = "/bin/sh"
	}
	if _, err := exec.LookPath(shell); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, loginShellTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-lc", `printf %s "$HERDR_SOCKET_PATH"`)
	cmd.Stdin = nil // /dev/null
	cmd.Stderr = nil
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// fileExists reports whether path names something we can dial.
func fileExists(path string) bool {
	if path == "" {
		return false
	}
	if runtime.GOOS == "windows" {
		// Named pipes are not files; let Dial decide.
		return strings.HasPrefix(path, `\\.\pipe\`)
	}
	_, err := os.Stat(path)
	return err == nil
}
