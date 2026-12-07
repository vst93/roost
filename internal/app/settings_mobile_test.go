package app

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
)

func mobileSettingsApp(t *testing.T) *App {
	a := newTestNoSource(t)
	// No discovery or network work in layout tests, including section switches.
	ctx, cancel := context.WithCancel(a.ctx)
	cancel()
	a.ctx = ctx
	a.screen = ScreenSettings
	a.settingsSection = settingsRemote
	a.form = settingsForm{editing: &core.Source{Kind: core.KindHermes, Remote: true}, name: "Original name", addr: "https://fixture.invalid", token: "PRIVATE IN MEMORY", user: "user", pass: "PRIVATE PASSWORD"}
	return a
}

func settingsClickField(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	field, ok := tt.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatal("field missing", label)
	}
	tt.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
}

func TestSettingsMobileFullWidthAndSafeArea(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		for _, size := range [][2]int{{320, 568}, {390, 844}, {520, 460}, {719, 500}, {720, 500}, {1240, 820}} {
			t.Run(fmt.Sprint(lang, size), func(t *testing.T) {
				a := mobileSettingsApp(t)
				i18n.Set(lang)
				tt := ui.NewTester(a.View, size[0], size[1])
				tt.SetInsets(24, 0, 28, 0)
				tt.Frame()
				if _, ok := tt.AccessByRole(ui.RoleButton, S("help.title")); ok {
					t.Fatal("settings header still shows the shortcut guide button")
				}
				field, ok := tt.AccessByRole(ui.RoleTextField, S("settings.name"))
				if !ok {
					t.Fatal("no editable name")
				}
				min := float32(260)
				if size[0] >= 720 {
					min = 380
				}
				if field.Bounds.W < min || field.Bounds.X < 0 || field.Bounds.X+field.Bounds.W > float32(size[0]) {
					t.Fatal("compressed/overflowed form", field.Bounds)
				}
				_, nav := tt.AccessByRole(ui.RoleButton, S("settings.sources"))
				if nav != (size[0] < 720) {
					t.Fatal("wrong responsive navigation", nav)
				}
				if size[0] < 720 {
					if _, ok := tt.AccessByRole(ui.RoleButton, S("remote.advanced")); ok {
						t.Fatal("hidden source pane still exposed")
					}
				}
				if d := os.Getenv("ROOST_SETTINGS_SHOTS"); d != "" {
					os.MkdirAll(d, 0700)
					f, err := os.Create(filepath.Join(d, fmt.Sprintf("settings-%s-%dx%d.png", lang, size[0], size[1])))
					if err != nil {
						t.Fatal(err)
					}
					png.Encode(f, tt.Image())
					f.Close()
				}
			})
		}
	}
	i18n.Set(i18n.EN)
}

