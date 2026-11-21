package herdrcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/herdrcore/hctest"
)

// newInterruptCore is a stand-in core with one probe terminal (`t1`, labelled
// with the probe workspace), one terminal of the user's (`t2`, no label, live),
// one finished probe terminal (`t9`) and an unknown address.
//
// The answers are the shapes measured on hc 0.1.21 (docs/M187-C6.md §2):
// `terminal.interrupt` → {"key":"ctrl+c","outcome":"exited"}.
func newInterruptCore(t *testing.T, outcome, key string) (*Adapter, *hctest.Core, *[]string) {
	t.Helper()
	calls := &[]string{}
	c := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		*calls = append(*calls, method)
		switch method {
		case "terminal.get":
			var p struct {
				Terminal string `json:"terminal"`
			}
			_ = json.Unmarshal(params, &p)
			switch p.Terminal {
			case "t1":
				return map[string]any{
					"address": "t1", "name": "probe", "state": "live",
					"labels": map[string]string{WorkspaceLabel: "ws-probe"},
				}, nil
			case "t2":
				return map[string]any{
					"address": "t2", "name": "mine", "state": "live",
					"labels": map[string]string{},
				}, nil
			case "t9":
				return map[string]any{
					"address": "t9", "name": "done", "state": "finished",
					"labels": map[string]string{WorkspaceLabel: "ws-probe"},
				}, nil
			}
			return nil, &hctest.Error{Code: -32000, Message: "no terminal \"" + p.Terminal + "\"",
				Kind: "not_found", Hint: "see `hc ls --all`"}
		case "terminal.interrupt":
			return map[string]any{"key": orWord(key, "ctrl+c"), "outcome": orWord(outcome, "stopped")}, nil
		}
		return map[string]any{}, nil
	})
	a, err := Open(c.Path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	a.ProbeWorkspace = "ws-probe"
	t.Cleanup(func() { _ = a.Close() })
	return a, c, calls
}

func sent(calls []string, method string) bool {
	for _, m := range calls {
		if m == method {
			return true
		}
	}
	return false
}

// TestCapabilitiesAdvertiseInterrupt: the bit is what makes a window draw Stop.
// Without it the core's stop exists but no client can find out (M25-I1).
func TestCapabilitiesAdvertiseInterrupt(t *testing.T) {
	a, _, _ := newInterruptCore(t, "stopped", "ctrl+c")
	if got := a.Capabilities(); got&agent.CapInterrupt == 0 {
		t.Fatalf("capabilities = %v, want interrupt in it", got)
	}
}

// TestInterruptRefusesWithoutAProbeWorkspace: no probe workspace means no writes
// at all, and the refusal happens before anything is sent to the core.
func TestInterruptRefusesWithoutAProbeWorkspace(t *testing.T) {
	a, core, calls := newInterruptCore(t, "stopped", "ctrl+c")
	a.ProbeWorkspace = ""
	err := a.Interrupt(context.Background(), "t1")
	if err == nil || !strings.Contains(err.Error(), "no probe workspace") {
		t.Fatalf("err = %v, want a no-probe-workspace refusal", err)
	}
	if len(core.Frames()) != 0 {
		t.Fatalf("frames = %v, want none: a refused write must not reach the core", core.Frames())
	}
	if sent(*calls, "terminal.interrupt") {
		t.Fatal("terminal.interrupt was called for a terminal with no probe workspace")
	}
}

// TestInterruptChecksTheCoresOwnLabels: the gate is on `terminal.get`'s answer,
// not on the list a client holds. t2 is live but carries no workspace label.
func TestInterruptChecksTheCoresOwnLabels(t *testing.T) {
	a, _, calls := newInterruptCore(t, "stopped", "ctrl+c")
	err := a.Interrupt(context.Background(), "t2")
	if err == nil || !strings.Contains(err.Error(), "not the probe workspace") {
		t.Fatalf("err = %v, want a workspace refusal", err)
	}
	if sent(*calls, "terminal.interrupt") {
		t.Fatal("terminal.interrupt was called for the user's terminal")
	}
}

// TestInterruptFinishedTerminalRefuses: there is nothing running, so pressing a
// key would be a lie. The core would answer `finished`; roost says it first.
func TestInterruptFinishedTerminalRefuses(t *testing.T) {
	a, _, calls := newInterruptCore(t, "stopped", "ctrl+c")
	err := a.Interrupt(context.Background(), "t9")
	if err == nil || !strings.Contains(err.Error(), "not live") {
		t.Fatalf("err = %v, want a not-live refusal", err)
	}
	if sent(*calls, "terminal.interrupt") {
		t.Fatal("terminal.interrupt was called for a finished terminal")
	}
}

// TestInterruptUnknownTerminalIsNoSession: the hub answers 404 for this, not 502.
func TestInterruptUnknownTerminalIsNoSession(t *testing.T) {
	a, _, _ := newInterruptCore(t, "stopped", "ctrl+c")
	err := a.Interrupt(context.Background(), "t404")
	var ns *agent.NoSession
	if !errors.As(err, &ns) {
		t.Fatalf("err = %v (%T), want *agent.NoSession", err, err)
	}
}

