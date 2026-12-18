package app

import (
	"context"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"reflect"
	"sync"
	"testing"
	"time"
)

type commandFixture struct {
	testFixture
	session core.Session
	mu      sync.Mutex
	runs    []string // commandFixture is a source whose runtime has no slash vocabulary of its own.
	// RunCommand is called from the goroutine submitCommand starts, while the
	// test reads runs: the two are guarded so `go test -race` measures the app
	// rather than this fixture.
	// commands returns the commands run so far, for the same reason.
	// With text in the editor, Up keeps its native caret movement.
	// A command this window does not interpret is still the agent's: submitCommand
	// declines it so it travels through the normal prompt path, where the runtime
	// answers it.
	// The two the window does interpret are not sent as prompts.

}

func (f *commandFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend
}
func (f *commandFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{f.session}, nil
}
func (f *commandFixture) RunCommand(_ context.Context, s core.Session, name, arg string) (string, error) {
	f.mu.Lock()
	f.runs = append(f.runs, "/"+name+" "+arg)
	f.mu.Unlock()
	return "model switched", nil
}

func (f *commandFixture) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.runs...)
}
func commandApp(t *testing.T) (*App, *commandFixture) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	f := &commandFixture{session: core.Session{ID: "one", Source: "cmd", Title: "Chat", Status: core.StatusIdle, Writable: true, Cwd: "/tmp"}}
	a.client.Add(t.Context(), core.Source{ID: "cmd", Kind: core.KindHermes, Name: "Command"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "cmd", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "cmd", ID: "one"}
	a.open(k)
	waitLoad(t, a)
	return a, f
}
func TestPreviousPromptRecallsTheLastMessage(t *testing.T) {
	a, _ := commandApp(t)
	k := a.selected.Get()
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.LastSent = "queued earlier"
	}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(a.View, 900, 700)
	tt.Frame()
	a.transcript.Set([]core.Event{{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "first"}, {ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "answer"}, {ID: "u2", Kind: core.EventMessage, Role: core.RoleUser, Text: "second\nline"}})
	tt.Frame()
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing")
	}
	tt.ClickAt(ui.Point{X: editor.Bounds.X + 8, Y: editor.Bounds.Y + editor.Bounds.H/2})
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if a.composer.Get() != "second\nline" || a.local.Get(k).Draft != "second\nline" {
		t.Fatalf("Up did not recall the last prompt: %q", a.composer.Get())
	}
	other := ui.NewTester(a.View, 900, 700)
	a.composer.Set("half typed")
	other.Frame()
	editor, ok = other.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing after recall")
	}
	other.ClickAt(ui.Point{X: editor.Bounds.X + 8, Y: editor.Bounds.Y + editor.Bounds.H/2})
	other.Key(0, ui.KeyUp)
	other.Frame()
	if a.composer.Get() != "half typed" {
		t.Fatalf("Up replaced a draft: %q", a.composer.Get())
	}
}
func TestUnknownCommandsReachThePromptPath(t *testing.T) {
	a, _ := commandApp(t)
	if a.submitCommand("/retry") {
		t.Error("/retry was taken from the prompt path although no catalog offers it")
	}
	for _, text := range []string{"/compact", "/help"} {
		if !a.submitCommand(text) {
			t.Errorf("%s was not handled by the window's command entry", text)
		}
	}
	if !a.submitCommand("/model opus") {
		t.Error("/model was not handled")
	}
}
func TestModelCommandRunsThroughTheRuntimeAndClearsTheDraft(t *testing.T) {
	a, f := commandApp(t)
	a.composer.Set("/model opus")
	a.saveDraft()
	a.send()
	until := time.Now().Add(2 * time.Second)
	for time.Now().Before(until) && (len(f.commands()) == 0 || a.composer.Get() != "") {
		a.drainPending()
		time.Sleep(5 * time.Millisecond)
	}
	if runs := f.commands(); !reflect.DeepEqual(runs, []string{"/model opus"}) || a.composer.Get() != "" || a.local.Get(a.selected.Get()).Draft != "" {
		t.Fatalf("model command = %v / %q", runs, a.composer.Get())
	}
	if len(a.toasts) == 0 || a.toasts[0].text != "model switched" {
		t.Fatalf("runtime reply was not shown: %+v", a.toasts)
	}
}
func TestSlashCommandWaitsForAnIdleAgent(t *testing.T) {
	a, f := commandApp(t)
	s, _ := a.session()
	s.Status = core.StatusWorking
	a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s, Status: s.Status})
	a.composer.Set("/model opus")
	a.send()
	a.drainPending()
	if len(f.runs) != 0 || a.composer.Get() != "/model opus" {
		t.Fatalf("a command ran mid-turn: %v / %q", f.runs, a.composer.Get())
	}
}
