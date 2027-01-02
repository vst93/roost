package herdrtui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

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

// remoteMetadataTail is how many bytes from the end of a remote session file
// are enough to read the latest model, reasoning and context reading. It
// matches the local metadata reader's tail window.
const remoteMetadataTail = 512 << 10

// remoteMetadataTTL keeps periodic listings from re-transferring a session tail
// that has already been read. Watch status changes and pane updates bypass it
// with a fresh read, so a turn's new occupancy lands immediately.
var remoteMetadataTTL = 30 * time.Second

type remoteMetaEntry struct {
	mu   sync.Mutex
	at   time.Time
	meta history.Metadata
	ok   bool
}

// applyRemoteAgentContext fills a remote pane's route and context from what
// the runtime reported over the connection (the Pi extension's tokens) and
// from the agent's own session file on the remote host. Local paths are never
// read for a remote pane; the session file is fetched through SSH or a relay.
func (a *Adapter) applyRemoteAgentContext(ctx context.Context, session *core.Session, pane agentEntry, fresh bool) {
	ref := pane.AgentSession
	agent := strings.ToLower(firstNonEmpty(ref.Agent, pane.Agent))
	fillOnly := false
	if agent == "pi" && pane.Tokens["roost_pi_session"] != "" {
		// A stale report describes another conversation in the same terminal;
		// fall through to the file the pane currently names.
		if ref.Kind != "path" || ref.Value == "" || pane.Tokens["roost_pi_session"] == piSessionToken(ref.Value) {
			applyPiExtension(session, pane)
			fillOnly = true
		}
	}
	kind, ok := history.AgentKind(agent)
	if !ok {
		return
	}
	path := ""
	if ref.Kind == "path" && ref.Value != "" {
		path = ref.Value
	} else if a.cfg.ResolveSession != nil && (ref.Value != "" || firstNonEmpty(pane.Foreground, pane.Cwd) != "") {
		// A pane that reports the agent's own session id (or only a working
		// directory) names no file. Ask the far side which file that agent
		// keeps for it, so a remote pane reads the same route and context a
		// local one does.
		if p, ok, err := a.cfg.ResolveSession(ctx, agent, ref.Value, firstNonEmpty(pane.Foreground, pane.Cwd)); err == nil && ok && p != "" {
			path = p
		}
	}
	if path == "" {
		return
	}
	meta := a.remoteMetadata(ctx, kind, path, fresh)
	mergeMetadata(session, meta, fillOnly)
}

// remoteMetadata reads a remote session file's route and occupancy through the
// configured fetcher. The result is cached briefly by kind and path; a watch
// status update asks for a fresh reading so the context ring moves when a turn
// ends.
func (a *Adapter) remoteMetadata(ctx context.Context, kind history.Kind, path string, fresh bool) history.Metadata {
	if a.localFilesystem() {
		return resolveMetadataUsage(kind, history.ReadMetadata(kind, path))
	}
	if a.cfg.FetchFileTail == nil && a.cfg.FetchFile == nil && a.cfg.FetchFileMeta == nil {
		return history.Metadata{}
	}
	key := strconv.Itoa(int(kind)) + "|" + path
	a.metaMu.Lock()
	if a.metaCache == nil {
		a.metaCache = map[string]*remoteMetaEntry{}
	}
	entry := a.metaCache[key]
	if entry == nil {
		entry = &remoteMetaEntry{}
		a.metaCache[key] = entry
	}
	a.metaMu.Unlock()
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.ok && !fresh && time.Since(entry.at) < remoteMetadataTTL {
		return entry.meta
	}
	meta := a.readRemoteMetadata(ctx, kind, path)
	entry.meta, entry.at, entry.ok = meta, time.Now(), true
	return meta
}

func (a *Adapter) readRemoteMetadata(ctx context.Context, kind history.Kind, path string) history.Metadata {
	lower := strings.ToLower(path)
	compressed := strings.HasSuffix(lower, ".zst") || strings.HasSuffix(lower, ".zstd")
	if !compressed && a.cfg.FetchFileTail != nil {
		var buf bytes.Buffer
		if _, _, err := a.cfg.FetchFileTail(ctx, path, remoteMetadataTail, &buf); err == nil {
			return resolveMetadataUsage(kind, history.ReadMetadataTail(kind, buf.Bytes()))
		}
	}
	if a.cfg.FetchFile != nil || a.cfg.FetchFileMeta != nil {
		if local, err := a.mirrorSessionFile(ctx, path); err == nil {
			return resolveMetadataUsage(kind, history.ReadMetadata(kind, local))
		}
	}
	return history.Metadata{}
}

