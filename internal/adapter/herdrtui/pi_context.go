package herdrtui

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"

	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
)

// piSessionToken lets a context report follow /new and /resume in one terminal.
func piSessionToken(path string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(path)))
}

// applyPiContext reads the optional report from the Pi extension. It is applied
// only when it names the pane's current session file, so a stale report cannot
// describe a different conversation in the same terminal.
func applyPiContext(session *core.Session, pane agentEntry) {
	ref := pane.AgentSession
	if !strings.EqualFold(pane.Agent, "pi") {
		return
	}
	if pane.Tokens["roost_pi_session"] == "" {
		// No extension is reporting. The pane's own session file still holds
		// every number: each response records the model and the tokens it used,
		// and Pi's models file holds the window. Reading it is the difference
		// between a context ring that works on a machine where the extension was
		// installed and one that works on every machine.
		if ref.Kind == "path" && ref.Value != "" {
			// The model and the usage are separate facts and one can be known
			// without the other: a model Pi's models file does not list has no
			// window, and the route is still worth showing while the ring stays
			// unknown.
			if model, provider, usage := history.PiUsage(ref.Value); model != "" || usage != nil {
				session.Model, session.Provider, session.ContextUsage = model, provider, usage
			}
		}
		return
	}
	// When herdr names the pane's session file, the report must name the same
	// one. A pane whose integration is not installed has no reference to
	// contradict, and the extension still reports its own file.
	if ref.Kind == "path" && ref.Value != "" && pane.Tokens["roost_pi_session"] != piSessionToken(ref.Value) {
		return
	}
	session.Model, session.Provider = pane.Tokens["roost_pi_model"], pane.Tokens["roost_pi_provider"]
	// The extension reports pi's own thinking level, which is the only place a
	// live pane's depth exists before it has answered anything.
	if effort := core.ParseReasoning(pane.Tokens["roost_pi_effort"]); effort.Raw != "" {
		session.ThinkingEffort, session.ThinkingRaw = effort.Level, effort.Raw
	}
	used, usedErr := strconv.ParseInt(pane.Tokens["roost_pi_used"], 10, 64)
	size, sizeErr := strconv.ParseInt(pane.Tokens["roost_pi_size"], 10, 64)
	if usedErr == nil && sizeErr == nil && used >= 0 && size > 0 {
		session.ContextUsage = &core.ContextUsage{Used: used, Size: size}
	}
}