func TestSettingsMobileNavigationResizePreservesFormAndUndo(t *testing.T) {
	a := mobileSettingsApp(t)
	a.composer = "KEEP CURRENT DRAFT"
	a.selected = core.SessionKey{Source: "H", ID: "same"}
	a.hasSel = true
	a.local.Update(a.selected, func(s *store.SessionLocal) {
		s.Draft = "SAVED"
		s.Queue = []string{"UNKNOWN"}
		s.QueuePaused = true
		s.QueueSending = true
		s.QueueWait = true
	})
	before, settings, cl, seq := a.local.All(), a.settings.Get(), a.client, a.discovery.seq
	owner := a.form.editing
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	settingsClickField(t, tt, S("settings.name"))
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("UNSAVED NAME")
	tt.Frame()
	tt.Click(S("settings.sources"))
	tt.Frame()
	if !a.settingsSources {
		t.Fatal("sources did not open")
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, S("settings.name")); ok {
		t.Fatal("hidden editor accessible")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.screen != ScreenSettings || a.settingsSources || a.form.name != "UNSAVED NAME" {
		t.Fatal("back discarded form", a.screen, a.settingsSources, a.form.name)
	}
	settingsClickField(t, tt, S("settings.name"))
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if a.form.name != "Original name" {
		t.Fatal("hide/show lost Undo", a.form.name)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("ROTATION VALUE")
	tt.Frame()
	tt.SetSize(900, 500)
	tt.Frame()
	tt.SetSize(390, 844)
	tt.Frame()
	if a.form.editing != owner || a.form.name != "ROTATION VALUE" || a.form.token != "PRIVATE IN MEMORY" || a.form.pass != "PRIVATE PASSWORD" {
		t.Fatal("resize changed working copy")
	}
	tt.Click(S("settings.sources"))
	tt.Frame()
	r, ok := tt.AccessByRole(ui.RoleButton, S("remote.title"))
	if !ok {
		t.Fatal("no remote category")
	}
	tt.ClickAt(r.Bounds.X+r.Bounds.W/2, r.Bounds.Y+r.Bounds.H/2)
	tt.Frame()
	if a.form.editing != owner || a.form.name != "ROTATION VALUE" || a.settingsSources {
		t.Fatal("same section reset form")
	}
	if !reflect.DeepEqual(a.local.All(), before) || !reflect.DeepEqual(a.settings.Get(), settings) || a.client != cl || a.discovery.seq != seq || a.composer != "KEEP CURRENT DRAFT" {
		t.Fatal("layout navigation persisted/reconnected/scanned")
	}
}

func TestSettingsMobileSavedSourcesAndCompactBack(t *testing.T) {
	a := mobileSettingsApp(t)
	src := core.Source{ID: "remote", Kind: core.KindHermes, Name: "Same name", Remote: true, Addr: "https://fixture.invalid"}
	s := a.settings.Get()
	s.Sources = []core.Source{src}
	s.Access = map[core.SourceID]store.SourceAccess{src.ID: {Disabled: true}}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	// Avoid any real credential provider: the form's existing owner is enough.
	a.form.editing = &src
	a.form.name = "UNCHANGED INPUT"
	a.settingsSources = true
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click("Same name · remote"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settingsSources || a.form.name != "UNCHANGED INPUT" {
		t.Fatal("selected row reloaded/discarded editor")
	}
	tt.Click(S("settings.sources"))
	tt.Frame()
	tt.Click(S("settings.returnContent"))
	tt.Frame()
	if a.screen != ScreenSettings || a.settingsSources {
		t.Fatal("back should close source navigation first")
	}
	tt.Click(S("settings.sources"))
	tt.Frame()
	tt.Click(S("remote.title"))
	tt.Frame()
	if a.settingsSection != settingsRemote || a.settingsSources {
		t.Fatal("re-tapping active category should return to its content")
	}
	a.backSettings(true)
	if a.screen != ScreenChat {
		t.Fatal("content back did not close settings")
	}
}

func TestSettingsMobileKeyboardViewportAndTranslations(t *testing.T) {
	a := mobileSettingsApp(t)
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 320, 0)
	tt.Frame()
	field, ok := tt.AccessByRole(ui.RoleTextField, S("settings.name"))
	if !ok || field.Bounds.W < 300 {
		t.Fatal("keyboard compressed width", field.Bounds)
	}
	back, ok := tt.AccessByRole(ui.RoleButton, S("settings.backToChat"))
	if !ok || back.Bounds.Y+back.Bounds.H > 524 {
		t.Fatal("exit under keyboard", back.Bounds)
	}
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		i18n.Set(lang)
		for _, key := range []string{"settings.returnContent", "local.title"} {
			if S(key) == key || S(key) == "" {
				t.Fatal("missing translation", key)
			}
		}
	}
	i18n.Set(i18n.EN)
}

func TestSettingsMobileAdvancedKindAndSingleSafeArea(t *testing.T) {
	a := mobileSettingsApp(t)
	a.settingsSection = settingsAdvanced
	a.form.editing.Remote = false
	tt := ui.NewTester(a.View, 320, 568)
	tt.Frame()
	kind, ok := tt.AccessByRole(ui.RolePopUpButton, S("settings.kind"))
	if !ok {
		t.Fatal("advanced kinds must use compact select")
	}
	tt.ClickAt(kind.Bounds.X+kind.Bounds.W/2, kind.Bounds.Y+kind.Bounds.H/2)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.form.kind != 1 || a.form.editing.Kind != core.KindHerdrTUI {
		t.Fatal("compact select did not update source kind", a.form.kind, a.form.editing.Kind)
	}
	// Actions remain touch-sized even when they require scrolling into view.
	for _, label := range []string{S("settings.test"), S("settings.save")} {
		button, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok || button.Bounds.H < 44 {
			t.Fatal("small settings action", label, button.Bounds)
		}
	}
	// The root already applies phone insets: don't apply them a second time in
	// the shared small-window session list. This uses the actual runtime layout.
	a.screen = ScreenChat
	a.hasSel = false
	a.platform = "ios"
	tt.SetSize(390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	var tab ui.Rect
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleButton && node.Name == S("tab.settings") && node.Bounds.Y > tab.Y {
			tab = node.Bounds
		}
	}
	if bottom := tab.Y + tab.H; bottom < 800 || bottom > 816 {
		t.Fatal("insets duplicated or ignored", tab)
	}
}
