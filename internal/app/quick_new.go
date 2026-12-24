package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

func (a *App) sessionCloner(source core.SourceID) adapter.SessionCloner {
	conn, ok := a.client.Conn(source)
	if !ok || conn.State != client.StateConnected {
		return nil
	}
	cloner, _ := conn.Adapter.(adapter.SessionCloner)
	return cloner
}

// canCloneSession reports whether the current conversation can start another
// one with the same working directory and agent tool in a single click.
func (a *App) canCloneSession(s core.Session) bool {
	return strings.TrimSpace(s.Agent) != "" && a.sessionCloner(s.Source) != nil
}

// newSessionFrom is the conversation header's New control: inside a specific
// herdr tab it opens another tab in that workspace; a runtime that can clone
// keeps the same agent for runtimes without terminal tabs; a session-backed
// runtime (Hermes/ACP) creates a session directly on the same source and cwd.
func (a *App) newSessionFrom(s core.Session) {
	if a.terminalCreator(s.Source) != nil {
		a.createTerminal(s)
		return
	}
	if a.canCloneSession(s) {
		a.cloneSession(s)
		return
	}
	a.createSessionFrom(s)
}

// herdrNewAction is the context-sensitive herdr create action: a selected
// pane opens another tab beside it, and no selected pane falls back to a new
// workspace. It backs the shortcut and the phone's create action.
func (a *App) herdrNewAction() (string, func(), bool) {
	if a.hasSel.Get() {
		if s, ok := a.session(); ok && a.sessionInventoryKind(s) == inventoryHerdr && a.terminalCreator(s.Source) != nil {
			return S("terminal.new"), func() { a.createTerminal(s) }, true
		}
	}
	from := a.newTerminalTarget()
	if a.workspaceCreator(from.Source) != nil {
		return S("workspace.new"), func() { a.createWorkspace(from) }, true
	}
	return "", nil, false
}

// newSessionAction is the shared New action behind Command+N and generic New
// entries. It never opens a dialog: on herdr it creates a tab when a specific
// pane is selected and a workspace otherwise; otherwise it creates a session
// on a connected creatable source directly.
func (a *App) newSessionAction() {
	if a.navigationBlocked() || a.creatingSession {
		return
	}
	if a.local.Err() != nil {
		a.openLocalRecovery()
		return
	}
	if a.inventory.Peek() == inventoryHerdr {
		if _, run, ok := a.herdrNewAction(); ok {
			run()
			return
		}
	}
	if s, ok := a.session(); ok {
		if a.terminalCreator(s.Source) != nil {
			a.createTerminal(s)
			return
		}
		if a.capsOf(s.Key()).Has(core.CapNew) {
			a.createSessionFrom(s)
			return
		}
	}
	if len(a.client.Creatable()) > 0 {
		a.createSessionFrom(core.Session{})
		return
	}
	if _, run, ok := a.herdrNewAction(); ok {
		run()
		return
	}
	a.toastErr(S("new.none"))
}

// createSessionFrom directly creates a session on a connected runtime that
// supports it, using the selected conversation's source and working directory
// when they match. A failure is reported as a toast, not as another panel.
func (a *App) createSessionFrom(from core.Session) {
	if a.creatingSession || a.navigationBlocked() || !a.persistDraft() {
		return
	}
	if a.local.Err() != nil {
		a.openLocalRecovery()
		return
	}
	if from.ID == "" && a.hasSel.Get() {
		if s, ok := a.session(); ok {
			from = s
		}
	}
	sources := a.client.Creatable()
	if len(sources) == 0 {
		a.toastErr(S("new.none"))
		return
	}
	chosen := sources[0].ID
	for _, src := range sources {
		if src.ID == from.Source {
			chosen = src.ID
			break
		}
	}
	cwd := ""
	if from.ID != "" && from.Source == chosen && a.sessionInventoryKind(from) != inventoryHerdr {
		cwd = from.Cwd
	}
	a.creatingSession = true
	cl := a.client
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		defer cancel()
		s, err := cl.Create(ctx, chosen, adapter.CreateOptions{Cwd: strings.TrimSpace(cwd)})
		if err == nil && s.ID != "" {
			err = cl.Refresh(ctx, chosen)
		}
		a.update(func() {
			a.creatingSession = false
			if a.client != cl {
				return
			}
			if err != nil {
				label := "new.quickFailed"
				if s.ID != "" {
					label = "new.quickCreatedRefreshFailed"
				}
				a.toastErr(fmt.Sprintf(S(label), err))
				a.refresh()
				return
			}
			created := s
			cl.Apply(core.Notice{Source: created.Source, Session: created.ID, SessionInfo: &created})
			k := core.SessionKey{Source: chosen, ID: created.ID}
			if _, visible := cl.Session(k); !visible || a.navigationBlocked() {
				a.toast(S("new.quickCreated"))
				a.refresh()
				return
			}
			a.open(k)
			a.refresh()
		})
	}()
}

func (a *App) cloneSession(from core.Session) {
	cloner := a.sessionCloner(from.Source)
	if cloner == nil || a.creatingSession || a.navigationBlocked() || !a.persistDraft() {
		return
	}
	a.creatingSession = true
	cl := a.client
	a.refresh()
	var created core.Session
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		defer cancel()
		s, err := cloner.CloneSession(ctx, from)
		created = s
		if err == nil && s.ID != "" {
			err = cl.Refresh(ctx, from.Source)
		}
		a.update(func() {
			a.creatingSession = false
			if a.client != cl {
				return
			}
			if err != nil {
				label := "new.quickFailed"
				if created.ID != "" {
					label = "new.quickCreatedRefreshFailed"
				}
				a.toastErr(fmt.Sprintf(S(label), err))
				a.refresh()
				return
			}
			k := core.SessionKey{Source: from.Source, ID: created.ID}
			if _, visible := cl.Session(k); !visible || a.navigationBlocked() {
				a.toast(S("new.quickCreated"))
				a.refresh()
				return
			}
			a.open(k)
			a.refresh()
		})
	}()
}
