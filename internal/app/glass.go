package app

import (
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// chromeGlass is the shared liquid-glass surface for bars, controls and
// floating chips. The tint is deliberately a material colour rather than
// transparent white: white-on-white is invisible in the light theme.
type chromeGlass struct {
	tint        s.Color
	rim         s.Color
	refract     bool
	clear       bool
	clarity     float32
	transparent bool
}

func (p Palette) glassRim() s.Color {
	if p.isLight() {
		return s.Hex("#77839b").Alpha(.32)
	}
	return s.RGBA(255, 255, 255, .18)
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

// phoneHeaderGlass is the liquid glass shared by the phone header's controls:
// the circular sidebar key and the grouped capsule holding the pane switch and
// overflow. Keeping one material here makes the two floating pieces read as
// the same glass lit from the same direction.
func (p Palette) phoneHeaderGlass() chromeGlass {
	return p.glassSurface(.58, .51)
}

func (p Palette) phoneHeaderGlassHover() chromeGlass {
	return p.glassSurface(.73, .66)
}

func (p Palette) phoneHeaderGlassPressed() chromeGlass {
	return p.glassSurface(.44, .38)
}

// phoneHeaderDivider is the hairline between the overflow key and the pane
// switch inside the shared header capsule: present enough to separate the two
// touch regions, faint enough to stay part of the glass rather than a rule.
func (p Palette) phoneHeaderDivider() s.Color {
	if p.isLight() {
		return s.RGBA(0, 0, 0, .10)
	}
	return s.RGBA(255, 255, 255, .12)
}

// phoneChromeLift is the soft, low shadow under the phone's floating glass
// keys and header capsule. It separates them from the blurred top without the
// heavier desktop elevation, which read as a slab on a small control.
func (p Palette) phoneChromeLift(e ui.Element) ui.Element {
	return e.Style(s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: Space8, Spread: 0, Color: p.Shadow.Alpha(.16)}))
}

func (p Palette) chrome() chromeGlass {
	return p.glassSurface(.28, .24)
}

// Controls often sit inside another surface and use a lighter treatment.
func (p Palette) controlGlass() chromeGlass {
	surface := p.glassSurface(.25, .21)
	surface.rim = s.Transparent
	surface.refract = false
	return surface
}

// actionGlass is the neutral decision button on the task detail card: a glass
// face with a rim so the button stays distinct on the card's state tint
// without borrowing the primary accent.
func (p Palette) actionGlass() chromeGlass {
	return p.glassSurface(.52, .34)
}

func (p Palette) actionGlassHover() chromeGlass {
	return p.glassSurface(.64, .46)
}

func (p Palette) actionGlassPressed() chromeGlass {
	surface := p.glassSurface(.46, .30)
	surface.tint = p.Selected.Alpha(.55)
	return surface
}

// dangerGlass is the destructive decision button on the task detail card: a
// quiet danger-tinted glass with a danger rim, so Stop and Cancel read as
// destructive without competing with the accent-filled recommended step.
func (p Palette) dangerGlass() chromeGlass {
	alpha, rim := float32(.14), float32(.34)
	if p.isLight() {
		alpha, rim = .10, .28
	}
	return chromeGlass{tint: p.Danger.Alpha(alpha), rim: p.Danger.Alpha(rim), refract: true}
}

func (p Palette) dangerGlassHover() chromeGlass {
	alpha, rim := float32(.20), float32(.44)
	if p.isLight() {
		alpha, rim = .16, .36
	}
	return chromeGlass{tint: p.Danger.Alpha(alpha), rim: p.Danger.Alpha(rim), refract: true}
}

func (p Palette) dangerGlassPressed() chromeGlass {
	alpha, rim := float32(.26), float32(.52)
	if p.isLight() {
		alpha, rim = .22, .42
	}
	return chromeGlass{tint: p.Danger.Alpha(alpha), rim: p.Danger.Alpha(rim), refract: true}
}

// barSurface is the glass of a bar or an action cluster that sits inside the
// window: the header, its tools and the terminal's actions. It is real glass —
// the same refraction and tone as every other floating surface — with one
// difference: it paints no rim of its own, because a hairline around a control
// this small read as a stray box rather than as light on an edge.
func (p Palette) barSurface() chromeGlass {
	surface := p.glassSurface(.34, .30)
	surface.rim = s.Transparent
	return surface
}

