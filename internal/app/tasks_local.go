package app

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/tasks"
)

// localTasks is the desktop's in-process Tasks service: the same module roostd
// -tasks runs, bound to a loopback port with its own bearer token.
type localTasks struct {
	mod   *tasks.Module
	st    *tasks.Store
	srv   *http.Server
	base  string
	token string
}

// startLocalTasks brings up the embedded Tasks service on desktop builds. A
// phone has no local runtimes, so it does not start one.
func (a *App) startLocalTasks() {
	if a.phone() || a.localTasks != nil {
		return
	}
	dir := filepath.Join(filepath.Dir(a.settings.Path()), "tasks")
	st, err := tasks.Open(filepath.Join(dir, "tasks.db"))
	if err != nil {
		a.tasksLocalErr = err.Error()
		return
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		_ = st.Close()
		a.tasksLocalErr = err.Error()
		return
	}
	token := hex.EncodeToString(buf)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = st.Close()
		a.tasksLocalErr = err.Error()
		return
	}
	mod := tasks.NewModule(st, dir, a.localHerdrSocket())
	srv := &http.Server{Handler: bearer(token, http.StripPrefix("/v1", mod.Handler()))}
	go func() { _ = srv.Serve(ln) }()
	mod.Start(a.ctx)
	a.localTasks = &localTasks{
		mod:   mod,
		st:    st,
		srv:   srv,
		base:  "http://" + ln.Addr().String(),
		token: token,
	}
}

// stopLocalTasks shuts the embedded service down: listener, scheduler, store.
func (a *App) stopLocalTasks() {
	lt := a.localTasks
	if lt == nil {
		return
	}
	a.localTasks = nil
	if lt.srv != nil {
		_ = lt.srv.Close()
	}
	if lt.mod != nil {
		_ = lt.mod.Close()
	}
	if lt.st != nil {
		_ = lt.st.Close()
	}
}

// localHerdrSocket is the herdr TUI socket the local Tasks scheduler drives:
// the first local non-relay herdr-tui source, else herdr's default path.
func (a *App) localHerdrSocket() string {
	if a.settings != nil {
		for _, src := range a.settings.Get().Sources {
			if src.Kind != core.KindHerdrTUI || src.Transport == "relay-http" || src.Transport == "ssh" || src.Addr == "" {
				continue
			}
			return src.Addr
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "herdr", "herdr.sock")
}

// tasksRelayHandler is what the built-in relay mounts for remote clients.
func (a *App) tasksRelayHandler() http.Handler {
	if a.localTasks == nil {
		return nil
	}
	return a.localTasks.mod.Handler()
}

// bearer guards a handler with an exact Authorization header match.
func bearer(token string, next http.Handler) http.Handler {
	want := "Bearer " + token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != want {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
