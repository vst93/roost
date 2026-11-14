package hermes

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// workingWindow is how long after the last user message a session still counts
// as "working". Hermes has no OSC 7501 and roost M0-H has no herdr integration
// wired up, so this is a deliberately coarse heuristic.
const workingWindow = 5 * time.Minute

// Name implements agent.Adapter.
func (a *Adapter) Name() string { return AgentName }

// Capabilities implements agent.Adapter. The read surface (M0-H) plus the
// headless write surface (M1-H): Send drives `hermes chat`, which can both
// resume an existing session and create a new one, so CapSend/CapResume/CapNew
// are all genuinely honored. Watch/Interrupt/Approve are still absent: this
// transport has no live event stream and no approval channel.
func (a *Adapter) Capabilities() agent.Cap {
	c := agent.CapList | agent.CapRead | agent.CapUsage |
		agent.CapSend | agent.CapResume | agent.CapNew
	if a.hasFTS {
		c |= agent.CapSearch
	}
	return c
}

const listSelect = `
SELECT s.id, s.source, COALESCE(s.title, ''), COALESCE(s.cwd, ''),
       COALESCE(s.profile_name, ''), COALESCE(s.message_count, 0),
       COALESCE(s.tool_call_count, 0), s.last_activity_at, s.started_at,
       COALESCE(s.estimated_cost_usd, 0), COALESCE(s.git_branch, ''),
       (SELECT m.role FROM messages m
         WHERE m.session_id = s.id AND m.active = 1 AND m.compacted = 0
         ORDER BY m.id DESC LIMIT 1) AS last_role
FROM sessions s`

// List implements agent.Adapter. Sessions are ordered by
// coalesce(last_activity_at, started_at) DESC and archived/hidden rows are
// excluded. Background sources (cron/subagent) only appear with
// IncludeBackground.
func (a *Adapter) List(ctx context.Context, opt agent.ListOptions) ([]proto.Session, error) {
	var (
		where []string
		args  []any
	)
	where = append(where, "s.archived = 0", "s.hidden = 0")
	if !opt.IncludeBackground {
		place := make([]string, len(ForegroundSources))
		for i, src := range ForegroundSources {
			place[i] = "?"
			args = append(args, src)
		}
		where = append(where, "s.source IN ("+strings.Join(place, ", ")+")")
	}

	q := listSelect + "\nWHERE " + strings.Join(where, " AND ") +
		"\nORDER BY COALESCE(s.last_activity_at, s.started_at) DESC, s.started_at DESC"
	if opt.Limit > 0 {
		q += "\nLIMIT ?"
		args = append(args, opt.Limit)
	}

	rows, err := a.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("hermes: list sessions: %w", err)
	}
	defer rows.Close()

	now := time.Now()
	out := make([]proto.Session, 0, 64)
	for rows.Next() {
		var (
			s        proto.Session
			lastAct  sql.NullFloat64
			started  float64
			lastRole sql.NullString
		)
		if err := rows.Scan(&s.ID, &s.Source, &s.Title, &s.Cwd, &s.Profile,
			&s.MessageCount, &s.ToolCallCount, &lastAct, &started,
			&s.CostUSD, &s.GitBranch, &lastRole); err != nil {
			return nil, fmt.Errorf("hermes: list sessions: scan: %w", err)
		}
		s.Agent = AgentName
		ts := started
		if lastAct.Valid {
			ts = lastAct.Float64
			t := floatToTime(ts)
			s.UpdatedAt = &t
		}
		s.Status = deriveStatus(lastRole.String, s.UpdatedAt, now)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("hermes: list sessions: %w", err)
	}
	return out, nil
}

// deriveStatus is intentionally conservative (PLAN.md D2: never invent "done").
//   - last message is a user turn and it is fresh -> working
//   - last message is an assistant turn            -> done (that turn finished)
//   - anything else / no messages / stale user     -> unknown
func deriveStatus(lastRole string, updatedAt *time.Time, now time.Time) proto.Status {
	switch lastRole {
	case "user":
		if updatedAt != nil && now.Sub(*updatedAt) <= workingWindow {
			return proto.StatusWorking
		}
		return proto.StatusUnknown
	case "assistant":
		return proto.StatusDone
	default:
		return proto.StatusUnknown
	}
}
