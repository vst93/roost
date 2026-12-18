package acp

import (
	"context"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// RunCommand invokes one of the peer's advertised slash commands. ACP has no
// separate command RPC: the peer advertises `availableCommands` and expects the
// slash text as a prompt, so the command travels through Send.
func (a *Adapter) RunCommand(ctx context.Context, session core.Session, name, arg string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "/")))
	if name == "" {
		return "", &adapter.Unsupported{What: "/"}
	}
	text := "/" + name
	if arg != "" {
		text += " " + arg
	}
	if err := a.Send(ctx, core.SendRequest{Session: session.ID, Text: text}); err != nil {
		return "", err
	}
	return "", nil
}
