package hermes

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/proto"
)

// This file is the one place where the gateway's event vocabulary becomes
// roost's. The mapping (M7-H1 spec, docs/M7-H1.md §3):
//
//	message.delta      → assistant_text   (a chunk; the UI merges consecutive ones)
//	thinking.delta     → thinking         (the model's reasoning, when shown)
//	reasoning.delta    → thinking         (same, for providers that stream it)
//	tool.start         → tool_call
//	tool.complete      → tool_result
//	session.usage      → meta             (token accounting)
//	message.complete   → result           (the turn's terminal envelope)
//	message.start      → status           ("turn started")
//	approval (request) → status           ("approval: <command>" + request_id)
//	clarify  (request) → status           ("clarify: N questions" + request_id)
//
// Everything else the gateway pushes (session.info, session.title,
// sessions.changed, tool.generating, message.interim, request.cancel) is
// deliberately not mapped: roost has no place for it yet, and inventing one
// would be a guess. Unknown types are ignored, never fatal — a newer Hermes may
// add one at any time.
//
// The wire envelope carries no timestamp of its own (`params` is
// {type, session_id, payload, seq}), so the time a roost event carries is the
// moment it was read. The database path could report a stored timestamp; the
// runtime path cannot, and a fabricated one would be worse than "now".

// mapEvent normalizes one gateway event. ok is false for types roost does not
// model (they are dropped on purpose).
func mapEvent(ev hermes.Event, storedID string) (proto.SendEvent, bool) {
	out := proto.SendEvent{
		Seq:       int(ev.Seq),
		Frame:     ev.Type,
		SessionID: storedID,
		Timestamp: time.Now().UTC(),
	}
	switch ev.Type {
	case "message.delta":
		var p struct {
			Text    *string `json:"text"`
			TurnID  string  `json:"turn_id"`
			Segment *int    `json:"segment"`
			Offset  *int    `json:"offset"`
		}
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			return out, false
		}
		// A null text is the gateway's segment boundary (before tool lines), not
		// an empty chunk: it must not become an empty assistant event.
		if p.Text == nil || *p.Text == "" {
			return out, false
		}
		out.Type = proto.EventAssistantText
		out.Text = *p.Text

	case "thinking.delta", "reasoning.delta", "reasoning.available":
		var p struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(ev.Payload, &p); err != nil || p.Text == "" {
			return out, false
		}
		out.Type = proto.EventThinking
		out.Text = p.Text

	case "tool.start":
		var p struct {
			ToolID   string          `json:"tool_id"`
			Name     string          `json:"name"`
			Args     json.RawMessage `json:"args"`
			ArgsText string          `json:"args_text"`
			Preview  string          `json:"preview"`
		}
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			return out, false
		}
		out.Type = proto.EventToolCall
		out.ToolName = p.Name
		switch {
		case p.ArgsText != "":
			out.Text = p.ArgsText
		case len(p.Args) > 0 && string(p.Args) != "null":
			out.Text = string(p.Args)
		default:
			out.Text = p.Preview
		}

	case "tool.complete":
		var p struct {
			ToolID     string          `json:"tool_id"`
			Name       string          `json:"name"`
			Result     json.RawMessage `json:"result"`
			Summary    string          `json:"summary"`
			ResultText string          `json:"result_text"`
			InlineDiff string          `json:"inline_diff"`
			DurationS  float64         `json:"duration_s"`
		}
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			return out, false
		}
		out.Type = proto.EventToolResult
		out.ToolName = p.Name
		switch {
		case p.ResultText != "":
			out.Text = p.ResultText
		case p.Summary != "":
			out.Text = p.Summary
		case len(p.Result) > 0 && string(p.Result) != "null":
			out.Text = string(p.Result)
		}
		if p.DurationS > 0 {
			out.DurationMS = int64(p.DurationS * 1000)
		}

	case "session.usage":
		var p struct {
			Usage *usage `json:"usage"`
		}
		if err := json.Unmarshal(ev.Payload, &p); err != nil || p.Usage == nil {
			return out, false
		}
		out.Type = proto.EventMeta
		out.Tokens = p.Usage.tokens()

	case "message.complete":
		var p struct {
			Text          json.RawMessage `json:"text"`
			Usage         *usage          `json:"usage"`
			Status        string          `json:"status"`
			Error         string          `json:"error"`
			FailureReason string          `json:"failure_reason"`
		}
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			return out, false
		}
		out.Type = proto.EventTurnResult
		out.Text = rawText(p.Text)
		out.Tokens = p.Usage.tokens()
		switch {
		case p.Error != "":
			out.Error = p.Error
		case p.FailureReason != "":
			out.Error = p.FailureReason
		}

	case "message.start":
		out.Type = proto.EventStatus
		out.Text = "turn started"

	default:
		return out, false
	}
	return out, true
}

