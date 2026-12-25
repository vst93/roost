package service

import (
	"fmt"
	"os"
	"os/user"
	"strings"
	"time"
)

const scheduledTaskName = "roostd"

type scheduledTaskBackend struct {
	admin   bool
	account string
	run     runCommand
}

func newScheduledTask() (Backend, error) {
	b := &scheduledTaskBackend{run: runExec}
	if out, err := runExec("whoami", "/groups"); err == nil && strings.Contains(out, "S-1-16-12288") {
		b.admin = true
	}
	if domain, name := os.Getenv("USERDOMAIN"), os.Getenv("USERNAME"); name != "" {
		if domain != "" {
			b.account = domain + "\\" + name
		} else {
			b.account = name
		}
	} else if u, err := user.Current(); err == nil {
		b.account = u.Username
	}
	return b, nil
}

func (b *scheduledTaskBackend) Manager() string { return "scheduled-task" }

// windowsAbsPath accepts a drive-letter path even when the tests run on a
// Unix host, where filepath.IsAbs refuses it.
func windowsAbsPath(p string) bool {
	if len(p) < 3 || p[1] != ':' {
		return false
	}
	c := p[0]
	return (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') && (p[2] == '\\' || p[2] == '/')
}

func windowsQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"") {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

// taskRunLine is the command line the scheduled task runs.
func taskRunLine(execPath string, args []string) string {
	parts := []string{windowsQuote(execPath)}
	for _, a := range args {
		parts = append(parts, windowsQuote(a))
	}
	return strings.Join(parts, " ")
}

func (b *scheduledTaskBackend) Install(spec Spec, autostart bool) error {
	args, err := checkSpec(spec)
	if err != nil {
		return err
	}
	create := []string{"/Create", "/F", "/TN", scheduledTaskName, "/TR", taskRunLine(spec.ExecPath, args)}
	if b.admin {
		create = append(create, "/SC", "ONSTART", "/RU", "SYSTEM", "/RL", "HIGHEST")
	} else {
		create = append(create, "/SC", "ONLOGON")
		if b.account != "" {
			create = append(create, "/RU", b.account)
		}
	}
	if out, err := b.run("schtasks", create...); err != nil {
		return fmt.Errorf("schtasks create: %v: %s", err, strings.TrimSpace(out))
	}
	if !autostart {
		if out, err := b.run("schtasks", "/Change", "/TN", scheduledTaskName, "/DISABLE"); err != nil {
			return fmt.Errorf("schtasks disable: %v: %s", err, strings.TrimSpace(out))
		}
		return nil
	}
	if out, err := b.run("schtasks", "/Run", "/TN", scheduledTaskName); err != nil {
		return fmt.Errorf("schtasks run: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (b *scheduledTaskBackend) Uninstall() error {
	_, _ = b.run("schtasks", "/End", "/TN", scheduledTaskName)
	if out, err := b.run("schtasks", "/Delete", "/F", "/TN", scheduledTaskName); err != nil {
		return fmt.Errorf("schtasks delete: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (b *scheduledTaskBackend) SetAutostart(on bool) error {
	action := "/DISABLE"
	if on {
		action = "/ENABLE"
	}
	if out, err := b.run("schtasks", "/Change", "/TN", scheduledTaskName, action); err != nil {
		return fmt.Errorf("schtasks %s: %v: %s", action, err, strings.TrimSpace(out))
	}
	return nil
}

func (b *scheduledTaskBackend) Start() error {
	if out, err := b.run("schtasks", "/Run", "/TN", scheduledTaskName); err != nil {
		return fmt.Errorf("schtasks run: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (b *scheduledTaskBackend) Stop() error {
	if out, err := b.run("schtasks", "/End", "/TN", scheduledTaskName); err != nil {
		return fmt.Errorf("schtasks end: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (b *scheduledTaskBackend) Restart() error {
	_, _ = b.run("schtasks", "/End", "/TN", scheduledTaskName)
	time.Sleep(300 * time.Millisecond)
	if out, err := b.run("schtasks", "/Run", "/TN", scheduledTaskName); err != nil {
		return fmt.Errorf("schtasks run: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (b *scheduledTaskBackend) Status() (Status, error) {
	st := Status{Manager: b.Manager(), Unit: scheduledTaskName}
	if _, err := b.run("schtasks", "/Query", "/TN", scheduledTaskName); err != nil {
		return st, nil
	}
	st.Installed = true
	st.Autostart = true
	if out, err := b.run("schtasks", "/Query", "/TN", scheduledTaskName, "/XML"); err == nil {
		if strings.Contains(out, "<Enabled>false</Enabled>") {
			st.Autostart = false
		}
		st.Exec, st.ConfigPath = taskCommand(out)
	}
	if out, err := b.run("powershell", "-NoProfile", "-NonInteractive", "-Command",
		"(Get-ScheduledTask -TaskName '"+scheduledTaskName+"').State"); err == nil {
		st.Running = strings.EqualFold(strings.TrimSpace(out), "Running")
	}
	return st, nil
}

// taskCommand reads the binary and the `-config` path a scheduled task's XML
// names: the task stores its command line in <Command> and its arguments in
// <Arguments>.
func taskCommand(xml string) (exec, configPath string) {
	command := xmlTag(xml, "Command")
	args := splitCommand(xmlTag(xml, "Arguments"))
	return command, configPathFromArgs(args)
}

// xmlTag returns the trimmed text of the first <tag>…</tag> in text.
func xmlTag(text, tag string) string {
	_, after, ok := strings.Cut(text, "<"+tag+">")
	if !ok {
		return ""
	}
	value, _, ok := strings.Cut(after, "</"+tag+">")
	if !ok {
		return ""
	}
	return strings.TrimSpace(value)
}
