package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
)

// newTest builds an app over a fake source, with no window: the view runs in the
// tester, which clicks and types as a person would.
func newTest(t *testing.T, tweaks ...func(*fake.World)) *App {
	t.Helper()
	return newTestWith(t, func(src core.Source) (adapter.Adapter, error) {
		w := fake.New()
		w.SetSource(src.ID)
		for _, tweak := range tweaks {
			tweak(w)
		}
		return w, nil
	})
}

// newTestWith builds the app over whatever factory the caller wants, so the
// states around a broken connection can be rendered and tested too.
func newTestWith(t *testing.T, factory func(core.Source) (adapter.Adapter, error)) *App {
	t.Helper()
	i18n.Set(i18n.EN)
	dir := t.TempDir()
	settings, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{
		ctx:          t.Context(),
		settings:     settings,
		local:        store.OpenLocal(dir),
		client:       client.New(),
		folded:       map[string]bool{},
		askDrafts:    map[string]string{},
		following:    true,
		sidebarWidth: 288,
	}
	a.pal = Dark()
	a.theme = a.pal.Theme(true)
	a.md.Theme = a.markdownTheme()
	a.client.Subscribe(a.onNotice)
	if factory != nil {
		a.client.Add(a.ctx, core.Source{ID: "demo", Kind: core.KindHermes, Name: "Demo"}, factory)
	}
	return a
}

// newTestOffline builds an app whose only source cannot be reached: what a
// person sees when they open roost before starting their agent.
func newTestOffline(t *testing.T) *App {
	t.Helper()
	// A real Hermes List request fails against an isolated HTTP fixture, not
	// the user's service. No manual loadErr or connection-state assignment.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Hermes service unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	a := newTestNoSource(t)
	src := core.Source{ID: "offline", Kind: core.KindHermes, Name: "Laptop", Addr: server.URL}
	a.client.Add(a.ctx, src, func(core.Source) (adapter.Adapter, error) {
		return hermes.New(hermes.Config{BaseURL: server.URL, SourceID: src.ID}), nil
	})
	waitConnState(t, a, src.ID, client.StateError)
	return a
}

func waitConnState(t *testing.T, a *App, id core.SourceID, want client.State) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if conn, ok := a.client.Conn(id); ok && conn.State == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("source %s did not reach %s", id, want)
}

// newTestNoSource builds an app with nothing connected at all.
func newTestNoSource(t *testing.T) *App {
	t.Helper()
	return newTestWith(t, nil)
}

func TestSidebarPutsNeedsYouFirst(t *testing.T) {
	a := newTest(t)
	groups := a.groups()
	if len(groups) != 3 {
		t.Fatalf("groups = %d", len(groups))
	}
	if groups[0].Bucket != core.BucketNeedsYou {
		t.Errorf("first section = %v", groups[0].Bucket)
	}
}

func TestToastExpires(t *testing.T) {
	a := &App{}
	a.toasts = []toast{{text: "old", at: time.Now().Add(-time.Hour)}}
	if got := a.liveToasts(); len(got) != 0 {
		t.Errorf("an hour-old toast is still showing: %v", got)
	}
	a.toasts = []toast{{text: "new", at: time.Now()}}
	if got := a.liveToasts(); len(got) != 1 {
		t.Errorf("a fresh toast was dropped")
	}
}

func TestErrorsStayLongerThanNotices(t *testing.T) {
	a := &App{}
	a.toasts = []toast{
		{text: "ok", at: time.Now().Add(-6 * time.Second)},
		{text: "bad", at: time.Now().Add(-6 * time.Second), err: true},
	}
	got := a.liveToasts()
	if len(got) != 1 || !got[0].err {
		t.Errorf("toasts = %+v, want only the failure to remain", got)
	}
}

func TestTheLayoutFollowsTheRoomTheWindowHas(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	// A window with room shows the sidebar and the transcript side by side; a
	// phone-width one shows a single pane, which is what a phone has room for.
	narrow := ui.NewTester(a.View, 640, 820)
	narrow.Frame()
	if !narrow.HasText("Needs you") && !narrow.HasText("等你处理") {
		t.Errorf("the narrow layout lost the session list; texts = %q", narrow.Texts())
	}
	wideT := ui.NewTester(a.View, 1240, 820)
	wideT.Frame()
	if !wideT.HasText("roost") {
		t.Errorf("the wide layout lost its name; texts = %q", wideT.Texts())
	}
}

