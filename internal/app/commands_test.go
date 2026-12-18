package app

import (
	"context"
	"fmt"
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
	if !a.routeOpen.Peek() || a.routePickerStageNow() != routePickerEdit {
		t.Fatalf("/model did not open the model editor: open=%v stage=%v", a.routeOpen.Peek(), a.routePickerStageNow())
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
			a.openRoutePicker(routePickerEdit)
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
	a.openRoutePicker(routePickerEdit)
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
	for i := 0; i < 40 && !tt.HasText("Model A"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("Model A") || !tt.HasText(S("composer.models")) {
		t.Fatalf("model editor did not open: %v", tt.Texts())
	}
}

// The card opens on a view-only summary (two tiles side by side on desktop,
// stacked on a narrow window). Either tile expands one shared editor holding
// models and reasoning depth together; choosing a value updates in place and
// the back arrow returns to the summary already showing the new route.
func TestRoutePickerSummaryAndEditorsFlow(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Picker", Status: core.StatusIdle,
			Model: "model-a", Provider: "acme", ThinkingEffort: "low", Writable: true,
		},
		models: []core.ModelOption{
			{ID: "model-a", Name: "Model A", Provider: "acme", Current: true},
			{ID: "model-b", Name: "Model B", Provider: "acme"},
		},
		efforts: []core.EffortOption{{ID: "low", Level: "low", Current: true}, {ID: "high", Level: "high"}},
	}
	a, k, tt := mediaApp(t, f)
	a.openRoutePicker()
	tt.Frame()
	modelTile, ok := tt.AccessByRole(ui.RoleButton, S("composer.model")+": model-a")
	if !ok {
		t.Fatalf("model tile missing: %v", tt.Texts())
	}
	effortTile, ok := tt.AccessByRole(ui.RoleButton, S("composer.efforts")+": low")
	if !ok {
		t.Fatalf("effort tile missing: %v", tt.Texts())
	}
	if modelTile.Bounds.Y != effortTile.Bounds.Y || effortTile.Bounds.X <= modelTile.Bounds.X+modelTile.Bounds.W {
		t.Errorf("desktop summary tiles are not side by side: model=%+v effort=%+v", modelTile.Bounds, effortTile.Bounds)
	}
	if tt.HasText("Model B") || tt.HasText("high") {
		t.Errorf("summary leaked editor rows: %v", tt.Texts())
	}

	// Either tile opens the same combined editor on one page.
	if err := tt.Click(S("composer.model") + ": model-a"); err != nil {
		t.Fatalf("click model tile: %v", err)
	}
	tt.Frame()
	for i := 0; i < 20 && !(tt.HasText("Model B") && tt.HasText("high")); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if a.routePickerStageNow() != routePickerEdit {
		t.Fatalf("stage = %v, want edit", a.routePickerStageNow())
	}
	if !tt.HasText("Model B") || !tt.HasText("high") || !tt.HasText(S("composer.modelSearch")) {
		t.Fatalf("combined editor did not show models, depth and search: %v", tt.Texts())
	}
	if !tt.HasText(S("composer.models")) || !tt.HasText(S("composer.efforts")) {
		t.Fatalf("combined editor lacks a section title: %v", tt.Texts())
	}

	// Back folds to the summary without changing anything.
	if err := tt.Click(S("composer.routeBack")); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	if a.routePickerStageNow() != routePickerView {
		t.Fatalf("stage after back = %v, want summary", a.routePickerStageNow())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.model")+": model-a"); !ok {
		t.Fatalf("summary did not return: %v", tt.Texts())
	}

	// Choosing a model updates the session and stays in the editor so a depth
	// can be chosen on the same page.
	if err := tt.Click(S("composer.model") + ": model-a"); err != nil {
		t.Fatalf("click model tile again: %v", err)
	}
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("Model B"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if err := tt.Click("Model B"); err != nil {
		t.Fatalf("click Model B: %v", err)
	}
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.modelSet == "model-b"
	})
	tt.Frame()
	if a.routePickerStageNow() != routePickerEdit {
		t.Errorf("stage after choosing model = %v, want to stay in the editor", a.routePickerStageNow())
	}
	if s, _ := a.client.Session(k); s.Model != "model-b" {
		t.Errorf("session model = %q, want model-b", s.Model)
	}
	// Choosing a depth on the same page does not require leaving it either.
	if err := tt.Click("high"); err != nil {
		t.Fatalf("click high: %v", err)
	}
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.effortSet == "high"
	})
	tt.Frame()
	if a.routePickerStageNow() != routePickerEdit {
		t.Errorf("stage after choosing depth = %v, want to stay in the editor", a.routePickerStageNow())
	}
	if err := tt.Click(S("composer.routeBack")); err != nil {
		t.Fatalf("click back after choices: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.model")+": model-b"); !ok {
		t.Errorf("summary did not show the new model: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.efforts")+": high"); !ok {
		t.Errorf("summary did not show the new depth: %v", tt.Texts())
	}

	// On a narrow window the same summary stacks.
	compact := ui.NewTester(a.View, 390, 844)
	compact.Frame()
	compact.Frame()
	modelTile, ok = compact.AccessByRole(ui.RoleButton, S("composer.model")+": model-b")
	if !ok {
		t.Fatalf("narrow model tile missing: %v", compact.Texts())
	}
	effortTile, ok = compact.AccessByRole(ui.RoleButton, S("composer.efforts")+": high")
	if !ok {
		t.Fatalf("narrow effort tile missing: %v", compact.Texts())
	}
	if effortTile.Bounds.Y <= modelTile.Bounds.Y {
		t.Errorf("narrow summary did not stack: model=%+v effort=%+v", modelTile.Bounds, effortTile.Bounds)
	}
}