// segmentedTrack is the capsule a row of segments sits in. It is glass like a
// bar, a touch lighter, so the segments read as sitting inside something.
func (p Palette) segmentedTrack() chromeGlass {
	surface := p.glassSurface(.30, .26)
	surface.rim = s.Transparent
	return surface
}

// searchGlass is the recessed glass trough every search field wears. Search is
// a filter, not an action: a floating pane reads as a button hovering over the
// page, so the field is cut into the surface instead. A low dark fill with a
// faint rim, no refraction, and inset shadows (searchWellShadows) doing the
// sinking — the same language as the Tasks sidebar well.
func (p Palette) searchGlass() chromeGlass {
	if p.isLight() {
		return chromeGlass{tint: s.RGBA(0, 0, 0, .055), rim: p.glassRim().Alpha(.16)}
	}
	return chromeGlass{tint: p.Bg.Alpha(.42), rim: s.RGBA(255, 255, 255, .07)}
}

// searchGlassHover is the same trough under the pointer, one wash deeper so
// the field answers the pointer without lifting off the page.
func (p Palette) searchGlassHover() chromeGlass {
	surface := p.searchGlass()
	surface.tint = p.hoverWash().Over(surface.tint)
	surface.rim = p.glassRim().Alpha(.24)
	return surface
}

// searchGlassFocus is the trough while its caret is inside it: a step deeper
// still, with the accent on the rim so the field being typed in is unmistakable
// without turning the well back into a floating pane.
func (p Palette) searchGlassFocus() chromeGlass {
	surface := p.searchGlass()
	surface.tint = p.pressWash().Over(surface.tint)
	surface.rim = p.AccentText.Alpha(.55)
	return surface
}

// searchWellShadows are the two inset edges that make a search field read as
// recessed glass: a dark top lip inside the rim and a light bottom lip
// catching the surface's edge light.
func (p Palette) searchWellShadows() []s.BoxShadow {
	if p.isLight() {
		return []s.BoxShadow{
			{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, .10), Inset: true},
			{Y: -1, Blur: 0, Color: s.RGBA(255, 255, 255, .72), Inset: true},
		}
	}
	return []s.BoxShadow{
		{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, .36), Inset: true},
		{Y: -1, Blur: 0, Color: s.RGBA(255, 255, 255, .06), Inset: true},
	}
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
func (p Palette) hoverWash() s.Color {
	if p.isLight() {
		return s.RGBA(0, 0, 0, .08)
	}
	return s.RGBA(255, 255, 255, .08)
}

// foldedSurface is the inset background of an opened detail body (tool output,
// a terminal screen). Dark uses the code depth; light uses a soft cool grey a
// step off the canvas rather than pure white, which glares under a stack of
// opened rows.
func (p Palette) foldedSurface() s.Color {
	if p.isLight() {
		return s.Hex("#f1f3f8")
	}
	return p.Code
}

// hoverWashOf and pressWashOf are the same rule for the helpers that only have
// a context, not a palette. They read the theme the frame is drawing in.
func hoverWashOf() s.Color {
	c := ui.Current()
	if ui.Untrack(func() bool { return c.Theme().Dark }) {
		return s.RGBA(255, 255, 255, .08)
	}
	return s.RGBA(0, 0, 0, .08)
}

func pressWashOf() s.Color {
	c := ui.Current()
	if ui.Untrack(func() bool { return c.Theme().Dark }) {
		return s.RGBA(255, 255, 255, .13)
	}
	return s.RGBA(0, 0, 0, .13)
}

// pressWash is the same idea, one step further.
func (p Palette) pressWash() s.Color {
	if p.isLight() {
		return s.RGBA(0, 0, 0, .13)
	}
	return s.RGBA(255, 255, 255, .13)
}

func (p Palette) controlGlassPressed() chromeGlass {
	return chromeGlass{tint: p.Selected.Alpha(.65)}
}

