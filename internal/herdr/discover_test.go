package herdr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// clearHerdrEnv blanks the three herdr variables so a developer machine that
// really is inside herdr does not decide the test's outcome.
func clearHerdrEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{EnvSocketPath, EnvSocket, EnvSession} {
		t.Setenv(k, "")
	}
}

// shellScript writes a stand-in $SHELL that prints path (and, when marker is
// set, appends to it so a test can prove the shell never ran).
func shellScript(t *testing.T, path, marker string) string {
	t.Helper()
	body := "#!/bin/sh\n"
	if marker != "" {
		body += "printf ran >>" + marker + "\n"
	}
	if path != "" {
		body += "printf %s " + path + "\n"
	}
	body += "exit 0\n"
	script := filepath.Join(t.TempDir(), "login-shell")
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatalf("write shell: %v", err)
	}
	return script
}

func TestDiscoverExplicitPathWins(t *testing.T) {
	clearHerdrEnv(t)
	t.Setenv(EnvSocketPath, "/tmp/from-path.sock")
	t.Setenv(EnvSocket, "/tmp/from-socket.sock")

	ep, err := Discover(context.Background())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if ep.Path != "/tmp/from-path.sock" || ep.Source != EnvSocketPath || !ep.Explicit {
		t.Fatalf("endpoint = %+v", ep)
	}
}

func TestDiscoverSocketEnv(t *testing.T) {
	clearHerdrEnv(t)
	t.Setenv(EnvSocket, "/tmp/from-socket.sock")

	ep, err := Discover(context.Background())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if ep.Path != "/tmp/from-socket.sock" || ep.Source != EnvSocket {
		t.Fatalf("endpoint = %+v", ep)
	}
}

func TestDiscoverNamedSession(t *testing.T) {
	clearHerdrEnv(t)
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv(EnvSession, "work")

	ep, err := Discover(context.Background())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	want := filepath.Join(cfg, "herdr", "sessions", "work", "herdr.sock")
	if ep.Path != want || ep.Source != EnvSession {
		t.Fatalf("endpoint = %+v, want %s", ep, want)
	}
}

func TestDiscoverDefaultSession(t *testing.T) {
	clearHerdrEnv(t)
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	sock := filepath.Join(cfg, "herdr", "herdr.sock")
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatalf("touch socket: %v", err)
	}
	// A login shell that would prove it ran must not be needed.
	marker := filepath.Join(t.TempDir(), "ran")
	t.Setenv("SHELL", shellScript(t, "/tmp/elsewhere.sock", marker))

	ep, err := Discover(context.Background())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if ep.Path != sock || ep.Source != "default" || ep.Explicit {
		t.Fatalf("endpoint = %+v", ep)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the login shell ran even though the default socket exists")
	}
}

// An explicit path is authoritative: a missing $HERDR_SOCKET_PATH must not be
// silently replaced by the default socket (that would talk to another session).
func TestDiscoverExplicitMissingIsNotReplaced(t *testing.T) {
	clearHerdrEnv(t)
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	sock := filepath.Join(cfg, "herdr", "herdr.sock")
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatalf("touch: %v", err)
	}
	t.Setenv(EnvSocketPath, "/nonexistent")

	ep, err := Discover(context.Background())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if ep.Path != "/nonexistent" {
		t.Fatalf("endpoint = %+v, want the explicit path", ep)
	}
}

// Nothing on disk: the one login-shell attempt finds the variable a GUI launch
// did not inherit.
func TestDiscoverLoginShellFallback(t *testing.T) {
	clearHerdrEnv(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no socket there
	sock := filepath.Join(t.TempDir(), "from-login.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatalf("touch: %v", err)
	}
	t.Setenv("SHELL", shellScript(t, sock, ""))

	ep, err := Discover(context.Background())
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if ep.Path != sock || ep.Source != "login-shell" {
		t.Fatalf("endpoint = %+v", ep)
	}
}

// No socket anywhere and a login shell that prints nothing: ErrUnavailable, so
// the adapter falls back to the CLI.
func TestDiscoverUnavailable(t *testing.T) {
	clearHerdrEnv(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SHELL", "/bin/false")

	_, err := Discover(context.Background())
	if err == nil {
		t.Fatal("want an error")
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
}
