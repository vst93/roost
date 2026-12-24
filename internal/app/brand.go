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
	brandCream = s.Hex("#f0e6ce")
)

var (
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
// liquid glass under cream rings; light flips the pair to a warm cream pane
// with a navy ring, so the badge follows the window's light instead of sitting
// on every theme as the same dark chip.
func (p Palette) brandGlass() chromeGlass {
	if p.isLight() {
		return chromeGlass{tint: brandCream.Alpha(.92), rim: brandNavy.Alpha(.20), refract: true}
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
	tile.Tooltip("roost")
	return tile
}

// hideLogo reports whether the settings ask for the wordmark in place of the
// brand tile.
func (a *App) hideLogo() bool {
	return a.settings != nil && a.settings.Get().HideLogo
}

// brandWordmark is the sidebar identity when the logo tile is hidden.
func (a *App) brandWordmark() ui.Element {
	return ui.Text("roost").Style(
		s.Font(SerifDisplay), s.FontSize(17), s.FontWeight(s.Bold),
		s.TextColor(a.pal.AccentText), s.NoShrink(true),
	)
}
