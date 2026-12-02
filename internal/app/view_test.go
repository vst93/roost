package app

import (
	"fmt"
	"image"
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
		sidebarWidth: SidebarWidth,
	}
	a.pal = Dark()
	a.theme = a.pal.Theme(true)
	a.applyMarkdown()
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
		waitTickOf(a)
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
		waitTickOf(a)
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
		waitTickOf(a)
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
	// The footer entry draws a gear beside the word, so its name is the label
	// on the row rather than a glyph the test could string-match.
	if err := tt.Click(i18n.S("header.settings")); err != nil {
		t.Fatalf("settings entry not clickable: %v", err)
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

// TestLanguageSwitchChangesTheInterface is the rule that the language control
// is reachable and effective from the keyboard: Tab walks the settings form to
// the language group, focusing it scrolls it into the window, and the arrow keys
// switch the interface to Chinese and save it. The group sits below the fold of
// the 820-high form, so the test reaches it the way a person does — by focus,
// not by a pointer click that the window would refuse.
func TestLanguageSwitchChangesTheInterface(t *testing.T) {
	for _, width := range []int{1240, 640} {
		t.Run(fmt.Sprintf("%d", width), func(t *testing.T) {
			a := newTest(t)
			waitSessions(t, a)
			a.openSettings()
			tt := ui.NewTester(a.View, width, 820)
			tt.Frame()
			t.Cleanup(func() { i18n.Set(i18n.EN) })

			// It starts in English: a switch that changes nothing proves nothing.
			if !tt.HasText(S("settings.done")) {
				t.Fatalf("the interface is not English before the switch; texts = %q", tt.Texts())
			}

			steps := tabTo(tt, "English", 40)
			if steps == 0 {
				t.Fatalf("Tab never reached the language group in 40 presses; controls = %v", accessSummary(tt))
			}
			ctrl, ok := tt.Access("English")
			if !ok {
				t.Fatal("the language control is not in the accessibility tree")
			}
			// Focus has to bring it on screen, or the person is answering a
			// control they cannot see.
			if !rectInside(ctrl.Bounds, float32(width), 820) {
				t.Fatalf("focusing did not bring the language control on screen: %+v after %d Tabs", ctrl.Bounds, steps)
			}

			tt.Key(0, ui.KeyRight)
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
			if !tt.HasText(S("settings.language")) {
				t.Errorf("the language label is missing after the switch; texts = %q", tt.Texts())
			}
		})
	}
}

// TestThemeSwitchChangesThePalette is the rule that the theme control really
// repaints: it is reachable by the wheel in the scrollable settings form, the
// window starts dark, and one click makes it light — the whole palette, not
// just one field — and it stays light when settings are closed and reopened.
// It never touches the System segment: headless mygo asks the system for its
// appearance there, which blocks the event loop.
func TestThemeSwitchChangesThePalette(t *testing.T) {
	for _, width := range []int{1240, 640} {
		t.Run(fmt.Sprintf("%d", width), func(t *testing.T) {
			a := newTest(t)
			waitSessions(t, a)
			a.openSettings()
			tt := ui.NewTester(a.View, width, 820)
			tt.Frame()

			// The appearance group is below the fold of the 820-high form, so
			// scroll it into the window the way a person would.
			var light ui.Rect
			scrolls := 0
			for ; scrolls < 10; scrolls++ {
				if r, ok := tt.Find(S("settings.themeLight")); ok && r.W > 0 {
					light = r
					break
				}
				tt.Scroll(float32(width)/2, 400, 0, 120)
				tt.Frame()
			}
			if light.W == 0 {
				r, ok := tt.Find(S("settings.themeLight"))
				t.Fatalf("the Light control is not visible after %d scrolls: found = %v, rect = %+v", scrolls, ok, r)
			}
			if !rectInside(light, float32(width), 820) {
				t.Fatalf("the Light control is not inside the window: %+v", light)
			}

			// Sample before the click, so the repaint can be measured against the
			// frame a person was looking at.
			before := cloneImage(tt.Image())
			// Two depths, because settings is two panes: the sources column is
			// the page's sidebar and takes the deepest grey, the form beside it
			// a step lighter. Which one is at the bottom-left depends on the
			// width — the compact layout hides the column — so the check is
			// that the pixel is one of the dark palette's own surfaces, not
			// that it is one particular one.
			if r, g, b := pixelRGB(before, 1, 819); !isSurfaceOf(Dark(), r, g, b) {
				t.Fatalf("the window does not start dark: bottom-left = (%d,%d,%d), want one of the dark surfaces", r, g, b)
			}

			if err := tt.Click(S("settings.themeLight")); err != nil {
				t.Fatalf("click light: %v", err)
			}
			tt.Frame()
			if got := a.settings.Get().Theme; got != "light" {
				t.Fatalf("saved theme = %q", got)
			}
			if a.pal != Light() {
				t.Error("the palette is not the light one after the switch")
			}
			if ratio := changedRatio(before, tt.Image(), 4); ratio < 0.5 {
				t.Errorf("only %.3f of the sampled pixels changed; the window did not repaint light", ratio)
			}

			// A theme that lives only in memory is not saved: closing and
			// reopening settings must still show it light.
			a.closeSettings()
			a.openSettings()
			tt.Frame()
			if got := a.settings.Get().Theme; got != "light" {
				t.Errorf("the theme did not survive closing settings: %q", got)
			}
			if a.pal != Light() {
				t.Error("the palette reverted after reopening settings")
			}
		})
	}
}

// isSurfaceOf reports whether (r,g,b) is one of the palette's own surfaces, so a
// gate can say "this is painted" without pinning which depth it is.
func isSurfaceOf(p Palette, r, g, b uint8) bool {
	for _, c := range []ui.Color{p.Bg, p.Panel, p.Elevated} {
		if c.R == r && c.G == g && c.B == b {
			return true
		}
	}
	return false
}

// rectInside reports whether r is drawn inside a w×h window.
func rectInside(r ui.Rect, w, h float32) bool {
	return r.W > 0 && r.H > 0 && r.X >= 0 && r.Y >= 0 && r.X+r.W <= w && r.Y+r.H <= h
}

// tabTo focuses the control named name by pressing Tab, as a person without a
// pointer reaches it. It returns the presses it took, or 0 when it never took
// the focus within limit.
func tabTo(tt *ui.Tester, name string, limit int) int {
	for i := 1; i <= limit; i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused(name) {
			return i
		}
	}
	return 0
}

