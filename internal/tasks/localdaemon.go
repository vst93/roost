package tasks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// LocalDaemonState is what the desktop's background Tasks daemon leaves in the
// config directory so a later window can find it again: the child's pid, the
// loopback address it listens on, the bearer token that guards it and the
// build fingerprint of the binary that wrote it.
type LocalDaemonState struct {
	PID   int    `json:"pid"`
	Base  string `json:"base"`
	Token string `json:"token"`
	Build string `json:"build,omitempty"`
}

// LocalDaemonBuild fingerprints this executable. A window built after an app
// update compares it with the daemon's build before reusing the daemon, so an
// old process is restarted instead of keeping the old scheduler and herdr
// integration.
func LocalDaemonBuild() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return ""
	}
	info, err := os.Stat(exe)
	if err != nil {
		return exe
	}
	return fmt.Sprintf("%s:%d:%d", exe, info.Size(), info.ModTime().UnixNano())
}

// LocalDaemonStatePath is where the daemon's state lives for a config dir.
func LocalDaemonStatePath(configDir string) string {
	return filepath.Join(configDir, "tasks", "daemon.json")
}

// ReadLocalDaemonState reads the daemon state, when there is one.
func ReadLocalDaemonState(configDir string) (LocalDaemonState, bool) {
	data, err := os.ReadFile(LocalDaemonStatePath(configDir))
	if err != nil {
		return LocalDaemonState{}, false
	}
	var st LocalDaemonState
	if err := json.Unmarshal(data, &st); err != nil || st.Base == "" || st.Token == "" {
		return LocalDaemonState{}, false
	}
	return st, true
}

// ProbeLocalDaemon asks the daemon at base whether it still serves Tasks.
func ProbeLocalDaemon(ctx context.Context, base, token string) bool {
	hc := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/capabilities", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := hc.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var caps struct {
		Tasks *struct {
			Supported bool `json:"supported"`
			Enabled   bool `json:"enabled"`
		} `json:"tasks"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&caps); err != nil {
		return false
	}
	return caps.Tasks != nil && caps.Tasks.Supported && caps.Tasks.Enabled
}

// ServeLocalDaemon runs the desktop's Tasks service in its own process until
// ctx ends: the same module roostd -tasks serves, on a loopback port with its
// own token, its state written beside the database. The window talks to it
// over the same HTTP protocol as a remote roostd, so the process can outlive
// the window.
func ServeLocalDaemon(ctx context.Context, configDir, herdrSocket string) error {
	dir := filepath.Join(configDir, "tasks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("tasks: daemon dir: %w", err)
	}
	st, err := Open(filepath.Join(dir, "tasks.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Errorf("tasks: daemon token: %w", err)
	}
	token := hex.EncodeToString(buf)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	mod := NewModule(st, dir, herdrSocket)
	srv := &http.Server{Handler: daemonBearer(token, http.StripPrefix("/v1", mod.Handler()))}
	go func() { _ = srv.Serve(ln) }()
	mod.Start(ctx)
	state := LocalDaemonState{PID: os.Getpid(), Base: "http://" + ln.Addr().String(), Token: token, Build: LocalDaemonBuild()}
	if err := writeLocalDaemonState(configDir, state); err != nil {
		_ = srv.Close()
		_ = mod.Close()
		return err
	}
	<-ctx.Done()
	// Only remove this daemon's own state: a faster app may already have
	// replaced it, and the old process must not delete the new one's.
	removeLocalDaemonStateIfOwned(configDir, state)
	_ = srv.Close()
	_ = mod.Close()
	return nil
}

func removeLocalDaemonStateIfOwned(configDir string, want LocalDaemonState) {
	if want.PID <= 0 {
		_ = os.Remove(LocalDaemonStatePath(configDir))
		return
	}
	cur, ok := ReadLocalDaemonState(configDir)
	if !ok || cur.PID != want.PID || cur.Token != want.Token {
		return
	}
	_ = os.Remove(LocalDaemonStatePath(configDir))
}

func writeLocalDaemonState(configDir string, st LocalDaemonState) error {
	path := LocalDaemonStatePath(configDir)
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("tasks: daemon state: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("tasks: daemon state: %w", err)
	}
	return nil
}

// daemonBearer guards the local daemon with an exact Authorization match.
func daemonBearer(token string, next http.Handler) http.Handler {
	want := "Bearer " + token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != want {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
