package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

const (
	// maxToolText bounds one tool argument/result body in an event. A single
	// custom_tool_call_output can be 24 KB on this machine; the UI collapses
	// tool rows, so a bounded summary is enough and keeps the wire small.
	maxToolText = 4000

	// maxToolArgs bounds the argument summary of a tool call.
	maxToolArgs = 400
)

// contentPart is one entry of a message's content array. Codex uses
// input_text/output/text/input_image/…
type contentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// rawItem is the union of every payload shape this adapter reads: a
// response_item payload, and an event_msg.item_completed item. Fields that do
// not apply to a given type stay zero; nothing is guessed from position.
//
// Observed on this machine (codex 0.154.0 rollouts, 0.167.1 exec):
// response_item: message, reasoning, custom_tool_call, custom_tool_call_output,
// function_call, function_call_output, additional_tools;
// item_completed item: UserMessage, AgentMessage, Reasoning, CommandExecution,
// FileChange, ImageView, Extension, ContextCompaction.
type rawItem struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Role string `json:"role"`

	// message
	Content []contentPart `json:"content"`
	Phase   string        `json:"phase"`

	// tool calls
	Name      string          `json:"name"`
	Namespace string          `json:"namespace"`
	Arguments json.RawMessage `json:"arguments"`
	Input     string          `json:"input"`
	CallID    string          `json:"call_id"`
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Query     string          `json:"query"`
	Action    json.RawMessage `json:"action"`

	// tool results / completed items
	Output           json.RawMessage `json:"output"`
	Command          []string        `json:"command"`
	AggregatedOutput string          `json:"aggregated_output"`
	ExitCode         *int            `json:"exit_code"`
	Status           string          `json:"status"`
	Changes          map[string]struct {
		Type string `json:"type"`
	} `json:"changes"`
	Text       string `json:"text"` // exec ThreadItem.agent_message
	Kind       string `json:"kind"`
	Path       string `json:"path"`
	DurationMS int64  `json:"durationMs"`
	Message    string `json:"message"`
}

// Transcript implements agent.Adapter. The incremental cursor is the 1-based
// line ordinal in the rollout file: it is monotonic, stable across reads, and
// needs no index. limit caps the number of events (not lines) returned.
func (a *Adapter) Transcript(ctx context.Context, id string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	path, err := a.findSessionFile(id)
	if err != nil {
		return nil, cur, err
	}
	return TranscriptFile(ctx, path, cur, limit)
}

// TranscriptFile reads a rollout by file path, with exactly the same mapping as
// Transcript. It exists for the herdr adapter (M6-H1), which resolves a pane's
// agent_session (kind=path, source=herdr:codex) to a rollout path: routing by
// path keeps the codex line mapping in one place instead of copying it.
func TranscriptFile(ctx context.Context, path string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, cur, fmt.Errorf("codex: open %s: %w", path, err)
	}
	defer f.Close()

	out := make([]proto.Event, 0, 64)
	next := cur
	reader := bufio.NewReaderSize(f, 256<<10)
	var ordinal int64
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			ordinal++
			if ordinal <= cur.SinceID {
				continue
			}
			if ordinal%64 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, cur, err
				}
			}
			out = append(out, mapLine(ordinal, line, cur.Expand)...)
			next.SinceID = ordinal
			if limit > 0 && len(out) >= limit {
				// Stop reading but keep the cursor at the last line consumed;
				// the rest is still on disk for the next call.
				out = out[:limit]
				return out, next, nil
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return nil, cur, fmt.Errorf("codex: read %s: %w", path, readErr)
		}
	}
	return out, next, nil
}