// prefetchRemoteMetadata resolves the unique remote session files in a pane
// listing in parallel, bounded like remoteBranches so one listing cannot flood
// the far side with shell or HTTP requests.
func (a *Adapter) prefetchRemoteMetadata(ctx context.Context, panes []agentEntry) {
	if a.cfg.FetchFileTail == nil && a.cfg.FetchFile == nil && a.cfg.FetchFileMeta == nil {
		return
	}
	type target struct {
		kind history.Kind
		path string
	}
	seen := map[target]bool{}
	var targets []target
	for _, e := range panes {
		agent := strings.ToLower(firstNonEmpty(e.AgentSession.Agent, e.Agent))
		kind, ok := history.AgentKind(agent)
		if !ok {
			continue
		}
		path := ""
		if e.AgentSession.Kind == "path" && e.AgentSession.Value != "" {
			path = e.AgentSession.Value
		} else if a.cfg.ResolveSession != nil && (e.AgentSession.Value != "" || firstNonEmpty(e.Foreground, e.Cwd) != "") {
			if p, ok, err := a.cfg.ResolveSession(ctx, agent, e.AgentSession.Value, firstNonEmpty(e.Foreground, e.Cwd)); err == nil && ok {
				path = p
			}
		}
		if path == "" {
			continue
		}
		t := target{kind: kind, path: path}
		if !seen[t] {
			seen[t] = true
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, t := range targets {
		wg.Add(1)
		go func(t target) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			a.remoteMetadata(ctx, t.kind, t.path, false)
		}(t)
	}
	wg.Wait()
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
	if usedErr == nil && used >= 0 && sizeErr == nil && size > 0 {
		session.ContextUsage = &core.ContextUsage{Used: used, Size: size}
		return
	}
	if sizeErr == nil && size > 0 {
		// The extension reported the window before the first turn: keep it.
		session.ContextUsage = &core.ContextUsage{Used: -1, Size: size}
		return
	}
	if usedErr == nil && used >= 0 {
		// Occupancy without a window: keep the count, filling the size from the
		// model catalog later, when the list or the defaults pass knows it.
		session.ContextUsage = &core.ContextUsage{Used: used, Size: 0}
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
	mergeMetadata(session, resolveMetadataUsage(kind, history.ReadMetadata(kind, path)), fillOnly)
	return path
}

// resolveMetadataUsage fills the catalog-estimated cost on a stored metadata
// usage snapshot before mergeMetadata exposes it as a live TokenUsage.
func resolveMetadataUsage(kind history.Kind, meta history.Metadata) history.Metadata {
	if meta.TokenUsage == nil {
		return meta
	}
	u := history.UsageFromMetadata(kind, meta)
	meta.TokenUsage = &u
	return meta
}

// mergeMetadata folds a session file's reading into a session. fillOnly keeps
// what the Pi extension already reported and fills only the missing fields.
func mergeMetadata(session *core.Session, meta history.Metadata, fillOnly bool) {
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
		if session.TokenUsage == nil && meta.TokenUsage != nil {
			u := *meta.TokenUsage
			session.TokenUsage = &u
		}
		return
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
	if meta.TokenUsage != nil {
		u := *meta.TokenUsage
		session.TokenUsage = &u
	}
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
func (a *Adapter) paneUsage(ctx context.Context, paneID string, pane *agentEntry, fresh bool) *core.SessionUsage {
	session := core.Session{}
	local := a.localFilesystem()
	if pane != nil {
		session.Agent = firstNonEmpty(pane.Agent, pane.AgentSession.Agent)
		session.AgentSession = sessionReference(pane.AgentSession)
		if local {
			applyAgentContext(&session, *pane)
		} else {
			a.applyRemoteAgentContext(ctx, &session, *pane, fresh)
		}
	} else {
		a.mu.Lock()
		path, source := a.files[paneID], a.sources[paneID]
		a.mu.Unlock()
		if path != "" {
			session.Agent = source
			session.AgentSession = &core.SessionRef{Agent: source, Kind: "path", Value: path}
			if kind, ok := history.AgentKind(source); ok {
				if local {
					meta := history.ReadMetadata(kind, path)
					mergeMetadata(&session, resolveMetadataUsage(kind, meta), false)
				} else {
					meta := a.remoteMetadata(ctx, kind, path, fresh)
					mergeMetadata(&session, resolveMetadataUsage(kind, meta), false)
				}
			}
		}
	}
	a.fillAgentDefaults(ctx, &session)
	if session.Model == "" && session.Provider == "" && session.ContextUsage == nil &&
		session.ThinkingRaw == "" && session.ThinkingEffort == "" && session.TokenUsage == nil {
		return nil
	}
	return &core.SessionUsage{
		Model: session.Model, Provider: session.Provider, Context: session.ContextUsage,
		TokenUsage: session.TokenUsage,
		Reasoning:  core.Reasoning{Level: session.ThinkingEffort, Raw: session.ThinkingRaw},
	}
}
