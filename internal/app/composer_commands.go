package app

import (
	"context"
	"fmt"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"strings"
	"time"
)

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
	for _, advertised := range // submitCommand handles the two composer commands. ACP commands advertised by
	// the agent use the runtime’s normal prompt protocol.
	// Native pickers and notices are rendered by the agent itself.
	s.Commands {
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
			if a.hasSel.Get() && a.selected.Get() == k && !a.navigationBlocked() && s.Runtime == "tui" {
				a.openTerminal()
			}
		})
	}()
	return true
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
