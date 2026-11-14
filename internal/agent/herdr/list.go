package herdr

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vst93/roost/internal/agent"
	sock "github.com/vst93/roost/internal/herdr"
	"github.com/vst93/roost/internal/proto"
)

// listEnvelope is the CLI envelope herdr 0.9.5 prints for every subcommand:
//
//	{"id":"cli:agent:list","result":{"agents":[…],"type":"agent_list"}}
//
// The envelope id is checked, so a future herdr that renames the method (or a
// different binary on PATH) fails loudly instead of decoding into an empty list.
type listEnvelope struct {
	ID     string `json:"id"`
	Result struct {
		Agents []agentEntry `json:"agents"`
		Type   string       `json:"type"`
	} `json:"result"`
}

// listResult is the payload of `agent.list` on the socket. It is the same
// object the CLI prints inside its envelope (minus the envelope), which is why
// the field names match listEnvelope.Result exactly.
type listResult struct {
	Agents []agentEntry `json:"agents"`
	Type   string       `json:"type"`
}

// sessionRef is agent_session: where the agent's own session lives. kind is
// "path" on this machine, but PLAN.md already warns it can be "id"; this
// adapter therefore never assumes a file path without checking kind.
type sessionRef struct {
	Agent  string `json:"agent"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	Value  string `json:"value"`
}

// agentEntry is one element of result.agents, with every field herdr 0.9.5
// emits (measured: docs/M6-H1.md §2). Only the ones roost renders are used;
// the rest are decoded so the struct documents the real payload.
type agentEntry struct {
	Agent                  string     `json:"agent"`
	AgentSession           sessionRef `json:"agent_session"`
	AgentStatus            string     `json:"agent_status"`
	CompletionSeq          int        `json:"completion_seq"`
	Cwd                    string     `json:"cwd"`
	Focused                bool       `json:"focused"`
	ForegroundCwd          string     `json:"foreground_cwd"`
	PaneID                 string     `json:"pane_id"`
	Revision               int        `json:"revision"`
	ScreenDetectionSkipped bool       `json:"screen_detection_skipped"`
	StateChangeSeq         int        `json:"state_change_seq"`
	TabID                  string     `json:"tab_id"`
	TerminalID             string     `json:"terminal_id"`
	TerminalTitle          string     `json:"terminal_title"`
	TerminalTitleStripped  string     `json:"terminal_title_stripped"`
	WorkspaceID            string     `json:"workspace_id"`
}

// List implements agent.Adapter. herdr reports panes, so ID is the pane id
// ("w3B:p1") — that is the handle both `herdr agent read` and this adapter's
// Transcript take.
//
// UpdatedAt is left nil (JSON null) on purpose: `herdr agent list` carries no
// timestamp at all, only sequence counters. The zero value of time.Time would
// serialize as "0001-01-01T00:00:00Z" and look like real data, so "no
// timestamp" is reported as "no timestamp" (proto.Session documents null for
// exactly this case).
func (a *Adapter) List(ctx context.Context, opt agent.ListOptions) ([]proto.Session, error) {
	entries, err := a.listAgents(ctx)
	if err != nil {
		return nil, err
	}
	limit := opt.Limit
	out := make([]proto.Session, 0, len(entries))
	for _, e := range entries {
		if e.PaneID == "" {
			continue // unroutable: without a pane id nothing can be read later
		}
		s := e.session()
		// A pushed status is fresher than this list answer (herdr emits the
		// event from the same state the list reads, so a disagreement means the
		// list answer was already in flight). The list seeds the cache for the
		// next event's "from" only when the push has nothing for that pane.
		s.Status = a.mergeStatus(e.PaneID, s.Status)
		out = append(out, s)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

// listAgents asks herdr which panes hold an agent. The socket is the primary
// channel (M6-H2); the CLI is used only when the socket is unavailable, and
// Channel() says which one answered.
func (a *Adapter) listAgents(ctx context.Context) ([]agentEntry, error) {
	var entries []agentEntry
	err := a.socketOrCLI(ctx,
		func(c *sock.Client, ep sock.Endpoint) error {
			var res listResult
			if err := c.Call(ctx, "agent.list", struct{}{}, &res); err != nil {
				return err
			}
			entries = res.Agents
			return nil
		},
		func(env []string) error {
			out, err := a.runEnv(ctx, env, "agent", "list")
			if err != nil {
				return err
			}
			parsed, err := parseListCLI(out)
			if err != nil {
				return err
			}
			entries = parsed
			return nil
		})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// parseListCLI decodes the CLI envelope. It is a separate function so the
// socket route and the CLI route stay visibly different: the socket has no
// envelope to check, the CLI does.
func parseListCLI(out []byte) ([]agentEntry, error) {
	var env listEnvelope
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("herdr: agent list: unparseable output: %w (got %q)", err, truncateRunes(strings.TrimSpace(string(out)), 200))
	}
	if env.ID != "" && env.ID != "cli:agent:list" {
		return nil, fmt.Errorf("herdr: agent list: unexpected envelope id %q (want cli:agent:list)", env.ID)
	}
	return env.Result.Agents, nil
}

// session maps one pane entry onto the shared session model.
func (e agentEntry) session() proto.Session {
	return proto.Session{
		ID:    e.PaneID,
		Agent: AgentName,
		Title: e.TerminalTitle,
		// Source names the agent that owns the pane, which is what routing keys
		// on: "herdr:pi", "herdr:codex", "herdr:claude", …
		Source:       e.AgentSession.Source,
		Cwd:          e.Cwd,
		MessageCount: e.CompletionSeq,
		Status:       mapStatus(e.AgentStatus),
		// UpdatedAt: nil — see the List doc comment.
	}
}

// mapStatus is the five-state mapping of PLAN.md D2. herdr's vocabulary is
// taken as-is: `done` means "the client has seen it", not "the task finished",
// and an unrecognized value becomes unknown rather than a guess.
func mapStatus(s string) proto.Status {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "idle":
		return proto.StatusIdle
	case "working":
		return proto.StatusWorking
	case "blocked":
		return proto.StatusBlocked
	case "done":
		return proto.StatusDone
	default:
		return proto.StatusUnknown
	}
}
