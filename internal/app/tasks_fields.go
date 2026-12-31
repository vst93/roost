package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) taskOptions(panel ui.Element, build func()) {
	w, h := windowSize()
	a.popoverSurface(panel.Style(s.MaxWidth(w-Space16*2), s.Padding(Space4), s.Radius(RadiusCard), s.Overflow(s.Clip)))
	ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(min(320, h/2))).Children(build)
}

func (a *App) taskOption(item ui.Element, label string, selected bool) {
	item.Label(label).Style(s.Width(s.Fill), s.MinHeight(max(a.actionSize(), float32(34))), s.Padding(0, Space12), s.Align(s.Center), s.Gap(Space8), s.Radius(RadiusControl), s.Checked(s.Background(a.pal.hoverWash())))
	a.popoverItem(item, false, selected).Children(func() {
		ui.Text(label).Style(s.Grow(1), s.MinWidth(0), s.FontSize(FontBodySm), s.TextColor(a.pal.Text), s.SingleLine(true), s.Ellipsis("…"))
		if selected {
			ui.Icon(icon("check")).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(a.pal.AccentText))
		}
	})
}

// Fixed choices use a select so typing cannot leave an invalid value.
func (a *App) taskSelect(label string, value *ui.Signal[string], options func() []string) ui.Element {
	sel := ui.SelectBase(value)
	trigger := sel.Trigger.Label(S(label)).Style(s.MinHeight(a.actionSize()), s.MinWidth(0), s.Padding(0, Space12), s.Gap(Space8), s.Radius(RadiusControl), s.Align(s.Center), s.Pressed(s.Scale(.985)), ui.Animate(colourTransition())).FocusRing(true)
	withGlassMaterial(trigger, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed()).Children(func() {
		ui.Text(func() string { return value.Get() }).Style(s.MinWidth(0), s.Grow(1), s.FontSize(FontBodySm), s.TextColor(a.pal.Text), s.SingleLine(true), s.Ellipsis("…"))
		ui.Icon(icon("chevron-down")).Style(s.Width(Space12), s.Height(Space12), s.NoShrink(true), s.TextColor(a.pal.Text2))
	})
	sel.Popup(func(panel ui.Element) {
		a.taskOptions(panel, func() {
			for _, v := range options() {
				a.taskOption(sel.Item(v), v, v == value.Peek())
			}
		})
	})
	return trigger
}

func (a *App) taskSelectField(label string, value *ui.Signal[string], options func() []string) ui.Element {
	return ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
		a.taskFieldLabel(label)
		a.taskSelect(label, value, options).Style(s.Width(s.Fill), s.Height(TouchTarget))
	})
}

func (a *App) taskFieldLabel(key string) {
	ui.Text(S(key)).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text2))
}

// taskQuietInput is a compact field for optional task settings such as the
// title and priority: no label above it, the placeholder names the field, and
// it stays borderless until hovered or focused so it barely takes space.
func (a *App) taskQuietInput(value *ui.Signal[string]) *ui.TextInputElement {
	h := float32(36)
	if a.phone() {
		h = TouchTarget
	}
	in := a.textInput(value)
	in.Element = in.Element.Style(
		s.Height(h), s.Padding(0, Space8), s.FontSize(FontBodySm),
		s.BorderWidth(1), s.BorderColor(s.Transparent), s.Background(s.Transparent),
		s.Radius(RadiusControl), s.PlaceholderColor(a.pal.Text3),
		s.Hover(s.Background(a.pal.hoverWash())),
		s.Focused(s.BorderColor(a.pal.fieldRim()), s.Background(a.pal.fieldFill())),
		ui.Animate(colourTransition()),
	)
	return in
}

// Branches and models can also be entered when discovery is unavailable.
func (a *App) taskSuggestions(value *ui.Signal[string], options func() []string) *ui.TextInputElement {
	cb := ui.ComboboxBase(value)
	in := cb.Input
	in.Element.Style(a.fieldLook()...).Style(s.Width(s.Fill), s.Height(TouchTarget), s.Padding(0, Space12), s.FontSize(FontInput), s.TextColor(a.pal.Text))
	cb.Popup(func(panel ui.Element) {
		a.taskOptions(panel, func() {
			ui.For(func() []string {
				query := strings.ToLower(cb.Filter())
				var found []string
				for _, v := range options() {
					if strings.Contains(strings.ToLower(v), query) {
						found = append(found, v)
					}
				}
				return found
			}, func(v string) string { return v }, func(v string) { a.taskOption(cb.Item(v), v, false) })
		})
	})
	return in
}