// primaryGlass is the footer's Send action: tinted liquid glass rather than a
// flat accent disc. Keeping some transparency lets the material's refraction
// and edge light show through, and the light rim gives the rim its own edge
// in the light theme where PaintMaterial draws it over the glass.
func (p Palette) primaryGlass() chromeGlass {
	alpha, rim := float32(.90), float32(.20)
	if p.isLight() {
		alpha, rim = .92, .32
	}
	return chromeGlass{tint: p.AccentFill.Alpha(alpha), rim: p.OnAccent.Alpha(rim), refract: true}
}

func (p Palette) primaryGlassHover() chromeGlass {
	alpha, rim := float32(.94), float32(.26)
	if p.isLight() {
		alpha, rim = .96, .38
	}
	return chromeGlass{tint: p.AccentHover.Alpha(alpha), rim: p.OnAccent.Alpha(rim), refract: true}
}

func (p Palette) primaryGlassPressed() chromeGlass {
	return chromeGlass{tint: p.AccentHover.Alpha(1), rim: p.OnAccent.Alpha(.16)}
}

// stopGlass is the running turn's action: clear danger-tinted glass with a
// danger ink, not a solid red disc with a contrasting square. A low tint keeps
// the material and the stop glyph calm beside the composer's other glass keys
// while the warm colour still says "running".
func (p Palette) stopGlass() chromeGlass {
	alpha, rim := float32(.24), float32(.42)
	if p.isLight() {
		alpha, rim = .16, .34
	}
	return chromeGlass{tint: p.Danger.Alpha(alpha), rim: p.Danger.Alpha(rim), refract: true}
}

func (p Palette) stopGlassHover() chromeGlass {
	alpha, rim := float32(.32), float32(.56)
	if p.isLight() {
		alpha, rim = .24, .46
	}
	return chromeGlass{tint: p.Danger.Alpha(alpha), rim: p.Danger.Alpha(rim), refract: true}
}

func (p Palette) stopGlassPressed() chromeGlass {
	alpha, rim := float32(.40), float32(.58)
	if p.isLight() {
		alpha, rim = .32, .48
	}
	return chromeGlass{tint: p.Danger.Alpha(alpha), rim: p.Danger.Alpha(rim), refract: true}
}

// stopGlassBusy is the stopping state while the interrupt is in flight: the
// same glass at a lower tint so the spinner carries the change.
func (p Palette) stopGlassBusy() chromeGlass {
	alpha := float32(.18)
	if p.isLight() {
		alpha = .12
	}
	return chromeGlass{tint: p.Danger.Alpha(alpha), rim: p.Danger.Alpha(.30), refract: true}
}

// stopInk is the stop glyph itself: the palette's danger ink on the tinted
// glass, which clears it as a graphic in both themes.
func (p Palette) stopInk() s.Color {
	return p.Danger
}

// glassSheen lays a soft highlight from the top of a glass control down to
// transparency. The material already refracts what is behind it; this is the
// lit-from-above read the composer glass has, shared by the round action keys
// that sit inside it. radius nil follows the control's pill/round shape.
func glassSheen(el ui.Element, p Palette, radius func(ui.Rect) float32) ui.Element {
	return el.Draw(func(pa *ui.Painter, r ui.Rect) {
		if r.W <= 2 || r.H <= 2 {
			return
		}
		top := s.RGBA(255, 255, 255, .16)
		if p.isLight() {
			top = s.RGBA(255, 255, 255, .28)
		}
		rad := min(r.W, r.H) / 2
		if radius != nil {
			rad = radius(r)
		}
		pa.FillGradient(
			ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2},
			ui.LinearGradient{From: top, To: s.RGBA(255, 255, 255, 0), Angle: 180, End: .62},
			rad,
		)
	})
}

// glassSearchRow dresses a search row as a recessed glass trough and returns
// the focus signal to wire to its text input. The row keeps its own layout,
// loses any flat border and background, and gains the material, inset edges
// that sink it into the page, and an accent rim while the caret is inside it.
func (a *App) glassSearchRow(row ui.Element, radius float32) *ui.Signal[bool] {
	focused := ui.NewSignal(false)
	row.Style(s.Radius(radius), s.BorderWidth(0), s.BorderColor(s.Transparent), s.Shadow(a.pal.searchWellShadows()))
	row.MaterialFunc(func() ui.Material {
		if focused.Get() {
			return a.pal.searchGlassFocus()
		}
		return searchGlassMaterial{normal: a.pal.searchGlass(), hover: a.pal.searchGlassHover()}
	})
	return focused
}

