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
	if p.isLight() {
		// A light track cannot be told from the lens above it: the glass shader
		// pushes a pale tint to within a point of the pane behind it. A darker
		// tint gives the capsule the edge the shader will not.
		return chromeGlass{tint: p.Hairline.Alpha(.55), refract: true}
	}
	surface := p.glassSurface(.30, .26)
	surface.rim = ui.Transparent
	return surface
}

func (p Palette) controlGlassHover() chromeGlass {
	return chromeGlass{tint: p.Hover.Alpha(.48)}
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
