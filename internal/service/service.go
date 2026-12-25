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
	"strings"
)

// Name is the service name roostd registers under.
const Name = "roostd"

// Spec describes the command a service should run.
type Spec struct {
	ExecPath  string   // absolute path of the roostd binary
	Args      []string // e.g. ["serve", "-config", path]
	ConfigDir string   // roost's own directory (config and logs live there)
}

// Status is what `roostd status` / `roostd service status` and
// GET /v1/server/status report about the registered background service.
type Status struct {
	Manager   string `json:"manager"`
	Installed bool   `json:"installed"`
	Autostart bool   `json:"autostart"`
	Running   bool   `json:"running"`
	// Unit is where the manager keeps its definition: the systemd unit path,
	// the launchd plist path, or the Windows task name. Empty when unknown.
	Unit string `json:"unit,omitempty"`
	// Exec is the binary the registered service starts, as the manager's own
	// definition names it. Empty when the definition cannot be read.
	Exec string `json:"exec,omitempty"`
	// Log is the file the manager writes the service's output to, for the
	// managers that use one (launchd). Empty when output goes elsewhere.
	Log string `json:"log,omitempty"`
	// ConfigPath is the roostd JSON config the registered command starts with,
	// read out of the service definition. Empty when the definition names none.
	ConfigPath string `json:"config_path,omitempty"`
}

// Backend is one platform's service manager.
type Backend interface {
	Manager() string
	Install(spec Spec, autostart bool) error
	Uninstall() error
	SetAutostart(on bool) error
	Start() error
	Stop() error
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

// configPathFromArgs finds the config file a registered command names, so
// status can say which file the service reads. It understands the three
// spellings the flag parser accepts (-config x, --config x, -config=x).
func configPathFromArgs(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "-config" || args[i] == "--config":
			if i+1 < len(args) {
				return args[i+1]
			}
		case strings.HasPrefix(args[i], "-config="):
			return strings.TrimPrefix(args[i], "-config=")
		case strings.HasPrefix(args[i], "--config="):
			return strings.TrimPrefix(args[i], "--config=")
		}
	}
	return ""
}

// splitCommand splits one command line the way the unit files we write quote
// it: whitespace separates arguments, double quotes group them, and a
// backslash escapes the next character inside quotes.
func splitCommand(line string) []string {
	var out []string
	var cur strings.Builder
	inWord, inQuote := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\\' && inQuote && i+1 < len(line):
			i++
			cur.WriteByte(line[i])
		case c == '"' && !inQuote:
			inQuote, inWord = true, true
		case c == '"' && inQuote:
			inQuote = false
		case (c == ' ' || c == '\t') && !inQuote:
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out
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
