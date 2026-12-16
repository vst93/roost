package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// The footer's path is the end of it: the components that say which project and
// which package, not the first three that are the same on every machine.
func TestTheFooterPathIsItsEnd(t *testing.T) {
	for _, c := range []struct {
		dir  string
		room float32
		want string
	}{
		{"/home/tar/workspace/roost", 700, "tar/workspace/roost"},
		{"/home/tar/workspace/roost", 120, "workspace/roost"},
		{"/home/tar/workspace/roost/internal/app", 700, "roost/internal/app"},
		{"/srv/app", 700, "srv/app"},
		{"/app", 700, "app"},
		{"", 700, ""},
	} {
		if got := cwdTail(c.dir, c.room); got != c.want {
			t.Errorf("cwdTail(%q, %.0f) = %q, want %q", c.dir, c.room, got, c.want)
		}
	}
}

// A path with more components than the footer can hold is cut, and what is left
// is still a readable end of the path.
func TestALongPathIsCutFromTheLeft(t *testing.T) {
	got := cwdTail("/a/very/long/path/that/goes/on/and/on/forever/project", 90)
	if !strings.HasSuffix(got, "project") {
		t.Errorf("the cut path %q does not end in the project", got)
	}
	if strings.HasPrefix(got, "/a/very") {
		t.Errorf("the cut path %q kept the start", got)
	}
}

// The branch is on the footer when the session has one, and its panel says the
// whole path and the branch rather than only the tail.
func TestTheFooterNamesTheBranch(t *testing.T) {
	a := r11App(t, 3, core.Event{ID: "reply", Role: core.RoleAssistant, Kind: core.EventMessage,
		Model: "m", Provider: "p"})
	s, _ := a.session()
	s.Status = core.StatusWorking
	s.Cwd = "/home/tar/workspace/roost"
	s.GitBranch = "feature/footer"
	s.Model, s.Provider = "m", "p"
	a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s, Status: s.Status})
	a.refreshTranscript()
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("feature/footer") {
		t.Errorf("the branch is not on the footer; it has %v", tt.Texts())
	}
}

// A branch switched while the conversation is open reaches the footer on the
// quiet place tick, without waiting for a source list refresh or switching
// sessions.
func TestTheFooterFollowsABranchSwitch(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	head := filepath.Join(dir, ".git", "HEAD")
	if err := os.WriteFile(head, []byte("ref: refs/heads/feature/one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := r11App(t, 3, core.Event{ID: "reply", Role: core.RoleAssistant, Kind: core.EventMessage, Model: "m", Provider: "p"})
	s, _ := a.session()
	s.Cwd = dir
	s.GitBranch = ""
	s.Model, s.Provider = "m", "p"
	a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s})
	a.refreshTranscript()
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("feature/one") {
		t.Fatalf("the footer did not show the repository branch: %v", tt.Texts())
	}
	if err := os.WriteFile(head, []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tt.Advance(placePollInterval)
	tt.Frame()
	if !tt.HasText("main") {
		t.Errorf("the footer kept the old branch after HEAD moved: %v", tt.Texts())
	}
	if tt.HasText("feature/one") {
		t.Errorf("the old branch is still on the footer: %v", tt.Texts())
	}
}
