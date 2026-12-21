package herdrtui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// OpenSavedSession focuses an existing local session or asks herdr to launch
// the agent's native resume command in a new workspace using structured argv.
// It reports the pane the conversation is now in, so the window can follow the
// person there instead of leaving them on the history row they came from.
func (a *Adapter) OpenSavedSession(ctx context.Context, s adapter.SavedSession) (adapter.ResumedPane, error) {
	args, ok := resumeArgs(s)
	if !ok || a.cfg.Dial != nil {
		return adapter.ResumedPane{}, &adapter.Unsupported{What: "resume local agent session"}
	}
	p, err := a.rpc()
	if err != nil {
		return adapter.ResumedPane{}, err
	}
	panes, err := listPanes(ctx, p)
	if err != nil {
		return adapter.ResumedPane{}, err
	}
	for _, pane := range panes {
		if pane.PaneID != "" && pane.Agent == string(s.Kind) && matchesSavedSession(pane.AgentSession, s) {
			if err := p.call(ctx, "agent.focus", map[string]string{"target": pane.PaneID}, nil); err != nil {
				return adapter.ResumedPane{}, err
			}
			return resumedPaneOf(pane), nil
		}
	}

	label := string(s.Kind) + " · Roost"
	params := map[string]string{"label": label}
	if filepath.IsAbs(s.Cwd) {
		if st, err := os.Stat(s.Cwd); err == nil && st.IsDir() {
			params["cwd"] = s.Cwd
		}
	}
	var created struct {
		Workspace struct {
			ID string `json:"workspace_id"`
		}
		Root agentEntry `json:"root_pane"`
	}
	if err := p.call(ctx, "workspace.create", params, &created); err != nil {
		return adapter.ResumedPane{}, err
	}
	if created.Workspace.ID == "" || created.Root.PaneID == "" || created.Root.TerminalID == "" {
		return adapter.ResumedPane{}, errors.New("herdr did not identify the new workspace and terminal")
	}
	start := map[string]any{
		"name":    fmt.Sprintf("roost-%s-%x", s.Kind, time.Now().UnixNano()),
		"kind":    s.Kind,
		"pane_id": created.Root.PaneID,
		"args":    args,
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = p.call(ctx, "agent.start", start, nil)
		if err == nil {
			if err := p.call(ctx, "workspace.focus", map[string]string{"workspace_id": created.Workspace.ID}, nil); err != nil {
				return adapter.ResumedPane{}, err
			}
			return resumedPaneOf(created.Root), nil
		}
		var refused *rpcError
		if !errors.As(err, &refused) {
			// A transport error may mean the runtime received the request.
			return adapter.ResumedPane{}, err
		}
		if refused.Code != "agent_pane_busy" || time.Now().After(deadline) {
			// Close the temporary workspace on a definitive start refusal,
			// after checking the original terminal is still there.
			if sameNewPane(ctx, p, created.Root, created.Workspace.ID, true) {
				_ = p.call(ctx, "workspace.close", map[string]string{"workspace_id": created.Workspace.ID}, nil)
			}
			if methodUnavailable(err) {
				return adapter.ResumedPane{}, &adapter.Unsupported{What: "herdr agent.start"}
			}
			return adapter.ResumedPane{}, err
		}
		select {
		case <-ctx.Done():
			return adapter.ResumedPane{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		// Herdr can report busy while the new pane's login shell starts.
		if !sameNewPane(ctx, p, created.Root, created.Workspace.ID, false) {
			return adapter.ResumedPane{}, err
		}
	}
}

// resumedPaneOf names the pane a conversation now lives in, so the window can
// select it: the same identity List builds a session from.
func resumedPaneOf(pane agentEntry) adapter.ResumedPane {
	return adapter.ResumedPane{
		PaneID:     pane.PaneID,
		Workspace:  pane.WorkspaceID,
		Tab:        pane.TabID,
		TerminalID: pane.TerminalID,
	}
}

func sameNewPane(ctx context.Context, p *pool, root agentEntry, workspace string, requireUnfocused bool) bool {
	panes, err := listPanes(ctx, p)
	if err != nil {
		return false
	}
	count := 0
	for _, pane := range panes {
		if pane.WorkspaceID == workspace {
			if pane.PaneID != root.PaneID || pane.TerminalID != root.TerminalID || pane.Agent != "" || requireUnfocused && pane.Focused {
				return false
			}
			count++
		}
	}
	return count == 1
}

func resumeArgs(s adapter.SavedSession) ([]string, bool) {
	if s.ID == "" || strings.HasPrefix(s.ID, "-") || strings.ContainsFunc(s.ID, unicode.IsControl) {
		return nil, false
	}
	switch s.Kind {
	case core.KindPi:
		if filepath.IsAbs(s.Path) && !strings.ContainsFunc(s.Path, unicode.IsControl) {
			return []string{"--session", s.Path}, true
		}
	case core.KindCodex:
		return []string{"resume", s.ID}, true
	case core.KindClaude:
		return []string{"--resume", s.ID}, true
	case core.KindDSH:
		return []string{"--backend=dsh", "--resume", s.ID}, true
	}
	return nil, false
}

func matchesSavedSession(ref sessionRef, s adapter.SavedSession) bool {
	if ref.Agent != string(s.Kind) || ref.Source != "herdr:"+ref.Agent {
		return false
	}
	if ref.Kind == "id" {
		return ref.Value == s.ID
	}
	return s.Kind == core.KindPi && ref.Kind == "path" && sameLocalPath(ref.Value, s.Path)
}

func sameLocalPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
