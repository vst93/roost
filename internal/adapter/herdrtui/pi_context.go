package herdrtui

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"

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
	if !strings.EqualFold(pane.Agent, "pi") || pane.Tokens["roost_pi_session"] == "" {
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
