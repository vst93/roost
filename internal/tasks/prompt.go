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
	title := strings.TrimSpace(t.Title)
	body := strings.TrimSpace(t.Body)
	// A task with no title of its own gets its title cut from the first line
	// of its body. Sending that snippet back as "Task:" and then repeating the
	// body under "Description:" wastes tokens and makes the agent treat the
	// first line as a separate instruction, so the body itself is the task.
	if title != "" && title == titleFromBody(t.Body) {
		title = ""
	}
	if title != "" {
		b.WriteString("Task: ")
		b.WriteString(title)
		b.WriteString("\n\n")
	}
	if body != "" {
		if title == "" {
			b.WriteString("Task:\n")
		} else {
			b.WriteString("Description:\n")
		}
		b.WriteString(body)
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
	b.WriteString("\n")
	b.WriteString("Target branch: ")
	b.WriteString(spaceTarget(sp))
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
	direct := sp.Isolation == "direct"
	if direct {
		b.WriteString("Work in the project directory directly on the current branch; do not create a worktree or a new branch.\n")
	}
	switch DeliveryFor(t, sp) {
	case "none":
		b.WriteString("This is a question/research task: no code delivery is expected and the repository will not be merged.\n")
		b.WriteString("Answer in your final message; do not commit, and do not leave changes behind unless the task asked for files.")
	case "manual":
		if direct {
			b.WriteString("Leave the result as a commit on this branch (or as uncommitted changes in the working tree); roost will open it for review. Do not push.\n")
		} else {
			b.WriteString("Work only inside this directory. Leave the result as a commit on this branch (or as uncommitted changes in the working tree); roost will open it for review before merging. Do not push.\n")
		}
		b.WriteString("When you are done, stop and give a short summary of what changed.")
	default:
		if direct {
			b.WriteString("Leave the result as a commit on this branch (or as uncommitted changes in the working tree). Do not push.\n")
		} else {
			b.WriteString("Work only inside this directory. Leave the result as a commit on this branch (or as uncommitted changes in the working tree); roost will merge it into the target branch for you. Do not push.\n")
		}
		b.WriteString("When you are done, stop and give a short summary of what changed.")
	}
	b.WriteString("\n")
	return b.String()
}

// buildConflictPrompt asks the task's existing agent session to resolve the
// merge conflict between the task branch and the target branch.
func buildConflictPrompt(sp Space, run Run) string {
	var b strings.Builder
	target := spaceTarget(sp)
	b.WriteString("The task branch could not be merged into ")
	b.WriteString(target)
	b.WriteString(" because of a merge conflict.\n\n")
	if note := strings.TrimSpace(truncateRunes(run.Delivery.Note, 600)); note != "" {
		b.WriteString("Merge result:\n")
		b.WriteString(note)
		b.WriteString("\n\n")
	}
	b.WriteString("In the current worktree")
	if run.Workspace.Path != "" {
		b.WriteString(" (")
		b.WriteString(run.Workspace.Path)
		if run.Workspace.Branch != "" {
			b.WriteString(" on ")
			b.WriteString(run.Workspace.Branch)
		}
		b.WriteString(")")
	}
	b.WriteString(", merge ")
	b.WriteString(target)
	b.WriteString(" into the task branch, resolve all conflicts while keeping both sides' intended changes, and commit the result. Do not push. When you are done, stop and give a short summary of what changed.")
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

// withInstructions prepends the workspace's shared instructions and the bot's
// own instructions to the prompt. Both sections are plain text, so every bot
// kind (pi, codex, claude) understands them without tool-specific files.
func withInstructions(prompt, spaceInstructions, agentInstructions string) string {
	var b strings.Builder
	if s := strings.TrimSpace(spaceInstructions); s != "" {
		b.WriteString("Workspace instructions:\n")
		b.WriteString(s)
		b.WriteString("\n\n")
	}
	if a := strings.TrimSpace(agentInstructions); a != "" {
		b.WriteString("Agent instructions:\n")
		b.WriteString(a)
		b.WriteString("\n\n")
	}
	if b.Len() == 0 {
		return prompt
	}
	b.WriteString(prompt)
	return b.String()
}
