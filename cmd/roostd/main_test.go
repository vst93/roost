package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

// captureStdout runs fn with os.Stdout redirected, and returns what it printed.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	orig := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	runErr := fn()
	w.Close()
	out := <-done
	return out, runErr
}

// TestVersionIsAnswerable: a downloaded binary has to say which build it is,
// because scripts/dist.sh stamps version with -X main.version and /healthz, the
// serve banner and `roostd version` must all agree on it.
func TestVersionIsAnswerable(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		out, err := captureStdout(t, func() error { return run([]string{arg}) })
		if err != nil {
			t.Fatalf("run(%q): %v", arg, err)
		}
		want := "roostd " + version + "\n"
		if out != want {
			t.Errorf("run(%q) printed %q, want %q", arg, out, want)
		}
	}
}

// TestVersionIsStampedAtLinkTime holds the release path: the variable must not
// be a const, or -X main.version would silently do nothing and every shipped
// binary would report the source's dev string.
func TestVersionIsStampedAtLinkTime(t *testing.T) {
	before := version
	version = "9.9.9-stamped"
	defer func() { version = before }()
	out, err := captureStdout(t, func() error { return run([]string{"version"}) })
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out, "9.9.9-stamped") {
		t.Fatalf("version is not overridable at build time: %q", out)
	}
}
