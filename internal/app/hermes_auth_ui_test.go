package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func hermesAuthTester(t *testing.T, a *App) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(a.View, 1240, 1400)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	return tt
}

// A new Hermes connection opens on the token method with only the Hermes
// token input; the account fields wait behind the switch.
func TestHermesAuthSwitchStartsWithOnlyTheHermesToken(t *testing.T) {
	a := settingsSourcesApp(t, settingsRemote)
	a.secrets = &testKeys{data: map[string]string{}}
	a.editSource(core.Source{Kind: core.KindHermes, Remote: true})
	tt := hermesAuthTester(t, a)
	if a.form.hermesAuth.Get() != 0 {
		t.Fatalf("default auth mode = %d, want token", a.form.hermesAuth.Get())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("settings.hermesToken")); !ok {
		t.Fatalf("Hermes token input missing: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("settings.user")); ok {
		t.Fatal("account username shown in token mode")
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("settings.pass")); ok {
		t.Fatal("account password shown in token mode")
	}
}

func TestHermesAuthSwitchShowsAccountFields(t *testing.T) {
	a := settingsSourcesApp(t, settingsRemote)
	a.secrets = &testKeys{data: map[string]string{}}
	a.editSource(core.Source{Kind: core.KindHermes, Remote: true})
	tt := hermesAuthTester(t, a)
	radio, ok := tt.AccessByRole(ui.RoleRadio, S("settings.hermesAuthAccount"))
	if !ok {
		t.Fatalf("account option missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: radio.Bounds.X + radio.Bounds.W/2, Y: radio.Bounds.Y + radio.Bounds.H/2})
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	if a.form.hermesAuth.Get() != 1 {
		t.Fatalf("auth mode = %d after picking account", a.form.hermesAuth.Get())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("settings.user")); !ok {
		t.Fatalf("account username missing: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("settings.pass")); !ok {
		t.Fatalf("account password missing: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("settings.hermesToken")); ok {
		t.Fatal("Hermes token input stayed after switching to account")
	}
}

// A relay connection for Hermes asks for both tokens under distinct labels,
// with the Roost relay token in the connection fields above the auth section.
func TestRelayAndHermesShowBothTokensSeparately(t *testing.T) {
	a := settingsSourcesApp(t, settingsRemote)
	a.secrets = &testKeys{data: map[string]string{}}
	a.editSource(core.Source{Kind: core.KindHermes, Remote: true})
	a.form.transport.Set(2)
	a.refresh()
	tt := hermesAuthTester(t, a)
	relay, ok := tt.AccessByRole(ui.RoleTextField, S("settings.relayToken"))
	if !ok {
		t.Fatalf("relay token input missing: %v", tt.Texts())
	}
	hermes, ok := tt.AccessByRole(ui.RoleTextField, S("settings.hermesToken"))
	if !ok {
		t.Fatalf("Hermes token input missing: %v", tt.Texts())
	}
	if relay.Bounds.Y >= hermes.Bounds.Y {
		t.Fatalf("relay token %.1f is not above the Hermes token %.1f", relay.Bounds.Y, hermes.Bounds.Y)
	}
}

func TestSaveRelayHermesTokenModeKeepsBothTokens(t *testing.T) {
	a := settingsSourcesApp(t, settingsRemote)
	keys := &testKeys{data: map[string]string{}}
	a.secrets = keys
	a.editSource(core.Source{Kind: core.KindHermes, Remote: true})
	a.setFormKinds([]core.SourceKind{core.KindHermes})
	a.form.transport.Set(2)
	a.form.name.Set("Relay")
	a.form.addr.Set("https://relay.example.com")
	a.form.token.Set("B")
	a.form.hermesToken.Set("A")
	a.saveSource()
	if a.form.err != nil {
		t.Fatalf("save failed: %v", a.form.err)
	}
	s := a.settings.Get()
	if len(s.Sources) != 1 {
		t.Fatalf("sources = %+v", s.Sources)
	}
	src := s.Sources[0]
	owner := secretOwner(src)
	if got := a.secret(owner, "token"); got != "B" {
		t.Fatalf("relay token = %q, want B", got)
	}
	if got := a.secret(owner, "hermes-token"); got != "A" {
		t.Fatalf("hermes token = %q, want A", got)
	}
	if src.HermesAuth != "token" {
		t.Fatalf("HermesAuth = %q, want token", src.HermesAuth)
	}
}

func TestSaveHermesAccountModeWritesUserPass(t *testing.T) {
	a := settingsSourcesApp(t, settingsRemote)
	keys := &testKeys{data: map[string]string{}}
	a.secrets = keys
	a.editSource(core.Source{Kind: core.KindHermes, Remote: true})
	a.setFormKinds([]core.SourceKind{core.KindHermes})
	a.form.name.Set("Account")
	a.form.addr.Set("https://hermes.example.com")
	a.form.hermesAuth.Set(1)
	a.form.hermesToken.Set("stale")
	a.form.user.Set("alice")
	a.form.pass.Set("pw")
	a.saveSource()
	if a.form.err != nil {
		t.Fatalf("save failed: %v", a.form.err)
	}
	s := a.settings.Get()
	if len(s.Sources) != 1 {
		t.Fatalf("sources = %+v", s.Sources)
	}
	src := s.Sources[0]
	if src.HermesAuth != "account" {
		t.Fatalf("HermesAuth = %q, want account", src.HermesAuth)
	}
	owner := secretOwner(src)
	if got := a.secret(owner, "hermes-token"); got != "" {
		t.Fatalf("hermes token = %q in account mode", got)
	}
	if got := a.secret(owner, "user"); got != "alice" {
		t.Fatalf("user = %q", got)
	}
	if got := a.secret(owner, "pass"); got != "pw" {
		t.Fatalf("pass = %q", got)
	}
}