// TestInterruptAsksTheCoreToWatchAndAcceptsStopped: the call carries the
// terminal and a watch window, and a proven stop is a success.
func TestInterruptAsksTheCoreToWatchAndAcceptsStopped(t *testing.T) {
	a, core, _ := newInterruptCore(t, "stopped", "esc")
	if err := a.Interrupt(context.Background(), "t1"); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	var frame struct {
		Method string `json:"method"`
		Params struct {
			Terminal string  `json:"terminal"`
			Timeout  float64 `json:"timeout"`
		} `json:"params"`
	}
	found := false
	for _, line := range core.Frames() {
		if !strings.Contains(line, "terminal.interrupt") {
			continue
		}
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("frame %q: %v", line, err)
		}
		found = true
	}
	if !found {
		t.Fatalf("no terminal.interrupt frame in %v", core.Frames())
	}
	if frame.Params.Terminal != "t1" {
		t.Fatalf("terminal = %q, want t1", frame.Params.Terminal)
	}
	if frame.Params.Timeout != DefaultInterruptTimeout.Seconds() {
		t.Fatalf("timeout = %v, want %v", frame.Params.Timeout, DefaultInterruptTimeout.Seconds())
	}
}

// TestInterruptExitedIsAStop: a program that exited did stop.
func TestInterruptExitedIsAStop(t *testing.T) {
	a, _, _ := newInterruptCore(t, "exited", "ctrl+c")
	if err := a.Interrupt(context.Background(), "t1"); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
}

// TestInterruptStillWorkingIsReported: the core watched and the status did not
// change. That is not a stop, and the sentence carries the core's key + outcome.
func TestInterruptStillWorkingIsReported(t *testing.T) {
	a, _, _ := newInterruptCore(t, "still_working", "ctrl+c")
	err := a.Interrupt(context.Background(), "t1")
	if err == nil {
		t.Fatal("Interrupt = nil, want still_working reported")
	}
	for _, want := range []string{"still_working", "ctrl+c", "never escalates"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want %q in it", err, want)
		}
	}
}

// TestInterruptNoEffectIsNotCalledStopped: "unknown" means the program does not
// report status and the core saw nothing. roost says exactly that instead of
// claiming a stop it cannot see.
func TestInterruptNoEffectIsNotCalledStopped(t *testing.T) {
	a, _, _ := newInterruptCore(t, "unknown", "ctrl+c")
	err := a.Interrupt(context.Background(), "t1")
	if err == nil {
		t.Fatal("Interrupt = nil, want the unknown outcome reported")
	}
	for _, want := range []string{"ctrl+c", "does not report status", "cannot say it stopped"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want %q in it", err, want)
		}
	}
}

// TestInterruptUnknownOutcomeIsReported: a word roost has never seen is passed
// through instead of being folded into success or failure.
func TestInterruptUnknownOutcomeIsReported(t *testing.T) {
	a, _, _ := newInterruptCore(t, "self_destructed", "ctrl+c")
	err := a.Interrupt(context.Background(), "t1")
	if err == nil || !strings.Contains(err.Error(), "self_destructed") {
		t.Fatalf("err = %v, want the core's own outcome word in it", err)
	}
}
// TestInterruptReportCarriesTheCoresOwnWords: the core answers which key it
// pressed and what it saw. A caller that reports to a person needs both, so the
// reporting half hands them back — including when the press did not work, where
// "pressed esc, still working" is the most useful sentence there is.
func TestInterruptReportCarriesTheCoresOwnWords(t *testing.T) {
	a, _, _ := newInterruptCore(t, "exited", "esc")
	rep, err := a.InterruptWithReport(context.Background(), "t1")
	if err != nil {
		t.Fatalf("InterruptWithReport: %v", err)
	}
	if rep.Key != "esc" || rep.Outcome != "exited" {
		t.Fatalf("report = %+v, want the core's key and outcome", rep)
	}

	// A press that did not take still reports what happened, together with the
	// error: the two are not alternatives.
	b, _, _ := newInterruptCore(t, "still_working", "esc")
	rep, err = b.InterruptWithReport(context.Background(), "t1")
	if err == nil {
		t.Fatal("InterruptWithReport = nil error, want still_working reported")
	}
	if rep.Key != "esc" || rep.Outcome != "still_working" {
		t.Fatalf("report = %+v, want the core's key and outcome next to the error", rep)
	}

	// The plain Interrupter method is the same press with the error only, so a
	// caller that does not want the detail does not get a different answer.
	c, _, _ := newInterruptCore(t, "exited", "esc")
	if err := c.Interrupt(context.Background(), "t1"); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
}

// TestInterruptReportIsEmptyWhenNothingWasPressed: a refusal must not carry a
// key it never sent — that would be roost inventing a press.
func TestInterruptReportIsEmptyWhenNothingWasPressed(t *testing.T) {
	a, _, _ := newInterruptCore(t, "exited", "esc")
	a.ProbeWorkspace = ""
	rep, err := a.InterruptWithReport(context.Background(), "t1")
	if err == nil {
		t.Fatal("InterruptWithReport = nil error, want the refusal")
	}
	if rep.Key != "" || rep.Outcome != "" {
		t.Fatalf("report = %+v, want empty: no key was pressed", rep)
	}
}
