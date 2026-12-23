package history

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
)

// codexHistoryFile matches Codex rollouts. Archived rollouts are zstd
// compressed and keep the rollout- prefix.
func codexHistoryFile(path string) bool {
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, ".jsonl") {
		return true
	}
	if isCompressedTranscript(lower) {
		base := strings.ToLower(filepath.Base(lower))
		return strings.HasPrefix(base, "rollout-")
	}
	return false
}

// codexHistoryMode reads session_meta.history_mode without decoding the whole
// row. Newer Codex (including the desktop app) writes paginated rollouts whose
// completed items carry the visible messages.
func codexHistoryMode(line []byte) (string, bool) {
	if !strings.Contains(string(line), `"session_meta"`) || !strings.Contains(string(line), `"history_mode"`) {
		return "", false
	}
	var row struct {
		Type    string `json:"type"`
		Payload struct {
			HistoryMode string `json:"history_mode"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &row) != nil || row.Type != "session_meta" {
		return "", false
	}
	return row.Payload.HistoryMode, true
}

// codexRolloutHead reads the first non-empty line of a rollout (plain or
// compressed), bounded so a huge header cannot stall listing.
func codexRolloutHead(path string) []byte {
	f, err := openTranscript(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 64<<10))
	sc.Buffer(make([]byte, 0, 8<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(string(sc.Bytes()))
		if line == "" {
			continue
		}
		return []byte(line)
	}
	return nil
}

// codexAccept skips rollouts Codex classifies as internal or subagent work:
// they live beside user sessions but are not conversations a person opened.
// Legacy rollouts without session_meta stay visible.
func codexAccept(_ context.Context, path string) bool {
	line := codexRolloutHead(path)
	if len(line) == 0 {
		return true
	}
	var row struct {
		Type    string         `json:"type"`
		Payload map[string]any `json:"payload"`
	}
	if json.Unmarshal(line, &row) != nil || row.Type != "session_meta" || row.Payload == nil {
		return true
	}
	if threadSource, _ := row.Payload["thread_source"].(string); threadSource != "" {
		switch strings.ToLower(strings.TrimSpace(threadSource)) {
		case "user":
			return true
		case "subagent", "guardian_review", "memory_consolidation":
			return false
		}
	}
	if tag := codexUnionTag(row.Payload["source"]); tag == "internal" || tag == "subagent" {
		return false
	}
	return true
}

// codexUnionTag reads a bare string or a single-key tagged object, as Rust's
// serde enum serializes Codex session_meta.source.
func codexUnionTag(v any) string {
	switch x := v.(type) {
	case string:
		return strings.ToLower(strings.TrimSpace(x))
	case map[string]any:
		if len(x) != 1 {
			return ""
		}
		for k := range x {
			return strings.ToLower(strings.TrimSpace(k))
		}
	}
	return ""
}

// codexHeaderCwd returns the session_meta cwd for a rollout.
func codexHeaderCwd(path string) string {
	line := codexRolloutHead(path)
	if len(line) == 0 {
		return ""
	}
	var row struct {
		Type    string `json:"type"`
		Payload struct {
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &row) != nil || row.Type != "session_meta" {
		return ""
	}
	return row.Payload.Cwd
}

func savedCodex(_ string, row savedRow) (string, string, bool) {
	if row.Type != "session_meta" {
		return "", "", false
	}
	id := firstNonEmptyString(row.Payload.ID, row.Payload.SessionID, row.Payload.ThreadID, row.ID)
	if !sessionUUID.MatchString(id) {
		return "", "", false
	}
	return id, row.Payload.Cwd, true
}

func resolveCodex(id, cwd string) string {
	roots := codexRoots()
	if id != "" {
		for _, root := range roots {
			if path := findNamedFile(root, id); path != "" {
				return path
			}
		}
	}
	if cwd != "" {
		for _, root := range roots {
			if path := newestCodexForCwd(root, cwd); path != "" {
				return path
			}
		}
	}
	return ""
}

// mapCodexMode maps a Codex rollout row. Paginated rollouts show completed
// items from event_msg; legacy rollouts show response_item records and the
// event_msg user/agent messages.
func mapCodexMode(row map[string]any, n int, paginated bool) []core.Event {
	typ, _ := row["type"].(string)
	id := fmt.Sprintf("l%d", n)
	at := timestamp(row)
	switch typ {
	case "turn_context":
		// A Codex rollout records the route and the reasoning depth once per
		// turn, in the same row that carries the sandbox policy. Reading it is
		// what lets the composer show "high" instead of nothing at all: the
		// messages themselves never repeat it.
		payload, _ := row["payload"].(map[string]any)
		if payload == nil {
			return nil
		}
		model, _ := payload["model"].(string)
		effort := core.ReasoningOf(payload["effort"], payload["reasoning_effort"], payload["reasoning"])
		if model == "" && effort.Raw == "" {
			return nil
		}
		return []core.Event{{
			ID: id, Kind: core.EventNotice, Role: core.RoleSystem, At: at,
			Model: model, Reasoning: effort,
		}}
	case "response_item":
		if paginated {
			// Paginated rollouts repeat messages as completed items; response
			// items keep only the tool calls there.
			item, _ := row["payload"].(map[string]any)
			if item == nil {
				return nil
			}
			switch item["type"] {
			case "message", "reasoning", "image_generation_call":
				return nil
			}
		}
		item, _ := row["payload"].(map[string]any)
		if item == nil {
			return nil
		}
		switch item["type"] {
		case "message":
			role, _ := item["role"].(string)
			text := contentText(item["content"])
			atts := attachmentsFromContent(item["content"])
			if !hasTextOrAttachments(text, atts) {
				return nil
			}
			r := core.RoleAssistant
			if role == "user" {
				r = core.RoleUser
			} else if role != "assistant" {
				return nil
			}
			return []core.Event{{ID: id, Kind: core.EventMessage, Role: r, Text: text, At: at, Attachments: atts}}
		case "function_call", "custom_tool_call", "local_shell_call":
			name, _ := item["name"].(string)
			if name == "" && item["type"] == "local_shell_call" {
				name = "shell"
			}
			args := jsonText(item["arguments"])
			if args == "" {
				args = jsonText(item["input"])
			}
			if args == "" {
				if action, _ := item["action"].(map[string]any); action != nil {
					if cmd := commandText(action["command"]); cmd != "" {
						b, _ := json.Marshal(map[string]any{"command": cmd})
						args = string(b)
					}
				}
			}
			if args == "" {
				args = jsonText(item["action"])
			}
			if args == "" && item["command"] != nil {
				args = jsonText(map[string]any{"command": commandText(item["command"])})
			}
			call := historyTool(name, args)
			call.ID, call.At, call.ToolCallID = id, at, jsonText(item["call_id"])
			return []core.Event{call}
		case "function_call_output", "custom_tool_call_output":
			out := codexOutputText(item["output"])
			result := historyResult(id, jsonText(item["call_id"]), out, at, false)
			result.Attachments = attachmentsFromContent(item["output"])
			return []core.Event{result}
		case "reasoning":
			text := contentText(item["summary"])
			if strings.TrimSpace(text) == "" {
				text = contentText(item["text"])
			}
			if strings.TrimSpace(text) == "" {
				text = contentText(item["content"])
			}
			if strings.TrimSpace(text) == "" {
				return nil
			}
			return []core.Event{{ID: id, Kind: core.EventThinking, Role: core.RoleAssistant, Text: text, At: at}}
		}
	case "event_msg":
		payload, _ := row["payload"].(map[string]any)
		if payload == nil {
			return nil
		}
		switch payload["type"] {
		case "user_message":
			if paginated {
				return nil
			}
			text, _ := payload["message"].(string)
			if strings.TrimSpace(text) == "" {
				return nil
			}
			return []core.Event{{ID: id, Kind: core.EventMessage, Role: core.RoleUser, Text: text, At: at}}
		case "agent_message":
			if paginated {
				return nil
			}
			text, _ := payload["message"].(string)
			if strings.TrimSpace(text) == "" {
				return nil
			}
			return []core.Event{{ID: id, Kind: core.EventMessage, Role: core.RoleAssistant, Text: text, At: at}}
		case "item_completed":
			return mapCodexCompleted(payload, id, at)
		case "task_complete":
			if text := errorMessageText(payload["error"]); text != "" {
				return []core.Event{historyError(id+"-error", text, at)}
			}
		case "error", "stream_error":
			text := errorMessageText(payload["error"])
			if text == "" {
				text = errorMessageText(payload["message"])
			}
			if text == "" {
				text = errorMessageText(payload)
			}
			if text != "" {
				return []core.Event{historyError(id+"-error", text, at)}
			}
		}
	}
	return nil
}

func mapCodexCompleted(payload map[string]any, id string, at time.Time) []core.Event {
	item, _ := payload["item"].(map[string]any)
	if item == nil {
		return nil
	}
	itemID := firstNonEmptyString(jsonText(item["id"]), id)
	switch item["type"] {
	case "UserMessage", "user_message":
		text := contentText(item["content"])
		atts := attachmentsFromContent(item["content"])
		if strings.TrimSpace(text) == "" {
			text, _ = item["text"].(string)
		}
		if !hasTextOrAttachments(text, atts) {
			return nil
		}
		return []core.Event{{ID: itemID, Kind: core.EventMessage, Role: core.RoleUser, Text: text, At: at, Attachments: atts}}
	case "AgentMessage", "agent_message":
		text := contentText(item["content"])
		atts := attachmentsFromContent(item["content"])
		if strings.TrimSpace(text) == "" {
			text, _ = item["text"].(string)
		}
		if !hasTextOrAttachments(text, atts) {
			return nil
		}
		return []core.Event{{ID: itemID, Kind: core.EventMessage, Role: core.RoleAssistant, Text: text, At: at, Attachments: atts}}
	case "Reasoning", "reasoning":
		text := contentText(item["summary_text"])
		if text == "" {
			text = contentText(item["summary"])
		}
		if text == "" {
			text = contentText(item["raw_content"])
		}
		if text == "" {
			text = contentText(item["content"])
		}
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return []core.Event{{ID: itemID, Kind: core.EventThinking, Role: core.RoleAssistant, Text: text, At: at}}
	case "CommandExecution", "command_execution":
		cmd := commandText(item["command"])
		args, _ := json.Marshal(map[string]any{"command": cmd})
		call := historyTool("shell", string(args))
		call.ID, call.At, call.ToolCallID = itemID, at, itemID
		out := codexOutputText(item["aggregated_output"])
		if out == "" {
			out = codexOutputText(item["aggregatedOutput"])
		}
		if out == "" {
			return []core.Event{call}
		}
		return []core.Event{call, historyResult(itemID+"-result", itemID, out, at, false)}
	case "FileChange", "file_change":
		changes := item["changes"]
		paths := []string{}
		diffs := []string{}
		switch list := changes.(type) {
		case []any:
			for _, c := range list {
				if m, _ := c.(map[string]any); m != nil {
					paths = append(paths, jsonText(m["path"]))
					diffs = append(diffs, jsonText(m["diff"]))
				}
			}
		case map[string]any:
			for path, c := range list {
				paths = append(paths, path)
				if m, _ := c.(map[string]any); m != nil {
					diffs = append(diffs, jsonText(m["unified_diff"]))
				}
			}
		}
		args, _ := json.Marshal(map[string]any{"path": strings.Join(paths, ", ")})
		call := historyTool("apply_patch", string(args))
		call.ID, call.At, call.ToolCallID = itemID, at, itemID
		out := strings.Join(diffs, "\n")
		if out == "" {
			return []core.Event{call}
		}
		return []core.Event{call, historyResult(itemID+"-result", itemID, out, at, false)}
	case "McpToolCall", "mcp_tool_call", "WebSearch", "web_search":
		name := firstNonEmptyString(jsonText(item["tool"]), jsonText(item["name"]), "tool")
		args := jsonText(item["arguments"])
		if args == "" {
			args = jsonText(map[string]any{"query": jsonText(item["query"])})
		}
		call := historyTool(name, args)
		call.ID, call.At, call.ToolCallID = itemID, at, itemID
		return []core.Event{call}
	}
	return nil
}

// mapCodex is the registry's row mapper for legacy and non-stateful scans.
func mapCodex(row map[string]any, n int) []core.Event {
	return mapCodexMode(row, n, false)
}

func commandText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		parts := make([]string, 0, len(x))
		for _, p := range x {
			if s, ok := p.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " ")
	}
	return jsonText(v)
}

func codexOutputText(v any) string {
	if m, ok := v.(map[string]any); ok {
		if text := contentText(m["content"]); text != "" {
			return text
		}
		if text := contentText(m["output"]); text != "" {
			return text
		}
	}
	return contentText(v)
}