// mapLine maps one rollout line to zero or more events. full asks for
// untruncated tool bodies (agent.Cursor.Expand).
func mapLine(ordinal int64, raw []byte, full bool) []proto.Event {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	var env envelope
	if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
		return nil // torn/unknown line: skip, never fail the transcript
	}
	ts := env.Timestamp
	emit := func(ev proto.Event) []proto.Event {
		ev.ID = ordinal
		if ev.Timestamp.IsZero() {
			ev.Timestamp = ts
		}
		return []proto.Event{ev}
	}

	switch env.Type {
	case "response_item":
		var item rawItem
		if err := json.Unmarshal(env.Payload, &item); err != nil {
			return nil
		}
		return responseItem(item, ts, emit, full)
	case "event_msg":
		var ev struct {
			Type     string          `json:"type"`
			Item     *rawItem        `json:"item"`
			Info     *tokenInfo      `json:"info"`
			Reason   string          `json:"reason"`
			Error    json.RawMessage `json:"error"`
			Duration int64           `json:"duration_ms"`
		}
		if err := json.Unmarshal(env.Payload, &ev); err != nil {
			return nil
		}
		switch ev.Type {
		case "item_completed":
			if ev.Item == nil {
				return nil
			}
			ev2, ok := completedItem(*ev.Item, ts, full)
			if !ok {
				return nil
			}
			return emit(ev2)
		case "task_started":
			return emit(proto.Event{Role: "system", Type: proto.EventStatus, Text: "turn started"})
		case "task_complete":
			text := "turn complete"
			if ev.Duration > 0 {
				text += " in " + strconv.FormatInt(ev.Duration, 10) + " ms"
			}
			if msg := errorMessage(ev.Error); msg != "" {
				text += ": " + msg
			}
			return emit(proto.Event{Role: "system", Type: proto.EventStatus, Text: text})
		case "turn_aborted":
			text := "turn aborted"
			if ev.Reason != "" {
				text += ": " + ev.Reason
			}
			return emit(proto.Event{Role: "system", Type: proto.EventStatus, Text: text})
		case "token_count":
			if ev.Info == nil {
				return nil // info:null is a rate-limit-only heartbeat, not usage
			}
			return emit(proto.Event{Role: "system", Type: proto.EventMeta, Text: ev.Info.summary()})
		}
		return nil
	}
	return nil
}

// responseItem maps one response_item payload.
func responseItem(item rawItem, ts time.Time, emit func(proto.Event) []proto.Event, full bool) []proto.Event {
	switch item.Type {
	case "message":
		switch item.Role {
		case "user":
			if isInternalOnly(item.Content) {
				return nil // <environment_context> and friends are codex, not the user
			}
			return emit(proto.Event{Role: "user", Type: proto.EventUserMessage, Text: joinText(item.Content)})
		case "assistant":
			text := joinText(item.Content)
			if text == "" {
				return nil
			}
			return emit(proto.Event{Role: "assistant", Type: proto.EventAssistantText, Text: text})
		default:
			// role=developer is codex' own instructions (also additional_tools
			// carries role=developer); neither belongs in a chat.
			return nil
		}
	case "reasoning":
		// reasoning payloads are encrypted_content plus an optional summary;
		// this adapter drops them on purpose (docs/M5-C1.md §6).
		return nil
	case "additional_tools":
		return nil
	case "custom_tool_call", "function_call", "local_shell_call", "mcp_tool_call", "web_search_call":
		name, text := toolCallSummary(item, full)
		return emit(proto.Event{Role: "assistant", Type: proto.EventToolCall, ToolName: name, Text: text})
	case "custom_tool_call_output", "function_call_output", "local_shell_call_output":
		// Deliberately skipped: codex records every tool completion twice, once
		// as this response_item and once as an event_msg item_completed (with
		// the command, the exit code and the output). item_completed is the one
		// result channel (docs/M5-C1.md §4), so rendering both would double
		// every tool row. No rollout on this machine has a *_output without a
		// matching item_completed.
		return nil
	}
	return nil
}

// completedItem maps an event_msg item_completed item. Conversation items are
// skipped because the same content already arrived as a response_item.message
// (rendering both would double every line); tool items are the tool_result
// channel.
func completedItem(item rawItem, ts time.Time, full bool) (proto.Event, bool) {
	switch item.Type {
	case "UserMessage", "AgentMessage", "Reasoning", "ContextCompaction":
		return proto.Event{}, false
	}
	name, text := completedSummary(item)
	if name == "" && text == "" {
		return proto.Event{}, false
	}
	return proto.Event{Role: "tool", Type: proto.EventToolResult, ToolName: name, Text: cut(text, maxToolText, full), Timestamp: ts}, true
}

