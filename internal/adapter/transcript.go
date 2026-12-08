package adapter

import "github.com/vst93/roost/internal/core"

// FoldToolResults joins a result to its call when both are present in this
// snapshot. Results whose call is outside the snapshot stay visible.
func FoldToolResults(events []core.Event) []core.Event {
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
