package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/proto"
)

// BackgroundSources are the session sources roost lists only on request.
// Hermes' own cron jobs and subagent sessions are noise in a sidebar (2708 cron
// rows on the machine this was built on); the REST list endpoint can exclude
// them by name, which is how this filter stays out of SQL.
var BackgroundSources = []string{"cron", "subagent"}

// workingWindow is how long after the last activity a session still counts as
// "working". Hermes reports `is_active` on the list row; this is the second
// signal, used only when the row has no activity timestamp at all.
const workingWindow = 5 * time.Minute

// DefaultSearchLimit matches the CLI default.
const DefaultSearchLimit = 50

// sourceFilterWindow and sourceFilterCeiling bound the over-fetch used when
// SearchOptions.Source is set: ask for limit*sourceFilterWindow rows (never more
// than sourceFilterCeiling) so a filter does not usually empty a page that a
// different source had filled. Both are memory-side only — one JSON body.
const (
	sourceFilterWindow  = 4
	sourceFilterCeiling = 500
)

// List implements agent.Adapter: GET /api/sessions?order=recent.
//
// The row is much wider than proto.Session; only the fields roost renders are
// mapped, so a field Hermes adds cannot break the adapter.
func (a *Adapter) List(ctx context.Context, opt agent.ListOptions) ([]proto.Session, error) {
	var exclude []string
	if !opt.IncludeBackground {
		exclude = BackgroundSources
	}
	rows, err := a.rest.Sessions(ctx, opt.Limit, exclude)
	if err != nil {
		return nil, a.wrap(err)
	}
	now := time.Now()
	out := make([]proto.Session, 0, len(rows))
	for _, r := range rows {
		s := proto.Session{
			ID:            r.ID,
			Agent:         AgentName,
			Title:         r.Title,
			Source:        r.Source,
			Cwd:           r.Cwd,
			Profile:       r.Profile,
			MessageCount:  r.MessageCount,
			ToolCallCount: r.ToolCallCount,
			CostUSD:       r.CostUSD,
		}
		if r.GitBranch != nil {
			s.GitBranch = *r.GitBranch
		}
		if ts, ok := activityTime(r); ok {
			t := floatToTime(ts)
			s.UpdatedAt = &t
		}
		s.Status = rowStatus(r, s.UpdatedAt, now)
		// REST is_active means "recently active", including just-finished
		// turns. Use the runtime's observed boundary for held sessions so Stop
		// disappears after completion/interruption instead of lingering 5 min.
		a.mu.Lock()
		if live := a.byStored[r.ID]; live != nil && live.turnStatus != "" {
			s.Status = live.turnStatus
		}
		a.mu.Unlock()
		out = append(out, s)
	}
	return out, nil
}

// Count is the service's own session total (not the length of one page), used by
// `roostd connect` to answer "how many sessions does it have".
func (a *Adapter) Count(ctx context.Context, includeBackground bool) (int, error) {
	var exclude []string
	if !includeBackground {
		exclude = BackgroundSources
	}
	_, total, err := a.rest.SessionsPage(ctx, 1, exclude)
	if err != nil {
		return 0, a.wrap(err)
	}
	return total, nil
}

// activityTime prefers the row's own last-activity stamp and falls back to
// `last_active` (the compressed-chain tip) and then to `started_at`.
func activityTime(r hermes.SessionRow) (float64, bool) {
	switch {
	case r.LastActivity != nil && *r.LastActivity > 0:
		return *r.LastActivity, true
	case r.LastActive != nil && *r.LastActive > 0:
		return *r.LastActive, true
	case r.StartedAt > 0:
		return r.StartedAt, true
	}
	return 0, false
}

// rowStatus is deliberately conservative (PLAN.md D2: never invent "done").
// The service says three things roost can use without guessing:
//
//	is_active    last activity inside the service's own working window
//	ended_at     the session recorded an end (a cron run that finished)
//	end_reason   why it ended
//
// Anything else is unknown, not "done".
func rowStatus(r hermes.SessionRow, updatedAt *time.Time, now time.Time) proto.Status {
	switch {
	case r.EndReason == "cron_complete" || r.EndReason == "completed":
		return proto.StatusDone
	case r.EndedAt != nil && r.EndReason != "":
		return proto.StatusDone
	case r.IsActive:
		return proto.StatusWorking
	case updatedAt != nil && now.Sub(*updatedAt) <= workingWindow:
		return proto.StatusWorking
	default:
		return proto.StatusUnknown
	}
}

// Transcript implements agent.Adapter: GET /api/sessions/{id}/messages.
//
// The incremental cursor stays messages.id, exactly as it was when the rows came
// from SQLite, so every caller (CLI --since-id, hub ?since_id=) is unchanged.
// The REST surface has no "rows after id N" parameter, so a page is fetched and
// filtered here; a full read is one request either way.
func (a *Adapter) Transcript(ctx context.Context, id string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	if id == "" {
		return nil, cur, errors.New("hermes: transcript: session id is required")
	}
	msgs, err := a.rest.Messages(ctx, id, 0, 0)
	if err != nil {
		if hermes.IsNotFound(err) {
			return nil, cur, &agent.NoSession{Msg: fmt.Sprintf("hermes: unknown session %q: %v", id, err), Err: err}
		}
		return nil, cur, a.wrap(err)
	}
	out := make([]proto.Event, 0, len(msgs))
	next := cur
	for _, m := range msgs {
		if m.ID <= cur.SinceID {
			continue
		}
		if m.Active == 0 || m.Compacted != 0 {
			// Compaction artifacts: skipped for rendering, never hidden silently
			// from the cursor (the id still advances).
			if m.ID > next.SinceID {
				next.SinceID = m.ID
			}
			continue
		}
		if limit > 0 && len(out) >= limit {
			// The caller asked for a page; the cursor must not jump past rows
			// that were not returned.
			break
		}
		if ev, ok := renderMessage(m); ok {
			out = append(out, ev)
		}
		if m.ID > next.SinceID {
			next.SinceID = m.ID
		}
	}
	return out, next, nil
}

