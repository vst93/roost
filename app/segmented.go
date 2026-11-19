package main

// The segmented control, drawn from this design's tokens (M155-U2).
//
// Asuka has ui.Segmented, and it is the platform's control: on Linux it is a
// row of linked GtkToggleButtons, whose label color is GTK's, not ours. On the
// settings panel that put near-black words on the black theme's panel — 1.08:1,
// which is not a dim label but an invisible one — and the appearance picker is
// the one control a person cannot use the app without finding.
//
// So the control is built here instead: a row of pressable Views, each a pill
// whose fill is the L3 liquid layer when it is the selected one and nothing
// when it is not, with the words in this palette's text colors. It is the same
// shape as a ghost button (views.go) for the same reason: a platform button
// keeps the platform's look.

import (
	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"
)

// segmented is a row of options, one selected. `selected` is the index; a press
// writes it through onSelect (the picker's signal).
//
// The words are what a screen reader and the automation read, so the row keeps
// them as Text children rather than as a control's labels: the uitest's Select
// finds a segment by its word either way, and the OCR probes find it on screen.
func segmented(words []string, selected signal.Accessor[int], onSelect func(int)) ui.Node {
	segments := make([]ui.Node, 0, len(words))
	for i, word := range words {
		i, word := i, word
		on := signal.Func(func() bool { return selected.Get() == i })
		// A real button, for the reason views.go's quietButtonWith is one
		// (M169-U5 §3): a View with an OnPress has no AT-SPI action on Linux, so a
		// screen reader could read "English" and not press it. ButtonPlain keeps
		// the design's look — the platform chrome is what M3-H3 removed.
		segments = append(segments, ui.Button(ui.ButtonProps{
			OnPress: func() { onSelect(i) },
			Title:   ui.Val(word),
			Variant: ui.ButtonPlain,
			Style: ui.StyleFunc(func() ui.Style {
				st := ui.Style{
					Padding:      ui.Symmetric(ghostPadV, ghostPadH),
					CornerRadius: radiusRow,
					Align:        ui.AlignCenter,
					Justify:      ui.JustifyCenter,
					Grow:         1,
					Hovered:      hoverFill(),
				}
				if on.Get() {
					// The selected segment is the one lit surface: the L3 layer
					// over the elevated step, so which one is chosen reads from
					// the fill, not only from the words.
					st.Background = theme.Elevated
					st.Gradient = liquidFill(glassLiquid, theme.Elevated, glassLiquid.Alpha, false)
					st.BorderWidth = hairlineWidth
					st.BorderColor = theme.Hairline
					st.Color = theme.Text
				}
				return st
			}),
		}))
	}
	// One row, one hairline box around it: the group reads as one control.
	return ui.View(ui.ViewProps{Style: ui.Style{
		Padding:      ui.All(space1),
		Gap:          space1,
		CornerRadius: radiusCode,
		BorderWidth:  hairlineWidth,
		BorderColor:  theme.Hairline,
		Align:        ui.AlignStretch,
	}},
		ui.Row(ui.Style{Gap: space1, Align: ui.AlignStretch}, segments...),
	)
}
