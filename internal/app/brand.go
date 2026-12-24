package app

import (
	"image/color"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/brand"
)

// The two inks of the supplied mark.
var (
	brandNavy  = s.Hex("#14142b")
	brandCream = color.NRGBA{R: 240, G: 230, B: 206, A: 255}
)

// brandMark is the cream ring on a transparent field, cached because the
// sidebar header is rebuilt on window and theme changes.
var brandMark = sync.OnceValue(func() *ui.Bitmap {
	return ui.NewBitmap(brand.MarkImage(128, brandCream))
})

// brandGlass is the brand tile's material: the mark's own navy tinted into
// liquid glass, so the sidebar behind it still bends and lights through the
// lens instead of stopping at a flat sticker.
func (p Palette) brandGlass() chromeGlass {
	tint := brandNavy.Alpha(.88)
	rim := s.RGBA(255, 255, 255, .30)
	if p.isLight() {
		tint = brandNavy.Alpha(.94)
		rim = s.RGBA(255, 255, 255, .55)
	}
	return chromeGlass{tint: tint, rim: rim, refract: true}
}

// brandTile is the sidebar's brand: the cream mark inside a round pane of
// navy liquid glass, sized with the inventory capsule it sits beside. The
// cap is lit from above and refracts the sidebar glass behind it, so the mark
// reads as an emblem in the material rather than a sticker on the panel.
func (a *App) brandTile() ui.Element {
	size := a.actionSize() + 2*Space4 // matches the segmented capsule beside it
	tile := ui.Box().Style(
		s.Width(size), s.Height(size), s.NoShrink(true),
		s.Radius(RadiusPill),
	).Material(a.pal.brandGlass())
	tile = glassSheen(tile, a.pal, nil)
	tile.Children(func() {
		ui.Image(brandMark()).Fit(ui.Cover).Style(
			s.Width(s.Fill), s.Height(s.Fill),
		).Label("roost")
	})
	tile.Tooltip("roost")
	return tile
}
