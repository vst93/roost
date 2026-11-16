package cli

// The command line's exit contract (M81-C17). Before this file every failure was
// exit 1: `roostd sessions --help | grep limit` printed nothing (the flag
// package writes usage to stderr) and returned 1, and the same 1 meant "the
// agent was not there". A script cannot tell those apart.
//
// Three answers, one per kind of thing that went wrong:
//
//	0  it did what was asked — help included. `-h`/`--help` is a request, not a
//	   failure, and its text belongs on stdout where a pipe can read it.
//	2  the command line could not be read: no subcommand, an unknown subcommand,
//	   an unknown flag, a flag whose value will not parse. Nothing ran.
//	1  the command ran (or tried to) and failed — including a missing required
//	   flag, whose sentence names the flag that is missing.
//
// The rule for 2 is deliberately narrow: only the flag parser and the router own
// it, so "roostd could not start" and "roostd started and lost" stay separable.
// A command's own refusals ("transcript: --id is required") keep 1.

import (
	"errors"
	"flag"
	"io"
	"os"
)

// usageError marks an error the command line itself caused (exit 2).
type usageError struct{ err error }

func (e *usageError) Error() string { return e.err.Error() }
func (e *usageError) Unwrap() error { return e.err }

// isUsageError reports whether err came from reading the command line.
func isUsageError(err error) bool {
	var u *usageError
	return errors.As(err, &u)
}

// ExitCode is what cmd/roostd exits with for one Run error. It is exported so
// the exit contract is testable without calling os.Exit (cmd/roostd/main_test.go).
func ExitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case isUsageError(err):
		return 2
	}
	return 1
}

// parseFlags runs one subcommand's flags under that contract.
//
// done=true means the command must return nil immediately: `-h`/`--help` was
// asked for, its usage is already on stdout. flag's own printing is muted for
// the two error paths only, so both branches write their text exactly once, to
// the stream that belongs to them (stdout: help, stderr: a complaint).
func parseFlags(fs *flag.FlagSet, args []string) (done bool, err error) {
	// Every path below prints what it wants; the flag package must not print
	// first (it would put usage on stderr even for --help).
	fs.SetOutput(io.Discard)
	parseErr := fs.Parse(args)
	switch {
	case errors.Is(parseErr, flag.ErrHelp):
		fs.SetOutput(os.Stdout)
		fs.Usage()
		return true, nil
	case parseErr != nil:
		// The complaint itself is main's line ("roostd: <what>"), so this path
		// prints only the flags; otherwise a typo is reported twice.
		fs.SetOutput(os.Stderr)
		fs.Usage()
		return false, &usageError{parseErr}
	}
	fs.SetOutput(os.Stderr)
	return false, nil
}
