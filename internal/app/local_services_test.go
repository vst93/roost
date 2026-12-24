package app

import (
	"context"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/discovery"
	"github.com/vst93/roost/internal/store"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMatchingLocalSourcesUsesEndpointNotName(t *testing.T) {
	s := store.Settings{Sources: []core. // Fail the settings rename after the draft/queue safety write.
		// Now fail the local draft write itself; no settings/access write may occur.
		Source{{ID: "one", Kind: core.KindHermes, Name: "Same", Addr: "http://127.0.0.1:1234"}, {ID: "two", Kind: core.KindHermes, Name: "Same", Addr: "http://127.0.0.1:1235"}, {ID: "three", Kind: core.KindHermes, Name: "Different", Addr: "http://127.0.0.1:1234/"}, {ID: "remote", Kind: core.KindHermes, Name: "Same", Addr: "http://127.0.0.1:1234", Remote: true}, {ID: "hub", Kind: core.KindHermes, Addr: "http://127.0.0.1:1234", ViaHub: "hub"}, {ID: "alias", Kind: core.KindHermes, Addr: "http://localhost:1234"}}}
	got := matchingSources(s, discovery.Endpoint{Kind: core.KindHermes, Addr: "http://127.0.0.1:1234"})
	if len(got) != 2 || got[0].ID != "one" || got[1].ID != "three" {
		t.Fatalf("unsafe matches %v", got)
	}
}
func TestLocalAccessFailedSaveKeepsConnectionAndDraft(t *testing.T) {
	a := newTestNoSource(t)
	src := core.Source{ID: "local", Kind: core.KindHermes, Addr: "http://127.0.0.1:1"}
	s := a.settings.Get()
	s.Sources = []core.Source{src}
	s.Access = map[core.SourceID]store.SourceAccess{"local": {Local: true}}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	a.selected.Set(core.SessionKey{Source: "local", ID: "one"})
	a.hasSel.Set(true)
	a.composer.Set("KEEP UNSAVED COMPOSER")
	if err := a.local.Update(a.selected.Get(), func(st *store.SessionLocal) {
		st.Queue = []string{"UNKNOWN"}
		st.QueueSending = true
	}); err != nil {
		t.Fatal(err)
	}
	before := a.client
	path := a.settings.Path()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	a.setLocalAccess(src, false)
	if !a.settings.Get().Enabled(src.ID) || a.client != before {
		t.Fatal("failed save changed access/client")
	}
	st := a.local.Get(a.selected.Get())
	if st.Draft != a.composer.Get() || !st.QueueSending || !st.QueuePaused || len(st.Queue) != 1 {
		t.Fatalf("unsafe local state %+v", st)
	}
	lp := filepath.Join(filepath.Dir(path), "local.json")
	os.Remove(lp)
	os.Mkdir(lp, 0700)
	a.composer.Set("NEW UNSAVED DRAFT")
	a.setLocalAccess(src, false)
	if a.composer.Get() != "NEW UNSAVED DRAFT" || a.client != before || !a.settings.Get().Enabled(src.ID) {
		t.Fatal("failed draft persistence changed access")
	}
}

func stubLocalDiscovery(t *testing.T, results []discovery.Result) chan struct{} {
	t.Helper()
	done := make(chan struct{}, 8)
	old := localDiscoveryScan
	localDiscoveryScan = func(context.Context, []discovery.Endpoint) []discovery.Result {
		done <- struct{}{}
		return results
	}
	t.Cleanup(func() { localDiscoveryScan = old })
	return done
}

func finishLocalScan(t *testing.T, a *App, done chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-t.Context().Done():
		t.Fatal("local discovery did not run")
	}
	waitForApp(t, a, func() bool { return !a.discovery.loading })
}

func TestDiscoverLocalAutoEnablesRunningServices(t *testing.T) {
	for _, state := range []discovery.State{discovery.Reachable, discovery.AuthRequired, discovery.Denied} {
		t.Run(string(state), func(t *testing.T) {
			a := newTestNoSource(t)
			t.Cleanup(a.Close)
			e := discovery.Endpoint{Kind: core.KindHermes, Addr: "http://127.0.0.1:19119"}
			done := stubLocalDiscovery(t, []discovery.Result{{Endpoint: e, State: state}})
			a.discoverLocal()
			finishLocalScan(t, a, done)
			id := localSourceID(e)
			waitForApp(t, a, func() bool {
				s := a.settings.Get()
				if len(s.Sources) != 1 || s.Sources[0].ID != id {
					return false
				}
				access := s.Access[id]
				if !access.Local || access.Disabled || !s.Enabled(id) {
					return false
				}
				_, ok := a.client.Conn(id)
				return ok
			})
			a.discoverLocal()
			finishLocalScan(t, a, done)
			s := a.settings.Get()
			if len(s.Sources) != 1 || s.Sources[0].ID != id || !s.Access[id].Local || !s.Enabled(id) {
				t.Fatalf("rescan changed auto source: %+v / %+v", s.Sources, s.Access)
			}
		})
	}
}

func TestDiscoverLocalSkipsUnavailableAndEmpty(t *testing.T) {
	for _, results := range [][]discovery.Result{
		nil,
		{
			{Endpoint: discovery.Endpoint{Kind: core.KindHermes, Addr: "http://127.0.0.1:19120"}, State: discovery.Unavailable},
			{Endpoint: discovery.Endpoint{Kind: core.KindHerdrTUI, Addr: filepath.Join(t.TempDir(), "absent.sock")}, State: discovery.Unrecognized},
		},
	} {
		a := newTestNoSource(t)
		done := stubLocalDiscovery(t, results)
		a.discoverLocal()
		finishLocalScan(t, a, done)
		s := a.settings.Get()
		if len(s.Sources) != 0 || len(s.Access) != 0 {
			t.Fatalf("non-running endpoints were added: %+v / %+v", s.Sources, s.Access)
		}
		for _, conn := range a.client.Conns() {
			if !defaultHistorySource(conn.Source) {
				t.Fatalf("non-running endpoint was connected: %+v", conn.Source)
			}
		}
		a.Close()
	}
}

func TestDiscoverLocalRespectsDisabledAndDeletedSources(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	e := discovery.Endpoint{Kind: core.KindHermes, Addr: "http://127.0.0.1:19121"}
	id := localSourceID(e)
	s := a.settings.Get()
	s.Sources = []core.Source{{ID: id, Kind: e.Kind, Addr: e.Addr, Name: "Hermes local"}}
	s.Access = map[core.SourceID]store.SourceAccess{id: {Local: true, Disabled: true}}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	done := stubLocalDiscovery(t, []discovery.Result{{Endpoint: e, State: discovery.Reachable}})
	a.discoverLocal()
	finishLocalScan(t, a, done)
	a.discoverLocal()
	finishLocalScan(t, a, done)
	got := a.settings.Get()
	if len(got.Sources) != 1 || got.Sources[0].ID != id || got.Enabled(id) || !got.Access[id].Disabled || !got.Access[id].Local {
		t.Fatalf("disabled source was revived or duplicated: %+v / %+v", got.Sources, got.Access)
	}
	if _, ok := a.client.Conn(id); ok {
		t.Fatal("disabled source was connected")
	}
	got.Sources = nil
	if err := a.settings.Save(got); err != nil {
		t.Fatal(err)
	}
	a.discoverLocal()
	finishLocalScan(t, a, done)
	again := a.settings.Get()
	if len(again.Sources) != 1 || again.Sources[0].ID != id || !again.Enabled(id) || again.Access[id].Disabled || !again.Access[id].Local {
		t.Fatalf("deleted source was not re-added cleanly: %+v / %+v", again.Sources, again.Access)
	}
}

func TestDiscoverLocalPhoneDoesNotScanOrAutoEnable(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	a.platform = "android"
	done := stubLocalDiscovery(t, []discovery.Result{{Endpoint: discovery.Endpoint{Kind: core.KindHermes, Addr: "http://127.0.0.1:19122"}, State: discovery.Reachable}})
	a.discoverLocal()
	select {
	case <-done:
		t.Fatal("phone ran local discovery")
	default:
	}
	s := a.settings.Get()
	if a.discovery.loading || len(a.discovery.results) != 0 || len(s.Sources) != 0 || len(a.client.Conns()) != 0 {
		t.Fatalf("phone scanned or added sources: %+v / %+v", a.discovery.results, s.Sources)
	}
}

func TestDiscoverLocalHistoryAutoConnectsUntilDisabled(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses Linux executable lookup locations and permissions")
	}
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	done := stubLocalDiscovery(t, nil)
	a.discoverLocal()
	finishLocalScan(t, a, done)
	const id = "local-history-pi"
	if !a.historyInstalled[core.KindPi] || !a.settings.Get().Enabled(id) {
		t.Fatalf("installed history tool was not enabled: %+v", a.historyInstalled)
	}
	if _, ok := a.client.Conn(id); !ok {
		t.Fatal("installed history tool was not connected")
	}
	a.setHistoryAccess(core.KindPi, false)
	if _, ok := a.client.Conn(id); ok || a.settings.Get().Enabled(id) {
		t.Fatal("disabled history tool stayed connected")
	}
	a.discoverLocal()
	finishLocalScan(t, a, done)
	if _, ok := a.client.Conn(id); ok || a.settings.Get().Enabled(id) {
		t.Fatal("rescan re-enabled a disabled history tool")
	}
}
