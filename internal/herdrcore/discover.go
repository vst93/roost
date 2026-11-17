// Package herdrcore is the herdr-core (hc) *transport*: how roost finds the
// core's own API socket and how it speaks OpenRPC over it.
//
// herdr-core is a different runtime from the Herdr TUI (docs/PLAN.md §1.1: they
// are two independent runtimes whose agents do not see each other), so this is a
// separate package from internal/herdr, not a mode of it. What they share is
// only the shape of the wire: newline-delimited JSON-RPC 2.0, one frame per
// line. What they do not share is everything else:
//
//   - method names (`terminal.list` here, `agent.list` there);
//   - the schema (`hc schema` prints OpenRPC; there is no CLI envelope);
//   - the socket path (`$XDG_RUNTIME_DIR/herdr-core/<session>.sock`);
//   - the status protocol (OSC 7501, reported by the program itself — no screen
//     detection, docs/PLAN.md §1.1).
//
// This package is transport only. What a call *means* (which terminal is a
// session, how a 7501 record maps onto roost's five states, what may be typed
// where) belongs to internal/agent/herdrcore.
//
// Discovery order (first match wins; measured on hc 0.1.21):
//
//  1. $HC_SOCKET                explicit path, used verbatim
//  2. $XDG_RUNTIME_DIR/herdr-core/<session>.sock
//  3. /run/user/<uid>/herdr-core/<session>.sock   (Linux without XDG_RUNTIME_DIR)
//
// <session> is $HC_SESSION, else "default". Nothing here reads a config file and
// nothing writes one: roost does not configure herdr-core, it only talks to a
// core the user already started (docs/PRINCIPLES.md rule 1).
package herdrcore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Environment variables herdr-core's own CLI reads.
const (
	EnvSocket  = "HC_SOCKET"
	EnvSession = "HC_SESSION"
	EnvRuntime = "XDG_RUNTIME_DIR"
)

// ErrUnavailable means "there is no herdr-core socket to talk to right now".
// It is not a failure of the user's setup: a core that was never started, a
// shell whose runtime dir differs from the core's, a platform this transport
// cannot dial. Every caller turns it into the one command that starts a core.
var ErrUnavailable = errors.New("herdr-core: socket unavailable")

// Endpoint is one resolved socket.
type Endpoint struct {
	// Path is the unix socket the core listens on.
	Path string
	// Session is the core session name ("default" unless HC_SESSION says
	// otherwise). herdr-core keeps one core per session.
	Session string
	// Source is the discovery rule that produced Path: "HC_SOCKET",
	// "XDG_RUNTIME_DIR" or "run-user". It is reported so a log can say *why*
	// this socket was used.
	Source string
	// Explicit is true when HC_SOCKET named the path. An explicit path is
	// authoritative: it is never replaced by the default one.
	Explicit bool
}

// String renders the endpoint for a log line.
func (e Endpoint) String() string {
	if e.Path == "" {
		return "(none)"
	}
	return e.Path + " (" + e.Source + ")"
}

// Discover resolves the core's socket path. It returns ErrUnavailable (wrapped)
// when nothing is there, and the error names the path it looked at.
func Discover() (Endpoint, error) {
	if p := strings.TrimSpace(os.Getenv(EnvSocket)); p != "" {
		return Endpoint{Path: p, Session: sessionName(), Source: EnvSocket, Explicit: true}, nil
	}
	dir, source, err := runtimeDir()
	if err != nil {
		return Endpoint{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	name := sessionName()
	path := filepath.Join(dir, "herdr-core", name+".sock")
	if !fileExists(path) {
		return Endpoint{}, fmt.Errorf("%w: no socket at %s (start it with `hc server start`, or set %s)",
			ErrUnavailable, path, EnvSocket)
	}
	return Endpoint{Path: path, Session: name, Source: source}, nil
}

// sessionName is the core session this shell talks to.
func sessionName() string {
	if v := strings.TrimSpace(os.Getenv(EnvSession)); v != "" {
		return v
	}
	return "default"
}

// runtimeDir resolves $XDG_RUNTIME_DIR, falling back to the Linux per-user
// runtime directory. On Windows this transport has no measured socket name, so
// it says so instead of guessing a pipe path that would fail confusingly.
func runtimeDir() (dir, source string, err error) {
	if v := strings.TrimSpace(os.Getenv(EnvRuntime)); v != "" {
		return v, EnvRuntime, nil
	}
	if runtime.GOOS == "windows" {
		return "", "", errors.New("this transport does not know herdr-core's Windows socket name (set HC_SOCKET)")
	}
	return fmt.Sprintf("/run/user/%d", os.Getuid()), "run-user", nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