func (g chromeGlass) PaintMaterial(p *ui.Painter, bounds ui.Rect, radii [4]float32) {
	tint := g.tint
	if p.Preferences().ReduceTransparency {
		tint.A = 255
		p.FillRadii(bounds, radii, tint)
	} else if g.transparent {
		// The travelling lens is transparent Clear glass, but it still needs the
		// material shader. Clear keeps the backdrop readable while retaining the
		// bezel refraction and the light that travels around its rim. Replacing this
		// with FillRadii makes a clear outline, not liquid glass.
		style := glass.Clear
		if !g.clear {
			style = glass.Regular
		}
		glass.Glass{Style: style, Tint: tint, Clarity: g.clarity}.PaintMaterial(p, bounds, radii)
		return
	} else if g.refract {
		// Read the already-painted Roost frame. Regular glass tones the backdrop;
		// the travelling lens uses Clear so the labels it passes remain visible
		// while the rim still bends and lights the moving surface.
		style := glass.Regular
		if g.clear {
			style = glass.Clear
		}
		glass.Glass{Style: style, Tint: tint, Clarity: g.clarity}.PaintMaterial(p, bounds, radii)
		// The shader lights the rim along the direction of its light source, so
		// the ends perpendicular to it can fall dark. Draw the material's own
		// rim around the whole edge, in both themes: in dark mode it is the
		// only light on those ends, and without it the pane looks cut off.
		if radii[0] != radii[1] || radii[0] != radii[2] || radii[0] != radii[3] {
			return
		}
	} else {
		p.FillRadii(bounds, radii, tint)
	}
	if g.rim.A > 0 {
		p.Border(bounds, g.rim, 1, max(radii[0], max(radii[1], max(radii[2], radii[3]))))
	}
}

// searchGlassMaterial paints a search field's glass by whether the pointer is
// over it, read at paint time, so the row installs no hover handlers of its
// own.
type searchGlassMaterial struct {
	normal, hover chromeGlass
}

func (m searchGlassMaterial) PaintMaterial(p *ui.Painter, bounds ui.Rect, radii [4]float32) {
	g := m.normal
	if p.Hovered() {
		g = m.hover
	}
	g.PaintMaterial(p, bounds, radii)
}

// iconGlassMaterial paints a toolbar icon's glass by its hovered and pressed
// states read at paint time. It does not install OnHover handlers, so the
// control can still own hover for its popover.
type iconGlassMaterial struct {
	normal, hover, press chromeGlass
}

func (m iconGlassMaterial) PaintMaterial(p *ui.Painter, bounds ui.Rect, radii [4]float32) {
	g := m.normal
	if p.Pressed() {
		g = m.press
	} else if p.Hovered() {
		g = m.hover
	}
	g.PaintMaterial(p, bounds, radii)
}

// floatingSurface uses the material's own rim and replaces any toolkit shadow.
func (a *App) floatingSurface(panel ui.Element, surface chromeGlass) ui.Element {
	panel.Style(s.Shadow(s.BoxShadow{}), s.BorderWidth(0), s.BorderColor(s.Transparent))
	return a.pal.Elevation(panel.Material(surface))
}

// tooltipGlass is the hover tooltip's surface: the popover glass one step
// lighter, with a small soft shadow so the card reads as floating without
// carrying a menu's weight.
func (p Palette) tooltipGlass() chromeGlass {
	surface := p.glassSurface(.72, .68)
	surface.rim = p.glassRim().Alpha(.26)
	return surface
}

func (a *App) popoverSurface(panel ui.Element) ui.Element {
	if a.phone() {
		// Phone popovers are opaque centered cards for a smooth transition;
		// a glass surface animating over the whole page stutters on device.
		panel.Style(s.Background(a.pal.Panel), s.BorderWidth(1), s.BorderColor(a.pal.Stroke), s.Shadow(s.BoxShadow{}))
		return panel
	}
	out := a.floatingSurface(panel, a.pal.glassSurface(.68, .64))
	if attrs := popoverEnter(); len(attrs) > 0 {
		out.Style(attrs...)
	}
	return out
}

func (a *App) glassMenuPanel() []s.Attr {
	panel := []s.Attr{s.Padding(Space4), s.Radius(RadiusCard)}
	return append(panel, popoverEnter()...)
}

