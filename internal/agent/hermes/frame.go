package hermes

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/vst93/roost/internal/proto"
)

// Frame is one line of `hermes chat -q … --format stream-json` output.
//
// The protocol is documented in the Hermes source (`hermes_cli/stream_json.py`,
// v0.23.1) and was verified by running it (docs/M1-H.md §1):
//
//	system/init                          once, before the agent is built
//	text            {text}               one delta per model chunk (concatenate them)
//	tool_use        {name,input,tool_call_id}
//	tool_result     {name,output,is_error,duration_ms,tool_call_id}
//	result          {session_id,exit_code,text,tokens{...},duration_ms,error?}
//
// Every frame also carries `timestamp` (epoch milliseconds). Frames are JSONL on
// stdout — not SSE. stdout is *not* pure JSONL in practice: Hermes prints some
// diagnostics there too (verified: "Error: No session found matching 'x'." lands
// on stdout between frames), so ParseFrame rejects non-object lines and the
// caller keeps them as noise instead of failing the turn.
//
// Unknown frame types (a newer Hermes adding one) are parsed into Frame with
// Type kept verbatim and produce no normalized event — they are ignored, never
// fatal, and never panic.
type Frame struct {
	Type       string          `json:"type"`
	Subtype    string          `json:"subtype,omitempty"`
	Model      string          `json:"model,omitempty"`
	SessionID  string          `json:"session_id,omitempty"`
	Text       string          `json:"text,omitempty"`
	Name       string          `json:"name,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Input      json.RawMessage `json:"input,omitempty"`
	Output     string          `json:"output,omitempty"`
	IsError    bool            `json:"is_error,omitempty"`
	ExitCode   *int            `json:"exit_code,omitempty"`
	Error      string          `json:"error,omitempty"`
	ReplayGap  bool            `json:"replay_gap,omitempty"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	Tokens     *proto.Tokens   `json:"tokens,omitempty"`
	Timestamp  int64           `json:"timestamp,omitempty"` // epoch milliseconds

	// Raw is the original line (unknown fields preserved), for --stream
	// passthrough: roost must not silently drop a field a newer Hermes added.
	Raw json.RawMessage `json:"-"`
}

// ParseFrame decodes one stdout line. ok is false for blank lines, non-JSON
// diagnostics and anything that is not a JSON object: those are noise, not
// protocol violations.
func ParseFrame(line []byte) (Frame, bool) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Frame{}, false
	}
	var f Frame
	if err := json.Unmarshal(trimmed, &f); err != nil {
		return Frame{}, false
	}
	if f.Type == "" {
		// A JSON object without a type is not a frame we can name.
		return Frame{}, false
	}
	f.Raw = append(json.RawMessage(nil), trimmed...)
	return f, true
}

// Time is the frame's own timestamp (epoch ms), zero when absent.
func (f Frame) Time() time.Time {
	if f.Timestamp == 0 {
		return time.Time{}
	}
	return time.UnixMilli(f.Timestamp).UTC()
}

// Event normalizes a frame into the roost vocabulary. ok is false for frame
// types this adapter does not model yet (ignored on purpose).
func (f Frame) Event(seq int) (proto.SendEvent, bool) {
	ev := proto.SendEvent{
		Seq:       seq,
		Frame:     f.Type,
		SessionID: f.SessionID,
		Timestamp: f.Time(),
	}
	switch f.Type {
	case "system":
		// system/init: the model and (on a new session) still-empty session id.
		ev.Type = proto.EventSessionMeta
		ev.Text = f.Model
	case "text":
		ev.Type = proto.EventAssistantText
		ev.Text = f.Text
	case "tool_use":
		ev.Type = proto.EventToolCall
		ev.ToolName = f.Name
		if len(f.Input) > 0 {
			ev.Text = string(f.Input)
		}
	case "tool_result":
		ev.Type = proto.EventToolResult
		ev.ToolName = f.Name
		ev.Text = f.Output
		ev.IsError = f.IsError
	case "result":
		ev.Type = proto.EventTurnResult
		ev.Text = f.Text
		ev.ExitCode = f.ExitCode
		ev.Error = f.Error
		ev.Tokens = f.Tokens
		ev.DurationMS = f.DurationMS
	case "error":
		ev.Type = proto.EventError
		ev.Error = f.Error
		ev.Text = f.Text
	default:
		return proto.SendEvent{}, false
	}
	return ev, true
}
