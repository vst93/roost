package app

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

func commandNames(list []core.Command) []string {
	out := make([]string, 0, len(list))
	for _, cmd := range list {
		out = append(out, cmd.Name)
	}
	return out
}

func commandByName(list []core.Command, name string) (core.Command, bool) {
	for _, cmd := range list {
		if strings.EqualFold(cmd.Name, name) {
			return cmd, true
		}
	}
	return core.Command{}, false
}

func containsCommand(list []core.Command, name string) bool {
	_, ok := commandByName(list, name)
	return ok
}

// Each agent offers its own vocabulary rather than one shared list.
func TestCuratedCatalogsFollowTheAgent(t *testing.T) {
	pi := curatedCommands("pi", 0)
	for _, want := range []string{"thinking", "settings", "scoped-models", "tree", "compact"} {
		if !containsCommand(pi, want) {
			t.Errorf("pi catalog lacks /%s: %v", want, commandNames(pi))
		}
	}
	if containsCommand(pi, "permissions") || containsCommand(pi, "config") {
		t.Errorf("pi catalog carries another agent's commands: %v", commandNames(pi))
	}
	model, ok := commandByName(pi, "model")
	if !ok || model.Mode != core.CommandModeTerminal || model.Origin != core.CommandOriginAgent {
		t.Errorf("pi /model = %+v, want an agent terminal command", model)
	}

	codex := curatedCommands("codex", 0)
	for _, want := range []string{"permissions", "review", "status", "subagents", "goal"} {
		if !containsCommand(codex, want) {
			t.Errorf("codex catalog lacks /%s: %v", want, commandNames(codex))
		}
	}
	if containsCommand(codex, "thinking") || containsCommand(codex, "settings") {
		t.Errorf("codex catalog carries Pi-only commands: %v", commandNames(codex))
	}
	permissions, ok := commandByName(codex, "permissions")
	if !ok || permissions.Mode != core.CommandModeTerminal {
		t.Errorf("codex /permissions = %+v, want terminal mode", permissions)
	}
	compact, _ := commandByName(codex, "compact")
	if compact.Mode != core.CommandModeCompose {
		t.Errorf("codex /compact mode = %q, want compose", compact.Mode)
	}

	claude := curatedCommands("claude", 0)
	if !containsCommand(claude, "config") || !containsCommand(claude, "compact") {
		t.Errorf("claude catalog incomplete: %v", commandNames(claude))
	}
	if containsCommand(claude, "fork") || containsCommand(claude, "thinking") {
		t.Errorf("claude catalog carries other agents' commands: %v", commandNames(claude))
	}
	if cmd, ok := commandByName(claude, "config"); !ok || cmd.Mode != core.CommandModeTerminal {
		t.Errorf("claude /config = %+v, want terminal mode", cmd)
	}
}

// What the runtime reports is the agent's catalog; the curated rows only fill
// prose, aliases and modes, and never add a command the agent did not report.
func TestReportedCommandsAreAuthoritativeAndInheritModes(t *testing.T) {
	reported := []core.Command{
		{Name: "compact"},
		{Name: "permissions", Description: "Choose what Codex may do"},
		{Name: "team-skill", Kind: "skill", Description: "A skill"},
	}
	got := agentCommandsFromReported("codex", reported)
	want := []string{"compact", "permissions", "team-skill"}
	if strings.Join(commandNames(got), ",") != strings.Join(want, ",") {
		t.Fatalf("reported catalog = %v, want %v", commandNames(got), want)
	}
	if containsCommand(got, "fork") || containsCommand(got, "status") {
		t.Errorf("curated commands the agent did not report leaked in: %v", commandNames(got))
	}
	compact, _ := commandByName(got, "compact")
	if compact.Description == "" || !strings.Contains(compact.Description, "Summarize") {
		t.Errorf("reported /compact did not inherit the curated description: %q", compact.Description)
	}
	if len(compact.Aliases) == 0 || compact.Aliases[0] != "compress" {
		t.Errorf("reported /compact did not inherit aliases: %v", compact.Aliases)
	}
	if compact.Mode != core.CommandModeCompose || compact.Origin != core.CommandOriginAgent {
		t.Errorf("reported /compact = %+v", compact)
	}
	permissions, _ := commandByName(got, "permissions")
	if permissions.Description != "Choose what Codex may do" {
		t.Errorf("reported description did not win: %q", permissions.Description)
	}
	if permissions.Mode != core.CommandModeTerminal {
		t.Errorf("reported /permissions mode = %q, want terminal", permissions.Mode)
	}
	skill, _ := commandByName(got, "team-skill")
	if skill.Origin != core.CommandOriginSkill {
		t.Errorf("skill origin = %q, want skill", skill.Origin)
	}
}

