package app

import (
	"fmt"
	"runtime"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/brand"
	"github.com/vst93/roost/internal/updater"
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
			a.aboutUpdateBlock()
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
				channel := S("about.channelStable")
				if roostversion.IsPrerelease(v) {
					channel = S("about.channelPreview")
				}
				chBadge := ui.Row().Style(style.Padding(Space4, Space8), style.Radius(RadiusPill), style.BorderWidth(1), style.BorderColor(a.pal.Stroke))
				chBadge.Children(func() {
					ui.Text(channel).Style(style.FontSize(FontLabel), style.FontWeight(style.Bold), style.TextColor(a.pal.Text2))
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

// aboutUpdateBlock is the Updates row of the About page: how this install
// updates, the current stage in words, and the actions for that stage. It
// stays one compact block so the About page keeps its data rows in view.
func (a *App) aboutUpdateBlock() {
	ui.Column().Style(style.Padding(Space8, 0), style.Gap(Space8), style.Width(style.Fill)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(Space12), style.Align(style.Start)).Children(func() {
			ui.Text(S("about.updates")).Style(style.FontSize(13), style.TextColor(a.pal.Text), style.NoShrink(true))
			ui.Show(func() bool {
				a.rev.Get()
				return a.updateStatusText() != ""
			}, func() {
				ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4), style.Align(style.Center), style.Justify(style.End)).Children(func() {
					ui.Box().Style(
						style.Width(6), style.Height(6), style.NoShrink(true), style.Radius(RadiusPill),
						style.Dynamic(func() style.Attr { return style.Background(a.updateStatusInk()) }),
					)
					ui.Text(func() string {
						a.rev.Get()
						return a.updateStatusText()
					}).Style(
						style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.35),
						style.TextAlign(style.End), style.Shrink(1), style.MinWidth(0),
					)
				})
			})
		})
		ui.Text(updateKindLabel(a.updateKind())).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.LineHeight(1.4))
		ui.Show(func() bool {
			a.rev.Get()
			return a.updates.phase == updateDownloading
		}, func() {
			ui.Show(func() bool {
				a.rev.Get()
				return a.updates.total > 0
			}, func() { a.updateProgressBar() })
		})
		ui.Show(func() bool {
			a.rev.Get()
			st := a.updates
			return st.assetName != "" && (st.phase == updateAvailable || st.phase == updateDownloading || st.phase == updateReady)
		}, func() {
			ui.Text(func() string {
				a.rev.Get()
				return a.updates.assetName
			}).Style(
				style.Font(MonoCode), style.FontSize(11), style.TextColor(a.pal.Text3),
				style.SingleLine(true), style.Ellipsis("…"),
			)
		})
		a.updateActionRow()
	})
}

// updateProgressBar is the download track under the Updates status line: a
// slim accent fill over a quiet track, drawn from the live stage so progress
// ticks move it without remaking the block.
func (a *App) updateProgressBar() {
	ui.Box().Style(style.Width(style.Fill), style.Height(4), style.Radius(RadiusPill)).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, a.pal.fieldFill(), r.H/2)
		st := a.updates
		if st.total <= 0 || st.downloaded <= 0 {
			return
		}
		fraction := float32(min(float64(st.downloaded)/float64(st.total), 1))
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * fraction, H: r.H}, a.pal.Accent, r.H/2)
	})
}

// updateStatusInk is the status mark colour for the current stage: quiet when
// nothing is known, accent-tinted for progress, green when up to date or ready
// and red when a check or install failed.
func (a *App) updateStatusInk() style.Color {
	switch a.updates.phase {
	case updateFailed:
		return a.pal.Blocked
	case updateAvailable, updateReady:
		return a.pal.Done
	case updateChecking, updateDownloading:
		return a.pal.Working
	default:
		return a.pal.Text3
	}
}

// updateActionRow rebuilds the buttons only when the stage, version or
// install kind changes, so a progress tick does not remake the control under
// the pointer.
func (a *App) updateActionRow() {
	ui.DynamicOn(func() string {
		a.rev.Get()
		st := a.updates
		return fmt.Sprintf("%d:%s:%s:%s:%v", st.phase, st.stage, a.updateKind(), st.available, st.pending != nil)
	}, func(_ string) {
		a.updateButtons()
	})
}

func (a *App) updateButtons() {
	kind := a.updateKind()
	st := a.updates
	ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Wrap(true), style.Align(style.Center)).Children(func() {
		switch {
		case st.phase == updateDownloading:
			cancel := a.settingsButton(S("settings.cancel"))
			cancel.OnClick(func() { a.CancelUpdateInstall() })
		case st.phase == updateReady:
			restart := a.settingsPrimaryButton(S("update.restart"))
			restart.OnClick(func() { a.RestartToUpdate() })
		case st.downloadURL != "" && (st.phase == updateAvailable || st.phase == updateFailed && st.stage == "install"):
			switch kind {
			case updater.KindSelf:
				install := a.settingsPrimaryButton(S("update.install"))
				install.OnClick(func() { a.InstallUpdate() })
			case updater.KindAndroid:
				download := a.settingsPrimaryButton(S("update.installAndroid"))
				download.OnClick(func() { a.OpenUpdateDownload() })
			default:
				if kind.CanDownload() {
					download := a.settingsPrimaryButton(S("update.openDownloads"))
					download.OnClick(func() { a.OpenUpdateDownload() })
				}
			}
		}
		if (st.phase == updateAvailable || st.phase == updateReady) && st.releaseTag != "" {
			notes := a.settingsButton(S("update.releaseNotes"))
			notes.OnClick(func() { a.OpenUpdateReleaseNotes() })
		}
		if kind != updater.KindDev && kind != updater.KindWeb && kind != updater.KindStore {
			check := a.settingsButton(S("update.check"))
			if st.phase == updateChecking || st.phase == updateDownloading || st.phase == updateReady {
				check = check.Disabled(true)
			}
			check.OnClick(func() { a.StartUpdateCheck(true) })
		}
	})
}
