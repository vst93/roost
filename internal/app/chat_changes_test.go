package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

type chatChangesFixture struct {
	workspaceFixture
	cwd string
}

func (f chatChangesFixture) List(ctx context.Context) ([]core.Session, error) {
	sessions, err := f.workspaceFixture.List(ctx)
	for i := range sessions {
		sessions[i].ID = "chat-" + sessions[i].ID
		sessions[i].Cwd = f.cwd
		sessions[i].TerminalOnly = false
		sessions[i].Agent = "pi"
		sessions[i].Runtime = "tui"
	}
	return sessions, err
}

func chatChangesRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func attachChatChangesFixture(t *testing.T, cwd string) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return chatChangesFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}, cwd: cwd}, nil
	})
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "chat-w1:p2"})
	waitLoad(t, a)
	waitForApp(t, a, func() bool { return a.chatChanges.loaded })
	return a
}

func TestChatChangesHeaderButtonAndPanel(t *testing.T) {
	dir := chatChangesRepo(t)
	a := attachChatChangesFixture(t, dir)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, S("header.changes"))
	if !ok {
		t.Fatalf("conversation header has no changes button: %v", tt.Texts())
	}
	if btn.Bounds.W > headerActionSize || btn.Bounds.H > headerActionSize {
		t.Errorf("desktop changes button %+v is wider than one header action", btn.Bounds)
	}
	if err := tt.Click(S("header.changes")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.chatChanges.open {
		t.Fatal("clicking the changes button did not open the panel")
	}
	if !tt.HasText(S("changes.title")) || !tt.HasText("main.go") || !tt.HasText("new.txt") {
		t.Fatalf("panel missing title or files: %v", tt.Texts())
	}
	if !tt.HasText("+3") || !tt.HasText("+2") {
		t.Errorf("panel missing line counts in %v", tt.Texts())
	}
	// The panel is anchored to the right edge rather than centered.
	panel, ok := tt.AccessNamed(S("changes.title"))
	if !ok {
		t.Fatal("panel title not in the accessibility tree")
	}
	if panel.Bounds.X < 600 {
		t.Errorf("desktop changes panel starts at x=%g, want it floating on the right", panel.Bounds.X)
	}
	// A click expands a file and loads its diff.
	if err := tt.Click("main.go"); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool { return a.chatChanges.patchPath == "main.go" && a.chatChanges.patchLoaded })
	tt.Frame()
	if !tt.HasText("println") || !tt.HasText("+3") {
		t.Errorf("expanded diff missing changed line: %v", tt.Texts())
	}
	if a.chatChanges.mode == "split" {
		t.Fatalf("default diff mode = %q, want unified", a.chatChanges.mode)
	}
	if err := tt.Click(S("tasks.diff.split")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.chatChanges.mode != "split" {
		t.Fatalf("mode after clicking split = %q", a.chatChanges.mode)
	}
	if !tt.HasText("println") {
		t.Errorf("split diff missing changed line: %v", tt.Texts())
	}
	// Escape closes the temporary panel.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.chatChanges.open {
		t.Fatal("Escape did not close the changes panel")
	}
}

func TestChatChangesSettingHidesTheFeature(t *testing.T) {
	dir := chatChangesRepo(t)
	a := attachChatChangesFixture(t, dir)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("header.changes")); !ok {
		t.Fatalf("changes button missing while enabled: %v", tt.Texts())
	}
	a.setSettings(func(st *store.Settings) { st.ChatChanges = false })
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, S("header.changes")); ok {
		t.Fatal("changes button is still shown when the setting is off")
	}
	if a.chatChanges.open {
		t.Fatal("turning the setting off left the panel open")
	}
	// The settings page carries the switch, on by default, and can turn it back on.
	a.openSettings()
	a.showPreferences(settingsChatPage)
	settingsTT := ui.NewTester(a.View, 1240, 820)
	settingsTT.Frame()
	sw, ok := settingsTT.AccessByRole(ui.RoleSwitch, S("settings.chatChanges"))
	if !ok {
		t.Fatalf("chat settings have no file changes switch: %v", settingsTT.Texts())
	}
	if sw.Checked {
		t.Fatal("file changes switch reads on after it was turned off")
	}
	settingsTT.ClickAt(sw.Bounds.Center())
	settingsTT.Frame()
	if !a.settings.Get().ChatChanges {
		t.Fatal("tapping the switch did not turn file changes back on")
	}
}

func TestChatChangesPhoneUsesFloatingPillAndSheet(t *testing.T) {
	dir := chatChangesRepo(t)
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}, func(core.Source) (adapter.Adapter, error) {
		return chatChangesFixture{workspaceFixture: workspaceFixture{sent: make(chan string, 4)}, cwd: dir}, nil
	})
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "herdr", ID: "chat-w1:p2"})
	waitLoad(t, a)
	waitForApp(t, a, func() bool { return a.chatChanges.loaded })
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	pill, ok := tt.AccessByRole(ui.RoleButton, S("header.changes"))
	if !ok {
		t.Fatalf("phone conversation has no changes pill: %v", tt.Texts())
	}
	if pill.Bounds.W < TouchTarget || pill.Bounds.W > TouchTarget || pill.Bounds.X < 200 || pill.Bounds.Y > 140 {
		t.Errorf("phone changes pill %+v is not a thumb-sized control on the right under the header", pill.Bounds)
	}
	if err := tt.Click(S("header.changes")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.chatChanges.open {
		t.Fatal("tapping the phone changes pill did not open the panel")
	}
	if !tt.HasText(S("changes.title")) || !tt.HasText("main.go") {
		t.Fatalf("phone changes panel missing content: %v", tt.Texts())
	}
	if err := tt.Click("new.txt"); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool { return a.chatChanges.patchPath == "new.txt" && a.chatChanges.patchLoaded })
	tt.Frame()
	if !tt.HasText("one") || !strings.Contains(strings.Join(tt.Texts(), " "), "two") {
		t.Errorf("phone expanded diff missing content: %v", tt.Texts())
	}
}
