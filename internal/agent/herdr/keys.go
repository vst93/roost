package herdr

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/vst93/roost/internal/agent"
)

// The write half of "the terminal is still there" (docs/POSITIONING.md §1,
// option A: pane screen read + `send-keys`).
//
// Read.go answers "what did the program paint"; this file answers "type this
// into it". They are one feature seen from two sides, and both are the same
// primitive: herdr owns the pane, roost adds no pty, no wrapper, no attach.
//
// Why a keystroke path at all, when Send already types into a pane. A prompt
// belongs to an agent's turn: text in, a reply out, and `agent.prompt` is what
// submits it. A keystroke belongs to whatever the program is doing right now —
// a shell prompt waiting for a line, a TUI's picker wanting an arrow and an
// Enter, a `[y/N]` wanting one character. `agent.prompt` would refuse or
// mangle all three, because those screens have no turn to start. So this path
// uses the runtime's own `pane.send_input`, which takes text and named keys in
// one call: a line and its Enter land together, and a client cannot leave a
// half-typed line behind when the second call fails.
//
// What it does not change (docs/PRINCIPLES.md rule 6): the pane is the user's
// live terminal. All of Send's gates apply, unchanged —
//
//  1. ProbeWorkspace must be set (CLI: --probe-workspace). Empty means no I/O
//     at all, only an error that says why.
//  2. The target pane's workspace_id, as herdr reports it, must equal that
//     workspace. Checked against herdr's own answer, not against a pattern in
//     the id: a pane in the user's own workspace is refused even when the
//     caller passed that workspace's id by mistake.
//  3. Socket only. The CLI path (`herdr pane send-text`) types into whatever
//     pane it is handed, with no workspace check in front of it.
//  4. CallOnce. Retrying keystrokes types them twice.

const (
	// maxKeysText bounds one call's literal text. A keystroke path is for a
	// line, not for a paste of a file: the pane's own bracketed paste is the
	// tool for that, and a 100 KB "keystroke" would be a bulk write wearing a
	// terminal's clothes. Refused with the limit in the sentence rather than
	// silently truncated, which would type a different line than the one asked
	// for.
	maxKeysText = 2000
	// keysTimeout is the default deadline. Typing is not a turn: the runtime
	// answers when it has taken the input.
	keysTimeout = 10 * time.Second
)

// namedKeys is the closed set of key names this path accepts. Closed on
// purpose: the runtime reads a key name as a key combination, so an unknown
// word would either be refused upstream or, worse, interpreted as something
// else — and "ctrl+alt+f2" arriving as a keystroke nobody meant is exactly the
// kind of remote control roost does not do. A name that is not here is a 400
// with the list, not a guess.
//
// The set is what the desktop terminal view offers plus what a person needs to
// get out of a stuck prompt; growing it is a one-line change with a test.
var namedKeys = map[string]bool{
	"enter":     true,
	"return":    true, // herdr accepts both spellings; kept explicit
	"tab":       true,
	"esc":       true,
	"escape":    true,
	"space":     true,
	"backspace": true,
	"up":        true,
	"down":      true,
	"left":      true,
	"right":     true,
	"ctrl+c":    true,
	"ctrl+d":    true,
	"ctrl+l":    true,
}

