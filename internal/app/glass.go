package app

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// chromeGlass is the shared liquid-glass surface for bars, controls and
// floating chips. The tint is deliberately a material colour rather than
// transparent white: white-on-white is invisible in the light theme.
type chromeGlass struct {
	tint    ui.Color
	rim     ui.Color
	refract bool
}

func (p Palette) glassRim() ui.Color {
	if p.isLight() {
		return ui.Hex("#77839b").Alpha(.32)
	}
	return ui.RGBA(255, 255, 255, .18)
}

// chrome is used by floating bars and grouped controls. It stays translucent
// enough to show the content moving behind it, while the tinted face and rim
// make the material legible on both white and dark canvases.
func (p Palette) glassSurface(light, dark float32) chromeGlass {
	opacity := dark
	if p.isLight() {
		opacity = light
	}
	return chromeGlass{tint: p.Elevated.Alpha(opacity), rim: p.glassRim(), refract: true}
}

func (p Palette) chrome() chromeGlass {
	return p.glassSurface(.28, .24)
}

// Controls often sit inside another surface and use a lighter treatment.
func (p Palette) controlGlass() chromeGlass {
	surface := p.glassSurface(.25, .21)
	surface.rim = ui.Transparent
	surface.refract = false
	return surface
}

// barSurface is the glass of a bar or an action cluster that sits inside the
// window: the header, its tools and the terminal's actions. It is real glass —
// the same refraction and tone as every other floating surface — with one
// difference: it paints no rim of its own, because a hairline around a control
// this small read as a stray box rather than as light on an edge.
func (p Palette) barSurface() chromeGlass {
	surface := p.glassSurface(.34, .30)
	surface.rim = ui.Transparent
	return surface
}

// segmentedTrack is the capsule a row of segments sits in. It is glass like a
// bar, a touch lighter, so the segments read as sitting inside something.
func (p Palette) segmentedTrack() chromeGlass {
	surface := p.glassSurface(.30, .26)
	surface.rim = ui.Transparent
	return surface
}

func (p Palette) controlGlassHover() chromeGlass {
	return chromeGlass{tint: p.hoverWash()}
}

// hoverWash is the tint a control takes under the pointer.
//
// It is a wash, not a palette colour: on a light panel the palette's Hover is
// itself a pale grey, and laying a pale grey over a pale panel lands within
// 1.02 of it — a hover you cannot see. A low-opacity black on light and white
// on dark is the same 1.2 step in both themes, which is what a hover should be.
func (p Palette) hoverWash() ui.Color {
	if p.isLight() {
		return ui.RGBA(0, 0, 0, .08)
	}
	return ui.RGBA(255, 255, 255, .08)
}

// hoverWashOf and pressWashOf are the same rule for the helpers that only have
// a context, not a palette. They read the theme the frame is drawing in.
func hoverWashOf(c *ui.Context) ui.Color {
	if c.Theme().Dark {
		return ui.RGBA(255, 255, 255, .08)
	}
	return ui.RGBA(0, 0, 0, .08)
}

func pressWashOf(c *ui.Context) ui.Color {
	if c.Theme().Dark {
		return ui.RGBA(255, 255, 255, .13)
	}
	return ui.RGBA(0, 0, 0, .13)
}

// pressWash is the same idea, one step further.
func (p Palette) pressWash() ui.Color {
	if p.isLight() {
		return ui.RGBA(0, 0, 0, .13)
	}
	return ui.RGBA(255, 255, 255, .13)
}

func (p Palette) controlGlassPressed() chromeGlass {
	return chromeGlass{tint: p.Selected.Alpha(.65)}
}

func (p Palette) primaryGlass() chromeGlass {
	return chromeGlass{tint: p.AccentFill.Alpha(.94), refract: true}
}

func (p Palette) primaryGlassHover() chromeGlass {
	return chromeGlass{tint: p.AccentHover.Alpha(.96), refract: true}
}

func (p Palette) primaryGlassPressed() chromeGlass {
	return chromeGlass{tint: p.AccentHover.Alpha(1)}
}

func (g chromeGlass) PaintMaterial(p *ui.Painter, bounds ui.Rect, radii [4]float32) {
	tint := g.tint
	if p.Preferences().ReduceTransparency {
		tint.A = 255
		p.FillRadii(bounds, radii, tint)
	} else if g.refract {
		// Read the already-painted Roost frame. MyGo's Regular glass tones
		// the backdrop, refracts at the rim and lights it in theme colours.
		glass.Glass{Tint: tint}.PaintMaterial(p, bounds, radii)
		// Define the edge of light glass against an already bright backdrop.
		if p.Theme().Dark || radii[0] != radii[1] || radii[0] != radii[2] || radii[0] != radii[3] {
			return
		}
	} else {
		p.FillRadii(bounds, radii, tint)
	}
	if g.rim.A > 0 {
		p.Stroke(bounds, g.rim, max(radii[0], max(radii[1], max(radii[2], radii[3]))), 1)
	}
}

// floatingSurface uses the material's own rim and replaces any toolkit shadow.
func (a *App) floatingSurface(panel ui.Element, surface chromeGlass) ui.Element {
	return a.pal.Elevation(panel.NoShadow().Border(0, ui.Transparent).Material(surface))
}

func (a *App) popoverSurface(panel ui.Element) ui.Element {
	return a.floatingSurface(panel, a.pal.glassSurface(.68, .64))
}

func (a *App) glassMenu() ui.PopoverMenuButtonOptions {
	return ui.PopoverMenuButtonOptions{
		At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd,
		Panel: func(panel ui.Element) {
			a.popoverSurface(panel.Padding(Space4).Radius(RadiusCard))
		},
		Item: func(item ui.Element) {
			item.MinHeight(a.actionSize()).Radius(RadiusControl)
		},
	}
}

// queueGlass is the bar a message waits in above the editor.
//
// It is lighter than a control and darker than the composer's own face: a queued
// message is not part of the conversation yet, and it must read as sitting on top of
// the editor rather than inside it.
func (p Palette) queueGlass() chromeGlass {
	surface := p.glassSurface(.34, .30)
	surface.rim = p.glassRim().Alpha(.18)
	return surface
}

// queueGlassHover is the same bar under the pointer, which is how it says it can be
// taken back.
func (p Palette) queueGlassHover() chromeGlass {
	return p.glassSurface(.44, .40)
}
