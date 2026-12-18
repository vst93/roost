package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func dumpScene(t *testing.T, name string, width, height float32, set func(*App, *testing.T)) {
	a := newTest(t)
	a.platform = "ios"
	waitSessions(t, a)
	set(a, t)
	tt := ui.NewTester(a.View, width, height)
	tt.Advance(time.Second)
	tt.Frame()
	fmt.Printf("==== %s (%gx%g) ====\n", name, width, height)
	for _, n := range tt.AccessAll() {
		b := n.Bounds
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		flag := ""
		if b.X < -0.5 || b.X+b.W > width+0.5 {
			flag = " OVERFLOW-X"
		}
		if b.Y+b.H > height+0.5 {
			flag += " OVERFLOW-Y"
		}
		fmt.Printf("role=%d name=%q x=%.0f y=%.0f w=%.0f h=%.0f%s\n", n.Role, n.Name, b.X, b.Y, b.W, b.H, flag)
	}
	fmt.Printf("texts: %v\n", tt.Texts())
}

func TestZZPhoneScenes(t *testing.T) {
	openSession := func(a *App, t *testing.T) {
		g := a.groups()
		a.open(g[0].Rows[0].Session.Key())
		waitLoad(t, a)
	}
	dumpScene(t, "list", 390, 844, func(a *App, t *testing.T) { a.hasSel.Set(false) })
	dumpScene(t, "list-320", 320, 568, func(a *App, t *testing.T) { a.hasSel.Set(false) })
	dumpScene(t, "chat", 390, 844, openSession)
	dumpScene(t, "chat-320", 320, 568, openSession)
	dumpScene(t, "settings", 390, 844, func(a *App, t *testing.T) { a.openSettings() })
	dumpScene(t, "settings-320", 320, 568, func(a *App, t *testing.T) { a.openSettings() })
	dumpScene(t, "requests", 390, 844, func(a *App, t *testing.T) { openSession(a, t); a.openRequests() })
	dumpScene(t, "drafts", 390, 844, func(a *App, t *testing.T) { a.openDrafts() })
	dumpScene(t, "newchat", 390, 844, func(a *App, t *testing.T) { a.openNewChat() })
	dumpScene(t, "find", 390, 844, func(a *App, t *testing.T) { openSession(a, t); a.openFind() })
	dumpScene(t, "route", 390, 844, func(a *App, t *testing.T) {
		openSession(a, t)
		a.routeOpen.Set(true)
	})
	dumpScene(t, "help", 390, 844, func(a *App, t *testing.T) { a.openShortcutHelp() })
	dumpScene(t, "queues", 390, 844, func(a *App, t *testing.T) { a.openQueues() })
	dumpScene(t, "localRecovery", 390, 844, func(a *App, t *testing.T) { a.openLocalRecovery() })
}
