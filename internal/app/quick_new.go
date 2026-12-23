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

// newSessionFrom is the conversation header's New control: a runtime that can
// clone the current context does so at once; a dialog-backed runtime opens its
// New session panel.
func (a *App) newSessionFrom(s core.Session) {
	if a.canCloneSession(s) {
		a.cloneSession(s)
		return
	}
	a.openNewChat()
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
