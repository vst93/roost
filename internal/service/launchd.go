package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const launchdLabel = "dev.roost.roostd"

type launchdBackend struct {
	user      bool
	uid       int
	plistPath string
	logPath   string
	run       runCommand
}

func newLaunchd() (Backend, error) {
	userScope := os.Geteuid() != 0
	b := &launchdBackend{user: userScope, uid: os.Getuid(), run: runExec, logPath: "/var/log/roostd.log"}
	dir := "/Library/LaunchDaemons"
	if userScope {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(home, "Library", "LaunchAgents")
		b.logPath = filepath.Join(ConfigDir(), "roostd.log")
	}
	b.plistPath = filepath.Join(dir, launchdLabel+".plist")
	return b, nil
}

func (b *launchdBackend) Manager() string {
	if b.user {
		return "launchd-user"
	}
	return "launchd"
}

func (b *launchdBackend) domain() string {
	if b.user {
		return "gui/" + strconv.Itoa(b.uid)
	}
	return "system"
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;")
	return r.Replace(s)
}

// launchdPlist renders the LaunchAgent/LaunchDaemon property list.
func launchdPlist(execPath string, args []string, logPath string, autostart bool) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + launchdLabel + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + xmlEscape(execPath) + `</string>
`)
	for _, a := range args {
		b.WriteString("    <string>" + xmlEscape(a) + "</string>\n")
	}
	b.WriteString("  </array>\n  <key>RunAtLoad</key>\n")
	if autostart {
		b.WriteString("  <true/>\n")
	} else {
		b.WriteString("  <false/>\n")
	}
	b.WriteString(`  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>` + xmlEscape(logPath) + `</string>
  <key>StandardErrorPath</key>
  <string>` + xmlEscape(logPath) + `</string>
</dict>
</plist>
`)
	return b.String()
}

func (b *launchdBackend) bootout() {
	_, _ = b.run("launchctl", "bootout", b.domain()+"/"+launchdLabel)
	_, _ = b.run("launchctl", "bootout", b.domain(), b.plistPath)
}

func (b *launchdBackend) bootstrap() error {
	out, err := b.run("launchctl", "bootstrap", b.domain(), b.plistPath)
	if err != nil {
		b.bootout()
		if out2, err2 := b.run("launchctl", "bootstrap", b.domain(), b.plistPath); err2 != nil {
			return fmt.Errorf("launchctl bootstrap: %v: %s %s", err2, strings.TrimSpace(out), strings.TrimSpace(out2))
		}
	}
	return nil
}

func (b *launchdBackend) kickstart() error {
	out, err := b.run("launchctl", "kickstart", "-k", b.domain()+"/"+launchdLabel)
	if err != nil {
		return fmt.Errorf("launchctl kickstart: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (b *launchdBackend) Install(spec Spec, autostart bool) error {
	args, err := checkSpec(spec)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.plistPath), 0o755); err != nil {
		return err
	}
	if b.user {
		if err := os.MkdirAll(filepath.Dir(b.logPath), 0o700); err != nil {
			return err
		}
	}
	if err := os.WriteFile(b.plistPath, []byte(launchdPlist(spec.ExecPath, args, b.logPath, autostart)), 0o644); err != nil {
		return err
	}
	b.bootout()
	if err := b.bootstrap(); err != nil {
		return err
	}
	return b.kickstart()
}

func (b *launchdBackend) Uninstall() error {
	b.bootout()
	if err := os.Remove(b.plistPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func setPlistRunAtLoad(data []byte, on bool) ([]byte, error) {
	text := string(data)
	from, to := "  <key>RunAtLoad</key>\n  <true/>\n", "  <key>RunAtLoad</key>\n  <false/>\n"
	if on {
		from, to = to, from
	}
	if !strings.Contains(text, from) {
		return nil, errors.New("plist has no RunAtLoad key in the expected shape")
	}
	return []byte(strings.Replace(text, from, to, 1)), nil
}

func (b *launchdBackend) SetAutostart(on bool) error {
	data, err := os.ReadFile(b.plistPath)
	if err != nil {
		return err
	}
	updated, err := setPlistRunAtLoad(data, on)
	if err != nil {
		return err
	}
	if err := os.WriteFile(b.plistPath, updated, 0o644); err != nil {
		return err
	}
	if on {
		return b.bootstrap()
	}
	b.bootout()
	return nil
}

// Start loads the agent and runs it now. After a `stop` bootout the job is
// not loaded, so kickstart alone would fail; bootstrap is attempted first and
// its "already loaded" refusal is ignored.
func (b *launchdBackend) Start() error {
	_, _ = b.run("launchctl", "bootstrap", b.domain(), b.plistPath)
	return b.kickstart()
}

// Stop unloads the job, which is how launchd stops a KeepAlive service; the
// plist stays in place so `start` can bootstrap it again.
func (b *launchdBackend) Stop() error {
	b.bootout()
	return nil
}

func (b *launchdBackend) Restart() error {
	return b.kickstart()
}

func (b *launchdBackend) Status() (Status, error) {
	st := Status{Manager: b.Manager(), Unit: b.plistPath, Log: b.logPath}
	data, err := os.ReadFile(b.plistPath)
	if err == nil {
		st.Installed = true
		st.Autostart = strings.Contains(string(data), "  <key>RunAtLoad</key>\n  <true/>\n")
		st.Exec, st.ConfigPath = plistProgram(string(data))
	}
	if out, err := b.run("launchctl", "print", b.domain()+"/"+launchdLabel); err == nil && strings.Contains(out, "state = running") {
		st.Running = true
	}
	return st, nil
}

// plistProgram reads the binary and the `-config` path a launchd property
// list runs: ProgramArguments' first entry is the binary, the rest its flags.
func plistProgram(plist string) (exec, configPath string) {
	_, after, ok := strings.Cut(plist, "<key>ProgramArguments</key>")
	if !ok {
		return "", ""
	}
	_, after, ok = strings.Cut(after, "<array>")
	if !ok {
		return "", ""
	}
	rest := after
	var words []string
	for {
		_, after, ok = strings.Cut(rest, "<string>")
		if !ok {
			break
		}
		value, tail, ok := strings.Cut(after, "</string>")
		if !ok {
			break
		}
		words = append(words, strings.TrimSpace(value))
		rest = tail
	}
	if len(words) == 0 {
		return "", ""
	}
	return words[0], configPathFromArgs(words[1:])
}
