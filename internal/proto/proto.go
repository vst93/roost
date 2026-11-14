// Package proto is the single source of truth for the shapes roost speaks:
// sessions, transcript events and status. Every adapter maps its native model
// into these types; clients render from these types only.
package proto

import "time"

// Status is the five-state agent status model (see PLAN.md D2). It is
// deliberately conservative: when a source cannot tell, the value is Unknown
// rather than a guess.
type Status string

const (
	StatusIdle    Status = "idle"
	StatusWorking Status = "working"
	StatusBlocked Status = "blocked"
	StatusDone    Status = "done"
	StatusUnknown Status = "unknown"
)

// EventType is the normalized transcript event vocabulary. Adapters that have
// richer native kinds fold them into these (e.g. Hermes' tool_calls JSON
// becomes one EventToolCall per call).
type EventType string

const (
	EventUserMessage   EventType = "user_message"
	EventAssistantText EventType = "assistant_text"
	EventThinking      EventType = "thinking"
	EventToolCall      EventType = "tool_call"
	EventToolResult    EventType = "tool_result"
	EventSessionMeta   EventType = "session_meta"
)

// Session is one agent conversation as listed in a sidebar.
//
// JSON keys are fixed by the M0-H spec and are shared with the future hub/API:
// id agent title source cwd profile message_count tool_call_count updated_at
// status cost_usd git_branch
type Session struct {
	ID            string     `json:"id"`
	Agent         string     `json:"agent"`
	Title         string     `json:"title"`
	Source        string     `json:"source"`
	Cwd           string     `json:"cwd"`
	Profile       string     `json:"profile"`
	MessageCount  int        `json:"message_count"`
	ToolCallCount int        `json:"tool_call_count"`
	UpdatedAt     *time.Time `json:"updated_at"` // null when the source has no activity timestamp
	Status        Status     `json:"status"`
	CostUSD       float64    `json:"cost_usd"`
	GitBranch     string     `json:"git_branch"`
}

// Event is one rendered transcript line.
//
// ID is the adapter's monotonic cursor (for Hermes: messages.id). Several
// events may share one ID when a single native record expands to more than one
// event (thinking + text + tool calls in one assistant message).
type Event struct {
	ID        int64     `json:"id"`
	Role      string    `json:"role"`
	Type      EventType `json:"type"`
	Text      string    `json:"text"`
	ToolName  string    `json:"tool_name"`
	Timestamp time.Time `json:"timestamp"`
}

// SearchHit is one full-text result.
type SearchHit struct {
	SessionID string    `json:"session_id"`
	MessageID int64     `json:"message_id"`
	Role      string    `json:"role"`
	Snippet   string    `json:"snippet"`
	Timestamp time.Time `json:"timestamp"`
}
