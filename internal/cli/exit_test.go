package cli

// The exit contract (M81-C17, internal/cli/flags.go): 0 did it — help included,
// 2 the command line could not be read, 1 it ran and failed. The bug this file
// pins: every `roostd <cmd> --help` printed its flags to stderr (so
// `roostd serve --help | grep token` was empty), exited 1, and added a
// "roostd: flag: help requested" line — the same code as "the agent is not
// there".

import (
	"io"
	"os"
	"strings"
	"testing"
)

// capture runs fn with both streams redirected and returns what each got.
func capture(t *testing.T, fn func() error) (stdout, stderr string, err error) {
	t.Helper()
	outR, outW, perr := os.Pipe()
	if perr != nil {
		t.Fatalf("pipe: %v", perr)
	}
	errR, errW, perr := os.Pipe()
	if perr != nil {
		t.Fatalf("pipe: %v", perr)
	}
	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	defer func() { os.Stdout, os.Stderr = origOut, origErr }()

	outCh, errCh := make(chan string, 1), make(chan string, 1)
	go func() { b, _ := io.ReadAll(outR); outCh <- string(b) }()
	go func() { b, _ := io.ReadAll(errR); errCh <- string(b) }()

	err = fn()
	outW.Close()
	errW.Close()
	return <-outCh, <-errCh, err
}

// subcommands is every name the router dispatches. A new subcommand added
// without a line here is a hole in the contract, so it is spelled out.
var subcommands = []string{
	"connect", "sessions", "transcript", "search", "send", "serve",
	"agents", "approvals", "approve", "interrupt", "token",
}

// TestHelpIsAnAnswerNotAFailure walks every subcommand with --help and -h.
func TestHelpIsAnAnswerNotAFailure(t *testing.T) {
	for _, cmd := range subcommands {
		for _, flag := range []string{"--help", "-h"} {
			stdout, stderr, err := capture(t, func() error { return Run([]string{cmd, flag}) })
			if err != nil {
				t.Errorf("%s %s: returned %v, want nil (help is not a failure)", cmd, flag, err)
			}
			if code := ExitCode(err); code != 0 {
				t.Errorf("%s %s: exit %d, want 0", cmd, flag, code)
			}
			if stderr != "" {
				t.Errorf("%s %s: wrote %q to stderr, want nothing", cmd, flag, clip(stderr))
			}
			// Each command's flag set is named after it, and flag's own usage
			// header is what a person greps for.
			if want := "Usage of " + cmd + ":"; !strings.Contains(stdout, want) {
				t.Errorf("%s %s: stdout has no %q: %q", cmd, flag, want, clip(stdout))
			}
		}
	}
}

// TestTopLevelHelpGoesToStdout: `roostd --help | less` and `roostd help` used
// to be empty, because the prose went to stderr even though the exit was 0.
func TestTopLevelHelpGoesToStdout(t *testing.T) {
	for _, arg := range []string{"--help", "-h", "help"} {
		stdout, stderr, err := capture(t, func() error { return Run([]string{arg}) })
		if err != nil {
			t.Fatalf("Run(%q): %v", arg, err)
		}
		if stderr != "" {
			t.Errorf("Run(%q) wrote %q to stderr, want nothing", arg, clip(stderr))
		}
		for _, want := range []string{"roostd — roost hub", "roostd serve"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("Run(%q) help does not mention %q", arg, want)
			}
		}
	}
}

// TestUsageErrorsExitTwo: nothing ran, so the code must not be 1 ("it ran and
// failed"). Run prints the usage it can; the one-line complaint is main's
// ("roostd: <err>"), so the message half is asserted on the error.
func TestUsageErrorsExitTwo(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		want  string // the sentence main prefixes with "roostd: "
		usage bool   // does this path also print the flags it knows?
	}{
		{"no subcommand", nil, "missing subcommand", true},
		{"unknown subcommand", []string{"bogus"}, `unknown subcommand "bogus"`, true},
		{"unknown flag", []string{"sessions", "--bogus"}, "flag provided but not defined: -bogus", true},
		{"flag value will not parse", []string{"sessions", "--limit", "abc"}, `invalid value "abc" for flag -limit`, true},
		{"token action typo", []string{"token", "rotat"}, `token: unknown action "rotat"`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stdout, stderr, err := capture(t, func() error { return Run(c.args) })
			if err == nil {
				t.Fatalf("Run(%v) returned nil, want a usage error", c.args)
			}
			if code := ExitCode(err); code != 2 {
				t.Errorf("Run(%v): exit %d, want 2 (err %v)", c.args, code, err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("Run(%v): error is %q, want it to contain %q", c.args, err.Error(), c.want)
			}
			if stdout != "" {
				t.Errorf("Run(%v) wrote %q to stdout, want nothing", c.args, clip(stdout))
			}
			if got := strings.Contains(stderr, "Usage of ") || strings.Contains(stderr, "roostd — roost hub"); got != c.usage {
				t.Errorf("Run(%v) printed usage = %v, want %v: %q", c.args, got, c.usage, clip(stderr))
			}
		})
	}
}

// TestACommandsOwnRefusalStaysOne: only the flag parser and the router own 2.
// A command that started and said no is 1, and its sentence names the flag —
// that is the distinction the contract buys.
func TestACommandsOwnRefusalStaysOne(t *testing.T) {
	stdout, _, err := capture(t, func() error { return Run([]string{"transcript"}) })
	if err == nil {
		t.Fatal("transcript with no flags returned nil, want its own refusal")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("transcript with no flags: exit %d, want 1 (err %v)", code, err)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", clip(stdout))
	}
	if !strings.Contains(err.Error(), "--id is required") {
		t.Errorf("error does not name the missing flag: %q", err.Error())
	}
}

// TestVersionIsStillZero guards the seam this round touched: a successful
// command is 0, and it prints on stdout.
func TestVersionIsStillZero(t *testing.T) {
	stdout, stderr, err := capture(t, func() error { return Run([]string{"version"}) })
	if err != nil || ExitCode(err) != 0 {
		t.Fatalf("version: err %v, exit %d", err, ExitCode(err))
	}
	if stderr != "" || !strings.HasPrefix(stdout, "roostd ") {
		t.Errorf("version: stdout %q stderr %q", clip(stdout), clip(stderr))
	}
}

// clip keeps failure messages readable (the top-level help is 7.6 KB).
func clip(s string) string {
	if len(s) > 160 {
		return s[:160] + "…"
	}
	return s
}
