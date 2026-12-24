package app

import (
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/brand"
)

// brandMark is the sidebar brand tile's artwork, cached because the header is
// rebuilt on window and theme changes.
var brandMark = sync.OnceValue(func() *ui.Bitmap {
	return ui.NewBitmap(brand.MarkIcon(128))
})

// brandTile is the sidebar's brand, the mark on its own navy tile sized with
// the window's header actions. The artwork speaks for the app where the serif
// wordmark sat before; the label and tooltip keep the name at hand.
func (a *App) brandTile() ui.Element {
	size := a.actionSize()
	tile := ui.Box().Style(
		style.Width(size), style.Height(size), style.NoShrink(true),
		style.Radius(RadiusControl), style.Overflow(style.Clip),
		style.BorderWidth(1), style.BorderColor(a.pal.Stroke),
	).Tooltip("roost")
	tile.Children(func() {
		ui.Image(brandMark()).Fit(ui.Cover).Style(
			style.Width(style.Fill), style.Height(style.Fill),
		).Label("roost")
	})
	return tile
}
