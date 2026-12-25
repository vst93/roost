package service

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
)

const systemdUnitName = "roostd.service"

func runExec(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

type systemdBackend struct {
	user     bool
	unitPath string
	run      runCommand
	linger   func() error
}

func newSystemd() (Backend, error) {
	userScope := os.Geteuid() != 0
	dir := "/etc/systemd/system"
	if userScope {
		cfg, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(cfg, "systemd", "user")
	}
	b := &systemdBackend{user: userScope, unitPath: filepath.Join(dir, systemdUnitName), run: runExec}
	if userScope {
		b.linger = func() error {
			name := os.Getenv("USER")
			if u, err := user.Current(); err == nil && u.Username != "" {
				name = u.Username
			}
			if name == "" {
				return nil
			}
			_, err := runExec("loginctl", "enable-linger", name)
			return err
		}
	}
	return b, nil
}

func (b *systemdBackend) Manager() string {
	if b.user {
		return "systemd-user"
	}
	return "systemd"
}

func (b *systemdBackend) systemctl(args ...string) (string, error) {
	if b.user {
		args = append([]string{"--user"}, args...)
	}
	return b.run("systemctl", args...)
}

func systemdQuote(s string) string {
	if !strings.ContainsAny(s, " \t\"'\\") {
		return s
	}
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			out.WriteByte('\\')
		}
		out.WriteRune(r)
	}
	out.WriteByte('"')
	return out.String()
}

// systemdUnit renders the unit file for one roostd invocation.
func systemdUnit(execPath string, args []string, userScope bool) string {
	cmd := append([]string{systemdQuote(execPath)}, args...)
	for i := range args {
		cmd[i+1] = systemdQuote(args[i])
	}
	wantedBy := "multi-user.target"
	if userScope {
		wantedBy = "default.target"
	}
	return fmt.Sprintf(`# Installed by "roostd service install". Remove with "roostd service uninstall".
[Unit]
Description=Roost relay server (roostd)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s
Restart=always
RestartSec=2

[Install]
WantedBy=%s
`, strings.Join(cmd, " "), wantedBy)
}

func (b *systemdBackend) Install(spec Spec, autostart bool) error {
	args, err := checkSpec(spec)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.unitPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(b.unitPath, []byte(systemdUnit(spec.ExecPath, args, b.user)), 0o644); err != nil {
		return err
	}
	if out, err := b.systemctl("daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %v: %s", err, strings.TrimSpace(out))
	}
	if autostart {
		if out, err := b.systemctl("enable", Name); err != nil {
			return fmt.Errorf("systemctl enable: %v: %s", err, strings.TrimSpace(out))
		}
	} else {
		_, _ = b.systemctl("disable", Name)
	}
	if out, err := b.systemctl("restart", Name); err != nil {
		return fmt.Errorf("systemctl restart: %v: %s", err, strings.TrimSpace(out))
	}
	if b.linger != nil {
		_ = b.linger()
	}
	return nil
}

func (b *systemdBackend) Uninstall() error {
	_, _ = b.systemctl("disable", "--now", Name)
	if err := os.Remove(b.unitPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	if out, err := b.systemctl("daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (b *systemdBackend) SetAutostart(on bool) error {
	action := "disable"
	if on {
		action = "enable"
	}
	if out, err := b.systemctl(action, Name); err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", action, err, strings.TrimSpace(out))
	}
	return nil
}

func (b *systemdBackend) Start() error {
	if out, err := b.systemctl("start", Name); err != nil {
		return fmt.Errorf("systemctl start: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (b *systemdBackend) Stop() error {
	if out, err := b.systemctl("stop", Name); err != nil {
		return fmt.Errorf("systemctl stop: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (b *systemdBackend) Restart() error {
	if out, err := b.systemctl("restart", Name); err != nil {
		return fmt.Errorf("systemctl restart: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (b *systemdBackend) Status() (Status, error) {
	st := Status{Manager: b.Manager(), Unit: b.unitPath}
	if data, err := os.ReadFile(b.unitPath); err == nil {
		st.Installed = true
		st.Exec, st.ConfigPath = systemdStart(string(data))
	}
	if out, err := b.systemctl("is-enabled", Name); err == nil && strings.HasPrefix(strings.TrimSpace(out), "enabled") {
		st.Autostart = true
	}
	if out, err := b.systemctl("is-active", Name); err == nil && strings.TrimSpace(out) == "active" {
		st.Running = true
	}
	return st, nil
}

// systemdStart reads the binary and the `-config` path a unit file's
// ExecStart names. The binary is what tells a person which build the service
// runs; the config path is the file the running server reads its targets from.
func systemdStart(unit string) (exec, configPath string) {
	for _, line := range strings.Split(unit, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart=")
		if !ok {
			continue
		}
		words := splitCommand(strings.TrimSpace(rest))
		if len(words) == 0 {
			return "", ""
		}
		return words[0], configPathFromArgs(words[1:])
	}
	return "", ""
}
