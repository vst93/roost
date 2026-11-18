package main

// The three glass layers as styles the views wear (M155-U2, contract §1).
//
// theme.go owns the numbers (blur, alpha, radius, rim, shade); this file is the
// one place a view gets them, so "which layer is this?" is answered by the call
// a view makes and not by a color literal somewhere in views.go.
//
// What each layer is:
//
//	L1 pane   a frosted column: the sidebar, the transcript's column, the
//	          settings sheet's body. Full-bleed, so no corner radius.
//	L2 card   a raised block on a pane: the composer, a code block, a quote, a
//	          table, a command block, an approval card. Radius 12–20.
//	L3 liquid a control: the send circle, a chip, the selected row, a pressed
//	          button. No blur — a lit rim and a shade, brighter while pressed.
//
// The fill is a vertical gradient carrying alpha (Glass.fill in theme.go), so
// what is behind a layer shows through it. On the web build the same style also
// sets Material, which is what asks the browser for a real backdrop blur; on
// Linux GTK a material is only a translucent surface, so there the tint is what
// a person sees — docs/M155-U2.md §3 says that rather than claiming a blur the
// host does not draw.

import "github.com/egoist/asuka/ui"

// paneFill is an L1 pane's background, full-bleed: no radius, no rim of its
// own, because a pane's rim is the window's edge.
func paneFill(tint ui.Color) ui.Style {
	return ui.Style{
		Background: tint,
		Gradient:   glassPane.fill(tint),
		Material:   glassPane.Material,
	}
}

// paneGlass is an L1 pane with its own edges (the settings sheet's body): the
// same fill, the contract's radius, and the 1px dark rim.
//
// A glass layer is translucent, so it shows what is behind it — and behind the
// settings sheet there is nothing: it is a dialog on its own surface, not a pane
// on the window. A translucent fill there composites to black (M155-U2 found
// this: the whole settings sheet went dark and its words stopped reading). So
// the caller draws the window's own fill under this one — settingsPanel does,
// with one wrapping View — and the sheet's glass is glass over the app, the way
// every other layer is.
func paneGlass(tint ui.Color, radius float32) ui.Style {
	st := paneFill(tint)
	st.CornerRadius = radius
	st.BorderWidth = hairlineWidth
	st.BorderColor = theme.Hairline
	return st
}

// cardGlass is L2: a raised block on a pane. The elevated step, radius 12–20,
// the card's smaller alpha, and the same dark rim.
func cardGlass(tint ui.Color, radius float32) ui.Style {
	return ui.Style{
		Background:   tint,
		Gradient:     glassCard.fill(tint),
		Material:     glassCard.Material,
		CornerRadius: radius,
		BorderWidth:  hairlineWidth,
		BorderColor:  theme.Hairline,
	}
}

// liquidGlass is L3: a control's fill, as a style that follows the pointer's
// pressed state. It is a StyleFunc because the rim brightens while pressed —
// the "折射位移" of §1 drawn as light, never as a moved layout box.
//
// alpha is the tint's opacity (1 for the one filled control, glassLiquid.Alpha
// for a liquid surface such as the selected row).
func liquidGlass(tint ui.Color, alpha, radius float32, pressed func() bool) ui.StyleFunc {
	return func() ui.Style {
		down := pressed != nil && pressed()
		return ui.Style{
			Background:   tint,
			Gradient:     liquidFill(glassLiquid, tint, alpha, down),
			CornerRadius: radius,
		}
	}
}