// toolCallSummary turns a tool-call payload into (name, argument summary).
// full skips the display bound on the arguments (agent.Cursor.Expand).
func toolCallSummary(item rawItem, full bool) (string, string) {
	switch item.Type {
	case "local_shell_call":
		args := string(item.Action)
		if args == "" || args == "null" {
			args = strings.Join(item.Command, " ")
		}
		return "local_shell", cut(args, maxToolArgs, full)
	case "mcp_tool_call":
		name := item.Tool
		if item.Server != "" {
			name = item.Server + "." + item.Tool
		}
		return name, cut(rawOrString(item.Arguments), maxToolArgs, full)
	case "web_search_call":
		return "web_search", cut(item.Query, maxToolArgs, full)
	}
	name := item.Name
	if name == "" {
		name = item.Type
	}
	args := item.Input
	if args == "" {
		args = rawOrString(item.Arguments)
	}
	return name, cut(args, maxToolArgs, full)
}

// completedSummary turns a completed tool item into (name, result summary).
func completedSummary(item rawItem) (string, string) {
	switch item.Type {
	case "CommandExecution":
		var b strings.Builder
		b.WriteString(strings.Join(item.Command, " "))
		if item.ExitCode != nil {
			b.WriteString("\nexit " + strconv.Itoa(*item.ExitCode))
		}
		if item.AggregatedOutput != "" {
			b.WriteString("\n" + item.AggregatedOutput)
		}
		return "command_execution", strings.TrimSpace(b.String())
	case "FileChange":
		paths := make([]string, 0, len(item.Changes))
		for p, c := range item.Changes {
			paths = append(paths, c.Type+" "+p)
		}
		if len(paths) == 0 {
			return "file_change", ""
		}
		return "file_change", strings.Join(paths, "\n")
	case "ImageView":
		return "image_view", item.Path
	case "Extension":
		text := item.Kind
		if item.DurationMS > 0 {
			text += " (" + strconv.FormatInt(item.DurationMS, 10) + " ms)"
		}
		return "extension", text
	}
	// Any future item type still surfaces as a tool result instead of
	// disappearing: the name is the native type, the body whatever text exists.
	body := item.AggregatedOutput
	if body == "" {
		body = outputText(item.Output)
	}
	if body == "" {
		body = item.Message
	}
	if body == "" {
		body = item.Path
	}
	if body == "" {
		body = item.Kind
	}
	return item.Type, body
}

// tokenInfo is event_msg.token_count.info.
type tokenInfo struct {
	TotalTokenUsage struct {
		InputTokens  int `json:"input_tokens"`
		CachedInput  int `json:"cached_input_tokens"`
		OutputTokens int `json:"output_tokens"`
		Reasoning    int `json:"reasoning_output_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"total_token_usage"`
	LastTokenUsage struct {
		InputTokens  int `json:"input_tokens"`
		CachedInput  int `json:"cached_input_tokens"`
		OutputTokens int `json:"output_tokens"`
		Reasoning    int `json:"reasoning_output_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"last_token_usage"`
}

func (t tokenInfo) summary() string {
	last, total := t.LastTokenUsage, t.TotalTokenUsage
	return fmt.Sprintf("tokens: last input=%d output=%d total=%d; session input=%d output=%d total=%d (cached %d)",
		last.InputTokens, last.OutputTokens, last.TotalTokens,
		total.InputTokens, total.OutputTokens, total.TotalTokens, total.CachedInput)
}

// joinText concatenates the text parts of a message.
func joinText(parts []contentPart) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(p.Text)
	}
	return b.String()
}

// outputText renders a tool output, which is either a string (function_call)
// or an array of content parts (custom_tool_call).
func outputText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []contentPart
	if err := json.Unmarshal(raw, &parts); err == nil {
		return joinText(parts)
	}
	return string(raw)
}

// rawOrString renders a JSON value that may be a string or an object.
func rawOrString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

// errorMessage renders the task_complete error object, which is either absent,
// null, or {"message": "..."}.
func errorMessage(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var e struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return ""
	}
	return e.Message
}

// cut applies the display bound to a tool body unless full is set (M11-C3).
// The bound is a rendering convenience, not a limit on what roost reads: the
// whole payload is already parsed before this is called.
func cut(s string, n int, full bool) string {
	if full {
		return s
	}
	return truncateRunes(s, n)
}

// truncateRunes cuts s to n runes and marks the cut.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
