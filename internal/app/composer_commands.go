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

// submitCommand handles the two composer commands. ACP commands advertised by
// the agent go through its normal prompt protocol and use the regular queue.
func (a *App) submitCommand(text string) bool {
	line := strings.TrimSpace(text)
	if strings.ContainsAny(line, "\r\n") {
		return false
	}
	word, arg, _ := strings.Cut(line, " ")
	if word != "/new" && word != "/model" {
		return false
	}
	name, arg := strings.TrimPrefix(word, "/"), strings.TrimSpace(arg)
	s, ok := a.session()
	if !ok {
		return true
	}
	for _, advertised := range s.Commands {
		if name == advertised {
			return false
		}
	}
	if name == "new" && arg != "" {
		a.toastErr(S("command.newUsage"))
		return true
	}
	conn, ok := a.client.Conn(s.Source)
	if !ok {
		return true
	}
	if name == "new" && a.capsOf(s.Key()).Has(core.CapNew) {
		if a.persistDraft() {
			a.clearCommandDraft(s.Key(), text)
			a.openNewChat()
		}
		return true
	}
	runner, supported := conn.Adapter.(adapter.CommandRunner)
	if !supported {
		a.toastErr(fmt.Sprintf(S("command.unsupported"), word))
		return true
	}
	k, cl := s.Key(), a.client
	local := a.local.Get(k)
	if !a.queueReady(k) || a.draining[k] || len(local.Queue) > 0 {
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
				a.toastErr(fmt.Sprintf(S("command.failed"), word, err))
				return
			}
			a.clearCommandDraft(k, text)
			if message != "" {
				a.toast(message)
			}
			if a.hasSel && a.selected == k && !a.navigationBlocked() && s.Runtime == "tui" {
				// Native pickers and notices are rendered by the agent itself.
				a.openTerminal()
			}
		})
	}()
	return true
}

func (a *App) clearCommandDraft(k core.SessionKey, sent string) {
	if a.hasSel && a.selected == k && a.composer == sent {
		a.composer = ""
	}
	if a.local.Get(k).Draft == sent {
		if err := a.local.Update(k, func(s *store.SessionLocal) { s.Draft = "" }); err != nil {
			a.queueSaveError(err)
		}
	}
}
