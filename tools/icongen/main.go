// Command icongen draws roost's application icon.
//
// It is a program rather than a checked-in binary so the icon can be
// regenerated and reviewed: the shape is code, and a change to it shows up in
// the diff as a change to the drawing.
//
//	go run ./tools/icongen
//
// The mark is a roost: a ring of the flock's perches seen from above, with the
// one bird that came home filled in. It reads at 16px because it is three
// shapes and one accent, and it says what the app does — several agents, one
// place they return to.
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

const size = 1024

func main() {
	out := "icon.png"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	img := draw()
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil && filepath.Dir(out) != "." {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	f, err := os.Create(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("wrote %s (%dx%d)\n", out, size, size)
}

// Palette: the window's own near-black, one accent, one status color. An icon
// that uses a palette the app never shows is a lie about what it looks like.
var (
	bg     = color.NRGBA{0x0B, 0x0B, 0x0C, 0xFF}
	ring   = color.NRGBA{0xED, 0xED, 0xEF, 0xFF}
	muted  = color.NRGBA{0x6C, 0x6C, 0x74, 0xFF}
	accent = color.NRGBA{0xD9, 0xA4, 0x41, 0xFF} // the working amber
)

func draw() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))

	// The plate: a rounded square, as macOS and Windows both draw app icons.
	inset, radius := 40.0, 210.0
	plate := func(x, y float64) bool {
		return roundedSquare(x, y, inset, float64(size)-inset, radius)
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			if plate(fx, fy) {
				img.SetNRGBA(x, y, bg)
			}
		}
	}

	cx, cy := float64(size)/2, float64(size)/2

	// A nest: one thick ring, open at the top where the flock comes in. The
	// opening is what makes it read as a place to return to rather than as a
	// letter O, and it is the only asymmetry in the mark.
	outerR, thick := 296.0, 84.0
	arc(img, cx, cy, outerR, thick, 52*math.Pi/180, 308*math.Pi/180, ring, plate)

	// Three perches sit on the rim: the agents, in the places they hold. They
	// are on the ring rather than joined to the middle, so the mark is a nest
	// with birds on it, not a molecule.
	perch := 44.0
	for _, deg := range []float64{150, 215, 280} {
		a := deg * math.Pi / 180
		px := cx + (outerR+thick/2-6)*math.Cos(a)
		py := cy + (outerR+thick/2-6)*math.Sin(a)
		disc(img, px, py, perch, muted, plate)
	}

	// The one that came home: filled, in the working amber, at the center.
	disc(img, cx, cy+18, 104, accent, plate)
	return img
}

// disc fills a circle, antialiased at its edge.
func disc(img *image.NRGBA, cx, cy, r float64, c color.NRGBA, inside func(x, y float64) bool) {
	for y := int(cy - r - 2); y <= int(cy+r+2); y++ {
		for x := int(cx - r - 2); x <= int(cx+r+2); x++ {
			if x < 0 || y < 0 || x >= size || y >= size {
				continue
			}
			fx, fy := float64(x)+0.5, float64(y)+0.5
			if !inside(fx, fy) {
				continue
			}
			d := math.Hypot(fx-cx, fy-cy)
			cov := clamp01(r - d + 0.5)
			if cov <= 0 {
				continue
			}
			blend(img, x, y, c, cov)
		}
	}
}

// arc draws a thick ring segment from one angle to another, antialiased.
func arc(img *image.NRGBA, cx, cy, r, thick, from, to float64, c color.NRGBA, inside func(x, y float64) bool) {
	outer := r + thick/2
	for y := int(cy - outer - 2); y <= int(cy+outer+2); y++ {
		for x := int(cx - outer - 2); x <= int(cx+outer+2); x++ {
			if x < 0 || y < 0 || x >= size || y >= size {
				continue
			}
			fx, fy := float64(x)+0.5, float64(y)+0.5
			if !inside(fx, fy) {
				continue
			}
			dx, dy := fx-cx, fy-cy
			d := math.Hypot(dx, dy)
			// Distance to the ring's centerline, so both edges antialias.
			radial := clamp01(thick/2 - math.Abs(d-r) + 0.5)
			if radial <= 0 {
				continue
			}
			ang := math.Atan2(dy, dx)
			if ang < 0 {
				ang += 2 * math.Pi
			}
			// The opening's edges antialias on the angular axis. The width of
			// that softening is one pixel's worth of angle at this radius, not a
			// fixed number of degrees: a fixed 6 degrees smeared the cut over 31
			// pixels and read as a dark fringe rather than as an edge.
			edge := 1.0 / math.Max(d, 1)
			angular := clamp01(math.Min(ang-from, to-ang)/edge + 0.5)
			blend(img, x, y, c, radial*angular)
		}
	}
}

// line draws a thick segment, antialiased, for the links of the ring.
func line(img *image.NRGBA, x0, y0, x1, y1, w float64, c color.NRGBA, inside func(x, y float64) bool) {
	minX := int(math.Min(x0, x1) - w)
	maxX := int(math.Max(x0, x1) + w)
	minY := int(math.Min(y0, y1) - w)
	maxY := int(math.Max(y0, y1) + w)
	dx, dy := x1-x0, y1-y0
	len2 := dx*dx + dy*dy
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			if x < 0 || y < 0 || x >= size || y >= size {
				continue
			}
			fx, fy := float64(x)+0.5, float64(y)+0.5
			if !inside(fx, fy) {
				continue
			}
			t := ((fx-x0)*dx + (fy-y0)*dy) / len2
			t = math.Max(0, math.Min(1, t))
			px, py := x0+t*dx, y0+t*dy
			d := math.Hypot(fx-px, fy-py)
			cov := clamp01(w/2 - d + 0.5)
			if cov <= 0 {
				continue
			}
			blend(img, x, y, c, cov)
		}
	}
}

// roundedSquare reports whether a point is inside a rounded square.
func roundedSquare(x, y, inset, far, radius float64) bool {
	x0, y0, x1, y1 := inset, inset, far, far
	if x < x0 || y < y0 || x > x1 || y > y1 {
		return false
	}
	// Inside the straight middle of either axis: no corner to consider.
	if (x >= x0+radius && x <= x1-radius) || (y >= y0+radius && y <= y1-radius) {
		return true
	}
	cx := math.Max(x0+radius, math.Min(x1-radius, x))
	cy := math.Max(y0+radius, math.Min(y1-radius, y))
	return math.Hypot(x-cx, y-cy) <= radius
}

// blend composites c over the pixel, with straight (non-premultiplied) alpha.
//
// The plate under it is opaque wherever it was drawn, so a pixel outside the
// plate has alpha 0 and stays untouched: drawing nothing outside the rounded
// square is what keeps its edge clean.
func blend(img *image.NRGBA, x, y int, c color.NRGBA, a float64) {
	if a <= 0 {
		return
	}
	if a > 1 {
		a = 1
	}
	dst := img.NRGBAAt(x, y)
	if dst.A == 0 {
		return // outside the plate: nothing to draw on
	}
	sa := a * float64(c.A) / 255
	da := float64(dst.A) / 255
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return
	}
	mix := func(s, d uint8) uint8 {
		v := (float64(s)*sa + float64(d)*da*(1-sa)) / outA
		return uint8(math.Round(math.Max(0, math.Min(255, v))))
	}
	img.SetNRGBA(x, y, color.NRGBA{
		R: mix(c.R, dst.R), G: mix(c.G, dst.G), B: mix(c.B, dst.B),
		A: dst.A, // the plate is opaque; the mark never adds transparency
	})
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }
