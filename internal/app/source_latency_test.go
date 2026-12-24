package app

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/view"
)

func latencySettingsApp(t *testing.T) (*App, core.Source) {
	t.Helper()
	a := newTestNoSource(t)
	a.stopDiscovery()
	src := core.Source{ID: "demo", Kind: core.KindHermes, Name: "Demo", Remote: true, Addr: "http://127.0.0.1:1"}
	s := a.settings.Get()
	s.Sources = []core.Source{src}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	a.client.Add(a.ctx, src, func(src core.Source) (adapter.Adapter, error) {
		w := fake.New()
		w.SetSource(src.ID)
		return w, nil
	})
	waitForApp(t, a, func() bool {
		conn, ok := a.client.Conn(src.ID)
		return ok && conn.State == client.StateConnected
	})
	a.screen.Set(ScreenSettings)
	a.settingsPage = settingsSourcePage
	a.settingsSection = settingsRemote
	a.resetSettingsForm()
	a.editSource(src)
	return a, src
}

func TestSourceLatencyShowsDashAndManualRange(t *testing.T) {
	old := i18n.Get()
	t.Cleanup(func() { i18n.Set(old) })
	a, _ := latencySettingsApp(t)
	i18n.Set(i18n.ZH)
	tt := ui.NewTester(a.View, 1240, 1200)
	tt.Frame()
	none := fmt.Sprintf(S("source.latencyValue"), S("source.latencyNone"))
	if !tt.HasText(none) {
		t.Fatalf("missing latency placeholder %q: %v", none, tt.Texts())
	}
	values := []time.Duration{16 * time.Millisecond, 18 * time.Millisecond, 21 * time.Millisecond}
	var i int
	a.client.SetLatencyProbe("demo", func(context.Context) (time.Duration, error) {
		rtt := values[i]
		i++
		return rtt, nil
	})
	btn, ok := tt.AccessByRole(ui.RoleButton, S("source.testLatency"))
	if !ok || btn.Disabled {
		t.Fatalf("test latency button missing or disabled: %+v ok=%v", btn, ok)
	}
	if err := tt.Click(S("source.testLatency")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool {
		_, ok := a.latencyResult["demo"]
		return ok
	})
	tt.Frame()
	if !tt.HasText("18 ms（16–21）") {
		t.Fatalf("manual range missing: %v", tt.Texts())
	}
	if !tt.HasText("延迟 21 ms") {
		t.Fatalf("latest latency missing: %v", tt.Texts())
	}
	a.client.SetLatencyProbe("demo", func(context.Context) (time.Duration, error) {
		return 0, context.DeadlineExceeded
	})
	if err := tt.Click(S("source.testLatency")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool {
		r, ok := a.latencyResult["demo"]
		return ok && r.err != nil
	})
	tt.Frame()
	if !tt.HasText("延迟 超时") {
		t.Fatalf("failure category missing: %v", tt.Texts())
	}
	if got := latencyFailureText(errors.New("reset")); got != S("source.latencyUnreachable") {
		t.Fatalf("unreachable category = %q", got)
	}
	everyKeyTranslated(t, "source.latencyValue", "source.latencyNone", "source.testLatency", "source.latencyRange", "source.latencyTimeout", "source.latencyUnreachable", "source.latencyNotConnected")
}

