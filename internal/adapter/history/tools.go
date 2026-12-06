package history

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
)

func historyTool(name, input string) core.Event {
	e := core.Event{Kind: core.EventTool, Role: core.RoleTool, Tool: name, Title: firstLine(input, 90), Text: input}
	switch name {
	case "AskUserQuestion", "request_user_input", "functions.request_user_input", "functions.request_user_input_async":
		var args struct {
			Questions []struct {
				ID       string `json:"id"`
				Question string `json:"question"`
				Multi    bool   `json:"multiSelect"`
				Options  []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		}
		if json.Unmarshal([]byte(input), &args) == nil {
			for _, field := range args.Questions {
				if field.Question == "" {
					continue
				}
				q := core.AskQ{ID: field.ID, Question: field.Question, Multi: field.Multi}
				for _, opt := range field.Options {
					q.Options = append(q.Options, opt.Label)
				}
				e.Questions = append(e.Questions, q)
			}
		}
		if len(e.Questions) > 0 {
			e.Title = e.Questions[0].Question
		}
	case "Agent", "Task", "subagent", "spawn_agent", "collaboration.spawn_agent":
		var args struct {
			Description string `json:"description"`
			Agent       string `json:"agent"`
			Task        string `json:"task"`
			TaskName    string `json:"task_name"`
		}
		if json.Unmarshal([]byte(input), &args) == nil {
			for _, title := range []string{args.Description, args.TaskName, args.Agent, args.Task} {
				if strings.TrimSpace(title) != "" {
					e.Title = firstLine(title, 90)
					break
				}
			}
		}
	}
	return e
}

func historyResult(id, callID, text string, at time.Time, failed bool) core.Event {
	status := "completed"
	if failed {
		status = "failed"
	}
	return core.Event{ID: id, Kind: core.EventTool, Role: core.RoleTool, Tool: "result", ToolCallID: callID,
		Title: firstLine(text, 90), Text: text, At: at, ToolStatus: status}
}

func joinToolResults(events []core.Event) []core.Event {
	calls := make(map[string]int)
	out := events[:0]
	for _, event := range events {
		if event.Role == core.RoleUser {
			// A tool-call ID is scoped to the assistant turn that created it.
			// Clear stale entries at a user boundary so malformed or replayed
			// history cannot attach a later result to an earlier assistant turn.
			clear(calls)
		}
		if event.ToolCallID != "" {
			if event.ToolStatus == "" {
				calls[event.ToolCallID] = len(out)
			} else if index, ok := calls[event.ToolCallID]; ok && index < len(out) {
				call := &out[index]
				if call.Output != "" && event.Text != "" {
					call.Output += "\n"
				}
				call.Output += event.Text
				call.ToolStatus = event.ToolStatus
				continue
			}
		}
		out = append(out, event)
	}
	return out
}
