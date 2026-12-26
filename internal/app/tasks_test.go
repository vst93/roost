package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// The environment list is the Relay connections already configured: no probe,
// no network, and nothing that is not an http(s) Relay source.
func TestTaskEnvsFromRelaySources(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{
			{ID: "relay", Kind: core.KindHermes, Name: "Build box", Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:9443/"},
			{ID: "ssh", Kind: core.KindHerdrTUI, Name: "Over ssh", Remote: true, Transport: "ssh", SSHHost: "example.invalid"},
			{ID: "plain", Kind: core.KindHermes, Addr: "https://tasks.example.test"},
			{ID: "relay-noaddr", Kind: core.KindHermes, Remote: true, Transport: "relay-http"},
		}
	})
	a.rememberSecret("relay", "token", "s3cret")
	envs := a.taskEnvs()
	if len(envs) != 1 {
		t.Fatalf("envs = %+v, want only the relay-http source", envs)
	}
	e := envs[0]
	if e.Source != "relay" || e.Name != "Build box" || e.Base != "http://127.0.0.1:9443" || e.Token != "s3cret" {
		t.Fatalf("env = %+v", e)
	}
	a.closeTasks()
}

// Opening the panel with no environment configured shows the empty state
// rather than starting a request.
func TestTasksViewOpensEmptyWithoutAnEnvironment(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.openTasks()
	if a.tasks == nil || !a.tasks.open {
		t.Fatal("tasks panel did not open")
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.noEnv")) {
		t.Fatalf("empty state missing; texts = %q", tt.Texts())
	}
	a.closeTasks()
	if a.tasks.open {
		t.Fatal("tasks panel did not close")
	}
	// With an environment configured the panel names it and asks for a space;
	// an unreachable address reports the error instead of panicking.
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Build box", Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:1"}}
	})
	a.openTasks()
	if a.tasks.env != "relay" {
		t.Fatalf("env = %q, want the first relay source", a.tasks.env)
	}
	tt = ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.title")) || !tt.HasText("Build box") {
		t.Fatalf("panel missing its title or environment chip; texts = %q", tt.Texts())
	}
	a.closeTasks()
}
