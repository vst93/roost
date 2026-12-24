// Package service registers roostd as a background service on the platform it
// runs on (systemd on Linux, launchd on macOS, Task Scheduler on Windows) and
// restarts it after an update. Nothing here runs until the person invokes
// `roostd service ...` or `roostd update`: roostd never installs, enables or
// starts itself silently (docs/PRINCIPLES.md rule 7).
package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// Name is the service name roostd registers under.
const Name = "roostd"

// Spec describes the command a service should run.
type Spec struct {
	ExecPath  string   // absolute path of the roostd binary
	Args      []string // e.g. ["serve", "-config", path]
	ConfigDir string   // roost's own directory (config and logs live there)
}

// Status is what `roostd service status` and GET /v1/server/status report.
type Status struct {
	Manager   string `json:"manager"`
	Installed bool   `json:"installed"`
	Autostart bool   `json:"autostart"`
	Running   bool   `json:"running"`
}

// Backend is one platform's service manager.
type Backend interface {
	Manager() string
	Install(spec Spec, autostart bool) error
	Uninstall() error
	SetAutostart(on bool) error
	Restart() error
	Status() (Status, error)
}

// runCommand runs a service manager command and returns its combined output.
type runCommand func(name string, args ...string) (string, error)

// Current returns the backend for this machine.
func Current() (Backend, error) {
	switch runtime.GOOS {
	case "linux":
		return newSystemd()
	case "darwin":
		return newLaunchd()
	case "windows":
		return newScheduledTask()
	}
	return nil, fmt.Errorf("no service manager for %s", runtime.GOOS)
}

// ConfigDir returns roost's own directory (~/.config/roost).
func ConfigDir() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "roost")
	}
	return filepath.Join(os.TempDir(), "roost")
}

func checkSpec(spec Spec) ([]string, error) {
	if spec.ExecPath == "" {
		return nil, errors.New("empty executable path")
	}
	if !filepath.IsAbs(spec.ExecPath) && !windowsAbsPath(spec.ExecPath) {
		return nil, fmt.Errorf("executable path must be absolute: %s", spec.ExecPath)
	}
	args := spec.Args
	if len(args) == 0 {
		args = []string{"serve"}
	}
	return args, nil
}

// RestartServiceIfInstalled restarts a registered service and reports whether
// one existed. A foreground process is left alone so the caller can tell the
// person to restart it.
func RestartServiceIfInstalled() (bool, error) {
	b, err := Current()
	if err != nil {
		return false, err
	}
	st, err := b.Status()
	if err != nil {
		return false, err
	}
	if !st.Installed {
		return false, nil
	}
	return true, b.Restart()
}