// catalogFixture is a session whose runtime reports a fixed catalog and accepts
// typed commands, without advertising a model or reasoning manager.
type catalogFixture struct {
	testFixture
	mu      sync.Mutex
	session core.Session
	runs    []string
}

func (f *catalogFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend
}

func (f *catalogFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{f.session}, nil
}

func (f *catalogFixture) RunCommand(_ context.Context, _ core.Session, name, arg string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, "/"+name+" "+arg)
	return "", nil
}

func (f *catalogFixture) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.runs...)
}

func catalogApp(t *testing.T, f *catalogFixture) (*App, core.SessionKey) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	a.client.Add(t.Context(), core.Source{ID: "cat", Kind: core.KindHermes, Name: "Catalog"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "cat", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "cat", ID: f.session.ID}
	a.open(k)
	waitLoad(t, a)
	return a, k
}

// A terminal-mode command runs through the runtime and leaves the composer
// empty; a compose-mode command goes on to travel the prompt path.
func TestTerminalCommandsRunThroughTheRuntime(t *testing.T) {
	f := &catalogFixture{session: core.Session{
		ID: "one", Source: "cat", Title: "Chat", Status: core.StatusIdle, Writable: true,
		Agent: "codex", Runtime: "tui",
		CommandDetails: []core.Command{
			{Name: "permissions"},
			{Name: "compact"},
		},
	}}
	a, k := catalogApp(t, f)
	catalog := a.commandCatalog(k)
	permissions, ok := commandByName(catalog, "permissions")
	if !ok || permissions.Mode != core.CommandModeTerminal {
		t.Fatalf("reported /permissions did not inherit terminal mode: %+v", permissions)
	}

	a.composer.Set("/permissions")
	if !a.submitCommand("/permissions") {
		t.Fatal("terminal command was not handled by the window")
	}
	waitForApp(t, a, func() bool { return len(f.commands()) == 1 && a.composer.Get() == "" })
	if got := f.commands(); len(got) != 1 || got[0] != "/permissions " {
		t.Fatalf("ran %v, want /permissions", got)
	}

	// A compose-mode command typed in a TUI-backed session runs through the
	// agent's command entry too, so its TUI output is on screen instead of
	// vanishing into an undrawn pane.
	a.composer.Set("/compact")
	if !a.submitCommand("/compact") {
		t.Fatal("compose-mode TUI command was not handled by the window")
	}
	waitForApp(t, a, func() bool { return len(f.commands()) == 2 && a.composer.Get() == "" })
	if got := f.commands(); got[1] != "/compact " {
		t.Fatalf("ran %v, want /compact as the second command", got)
	}

	// Choosing the row from the menu does the same thing as typing it.
	a.composer.Set("/per")
	a.applyCommand(k, permissions)
	waitForApp(t, a, func() bool { return len(f.commands()) == 3 })
	if a.composer.Get() != "" {
		t.Errorf("composer kept %q after choosing a terminal command", a.composer.Get())
	}

	// A compose command chosen from the menu only fills the composer.
	compact, _ := commandByName(catalog, "compact")
	a.applyCommand(k, compact)
	if a.composer.Get() != "/compact " {
		t.Errorf("compose command filled %q, want /compact ", a.composer.Get())
	}
}