func TestSourceLatencyButtonDisabledWhileTesting(t *testing.T) {
	a, src := latencySettingsApp(t)
	started := make(chan struct{})
	release := make(chan struct{})
	a.client.SetLatencyProbe(src.ID, func(context.Context) (time.Duration, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-release
		return 18 * time.Millisecond, nil
	})
	tt := ui.NewTester(a.View, 1240, 1200)
	tt.Frame()
	if err := tt.Click(S("source.testLatency")); err != nil {
		t.Fatal(err)
	}
	<-started
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, S("source.testLatency"))
	if !ok || !btn.Disabled {
		t.Fatalf("button was not disabled while measuring: %+v ok=%v", btn, ok)
	}
	close(release)
	waitForApp(t, a, func() bool {
		_, ok := a.latencyResult[src.ID]
		return ok
	})
	tt.Frame()
	btn, ok = tt.AccessByRole(ui.RoleButton, S("source.testLatency"))
	if !ok || btn.Disabled {
		t.Fatalf("button stayed disabled after measuring: %+v ok=%v", btn, ok)
	}
	row := view.SourceLabel(src) + " · " + string(src.ID)
	if !tt.HasText(row) {
		t.Fatalf("source row missing: %v", tt.Texts())
	}
}

func siblingLatencyApp(t *testing.T) (*App, []core.Source) {
	t.Helper()
	a := newTestNoSource(t)
	a.stopDiscovery()
	base := "c500"
	sources := []core.Source{
		{ID: core.SourceID(base), ConnectionID: base, Kind: core.KindHermes, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "dev"},
		{ID: core.SourceID(base + "-herdr-tui"), ConnectionID: base, Kind: core.KindHerdrTUI, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "dev"},
		{ID: core.SourceID(base + "-herdr-core"), ConnectionID: base, Kind: core.KindHerdrCore, Name: "Edge", Remote: true, Transport: "ssh", SSHHost: "dev"},
	}
	s := a.settings.Get()
	s.Sources = sources
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	for _, src := range sources {
		cl := a.client
		cl.Add(a.ctx, src, func(src core.Source) (adapter.Adapter, error) {
			w := fake.New()
			w.SetSource(src.ID)
			return w, nil
		})
	}
	for _, src := range sources {
		waitForApp(t, a, func() bool {
			conn, ok := a.client.Conn(src.ID)
			return ok && conn.State == client.StateConnected
		})
	}
	return a, sources
}

func TestSourceLatencySharedAcrossSiblingsOncePerConnection(t *testing.T) {
	old := i18n.Get()
	t.Cleanup(func() { i18n.Set(old) })
	a, sources := siblingLatencyApp(t)
	i18n.Set(i18n.EN)
	var calls atomic.Int32
	for _, src := range sources {
		probe := func(context.Context) (time.Duration, error) {
			calls.Add(1)
			time.Sleep(10 * time.Millisecond)
			return 18 * time.Millisecond, nil
		}
		a.client.SetLatencyProbe(src.ID, a.sharedLatencyProbe(a.client, secretOwner(src), probe))
	}
	a.client.ResumeLatency()
	waitForApp(t, a, func() bool {
		for _, src := range sources {
			if _, ok := a.client.Latency(src.ID); !ok {
				return false
			}
		}
		return true
	})
	if got := calls.Load(); got != 1 {
		t.Fatalf("probe calls across three siblings = %d, want 1", got)
	}
	want := fmt.Sprintf(S("source.latencyValue"), "18 ms")
	for _, src := range sources {
		if got := a.latencyValueText(src.ID); got != want {
			t.Fatalf("latency for %s = %q, want %q", src.ID, got, want)
		}
	}
	// A manual test from a sibling updates the whole group's manual range.
	tt := ui.NewTester(a.View, 1240, 1200)
	a.screen.Set(ScreenSettings)
	a.settingsPage = settingsSourcePage
	a.settingsSection = settingsRemote
	a.resetSettingsForm()
	a.editSource(sources[1])
	tt.Frame()
	a.client.SetLatencyProbe(sources[1].ID, func(context.Context) (time.Duration, error) {
		return 18 * time.Millisecond, nil
	})
	a.testSourceLatency(sources[1].ID)
	waitForApp(t, a, func() bool {
		_, ok := a.latencyResult[sources[1].ID]
		return ok
	})
	for _, src := range sources {
		if got := a.latencyManualText(src.ID); got == "" {
			t.Fatalf("manual range missing on sibling %s", src.ID)
		}
	}
}
