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

// applyAgentContext fills a pane's route and context occupancy from whichever
// source knows it: the Pi extension's live report when one is installed, and
// otherwise the agent's own session file.
//
// Every agent these panes run writes its model, thinking depth and token usage
// into the session file its runtime points at — Codex rollouts record a
// token_count with the window, Claude Code transcripts record each response's
// input and cache tokens, and Pi sessions record the model and total tokens.
// Reading that file is what makes the route and the context ring work for
// every agent rather than only for a Pi pane with an extension installed.
func applyAgentContext(session *core.Session, pane agentEntry) {
	applyAgentContextWith(session, pane, true)
}

// applyAgentContextWith is applyAgentContext with the caller's decision whether
// a working-directory lookup may be used when the runtime named no session.
// Two panes of the same agent in one folder cannot be told apart by directory
// alone, so a list passes false for that folder rather than guess.
func applyAgentContextWith(session *core.Session, pane agentEntry, allowDirLookup bool) string {
	ref := pane.AgentSession
	agent := strings.ToLower(firstNonEmpty(ref.Agent, pane.Agent))
	if agent == "pi" && pane.Tokens["roost_pi_session"] != "" {
		// A stale report describes another conversation in the same terminal;
		// fall through to the file the pane currently names.
		if ref.Kind != "path" || ref.Value == "" || pane.Tokens["roost_pi_session"] == piSessionToken(ref.Value) {
			applyPiExtension(session, pane)
			return applyFileContext(session, agent, ref, pane, allowDirLookup, true)
		}
	}
	return applyFileContext(session, agent, ref, pane, allowDirLookup, false)
}

// applyRemoteAgentContext applies only what the runtime itself reported over
// the connection (the Pi extension's tokens). Session files and cwds live on
// the remote host, so reading local paths would be wrong or wasted.
func applyRemoteAgentContext(session *core.Session, pane agentEntry) {
	ref := pane.AgentSession
	agent := strings.ToLower(firstNonEmpty(ref.Agent, pane.Agent))
	if agent == "pi" && pane.Tokens["roost_pi_session"] != "" {
		if ref.Kind != "path" || ref.Value == "" || pane.Tokens["roost_pi_session"] == piSessionToken(ref.Value) {
			applyPiExtension(session, pane)
		}
	}
}

// applyPiExtension applies the optional report from the Pi extension.
func applyPiExtension(session *core.Session, pane agentEntry) {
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

// applyFileContext reads the pane's session file. fillOnly keeps what the Pi
// extension already reported and only fills the fields it did not.
func applyFileContext(session *core.Session, agent string, ref sessionRef, pane agentEntry, allowDirLookup, fillOnly bool) string {
	kind, ok := history.AgentKind(agent)
	if !ok {
		return ""
	}
	path := ""
	if ref.Kind == "path" && ref.Value != "" {
		path = ref.Value
	} else if allowDirLookup || ref.Value != "" {
		path = history.ResolveSessionFile(kind, sessionReference(ref), firstNonEmpty(pane.Foreground, pane.Cwd))
	}
	if path == "" {
		return ""
	}
	meta := history.ReadMetadata(kind, path)
	if fillOnly {
		if session.Model == "" && meta.Model != "" {
			session.Model, session.Provider = meta.Model, meta.Provider
		} else if session.Provider == "" && meta.Provider != "" {
			session.Provider = meta.Provider
		}
		if session.ThinkingRaw == "" && session.ThinkingEffort == "" && (meta.Reasoning.Raw != "" || meta.Reasoning.Level != "") {
			session.ThinkingEffort, session.ThinkingRaw = meta.Reasoning.Level, meta.Reasoning.Raw
		}
		if session.ContextUsage == nil && meta.Context != nil {
			session.ContextUsage = meta.Context
		}
		return path
	}
	if meta.Model != "" {
		session.Model, session.Provider = meta.Model, meta.Provider
	} else if meta.Provider != "" {
		session.Provider = meta.Provider
	}
	if meta.Reasoning.Raw != "" || meta.Reasoning.Level != "" {
		session.ThinkingEffort, session.ThinkingRaw = meta.Reasoning.Level, meta.Reasoning.Raw
	}
	if meta.Context != nil {
		session.ContextUsage = meta.Context
	}
	return path
}

// recordPane keeps the pane's file and agent identity current when a watch
// event carries a pane entry. It reports whether the pane's session reference
// changed, so the caller can ask the window to reload that conversation.
func (a *Adapter) recordPane(p agentEntry) bool {
	if p.PaneID == "" {
		return false
	}
	next := core.SessionRef{}
	if ref := sessionReference(p.AgentSession); ref != nil {
		next = *ref
	}
	a.mu.Lock()
	if a.agentPanes == nil {
		a.agentPanes = map[string]bool{}
	}
	a.agentPanes[p.PaneID] = p.Agent != ""
	old, known := a.sessionRefs[p.PaneID]
	changed := (!known && next.Value != "") || (known && old != next)
	if changed {
		if a.sessionRefs == nil {
			a.sessionRefs = map[string]core.SessionRef{}
		}
		a.sessionRefs[p.PaneID] = next
		delete(a.files, p.PaneID)
		delete(a.sources, p.PaneID)
	}
	a.mu.Unlock()
	if changed {
		a.fileCheckMu.Lock()
		delete(a.fileChecked, p.PaneID)
		a.fileCheckMu.Unlock()
		history.ForgetSessionFileResolution()
	}
	return changed
}

// paneUsage is the live reading a watch event carries for one pane, either
// from the pane entry the event itself included or from the file the last list
// recorded for it.
func (a *Adapter) paneUsage(paneID string, pane *agentEntry) *core.SessionUsage {
	session := core.Session{}
	local := a.localFilesystem()
	if pane != nil {
		if local {
			applyAgentContext(&session, *pane)
		} else {
			applyRemoteAgentContext(&session, *pane)
		}
	} else if local {
		a.mu.Lock()
		path, source := a.files[paneID], a.sources[paneID]
		a.mu.Unlock()
		if path != "" {
			if kind, ok := history.AgentKind(source); ok {
				meta := history.ReadMetadata(kind, path)
				session.Model, session.Provider, session.ContextUsage = meta.Model, meta.Provider, meta.Context
				session.ThinkingEffort, session.ThinkingRaw = meta.Reasoning.Level, meta.Reasoning.Raw
			}
		}
	}
	if session.Model == "" && session.Provider == "" && session.ContextUsage == nil &&
		session.ThinkingRaw == "" && session.ThinkingEffort == "" {
		return nil
	}
	return &core.SessionUsage{
		Model: session.Model, Provider: session.Provider, Context: session.ContextUsage,
		Reasoning: core.Reasoning{Level: session.ThinkingEffort, Raw: session.ThinkingRaw},
	}
}
