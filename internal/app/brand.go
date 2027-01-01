package app

import (
	"image/color"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/brand"
)

// The supplied mark's navy and cream.
var (
	brandNavy      = s.Hex("#14142b")
	brandMarkCream = color.NRGBA{R: 240, G: 230, B: 206, A: 255}
	brandMarkNavy  = color.NRGBA{R: 20, G: 20, B: 43, A: 255}
)

// brandMarkOnDark and brandMarkOnLight are the ring on a transparent field in
// the ink each theme needs, cached because the header is rebuilt on theme
// changes.
var (
	brandMarkOnDark = sync.OnceValue(func() *ui.Bitmap {
		return ui.NewBitmap(brand.MarkImage(128, brandMarkCream))
	})
	brandMarkOnLight = sync.OnceValue(func() *ui.Bitmap {
		return ui.NewBitmap(brand.MarkImage(128, brandMarkNavy))
	})
)

// brandGlass is the brand tile's material. Dark keeps the mark's navy in
// liquid glass under cream rings. Light is clear glass with a cool sky tint
// and a lit white rim: the sidebar's own lens shows through it, so the badge
// stays bright and transparent instead of sitting there as a dark or cream
// chip.
func (p Palette) brandGlass() chromeGlass {
	if p.isLight() {
		return chromeGlass{
			tint:    s.Hex("#cfe2f5").Alpha(.35),
			rim:     s.RGBA(255, 255, 255, .85),
			refract: true,
			clear:   true,
		}
	}
	return chromeGlass{tint: brandNavy.Alpha(.88), rim: s.RGBA(255, 255, 255, .30), refract: true}
}

// brandTile is the sidebar's brand: the ring inside a round pane of liquid
// glass, sized with the inventory capsule it sits beside. The cap is lit from
// above and refracts the sidebar glass behind it, so the mark reads as an
// emblem in the material rather than a sticker on the panel.
func (a *App) brandTile() ui.Element {
	size := a.actionSize() + 2*Space4 // matches the segmented capsule beside it
	tile := ui.Box().Style(
		s.Width(size), s.Height(size), s.NoShrink(true),
		s.Radius(RadiusPill),
	).Material(a.pal.brandGlass())
	tile = glassSheen(tile, a.pal, nil)
	mark := brandMarkOnDark()
	if a.pal.isLight() {
		mark = brandMarkOnLight()
	}
	tile.Children(func() {
		ui.Image(mark).Fit(ui.Cover).Style(
			s.Width(s.Fill), s.Height(s.Fill),
		).Label("roost")
	})
	withTip(tile, "roost")
	return tile
}

// hideLogo reports whether the settings hide the sidebar's brand tile.
func (a *App) hideLogo() bool {
	return a.settings != nil && a.settings.Get().HideLogo
}
