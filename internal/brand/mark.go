// Package brand generates Roost's launcher, tray and interface marks from one image.
package brand

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
	"io"
	"sync"

	"golang.org/x/image/draw"
)

const iconSize = 1024

// Source: https://cdn.yopngs.com/2026/12/05/a5212178-c4a9-4e2e-9274-27d53f331865.png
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

// The red channel interpolates from 20 on the navy background to 240 on
// the cream mark. It gives the coverage of the original antialiased edges.
var trayMask = sync.OnceValue(func() *image.Alpha {
	logo := logoImage()
	mask := image.NewAlpha(logo.Bounds())
	var bounds image.Rectangle
	for y := range logo.Bounds().Dy() {
		for x := range logo.Bounds().Dx() {
			r, _, _, _ := logo.At(x, y).RGBA()
			if r >>= 8; r > 20 {
				alpha := uint8(((r-20)*255 + 110) / 220)
				mask.SetAlpha(x, y, color.Alpha{A: alpha})
				bounds = bounds.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return mask.SubImage(bounds).(*image.Alpha)
})

// AppIcon returns the square launcher icon in the supplied colors.
func AppIcon(size int) image.Image {
	if size < 1 {
		size = iconSize
	}
	src := logoImage()
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(img, img.Bounds(), src, src.Bounds(), draw.Src, nil)
	return img
}

// MarkIcon returns the mark on its navy tile, cropped closer than AppIcon so
// the rings stay legible at interface sizes such as the sidebar's brand tile.
func MarkIcon(size int) image.Image {
	if size < 1 {
		size = 64
	}
	src := logoImage()
	mark := trayMask().Bounds()
	side := max(mark.Dx(), mark.Dy())
	// A little air keeps the rings off the tile's rounded corners.
	side += side / 10
	cx, cy := (mark.Min.X+mark.Max.X)/2, (mark.Min.Y+mark.Max.Y)/2
	crop := image.Rect(cx-side/2, cy-side/2, cx+(side+1)/2, cy+(side+1)/2).Intersect(src.Bounds())
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(img, img.Bounds(), src, crop, draw.Src, nil)
	return img
}

// MarkImage returns the mark alone on a transparent background, in c.
func MarkImage(size int, c color.NRGBA) image.Image {
	if size < 1 {
		size = 64
	}
	mask := trayMask()
	inset := size / 10
	markBounds := image.Rect(inset, inset, size-inset, size-inset)
	scaled := image.NewAlpha(markBounds)
	draw.CatmullRom.Scale(scaled, markBounds, mask, mask.Bounds(), draw.Src, nil)
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	draw.DrawMask(img, markBounds, image.NewUniform(c), image.Point{}, scaled, markBounds.Min, draw.Src)
	return img
}

// MarkPNG returns the mark on a transparent background for tray templates.
func MarkPNG(size int, c color.NRGBA) []byte {
	if size < 1 {
		size = 32
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, MarkImage(size, c)); err != nil {
		return nil
	}
	return buf.Bytes()
}

// WriteAppIcon writes the canonical launcher icon as a PNG.
func WriteAppIcon(w io.Writer) error {
	return png.Encode(w, AppIcon(iconSize))
}
