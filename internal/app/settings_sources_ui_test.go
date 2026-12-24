package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/discovery"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

func settingsSourcesApp(t *testing.T, section settingsSection, sources ...core.Source) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	a.stopDiscovery()
	a.screen.Set(ScreenSettings)
	a.settingsPage = settingsSourcePage
	a.settingsSection = section
	a.resetSettingsForm()
	s := a.settings.Get()
	s.Sources = append([]core.Source(nil), sources...)
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	return a
}

// Clicking a saved remote source opens its editor in the same section, and
// clicking another one swaps the form to that source's fields.
func TestClickingSavedRemoteSourceShowsItsEditor(t *testing.T) {
	cloud := core.Source{ID: "cloud", Kind: core.KindHermes, Name: "Cloud", Remote: true, Addr: "https://fixture.invalid"}
	build := core.Source{ID: "build", Kind: core.KindHerdrTUI, Name: "Build", Remote: true, Transport: "ssh", SSHHost: "dev.example.com", SSHRemoteAddr: "/tmp/herdr.sock"}
	a := settingsSourcesApp(t, settingsRemote, cloud, build)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	row := func(src core.Source) string { return view.SourceLabel(src) + " · " + string(src.ID) }
	if err := tt.Click(row(cloud)); err != nil {
		t.Fatalf("click saved remote source: %v (texts %v)", err, tt.Texts())
	}
	tt.Frame()
	if a.form.editing == nil || a.form.editing.ID != cloud.ID {
		t.Fatalf("clicking the row did not open its editor: %+v", a.form.editing)
	}
	if a.form.name.Get() != "Cloud" || a.form.addr.Get() != cloud.Addr {
		t.Fatalf("editor shows %q / %q, want Cloud / %s", a.form.name.Get(), a.form.addr.Get(), cloud.Addr)
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("settings.addr")); !ok {
		t.Fatalf("the remote editor is not on screen: %v", tt.Texts())
	}
	if err := tt.Click(row(build)); err != nil {
		t.Fatalf("click second saved remote source: %v", err)
	}
	tt.Frame()
	if a.form.editing == nil || a.form.editing.ID != build.ID || a.form.sshHost.Get() != "dev.example.com" {
		t.Fatalf("switching sources left %+v / %q", a.form.editing, a.form.sshHost.Get())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshHost")); !ok {
		t.Fatalf("the SSH editor is not on screen: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("settings.addr")); ok {
		t.Fatal("the Hermes address field stayed after switching to an SSH source")
	}
}

// The local page follows discovery results and access changes without reopening
// settings.
func TestLocalServicesFollowDiscoveryAndAccess(t *testing.T) {
	a := settingsSourcesApp(t, settingsLocal)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	addr := "http://127.0.0.1:1234"
	a.discovery.results = []discovery.Result{{
		Endpoint: discovery.Endpoint{Kind: core.KindHermes, Addr: addr},
		State:    discovery.Reachable,
	}}
	a.refresh()
	tt.Frame()
	if !tt.HasText(addr) {
		t.Fatalf("the discovered endpoint never appeared: %v", tt.Texts())
	}
	enable := S("local.enable") + " · " + addr
	if err := tt.Click(enable); err != nil {
		t.Fatalf("enable discovered source: %v (texts %v)", err, tt.Texts())
	}
	tt.Frame()
	s := a.settings.Get()
	if len(s.Sources) != 1 || !s.Access[s.Sources[0].ID].Local || !s.Enabled(s.Sources[0].ID) {
		t.Fatalf("enabling did not save local access: %+v %+v", s.Sources, s.Access)
	}
	if !tt.HasText(S("local.enabled")) {
		t.Fatalf("the enabled source did not update on the page: %v", tt.Texts())
	}
}

// The relay page shows its listening address, a copyable token, and updates
// when the switch turns the server on.
func TestRelayPageShowsAddressTokenAndTargets(t *testing.T) {
	a := settingsSourcesApp(t, settingsLocal, core.Source{ID: "local-hermes", Kind: core.KindHermes, Name: "Hermes local", Addr: "http://127.0.0.1:9119"})
	a.setSettings(func(s *store.Settings) {
		s.RelayListen = "127.0.0.1:0"
	})
	a.showPreferences(settingsRelayPage)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	label := S("settings.relayServer")
	sw, ok := tt.AccessByRole(ui.RoleSwitch, label)
	if !ok {
		t.Fatalf("relay page has no %s switch: %v", label, tt.Texts())
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	if !a.settings.Get().RelayEnabled || a.relaySrv == nil || a.relayErr != nil {
		t.Fatalf("relay did not start: enabled=%v srv=%v err=%v", a.settings.Get().RelayEnabled, a.relaySrv, a.relayErr)
	}
	if !tt.HasText(S("settings.relayListening")) && !strings.Contains(strings.Join(tt.Texts(), " "), "127.0.0.1:0") {
		t.Fatalf("the listening address is not shown: %v", tt.Texts())
	}
	if !tt.HasText("local-hermes · hermes · http://127.0.0.1:9119") {
		t.Fatalf("the shared target is not listed: %v", tt.Texts())
	}
	if err := tt.Click(S("settings.relayCopyToken")); err != nil {
		t.Fatalf("copy relay token: %v", err)
	}
	tt.Frame()
	if a.relayToken == "" || tt.Clipboard() != a.relayToken {
		t.Fatalf("copied token %q, want %q", tt.Clipboard(), a.relayToken)
	}
}

func TestRemoteValidationRejectsUnsupportedTransportsAndKinds(t *testing.T) {
	if err := validateRemoteSource(core.Source{Kind: core.KindHerdrTUI, Addr: "/tmp/herdr.sock"}); err == nil {
		t.Error("a direct remote herdr source was accepted")
	}
	if err := validateRemoteSource(core.Source{Kind: core.KindHerdrTUI, Transport: "ssh", SSHHost: "dev"}); err != nil {
		t.Errorf("a remote SSH herdr source with the default socket was rejected: %v", err)
	}
	if err := validateRemoteSource(core.Source{Kind: core.KindHerdrTUI, Transport: "ssh", SSHHost: "dev", SSHRemoteAddr: "/run/herdr.sock"}); err != nil {
		t.Errorf("valid remote SSH herdr rejected: %v", err)
	}
	if err := validateRemoteSource(core.Source{Kind: core.KindCodex, Transport: "ssh", SSHHost: "dev"}); err == nil {
		t.Error("a remote history kind was accepted")
	}
	if err := validateRemoteSource(core.Source{Kind: core.KindHerdrCore, Transport: "relay-http", Addr: "https://relay.example.com"}); err != nil {
		t.Errorf("valid relay herdr-core rejected: %v", err)
	}
	if !validRelayListen("") || !validRelayListen("127.0.0.1:9443") || !validRelayListen("[::1]:9443") || validRelayListen("bad") || validRelayListen("127.0.0.1:99999") {
		t.Error("relay listen validation disagreed with host:port")
	}
}

// Choosing a remote connection transport first gates the type choices: direct
// allows Hermes only, while SSH and relay enable all three types and each type
// keeps its own per-type field.
func TestRemoteKindAndTransportUpdateFields(t *testing.T) {
	a := settingsSourcesApp(t, settingsRemote)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("remote.add")); err != nil {
		t.Fatalf("add remote source: %v", err)
	}
	tt.Frame()
	if a.form.transport.Get() != 0 || !a.kindSelected(core.KindHermes) || a.kindSelected(core.KindHerdrTUI) {
		t.Fatalf("new connection starts transport=%d kinds=%v, want direct Hermes only", a.form.transport.Get(), a.selectedKinds())
	}
	herdr, ok := tt.AccessByRole(ui.RoleCheckBox, "herdr")
	if !ok {
		t.Fatalf("remote source has no herdr type checkbox: %v", tt.Texts())
	}
	if !herdr.Disabled {
		t.Fatal("herdr type stayed enabled under a direct connection")
	}
	sshOpt, ok := tt.AccessByRole(ui.RoleRadio, "SSH")
	if !ok {
		t.Fatalf("no SSH transport option: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: sshOpt.Bounds.X + sshOpt.Bounds.W/2, Y: sshOpt.Bounds.Y + sshOpt.Bounds.H/2})
	tt.Frame()
	if a.form.transport.Get() != 1 || a.form.transport.Get() == 0 {
		t.Fatalf("transport = %d, want SSH", a.form.transport.Get())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshHost")); !ok {
		t.Fatalf("SSH fields did not appear: %v", tt.Texts())
	}
	herdr, ok = tt.AccessByRole(ui.RoleCheckBox, "herdr")
	if !ok || herdr.Disabled {
		t.Fatalf("herdr checkbox missing or still disabled over SSH: %+v", herdr)
	}
	tt.ClickAt(ui.Point{X: herdr.Bounds.X + herdr.Bounds.W/2, Y: herdr.Bounds.Y + herdr.Bounds.H/2})
	tt.Frame()
	if !a.kindSelected(core.KindHermes) || !a.kindSelected(core.KindHerdrTUI) {
		t.Fatalf("type choices = %v, want Hermes + herdr", a.selectedKinds())
	}
	relayOpt, ok := tt.AccessByRole(ui.RoleRadio, "Roost Relay")
	if !ok {
		for _, n := range tt.AccessAll() {
			if strings.Contains(n.Name, "Relay") {
				t.Logf("access %v %q %+v", n.Role, n.Name, n.Bounds)
			}
		}
		t.Fatalf("no Roost Relay option: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: relayOpt.Bounds.X + relayOpt.Bounds.W/2, Y: relayOpt.Bounds.Y + relayOpt.Bounds.H/2})
	tt.Frame()
	if a.form.transport.Get() != 2 {
		t.Fatalf("transport = %d, want relay", a.form.transport.Get())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("remote.relayAddr")); !ok {
		t.Fatalf("relay fields did not appear: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("remote.sshHost")); ok {
		t.Fatal("SSH fields stayed after choosing relay")
	}
	foundTargets := 0
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleTextField && strings.HasPrefix(n.Name, S("remote.relayTarget")) {
			foundTargets++
		}
	}
	if foundTargets != 2 {
		t.Fatalf("relay target fields = %d, want one per selected type: %v", foundTargets, tt.Texts())
	}
	// Switching to Direct cancels non-Hermes types and explains why.
	directOpt, ok := tt.AccessByRole(ui.RoleRadio, S("remote.transportDirect"))
	if !ok {
		t.Fatalf("no Direct option: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: directOpt.Bounds.X + directOpt.Bounds.W/2, Y: directOpt.Bounds.Y + directOpt.Bounds.H/2})
	tt.Frame()
	if a.form.transport.Get() != 0 || a.kindSelected(core.KindHerdrTUI) || !a.kindSelected(core.KindHermes) {
		t.Fatalf("direct left transport=%d kinds=%v, want Hermes only", a.form.transport.Get(), a.selectedKinds())
	}
	if !tt.HasText(S("remote.directHermesOnly")) || !tt.HasText(S("remote.directRemovedKinds")) {
		t.Fatalf("direct restriction explanation missing: %v", tt.Texts())
	}
}

// The built-in relay shares only local sources, gives every source its own
// target id, and keeps one legacy herdr alias per kind.
func TestRelayTargetsUseSourceIDsAndSkipRemoteSources(t *testing.T) {
	a := newTestNoSource(t)
	s := store.Settings{Sources: []core.Source{
		{ID: "h1", Kind: core.KindHermes, Addr: "http://127.0.0.1:9119"},
		{ID: "h2", Kind: core.KindHermes, Addr: "http://127.0.0.1:9120"},
		{ID: "t1", Kind: core.KindHerdrTUI, Addr: "/tmp/a.sock"},
		{ID: "t2", Kind: core.KindHerdrTUI, Addr: "/tmp/b.sock"},
		{ID: "remote", Kind: core.KindHermes, Remote: true, Addr: "https://remote.example"},
	}}
	targets := a.relayTargets(s)
	ids := map[string]bool{}
	for _, target := range targets {
		ids[target.ID] = true
	}
	for _, want := range []string{"h1", "h2", "t1", "t2", "herdr-tui"} {
		if !ids[want] {
			t.Errorf("relay targets %v lack %q", ids, want)
		}
	}
	if ids["remote"] {
		t.Error("a remote source was shared through the local relay")
	}
}

// The wide remote page offers one add action, at the bottom of the saved list,
// rather than one in each pane.
func TestRemotePageOffersOneAddAction(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sources []core.Source
	}{
		{"empty", nil},
		{"with saved", []core.Source{{ID: "cloud", Kind: core.KindHermes, Name: "Cloud", Remote: true, Addr: "https://fixture.invalid"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := settingsSourcesApp(t, settingsRemote, tc.sources...)
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			count := 0
			for _, node := range tt.AccessAll() {
				if node.Role == ui.RoleButton && node.Name == S("remote.add") {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("remote page has %d %q actions, want one: %v", count, S("remote.add"), tt.Texts())
			}
		})
	}
}