func (a *App) glassMenuItem() []s.Attr {
	return []s.Attr{s.MinHeight(a.actionSize()), s.Radius(RadiusControl)}
}

func (a *App) glassMenu() ui.PopoverMenuButtonOptions {
	return ui.PopoverMenuButtonOptions{
		Placement: ui.Placement{Side: ui.SideBottom, Align: s.End},
		Panel:     s.Of(a.glassMenuPanel()...),
		Item:      s.Of(a.glassMenuItem()...),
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

// historyGlass is the bar a past prompt shows in above the composer.
//
// It is the popover's material rather than the queue's: a queued message sits inside
// the composer's own face, while a prompt already sent floats over the conversation
// with nothing behind it, and a faint bar over a transcript is a bar a person cannot
// find. Its rim is the material's, so a bar with no panel under it still has an edge.
func (p Palette) historyGlass() chromeGlass {
	return p.glassSurface(.72, .68)
}

// historyGlassHover is the same bar under the pointer, lit the way every other
// control is: a wash of black in the light theme and of white in the dark, over the
// same tint. Raising the bar's own tint instead of washing it made the bar darker on
// both themes, because the tint it raises is a material grey, not light — a hover that
// dims what it is pointing at.
func (p Palette) historyGlassHover() chromeGlass {
	surface := p.historyGlass()
	// The wash is one and a half times the standard step: the bar's own tint is the
	// material, so the wash lands on a face that is already a step above the
	// conversation, and the standard 8% step measured 9/11 points there, under the
	// 12 the rest of the window holds hovers to.
	surface.tint = p.hoverWash().Alpha(1.5).Over(surface.tint)
	return surface
}

// tasksWindowGlass is the desktop Tasks window's own pane. The page behind it
// shows through faintly instead of being replaced by an opaque sheet: the
// material mists and bends the backdrop, and Clarity keeps a pane this large
// readable without turning it into a solid slab of frost. The tint is Panel
// rather than Elevated so the window stays the board's base tone.
func (p Palette) tasksWindowGlass() chromeGlass {
	opacity := float32(.78)
	if p.isLight() {
		opacity = .82
	}
	return chromeGlass{
		tint: p.Panel.Alpha(opacity), rim: p.glassRim(),
		refract: true, clarity: .35,
	}
}

// tasksSidebarWell is the recessed trough the Tasks sidebar sits in. The tasks
// window is already a floating glass pane, so raising the sidebar as a second
// pane made it float twice. This one is cut into the window instead: a flat,
// slightly darker fill with no refraction and no outer shadow, so it reads on
// the window's own layer and the inset shadows do the sinking.
func (p Palette) tasksSidebarWell() chromeGlass {
	if p.isLight() {
		// The window is pale in the light theme, so a low black tint carves a
		// visible step down without turning the sidebar into a grey slab.
		return chromeGlass{tint: s.RGBA(0, 0, 0, .05), rim: s.RGBA(0, 0, 0, .06)}
	}
	return chromeGlass{tint: p.Bg.Alpha(.42), rim: s.RGBA(255, 255, 255, .05)}
}

// tasksSideGroupFill is the raised face a grouped section sits on inside the
// Tasks sidebar well. The well is recessed; the server list and the Inbox and
// Queue views sit a step above it so they read as their own blocks rather than
// more rows of one flat list, in both themes.
func (p Palette) tasksSideGroupFill() s.Color {
	if p.isLight() {
		return p.Bg.Alpha(.70)
	}
	return p.Elevated.Alpha(.48)
}

// tasksSidebarWellShadows are the two inset edges that make the sidebar read
// as recessed glass: a dark top lip inside the rim and a light bottom lip
// catching the window's edge light.
func (p Palette) tasksSidebarWellShadows() []s.BoxShadow {
	if p.isLight() {
		return []s.BoxShadow{
			{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, .08), Inset: true},
			{Y: -1, Blur: 0, Color: s.RGBA(255, 255, 255, .72), Inset: true},
		}
	}
	return []s.BoxShadow{
		{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, .34), Inset: true},
		{Y: -1, Blur: 0, Color: s.RGBA(255, 255, 255, .06), Inset: true},
	}
}

