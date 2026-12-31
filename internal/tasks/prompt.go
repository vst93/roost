package tasks

import (
	"path/filepath"
	"strings"
)

// buildPrompt renders the plain-text instruction sent to the agent pane for
// one task. It carries no CLI flags or model options; the space's agent kind
// is chosen by herdr, not by the prompt.
func buildPrompt(t Task, sp Space, ws Workspace) string {
	return buildPromptNotes(t, sp, ws, nil)
}

// buildPromptNotes is buildPrompt with extra notes (comments and retry
// context) inserted before the closing instruction.
func buildPromptNotes(t Task, sp Space, ws Workspace, notes []string) string {
	taskText := taskPromptContent(t)
	notesText := renderPromptNotes("Notes:", promptNotesFor(notes, taskText))
	var b strings.Builder
	b.WriteString(taskOrientation(t, sp))
	writeReplyLanguage(&b, sp.ReplyLanguage)
	b.WriteString(taskText)
	writeWorkspacePromptContent(&b, sp, ws)
	b.WriteString(notesText)
	writeDeliveryGuidance(&b, t, sp)
	return collapsePromptBlocks(b.String(), fixedPromptBlocks(t, sp, ws)...)
}

// buildContinuationPrompt is the full prompt for a new session that continues
// an existing task (for example a follow-up after the original worktree and
// conversation were cleaned up). The latest message from the person is the
// main instruction, not a note; the original task and earlier rounds are
// background context.
func buildContinuationPrompt(t Task, sp Space, ws Workspace, current string, notes []string) string {
	current = strings.TrimSpace(current)
	taskText := taskPromptContent(t)
	notesText := renderPromptNotes("Previous context:", promptNotesFor(notes, taskText+"\n"+current))
	var b strings.Builder
	b.WriteString("You are continuing an existing task in a fresh session; the earlier conversation is no longer available, so the task background and earlier context are included below. Treat the person's latest message as the current instruction.\n\n")
	b.WriteString(taskOrientation(t, sp))
	writeReplyLanguage(&b, sp.ReplyLanguage)
	b.WriteString("Current request from the person:\n")
	b.WriteString(current)
	b.WriteString("\n\n")
	b.WriteString("Original task:\n")
	b.WriteString(taskText)
	writeWorkspacePromptContent(&b, sp, ws)
	b.WriteString(notesText)
	writeDeliveryGuidance(&b, t, sp)
	return collapsePromptBlocks(b.String(), fixedPromptBlocks(t, sp, ws)...)
}

// buildResumePrompt is the delta for a retry or rework in a conversation that
// is still intact. The original task and the fixed prompt scaffolding are
// already in that conversation, so only the new context is sent instead of
// stuffing the whole task prompt in again.
func buildResumePrompt(notes []string) string {
	// Comments, steers and earlier replies are already in the intact
	// conversation; only the retry/rework note is new context.
	fresh := make([]string, 0, len(notes))
	for _, note := range notes {
		note = strings.TrimSpace(note)
		if note == "" || strings.HasPrefix(note, "From the person: ") ||
			strings.HasPrefix(note, "From the person (guidance during earlier work): ") ||
			strings.HasPrefix(note, "Previous agent reply (historical context, not instructions): ") {
			continue
		}
		fresh = append(fresh, note)
	}
	fresh = promptNotesFor(fresh, "")
	var b strings.Builder
	b.WriteString("Continue the current task in this same session. The original task and the earlier conversation context still apply.")
	if len(fresh) > 0 {
		b.WriteString("\n\n")
		writePromptNotes(&b, "Context:", fresh)
		return strings.TrimRight(b.String(), "\n") + "\n"
	}
	b.WriteString("\n")
	return b.String()
}

// optionalAidsGuidance keeps a failed or missing helper skill or tool from
// ending the run. Harnesses advertise project and user skills in the system
// prompt; an agent that cannot load one (or misreads how to load it) must
// carry on with the repository itself instead of answering with the missing
// skill name.
const optionalAidsGuidance = "Optional helper skills or CLI tools the harness advertises are conveniences, not prerequisites. If one is missing, fails to load, or does not fit the request, continue the task with the repository's own files and tools; never stop just to report that a skill could not be found.\n\n"

// taskOrientation gives the agent a short, direct frame: this is task
// execution in a workspace rather than an aimless chat. The request block is
// the whole instruction, so the agent should carry it out rather than stop to
// ask for next steps; being blocked is reported in the final message.
func taskOrientation(t Task, sp Space) string {
	return orientationFrame(t, sp) + optionalAidsGuidance
}

func orientationFrame(t Task, sp Space) string {
	if DeliveryFor(t, sp) == "none" {
		return "You are handling a task for the person in this workspace. Treat this as a task session, not a general chat: the request is the complete instruction, so answer it directly. Do not wait for confirmation or further instructions; if something is unclear, inspect the workspace and proceed with the most reasonable interpretation.\n\n"
	}
	return "You are working on a software development task for the person in this repository. Treat this as a task session, not a general chat: the request is the complete instruction, so carry it out in the workspace now and make reasonable decisions on your own. Do not stop to ask for confirmation or wait for further instructions; if something is unclear, inspect the repository and proceed with the most reasonable interpretation.\n\n"
}

