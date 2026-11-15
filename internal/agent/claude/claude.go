// Package claude is the Claude Code adapter (read-only).
//
// It is built from the three things Claude Code itself writes under ~/.claude,
// and from nothing else:
//
//	history.jsonl            one line per prompt the person typed:
//	                         {display, project, sessionId, timestamp(ms)}
//	transcripts/ses_*.jsonl  one line per conversation event:
//	                         {type, timestamp(RFC3339), content}
//	projects/<slug>/*.jsonl  one line per turn, nested under "message" and
//	                         keyed by the same sessionId as history.jsonl
//	                         (Claude Code 2.x; see projects.go)
//
// All three are read-only here, streamed line by line, and never rewritten:
// no file is created, no mtime is touched, no index is cached. An unknown or
// torn line is skipped rather than fatal, because a live agent may be
// appending to the file while roost reads it.
//
// Deliberately absent (docs/PRINCIPLES.md rule 9 — official interfaces only):
//
//	Send     Claude Code exposes no stable headless stream roost may drive
//	         without changing the person's configuration, so the adapter
//	         declares no send bit and Send refuses instead of shelling out.
//	Watch    there is no subscription channel on disk; polling mtime would be
//	         a poll loop roost promises not to run (rule 7).
//	Search   there is no full-text index and roost will not build one.
//
// The honest consequence: a session listed from history.jsonl may have no
// transcript at all (Claude Code records the prompt but not every conversation
// body), and Transcript says exactly that instead of returning an empty list.
package claude

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// AgentName is the adapter id used with --agent.
const AgentName = "claude"

// DefaultRoot is where Claude Code keeps its own files.
const DefaultRoot = "~/.claude"

// Adapter is the read side of Claude Code: history.jsonl plus the transcripts
// directory. Nothing is held open between calls.
type Adapter struct {
	root        string
	history     string
	transcripts string // <root>/transcripts
	projects    string // <root>/projects, one directory per working directory
}

// Open resolves the Claude Code root and checks that at least one source
// exists. An empty root means $CLAUDE_CONFIG_DIR, then ~/.claude.
func Open(root string) (*Adapter, error) {
	if strings.TrimSpace(root) == "" {
		if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
			root = dir
		} else {
			root = DefaultRoot
		}
	}
	resolved, err := expandPath(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("claude: config directory %s: %w (Claude Code stores its history there; set $CLAUDE_CONFIG_DIR to point roost elsewhere)", resolved, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("claude: %s is not a directory", resolved)
	}
	a := &Adapter{
		root:        resolved,
		history:     filepath.Join(resolved, "history.jsonl"),
		transcripts: filepath.Join(resolved, "transcripts"),
		projects:    filepath.Join(resolved, projectsSubdir),
	}
	if !a.hasSource() {
		return nil, fmt.Errorf("claude: none of %s, %s, %s exists: nothing to read (is Claude Code installed under %s?)",
			a.history, a.transcripts, a.projects, resolved)
	}
	return a, nil
}

// hasSource reports whether at least one readable source is present.
func (a *Adapter) hasSource() bool {
	if _, err := os.Stat(a.history); err == nil {
		return true
	}
	for _, dir := range []string{a.transcripts, a.projects} {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// Name implements agent.Adapter.
func (a *Adapter) Name() string { return AgentName }

// Path is the resolved config root (for diagnostics).
func (a *Adapter) Path() string { return a.root }

// Hint is the one line a caller shows when the adapter cannot open at all.
func (a *Adapter) Hint() string {
	return "roost reads ~/.claude/history.jsonl, ~/.claude/transcripts and ~/.claude/projects read-only; " +
		"set $CLAUDE_CONFIG_DIR if Claude Code lives elsewhere"
}

// Close implements agent.Adapter: nothing is held open.
func (a *Adapter) Close() error { return nil }

// Capabilities implements agent.Adapter. Claude Code has durable files roost
// may read and no runtime channel roost may drive, so the set is deliberately
// list + read and nothing more.
func (a *Adapter) Capabilities() agent.Cap {
	return agent.CapList | agent.CapRead | agent.CapExpand
}

// Search implements agent.Adapter by refusing: the capability is not declared,
// and an empty result would read as "no hits" instead of "unsupported".
func (a *Adapter) Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	return nil, errors.New("claude: search is not supported (Capabilities has no search bit)")
}

// Send implements agent.Adapter by refusing, for the reason in the package
// doc: roost will not invent a headless invocation for an agent it has no
// documented stream for.
func (a *Adapter) Send(ctx context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	return nil, errors.New("claude: send is not supported: this adapter is read-only " +
		"(roost does not invent a headless invocation; see docs/PRINCIPLES.md rule 9)")
}

// expandPath resolves ~ and makes the path absolute.
func expandPath(path string) (string, error) {
	if strings.HasPrefix(path, "~/") || path == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("claude: resolve home directory: %w", err)
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("claude: resolve %s: %w", path, err)
	}
	return abs, nil
}

// safeID reports whether id can be used as a single file name component. Ids
// come from the wire, so a read must never be steerable outside the transcripts
// directory.
func safeID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}
