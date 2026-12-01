package adapter

import (
	"context"
	"errors"
	"testing"

	"github.com/vst93/roost/internal/core"
)

// This package is the contract every connection implements, and its own errors
// are what the app turns into sentences a person reads. It is the one package
// among the adapters with no test of its own — the adapters test themselves, but
// nothing holds the contract's guarantees:
//
//   - Each optional interface is separate, so a read-only connection never has to
//     grow a method that can only say "unsupported".
//   - Every error unwraps to the error underneath it, because the app classifies
//     with errors.Is/As and an opaque wrapper would turn a 401 into "unknown".
//   - IsUnsupported and IsNoSession recognise their own type through a wrapper,
//     which is how the app tells "this runtime cannot" from "that session is
//     gone".
//   - Unavailable names the address, because that is the part of the message a
//     person can act on.

// A read-only adapter must not be forced to implement the write surface: this
// type implements Adapter alone, and the assertion documents that it is a
// complete connection.
type readOnly struct{}

func (readOnly) Caps() core.Cap                                                { return core.CapList | core.CapRead }
func (readOnly) List(context.Context) ([]core.Session, error)                  { return nil, nil }
func (readOnly) Transcript(context.Context, string, int) ([]core.Event, error) { return nil, nil }
func (readOnly) Close() error                                                  { return nil }

func TestAReadOnlyConnectionIsComplete(t *testing.T) {
	var a Adapter = readOnly{}
	if !a.Caps().Has(core.CapList) || !a.Caps().Has(core.CapRead) {
		t.Fatalf("a read-only connection does not list and read: %v", a.Caps())
	}
	// The optional surfaces are interfaces of their own; a plain Adapter does not
	// satisfy them, which is what lets the app ask for what it needs instead of
	// trusting a capability bit.
	if _, ok := a.(Sender); ok {
		t.Error("a read-only connection satisfied Sender without implementing it")
	}
	if _, ok := a.(Approver); ok {
		t.Error("a read-only connection satisfied Approver without implementing it")
	}
	if _, ok := a.(ScreenReader); ok {
		t.Error("a read-only connection satisfied ScreenReader without implementing it")
	}
}

// The app classifies errors with errors.Is and errors.As; a wrapper that hides
// the cause turns a 401 into "cause unknown", which is the one answer the
// diagnostics try never to give when a cause is known.
func TestErrorsKeepTheirCause(t *testing.T) {
	sentinel := errors.New("dial tcp: connection refused")
	un := &Unavailable{Addr: "http://127.0.0.1:9119", Err: sentinel}
	if !errors.Is(un, sentinel) {
		t.Error("Unavailable does not unwrap to its cause")
	}
	if got := un.Error(); got == "" || !contains(got, "127.0.0.1:9119") {
		t.Errorf("Unavailable does not name the address a person can act on: %q", got)
	}

	noSess := &NoSession{ID: "s7", Err: sentinel}
	if !errors.Is(noSess, sentinel) {
		t.Error("NoSession does not unwrap to its cause")
	}
	if !contains(noSess.Error(), "s7") {
		t.Errorf("NoSession does not name the session: %q", noSess.Error())
	}

	// An empty address must not produce ": cause" — the colon-only prefix is
	// noise that reads like a missing value.
	blank := &Unavailable{Err: sentinel}
	if got := blank.Error(); got != sentinel.Error() {
		t.Errorf("an Unavailable with no address reads %q, want the cause alone", got)
	}
}

func TestIsUnsupportedAndIsNoSessionSeeThroughWrappers(t *testing.T) {
	// The app wraps adapter errors with context; the predicates must still
	// recognise them, or "this runtime cannot" becomes "unknown failure".
	wrapped := func(err error) error { return errors.Join(errors.New("while listing"), err) }

	if !IsUnsupported(wrapped(&Unsupported{What: "search"})) {
		t.Error("IsUnsupported does not see through a wrapper")
	}
	if !IsNoSession(wrapped(&NoSession{ID: "s1"})) {
		t.Error("IsNoSession does not see through a wrapper")
	}
	if IsUnsupported(errors.New("something else")) {
		t.Error("IsUnsupported claimed a plain error")
	}
	if IsNoSession(errors.New("something else")) {
		t.Error("IsNoSession claimed a plain error")
	}
	// NoAsk is a sentinel, not a type, so a wrapper has to keep it visible too.
	if !errors.Is(wrapped(NoAsk), NoAsk) {
		t.Error("NoAsk is not visible through a wrapper")
	}
	if _, ok := wrapped(&Unsupported{What: "x"}).(*Unsupported); ok {
		t.Error("the wrapper returned the bare error, so this test proves nothing")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
