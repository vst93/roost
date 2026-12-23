package hermes

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// RunCommand executes a slash command through the gateway's own command entry.
// Newer gateways expose `slash.exec`, which runs registry/quick/plugin/skill
// commands and answers either output or a directive (`send`/`skill` carry a
// prompt the client submits, `exec`/`plugin` carry text). Older gateways that
// only know `command.dispatch` fall through to it.
func (a *Adapter) RunCommand(ctx context.Context, session core.Session, name, arg string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "/")))
	if name == "" {
		return "", &adapter.Unsupported{What: "/"}
	}
	w, err := a.conn(ctx)
	if err != nil {
		return "", err
	}
	runtime, err := a.ensure(ctx, w, session.ID)
	if err != nil {
		return "", err
	}
	command := "/" + name
	if arg != "" {
		command += " " + arg
	}
	raw, err := w.call(ctx, "slash.exec", map[string]string{"session_id": runtime, "command": command})
	if err != nil {
		if !isMethodNotFound(err) {
			return "", err
		}
		return a.dispatchCommand(ctx, w, runtime, session, name, arg)
	}
	return a.handleCommandReply(ctx, w, runtime, session, raw)
}

func (a *Adapter) dispatchCommand(ctx context.Context, w *wsConn, runtime string, session core.Session, name, arg string) (string, error) {
	raw, err := w.call(ctx, "command.dispatch", map[string]string{"session_id": runtime, "name": name, "arg": arg})
	if err != nil {
		if isMethodNotFound(err) {
			return "", &adapter.Unsupported{What: "/" + name}
		}
		return "", err
	}
	return a.handleCommandReply(ctx, w, runtime, session, raw)
}

type commandReply struct {
	Type    string `json:"type"`
	Output  string `json:"output"`
	Warning string `json:"warning"`
	Notice  string `json:"notice"`
	Message string `json:"message"`
	Display string `json:"display"`
	Target  string `json:"target"`
}

func (a *Adapter) handleCommandReply(ctx context.Context, w *wsConn, runtime string, session core.Session, raw json.RawMessage) (string, error) {
	var reply commandReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "", err
	}
	notice := joinCommandText(reply.Warning, reply.Notice)
	switch reply.Type {
	case "", "exec", "plugin":
		a.readUsage(ctx, session.ID, true)
		return joinCommandText(reply.Output, notice), nil
	case "send", "skill":
		message := strings.TrimSpace(firstNonEmpty(reply.Message, reply.Display))
		if message == "" {
			return notice, nil
		}
		rawSubmit, err := w.call(ctx, "prompt.submit", submitParams(runtime, message))
		if err != nil {
			return "", err
		}
		a.noteSubmitStatus(session.ID, rawSubmit)
		return joinCommandText(reply.Notice, reply.Display), nil
	case "alias":
		if strings.TrimSpace(reply.Target) == "" {
			return notice, nil
		}
		// A quick alias resolves in the gateway; ask it to run the target text.
		rawTarget, err := w.call(ctx, "slash.exec", map[string]string{"session_id": runtime, "command": strings.TrimSpace(reply.Target)})
		if err != nil {
			return "", err
		}
		return a.handleCommandReply(ctx, w, runtime, session, rawTarget)
	case "prefill":
		return joinCommandText(reply.Message, notice), nil
	default:
		a.readUsage(ctx, session.ID, true)
		return joinCommandText(reply.Output, reply.Message, notice), nil
	}
}

func joinCommandText(parts ...string) string {
	seen := map[string]bool{}
	var out []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
		out = append(out, part)
	}
	return strings.Join(out, "\n")
}
