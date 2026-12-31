package tasks

import (
	"context"
	"strings"

	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/core"
)

// agentOutcome is how the last prompt turn of an agent conversation ended:
// the assistant's final text and, when the runtime recorded a failure, the
// error that stopped it.
type agentOutcome struct {
	Reply  string
	Error  string
	Failed bool
	// Usage is the session's cumulative token accounting when the transcript
	// could be read.
	Usage *TokenUsage
}

// agentSessionOutcome reads an agent's session file through the same
// transcript readers the history views use, so Pi, Codex, Claude and DSH
// error records are understood instead of being mistaken for a normal quiet
// finish. ok is false when the path is missing, not a session file, or the
// agent kind has no transcript reader.
func agentSessionOutcome(ctx context.Context, path, agent string) (agentOutcome, bool) {
	path = strings.TrimSpace(path)
	if path == "" || !agentSessionFile(path) {
		return agentOutcome{}, false
	}
	kind, ok := history.AgentKind(agent)
	if !ok {
		return agentOutcome{}, false
	}
	events, err := history.New(history.Config{Kind: kind}).Transcript(ctx, path, 0)
	if err != nil {
		return agentOutcome{}, false
	}
	out := outcomeFromEvents(events)
	out.Usage = sessionUsageFromEvents(kind, events, history.ReadMetadata(kind, path))
	return out, true
}

// agentSessionFile reports whether path looks like an agent JSONL transcript.
func agentSessionFile(path string) bool {
	lower := strings.ToLower(path)
	return strings.HasSuffix(lower, ".jsonl") ||
		strings.HasSuffix(lower, ".jsonl.zst") ||
		strings.HasSuffix(lower, ".jsonl.zstd")
}

// outcomeFromEvents inspects the last prompt turn: events after the latest
// user message. A terminal error event after the last assistant message means
// the agent stopped abnormally; a later assistant message means it recovered.
func outcomeFromEvents(events []core.Event) agentOutcome {
	start := 0
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind == core.EventMessage && events[i].Role == core.RoleUser {
			start = i + 1
			break
		}
	}
	var out agentOutcome
	for _, ev := range events[start:] {
		switch ev.Kind {
		case core.EventError:
			if text := strings.TrimSpace(ev.Text); text != "" {
				out.Error = text
				out.Failed = true
			}
		case core.EventMessage:
			if ev.Role == core.RoleAssistant && strings.TrimSpace(ev.Text) != "" {
				out.Reply = ev.Text
				out.Error = ""
				out.Failed = false
			}
		}
	}
	return out
}