// Search implements agent.Adapter: GET /api/sessions/search?q=.
//
// The service's hits are per conversation (deduped across the compression
// lineage) and carry no message row id, so MessageID stays 0 — the snippet and
// the session are what a search result renders anyway.
func (a *Adapter) Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	if query == "" {
		return []proto.SearchHit{}, nil
	}
	limit := opt.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	// The source filter runs here, not on the service: the search endpoint has
	// no source parameter we can rely on. Asking for a wider window keeps a
	// filtered query from returning nothing just because the first page
	// happened to be a different source; the result is still cut to Limit, so
	// the only thing sacrificed is an exact "there are no more hits" claim.
	fetch := limit
	if opt.Source != "" {
		fetch = limit * sourceFilterWindow
		if fetch > sourceFilterCeiling {
			fetch = sourceFilterCeiling
		}
	}
	rows, err := a.rest.Search(ctx, query, fetch)
	if err != nil {
		return nil, a.wrap(err)
	}
	out := make([]proto.SearchHit, 0, len(rows))
	for _, r := range rows {
		if opt.Source != "" && !strings.EqualFold(r.Source, opt.Source) {
			continue
		}
		sid := r.SessionID
		if sid == "" {
			sid = r.ID
		}
		ts := r.SessionStart
		if r.LastActive != nil && *r.LastActive > 0 {
			ts = *r.LastActive
		} else if r.StartedAt > 0 {
			ts = r.StartedAt
		}
		out = append(out, proto.SearchHit{
			SessionID: sid,
			MessageID: 0,
			Role:      r.Role,
			Source:    r.Source,
			Snippet:   r.Snippet,
			Timestamp: floatToTime(ts),
		})
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// wrap leaves an error exactly as the transport reported it (status + body
// prefix). The "start it with …" hint is *not* baked into the message: the CLI
// prints it as its own line and the hub returns it as the `hint` field, so
// neither has to parse prose to find it (docs/PRINCIPLES.md rule 9).
func (a *Adapter) wrap(err error) error {
	return err
}

// floatToTime converts the service's REAL unix-seconds timestamps into a UTC
// time. The fractional part carries sub-second precision (observed:
// 1794627109.0505908).
func floatToTime(f float64) time.Time {
	sec := int64(f)
	nsec := int64((f - float64(sec)) * 1e9)
	return time.Unix(sec, nsec).UTC()
}

// --- transcript rendering -------------------------------------------------

// renderMessage maps one REST message row to one proto.Event.
//
// The row shape is the one the state store uses (that is what the service
// returns), so the M0-H rendering rules still hold verbatim:
//
//	role=user          content = plain text
//	role=assistant     content = reply text (often empty), tool_calls = JSON
//	                   array of {function:{name,arguments}}, reasoning = CoT text
//	role=tool          tool_name set, content = the tool result
//	role=session_meta  every other field empty (a boundary marker)
//
// One row becomes exactly one event. For assistant rows the payload that best
// describes the row wins: text > tool calls > reasoning.
func renderMessage(m hermes.Message) (proto.Event, bool) {
	ev := proto.Event{
		ID:        m.ID,
		Role:      m.Role,
		Timestamp: floatToTime(m.Timestamp),
	}
	content := deref(m.Content)
	toolCalls := rawString(m.ToolCalls)
	toolName := deref(m.ToolName)
	reasoning := deref(m.Reasoning)

	switch m.Role {
	case "user":
		ev.Type = proto.EventUserMessage
		ev.Text = content
	case "tool":
		ev.Type = proto.EventToolResult
		ev.Text = content
		ev.ToolName = toolName
	case "session_meta":
		ev.Type = proto.EventSessionMeta
		ev.Text = content
	case "assistant":
		switch {
		case content != "":
			ev.Type = proto.EventAssistantText
			ev.Text = content
		case toolCalls != "":
			ev.Type = proto.EventToolCall
			ev.ToolName, ev.Text = renderToolCalls(toolCalls, toolName)
		case reasoning != "":
			ev.Type = proto.EventThinking
			ev.Text = reasoning
		default:
			ev.Type = proto.EventAssistantText
		}
	default:
		return proto.Event{}, false
	}
	return ev, true
}

type nativeToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// renderToolCalls turns a tool_calls JSON array into a display name and body. A
// single call shows its arguments; multiple calls (parallel tool use) show the
// raw JSON so nothing is silently dropped.
func renderToolCalls(raw, fallbackName string) (name, text string) {
	var calls []nativeToolCall
	if err := json.Unmarshal([]byte(raw), &calls); err != nil || len(calls) == 0 {
		if fallbackName != "" {
			return fallbackName, raw
		}
		return "", raw
	}
	names := make([]string, 0, len(calls))
	seen := make(map[string]bool, len(calls))
	for _, c := range calls {
		n := c.Function.Name
		if n == "" {
			continue
		}
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	name = joinComma(names)
	if len(calls) == 1 {
		return name, calls[0].Function.Arguments
	}
	return name, raw
}

func joinComma(parts []string) string {
	out := ""
	for _, p := range parts {
		if out != "" {
			out += ","
		}
		out += p
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func rawString(r json.RawMessage) string {
	if len(r) == 0 || string(r) == "null" {
		return ""
	}
	return string(r)
}
