package app

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
)

func TestRelayTargetForDiscoversAndFallsBack(t *testing.T) {
	srv := relay.NewServer(relay.Config{Token: "secret-token", Targets: []relay.Target{
		{ID: "box-tui", Kind: "herdr-tui", Addr: "/tmp/herdr.sock"},
		{ID: "box-hermes", Kind: "hermes", Addr: "http://127.0.0.1:9119"},
	}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	a := newTestNoSource(t)
	defer a.Close()
	a.secrets = &testKeys{data: map[string]string{"src/token": "secret-token"}}
	src := core.Source{ID: "src", Kind: core.KindHerdrTUI, Remote: true, Transport: "relay-http", Addr: ts.URL}
	if got := a.relayTargetFor(src, "herdr-tui"); got != "box-tui" {
		t.Fatalf("discovered target = %q, want box-tui", got)
	}
	if got := a.relayBaseURL(src); got != ts.URL+"/v1/hermes-target/box-hermes" {
		t.Fatalf("relayBaseURL = %q", got)
	}
	explicit := src
	explicit.RelayTarget = "pinned"
	if got := a.relayTargetFor(explicit, "herdr-tui"); got != "pinned" {
		t.Fatalf("explicit target = %q, want pinned", got)
	}
	if got := a.relayBaseURL(explicit); got != ts.URL+"/v1/hermes-target/pinned" {
		t.Fatalf("explicit relayBaseURL = %q", got)
	}
}

func TestRelayTargetForFallsBackToKindWhenUnreachable(t *testing.T) {
	a := newTestNoSource(t)
	defer a.Close()
	src := core.Source{ID: "src", Kind: core.KindHerdrTUI, Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:1"}
	if got := a.relayTargetFor(src, "herdr-tui"); got != "herdr-tui" {
		t.Fatalf("fallback target = %q, want herdr-tui", got)
	}
	if got := a.relayBaseURL(src); got != "http://127.0.0.1:1/v1/hermes" {
		t.Fatalf("fallback relayBaseURL = %q", got)
	}
}

func TestRelayFormOmitsTargetField(t *testing.T) {
	a := settingsSourcesApp(t, settingsRemote)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("remote.add")); err != nil {
		t.Fatalf("add remote source: %v", err)
	}
	tt.Frame()
	herdr, ok := tt.AccessByRole(ui.RoleCheckBox, "herdr")
	if !ok {
		t.Fatalf("no herdr checkbox: %v", tt.Texts())
	}
	sshOpt, ok := tt.AccessByRole(ui.RoleRadio, "SSH")
	if !ok {
		t.Fatalf("no SSH option: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: sshOpt.Bounds.X + sshOpt.Bounds.W/2, Y: sshOpt.Bounds.Y + sshOpt.Bounds.H/2})
	tt.Frame()
	herdr, ok = tt.AccessByRole(ui.RoleCheckBox, "herdr")
	if !ok {
		t.Fatalf("no herdr checkbox after SSH: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: herdr.Bounds.X + herdr.Bounds.W/2, Y: herdr.Bounds.Y + herdr.Bounds.H/2})
	tt.Frame()
	relayOpt, ok := tt.AccessByRole(ui.RoleRadio, "Roost Relay")
	if !ok {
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
	for _, n := range tt.AccessAll() {
		if strings.Contains(n.Name, "Relay target ID") || strings.Contains(n.Name, "Relay 目标 ID") || strings.HasPrefix(n.Name, "remote.relayTarget") {
			t.Fatalf("relay target field is still in the form: %v", tt.Texts())
		}
	}
	if tt.HasText("Relay target ID") || tt.HasText("Relay 目标 ID") {
		t.Fatalf("relay target label is still shown: %v", tt.Texts())
	}
}
