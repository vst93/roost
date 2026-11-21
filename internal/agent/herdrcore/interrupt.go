package herdrcore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
)

// Interrupt stops the program a herdr-core terminal is running: F3's Stop, on
// the core instead of on Hermes.
//
// It goes through the core's own verb rather than `terminal.keys` with a
// ctrl+c: `terminal.interrupt` is hc's *observed* stop (it presses esc or
// ctrl+c depending on whether the program reports status, watches for an effect
// for a while, and answers what it saw), and pressing keys by hand would throw
// that observation away and leave roost claiming a stop it never saw.
//
// Measured on hc 0.1.21 (docs/M187-C6.md §2):
//
//	→ {"jsonrpc":"2.0","id":"i1","method":"terminal.interrupt","params":{"terminal":"t1","timeout":5}}
//	← {"jsonrpc":"2.0","id":"i1","result":{"key":"ctrl+c","outcome":"exited"}}
//
// The gate is Send's gate, for Send's reason (D0 rule 6): a core terminal is a
// live program a person is using, and a stop key is a write like any other. roost
// presses it only in a terminal carrying exactly the probe workspace, checked
// against the core's own `terminal.get` answer at the moment of the press. A
// terminal the caller cannot prove is a probe terminal is refused with zero
// bytes written — "it did not say it is mine" is not consent.
//
// Nothing is escalated: hc's own contract says "never escalates", and roost does
// not escalate behind it (a SIGKILL from a client would be a write the core never
// promised to make). When the key does not work, roost says so and stops.

// DefaultInterruptTimeout is how long the core is asked to watch for an effect.
// hc's own default is the same 10 s; naming it here keeps the number in one
// place, and the hub's 30 s interrupt budget stays above it (plus the dial).
const DefaultInterruptTimeout = 10 * time.Second

// interruptParams is `terminal.interrupt` on hc 0.1.21 (`hc schema`):
//
//	{"terminal":"t7","timeout":10}
//
// `timeout` is "seconds to watch for an effect", not a bound on the key press.
type interruptParams struct {
	Terminal string  `json:"terminal"`
	Timeout  float64 `json:"timeout,omitempty"`
}

// interruptResult is the core's InterruptResult:
//
//	{"key":"ctrl+c","outcome":"exited"}
//
// key is the key the core chose (esc for programs that report status, else
// ctrl+c); outcome is one of stopped / exited / still_working / unknown.
type interruptResult struct {
	Key     string `json:"key"`
	Outcome string `json:"outcome"`
}

// Interrupt implements agent.Interrupter for herdr-core: the error is the whole
// answer, for callers that only want "did it stop".
func (a *Adapter) Interrupt(ctx context.Context, sessionID string) error {
	_, err := a.InterruptWithReport(ctx, sessionID)
	return err
}

// InterruptWithReport is the same press, plus the core's own account of it: the
// key it chose and the outcome it observed. A caller that reports to a person
// should use this one — dropping the pair turns "pressed esc, it exited" into a
// bare "ok", and the person can no longer tell a stop that took from one that
// did not (docs/M188-C7.md §2.5).
func (a *Adapter) InterruptWithReport(ctx context.Context, sessionID string) (agent.InterruptReport, error) {
	var none agent.InterruptReport
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return none, errors.New("herdr-core: interrupt: terminal id is required")
	}
	probe := strings.TrimSpace(a.ProbeWorkspace)
	if probe == "" {
		return none, errors.New("herdr-core: refusing to interrupt: no probe workspace was named. " +
			"roost only stops a terminal labelled `" + WorkspaceLabel + "=<workspace>` " +
			"(pass --probe-workspace <workspace>); a terminal you are working in is never a target")
	}

	// The same check Send makes, at the same moment: the core's own answer.
	var got struct {
		Address string            `json:"address"`
		State   string            `json:"state"`
		Labels  map[string]string `json:"labels"`
	}
	if err := a.call(ctx, "terminal.get", map[string]any{"terminal": id}, &got); err != nil {
		if KindOf(err) == "not_found" {
			return none, &agent.NoSession{
				Msg: fmt.Sprintf("herdr-core: no terminal %q (the core knows the terminals `hc ls` shows)", id),
				Err: err,
			}
		}
		return none, err
	}
	if !strings.EqualFold(strings.TrimSpace(got.State), "live") {
		return none, fmt.Errorf("herdr-core: refusing to interrupt %q: it is not live (%s) — "+
			"there is nothing running in it to stop", id, stateWord(got.State))
	}
	if err := workspaceRefusal("interrupt", id, got.Labels, probe); err != nil {
		return none, err
	}

	// The core owns the wait; the client deadline is a little longer so the
	// core's own observation is what the caller reads, not a local deadline.
	timeout := DefaultInterruptTimeout
	callCtx, cancel := context.WithTimeout(ctx, timeout+5*time.Second)
	defer cancel()

	var res interruptResult
	if err := a.call(callCtx, "terminal.interrupt", interruptParams{
		Terminal: id,
		Timeout:  timeout.Seconds(),
	}, &res); err != nil {
		if KindOf(err) == "not_found" {
			return none, &agent.NoSession{
				Msg: fmt.Sprintf("herdr-core: no terminal %q (the core knows the terminals `hc ls` shows)", id),
				Err: err,
			}
		}
		return none, fmt.Errorf("herdr-core: terminal.interrupt %s: %w", id, err)
	}
	// The report travels even when the press did not work: "pressed esc, still
	// working" is the most useful thing a caller can be told.
	return agent.InterruptReport{Key: res.Key, Outcome: res.Outcome}, checkInterrupt(id, res, timeout)
}

// checkInterrupt turns the core's observation into roost's answer.
//
// Only the two outcomes that prove an effect are a success. "still_working" is
// the core saying the status did not change in the time it watched; "unknown" is
// the core saying the program does not report status, so it cannot tell. In both
// cases the key went in and nothing observable happened — reporting that as a
// clean stop would make the window say "stopped" about a program that is still
// running, which is exactly the claim docs/PRINCIPLES.md rule 9 forbids. The
// words are the core's own (key + outcome), so the person reads what happened
// rather than roost's guess.
func checkInterrupt(id string, res interruptResult, waited time.Duration) error {
	key := orWord(strings.TrimSpace(res.Key), "the stop key")
	switch strings.ToLower(strings.TrimSpace(res.Outcome)) {
	case "stopped", "exited":
		return nil
	case "still_working":
		return fmt.Errorf("herdr-core: pressed %s in %q but it is still working after %s (outcome still_working). "+
			"The program kept running: nothing was escalated (hc never escalates), so the stop did not take",
			key, id, waited)
	case "", "unknown":
		return fmt.Errorf("herdr-core: pressed %s in %q; the core watched %s and saw no effect "+
			"(outcome unknown: the program does not report status, so the core cannot say it stopped). "+
			"Read the terminal before pressing Stop again",
			key, id, waited)
	default:
		return fmt.Errorf("herdr-core: pressed %s in %q; the core reported outcome %q, which roost does not "+
			"know, so it cannot say the program stopped", key, id, res.Outcome)
	}
}
