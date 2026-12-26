package tasks

import "strings"

// buildPrompt renders the plain-text instruction sent to the agent pane for
// one task. It carries no CLI flags or model options; the space's agent kind
// is chosen by herdr, not by the prompt.
func buildPrompt(t Task, sp Space, ws Workspace) string {
	var b strings.Builder
	b.WriteString("Task: ")
	b.WriteString(t.Title)
	b.WriteString("\n\n")
	if strings.TrimSpace(t.Body) != "" {
		b.WriteString("Description:\n")
		b.WriteString(strings.TrimSpace(t.Body))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(t.Acceptance) != "" {
		b.WriteString("Acceptance criteria:\n")
		b.WriteString(strings.TrimSpace(t.Acceptance))
		b.WriteString("\n\n")
	}
	b.WriteString("Work directory: ")
	b.WriteString(ws.Path)
	b.WriteString("\n")
	b.WriteString("Branch: ")
	b.WriteString(ws.Branch)
	b.WriteString("\n\n")
	b.WriteString("Only make changes inside this directory. Do not push. When you are done, stop and give a short summary.")
	b.WriteString("\n")
	return b.String()
}
