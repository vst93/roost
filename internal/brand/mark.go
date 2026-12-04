// Package brand contains Roost's single visual mark.
//
// The application icon and the menu bar icon deliberately use the same embedded
// source artwork. The launcher adds a simple plate and colour; the tray uses the
// mark alone as a one-colour template.
package brand

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	stddraw "image/draw"
	"image/png"
	"sync"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"
)

const iconSize = 1024

// logo.png is the supplied Roost mark, cropped to its visible bounds and kept
// as a transparent master. Every generated icon is a recolour of this asset;
// the launcher and tray can therefore never drift into different geometry.
//
// Source: https://cdn.yopngs.com/2026/12/04/61f97e73-5856-4c8a-8ac7-59be5920df28.png
//
//go:embed logo.png
var logoData []byte

var logoImage = sync.OnceValue(func() image.Image {
	img, err := png.Decode(bytes.NewReader(logoData))
	if err != nil {
		panic("brand: invalid embedded logo: " + err.Error())
	}
	return img
})

var (
	plateColor = color.NRGBA{R: 0xf4, G: 0xb7, B: 0x4a, A: 0xff}
	markColor  = color.NRGBA{R: 0x0b, G: 0x0d, B: 0x12, A: 0xff}
)

// AppIcon returns the square launcher icon. It has one rounded plate and one
// connected mark: there are no dots, letters, or small decorative parts to
// collapse into noise at launcher size.
func AppIcon(size int) image.Image {
	if size < 1 {
		size = iconSize
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fillRoundedPlate(img, plateColor)
	paintLogo(img, markColor)
	return img
}

// MarkPNG returns the same mark used by AppIcon, without a plate. This is for
// template icons such as the macOS menu bar and Linux status area.
func MarkPNG(size int, c color.NRGBA) []byte {
	if size < 1 {
		size = 32
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	paintLogo(img, c)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return buf.Bytes()
}

// WriteAppIcon writes the canonical launcher icon as a PNG.
func WriteAppIcon(w interface{ Write([]byte) (int, error) }) error {
	var buf bytes.Buffer
	if err := png.Encode(&buf, AppIcon(iconSize)); err != nil {
		return err
	}
	_, err := w.Write(buf.Bytes())
	return err
}

func paintLogo(dst *image.NRGBA, c color.NRGBA) {
	src := logoImage()
	bounds := dst.Bounds()
	// The supplied mark is intentionally inset just enough to leave a calm
	// optical margin on a launcher plate and on a 32px tray icon.
	inset := float32(bounds.Dx()) * 0.105
	side := float32(bounds.Dx()) - 2*inset
	sidePx := max(1, int(side))
	d := image.Rect(0, 0, sidePx, sidePx)
	mask := image.NewNRGBA(d)
	xdraw.CatmullRom.Scale(mask, d, src, src.Bounds(), xdraw.Over, nil)
	// Recolour using the source alpha, retaining its soft anti-aliased edge.
	for y := 0; y < d.Dy(); y++ {
		for x := 0; x < d.Dx(); x++ {
			a := mask.NRGBAAt(x, y).A
			if a == 0 {
				continue
			}
			if a == 255 {
				mask.SetNRGBA(x, y, c)
				continue
			}
			alpha := uint16(a) * uint16(c.A) / 255
			mask.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(alpha)})
		}
	}
	stddraw.Draw(dst, image.Rect(int(inset), int(inset), int(inset)+d.Dx(), int(inset)+d.Dy()), mask, image.Point{}, stddraw.Over)
}

func fillRoundedPlate(img *image.NRGBA, c color.NRGBA) {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	// The same optical proportions hold for 1024px launchers and small previews.
	inset := float32(w) * 0.055
	radius := float32(w) * 0.205
	r := vector.NewRasterizer(w, h)
	r.MoveTo(inset+radius, inset)
	r.LineTo(float32(w)-inset-radius, inset)
	r.CubeTo(float32(w)-inset-radius+radius*0.55, inset, float32(w)-inset, inset+radius-radius*0.55, float32(w)-inset, inset+radius)
	r.LineTo(float32(w)-inset, float32(h)-inset-radius)
	r.CubeTo(float32(w)-inset, float32(h)-inset-radius+radius*0.55, float32(w)-inset-radius+radius*0.55, float32(h)-inset, float32(w)-inset-radius, float32(h)-inset)
	r.LineTo(inset+radius, float32(h)-inset)
	r.CubeTo(inset+radius-radius*0.55, float32(h)-inset, inset, float32(h)-inset-radius+radius*0.55, inset, float32(h)-inset-radius)
	r.LineTo(inset, inset+radius)
	r.CubeTo(inset, inset+radius-radius*0.55, inset+radius-radius*0.55, inset, inset+radius, inset)
	r.ClosePath()
	r.DrawOp = stddraw.Src
	mask := image.NewAlpha(img.Bounds())
	r.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	paintMask(img, mask, c)
}

func paintMask(dst *image.NRGBA, mask *image.Alpha, c color.NRGBA) {
	for y := dst.Bounds().Min.Y; y < dst.Bounds().Max.Y; y++ {
		for x := dst.Bounds().Min.X; x < dst.Bounds().Max.X; x++ {
			a := mask.AlphaAt(x, y).A
			if a == 0 {
				continue
			}
			if a == 255 {
				dst.SetNRGBA(x, y, c)
				continue
			}
			// The rasterizer's edge coverage is retained as alpha over a
			// transparent tray or over the opaque launcher plate.
			old := dst.NRGBAAt(x, y)
			fa := float64(a) / 255
			fc := float64(c.A) / 255
			out := fa * fc
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8(float64(c.R)*out + float64(old.R)*(1-out)),
				G: uint8(float64(c.G)*out + float64(old.G)*(1-out)),
				B: uint8(float64(c.B)*out + float64(old.B)*(1-out)),
				A: uint8(float64(c.A)*out + float64(old.A)*(1-out)),
			})
		}
	}
}
