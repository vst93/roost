// Package codex is the Codex CLI adapter (M5-C1): the read side reads Codex'
// own rollout files at ~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl, and the
// write side drives `codex exec --json` as a short-lived child process.
//
// Hard rules for this package (same spirit as the Hermes adapter, docs/PLAN.md
// D2 — every agent goes through its official JSON stream, never screen
// scraping):
//   - ~/.codex is read-only here. The only writer is codex itself, when a turn
//     appends to its own rollout file;
//   - only ~/.codex/sessions is scanned (never the whole disk, never the
//     sqlite stores, never config.toml);
//   - rollout files are streamed line by line; a compacted line can be over
//     100 KB, so the scanner grows instead of capping;
//   - no long-lived process: each turn is one `codex exec --json` child with a
//     bounded timeout, killed by process group on expiry.
package codex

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
const AgentName = "codex"

// DefaultSessionsDir is where Codex records its rollouts.
const DefaultSessionsDir = "~/.codex/sessions"

// codexBin is looked up on PATH when Adapter.BinPath is empty.
const codexBin = "codex"

// Adapter is the Codex adapter: a read-only view of the rollout directory plus
// a `codex exec --json` driver.
type Adapter struct {
	// dir is the resolved sessions root (…/.codex/sessions).
	dir string

	// BinPath is the codex executable used by Send. Empty means $CODEX_BIN,
	// then "codex" on PATH. Tests and probes point it at a fake script.
	BinPath string
}

// Open resolves the sessions directory and verifies it exists. An empty dir
// means $CODEX_HOME/sessions, then ~/.codex/sessions.
func Open(dir string) (*Adapter, error) {
	root, err := resolveSessionsDir(dir)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("codex: sessions directory %s: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("codex: %s is not a directory", root)
	}
	return &Adapter{dir: root}, nil
}

// Name implements agent.Adapter.
func (a *Adapter) Name() string { return AgentName }

// Path is the resolved sessions directory (for diagnostics).
func (a *Adapter) Path() string { return a.dir }

// Close implements agent.Adapter. Nothing is held open between calls: every
// read opens and closes its own file, and every turn owns its child process.
func (a *Adapter) Close() error { return nil }

// Capabilities implements agent.Adapter. Codex has a readable rollout log and
// `codex exec --json` can both resume an existing session and create a new one,
// so List/Read/Send/Resume/New are genuinely honored.
//
// Deliberately absent: Watch (no event subscription without app-server),
// Search (no full-text index in the rollout tree), Usage (token counts exist
// per turn but there is no per-session cost rollup), and the approval /
// interrupt / kill surface (exec is one-shot; interrupting it is a timeout).
func (a *Adapter) Capabilities() agent.Cap {
	return agent.CapList | agent.CapRead | agent.CapExpand |
		agent.CapSend | agent.CapResume | agent.CapNew
}

// Search implements agent.Adapter by refusing: the capability is not declared,
// and a silent empty result would look like "no hits" instead of "unsupported".
func (a *Adapter) Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	return nil, errors.New("codex: search is not supported (Capabilities has no search bit)")
}

func resolveSessionsDir(dir string) (string, error) {
	if dir == "" {
		if home := strings.TrimSpace(os.Getenv("CODEX_HOME")); home != "" {
			return expandPath(filepath.Join(home, "sessions"))
		}
		return expandPath(DefaultSessionsDir)
	}
	return expandPath(dir)
}

func expandPath(path string) (string, error) {
	if strings.HasPrefix(path, "~/") || path == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("codex: resolve home directory: %w", err)
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("codex: resolve %s: %w", path, err)
	}
	return abs, nil
}