// usage is the gateway's token accounting (contracts/common.py::Usage). Only the
// counters roost renders are decoded; the zero value means "not reported", never
// "zero cost".
type usage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	Total      int `json:"total"`
	CacheRead  int `json:"cache_read"`
	CacheWrite int `json:"cache_write"`
}

func (u *usage) tokens() *proto.Tokens {
	if u == nil {
		return nil
	}
	return &proto.Tokens{
		Input:      u.Input,
		Output:     u.Output,
		Total:      u.Total,
		CacheRead:  u.CacheRead,
		CacheWrite: u.CacheWrite,
	}
}

// approvalEvent turns an approval server request into the `status` event the M7
// spec asks for: text "approval: <command>", plus the request_id so a later
// approval UI can answer exactly this request (docs/M7-H1.md §3).
func approvalEvent(req hermes.Request, storedID string) (proto.SendEvent, bool) {
	ev := proto.SendEvent{
		Frame:     req.Method,
		SessionID: storedID,
		Timestamp: time.Now().UTC(),
		RequestID: req.ID,
	}
	switch req.Method {
	case "approval":
		var p struct {
			RequestID   string `json:"request_id"`
			Command     string `json:"command"`
			Description string `json:"description"`
			ToolName    string `json:"tool_name"`
		}
		_ = json.Unmarshal(req.Params, &p)
		ev.Type = proto.EventStatus
		ev.ToolName = p.ToolName
		if p.RequestID != "" {
			// The service's own id is what an answer must carry; the JSON-RPC id
			// (srq-…) is the transport's correlation id. Both are kept: the event
			// carries the service id when it has one.
			ev.RequestID = p.RequestID
		}
		cmd := p.Command
		if cmd == "" {
			cmd = p.Description
		}
		ev.Text = "approval: " + cmd
		return ev, true
	case "clarify":
		// Same wire field as digestRequest: Hermes calls a question's id `qid`,
		// and reading `id` here would count every question as id-less (M49-H21).
		qs := clarifyQuestions(req.Params)
		ev.Type = proto.EventStatus
		ev.Text = "clarify: " + plural(len(qs), "question")
		if len(qs) > 0 && qs[0].Question != "" {
			ev.Text += ": " + qs[0].Question
		}
		return ev, true
	case "sudo", "secret":
		// M58-H30: the prompt a person reads before typing the value. Same params
		// as digestRequest (sudo: command; secret: prompt + env); the value itself
		// is only ever sent back, never echoed here.
		var p struct {
			Command string `json:"command"`
			Prompt  string `json:"prompt"`
			EnvVar  string `json:"env_var"`
		}
		_ = json.Unmarshal(req.Params, &p)
		ev.Type = proto.EventStatus
		switch req.Method {
		case "sudo":
			ev.Text = "sudo: " + p.Command
		case "secret":
			ev.Text = "secret: " + p.Prompt
			if p.EnvVar != "" {
				ev.Text = strings.TrimSpace(ev.Text + " (" + p.EnvVar + ")")
			}
		}
		return ev, true
	default:
		// vault.*/GUI bridges need a shape roost does not know; surfacing them
		// as a status line is honest, and the request is declined below.
		ev.Type = proto.EventStatus
		ev.Text = req.Method + ": roost cannot answer this request yet"
		return ev, true
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// rawText decodes the terminal envelope's text, which the contract types as
// `str | JsonValue`: a string is the reply, anything else is passed through as
// its JSON so it is never silently dropped.
func rawText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

// roleFor is the display role of a pushed event (the SSE feed renders it).
func roleFor(t proto.EventType) string {
	switch t {
	case proto.EventAssistantText, proto.EventThinking:
		return "assistant"
	case proto.EventToolCall, proto.EventToolResult:
		return "tool"
	case proto.EventStatus, proto.EventMeta:
		return "system"
	default:
		return "assistant"
	}
}