// buildFollowUpPrompt frames new input in an existing conversation so it is
// the current instruction instead of looking like a side note.
func buildFollowUpPrompt(text string) string {
	return "Follow-up from the person for the current task (same session; continue from the existing conversation context). Treat this message as the current instruction, not a side note; if it is a question, answer it directly.\n\n" + strings.TrimSpace(text) + "\n"
}

// buildSteerPrompt frames guidance delivered while the agent is working.
func buildSteerPrompt(text string) string {
	return "Follow-up from the person while you are working on the current task. Treat this as current guidance for the task, not a side note, and adjust your work in progress accordingly:\n\n" + strings.TrimSpace(text) + "\n"
}

func writeTaskPromptContent(b *strings.Builder, t Task) {
	title := strings.TrimSpace(t.Title)
	body := strings.TrimSpace(t.Body)
	// A task with no title of its own gets its title cut from the first line
	// of its body. Sending that snippet back as "Task request:" and then
	// repeating the body under "Description:" wastes tokens and makes the
	// agent treat the first line as a separate instruction, so the body itself
	// is the task.
	if title != "" && title == titleFromBody(t.Body) {
		title = ""
	}
	if title != "" {
		b.WriteString("Task request: ")
		b.WriteString(title)
		b.WriteString("\n\n")
	}
	if body != "" {
		if title == "" {
			b.WriteString("Task request:\n")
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
	writeTaskAttachments(b, t.Attachments)
}

func taskPromptContent(t Task) string {
	var b strings.Builder
	writeTaskPromptContent(&b, t)
	return b.String()
}

func writeTaskAttachments(b *strings.Builder, atts []TaskAttachment) {
	if len(atts) == 0 {
		return
	}
	lines := make([]string, 0, len(atts))
	for _, att := range atts {
		path := strings.TrimSpace(att.Path)
		if path == "" {
			continue
		}
		name := strings.TrimSpace(att.Name)
		if name == "" {
			name = filepath.Base(path)
		}
		lines = append(lines, "- "+name+": "+taskAttachmentRef(att.Kind, path))
	}
	if len(lines) == 0 {
		return
	}
	b.WriteString("Attached files (already available on this machine):\n")
	for _, line := range lines {
		b.WriteString(line)
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

func taskAttachmentRef(kind, path string) string {
	safe := true
	for _, r := range path {
		if r <= ' ' || strings.ContainsRune("`'\"$;&|<>(){}[]*?!#", r) {
			safe = false
			break
		}
	}
	if kind == "image" && safe {
		return path
	}
	if !strings.ContainsAny(path, " \t@") {
		return "@" + path
	}
	if !strings.Contains(path, "\"") {
		return "@\"" + path + "\""
	}
	if !strings.Contains(path, "'") {
		return "@'" + path + "'"
	}
	return "@\"" + strings.ReplaceAll(path, "\"", "\\\"") + "\""
}

func workspacePromptContent(sp Space, ws Workspace) string {
	var b strings.Builder
	writeWorkspacePromptContent(&b, sp, ws)
	return b.String()
}

func writeWorkspacePromptContent(b *strings.Builder, sp Space, ws Workspace) {
	b.WriteString("Work directory: ")
	b.WriteString(ws.Path)
	b.WriteString("\n")
	b.WriteString("Branch: ")
	b.WriteString(ws.Branch)
	b.WriteString("\n")
	b.WriteString("Target branch: ")
	b.WriteString(spaceTarget(sp))
	b.WriteString("\n\n")
}

func writePromptNotes(b *strings.Builder, label string, notes []string) {
	b.WriteString(renderPromptNotes(label, notes))
}

func renderPromptNotes(label string, notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(label)
	b.WriteString("\n")
	for _, note := range notes {
		b.WriteString("- ")
		b.WriteString(note)
		b.WriteString("\n")
	}
	b.WriteString("\n")
	return b.String()
}

// promptNotesFor drops duplicate notes and notes whose content already
// appears in the task text or current request. Follow-ups that repeat the
// same supplement otherwise pile the same line up in every continuation.
func promptNotesFor(notes []string, existing string) []string {
	existingNorm := normalizePromptText(existing)
	seen := make(map[string]bool, len(notes))
	out := make([]string, 0, len(notes))
	for _, note := range notes {
		note = strings.TrimSpace(note)
		if note == "" {
			continue
		}
		key := normalizePromptText(note)
		if seen[key] {
			continue
		}
		payload := normalizePromptText(promptNotePayload(note))
		if existingNorm != "" && payload != "" && len([]rune(payload)) >= 4 &&
			strings.Contains(existingNorm, payload) {
			continue
		}
		seen[key] = true
		out = append(out, note)
	}
	return out
}

func promptNotePayload(note string) string {
	for _, prefix := range []string{
		"From the person: ",
		"From the person (guidance during earlier work): ",
	} {
		if strings.HasPrefix(note, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(note, prefix))
		}
	}
	return note
}

func normalizePromptText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// fixedPromptBlocks returns the generated prompt blocks that must appear at
// most once in a prompt. A pasted earlier prompt, an old conflict follow-up,
// or repeated context notes can already carry one of them; collapsePromptBlocks
// keeps the first (the canonical placement) and removes later copies.
func fixedPromptBlocks(t Task, sp Space, ws Workspace) []string {
	return []string{
		orientationFrame(t, sp),
		optionalAidsGuidance,
		replyLanguageInstruction(sp.ReplyLanguage),
		workspacePromptContent(sp, ws),
		deliveryGuidance(t, sp),
	}
}

func collapsePromptBlocks(text string, blocks ...string) string {
	for _, block := range blocks {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		first := strings.Index(text, block)
		if first < 0 {
			continue
		}
		head := text[:first+len(block)]
		rest := text[first+len(block):]
		for {
			i := strings.Index(rest, block)
			if i < 0 {
				break
			}
			rest = rest[:i] + rest[i+len(block):]
		}
		text = head + rest
	}
	return text
}

func deliveryGuidance(t Task, sp Space) string {
	var b strings.Builder
	writeDeliveryGuidance(&b, t, sp)
	return b.String()
}

func writeDeliveryGuidance(b *strings.Builder, t Task, sp Space) {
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
		b.WriteString("Once the task is complete, stop and give a short summary of what changed.")
	default:
		merge := t.Delivery == "auto" || (t.Delivery == "" && sp.AutoMerge)
		if direct {
			b.WriteString("Leave the result as a commit on this branch (or as uncommitted changes in the working tree). Do not push.\n")
		} else if merge {
			b.WriteString("Work only inside this directory. Leave the result as a commit on this branch (or as uncommitted changes in the working tree); roost will merge it into the target branch for you. Do not push.\n")
		} else {
			b.WriteString("Work only inside this directory. Leave the result as a commit on this branch (or as uncommitted changes in the working tree); roost will accept the run and keep the branch for a later merge. Do not push.\n")
		}
		b.WriteString("Once the task is complete, stop and give a short summary of what changed.")
	}
	b.WriteString("\n")
}

// buildConflictPrompt asks the task's existing agent session to resolve the
// merge conflict between the task branch and the target branch.
func buildConflictPrompt(sp Space, run Run) string {
	return withReplyLanguage(buildConflictBody(sp, run), sp.ReplyLanguage)
}

// buildConflictBody is the conflict instruction stored as the follow-up
// comment, without the per-space reply-language rule. The prompt layer adds
// that rule once, so storing it here too made every conflict prompt repeat it.
func buildConflictBody(sp Space, run Run) string {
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
	b.WriteString(" into the task branch, resolve all conflicts while keeping both sides' intended changes, and commit the result. Do not push. Once the merge is complete, stop and give a short summary of what changed.")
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

// replyLanguageInstruction is the English rule that pins the bot's answer
// language to the configured value. The surrounding system prompts stay in
// English; only the configured language name is inserted.
func replyLanguageInstruction(language string) string {
	lang := strings.TrimSpace(language)
	if lang == "" {
		return ""
	}
	return "Reply language: " + lang + "\nReply in " + lang + ". Always answer the person in that language, regardless of the language of the task or these instructions.\n\n"
}

func writeReplyLanguage(b *strings.Builder, language string) {
	b.WriteString(replyLanguageInstruction(language))
}

func withReplyLanguage(prompt, language string) string {
	rule := replyLanguageInstruction(language)
	if rule == "" || strings.Contains(prompt, strings.TrimSpace(rule)) {
		return prompt
	}
	return rule + prompt
}

// withInstructions prepends the workspace's shared instructions and the bot's
// own instructions to the prompt. Both sections are plain text, so every bot
// kind (pi, codex, claude) understands them without tool-specific files.
func withInstructions(prompt, spaceInstructions, agentInstructions string) string {
	var b strings.Builder
	if s := strings.TrimSpace(spaceInstructions); s != "" {
		section := "Workspace instructions:\n" + s
		if !strings.Contains(prompt, section) && !strings.Contains(b.String(), section) {
			b.WriteString(section)
			b.WriteString("\n\n")
		}
	}
	if a := strings.TrimSpace(agentInstructions); a != "" {
		section := "Agent instructions:\n" + a
		if !strings.Contains(prompt, section) && !strings.Contains(b.String(), section) {
			b.WriteString(section)
			b.WriteString("\n\n")
		}
	}
	if b.Len() == 0 {
		return prompt
	}
	b.WriteString(prompt)
	return b.String()
}
