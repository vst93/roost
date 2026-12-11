//go:build shot

package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSectionHeaderShots(t *testing.T) {
	dir := os.Getenv("ROOST_SHOTS")
	if dir == "" {
		t.Skip("set ROOST_SHOTS to write the screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, scene := range // TestSectionHeaderShots renders the sidebar the user's screenshot shows —
	// herdr, grouped by pane kind, Chinese, light — before and after a section
	// heading style change. It asserts nothing.
	//
	//	ROOST_SHOTS=/tmp/x go test -tags shot ./internal/app -run PMSectionHeader
	[]struct {
		name  string
		dark  bool
		group int
	}{{"section-heading-pane-type-light", false, groupPaneType}, {"section-heading-pane-type-dark", true, groupPaneType}, {"section-heading-workspace-light", false, groupWorkspace}} {
		t.Run(scene.name, func(t *testing.T) {
			i18n.Set(i18n.ZH)
			defer i18n.Set(i18n.EN)
			a := newTestNoSource(t)
			t.Cleanup(a.client.Close)
			a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "herdr"}, func(core.Source) (adapter.Adapter, error) {
				return sectionHeaderFixture{}, nil
			})
			waitForApp(t, a, func() bool {
				return len(a.client.Sessions()) == 6
			})
			a.pal = Light()
			a.theme = Light().Theme(false)
			if scene.dark {
				a.pal = Dark()
				a.theme = Dark().Theme(true)
			}
			a.setInventory(inventoryHerdr)
			a.sidebarNav.grouping = scene.group
			tt := ui.NewTester(a.View, 1240, 820)
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			f, err := os.Create(filepath.Join(dir, scene.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