// TestViewRendersWithoutAWindow is the smoke test that keeps the view honest:
// the whole interface builds, in a tester, with no GPU and no window.
func TestViewRendersWithoutAWindow(t *testing.T) {
	a := newTest(t)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("roost") {
		t.Errorf("the window does not show its name; texts = %q", tt.Texts())
	}
	// The settings entry is always reachable, which is how a person gets to
	// their connections.
	if !tt.HasText("Settings") && !tt.HasText("设置") {
		t.Errorf("no settings entry; texts = %q", tt.Texts())
	}
}

// waitSessions lets the fake source's first list arrive.
func waitSessions(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(a.client.Sessions()) > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the fake source never listed its sessions")
}

func TestChoosingASessionOpensItsTranscript(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	// The first session of the first section is the one waiting on a person,
	// which is what the interface puts in reach first.
	groups := a.groups()
	want := groups[0].Rows[0].Session
	if err := tt.Click(want.Title); err != nil {
		t.Fatalf("click %q: %v", want.Title, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if a.hasSel && a.selected.ID == want.ID {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !a.hasSel || a.selected.ID != want.ID {
		t.Fatalf("selected = %+v, want %q", a.selected, want.ID)
	}
	tt.Frame()
	if !tt.HasText(want.Title) {
		t.Errorf("the header does not name the session; texts = %q", tt.Texts())
	}
}

func TestSettingsIsReachableAndComesBack(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(i18n.S("header.settings")); err != nil {
		// The footer entry carries an icon and two spaces; find it by label.
		if err2 := tt.Click("⚙  " + i18n.S("header.settings")); err2 != nil {
			t.Fatalf("settings entry not clickable: %v / %v", err, err2)
		}
	}
	tt.Frame()
	if a.screen != ScreenSettings {
		t.Fatalf("screen = %v, want settings", a.screen)
	}
	for _, label := range []string{i18n.S("local.title"), i18n.S("remote.title"), i18n.S("remote.advanced")} {
		if _, ok := tt.AccessByRole(ui.RoleButton, label); !ok {
			t.Errorf("settings category missing: %s", label)
		}
	}
	if err := tt.Click(i18n.S("settings.done")); err != nil {
		t.Fatalf("done: %v", err)
	}
	tt.Frame()
	if a.screen != ScreenChat {
		t.Errorf("screen = %v after Done", a.screen)
	}
}

func TestLanguageSwitchChangesTheInterface(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText("Language") {
		t.Fatalf("no language control; texts = %q", tt.Texts())
	}
	if err := tt.Click("中文"); err != nil {
		t.Fatalf("click 中文: %v", err)
	}
	tt.Frame()
	if got := i18n.Get(); got != i18n.ZH {
		t.Fatalf("language = %q, want zh", got)
	}
	// The setting is saved, not only applied: a restart must keep it.
	if got := a.settings.Get().Lang; got != "zh-Hans" {
		t.Errorf("saved language = %q", got)
	}
	tt.Frame()
	if !tt.HasText("设置") {
		t.Errorf("the interface did not switch; texts = %q", tt.Texts())
	}
}

func TestThemeSwitchChangesThePalette(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(i18n.S("settings.themeLight")); err != nil {
		t.Fatalf("click light: %v", err)
	}
	tt.Frame()
	if got := a.settings.Get().Theme; got != "light" {
		t.Fatalf("saved theme = %q", got)
	}
	if a.pal.Bg == Dark().Bg {
		t.Error("the palette did not change with the theme")
	}
}

func TestApprovalCardAnswersAndGoesAway(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	// Open the blocked session, which is the one with the pending approval.
	groups := a.groups()
	blocked := groups[0].Rows[0].Session
	a.open(blocked.Key())
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && a.loading {
		time.Sleep(5 * time.Millisecond)
	}
	asks := a.asksOf(blocked.Key())
	if len(asks) != 1 {
		t.Fatalf("asks = %d, want the fixture's one approval", len(asks))
	}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	label := asks[0].Options[0].Label
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v", label, err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(a.asksOf(blocked.Key())) == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("the approval is still pending after it was answered")
}

func TestReadOnlySourceHidesTheComposer(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	groups := a.groups()
	s := groups[0].Rows[0].Session
	a.open(s.Key())
	// Pretend the connection is read-only, as a history source is.
	conn, _ := a.client.Conn(s.Source)
	conn.Caps = core.CapList | core.CapRead
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The badge in the header, and the composer's own sentence about where a
	// reply would go instead: a person must know before typing, not after.
	if !tt.HasText(i18n.S("settings.readonly")) {
		t.Errorf("no read-only badge in the header; texts = %q", tt.Texts())
	}
	if !tt.HasText(i18n.S("composer.readonlyHint")) {
		t.Errorf("the composer does not say where a reply would go; texts = %q", tt.Texts())
	}
}
