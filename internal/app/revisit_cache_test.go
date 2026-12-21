package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type revisitTranscriptFixture struct {
	testFixture
	calls atomic.Int32
}

func (f *revisitTranscriptFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{
		{ID: "one", Title: "One", Status: core.StatusIdle, Updated: time.Unix(10, 0)},
		{ID: "two", Title: "Two", Status: core.StatusIdle, Updated: time.Unix(9, 0)},
	}, nil
}

func (f *revisitTranscriptFixture) Transcript(_ context.Context, id string, _ int) ([]core.Event, error) {
	f.calls.Add(1)
	return []core.Event{{ID: "e-" + id, Kind: core.EventMessage, Role: core.RoleAssistant, Text: "from " + id}}, nil
}

// Switching between remote conversations reuses the cached snapshot for a
// quick revisit instead of re-fetching over SSH each time; past the short
// revisit window it reads again so freshness is not given up.
func TestRemoteRevisitUsesCachedTranscriptBriefly(t *testing.T) {
	prev := transcriptRevisitFresh
	t.Cleanup(func() { transcriptRevisitFresh = prev })
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := &revisitTranscriptFixture{}
	a.client.Add(t.Context(), core.Source{ID: "remote", Kind: core.KindHermes, Name: "Remote", Remote: true, Transport: "ssh"},
		func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitSessions(t, a)
	settle := func() {
		t.Helper()
		waitForApp(t, a, func() bool {
			return !a.loading.Get() && a.loadCancel == nil && !a.transcriptRefreshPending
		})
	}
	one := core.SessionKey{Source: "remote", ID: "one"}
	two := core.SessionKey{Source: "remote", ID: "two"}
	a.open(one)
	settle()
	a.open(two)
	settle()
	before := f.calls.Load()
	a.open(one)
	if got := f.calls.Load(); got != before {
		t.Fatalf("quick revisit fetched again: %d -> %d", before, got)
	}
	if a.loading.Get() || len(a.transcript.Get()) != 1 || a.transcript.Get()[0].Text != "from one" {
		t.Fatalf("cached revisit did not show immediately: loading=%v transcript=%v", a.loading.Get(), a.transcript.Get())
	}
	// Past the brief window the same revisit reads again.
	transcriptRevisitFresh = 0
	a.open(two)
	settle()
	before = f.calls.Load()
	a.open(one)
	settle()
	if got := f.calls.Load(); got <= before {
		t.Fatalf("revisit after the cache window did not fetch: %d -> %d", before, got)
	}
}

// A working remote conversation bypasses the cache: its new output must not be
// hidden behind a recent snapshot.
func TestWorkingRemoteRevisitStillRefreshes(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	f := &revisitTranscriptFixture{}
	a.client.Add(t.Context(), core.Source{ID: "remote", Kind: core.KindHermes, Name: "Remote", Remote: true, Transport: "ssh"},
		func(core.Source) (adapter.Adapter, error) { return f, nil })
	waitSessions(t, a)
	one := core.SessionKey{Source: "remote", ID: "one"}
	two := core.SessionKey{Source: "remote", ID: "two"}
	settle := func() {
		t.Helper()
		waitForApp(t, a, func() bool {
			return !a.loading.Get() && a.loadCancel == nil && !a.transcriptRefreshPending
		})
	}
	a.open(one)
	settle()
	a.open(two)
	settle()
	before := f.calls.Load()
	// Mark the cached session as working via a live notice, then revisit.
	a.client.Apply(core.Notice{Source: "remote", Session: "one", Status: core.StatusWorking})
	a.open(one)
	settle()
	if got := f.calls.Load(); got <= before {
		t.Fatalf("working revisit did not refresh: %d -> %d", before, got)
	}
}
