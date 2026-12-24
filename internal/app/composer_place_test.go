package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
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

// remoteBranchFixture behaves like a herdr listing over SSH: the pane listing
// has no branch, while the adapter can read it through BranchReader.
type remoteBranchFixture struct {
	mu     sync.Mutex
	branch string
}

func (f *remoteBranchFixture) setBranch(b string) {
	f.mu.Lock()
	f.branch = b
	f.mu.Unlock()
}

func (f *remoteBranchFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapInterrupt | core.CapApprove
}
func (f *remoteBranchFixture) Close() error { return nil }
func (f *remoteBranchFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}
func (f *remoteBranchFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{{
		ID: "w1:p1", Title: "Remote agent", Agent: "pi", Status: core.StatusIdle,
		Cwd: "/srv/app", Workspace: "w1", Tab: "w1:t1", Writable: true,
	}}, nil
}
func (f *remoteBranchFixture) Branch(context.Context, core.Session) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.branch, f.branch != ""
}

// A remote pane's branch comes from the far-side reader on the place tick,
// rather than from a local HEAD that does not exist on this machine.
func TestTheFooterFollowsARemoteBranch(t *testing.T) {
	fixture := &remoteBranchFixture{branch: "feature/remote"}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "R", Kind: core.KindHerdrTUI, Name: "Remote", Remote: true, Transport: "ssh"},
		func(core.Source) (adapter.Adapter, error) { return fixture, nil })
	waitSessions(t, a)
	a.selected.Set(core.SessionKey{Source: "R", ID: "w1:p1"})
	a.hasSel.Set(true)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Advance(placePollInterval)
	deadline := time.Now().Add(3 * time.Second)
	for !tt.HasText("feature/remote") && time.Now().Before(deadline) {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("feature/remote") {
		t.Fatalf("the remote branch never reached the footer: %v", tt.Texts())
	}
	fixture.setBranch("main")
	tt.Advance(placePollInterval)
	deadline = time.Now().Add(3 * time.Second)
	for (!tt.HasText("main") || tt.HasText("feature/remote")) && time.Now().Before(deadline) {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("main") || tt.HasText("feature/remote") {
		t.Fatalf("the footer kept the old remote branch: %v", tt.Texts())
	}
}

// The open session card must not be repainted by the background place poll:
// a remote branch read that finds the same branch schedules nothing, so the
// popover stops flickering every few seconds.
func TestOpenRouteCardDoesNotRepaintOnQuietRemotePoll(t *testing.T) {
	fixture := &remoteBranchFixture{branch: "feature/remote"}
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "R", Kind: core.KindHerdrTUI, Name: "Remote", Remote: true, Transport: "ssh"},
		func(core.Source) (adapter.Adapter, error) { return fixture, nil })
	waitSessions(t, a)
	a.selected.Set(core.SessionKey{Source: "R", ID: "w1:p1"})
	a.hasSel.Set(true)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Advance(placePollInterval)
	deadline := time.Now().Add(3 * time.Second)
	for !tt.HasText("feature/remote") && time.Now().Before(deadline) {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("feature/remote") {
		t.Fatalf("the remote branch never reached the footer: %v", tt.Texts())
	}
	a.openRoutePicker()
	tt.Frame()
	// Let the popover's entrance animation finish before taking the baseline.
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	rev := a.rev.Peek()
	remakes := len(tt.Remakes())
	for i := 0; i < 3; i++ {
		tt.Advance(placePollInterval)
		for j := 0; j < 5; j++ {
			waitTickOf(a)
			tt.Frame()
		}
	}
	if a.rev.Peek() != rev {
		t.Fatalf("quiet remote polls bumped the view revision %d -> %d", rev, a.rev.Peek())
	}
	for _, r := range tt.Remakes()[remakes:] {
		if r.Remade() && (strings.Contains(r.At, "route_picker.go") || strings.Contains(r.At, "composer.go")) {
			t.Errorf("open card remade on a quiet poll: %s made %d (%s)", r.At, r.Made, r.Cause)
		}
	}
}
