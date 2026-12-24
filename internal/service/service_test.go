package service

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls []string
	out   map[string]string
	fail  map[string]error
}

func (f *fakeRunner) run(name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, key)
	if err, ok := f.fail[key]; ok {
		return f.out[key], err
	}
	return f.out[key], nil
}

func (f *fakeRunner) ran(key string) bool {
	for _, c := range f.calls {
		if c == key || strings.HasPrefix(c, key) {
			return true
		}
	}
	return false
}

func TestSystemdUnitRenderingAndInstallFlow(t *testing.T) {
	if unit := systemdUnit("/usr/local/bin/roostd", []string{"serve"}, false); !strings.Contains(unit, "WantedBy=multi-user.target") ||
		!strings.Contains(unit, "ExecStart=/usr/local/bin/roostd serve\n") {
		t.Fatalf("system unit = %q", unit)
	}
	userUnit := systemdUnit("/home/u/bin/roostd", []string{"serve", "-config", "/home/u/my config/roostd.json"}, true)
	if !strings.Contains(userUnit, "WantedBy=default.target") ||
		!strings.Contains(userUnit, `ExecStart=/home/u/bin/roostd serve -config "/home/u/my config/roostd.json"`) {
		t.Fatalf("user unit = %q", userUnit)
	}

	dir := t.TempDir()
	fr := &fakeRunner{out: map[string]string{
		"systemctl --user is-enabled roostd": "enabled\n",
		"systemctl --user is-active roostd":  "active\n",
	}}
	b := &systemdBackend{user: true, unitPath: filepath.Join(dir, "roostd.service"), run: fr.run}
	// The parent directory exists in the temp dir, so MkdirAll is a no-op there.
	spec := Spec{ExecPath: "/usr/local/bin/roostd", Args: []string{"serve", "-config", "/home/u/roostd.json"}}
	if err := b.Install(spec, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(b.unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "ExecStart=/usr/local/bin/roostd serve -config /home/u/roostd.json") {
		t.Fatalf("unit = %q", data)
	}
	for _, want := range []string{
		"systemctl --user daemon-reload",
		"systemctl --user enable roostd",
		"systemctl --user restart roostd",
	} {
		if !fr.ran(want) {
			t.Errorf("missing command %q in %v", want, fr.calls)
		}
	}
	st, err := b.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Manager != "systemd-user" || !st.Installed || !st.Autostart || !st.Running {
		t.Fatalf("status = %+v", st)
	}
	if err := b.SetAutostart(false); err != nil {
		t.Fatal(err)
	}
	if !fr.ran("systemctl --user disable roostd") {
		t.Errorf("disable not called: %v", fr.calls)
	}
	if err := b.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.unitPath); !os.IsNotExist(err) {
		t.Fatalf("unit still present after uninstall: %v", err)
	}
	if !fr.ran("systemctl --user disable --now roostd") {
		t.Errorf("uninstall did not stop the service: %v", fr.calls)
	}
}

func TestSystemdInstallReportsCommandFailure(t *testing.T) {
	dir := t.TempDir()
	fr := &fakeRunner{fail: map[string]error{"systemctl --user enable roostd": errors.New("exit status 1")}}
	b := &systemdBackend{user: true, unitPath: filepath.Join(dir, "roostd.service"), run: fr.run}
	err := b.Install(Spec{ExecPath: "/usr/local/bin/roostd"}, true)
	if err == nil || !strings.Contains(err.Error(), "enable") {
		t.Fatalf("err = %v, want enable failure", err)
	}
}

func TestLaunchdPlistAndAutostartToggle(t *testing.T) {
	dir := t.TempDir()
	fr := &fakeRunner{out: map[string]string{
		"launchctl print gui/501/dev.roost.roostd": "service = dev.roost.roostd\nstate = running\n",
	}}
	b := &launchdBackend{user: true, uid: 501, plistPath: filepath.Join(dir, "dev.roost.roostd.plist"), logPath: filepath.Join(dir, "roostd.log"), run: fr.run}
	spec := Spec{ExecPath: "/usr/local/bin/roostd", Args: []string{"serve"}}
	if err := b.Install(spec, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(b.plistPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<key>Label</key>",
		"<string>dev.roost.roostd</string>",
		"<string>/usr/local/bin/roostd</string>",
		"<key>RunAtLoad</key>\n  <true/>",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("plist missing %q:\n%s", want, data)
		}
	}
	if !fr.ran("launchctl bootstrap gui/501") || !fr.ran("launchctl kickstart -k gui/501/dev.roost.roostd") {
		t.Errorf("install did not load/start: %v", fr.calls)
	}
	st, err := b.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Manager != "launchd-user" || !st.Installed || !st.Autostart || !st.Running {
		t.Fatalf("status = %+v", st)
	}
	if err := b.SetAutostart(false); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(b.plistPath)
	if !strings.Contains(string(data), "<key>RunAtLoad</key>\n  <false/>") {
		t.Fatalf("RunAtLoad not cleared:\n%s", data)
	}
	if !fr.ran("launchctl bootout gui/501/dev.roost.roostd") {
		t.Errorf("disable did not unload: %v", fr.calls)
	}
	if err := b.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.plistPath); !os.IsNotExist(err) {
		t.Fatalf("plist still present after uninstall: %v", err)
	}
}

func TestWindowsScheduledTaskCommands(t *testing.T) {
	fr := &fakeRunner{out: map[string]string{
		"schtasks /Query /TN roostd /XML": "",
		"powershell -NoProfile -NonInteractive -Command (Get-ScheduledTask -TaskName 'roostd').State": "Running\n",
	}}
	b := &scheduledTaskBackend{admin: true, run: fr.run}
	spec := Spec{ExecPath: `C:\Program Files\roostd\roostd.exe`, Args: []string{"serve", "-config", `C:\Users\u\roostd.json`}}
	if err := b.Install(spec, true); err != nil {
		t.Fatal(err)
	}
	if len(fr.calls) == 0 || !strings.Contains(fr.calls[0], `/SC ONSTART /RU SYSTEM`) ||
		!strings.Contains(fr.calls[0], `"C:\Program Files\roostd\roostd.exe" serve -config C:\Users\u\roostd.json`) {
		t.Fatalf("create command = %q", fr.calls[0])
	}
	if !fr.ran("schtasks /Run /TN roostd") {
		t.Errorf("task was not started: %v", fr.calls)
	}
	st, err := b.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Manager != "scheduled-task" || !st.Installed || !st.Autostart || !st.Running {
		t.Fatalf("status = %+v", st)
	}
	if err := b.SetAutostart(false); err != nil {
		t.Fatal(err)
	}
	if !fr.ran("schtasks /Change /TN roostd /DISABLE") {
		t.Errorf("disable not called: %v", fr.calls)
	}
	if err := b.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if !fr.ran("schtasks /Delete /F /TN roostd") {
		t.Errorf("delete not called: %v", fr.calls)
	}

	// Non-admin installs run at logon as the current account.
	fr2 := &fakeRunner{}
	b2 := &scheduledTaskBackend{account: `DESKTOP\alice`, run: fr2.run}
	if err := b2.Install(Spec{ExecPath: `C:\roostd.exe`}, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fr2.calls[0], `/SC ONLOGON /RU DESKTOP\alice`) {
		t.Fatalf("non-admin create command = %q", fr2.calls[0])
	}
	if !fr2.ran("schtasks /Change /TN roostd /DISABLE") {
		t.Errorf("autostart=false did not disable: %v", fr2.calls)
	}
}