// terminalMediaFixture is a model/effort manager whose connection also claims a
// terminal, so a switch that wrongly jumped to the terminal view would show it.
type terminalMediaFixture struct{ *mediaFixture }

func (f *terminalMediaFixture) Caps() core.Cap { return f.mediaFixture.Caps() | core.CapTerminal }

func routeTrigger(t *testing.T, tt *ui.Tester) ui.AccessInfo {
	t.Helper()
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("composer.route")+": ") {
			return n
		}
	}
	t.Fatalf("route trigger missing: %v", tt.Texts())
	return ui.AccessInfo{}
}

func clickNode(tt *ui.Tester, n ui.AccessInfo) {
	tt.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
}

// Switching the model or depth stays in chat, updates the card and the footer
// at once, and reopening the card still shows the chosen values.
func TestRouteChoicesStayInChatAndReopenWithTheNewValues(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Live", Status: core.StatusIdle,
			Model: "model-a", Provider: "acme", ThinkingEffort: "low", Writable: true,
		},
		models: []core.ModelOption{
			{ID: "model-a", Name: "Model A", Provider: "acme", Current: true},
			{ID: "model-b", Name: "Model B", Provider: "acme"},
		},
		efforts: []core.EffortOption{{ID: "low", Level: "low", Current: true}, {ID: "high", Level: "high"}},
	}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "media", Kind: core.KindHermes, Name: "Media"}, func(core.Source) (adapter.Adapter, error) {
		return &terminalMediaFixture{mediaFixture: f}, nil
	})
	waitConnState(t, a, "media", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "media", ID: "one"}
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()

	// Open summary → editor → choose Model B; stay in the editor.
	clickNode(tt, routeTrigger(t, tt))
	tt.Frame()
	if err := tt.Click(S("composer.model") + ": model-a"); err != nil {
		t.Fatalf("click model tile: %v", err)
	}
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("Model B"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if err := tt.Click("Model B"); err != nil {
		t.Fatalf("click Model B: %v", err)
	}
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.modelSet == "model-b"
	})
	tt.Frame()
	if a.termOpen.Peek() {
		t.Error("switching the model jumped to the terminal")
	}
	if s, _ := a.client.Session(k); s.Model != "model-b" {
		t.Errorf("session model = %q, want model-b", s.Model)
	}

	// Back to the summary: the new model is already on the tile.
	if err := tt.Click(S("composer.routeBack")); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.model")+": model-b"); !ok {
		t.Fatalf("summary did not show the new model: %v", tt.Texts())
	}

	// Close the card and reopen it: the new model is still there.
	clickNode(tt, routeTrigger(t, tt))
	tt.Frame()
	if a.routeOpen.Peek() {
		t.Fatal("route card did not close")
	}
	clickNode(tt, routeTrigger(t, tt))
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.model")+": model-b"); !ok {
		t.Fatalf("reopened card lost the new model: %v", tt.Texts())
	}

	// Depth tile → choose high on the same page; it also stays in chat.
	if err := tt.Click(S("composer.efforts") + ": low"); err != nil {
		t.Fatalf("click depth tile: %v", err)
	}
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("high"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if err := tt.Click("high"); err != nil {
		t.Fatalf("click high: %v", err)
	}
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.effortSet == "high"
	})
	tt.Frame()
	if a.termOpen.Peek() {
		t.Error("switching the reasoning depth jumped to the terminal")
	}
	if s, _ := a.client.Session(k); s.ThinkingEffort != "high" {
		t.Errorf("session depth = %q, want high", s.ThinkingEffort)
	}
	if err := tt.Click(S("composer.routeBack")); err != nil {
		t.Fatalf("click back after depth: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.efforts")+": high"); !ok {
		t.Fatalf("summary did not show the new depth: %v", tt.Texts())
	}

	// Close and reopen again: depth is still high, and the editor marks it.
	clickNode(tt, routeTrigger(t, tt))
	tt.Frame()
	clickNode(tt, routeTrigger(t, tt))
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.efforts")+": high"); !ok {
		t.Fatalf("reopened card lost the new depth: %v", tt.Texts())
	}
	if err := tt.Click(S("composer.efforts") + ": high"); err != nil {
		t.Fatalf("click depth tile: %v", err)
	}
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("high"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	for _, opt := range a.effortCache[k].options {
		if opt.Level == "high" && !opt.Current {
			t.Error("reopened editor does not mark high as current")
		}
		if opt.Level == "low" && opt.Current {
			t.Error("reopened editor still marks low as current")
		}
	}
	if label := routeTrigger(t, tt).Name; !strings.Contains(label, "model-b") || !strings.Contains(label, "high") {
		t.Errorf("footer route summary stale: %q", label)
	}
}

