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
	// EventStatus is a turn boundary an adapter's native log records
	// (started / finished / aborted). Codex emits these from
	// task_started/task_complete/turn_aborted (M5-C1).
	EventStatus EventType = "status"
	// EventMeta is adapter metadata that is not part of the conversation:
	// token counts, context window. Codex emits these from token_count.
	EventMeta EventType = "meta"
	// EventTurnResult and EventError are the write-side terminal envelopes
	// (M1-H): a headless turn ends with one result frame carrying the exit code
	// and token counts, or with an error frame.
	EventTurnResult EventType = "result"
	EventError      EventType = "error"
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
	// SessionID names the session a pushed event is about (M6-H3). It is
	// omitted for transcript events, where the id is already in the URL, and
	// present on the SSE feed, which carries many sessions on one channel.
	SessionID string `json:"session_id,omitempty"`
	// RequestID names the pending service request a `status` event stands for
	// (M7-H1). Hermes' approval/clarify arrive as server→client JSON-RPC
	// requests that must be answered by id; the id rides along so a client can
	// answer exactly the request it rendered instead of guessing.
	RequestID string `json:"request_id,omitempty"`
}

// Tokens is the token accounting a headless turn reports in its terminal frame.
// Zero values mean "not reported", never "zero cost".
type Tokens struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	Total      int `json:"total"`
	CacheRead  int `json:"cache_read"`
	CacheWrite int `json:"cache_write"`
}

// SendEvent is one event from a headless turn (M1-H write side). It is Event
// plus the fields only the terminal envelope has (exit code, error, tokens,
// duration) and the native frame type it came from, so a client can show both
// the normalized view and the raw provenance.
//
// Frame is the adapter's native frame name (for Hermes: system/text/tool_use/
// tool_result/result). Unknown native frames never reach here: they are ignored
// by the frame parser rather than guessed at.
type SendEvent struct {
	Seq        int       `json:"seq"`
	Type       EventType `json:"type"`
	Frame      string    `json:"frame"`
	SessionID  string    `json:"session_id,omitempty"`
	Text       string    `json:"text,omitempty"`
	ToolName   string    `json:"tool_name,omitempty"`
	IsError    bool      `json:"is_error,omitempty"`
	ExitCode   *int      `json:"exit_code,omitempty"`
	Error      string    `json:"error,omitempty"`
	Tokens     *Tokens   `json:"tokens,omitempty"`
	DurationMS int64     `json:"duration_ms,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
	// RequestID is set on an `approval`/`clarify` status event (M7-H1): the
	// service request id an approval answer must carry.
	RequestID string `json:"request_id,omitempty"`
}

// Approval is one server→client request that is waiting for a human: an
// approval (may I run this command?) or a clarify (a question the agent needs
// answered). Hermes blocks the agent until it is answered, so this is the one
// place where roost can *unblock* a turn without sending text.
//
// It exists only at runtime (docs/PRINCIPLES.md rule 9): there is no table for
// it, which is why D0 forbids reading the agent database — the useful half of
// the protocol is not in there.
type Approval struct {
	// RequestID is what an answer must carry: the service id when it has one,
	// else the JSON-RPC frame id.
	RequestID string `json:"request_id"`
	// SessionID is roost (stored) session id, so a UI can show which session
	// is blocked.
	SessionID string `json:"session_id,omitempty"`
	// Kind is the native request method: approval | clarify | sudo | secret …
	Kind string `json:"kind"`
	// Prompt is the one line a human needs: the command, or the question.
	Prompt string `json:"prompt,omitempty"`
	// Choices is the answer set the service offered (approval only). An empty
	// list with WantsValue false means roost cannot answer it and the UI must
	// say so rather than invent a value.
	Choices []string `json:"choices,omitempty"`
	// WantsValue marks a request whose answer is one string rather than a
	// choice: Hermes' `sudo` and `secret` prompts, whose bridge (`_ask`) reads
	// {"value": …}. With it set, the UI offers a masked field; an empty
	// Choices plus WantsValue false is still "open the agent's own window".
	WantsValue bool `json:"wants_value,omitempty"`
	// Questions is what a clarify is asking (clarify only): the ids an answer
	// must carry and the text a person reads. Without the ids a client can see
	// the question but not answer it — which is exactly what roost could do
	// before this field existed, so it is the wire's, not a UI detail.
	Questions []Question `json:"questions,omitempty"`
	// Since is when roost saw the request, not when the agent asked (the wire
	// frame carries no timestamp).
	Since time.Time `json:"since"`
}

// Question is one of a clarify request's questions. The id is the service's:
// an answer is sent as {id: text}, so a client that renames or reorders the
// questions still answers the right one.
type Question struct {
	ID       string `json:"id"`
	Question string `json:"question,omitempty"`
	// Choices is the answer set the service offered for this question (a
	// clarify question may carry 1–4, the first often marked recommended).
	// An empty list is an open question: the person types the answer. The
	// labels are the service's own words, kept verbatim so a person comparing
	// this screen with the agent's terminal sees the same options.
	Choices []string `json:"choices,omitempty"`
	// MultiSelect says the service wants more than one of Choices. The window
	// offers the choices as toggle buttons and sends the picked labels as the
	// JSON array the service parses (`tools/clarify_tool.py` `_clean_answer`),
	// leaving the text field as the "Other" free-text row.
	MultiSelect bool `json:"multi_select,omitempty"`
}

// SearchHit is one full-text result.
type SearchHit struct {
	SessionID string `json:"session_id"`
	MessageID int64  `json:"message_id"`
	Role      string `json:"role"`
	// Source is the session's source label ("cli", "feishu", …) so a result
	// list can be told apart and filtered. Omitted when the backend does not
	// report one — an empty string is "unknown", never a guess.
	Source    string    `json:"source,omitempty"`
	Snippet   string    `json:"snippet"`
	Timestamp time.Time `json:"timestamp"`
}
