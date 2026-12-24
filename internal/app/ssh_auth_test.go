package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// A herdr source over SSH cannot connect without a login. The editor offers
// three methods, and the one chosen is part of the saved source while the
// secret goes to the keychain.
func TestSSHSourceEditorOffersAuthMethods(t *testing.T) {
	a := settingsSourcesApp(t, settingsRemote)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("remote.add")); err != nil {
		t.Fatalf("add remote source: %v", err)
	}
	tt.Frame()
	sshOpt, ok := tt.AccessByRole(ui.RoleRadio, "SSH")
	if !ok {
		t.Fatalf("remote source has no SSH transport: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: sshOpt.Bounds.X + sshOpt.Bounds.W/2, Y: sshOpt.Bounds.Y + sshOpt.Bounds.H/2})
	tt.Frame()
	kind, ok := tt.AccessByRole(ui.RoleCheckBox, "herdr")
	if !ok {
		t.Fatalf("remote source has no kind selector: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: kind.Bounds.X + kind.Bounds.W/2, Y: kind.Bounds.Y + kind.Bounds.H/2})
	tt.Frame()
	// The SSH auth method is on screen with its three choices. The form
	// scrolls, so bring the row into view before measuring it.
	scrollTo := func(label string) ui.Rect {
		t.Helper()
		var r ui.Rect
		for i := 0; i < 20; i++ {
			opt, ok := tt.AccessByRole(ui.RoleRadio, label)
			if ok && opt.Bounds.H > 0 {
				return opt.Bounds
			}
			tt.Scroll(ui.Point{X: 900, Y: 500}, 0, 400)
			r = opt.Bounds
		}
		t.Fatalf("%q never scrolled into view: %+v", label, r)
		return r
	}
	for _, want := range []string{S("remote.sshAuth"), S("remote.sshAuthAgent"), S("remote.sshAuthKey"), S("remote.sshAuthPassword")} {
		if !tt.HasText(want) {
			t.Fatalf("SSH editor lacks %q: %v", want, tt.Texts())
		}
	}
	// Picking the private-key method reveals the key file and passphrase fields.
	keyBounds := scrollTo(S("remote.sshAuthKey"))
	tt.ClickAt(ui.Point{X: keyBounds.X + keyBounds.W/2, Y: keyBounds.Y + keyBounds.H/2})
	tt.Frame()
	if a.form.sshAuth.Get() != 1 {
		t.Fatalf("ssh auth index = %d, want key", a.form.sshAuth.Get())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshKeyPath")); !ok {
		t.Fatalf("key path field did not appear: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshKeyPass")); !ok {
		t.Fatalf("key passphrase field did not appear: %v", tt.Texts())
	}
	// Picking password reveals only the password field.
	pwBounds := scrollTo(S("remote.sshAuthPassword"))
	tt.ClickAt(ui.Point{X: pwBounds.X + pwBounds.W/2, Y: pwBounds.Y + pwBounds.H/2})
	tt.Frame()
	if a.form.sshAuth.Get() != 2 {
		t.Fatalf("ssh auth index = %d, want password", a.form.sshAuth.Get())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshPassword")); !ok {
		t.Fatalf("password field did not appear: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshKeyPath")); ok {
		t.Fatal("key path field stayed after choosing password")
	}
}

// The saved source carries the method and key path, and the tunnel config
// carries the credential, without the secret entering the settings file.
func TestSSHSourceSavesMethodAndUsesSecret(t *testing.T) {
	build := core.Source{ID: "build", Kind: core.KindHerdrTUI, Name: "Build", Remote: true, Transport: "ssh",
		SSHHost: "dev.example.com", SSHUser: "ubuntu", SSHPort: 2222, SSHRemoteAddr: "/tmp/herdr.sock",
		SSHAuth: "key", SSHKeyPath: "~/.ssh/id_ed25519"}
	_ = settingsSourcesApp(t, settingsRemote, build)
	cfg := sshConfigWith(build, build.SSHRemoteAddr, "", sshSecrets{keyPassphrase: "kp"})
	if cfg.Auth != "key" || cfg.KeyPath != "~/.ssh/id_ed25519" || cfg.KeyPassphrase != "kp" || cfg.Host != "dev.example.com" || cfg.Port != 2222 {
		t.Fatalf("ssh config = %+v", cfg)
	}
	// A saved key-path method with no key path is refused before saving.
	if err := validateRemoteSource(core.Source{Kind: core.KindHerdrTUI, Transport: "ssh", SSHHost: "dev", SSHAuth: "key"}); err == nil {
		t.Fatal("an SSH key source without a key path was accepted")
	}
	if err := validateRemoteSource(core.Source{Kind: core.KindHerdrTUI, Transport: "ssh", SSHHost: "dev", SSHAuth: "password"}); err != nil {
		t.Errorf("a password SSH source was rejected: %v", err)
	}
	if err := validateRemoteSource(core.Source{Kind: core.KindHerdrTUI, Transport: "ssh", SSHHost: "dev", SSHAuth: "key", SSHKeyPath: "~/.ssh/id_ed25519"}); err != nil {
		t.Errorf("a key SSH source with a key path was rejected: %v", err)
	}
	if err := validateRemoteSource(core.Source{Kind: core.KindHerdrTUI, Transport: "ssh", SSHHost: "dev", SSHAuth: "magic"}); err == nil {
		t.Fatal("an unknown SSH auth method was accepted")
	}
	// Existing sources with no method keep working (agent login).
	if err := validateRemoteSource(core.Source{Kind: core.KindHerdrTUI, Transport: "ssh", SSHHost: "dev"}); err != nil {
		t.Errorf("an SSH source with no method was rejected: %v", err)
	}
}

// The form's source carries the chosen method and key path, and an SSH source
// reopening shows its saved method.
func TestSSHFormSourceRoundTrip(t *testing.T) {
	build := core.Source{ID: "build", Kind: core.KindHerdrTUI, Name: "Build", Remote: true, Transport: "ssh",
		SSHHost: "dev.example.com", SSHUser: "ubuntu", SSHRemoteAddr: "/tmp/herdr.sock",
		SSHAuth: "key", SSHKeyPath: "~/.ssh/id_ed25519"}
	a := settingsSourcesApp(t, settingsRemote, build)
	a.editSource(build)
	if a.form.sshAuth.Get() != 1 || a.form.sshKeyPath.Get() != "~/.ssh/id_ed25519" {
		t.Fatalf("editor loaded auth=%d key=%q", a.form.sshAuth.Get(), a.form.sshKeyPath.Get())
	}
	src := a.formSource()
	if src.SSHAuth != "key" || src.SSHKeyPath != "~/.ssh/id_ed25519" {
		t.Fatalf("form source = %+v", src)
	}
	// The form's own SSH secrets are what a probe uses.
	a.form.sshPassword.Set("pw")
	if got := a.formSSHSecrets(); got.password != "pw" {
		t.Fatalf("form SSH secrets = %+v", got)
	}
}

// A herdr or herdr-core SSH source no longer needs a typed remote socket path:
// the host resolves the tool's own default. The form keeps that field behind a
// closed fold so a person can still name a custom path when the far side keeps
// herdr elsewhere.
func TestSSHSocketPathIsBehindAClosedFold(t *testing.T) {
	a := settingsSourcesApp(t, settingsRemote)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("remote.add")); err != nil {
		t.Fatalf("add remote source: %v", err)
	}
	tt.Frame()
	sshOpt, ok := tt.AccessByRole(ui.RoleRadio, "SSH")
	if !ok {
		t.Fatalf("remote source has no SSH transport: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: sshOpt.Bounds.X + sshOpt.Bounds.W/2, Y: sshOpt.Bounds.Y + sshOpt.Bounds.H/2})
	tt.Frame()
	kind, ok := tt.AccessByRole(ui.RoleCheckBox, "herdr")
	if !ok {
		t.Fatalf("remote source has no kind selector: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: kind.Bounds.X + kind.Bounds.W/2, Y: kind.Bounds.Y + kind.Bounds.H/2})
	tt.Frame()
	hermes, ok := tt.AccessByRole(ui.RoleCheckBox, "Hermes")
	if ok {
		tt.ClickAt(ui.Point{X: hermes.Bounds.X + hermes.Bounds.W/2, Y: hermes.Bounds.Y + hermes.Bounds.H/2})
		tt.Frame()
	}
	if n, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshSocket")); ok && n.Bounds.W > 0 {
		t.Fatal("the custom socket field is on screen before opening the fold")
	}
	var toggle ui.AccessInfo
	for i := 0; i < 20; i++ {
		n, ok := tt.AccessByRole(ui.RoleButton, S("remote.sshSocketCustom"))
		if ok && n.Bounds.W > 0 && n.Bounds.H > 0 {
			toggle = n
			break
		}
		tt.Scroll(ui.Point{X: 900, Y: 500}, 0, 300)
	}
	if toggle.Bounds.W == 0 {
		t.Fatalf("no visible custom socket fold: %v", tt.Texts())
	}
	if toggle.Expanded {
		t.Fatal("the custom socket fold starts expanded")
	}
	tt.ClickAt(ui.Point{X: toggle.Bounds.X + toggle.Bounds.W/2, Y: toggle.Bounds.Y + toggle.Bounds.H/2})
	tt.Frame()
	revealed := false
	for i := 0; i < 20; i++ {
		if n, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshSocket")); ok && n.Bounds.W > 0 {
			revealed = true
			break
		}
		tt.Scroll(ui.Point{X: 900, Y: 500}, 0, 300)
	}
	if !revealed {
		t.Fatalf("opening the fold did not reveal the socket field: %v", tt.Texts())
	}
	// A source that already carries a custom path opens the fold with it, so
	// the value is never hidden from the person editing it.
	saved := core.Source{ID: "build", Kind: core.KindHerdrTUI, Name: "Build", Remote: true, Transport: "ssh",
		SSHHost: "dev.example.com", SSHRemoteAddr: "/tmp/herdr.sock"}
	a2 := settingsSourcesApp(t, settingsRemote, saved)
	a2.editSource(saved)
	tt2 := ui.NewTester(a2.View, 1240, 820)
	tt2.Frame()
	found := false
	for i := 0; i < 20; i++ {
		if n, ok := tt2.AccessByRole(ui.RoleTextField, S("remote.sshSocket")); ok && n.Bounds.W > 0 {
			found = true
			break
		}
		tt2.Scroll(ui.Point{X: 900, Y: 500}, 0, 300)
	}
	if !found {
		t.Fatalf("a saved custom socket path was hidden: %v", tt2.Texts())
	}
}

// The tunnel targets an SSH source dials: an explicit path wins, otherwise the
// tool's own default is resolved on the host. Hermes keeps its loopback port.
func TestSSHTunnelTargets(t *testing.T) {
	herdr := core.Source{Kind: core.KindHerdrTUI, Transport: "ssh", SSHHost: "dev"}
	addr, kind, termAddr, termKind := sshTunnelTargets(herdr)
	if addr != "" || kind != "herdr" || termAddr != "" || termKind != "herdr-client" {
		t.Fatalf("herdr defaults = %q/%q %q/%q", addr, kind, termAddr, termKind)
	}
	herdr.SSHRemoteAddr = "/tmp/herdr.sock"
	addr, kind, termAddr, termKind = sshTunnelTargets(herdr)
	if addr != "/tmp/herdr.sock" || kind != "" || termAddr != "/tmp/herdr-client.sock" || termKind != "" {
		t.Fatalf("herdr explicit = %q/%q %q/%q", addr, kind, termAddr, termKind)
	}
	coreSrc := core.Source{Kind: core.KindHerdrCore, Transport: "ssh", SSHHost: "dev"}
	addr, kind, termAddr, termKind = sshTunnelTargets(coreSrc)
	if addr != "" || kind != "herdr-core" || termAddr != "" || termKind != "" {
		t.Fatalf("herdr-core defaults = %q/%q %q/%q", addr, kind, termAddr, termKind)
	}
	hermes := core.Source{Kind: core.KindHermes, Transport: "ssh", SSHHost: "dev"}
	addr, kind, termAddr, termKind = sshTunnelTargets(hermes)
	if addr != "" || kind != "hermes" || termAddr != "" || termKind != "" {
		t.Fatalf("hermes defaults = %q/%q %q/%q, want auto hermes discovery", addr, kind, termAddr, termKind)
	}
	hermes.SSHRemoteAddr = "127.0.0.1:9200"
	addr, kind, termAddr, termKind = sshTunnelTargets(hermes)
	if addr != "127.0.0.1:9200" || kind != "" || termAddr != "" || termKind != "" {
		t.Fatalf("hermes explicit = %q/%q %q/%q", addr, kind, termAddr, termKind)
	}
}

// Common ways of writing an SSH target are accepted in the host field:
// user@host, host:port, a full ssh:// URL and a bracketed IPv6 address.
func TestSSHFormNormalizesPastedTargets(t *testing.T) {
	cases := []struct {
		host, user, port string
		wantHost         string
		wantUser         string
		wantPort         string
	}{
		{"ubuntu@dev.example.com", "", "", "dev.example.com", "ubuntu", ""},
		{"dev.example.com:2222", "", "", "dev.example.com", "", "2222"},
		{"ssh://ubuntu@dev.example.com:2222/", "", "", "dev.example.com", "ubuntu", "2222"},
		{"[::1]:2200", "", "", "::1", "", "2200"},
		{"[2001:db8::1]", "", "", "2001:db8::1", "", ""},
		// Values already in the fields win over the pasted target.
		{"ubuntu@dev.example.com:2222", "root", "2200", "dev.example.com", "root", "2200"},
	}
	for _, tc := range cases {
		host, user, port := normalizeSSHTarget(tc.host, tc.user, tc.port)
		if host != tc.wantHost || user != tc.wantUser || port != tc.wantPort {
			t.Errorf("normalize(%q, %q, %q) = %q/%q/%q, want %q/%q/%q",
				tc.host, tc.user, tc.port, host, user, port, tc.wantHost, tc.wantUser, tc.wantPort)
		}
	}
	a := settingsSourcesApp(t, settingsRemote)
	a.form.editing = &core.Source{Kind: core.KindHerdrTUI, Remote: true}
	a.form.transport.Set(1)
	a.form.sshHost.Set("ssh://ubuntu@dev.example.com:2222")
	a.form.sshUser.Set("")
	a.form.sshPort.Set("")
	src := a.formSource()
	if src.SSHHost != "dev.example.com" || src.SSHUser != "ubuntu" || src.SSHPort != 2222 {
		t.Fatalf("formSource = %q/%q/%d, want dev.example.com/ubuntu/2222", src.SSHHost, src.SSHUser, src.SSHPort)
	}
	a.normalizeSSHFormSignals()
	if a.form.sshHost.Get() != "dev.example.com" || a.form.sshUser.Get() != "ubuntu" || a.form.sshPort.Get() != "2222" {
		t.Fatalf("visible form after normalize = %q/%q/%q", a.form.sshHost.Get(), a.form.sshUser.Get(), a.form.sshPort.Get())
	}
}

// Validation names the field that is wrong instead of reusing the HTTP URL
// error, and a bad port is not silently turned into 22.
func TestSSHValidationNamesFieldProblems(t *testing.T) {
	base := core.Source{Kind: core.KindHerdrTUI, Transport: "ssh", SSHHost: "dev.example.com"}
	check := func(name string, src core.Source, key string) {
		t.Helper()
		err := validateRemoteSource(src)
		if err == nil {
			t.Fatalf("%s was accepted", name)
		}
		if err.Error() != S(key) {
			t.Fatalf("%s error = %q, want %q", name, err.Error(), S(key))
		}
	}
	missingHost := base
	missingHost.SSHHost = ""
	check("missing host", missingHost, "remote.sshHostMissing")
	badHost := base
	badHost.SSHHost = "bad host"
	check("bad host", badHost, "remote.sshHostInvalid")
	badPort := base
	badPort.SSHPort = -1
	check("bad port", badPort, "remote.sshPortInvalid")
	a := settingsSourcesApp(t, settingsRemote)
	a.form.editing = &core.Source{Kind: core.KindHerdrTUI, Remote: true}
	a.form.transport.Set(1)
	a.form.sshHost.Set("dev.example.com")
	a.form.sshPort.Set("nope")
	if src := a.formSource(); src.SSHPort >= 0 {
		t.Fatalf("a non-numeric port became %d instead of an invalid value", src.SSHPort)
	}
	if err := validateRemoteSource(a.formSource()); err == nil || err.Error() != S("remote.sshPortInvalid") {
		t.Fatalf("non-numeric port error = %v", err)
	}
}

// A new remote source can be tested before it is saved, and the key file field
// has a native picker beside the path input.
func TestSSHKeyFilePickerAndTestBeforeSaving(t *testing.T) {
	old := openSSHKeyPicker
	openSSHKeyPicker = func(_ *mygo.Window, _, _ string) (string, error) { return "", nil }
	t.Cleanup(func() { openSSHKeyPicker = old })
	t.Setenv("HOME", t.TempDir())
	keyPath := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(keyPath, []byte("not a real key"), 0o600); err != nil {
		t.Fatal(err)
	}
	openSSHKeyPicker = func(_ *mygo.Window, _, start string) (string, error) {
		if start == "" {
			t.Errorf("picker opened without a start directory")
		}
		return keyPath, nil
	}
	a := settingsSourcesApp(t, settingsRemote)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("remote.add")); err != nil {
		t.Fatalf("add remote source: %v", err)
	}
	tt.Frame()
	sshOpt, ok := tt.AccessByRole(ui.RoleRadio, "SSH")
	if !ok {
		t.Fatalf("no SSH transport: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: sshOpt.Bounds.X + sshOpt.Bounds.W/2, Y: sshOpt.Bounds.Y + sshOpt.Bounds.H/2})
	tt.Frame()
	kind, ok := tt.AccessByRole(ui.RoleCheckBox, "herdr")
	if !ok {
		t.Fatalf("no herdr kind: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: kind.Bounds.X + kind.Bounds.W/2, Y: kind.Bounds.Y + kind.Bounds.H/2})
	tt.Frame()
	// Test connection is available for an unsaved source too.
	testBtn, ok := tt.AccessByRole(ui.RoleButton, S("settings.test"))
	if !ok || testBtn.Bounds.W == 0 {
		for i := 0; i < 10 && (!ok || testBtn.Bounds.W == 0); i++ {
			tt.Scroll(ui.Point{X: 900, Y: 500}, 0, 300)
			testBtn, ok = tt.AccessByRole(ui.RoleButton, S("settings.test"))
		}
	}
	if !ok {
		t.Fatalf("no test connection button: %v", tt.Texts())
	}
	if testBtn.Disabled {
		t.Fatal("a new unsaved source cannot be tested before saving")
	}
	// Switch to private-key auth and use the browse button.
	var keyOption ui.AccessInfo
	for i := 0; i < 20; i++ {
		n, ok := tt.AccessByRole(ui.RoleRadio, S("remote.sshAuthKey"))
		if ok && n.Bounds.W > 0 && n.Bounds.H > 0 {
			keyOption = n
			break
		}
		tt.Scroll(ui.Point{X: 900, Y: 500}, 0, 300)
	}
	if keyOption.Bounds.W == 0 {
		t.Fatalf("no private key auth option: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: keyOption.Bounds.X + keyOption.Bounds.W/2, Y: keyOption.Bounds.Y + keyOption.Bounds.H/2})
	tt.Frame()
	var browse ui.AccessInfo
	for i := 0; i < 20; i++ {
		n, ok := tt.AccessByRole(ui.RoleButton, S("remote.sshKeyBrowse"))
		if ok && n.Bounds.W > 0 && n.Bounds.H > 0 {
			browse = n
			break
		}
		tt.Scroll(ui.Point{X: 900, Y: 500}, 0, 300)
	}
	if browse.Bounds.W == 0 {
		t.Fatalf("no key file browse button: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: browse.Bounds.X + browse.Bounds.W/2, Y: browse.Bounds.Y + browse.Bounds.H/2})
	waitForApp(t, a, func() bool { return a.form.sshKeyPath.Get() == keyPath })
	// Form-level validation names a missing key file before dialing.
	a.form.sshHost.Set("dev.example.com")
	a.form.sshAuth.Set(1)
	missing := filepath.Join(t.TempDir(), "missing")
	a.form.sshKeyPath.Set(missing)
	if err := a.validateRemoteForm(a.formSource()); err == nil || err.Error() != S("remote.sshKeyNotFound") {
		t.Fatalf("missing key file validation = %v", err)
	}
	a.form.sshKeyPath.Set(keyPath)
	if err := a.validateRemoteForm(a.formSource()); err != nil {
		t.Fatalf("existing key file was rejected: %v", err)
	}
	// Cancel leaves the typed path alone.
	opened := make(chan struct{})
	openSSHKeyPicker = func(_ *mygo.Window, _, _ string) (string, error) {
		close(opened)
		return "", nil
	}
	a.form.sshKeyPath.Set("typed-before-cancel")
	a.pickSSHKeyPath()
	<-opened
	waitForApp(t, a, func() bool { return a.drainQueueEmpty() })
	tt.Frame()
	if a.form.sshKeyPath.Get() != "typed-before-cancel" {
		t.Fatalf("cancelling the picker changed the path to %q", a.form.sshKeyPath.Get())
	}
}