// The model editor is searchable: a query narrows the list (across providers
// when searching), the provider row returns when it clears, and the All chip
// browses every provider.
func TestModelEditorSearchAndProviderScope(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{
			ID: "one", Source: "media", Title: "Search", Status: core.StatusIdle,
			Model: "model-a", Provider: "acme", Writable: true,
		},
		models: []core.ModelOption{
			{ID: "model-a", Name: "Model A", Provider: "acme", Current: true},
			{ID: "model-c", Name: "Model C", Provider: "acme"},
			{ID: "model-b", Name: "Model B", Provider: "beta"},
			{ID: "model-x", Name: "GPT X", Provider: "beta"},
		},
	}
	a, _, tt := mediaApp(t, f)
	a.openRoutePicker(routePickerEdit)
	tt.Frame()
	for i := 0; i < 30 && !tt.HasText("Model B"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	// The default provider scope hides the other provider's models.
	if tt.HasText("Model B") {
		t.Fatalf("model list did not start scoped to the current provider: %v", tt.Texts())
	}
	if !tt.HasText(S("composer.allProviders")) || !tt.HasText("beta") {
		t.Fatalf("provider scope row missing: %v", tt.Texts())
	}
	if err := tt.Click("beta"); err != nil {
		t.Fatalf("click provider chip: %v", err)
	}
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("Model B"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("Model B") || tt.HasText("Model A") {
		t.Fatalf("provider scope did not filter the list: %v", tt.Texts())
	}

	// Searching ignores the provider scope and spans every provider.
	if err := tt.Click(S("composer.modelSearch")); err != nil {
		t.Fatalf("click search field: %v", err)
	}
	tt.Type("acme")
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("Model A"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("Model A") || !tt.HasText("Model C") || tt.HasText("Model B") {
		t.Fatalf("search did not narrow the list: %v", tt.Texts())
	}
	if err := tt.Click(S("composer.modelSearchClear")); err != nil {
		t.Fatalf("click clear: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Model B") || tt.HasText("Model A") {
		t.Fatalf("clearing the search did not restore the provider scope: %v", tt.Texts())
	}

	if err := tt.Click(S("composer.modelSearch")); err != nil {
		t.Fatalf("click search field: %v", err)
	}
	tt.Type("gpt")
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText("GPT X"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("GPT X") || strings.Contains(strings.Join(tt.Texts(), " "), "Model B") {
		t.Fatalf("search did not narrow to GPT X: %v", tt.Texts())
	}
	if err := tt.Click(S("composer.modelSearchClear")); err != nil {
		t.Fatalf("click clear: %v", err)
	}
	tt.Frame()

	if err := tt.Click(S("composer.modelSearch")); err != nil {
		t.Fatalf("click search field: %v", err)
	}
	tt.Type("zzz")
	tt.Frame()
	for i := 0; i < 20 && !tt.HasText(fmt.Sprintf(S("composer.modelsNoMatch"), "zzz")); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText(fmt.Sprintf(S("composer.modelsNoMatch"), "zzz")) {
		t.Fatalf("no-match state missing: %v", tt.Texts())
	}
	if err := tt.Click(S("composer.modelSearchClear")); err != nil {
		t.Fatalf("click clear: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Model B") || !tt.HasText(S("composer.allProviders")) {
		t.Fatalf("clearing the search did not restore the provider row and list: %v", tt.Texts())
	}

}
