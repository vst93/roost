// Package brand contains Roost's single visual mark.
//
// The application icon and the menu bar icon deliberately use the same path.
// The app icon adds a simple plate and colour; the tray uses the mark alone as
// a one-colour template. Keeping the geometry here prevents the two silhouettes
// from drifting apart again.
package brand

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"golang.org/x/image/vector"
)

const iconSize = 1024

var (
	plateColor = color.NRGBA{R: 0x12, G: 0x19, B: 0x27, A: 0xff}
	markColor  = color.NRGBA{R: 0xf4, G: 0xb7, B: 0x4a, A: 0xff}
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
	drawMark(img, markColor)
	return img
}

// MarkPNG returns the same mark used by AppIcon, without a plate. This is for
// template icons such as the macOS menu bar and Linux status area.
func MarkPNG(size int, c color.NRGBA) []byte {
	if size < 1 {
		size = 32
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	drawMark(img, c)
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
	r.DrawOp = draw.Src
	mask := image.NewAlpha(img.Bounds())
	r.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	paintMask(img, mask, c)
}

func drawMark(img *image.NRGBA, c color.NRGBA) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	// A single, quiet silhouette: two lifted shoulders and a rounded cradle.
	// It reads as a bird settling into a roost without relying on eyes, dots, or
	// a letter. The path is shared exactly by the launcher and the tray icon.
	s := float32(w)
	r := vector.NewRasterizer(w, h)
	r.MoveTo(0.145*s, 0.405*s)
	r.CubeTo(0.235*s, 0.465*s, 0.335*s, 0.535*s, 0.425*s, 0.585*s)
	r.CubeTo(0.462*s, 0.606*s, 0.485*s, 0.610*s, 0.500*s, 0.610*s)
	r.CubeTo(0.515*s, 0.610*s, 0.538*s, 0.606*s, 0.575*s, 0.585*s)
	r.CubeTo(0.665*s, 0.535*s, 0.765*s, 0.465*s, 0.855*s, 0.405*s)
	r.CubeTo(0.835*s, 0.615*s, 0.708*s, 0.790*s, 0.500*s, 0.790*s)
	r.CubeTo(0.292*s, 0.790*s, 0.165*s, 0.615*s, 0.145*s, 0.405*s)
	r.ClosePath()
	r.DrawOp = draw.Src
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
