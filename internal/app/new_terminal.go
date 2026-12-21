package app

import (
	"context"
	"fmt"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"time"
)

func (a *App) terminalCreator(source core.SourceID) adapter.TerminalCreator {
	conn, ok := a.client.Conn(source)
	if !ok || conn.State != client.StateConnected {
		return nil
	}
	creator, _ := conn.Adapter.(adapter.TerminalCreator)
	return creator
}
func (a *App) workspaceCreator(source core.SourceID) adapter.WorkspaceCreator {
	conn, ok := a.client.Conn(source)
	if !ok || conn.State != client.StateConnected {
		return nil
	}
	creator, _ := conn.Adapter.(adapter.WorkspaceCreator)
	return creator
}
func (a *App) createWorkspace(from core.Session) {
	creator := a.workspaceCreator(from.Source)
	if creator == nil || a.creatingTerminal || a.navigationBlocked() || !a.persistDraft() {
		return
	}
	a.creatingTerminal = true
	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		id, err := creator.CreateWorkspace(ctx, from)
		if err == nil {
			err = cl.Refresh(ctx, from.Source)
		}
		a.update(func() {
			a.creatingTerminal = false
			if a.client != cl {
				return
			}
			if err != nil {
				label := "terminal.createFailed"
				if id != "" {
					label = "terminal.createdRefreshFailed"
				}
				a.toastErr(fmt.Sprintf(S(label), err))
				return
			}
			k := core.SessionKey{Source: from.Source, ID: id}
			if _, visible := cl.Session(k); !visible || a.navigationBlocked() {
				a.toast(S("workspace.created"))
				return
			}
			a.open(k)
		})
	}()
}
func (a *App) newTerminalTarget() core.Session {
	selected := peekSignal(a.sidebarNav.sources)
	inScope := func(source core.SourceID) bool { return sourceInScope(selected, source) }
	if pane, ok := a.session(); ok && inScope(pane.Source) && pane.Workspace != "" {
		return pane
	}
	if len(selected) == 1 {
		return core.Session{Source: selected[0]}
	}
	for _, conn := range a.inventoryConnections() {
		if inScope(conn.Source.ID) && conn.State == client.StateConnected && a.workspaceCreator(conn.Source.ID) != nil {
			return core.Session{Source: conn.Source.ID}
		}
	}
	if len(selected) > 0 {
		return core.Session{Source: selected[0]}
	}
	return core.Session{}
}
func (a *App) createTerminal(from core.Session) {
	creator := a.terminalCreator(from.Source)
	if creator == nil || a.creatingTerminal || a.navigationBlocked() || !a.persistDraft() {
		return
	}
	cl := a.client
	selected, hadSelection := a.selected.Get(), a.hasSel.Get()
	a.creatingTerminal = true
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		id, err := creator.CreateTerminal(ctx, from)
		if err == nil {
			err = cl.Refresh(ctx, from.Source)
		}
		a.update(func() {
			a.creatingTerminal = false
			if a.client != cl {
				return
			}
			if err != nil {
				label := "terminal.createFailed"
				if id != "" {
					label = "terminal.createdRefreshFailed"
				}
				a.toastErr(fmt.Sprintf(S(label), err))
				return
			}
			k := core.SessionKey{Source: from.Source, ID: id}
			if _, visible := cl.Session(k); !visible || a.selected.Get() != selected || a.hasSel.Get() != hadSelection || a.navigationBlocked() {
				a.toast(S("terminal.created"))
				return
			}
			a.open(k)
		})
	}()
}

// terminalCreator is the runtime that can open a tab for this source. It is
// limited to connected herdr connections: a local shell is a different thing.
// workspaceCreator is the runtime that can open a workspace for this source.
// createWorkspace opens a workspace, which is the level above a tab: the list's plus
// makes somewhere new to work, and the terminal's plus makes another tab beside the
// one a person is in.
