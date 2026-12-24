package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
)

type errorSourceFixture struct{}

func (errorSourceFixture) Caps() core.Cap { return core.CapList | core.CapRead }
func (errorSourceFixture) List(context.Context) ([]core.Session, error) {
	return nil, errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
}
func (errorSourceFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}
func (errorSourceFixture) Close() error { return nil }

func sourceAccessSwitch(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	label := fmt.Sprintf(S("source.accessLabel"), name)
	sw, ok := tt.AccessByRole(ui.RoleSwitch, label)
	if !ok {
		t.Fatalf("no switch labelled %q: %v", label, accessSummary(tt))
	}
	return sw
}

func TestConfiguredSourceRowSwitchSavesAndDoesNotOpenEditor(t *testing.T) {
	src := core.Source{ID: "cloud", Kind: core.KindHermes, Name: "Cloud", Remote: true, Addr: "http://127.0.0.1:1"}
	a := settingsSourcesApp(t, settingsRemote, src)
	t.Cleanup(a.Close)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	sw := sourceAccessSwitch(t, tt, "Cloud")
	if sw.Bounds.W < TouchTarget || sw.Bounds.H < TouchTarget {
		t.Fatalf("desktop switch is %gx%g, want at least %gx%g", sw.Bounds.W, sw.Bounds.H, TouchTarget, TouchTarget)
	}
	if !sw.Checked {
		t.Fatal("enabled source switch draws off")
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	if a.form.editing != nil {
		t.Fatalf("switch click opened the editor: %+v", a.form.editing)
	}
	if a.settings.Get().Enabled(src.ID) {
		t.Fatal("switch click did not disable the source")
	}
	if !tt.HasText(S("source.disabled")) {
		t.Fatalf("disabled row does not say so: %v", tt.Texts())
	}
	disk, err := store.Open(filepath.Dir(a.settings.Path()))
	if err != nil {
		t.Fatal(err)
	}
	if disk.Get().Enabled(src.ID) {
		t.Fatal("disabled state was not saved")
	}
	sw = sourceAccessSwitch(t, tt, "Cloud")
	if sw.Checked {
		t.Fatal("disabled source switch drew checked")
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	if !a.settings.Get().Enabled(src.ID) {
		t.Fatal("second click did not re-enable the source")
	}
	if a.form.editing != nil {
		t.Fatalf("re-enable click opened the editor: %+v", a.form.editing)
	}
}

func TestConfiguredSourceRowSwitchWorksFromKeyboard(t *testing.T) {
	src := core.Source{ID: "cloud", Kind: core.KindHermes, Name: "Cloud", Remote: true, Addr: "http://127.0.0.1:1"}
	a := settingsSourcesApp(t, settingsRemote, src)
	t.Cleanup(a.Close)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	label := fmt.Sprintf(S("source.accessLabel"), "Cloud")
	if steps := tabTo(tt, label, 80); steps == 0 {
		t.Fatalf("Tab never reached the source switch %q", label)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.settings.Get().Enabled(src.ID) {
		t.Fatal("keyboard activation did not disable the source")
	}
	if a.form.editing != nil {
		t.Fatalf("keyboard switch activation opened the editor: %+v", a.form.editing)
	}
}

func TestConfiguredSourceRowCoversLocalRemoteAndHistoryToggle(t *testing.T) {
	local := core.Source{ID: "local", Kind: core.KindHermes, Name: "Local Hermes", Addr: "http://127.0.0.1:9119"}
	remote := core.Source{ID: "remote", Kind: core.KindHermes, Name: "Remote Hermes", Remote: true, Addr: "http://127.0.0.1:1"}
	historySrc := core.Source{ID: "history", Kind: core.KindPi, Name: "Saved Pi", Addr: "/tmp/history"}
	a := settingsSourcesApp(t, settingsLocal, local, remote, historySrc)
	t.Cleanup(a.Close)
	a.settingsSources = true
	tt := ui.NewTester(a.View, 640, 820)
	tt.Frame()
	for _, name := range []string{"Local Hermes", "Saved Pi"} {
		sw := sourceAccessSwitch(t, tt, name)
		if sw.Bounds.W < TouchTarget || sw.Bounds.H < TouchTarget {
			t.Fatalf("%s switch is %gx%g, want at least %gx%g", name, sw.Bounds.W, sw.Bounds.H, TouchTarget, TouchTarget)
		}
		tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
		tt.Frame()
	}
	for _, id := range []core.SourceID{"local", "history"} {
		if a.settings.Get().Enabled(id) {
			t.Fatalf("%s stayed enabled after its switch was clicked", id)
		}
	}
	if a.form.editing != nil {
		t.Fatalf("row switch opened an editor: %+v", a.form.editing)
	}
}

func TestDisabledSourceIsNotDialedAndEnableReconnects(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	src := core.Source{ID: "remote", Kind: core.KindHermes, Name: "Remote", Remote: true, Addr: srv.URL}
	a := settingsSourcesApp(t, settingsRemote, src)
	t.Cleanup(a.Close)
	s := a.settings.Get()
	s.Access = map[core.SourceID]store.SourceAccess{src.ID: {Disabled: true}}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	a.replaceConnections()
	time.Sleep(40 * time.Millisecond)
	a.drainPending()
	if hits.Load() != 0 {
		t.Fatalf("disabled source was dialed %d times", hits.Load())
	}
	if _, ok := a.client.Conn(src.ID); ok {
		t.Fatal("disabled source was added to the client")
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	sw := sourceAccessSwitch(t, tt, "Remote")
	if sw.Checked {
		t.Fatal("disabled source switch drew checked")
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	waitForApp(t, a, func() bool { return hits.Load() > 0 })
	if !a.settings.Get().Enabled(src.ID) {
		t.Fatal("enable did not save")
	}
	if _, ok := a.client.Conn(src.ID); !ok {
		t.Fatal("enabled source did not reconnect immediately")
	}
}

func TestSourceDisableHidesSessionsSearchAndKeepsCacheThenReenables(t *testing.T) {
	fixture := t.TempDir()
	path := filepath.Join(fixture, "saved.jsonl")
	if err := os.WriteFile(path, []byte("{\"type\":\"session\",\"id\":\"fixture\"}\n{\"type\":\"message\",\"message\":{\"role\":\"user\",\"content\":\"hello from saved history\"}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	src := core.Source{ID: "hist", Kind: core.KindPi, Name: "Saved history", Addr: fixture}
	a := settingsSourcesApp(t, settingsLocal, src)
	t.Cleanup(a.Close)
	a.settingsSources = true
	a.cache = store.OpenCache(filepath.Dir(a.settings.Path()))
	a.replaceConnections()
	waitForApp(t, a, func() bool { return len(a.client.Sessions()) > 0 })
	a.rememberSourceSessions(src.ID)
	if _, ok := a.cache.SourceSessions(src.ID, cacheSourceFingerprint(src)); !ok {
		t.Fatal("test source was not cached before disabling")
	}
	sessions := a.client.Sessions()
	k := sessions[0].Key()
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.inventory.Set(inventoryHistory)
	a.setSidebarQuery("hello")

	tt := ui.NewTester(a.View, 640, 820)
	tt.Frame()
	sw := sourceAccessSwitch(t, tt, "Saved history")
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	if a.settings.Get().Enabled(src.ID) {
		t.Fatal("disable did not save")
	}
	if _, ok := a.client.Conn(src.ID); ok {
		t.Fatal("disabled source remained in the client")
	}
	if len(a.client.Sessions()) != 0 {
		t.Fatalf("disabled source sessions stayed in the client: %v", a.client.Sessions())
	}
	if a.hasSel.Get() {
		t.Fatal("disabling the selected source did not return to the session list")
	}
	if items := a.sidebarSearchResultItems(); len(items) != 0 {
		t.Fatalf("disabled source sessions stayed in search results: %v", items)
	}
	if _, ok := a.cache.SourceSessions(src.ID, cacheSourceFingerprint(src)); !ok {
		t.Fatal("disabling dropped the local session cache")
	}
	sw = sourceAccessSwitch(t, tt, "Saved history")
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()
	waitForApp(t, a, func() bool {
		_, ok := a.client.Conn(src.ID)
		return ok && len(a.client.Sessions()) > 0
	})
}

func TestDisabledSourceDiagnosticsShowDisabledStateNotConnectionError(t *testing.T) {
	src := core.Source{ID: "cloud", Kind: core.KindHermes, Name: "Cloud", Remote: true, Addr: "http://127.0.0.1:1"}
	a := settingsSourcesApp(t, settingsRemote, src)
	t.Cleanup(a.Close)
	s := a.settings.Get()
	s.Access = map[core.SourceID]store.SourceAccess{src.ID: {Disabled: true}}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	a.client.Add(t.Context(), src, func(core.Source) (adapter.Adapter, error) {
		return errorSourceFixture{}, nil
	})
	waitConnState(t, a, src.ID, client.StateError)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click("Cloud · cloud"); err != nil {
		t.Fatalf("open disabled source: %v", err)
	}
	tt.Frame()
	if a.form.editing == nil || a.form.editing.ID != src.ID {
		t.Fatal("source editor did not open")
	}
	if !tt.HasText(S("source.disabled")) || !tt.HasText(S("source.disabledHint")) {
		t.Fatalf("disabled diagnostics missing: %v", tt.Texts())
	}
	if tt.HasText(S("source.unknown")) || tt.HasText(S("source.unreachable")) {
		t.Fatalf("disabled source showed a connection error: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("source.retry")); ok {
		t.Fatal("disabled source offered a retry action")
	}
	if _, ok := tt.AccessByRole(ui.RoleSwitch, fmt.Sprintf(S("source.accessLabel"), "Cloud")); !ok {
		t.Fatal("source row switch disappeared from the list")
	}
	everyKeyTranslated(t, "source.disabled", "source.disabledHint", "source.accessLabel")
}

func TestAndroidConfiguredSourceSwitchLayoutAndToggle(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		for _, width := range []float32{320, 390} {
			t.Run(fmt.Sprintf("%s-%g", lang, width), func(t *testing.T) {
				previousLang := i18n.Get()
				defer i18n.Set(previousLang)
				if lang == "zh" {
					i18n.Set(i18n.ZH)
				} else {
					i18n.Set(i18n.EN)
				}
				src := core.Source{ID: "cloud", Kind: core.KindHermes, Name: "Cloud", Remote: true, Addr: "http://127.0.0.1:1"}
				a := newTestNoSource(t)
				t.Cleanup(a.Close)
				a.platform = "android"
				s := a.settings.Get()
				s.Sources = []core.Source{src}
				if err := a.settings.Save(s); err != nil {
					t.Fatal(err)
				}
				a.openSettings()
				tt := ui.NewTester(a.View, width, 844)
				tt.Frame()
				if err := tt.Click(S("settings.sources")); err != nil {
					t.Fatalf("open sources on phone: %v", err)
				}
				tt.Frame()
				label := fmt.Sprintf(S("source.accessLabel"), "Cloud")
				sw, ok := tt.AccessByRole(ui.RoleSwitch, label)
				if !ok {
					t.Fatalf("phone source row has no %q switch: %v", label, accessSummary(tt))
				}
				if sw.Bounds.W < TouchTarget || sw.Bounds.H < TouchTarget {
					t.Fatalf("phone switch is %gx%g, want at least %gx%g", sw.Bounds.W, sw.Bounds.H, TouchTarget, TouchTarget)
				}
				if sw.Bounds.X < 0 || sw.Bounds.X+sw.Bounds.W > width+0.5 {
					t.Fatalf("phone switch overflows: %+v", sw.Bounds)
				}
				tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
				tt.Frame()
				if a.settings.Get().Enabled(src.ID) {
					t.Fatal("phone switch did not disable the source")
				}
				if a.form.editing != nil {
					t.Fatalf("phone switch opened the editor: %+v", a.form.editing)
				}
				if !tt.HasText(S("source.disabled")) {
					t.Fatalf("disabled source row missing its state: %v", tt.Texts())
				}
				for _, n := range tt.AccessAll() {
					if n.Role == ui.RoleText || n.Role == ui.RoleGroup || n.Role == ui.RoleDialog {
						continue
					}
					if n.Bounds.W <= 0 || n.Bounds.H <= 0 {
						continue
					}
					if n.Bounds.X < -0.5 || n.Bounds.X+n.Bounds.W > width+0.5 {
						t.Errorf("control %q overflows the %g-point phone: %+v", n.Name, width, n.Bounds)
					}
				}
				if !strings.Contains(label, "Cloud") {
					t.Fatalf("switch label %q lacks the source name", label)
				}
			})
		}
	}
}
