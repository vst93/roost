package app

import (
	"runtime"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/brand"
	roostversion "github.com/vst93/roost/internal/version"
)

// aboutLogo is the app's own launcher artwork, cached because the About page
// is rebuilt on every theme or language switch.
var aboutLogo = sync.OnceValue(func() *ui.Bitmap {
	return ui.NewBitmap(brand.AppIcon(128))
})

// aboutFields is the About page: the version at the top, the facts that help
// someone identify a build, the project links, and where this device keeps its
// settings and local state.
func (a *App) aboutFields() {
	v := roostversion.Current()
	ui.Column().Style(style.Width(style.Fill), style.MaxWidth(fieldWidth), style.Gap(Space24)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space12)).Children(func() {
			a.aboutHero(v)
			ui.Text(S("about.description")).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.5))
		})
		a.aboutSection("", func() {
			a.aboutInfoRow(S("about.runtime"), runtime.GOOS+" · "+runtime.GOARCH)
			a.aboutInfoRow(S("about.license"), S("about.licenseValue"))
			ui.Column().Style(style.Padding(Space8, 0), style.Gap(Space4)).Children(func() {
				ui.Text(S("about.updates")).Style(style.FontSize(13), style.TextColor(a.pal.Text))
				ui.Text(S("about.updatesHint")).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.4))
			})
		})
		a.aboutSection(S("about.links"), func() {
			a.aboutLink(S("about.repository"), "https://github.com/vst93/roost")
			a.aboutLink(S("about.releases"), "https://github.com/vst93/roost/releases")
			a.aboutLink(S("about.docs"), "https://github.com/vst93/roost#readme")
			a.aboutLink(S("about.issues"), "https://github.com/vst93/roost/issues")
		})
		settingsPath, localPath := "", ""
		if a.settings != nil {
			settingsPath = a.settings.Path()
		}
		if a.local != nil {
			localPath = a.local.Path()
		}
		if settingsPath != "" || localPath != "" {
			a.aboutSection(S("about.data"), func() {
				if settingsPath != "" {
					a.aboutPathRow(S("about.settingsFile"), settingsPath)
				}
				if localPath != "" {
					a.aboutPathRow(S("about.localFile"), localPath)
				}
			})
		}
	})
}

func (a *App) aboutHero(v string) {
	hero := ui.Row().Style(
		style.Width(style.Fill), style.Padding(Space16), style.Gap(Space16), style.Align(style.Center),
		style.Radius(RadiusPanel), style.BorderWidth(1), style.BorderColor(a.pal.Stroke),
	).Material(a.pal.controlGlass())
	hero.Children(func() {
		tile := ui.Box().Style(
			style.Width(56), style.Height(56), style.NoShrink(true), style.Radius(RadiusPanel), style.Overflow(style.Clip),
		)
		tile.Children(func() {
			ui.Image(aboutLogo()).Fit(ui.Cover).Style(style.Width(56), style.Height(56))
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(func() {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Text("roost").Style(style.FontSize(22), style.FontWeight(style.Bold), style.TextColor(a.pal.Text))
				badge := ui.Row().Style(style.Padding(2, Space8), style.Radius(RadiusPill), style.Background(a.pal.AccentTint))
				badge.Children(func() {
					ui.Textf(S("about.version"), v).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.TextColor(a.pal.AccentText))
				})
			})
			ui.Text(S("about.tagline")).Style(style.FontSize(13), style.TextColor(a.pal.Text2))
		})
	})
}

func (a *App) aboutSection(title string, body func()) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
		if title != "" {
			a.preferenceSectionHeading(title)
		}
		ui.Column().Style(
			style.Width(style.Fill), style.Padding(Space4, Space12), style.Radius(RadiusCard),
			style.BorderWidth(1), style.BorderColor(a.pal.Stroke),
		).Children(func() {
			ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(body)
		})
	})
}

func (a *App) aboutInfoRow(label, value string) {
	ui.Row().Style(style.MinHeight(44), style.Padding(Space8, 0), style.Gap(Space12), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.Grow(1))
		ui.Text(value).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.TextAlign(style.End)).Selectable()
	})
}

func (a *App) aboutLink(label, target string) {
	b := ui.ButtonBase().Label(label).Tooltip(target).Style(
		style.Width(style.Fill),
		style.MinHeight(max(a.actionSize(), settingsControlHeight())),
		style.Padding(Space8, 0),
		style.Gap(Space8),
		style.Align(style.Center),
		style.Justify(style.Start),
		style.Radius(RadiusControl),
		style.Hover(style.Background(a.pal.hoverWash())),
		style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.985)),
		ui.Animate(colourTransition()),
	)
	b.FocusRing(true)
	b.Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.MaxLines(1))
			ui.Text(target).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
		})
		ui.Icon(icon("chevron-right")).Style(style.Width(Space12), style.Height(Space12), style.TextColor(a.pal.Text3), style.NoShrink(true))
	})
	b.OnClick(func() {
		ui.Current().OpenURL(target)
	})
}

func (a *App) aboutPathRow(label, path string) {
	ui.Column().Style(style.Padding(Space8, 0), style.Gap(Space4), style.Width(style.Fill)).Children(func() {
		ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
			ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.Grow(1))
			bareIconSquare("copy", S("about.copyPath")+" · "+label, max(a.actionSize(), settingsControlHeight())).OnClick(func() {
				if err := a.writeClipboard(path); err != nil {
					a.toastErr(err.Error())
					return
				}
				a.toast(S("about.pathCopied"))
			})
		})
		ui.Text(path).Style(
			style.FontSize(11), style.TextColor(a.pal.Text3),
			style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"),
		).Tooltip(path).Selectable()
	})
}
