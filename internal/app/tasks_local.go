package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/service"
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
	// daemon is the background process serving this window, when the service
	// runs as its own process rather than inside the window.
	daemon int
}

// startLocalTasks brings up the embedded Tasks service on desktop builds. A
// phone has no local runtimes, so it does not start one.
func (a *App) startLocalTasks() {
	if a.phone() || a.localTasks != nil {
		return
	}
	if base, token, ok := a.reuseLocalRoostd(); ok {
		a.localTasks = &localTasks{base: base, token: token}
		return
	}
	cfgDir := filepath.Dir(a.settings.Path())
	if a.reuseLocalDaemon(cfgDir) {
		return
	}
	if a.spawnLocalDaemon(cfgDir) {
		return
	}
	dir := filepath.Join(cfgDir, "tasks")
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

// reuseLocalDaemon picks up a background daemon that is still running from an
// earlier window, so no second store or scheduler is started.
func (a *App) reuseLocalDaemon(cfgDir string) bool {
	st, ok := tasks.ReadLocalDaemonState(cfgDir)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(a.contextOrBackground(), 2*time.Second)
	alive := tasks.ProbeLocalDaemon(ctx, st.Base, st.Token)
	cancel()
	if !alive {
		_ = os.Remove(tasks.LocalDaemonStatePath(cfgDir))
		return false
	}
	// A daemon left by an older binary must not keep driving tasks after an
	// update: stop it, wait for its state to clear, and let a fresh one start.
	if st.Build == "" || st.Build != tasks.LocalDaemonBuild() {
		if st.PID > 0 {
			_ = service.StopDetached(st.PID)
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if _, ok := tasks.ReadLocalDaemonState(cfgDir); !ok {
					return false
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
		_ = os.Remove(tasks.LocalDaemonStatePath(cfgDir))
		return false
	}
	a.localTasks = &localTasks{base: st.Base, token: st.Token, daemon: st.PID}
	return true
}

// spawnLocalDaemon starts the service as its own background process: the
// window runs `roost --tasks-daemon` and waits for its state file and a
// successful probe, so the scheduler keeps running if the window closes.
func (a *App) spawnLocalDaemon(cfgDir string) bool {
	if strings.HasSuffix(os.Args[0], ".test") {
		// Tests run the in-process service: spawning the test binary with the
		// daemon flag would run the suite again.
		return false
	}
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return false
	}
	pid, err := service.SpawnDetached(exe, "--tasks-daemon")
	if err != nil {
		return false
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(60 * time.Millisecond)
		st, ok := tasks.ReadLocalDaemonState(cfgDir)
		if !ok {
			continue
		}
		ctx, cancel := context.WithTimeout(a.contextOrBackground(), 2*time.Second)
		ok = tasks.ProbeLocalDaemon(ctx, st.Base, st.Token)
		cancel()
		if ok {
			a.localTasks = &localTasks{base: st.Base, token: st.Token, daemon: st.PID}
			return true
		}
		if st.PID > 0 {
			pid = st.PID
		}
	}
	_ = service.StopDetached(pid)
	return false
}

func (a *App) contextOrBackground() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

// suspendLocalTasksOnQuit runs when the window closes: a background daemon is
// left running when tasks are meant to keep going, and stopped otherwise. The
// in-process service always stops with the window.
func (a *App) suspendLocalTasksOnQuit() {
	if lt := a.localTasks; lt != nil && lt.daemon > 0 && a.settings != nil && a.settings.Get().TasksBackground {
		a.localTasks = nil
		return
	}
	a.stopLocalTasks()
}

// stopLocalTasks shuts the local service down: listener, scheduler, store, or
// the background daemon that serves them.
func (a *App) stopLocalTasks() {
	lt := a.localTasks
	if lt == nil {
		return
	}
	a.localTasks = nil
	if lt.daemon > 0 {
		_ = service.StopDetached(lt.daemon)
		if a.settings != nil && a.settings.Path() != "" {
			_ = os.Remove(tasks.LocalDaemonStatePath(filepath.Dir(a.settings.Path())))
		}
		return
	}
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
	return herdrtui.Discover()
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

// reuseLocalRoostd looks for a roostd already serving Tasks on this machine
// (the service `roostd service install` writes to ~/.config/roost/roostd.json)
// and hands back its address and token, so the desktop does not start a second
// store and scheduler on the same data. Anything at all unexpected falls back
// to the embedded service.
func (a *App) reuseLocalRoostd() (base, token string, ok bool) {
	if a.settings == nil || a.settings.Path() == "" {
		return "", "", false
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", "", false
	}
	root := filepath.Join(cfgDir, "roost")
	// A settings store living elsewhere (tests, a portable run) never borrows
	// the person's system service.
	if filepath.Dir(a.settings.Path()) != root {
		return "", "", false
	}
	data, err := os.ReadFile(filepath.Join(root, "roostd.json"))
	if err != nil {
		return "", "", false
	}
	var cfg struct {
		Listen  *string `json:"listen,omitempty"`
		Token   *string `json:"token,omitempty"`
		Tasks   *bool   `json:"tasks,omitempty"`
		TLSCert *string `json:"tls_cert,omitempty"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "", "", false
	}
	if cfg.Tasks == nil || !*cfg.Tasks || cfg.Listen == nil || *cfg.Listen == "" || cfg.Token == nil || *cfg.Token == "" || cfg.TLSCert != nil {
		return "", "", false
	}
	addr := strings.TrimSpace(*cfg.Listen)
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	addr = strings.Replace(addr, "0.0.0.0", "127.0.0.1", 1)
	addr = strings.Replace(addr, "[::]", "127.0.0.1", 1)
	base = "http://" + addr
	hc := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequest(http.MethodGet, base+"/v1/capabilities", nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("Authorization", "Bearer "+*cfg.Token)
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", false
	}
	var caps struct {
		Tasks *struct {
			Supported bool `json:"supported"`
			Enabled   bool `json:"enabled"`
		} `json:"tasks"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&caps); err != nil {
		return "", "", false
	}
	if caps.Tasks == nil || !caps.Tasks.Supported || !caps.Tasks.Enabled {
		return "", "", false
	}
	return base, *cfg.Token, true
}