// Host commands lead the catalog and replace an agent row of the same name.
func TestHostCommandsLeadAndReplaceAgentRows(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Chat", Status: core.StatusIdle, Writable: true,
			Agent:          "claude",
			CommandDetails: []core.Command{{Name: "model"}, {Name: "compact"}},
		},
		models: []core.ModelOption{{ID: "model-a", Name: "Model A", Provider: "acme", Current: true}},
	}
	a, k, _ := mediaApp(t, f)
	catalog := a.commandCatalog(k)
	if len(catalog) < 2 || catalog[0].Name != "model" || catalog[1].Name != "thinking" {
		t.Fatalf("host commands do not lead the catalog: %v", commandNames(catalog))
	}
	if catalog[0].Origin != core.CommandOriginHost || catalog[0].Mode != core.CommandModePicker {
		t.Errorf("host /model = %+v", catalog[0])
	}
	if catalog[1].Origin != core.CommandOriginHost || catalog[1].Mode != core.CommandModePicker {
		t.Errorf("host /thinking = %+v", catalog[1])
	}
	models := 0
	for _, cmd := range catalog {
		if cmd.Name == "model" {
			models++
		}
	}
	if models != 1 {
		t.Errorf("catalog has %d /model rows, want the host row alone", models)
	}
	compact, ok := commandByName(catalog, "compact")
	if !ok || compact.Origin != core.CommandOriginAgent || compact.Mode != core.CommandModeCompose {
		t.Errorf("agent /compact = %+v", compact)
	}
}

func TestModelAndThinkingCommandsOpenTheRoutePicker(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{ID: "one", Source: "media", Title: "Chat", Status: core.StatusIdle, Writable: true},
		models:  []core.ModelOption{{ID: "model-a", Name: "Model A", Current: true}},
		efforts: []core.EffortOption{{ID: "high", Level: "high", Current: true}},
	}
	a, _, _ := mediaApp(t, f)
	a.composer.Set("/model")
	if !a.submitCommand("/model") {
		t.Fatal("/model was not handled")
	}
	if !a.routeOpen.Peek() {
		t.Fatal("/model did not open the model and reasoning picker")
	}
	if a.composer.Get() != "" {
		t.Errorf("composer kept %q after /model", a.composer.Get())
	}

	a.routeOpen.Set(false)
	a.composer.Set("/thinking high")
	if !a.submitCommand("/thinking high") {
		t.Fatal("/thinking high was not handled")
	}
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.effortSet == "high"
	})
}

// A provider section is a Pi/DSH/Hermes capability: Codex stays a flat list
// with no provider dimension.
func TestProviderGroupsOnlyWhereTheAgentSwitchesThem(t *testing.T) {
	options := []core.ModelOption{
		{ID: "a", Name: "Model A", Provider: "acme", Current: true},
		{ID: "b", Name: "Model B", Provider: "beta"},
	}
	if got := modelProviders(options, true); len(got) != 2 || got[0] != "acme" || got[1] != "beta" {
		t.Fatalf("providers = %v, want [acme beta]", got)
	}
	if got := modelProviders(options, false); got != nil {
		t.Errorf("flat picker offered providers: %v", got)
	}
	if got := defaultProviderFilter(options, []string{"acme", "beta"}); got != "acme" {
		t.Errorf("default provider = %q, want the current model's acme", got)
	}
	beta := modelPickerEntries(options, true, "beta")
	if len(beta) != 1 || beta[0].Label != "Model B · beta" || beta[0].Name != "Model B" {
		t.Fatalf("beta entries = %+v", beta)
	}
	flat := modelPickerEntries(options, false, "")
	if len(flat) != 2 {
		t.Fatalf("flat entries = %+v", flat)
	}
	for _, entry := range flat {
		if strings.Contains(entry.Label, "acme") || strings.Contains(entry.Label, "beta") ||
			strings.Contains(entry.Sub, "acme") || strings.Contains(entry.Sub, "beta") {
			t.Errorf("flat row leaks provider: %+v", entry)
		}
	}
	if flat[1].Label != "Model B" {
		t.Errorf("flat row label = %q, want Model B", flat[1].Label)
	}
}

