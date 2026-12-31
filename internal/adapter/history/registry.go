package history

import (
	"bufio"
	"context"
	"os"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
)

// AgentInfo describes one history format in the catalog. The app derives its
// local-history switches and labels from this list, so adding an agent here is
// enough for detection, settings and listing to pick it up.
type AgentInfo struct {
	Kind       Kind
	SourceKind core.SourceKind
	ID         string
	Label      string
	Executable string
	Aliases    []string
}

// historyCandidate is one file a listing may show.
type historyCandidate struct {
	path string
	mod  time.Time
	size int64
}

// savedRow is the decoded head row a SavedSession reader inspects.
type savedRow struct {
	Type, ID, SessionID, ThreadID, Cwd string
	Version                            int
	Origin                             string
	DelegationDepth                    int
	Payload                            struct {
		ID        string `json:"id"`
		SessionID string `json:"session_id"`
		ThreadID  string `json:"thread_id"`
		Cwd       string `json:"cwd"`
	}
}

// agentDriver is the parsing service for one agent's history format. Every
// agent-specific decision — where its store lives, which files are transcripts,
// how a line maps to events, how metadata is read, how a saved session is
// resolved — goes through this one record. Adding a new agent is adding a
// driver, not another switch in five files.
type agentDriver struct {
	AgentInfo
	roots        func() []string
	file         func(path string) bool
	canonical    func([]historyCandidate) []historyCandidate
	accept       func(context.Context, string) bool
	mapLine      func(row map[string]any, n int) []core.Event
	metadata     func(*bufio.Scanner) Metadata
	openingTitle func(context.Context, string) string
	cwd          func(string) string
	resolve      func(id, cwd string) string
	saved        func(path string, row savedRow) (id, cwd string, ok bool)
	tree         bool // Pi's append-only tree needs its own reader
}

var agentDrivers = []*agentDriver{
	{
		AgentInfo: AgentInfo{Kind: Pi, SourceKind: core.KindPi, ID: "pi", Label: "Pi", Executable: "pi", Aliases: []string{"pi", "pi-coding-agent"}},
		roots:     piRoots,
		file:      plainJSONLFile,
		canonical: canonicalPlainWins,
		metadata:  scanPiMetadata,
		resolve:   resolvePi,
		saved:     savedPi,
		tree:      true,
	},
	{
		AgentInfo: AgentInfo{Kind: Codex, SourceKind: core.KindCodex, ID: "codex", Label: "Codex", Executable: "codex", Aliases: []string{"codex", "openai-codex"}},
		roots:     codexRoots,
		file:      codexHistoryFile,
		canonical: canonicalPlainWins,
		accept:    codexAccept,
		mapLine:   mapCodex,
		metadata:  scanCodexMetadata,
		cwd:       codexHeaderCwd,
		resolve:   resolveCodex,
		saved:     savedCodex,
	},
	{
		AgentInfo: AgentInfo{Kind: Claude, SourceKind: core.KindClaude, ID: "claude", Label: "Claude Code", Executable: "claude", Aliases: []string{"claude", "claude-code"}},
		roots:     claudeRoots,
		file:      plainJSONLFile,
		canonical: canonicalPlainWins,
		mapLine:   mapClaude,
		metadata:  scanClaudeMetadata,
		resolve:   resolveClaude,
		saved:     savedClaude,
	},
	{
		AgentInfo:    AgentInfo{Kind: DSH, SourceKind: core.KindDSH, ID: "dsh", Label: "DSH", Executable: "dsh", Aliases: []string{"dsh", "deepseek", "deepseek-harness"}},
		roots:        dshRoots,
		file:         dshSessionFile,
		canonical:    canonicalDSH,
		accept:       dshAccept,
		mapLine:      mapDSH,
		metadata:     scanDSHMetadata,
		openingTitle: openingDSHTitle,
		cwd:          dshHeaderCwd,
		resolve:      resolveDSH,
		saved:        savedDSH,
	},
}

func driverFor(kind Kind) *agentDriver {
	for _, d := range agentDrivers {
		if d.Kind == kind {
			return d
		}
	}
	return nil
}

// Agents lists the supported history agents in display order.
func Agents() []AgentInfo {
	out := make([]AgentInfo, 0, len(agentDrivers))
	for _, d := range agentDrivers {
		out = append(out, d.AgentInfo)
	}
	return out
}

// AgentBySourceKind finds a history driver by its core source kind.
func AgentBySourceKind(kind core.SourceKind) (AgentInfo, bool) {
	for _, d := range agentDrivers {
		if d.SourceKind == kind {
			return d.AgentInfo, true
		}
	}
	return AgentInfo{}, false
}

// AgentBySourceKindForKind maps a history format back to its source kind.
func AgentBySourceKindForKind(kind Kind) (core.SourceKind, bool) {
	if d := driverFor(kind); d != nil {
		return d.SourceKind, true
	}
	return "", false
}

// KindForSourceKind maps a core read-only kind to a history format.
func KindForSourceKind(kind core.SourceKind) (Kind, bool) {
	if info, ok := AgentBySourceKind(kind); ok {
		return info.Kind, true
	}
	return 0, false
}

// AgentLabel is the human name of an agent's history format.
func AgentLabel(kind Kind) string {
	if d := driverFor(kind); d != nil {
		return d.Label
	}
	return ""
}

func plainJSONLFile(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".jsonl")
}

// canonicalPlainWins drops a compressed twin when the plain transcript exists:
// the plain file is the one the agent is writing again.
func canonicalPlainWins(files []historyCandidate) []historyCandidate {
	plain := map[string]bool{}
	for _, f := range files {
		if !isCompressedTranscript(f.path) {
			plain[compressedBase(f.path)] = true
		}
	}
	kept := files[:0]
	for _, f := range files {
		if isCompressedTranscript(f.path) && plain[compressedBase(f.path)] {
			continue
		}
		kept = append(kept, f)
	}
	return kept
}

// fileSizeMod is a tiny helper for header caches in individual drivers.
func fileSizeMod(path string) (int64, time.Time, bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return 0, time.Time{}, false
	}
	return st.Size(), st.ModTime(), true
}

// samePath reports whether two paths name the same location, tolerating the
// case differences and separators Windows paths carry.
func samePath(a, b string) bool { return sameDirectory(a, b) }
