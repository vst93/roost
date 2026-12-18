package app

import (
	"testing"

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
	kind, ok := tt.AccessByRole(ui.RoleRadio, "herdr")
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
	kind, ok := tt.AccessByRole(ui.RoleRadio, "herdr")
	if !ok {
		t.Fatalf("remote source has no kind selector: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: kind.Bounds.X + kind.Bounds.W/2, Y: kind.Bounds.Y + kind.Bounds.H/2})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshSocket")); ok {
		t.Fatal("the custom socket field is on screen before opening the fold")
	}
	toggle, ok := tt.AccessByRole(ui.RoleButton, S("remote.sshSocketCustom"))
	if !ok {
		t.Fatalf("no custom socket fold: %v", tt.Texts())
	}
	if toggle.Expanded {
		t.Fatal("the custom socket fold starts expanded")
	}
	tt.ClickAt(ui.Point{X: toggle.Bounds.X + toggle.Bounds.W/2, Y: toggle.Bounds.Y + toggle.Bounds.H/2})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshSocket")); !ok {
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
	if _, ok := tt2.AccessByRole(ui.RoleTextField, S("remote.sshSocket")); !ok {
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
	if addr != "127.0.0.1:9119" || kind != "" || termAddr != "" || termKind != "" {
		t.Fatalf("hermes defaults = %q/%q %q/%q", addr, kind, termAddr, termKind)
	}
}
