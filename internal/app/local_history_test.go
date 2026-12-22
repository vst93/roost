package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLocalHistorySwitchesAndMissingHerdr(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses Linux executable lookup locations and permissions")
	}
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	for _, tool := range // Install detection lives independently from the default folder. A custom
	// test reader avoids scanning the operator's real history.
	// A direct switch interaction persists the policy without replacing the client.
	// Use a saved history row to exercise the actual handoff button.
	[]string{"pi", "codex"} {
		if err := os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	a.historyInstalled = detectHistoryTools(t.TempDir())
	if !a.historyInstalled[core.KindPi] || !a.historyInstalled[core.KindCodex] || a.historyInstalled[core.KindClaude] {
		t.Fatalf("detected tools = %v", a.historyInstalled)
	}
	const id = "local-history-pi"
	fixture := t.TempDir()
	path := filepath.Join(fixture, "saved.jsonl")
	if err := os.WriteFile(path, []byte("{\"type\":\"session\",\"id\":\"fixture\"}\n{\"type\":\"message\",\"message\":{\"role\":\"user\",\"content\":\"hello\"}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sources := enabledSources(a.settings.Get(), a.historyInstalled)
	if len(sources) != 2 || sources[0].ID != id || sources[0].Addr != "" || sources[1].Kind != core.KindCodex {
		t.Fatalf("default sources = %+v", sources)
	}
	delete(a.historyInstalled, core.KindCodex)
	a.client.Add(t.Context(), sources[0], func(src core.Source) (adapter.Adapter, error) {
		return history.New(history.Config{Kind: history.Pi, Root: fixture, SourceID: src.ID}), nil
	})
	waitConnState(t, a, id, client.StateConnected)
	a.screen.Set(ScreenSettings)
	tt := ui.NewTester(a.localHistoryServices, 390, 480)
	tt.Frame()
	if node, ok := tt.AccessByRole(ui.RoleSwitch, "Claude Code"); !ok || !node.Disabled || !tt.HasText(S("history.notInstalled")) {
		t.Fatalf("missing unavailable switch or explanation: %+v / %v", node, tt.Texts())
	}
	cl := a.client
	pi, ok := tt.AccessByRole(ui.RoleSwitch, "Pi")
	if !ok || pi.Disabled {
		t.Fatalf("installed switch is unavailable: %+v", pi)
	}
	tt.ClickAt(ui.Point{X: pi.Bounds.X + pi.Bounds.W/2, Y: pi.Bounds.Y + pi.Bounds.H/2})
	tt.Frame()
	disk, err := store.Open(filepath.Dir(a.settings.Path()))
	if err != nil || disk.Get().Enabled(id) || a.client != cl {
		t.Fatalf("disable was not persisted independently: %v / %+v", err, a.settings.Get().Access)
	}
	if _, ok := cl.Conn(id); ok {
		t.Fatal("disabled default history remained connected")
	}
	a.setHistoryAccess(core.KindClaude, true)
	if _, ok := a.settings.Get().Access[defaultHistoryID(core.KindClaude)]; ok {
		t.Fatal("uninstalled source was enabled")
	}
	k := core.SessionKey{Source: "fixture", ID: path}
	cl.Add(t.Context(), core.Source{ID: k.Source, Kind: core.KindPi, Addr: fixture}, a.build)
	waitConnState(t, a, k.Source, client.StateConnected)
	choices := a.inventoryChoices()
	if len(choices) != 3 || choices[2] != inventoryHistory {
		t.Fatalf("third inventory = %v", choices)
	}
	a.screen.Set(ScreenChat)
	a.open(k)
	waitLoad(t, a)
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(t.TempDir(), "missing.sock"))
	for _, layout := range []struct {
		width    int
		platform string
	}{{1240, "linux"}, {320, "ios"}} {
		a.platform = layout.platform
		chat := ui.NewTester(a.View, float32(layout.width), 844)
		chat.Frame()
		badge, ok := chat.AccessByRole(ui.RoleGroup, S("settings.readonly"))
		ref := S("header.unfoldAll")
		if layout.platform == "ios" {
			ref = S("header.sidebar")
		}
		action, hasAction := chat.Find(ref)
		if !ok || !hasAction || badge.Bounds.Y != action.Y || badge.Bounds.H != action.H || !rectInside(badge.Bounds, float32(layout.width), 844) || badge.Focusable {
			t.Fatalf("%d: read-only status should align with the toolbar action: %+v / %+v", layout.width, badge, action)
		}
		resume, ok := chat.AccessByRole(ui.RoleButton, S("history.continue"))
		if !ok || resume.Bounds.H != a.actionSize() || resume.Bounds.X+resume.Bounds.W <= float32(layout.width)*.7 || !rectInside(resume.Bounds, float32(layout.width), 844) || resume.Disabled {
			t.Fatalf("%d: continue button missing from the reading column's trailing edge: %+v", layout.width, resume)
		}
	}
	chat := ui.NewTester(a.View, 390, 844)
	chat.Frame()
	if err := chat.Click(S("history.continue")); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) && a.historyResume.Peek().message == "" {
		chat.Frame()
		waitTickOf(a)
	}
	chat.Frame()
	if !chat.HasText(S("history.herdrNeeded")) || a.selected.Get() != k || a.inventory.Get() != inventoryHistory {
		t.Fatalf("missing herdr prompt or history selection changed: %v", chat.Texts())
	}
}
