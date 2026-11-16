// Package codex renders Codex rollout history without starting an agent.
// Only the sessions directory is read; configuration and private stores are untouched.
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

// Adapter is a read-only view of the rollout directory.
type Adapter struct {
	dir string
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

// Close implements agent.Adapter. Each read opens and closes its own file.
func (a *Adapter) Close() error { return nil }

// Capabilities implements agent.Adapter. Replies belong to an existing herdr pane.
func (a *Adapter) Capabilities() agent.Cap {
	return agent.CapList | agent.CapRead | agent.CapExpand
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
