package herdrtui

import (
	"context"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func (a *Adapter) RunCommand(ctx context.Context, session core.Session, name, arg string) (string, error) {
	command := name
	switch session.Agent {
	case "pi", "codex", "hermes", "hermes-agent":
	case "claude", "claude-code":
		if name == "new" {
			command = "clear"
		}
	default:
		return "", &adapter.Unsupported{What: "/" + name}
	}
	if name != "new" && name != "model" {
		return "", &adapter.Unsupported{What: "/" + name}
	}
	p, err := a.rpc()
	if err != nil {
		return "", err
	}
	panes, err := listPanes(ctx, p)
	if err != nil {
		return "", err
	}
	for _, pane := range panes {
		if pane.PaneID == session.ID && pane.TerminalID == session.TerminalID && pane.WorkspaceID == session.Workspace && pane.TabID == session.Tab && pane.Agent == session.Agent && sessionMatches(pane.AgentSession, session.AgentSession) {
			text := "/" + command
			if arg != "" {
				text += " " + arg
			}
			return "", a.Send(ctx, core.SendRequest{Session: session.ID, Text: text})
		}
	}
	return "", &adapter.NoSession{ID: session.ID}
}

func sessionMatches(ref sessionRef, wanted *core.SessionRef) bool {
	got := sessionReference(ref)
	if got == nil || wanted == nil {
		return got == wanted
	}
	return *got == *wanted
}
