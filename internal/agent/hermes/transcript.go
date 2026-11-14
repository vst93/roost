package hermes

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// transcriptSelect reads the raw message rows that make up a transcript.
// active=0 and compacted=1 rows are compaction artifacts: they are skipped for
// rendering but never deleted from the store.
const transcriptSelect = `
SELECT id, role, content, tool_calls, tool_name, reasoning, display_order, timestamp
FROM messages
WHERE session_id = ? AND active = 1 AND compacted = 0 AND id > ?
ORDER BY CASE WHEN display_order IS NULL THEN id ELSE display_order END ASC, id ASC
LIMIT ?`

// Transcript implements agent.Adapter. The incremental cursor is messages.id.
func (a *Adapter) Transcript(ctx context.Context, id string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	if id == "" {
		return nil, cur, fmt.Errorf("hermes: transcript: session id is required")
	}
	sqlLimit := limit
	if sqlLimit <= 0 {
		sqlLimit = -1 // unlimited
	}
	rows, err := a.db.QueryContext(ctx, transcriptSelect, id, cur.SinceID, sqlLimit)
	if err != nil {
		return nil, cur, fmt.Errorf("hermes: transcript %s: %w", id, err)
	}
	defer rows.Close()

	out := make([]proto.Event, 0, 64)
	next := cur
	for rows.Next() {
		var (
			msgID     int64
			role      string
			content   sql.NullString
			toolCalls sql.NullString
			toolName  sql.NullString
			reasoning sql.NullString
			dispOrder sql.NullInt64
			ts        float64
		)
		if err := rows.Scan(&msgID, &role, &content, &toolCalls, &toolName,
			&reasoning, &dispOrder, &ts); err != nil {
			return nil, cur, fmt.Errorf("hermes: transcript %s: scan: %w", id, err)
		}
		if ev, ok := renderMessage(msgID, role, nullString(content),
			nullString(toolCalls), nullString(toolName), nullString(reasoning), ts); ok {
			out = append(out, ev)
		}
		if msgID > next.SinceID {
			next.SinceID = msgID
		}
	}
	if err := rows.Err(); err != nil {
		return nil, cur, fmt.Errorf("hermes: transcript %s: %w", id, err)
	}
	if len(out) == 0 && limit <= 0 && cur.SinceID == 0 {
		// Empty transcript for a non-existent session is a caller mistake, not
		// a legitimate empty conversation: say so.
		if ok, err := a.sessionExists(ctx, id); err != nil {
			return nil, cur, err
		} else if !ok {
			return nil, cur, fmt.Errorf("hermes: unknown session %q", id)
		}
	}
	return out, next, nil
}

func (a *Adapter) sessionExists(ctx context.Context, id string) (bool, error) {
	var n int
	err := a.db.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE id = ?`, id).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("hermes: check session %s: %w", id, err)
	}
	return n > 0, nil
}

// renderMessage maps one Hermes message row to one proto.Event.
//
// Observed shapes in ~/.hermes/state.db (2026-11-14, Hermes 0.23.1):
//
//	role=user          content = plain text
//	role=assistant     content = reply text (often empty), tool_calls = JSON
//	                   array of {function:{name,arguments}}, reasoning = CoT text
//	role=tool          tool_name set, content = the tool result
//	role=session_meta  every other field empty (a boundary marker)
//
// One row becomes exactly one event. For assistant rows the payload that best
// describes the row wins: text > tool calls > reasoning.
func renderMessage(msgID int64, role, content, toolCalls, toolName, reasoning string, ts float64) (proto.Event, bool) {
	ev := proto.Event{
		ID:        msgID,
		Role:      role,
		Timestamp: floatToTime(ts),
	}
	switch role {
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

// renderToolCalls turns a messages.tool_calls JSON array into a display name and
// body. A single call shows its arguments; multiple calls (parallel tool use)
// show the raw JSON so nothing is silently dropped.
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
	name = strings.Join(names, ",")
	if len(calls) == 1 {
		return name, calls[0].Function.Arguments
	}
	return name, raw
}
