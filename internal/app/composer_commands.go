package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// submitCommand intercepts the slash command a person sends. Every command in
// the session's catalog takes the same path a menu row does: a Picker command
// opens its window panel, a Terminal command runs in the agent's terminal and
// shows it, and the rest travel the normal prompt path.
func (a *App) submitCommand(text string) bool {
	line := strings.TrimSpace(text)
	if strings.ContainsAny(line, "\r\n") {
		return false
	}
	word, arg, _ := strings.Cut(line, " ")
	if !strings.HasPrefix(word, "/") {
		return false
	}
	name := strings.ToLower(strings.TrimPrefix(word, "/"))
	arg = strings.TrimSpace(arg)
	if _, ok := a.session(); !ok {
		return true
	}
	k := a.selected.Get()
	if cmd, found := a.lookupCommand(k, name); found {
		switch cmd.Mode {
		case core.CommandModePicker:
			if a.runPickerCommand(k, cmd, arg, line) {
				return true
			}
		case core.CommandModeTerminal:
			if a.runRuntimeCommand(k, cmd.Name, arg, line, true) {
				return true
			}
		case core.CommandModeRun:
			if a.runRuntimeCommand(k, cmd.Name, arg, line, false) {
				return true
			}
		}
		// A terminal-backed agent's commands execute in its TUI: submitting one
		// types it there and shows the terminal, so the reply is on screen
		// instead of vanishing into a pane this window does not draw.
		if session, ok := a.client.Session(k); ok && session.Runtime == "tui" && cmd.Origin != core.CommandOriginHost {
			if a.runRuntimeCommand(k, cmd.Name, arg, line, true) {
				return true
			}
		}
	}
	// The two runtime commands the window has always forwarded on its own.
	if name != "new" && name != "model" {
		return false
	}
	s, ok := a.client.Session(k)
	if !ok {
		return true
	}
	for _, advertised := range s.Commands {
		if advertised == name {
			return false
		}
	}
	if name == "new" && arg != "" {
		a.toastErr(S("command.newUsage"))
		return true
	}
	if name == "new" && a.canCloneSession(s) {
		if a.persistDraft() {
			a.clearCommandDraft(k, line)
			a.cloneSession(s)
		}
		return true
	}
	if name == "new" && a.capsOf(k).Has(core.CapNew) {
		if a.persistDraft() {
			a.clearCommandDraft(k, line)
			a.openNewChat()
		}
		return true
	}
	return a.runRuntimeCommand(k, name, arg, line, false)
}

// runPickerCommand opens the window panel a host-owned Picker command names.
func (a *App) runPickerCommand(k core.SessionKey, cmd core.Command, arg, sent string) bool {
	switch cmd.Name {
	case "model":
		if cmd.Origin != core.CommandOriginHost || arg != "" {
			return false
		}
		a.openRoutePicker(routePickerModel)
	case "thinking":
		if cmd.Origin != core.CommandOriginHost || !a.effortManager(k) {
			return false
		}
		if arg != "" {
			a.setEffortLevel(k, arg)
		} else {
			a.openRoutePicker(routePickerEffort)
		}
	case "new":
		if arg != "" {
			a.toastErr(S("command.newUsage"))
			return true
		}
		session, ok := a.client.Session(k)
		clone := ok && a.canCloneSession(session)
		if !a.capsOf(k).Has(core.CapNew) && !clone {
			return false
		}
		if !a.persistDraft() {
			return true
		}
		if sent != "" {
			a.clearCommandDraft(k, sent)
		} else {
			a.clearComposerForPicker(k)
		}
		if clone {
			a.cloneSession(session)
		} else {
			a.openNewChat()
		}
		return true
	default:
		return false
	}
	if sent != "" {
		a.clearCommandDraft(k, sent)
		a.refresh()
	} else {
		a.clearComposerForPicker(k)
	}
	return true
}

