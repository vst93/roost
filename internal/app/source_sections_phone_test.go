package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// Saving a remote source on a phone lands back on the saved list with the new
// connection on screen: the list's identity depends on whether it is shown, so
// leaving the editor shows the list rather than an empty page.
func TestPhoneSaveReturnsToSavedSourceList(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	a.secrets = &testKeys{data: map[string]string{}}
	a.platform = "ios"
	a.openSettings()
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	if err := tt.Click(S("settings.sources")); err != nil {
		t.Fatalf("open sources: %v (%v)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click(S("remote.add")); err != nil {
		t.Fatalf("add remote source: %v (%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	settingsClickField(t, tt, S("settings.name"))
	tt.Type("Edge")
	settingsClickField(t, tt, S("settings.addr"))
	tt.Type("https://fixture.invalid")
	tt.Frame()
	save, ok := tt.AccessByRole(ui.RoleButton, S("settings.save"))
	if !ok {
		t.Fatalf("save button missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: save.Bounds.X + save.Bounds.W/2, Y: save.Bounds.Y + save.Bounds.H/2})
	tt.Frame()
	if a.form.err != nil {
		t.Fatalf("save failed: %v", a.form.err)
	}
	if !a.settingsSources || a.form.editing != nil {
		t.Fatalf("after save sources=%v editing=%v, want the saved list", a.settingsSources, a.form.editing != nil)
	}
	if _, ok := tt.AccessByRole(ui.RoleSwitch, "Edge access"); !ok {
		t.Fatalf("saved source row missing after saving: %v", tt.Texts())
	}

	// Back from the editor also reveals the list that was already mounted.
	tt.ClickAt(ui.Point{X: 60, Y: 650}) // keep pointer away from the header
	src := a.settings.Get().Sources[0]
	a.editSource(src)
	tt.Frame()
	back, ok := tt.AccessByRole(ui.RoleButton, S("settings.returnContent"))
	if !ok {
		t.Fatalf("back button missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: back.Bounds.X + back.Bounds.W/2, Y: back.Bounds.Y + back.Bounds.H/2})
	tt.Frame()
	if !a.settingsSources || a.form.editing != nil {
		t.Fatalf("back sources=%v editing=%v, want the saved list", a.settingsSources, a.form.editing != nil)
	}
	if _, ok := tt.AccessByRole(ui.RoleSwitch, "Edge access"); !ok {
		t.Fatalf("saved source row missing after back: %v", tt.Texts())
	}
	// A phone editor names the source being created in the header.
	a.editSource(core.Source{Kind: core.KindHermes, Remote: true})
	a.form.name.Set("Laptop")
	tt.Frame()
	if _, ok := tt.Find("Laptop"); !ok {
		t.Fatalf("phone header does not name the edited source: %v", tt.Texts())
	}
}

// Deleting a saved source on a phone confirms in the shared sheet and lands
// back on the (now empty) saved list instead of a dead editor page.
func TestPhoneDeleteSourceReturnsToSavedList(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.Close)
	a.secrets = &testKeys{data: map[string]string{}}
	a.platform = "ios"
	src := core.Source{ID: "cloud", Kind: core.KindHermes, Name: "Cloud", Remote: true, Addr: "https://fixture.invalid"}
	s := a.settings.Get()
	s.Sources = []core.Source{src}
	if err := a.settings.Save(s); err != nil {
		t.Fatal(err)
	}
	a.openSettings()
	tt := ui.NewTester(a.View, 390, 844)
	tt.SetInsets(24, 0, 28, 0)
	tt.Frame()
	if err := tt.Click(S("settings.sources")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Cloud · cloud"); err != nil {
		t.Fatalf("saved row: %v (%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	var del ui.AccessInfo
	for i := 0; i < 20; i++ {
		if n, ok := tt.AccessByRole(ui.RoleButton, S("settings.delete")); ok && n.Bounds.W > 0 && n.Bounds.Y < 700 {
			del = n
			break
		}
		tt.Scroll(ui.Point{X: 195, Y: 500}, 0, 300)
		tt.Frame()
	}
	if del.Bounds.W == 0 {
		t.Fatalf("remove button missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: del.Bounds.X + del.Bounds.W/2, Y: del.Bounds.Y + del.Bounds.H/2})
	tt.Frame()
	tt.Advance(MotionDuration * 4)
	tt.Frame()
	if !a.confirm.open {
		t.Fatal("remove did not ask for confirmation")
	}
	confirmBtn, ok := tt.AccessByRole(ui.RoleButton, S("settings.delete"))
	if !ok || !tt.HasText(S("remote.removeHint")) {
		t.Fatalf("phone confirmation sheet missing: %v", tt.Texts())
	}
	// The sheet draws the dialog with its own confirm action; click the one
	// inside the dialog, not the form's remove button behind it.
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == S("settings.delete") && n.Focused {
			confirmBtn = n
			break
		}
	}
	tt.ClickAt(ui.Point{X: confirmBtn.Bounds.X + confirmBtn.Bounds.W/2, Y: confirmBtn.Bounds.Y + confirmBtn.Bounds.H/2})
	tt.Frame()
	if len(a.settings.Get().Sources) != 0 {
		t.Fatalf("source not removed: %+v", a.settings.Get().Sources)
	}
	if !a.settingsSources || a.form.editing != nil {
		t.Fatalf("after deleting sources=%v editing=%v, want the saved list", a.settingsSources, a.form.editing != nil)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("remote.add")); !ok {
		t.Fatalf("empty saved list lost its add action: %v", tt.Texts())
	}
}