// tasksDrawerGlass is the detail drawer floating over the board. It is closer
// to a dialog than to the sidebar lens because it covers the board while a
// ticket is read, so a little more frost keeps its text clear.
func (p Palette) tasksDrawerGlass() chromeGlass {
	surface := p.glassSurface(.82, .78)
	surface.clarity = .15
	return surface
}

// tasksDialogGlass is the form card floating over the Tasks window.
func (p Palette) tasksDialogGlass() chromeGlass {
	return p.glassSurface(.80, .76)
}

// tasksLaneFill is a board column's recessed trough: lighter over the window in
// the light theme, darker in the dark, so the columns read as channels cut into
// the glass sheet.
func (p Palette) tasksLaneFill() s.Color {
	return p.Bg.Alpha(.42)
}

// tasksCardFill is a ticket card nested in a lane or list. It is a translucent
// raised face rather than a second sheet of refracted glass: the cards are
// dense and sit on the material, and keeping them flat fills lets the board
// scroll smoothly while the window, sidebar and drawer carry the refraction.
func (p Palette) tasksCardFill() s.Color {
	if p.isLight() {
		return p.Elevated.Alpha(.78)
	}
	return p.Elevated.Alpha(.72)
}

// tasksCardHoverFill is the card fill with the same hover wash as every other
// control, composited so the card stays a raised face instead of dropping to a
// bare wash.
func (p Palette) tasksCardHoverFill() s.Color {
	return p.hoverWash().Over(p.tasksCardFill())
}

func (p Palette) tasksCardPressFill() s.Color {
	return p.pressWash().Over(p.tasksCardFill())
}

// switchTrack is the trough a switch's knob slides in.
//
// A switch is a small piece of the same glass: the track is a pane with the material's
// refraction, so the row behind it shows through the way it shows through the header's
// bar, and the knob is glass on glass. Without it the control was two flat fills on a
// panel of real material — the one place in the window where the light stopped.
func (p Palette) switchTrack(on bool) chromeGlass {
	if on {
		surface := p.glassSurface(.30, .26)
		surface.tint = p.AccentFill.Alpha(.92)
		return surface
	}
	return p.glassSurface(.30, .26)
}

// switchKnob is the glass the switch slides: bright, and never tinted by the track it
// sits on, because a knob that took the track's colour would disappear into it when on.
func (p Palette) switchKnob() chromeGlass {
	return p.glassSurface(.92, .88)
}

// chosenRow is the glass under a popover's chosen row.
//
// Not under a segmented control's chosen segment: that track is already the material,
// and a second sheet of it inside read as glass stacked on glass for no reason. A popover
// is different — its rows are on the panel rather than in a trough, so the chosen one has
// to be told apart from the panel it sits on.
func (p Palette) chosenRow() chromeGlass {
	surface := p.glassSurface(.55, .50)
	surface.rim = p.glassRim().Alpha(.20)
	return surface
}

// menuItemHover is a menu row under the pointer.
//
// The panel is glass; a flat wash on it was a hole in the material at the one moment a
// person is looking straight at it. This is the same glass, one step brighter, so the
// row lights up instead of being painted over.
func (p Palette) menuItemHover() chromeGlass {
	return p.glassSurface(.40, .36)
}

// popoverItem is one row of a popover: glass under the pointer, and glass with a mark
// when it is the chosen one.
//
// A popover is a pane of real material, and a flat fill on it was a hole in that
// material at the one moment a person is looking straight at it. Both states are the
// same glass one step brighter, so a row lights up rather than being painted over —
// and the chosen one carries the accent, because "under the pointer" and "this is the
// value" are different facts and must not look the same.
func (a *App) popoverItem(item ui.Element, highlighted, chosen bool) ui.Element {
	item.Style(
		s.Hover(s.Background(a.pal.hoverWash())),
		s.Focused(s.Background(a.pal.hoverWash())),
		s.Pressed(s.Background(a.pal.pressWash()), s.Scale(.985)),
		ui.Animate(colourTransition()),
	)
	switch {
	case chosen:
		surface := a.pal.chosenRow()
		surface.tint = a.pal.Selected.Alpha(.90)
		item.Material(surface)
	case highlighted:
		item.Material(a.pal.menuItemHover())
	}
	return item
}