// clearComposerForPicker empties the composer after a picker command was
// chosen from the menu, so the command text does not stay as a draft.
func (a *App) clearComposerForPicker(k core.SessionKey) {
	if a.hasSel.Get() && a.selected.Get() == k {
		a.composer.Set("")
	}
	a.commandIndex = 0
	a.commandSuppressed = ""
	a.saveDraft()
	a.refresh()
}

// runRuntimeCommand executes a command through the runtime's own command entry
// (CommandRunner). A Terminal-mode command also shows the terminal afterwards,
// because the screen it opens cannot be drawn in chat; a Run-mode command stays
// in the window and reports its output as a notice. It returns false when the
// connection cannot run commands, leaving the command to the prompt path.
func (a *App) runRuntimeCommand(k core.SessionKey, name, arg, sent string, showTerminal bool) bool {
	s, ok := a.client.Session(k)
	if !ok {
		return true
	}
	conn, ok := a.client.Conn(s.Source)
	if !ok || conn.Adapter == nil {
		return false
	}
	runner, supported := conn.Adapter.(adapter.CommandRunner)
	if !supported {
		return false
	}
	if !a.queueReady(k) || a.draining[k] {
		a.toastErr(S("command.wait"))
		return true
	}
	if !a.persistDraft() {
		return true
	}
	if a.runningCommands == nil {
		a.runningCommands = make(map[core.SessionKey]bool)
	}
	a.runningCommands[k] = true
	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		message, err := runner.RunCommand(ctx, s, name, arg)
		a.update(func() {
			delete(a.runningCommands, k)
			if a.client != cl {
				return
			}
			if err != nil {
				a.toastErr(fmt.Sprintf(S("command.failed"), "/"+name, err))
				return
			}
			if sent != "" {
				a.clearCommandDraft(k, sent)
			}
			if message != "" {
				a.toast(commandToastText(message))
			}
			if showTerminal && a.hasSel.Get() && a.selected.Get() == k && !a.navigationBlocked() && a.capsOf(k).Has(core.CapTerminal) {
				a.openTerminal()
			} else {
				if a.hasSel.Get() && a.selected.Get() == k {
					a.refreshTranscript()
					if sessionResetCommand(name) {
						// The agent processes /new or /clear a moment after the
						// command is accepted; reconcile shortly after so its
						// new session file appears without waiting for the
						// regular reconciliation poll.
						a.reconcileSourceSoon(cl, k.Source)
						for _, delay := range []time.Duration{350 * time.Millisecond, 1200 * time.Millisecond} {
							time.AfterFunc(delay, func() {
								if a.ctx.Err() != nil {
									return
								}
								ctx, cancel := context.WithTimeout(a.ctx, 12*time.Second)
								defer cancel()
								_ = cl.Reconcile(ctx, k.Source)
							})
						}
					}
				}
				a.refresh()
			}
		})
	}()
	return true
}

// commandToastText keeps a command's reply short enough for a toast pill: a
// few lines at most, with the rest elided.
func commandToastText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	if len(lines) > 4 {
		lines = append(lines[:4], "…")
		text = strings.Join(lines, "\n")
	}
	if r := []rune(text); len(r) > 260 {
		text = string(r[:260]) + "…"
	}
	return text
}

func (a *App) clearCommandDraft(k core.SessionKey, sent string) {
	if a.hasSel.Get() && a.selected.Get() == k && a.composer.Get() == sent {
		a.composer.Set("")
	}
	if a.local.Get(k).Draft == sent {
		if err := a.local.Update(k, func(s *store.SessionLocal) {
			s.Draft = ""
			s.DraftUnconfirmed = false
		}); err != nil {
			a.queueSaveError(err)
		}
	}
}

func sessionResetCommand(name string) bool {
	switch strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "/"))) {
	case "new", "new-chat", "clear", "reset", "resume", "fork", "clone":
		return true
	}
	return false
}
