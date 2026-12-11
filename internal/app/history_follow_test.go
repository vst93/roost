package app

import (
	"context"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"sync"
	"testing"
	"time"
)

type followFixture struct {
	*fake.World
	mu    sync.Mutex
	extra []core. // Pressing "continue conversation" on a saved chat ends in that conversation,
		// not on the history row it started from. The runtime says which pane it opened
		// or focused, and the window selects it — reading the list again first when the
		// pane is new, because a session that is not in the list cannot be selected.
		// followFixture is a herdr-shaped source that can add a pane after the fact,
		// the way a resume creates one.
		// followApp connects one local herdr source over f, which is what the resume
		// path needs to find a pane it can select.
		// An already-listed pane is selected at once.
		// A pane that did not exist when the list was read is selected once the list
		// has been read again: that is the case a real resume produces.
		// A runtime that does not say where the conversation went must not move the
		// selection: guessing would land on the wrong conversation.
		Session
}

func newFollowFixture() *followFixture {
	return &followFixture{World: fake.New()}
}
func (f *followFixture) addPane(id string) {
	f.mu.Lock()
	f.extra = append(f.extra, core.Session{ID: id, Title: "resumed " + id})
	f.mu.Unlock()
}
func (f *followFixture) List(ctx context.Context) ([]core.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.World.List(ctx)
	if err != nil {
		return nil, err
	}
	return append(out, f.extra...), nil
}

func followApp(t *testing.T, f *followFixture) (*App, core.SourceID) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	src := core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "Local herdr"}
	a.client.Add(a.ctx, src, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, src.ID, client.StateConnected)
	return a, src.ID
}

func TestContinueSelectsAnExistingPane(t *testing.T) {
	f := newFollowFixture()
	a, src := followApp(t, f)
	keys := sessionKeys(t, a)
	if len(keys) < 2 {
		t.Fatalf("the fixture needs two sessions, has %d", len(keys))
	}
	a.open(keys[0])
	a.followResumedPane("", adapter.ResumedPane{PaneID: keys[1].ID})
	if a.selected.Get() != keys[1] {
		t.Fatalf("selected %+v after continuing, want %+v", a.selected.Get(), keys[1])
	}
	if a.selected.Get().Source != src {
		t.Fatalf("selected source %q, want %q", a.selected.Get().Source, src)
	}
}

func TestContinueSelectsANewPaneAfterRelisting(t *testing.T) {
	f := newFollowFixture()
	a, _ := followApp(t, f)
	keys := sessionKeys(t, a)
	a.open(keys[0])
	f.addPane("resumed-pane")
	a.followResumedPane("", adapter.ResumedPane{PaneID: "resumed-pane"})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		waitTickOf(a)
		if a.selected.Get().ID == "resumed-pane" {
			return
		}
	}
	t.Fatalf("selected %+v after continuing, want the resumed pane", a.selected.Get())
}

func TestContinueDoesNotGuessWithoutAPane(t *testing.T) {
	f := newFollowFixture()
	a, _ := followApp(t, f)
	keys := sessionKeys(t, a)
	a.open(keys[0])
	a.followResumedPane("", adapter.ResumedPane{})
	if a.selected.Get() != keys[0] {
		t.Fatalf("selection moved to %+v without a reported pane", a.selected.Get())
	}
}