// accessSummary describes what assistive technology sees, for a failure that
// needs to say where a control went.
func accessSummary(tt *ui.Tester) []string {
	var out []string
	for _, n := range tt.AccessAll() {
		out = append(out, fmt.Sprintf("%v %q %+v", n.Role, n.Name, n.Bounds))
	}
	return out
}

// cloneImage copies a frame so a later frame can be compared with it.
func cloneImage(img *image.RGBA) *image.RGBA {
	cp := image.NewRGBA(img.Bounds())
	copy(cp.Pix, img.Pix)
	return cp
}

// pixelRGB is the color of one pixel of a frame.
func pixelRGB(img *image.RGBA, x, y int) (r, g, b uint8) {
	c := img.RGBAAt(x, y)
	return c.R, c.G, c.B
}

// changedRatio is the share of sampled pixels that differ between two frames.
func changedRatio(before, after *image.RGBA, step int) float64 {
	b := before.Bounds()
	changed, total := 0, 0
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			total++
			if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
				changed++
			}
		}
	}
	if total == 0 {
		return 0
	}
	return float64(changed) / float64(total)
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
		waitTickOf(a)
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
		waitTickOf(a)
	}
	t.Error("the approval is still pending after it was answered")
}

func TestReadOnlySourceHidesTheComposer(t *testing.T) {
	a := newTest(t, func(w *fake.World) { w.Limited = core.CapList | core.CapRead })
	waitSessions(t, a)
	groups := a.groups()
	s := groups[0].Rows[0].Session
	a.open(s.Key())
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