// Keys implements agent.KeySender. It types into one pane inside the probe
// workspace and returns the terminal as it looked afterwards.
func (a *Adapter) Keys(ctx context.Context, req agent.KeysRequest) (*agent.KeysResult, error) {
	if err := validateKeys(req); err != nil {
		return nil, err
	}
	probe := strings.TrimSpace(a.ProbeWorkspace)
	if probe == "" {
		return nil, errors.New("herdr: refusing to type: no probe workspace was named. " +
			"roost only types into a pane inside a workspace it was told to use " +
			"(pass --probe-workspace <workspace_id>); a pane in the user's own workspace is never a target")
	}

	entries, err := a.listAgents(ctx)
	if err != nil {
		return nil, err
	}
	var target *agentEntry
	for i := range entries {
		if entries[i].PaneID == req.SessionID {
			target = &entries[i]
			break
		}
	}
	if target == nil {
		return nil, &agent.NoSession{Msg: fmt.Sprintf("herdr: unknown session %q (no pane with that id in herdr agent list)", req.SessionID)}
	}
	if target.WorkspaceID != probe {
		return nil, fmt.Errorf("herdr: refusing to type into pane %q: it is in workspace %q, not the probe workspace %q. "+
			"roost never types into a workspace the user is working in (docs/PRINCIPLES.md rule 6)",
			target.PaneID, target.WorkspaceID, probe)
	}

	client, ep, err := a.socket(ctx)
	if err != nil {
		return nil, fmt.Errorf("herdr: typing needs the socket (the CLI path would type into whatever pane it is "+
			"handed, with no workspace check in front of it): %w", err)
	}
	a.setChannel("socket " + ep.String())

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = keysTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// pane.send_input carries both halves in one frame. Empty fields are
	// omitted rather than sent as "" so the runtime is not asked to "press no
	// keys", which is a request with no meaning.
	params := map[string]any{"pane_id": target.PaneID}
	if req.Text != "" {
		params["text"] = req.Text
	}
	if len(req.Keys) > 0 {
		params["keys"] = req.Keys
	}
	var raw any
	if err := client.CallOnce(callCtx, "pane.send_input", params, &raw); err != nil {
		return nil, fmt.Errorf("herdr: pane.send_input %s: %w", target.PaneID, err)
	}

	// The effect: what the terminal shows now. A failed read-back does not
	// retract the keystrokes — they were taken — so the result keeps the echo
	// and the screen is simply empty, with the read's own reason in Screen.Why.
	res := &agent.KeysResult{SessionID: target.PaneID, Text: req.Text, Keys: req.Keys}
	screen, readErr := a.readPane(ctx, target.PaneID, screenLines)
	if readErr == nil {
		res.Screen = agent.ScreenText{
			Text:  strings.TrimRight(screen, "\n"),
			Lines: screenLines,
			// herdr's TUI read has no partial/full distinction to report (its
			// `agent.read --source recent` answers a window, and says nothing
			// about completeness), so How/Complete stay empty rather than
			// being guessed (rule 9).
		}
	}
	return res, nil
}

// validateKeys refuses everything the runtime would take silently: an empty
// call, a pane id that is blank, text that is only whitespace (a space run
// would look like a keypress nobody intended), and control characters other
// than a newline or a tab (those are keystrokes by another name — they belong
// in Keys, where the set is closed and named).
func validateKeys(req agent.KeysRequest) error {
	if strings.TrimSpace(req.SessionID) == "" {
		return errors.New("herdr: keys: pane id is required")
	}
	if strings.TrimSpace(req.Text) == "" && len(req.Keys) == 0 {
		return errors.New("herdr: keys: nothing to send (give text, keys, or both)")
	}
	if n := len([]rune(req.Text)); n > maxKeysText {
		return fmt.Errorf("herdr: keys: text is %d characters, the limit is %d (a keystroke path types a line, "+
			"not a file; use the pane's own paste for bulk input)", n, maxKeysText)
	}
	for _, r := range req.Text {
		if r == '\n' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) {
			return fmt.Errorf("herdr: keys: text contains control character %q; send it as a named key instead "+
				"(esc, tab, ctrl+c …)", r)
		}
	}
	for _, k := range req.Keys {
		if !namedKeys[strings.ToLower(strings.TrimSpace(k))] {
			return fmt.Errorf("herdr: keys: %q is not a key this channel sends (allowed: %s)",
				k, strings.Join(sortedKeys(), ", "))
		}
	}
	return nil
}

// sortedKeys is the allowed set in a stable order, for the refusal sentence. A
// map's iteration order would make the same mistake explain itself differently
// on every run.
func sortedKeys() []string {
	out := make([]string, 0, len(namedKeys))
	for k := range namedKeys {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