func TestModelPickerRendersProvidersForPiAndHidesThemForCodex(t *testing.T) {
	modelList := []core.ModelOption{
		{ID: "model-a", Name: "Model A", Provider: "acme", Current: true},
		{ID: "model-b", Name: "Model B", Provider: "beta"},
	}
	for _, tc := range []struct {
		agent       string
		seeProvider bool
		click       string
	}{
		{"pi", true, "Model B · beta"},
		{"codex", false, "Model B"},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			f := &mediaFixture{
				session: core.Session{
					ID: "one", Source: "media", Title: "Models", Status: core.StatusIdle,
					Model: "model-a", Agent: tc.agent, Writable: true,
				},
				models: modelList,
			}
			a, _, tt := mediaApp(t, f)
			a.openRoutePicker()
			for i := 0; i < 40 && !tt.HasText("Model A"); i++ {
				waitTickOf(a)
				tt.Frame()
			}
			if !tt.HasText("Model A") {
				t.Fatalf("model picker did not load: %v", tt.Texts())
			}
			if got := tt.HasText("beta"); got != tc.seeProvider {
				t.Errorf("provider chip visible = %v, want %v (%v)", got, tc.seeProvider, tt.Texts())
			}
			if tc.seeProvider {
				if err := tt.Click("beta"); err != nil {
					t.Fatalf("click provider chip: %v", err)
				}
				tt.Frame()
				for i := 0; i < 20 && !tt.HasText("Model B"); i++ {
					waitTickOf(a)
					tt.Frame()
				}
			}
			if err := tt.Click(tc.click); err != nil {
				t.Fatalf("click model row %q: %v", tc.click, err)
			}
			waitForApp(t, a, func() bool {
				f.mu.Lock()
				defer f.mu.Unlock()
				return f.modelSet == "model-b"
			})
		})
	}
}

func TestEffortPickerChangesTheSessionsReasoningDepth(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{ID: "one", Source: "media", Title: "Depth", Status: core.StatusIdle, Writable: true, Model: "model-a", ThinkingEffort: "low"},
		efforts: []core.EffortOption{
			{ID: "low", Level: "low", Current: true},
			{ID: "high", Level: "high"},
		},
	}
	a, _, tt := mediaApp(t, f)
	a.openRoutePicker()
	for i := 0; i < 40 && !tt.HasText("high"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("high") {
		t.Fatalf("effort picker did not load: %v", tt.Texts())
	}
	if err := tt.Click("high"); err != nil {
		t.Fatalf("click effort row: %v", err)
	}
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.effortSet == "high"
	})
}

// A model/effort manager interface narrows per session: the same App answers
// false for a session the adapter says it cannot manage.
type selectiveModelFixture struct {
	mediaFixture
	supported bool
}

func (f *selectiveModelFixture) SupportsModels(core.Session) bool  { return f.supported }
func (f *selectiveModelFixture) SupportsEfforts(core.Session) bool { return f.supported }

func TestSupportsSessionNarrowsModelAndEffortManagers(t *testing.T) {
	for _, supported := range []bool{true, false} {
		f := &selectiveModelFixture{
			mediaFixture: mediaFixture{
				session: core.Session{ID: "one", Source: "media", Title: "Chat", Status: core.StatusIdle, Writable: true},
				models:  []core.ModelOption{{ID: "model-a", Name: "Model A"}},
				efforts: []core.EffortOption{{ID: "high", Level: "high"}},
			},
			supported: supported,
		}
		a := newTestNoSource(t)
		t.Cleanup(a.client.Close)
		a.client.Add(t.Context(), core.Source{ID: "media", Kind: core.KindHermes, Name: "Media"}, func(core.Source) (adapter.Adapter, error) {
			return f, nil
		})
		waitConnState(t, a, "media", client.StateConnected)
		waitSessions(t, a)
		k := core.SessionKey{Source: "media", ID: "one"}
		a.open(k)
		waitLoad(t, a)
		if got := a.modelManager(k); got != supported {
			t.Errorf("modelManager = %v, want %v", got, supported)
		}
		if got := a.effortManager(k); got != supported {
			t.Errorf("effortManager = %v, want %v", got, supported)
		}
		if !supported {
			if cmd, ok := commandByName(a.commandCatalog(k), "model"); ok && cmd.Origin == core.CommandOriginHost {
				t.Errorf("unsupported session still offered the host model picker: %+v", cmd)
			}
		}
	}
}

