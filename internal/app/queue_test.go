package app

import (
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func openBlocked(t *testing.T, a *App) core.SessionKey {
	t.Helper()
	waitSessions(t, a)
	g := a.groups()
	k := g[0].Rows[0].Session.Key()
	a.open(k)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && a.loading {
		waitTickOf(a)
	}
	return k
}
