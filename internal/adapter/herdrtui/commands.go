package herdrtui

import (
	"context"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// RunCommand sends a slash command to the agent's own TUI. The command catalog
// decides which commands come here and whether the window shows the terminal
// afterwards; this side just types "/name arg" into the pane the session belongs
// to. Claude Code spells "start a new conversation" as /clear, so its /new is
// translated here.
func (a *Adapter) RunCommand(ctx context.Context, session core.Session, name, arg string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "/")))
	if name == "" {
		return "", &adapter.Unsupported{What: "/"}
	}
	command := name
	if strings.EqualFold(session.Agent, "claude") || strings.EqualFold(session.Agent, "claude-code") {
		if name == "new" {
			command = "clear"
		}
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
			err := a.Send(ctx, core.SendRequest{Session: session.ID, Text: text})
			if err == nil && sessionChangingCommand(command) {
				// The agent's next report/report_agent_session names a new file;
				// do not keep reading the previous conversation meanwhile.
				a.forgetSessionFile(session.ID)
			}
			return "", err
		}
	}
	return "", &adapter.NoSession{ID: session.ID}
}

func sessionChangingCommand(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "new", "clear", "reset", "resume", "fork", "clone":
		return true
	}
	return false
}

func sessionMatches(ref sessionRef, wanted *core.SessionRef) bool {
	got := sessionReference(ref)
	if got == nil || wanted == nil {
		return got == wanted
	}
	return *got == *wanted
}