func TestSlashMenuGroupsHostAndAgentCommandsWithModeBadges(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Menu", Status: core.StatusIdle,
			Agent: "pi", Runtime: "tui", Writable: true, Model: "m",
		},
		models: []core.ModelOption{{ID: "m", Name: "M", Current: true}},
	}
	_, _, tt := mediaApp(t, f)
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing")
	}
	tt.ClickAt(ui.Point{X: editor.Bounds.X + 8, Y: editor.Bounds.Y + editor.Bounds.H/2})
	tt.Type("/")
	tt.Frame()
	for _, want := range []string{S("command.group.host"), S("command.group.agent"), "/settings", "/model"} {
		if !tt.HasText(want) {
			t.Fatalf("slash menu lacks %q: %v", want, tt.Texts())
		}
	}
	if !tt.HasText(S("command.mode.terminal")) {
		t.Errorf("terminal-mode badge missing from rows: %v", tt.Texts())
	}
	if tt.HasText("/permissions") || tt.HasText("/config") {
		t.Errorf("Pi menu carries another agent's commands: %v", tt.Texts())
	}
}

// A Hermes catalog command runs through the runtime's command entry and stays
// in the window; it is not left as composer text.
func TestHermesCatalogCommandsRunThroughTheRuntime(t *testing.T) {
	f := &catalogFixture{session: core.Session{
		ID: "one", Source: "cat", Title: "Hermes", Status: core.StatusIdle, Writable: true,
		Agent: "hermes",
	}}
	a, k := catalogApp(t, f)
	compact, ok := commandByName(a.commandCatalog(k), "compact")
	if !ok || compact.Mode != core.CommandModeRun {
		t.Fatalf("hermes /compact = %+v, want run mode", compact)
	}
	a.composer.Set("/compact")
	if !a.submitCommand("/compact") {
		t.Fatal("hermes command was not handled by the window")
	}
	waitForApp(t, a, func() bool { return len(f.commands()) == 1 && a.composer.Get() == "" })
	if got := f.commands(); len(got) != 1 || got[0] != "/compact " {
		t.Fatalf("ran %v, want /compact", got)
	}
}

// The model and reasoning card opens even before a session has reported a
// model, so /model and /thinking never look dead.
func TestRoutePickerOpensWithoutReportedModel(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{ID: "one", Source: "media", Title: "Fresh", Status: core.StatusIdle, Writable: true},
		models:  []core.ModelOption{{ID: "model-a", Name: "Model A", Current: true}},
	}
	a, _, tt := mediaApp(t, f)
	if !a.submitCommand("/model") {
		t.Fatal("/model was not handled")
	}
	for i := 0; i < 40 && !tt.HasText(S("composer.routeEmpty")); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText(S("composer.routeEmpty")) {
		t.Fatalf("model and reasoning card did not open: %v", tt.Texts())
	}
}

// The route picker composes models and reasoning depth side by side on desktop
// and stacks them only when the window leaves no room for two panes.
func TestRoutePickerIsTwoPaneOnDesktopAndStacksWhenNarrow(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Picker", Status: core.StatusIdle,
			Model: "model-a", Provider: "acme", Writable: true,
		},
		models:  []core.ModelOption{{ID: "model-a", Name: "Model A", Provider: "acme", Current: true}},
		efforts: []core.EffortOption{{ID: "low", Level: "low", Current: true}, {ID: "high", Level: "high"}},
	}
	a, _, tt := mediaApp(t, f)
	a.openRoutePicker()
	for i := 0; i < 40 && !(tt.HasText("Model A") && tt.HasText("high")); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	models, ok := tt.Find(S("composer.models"))
	if !ok {
		t.Fatalf("models pane title missing: %v", tt.Texts())
	}
	efforts, ok := tt.Find(S("composer.efforts"))
	if !ok {
		t.Fatalf("efforts pane title missing: %v", tt.Texts())
	}
	if models.Y != efforts.Y || efforts.X <= models.X+models.W {
		t.Errorf("desktop route picker is not two panes: models=%+v efforts=%+v", models, efforts)
	}
	if !tt.HasText("low") || !tt.HasText("high") {
		t.Errorf("reasoning depths missing: %v", tt.Texts())
	}

	compact := ui.NewTester(a.View, 390, 844)
	compact.Frame()
	compact.Frame()
	models, ok = compact.Find(S("composer.models"))
	if !ok {
		t.Fatalf("narrow models pane title missing: %v", compact.Texts())
	}
	efforts, ok = compact.Find(S("composer.efforts"))
	if !ok {
		t.Fatalf("narrow efforts pane title missing: %v", compact.Texts())
	}
	if efforts.Y <= models.Y {
		t.Errorf("narrow route picker did not stack: models=%+v efforts=%+v", models, efforts)
	}
}
