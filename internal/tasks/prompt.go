package tasks

import "strings"

// buildPrompt renders the plain-text instruction sent to the agent pane for
// one task. It carries no CLI flags or model options; the space's agent kind
// is chosen by herdr, not by the prompt.
func buildPrompt(t Task, sp Space, ws Workspace) string {
	return buildPromptNotes(t, sp, ws, nil)
}

// buildPromptNotes is buildPrompt with extra notes (comments and retry
// context) inserted before the closing instruction.
func buildPromptNotes(t Task, sp Space, ws Workspace, notes []string) string {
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
	if len(notes) > 0 {
		b.WriteString("Notes:\n")
		for _, note := range notes {
			b.WriteString("- ")
			b.WriteString(note)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("Only make changes inside this directory. Do not push. When you are done, stop and give a short summary.")
	b.WriteString("\n")
	return b.String()
}

// truncateRunes keeps at most n runes of s.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// withInstructions prepends an agent's fixed instructions to the prompt.
func withInstructions(prompt, instructions string) string {
	if strings.TrimSpace(instructions) == "" {
		return prompt
	}
	return "Agent instructions:\n" + instructions + "\n\n" + prompt
}
