package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// phoneSettingsCard is one semantic group on a phone settings page: a rounded
// surface around only the rows that belong to that group, with the heading
// outside it so the group is named rather than boxed in with its content.
func (a *App) phoneSettingsCard(padY, padX float32, children func()) ui.Element {
	return ui.Column().Style(
		style.Width(style.Fill),
		style.Padding(padY, padX),
		style.Radius(RadiusPanel),
		style.BorderWidth(1),
		style.BorderColor(a.pal.glassRim()),
		style.Overflow(style.Clip),
	).Material(a.pal.glassSurface(.82, .52)).Children(children)
}

// preferenceGroup wraps a group of preference rows in its own card on a
// phone. Desktops already lay settings on a panel, so they keep the rows in
// place without another box around them.
func (a *App) preferenceGroup(children func()) {
	if a.phone() {
		a.phoneSettingsCard(Space4, Space12, children)
		return
	}
	ui.Column().Style(style.Width(style.Fill)).Children(children)
}

// phoneSettingsPageBody is the padded column under a phone settings header.
func (a *App) phoneSettingsPageBody(children func()) {
	ui.Column().Style(
		style.Width(style.Fill),
		style.Padding(Space16, Space16, PhoneDockRoom, Space16),
		style.Gap(Space16),
	).Children(children)
}
