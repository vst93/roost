package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// herdrGuideState is the startup guide for roost's herdr workflow. Desktop
// builds show the steps for installing herdr on that platform; phones are
// remote clients, so their guide explains the connection without offering a
// local install.
type herdrGuideState struct {
	platform string
	mobile   bool
	status   herdrGuideStatus
}

type herdrGuideStatus struct {
	installed bool
	binary    string
	running   bool
	socket    string
	connected bool
}

type herdrInstallInfo struct {
	platform    string
	labelKey    string
	command     string
	altLabelKey string
	altCommand  string
	hintKey     string
	noteKey     string
}

const herdrInstallDocsURL = "https://herdr.dev/tui/docs/install/"

func herdrInstallFor(platform string) herdrInstallInfo {
	switch platform {
	case "darwin":
		return herdrInstallInfo{
			platform:    "darwin",
			labelKey:    "herdr.platformDarwin",
			command:     "curl -fsSL https://herdr.dev/install.sh | sh",
			altLabelKey: "herdr.altHomebrew",
			altCommand:  "brew install herdr",
			hintKey:     "herdr.stepInstallHint",
			noteKey:     "herdr.installDocsHint",
		}
	case "windows":
		return herdrInstallInfo{
			platform:    "windows",
			labelKey:    "herdr.platformWindows",
			command:     `powershell -ExecutionPolicy Bypass -c "irm https://herdr.dev/install.ps1 | iex"`,
			altLabelKey: "herdr.altWindowsCmd",
			altCommand:  `curl.exe -fsSLo install.cmd https://herdr.dev/install.cmd && install.cmd && del install.cmd`,
			hintKey:     "herdr.stepInstallHintWindows",
			noteKey:     "herdr.installDocsHint",
		}
	default:
		return herdrInstallInfo{
			platform: "linux",
			labelKey: "herdr.platformLinux",
			command:  "curl -fsSL https://herdr.dev/install.sh | sh",
			hintKey:  "herdr.stepInstallHint",
			noteKey:  "herdr.installDocsHint",
		}
	}
}

// detectHerdrStatus looks for the herdr binary and its default socket without
// executing herdr or reading any of its configuration. PATH is scanned with
// os.Stat rather than exec.LookPath so the app never imports the process
// launcher at all.
func detectHerdrStatus(platform, home, socket string, connected bool, getenv func(string) string, stat func(string) (os.FileInfo, error)) herdrGuideStatus {
	status := herdrGuideStatus{socket: socket, connected: connected}
	name := "herdr"
	if platform == "windows" {
		name = "herdr.exe"
	}
	var candidates []string
	if getenv != nil {
		for _, dir := range filepath.SplitList(getenv("PATH")) {
			if dir != "" {
				candidates = append(candidates, filepath.Join(dir, name))
			}
		}
	}
	if filepath.IsAbs(home) {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", name))
		if platform == "windows" {
			candidates = append(candidates,
				filepath.Join(home, "AppData", "Local", "Programs", "herdr", name),
				filepath.Join(home, "scoop", "shims", name),
				filepath.Join(home, ".cargo", "bin", name),
			)
		} else {
			candidates = append(candidates,
				filepath.Join(home, ".cargo", "bin", name),
				filepath.Join(home, ".local", "share", "mise", "shims", name),
			)
		}
	}
	switch platform {
	case "darwin":
		candidates = append(candidates, "/opt/homebrew/bin/"+name, "/usr/local/bin/"+name)
	case "linux":
		candidates = append(candidates, "/usr/local/bin/"+name, "/usr/bin/"+name)
	}
	for _, path := range candidates {
		if stat == nil {
			break
		}
		info, err := stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		if platform != "windows" && info.Mode()&0o111 == 0 {
			continue
		}
		status.installed, status.binary = true, path
		break
	}
	if socket != "" && stat != nil {
		if _, err := stat(socket); err == nil {
			status.running = true
		}
	}
	return status
}

func (a *App) currentPlatform() string {
	if a.platform != "" {
		return a.platform
	}
	return runtime.GOOS
}

func herdrGuideIsMobile(platform string) bool {
	switch platform {
	case "android", "ios", "js":
		return true
	}
	return false
}

func (a *App) herdrGuideStatusNow() herdrGuideStatus {
	platform := a.currentPlatform()
	home, _ := os.UserHomeDir()
	socket := herdrtui.Discover()
	connected := false
	if a.client != nil {
		for _, conn := range a.client.Conns() {
			if conn.State == client.StateConnected && (conn.Source.Kind == core.KindHerdrTUI || conn.Source.Kind == core.KindHerdrCore) {
				connected = true
				break
			}
		}
	}
	return detectHerdrStatus(platform, home, socket, connected, os.Getenv, os.Stat)
}

// openHerdrGuide shows the setup guide without blocking startup work. The
// first-run flag is recorded when the guide closes.
func (a *App) openHerdrGuide() {
	if a.herdrGuide != nil {
		return
	}
	platform := a.currentPlatform()
	g := &herdrGuideState{platform: platform, mobile: herdrGuideIsMobile(platform)}
	if !g.mobile {
		g.status = a.herdrGuideStatusNow()
	}
	a.herdrGuide = g
	a.refresh()
}

func (a *App) refreshHerdrGuide() {
	if a.herdrGuide == nil || a.herdrGuide.mobile {
		return
	}
	a.herdrGuide.status = a.herdrGuideStatusNow()
	a.toast(S("herdr.checked"))
	a.refresh()
}

func (a *App) closeHerdrGuide() {
	if a.herdrGuide == nil {
		return
	}
	a.herdrGuide = nil
	if a.settings != nil && !a.settings.Get().HerdrGuideSeen {
		if err := a.settings.Update(func(st *store.Settings) {
			st.HerdrGuideSeen = true
		}); err != nil {
			a.toastErr(err.Error())
		}
	}
	a.refresh()
}

func (a *App) maybeOpenHerdrGuide() {
	if a == nil || a.win == nil || a.settings == nil {
		return
	}
	if a.settings.Get().HerdrGuideSeen {
		return
	}
	a.openHerdrGuide()
}

func (a *App) herdrGuideOpenLocalServices() {
	a.closeHerdrGuide()
	a.openSettings()
	a.chooseSettingsSection(settingsLocal)
}

func (a *App) herdrGuideOpenRemoteSources() {
	a.closeHerdrGuide()
	a.openSettings()
	a.chooseSettingsSection(settingsRemote)
	if a.phone() {
		// The phone navigates settings as pages: land on the remote source
		// list rather than the editor placeholder behind it.
		a.settingsRoot = false
		a.settingsSources = true
		a.settingsPage = settingsSourcePage
		a.settingsSection = settingsRemote
		a.refresh()
	}
}

func (a *App) copyHerdrCommand(command string) {
	if err := a.writeClipboard(command); err != nil {
		a.toastErr(S("herdr.copyFailed"))
		return
	}
	a.toast(S("herdr.installCopied"))
}

type herdrGuideViewKey struct {
	open      bool
	platform  string
	mobile    bool
	installed bool
	binary    string
	running   bool
	socket    string
	connected bool
}

func (a *App) herdrGuideView() {
	ui.DynamicOn(func() herdrGuideViewKey {
		a.rev.Get()
		g := a.herdrGuide
		if g == nil {
			return herdrGuideViewKey{}
		}
		return herdrGuideViewKey{
			open: true, platform: g.platform, mobile: g.mobile,
			installed: g.status.installed, binary: g.status.binary,
			running: g.status.running, socket: g.status.socket,
			connected: g.status.connected,
		}
	}, func(k herdrGuideViewKey) {
		if !k.open {
			return
		}
		a.herdrGuideBody(k)
	})
}

func (a *App) herdrGuideBody(k herdrGuideViewKey) {
	w, h := windowSize()
	ui.Overlay(func() {
		back := a.overlayBack()
		var panel ui.Element
		back.Children(func() {
			panelW := min(float32(680), w-2*Space16)
			if a.phone() {
				panelW = min(float32(680), w)
			}
			panelH := min(float32(730), max(float32(320), h-2*Space16))
			if a.phone() {
				panelH = max(float32(320), min(float32(760), h-2*Space8))
			}
			panel = a.overlaySurface(ui.Column().Style(
				s.Width(panelW), s.Height(panelH), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel),
			)).Role(ui.RoleDialog).Label(S("herdr.guideTitle")).Children(func() {
				a.herdrGuideHeader(k)
				ui.ScrollView().Key("herdr-guide-body").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(Space16)).Children(func() {
						if k.mobile {
							a.herdrGuideMobile(k)
						} else {
							a.herdrGuideDesktop(k)
						}
					})
				})
				a.herdrGuideFooter(k)
			})
		})
		close := func() { a.closeHerdrGuide() }
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}

func (a *App) herdrGuideHeader(k herdrGuideViewKey) {
	ui.Row().Style(s.Gap(Space12), s.Align(s.Center)).Children(func() {
		tile := ui.Box().Style(
			s.Width(36), s.Height(36), s.NoShrink(true), s.Radius(RadiusControl),
			s.Align(s.Center), s.Justify(s.Center), s.Background(a.pal.AccentTint),
		)
		tile.Children(func() {
			ui.Icon(icon("terminal")).Style(s.Width(18), s.Height(18), s.TextColor(a.pal.AccentText))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
			ui.Text(S("herdr.guideTitle")).Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(a.herdrPlatformLabel(k.platform)).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text3))
		})
		bareIconSquare("close", S("herdr.guideLater"), a.actionSize()).OnClick(func() { a.closeHerdrGuide() })
	})
}

func (a *App) herdrPlatformLabel(platform string) string {
	switch platform {
	case "darwin":
		return S("herdr.platformDarwin")
	case "windows":
		return S("herdr.platformWindows")
	case "linux":
		return S("herdr.platformLinux")
	case "android":
		return S("herdr.platformAndroid")
	case "ios":
		return S("herdr.platformIOS")
	case "js":
		return S("herdr.platformWeb")
	}
	return platform
}

func (a *App) herdrGuideDesktop(k herdrGuideViewKey) {
	ui.Text(S("herdr.guideIntro")).Style(s.FontSize(13), s.TextColor(a.pal.Text2), s.LineHeight(1.55))
	info := herdrInstallFor(k.platform)
	ui.Column().Style(s.Width(s.Fill), s.Padding(Space12), s.Gap(Space12), s.Radius(RadiusCard), s.BorderWidth(1), s.BorderColor(a.pal.Stroke)).Material(a.pal.controlGlass()).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Wrap(true), s.Align(s.Center)).Children(func() {
			a.herdrStatusPill(S("herdr.statusInstalled"), k.installed)
			a.herdrStatusPill(S("herdr.statusRunning"), k.running)
			a.herdrStatusPill(S("herdr.statusConnected"), k.connected)
		})
		if k.installed && k.binary != "" {
			withTip(ui.Textf(S("herdr.detectedAt"), k.binary).Style(s.Font(MonoCode), s.FontSize(FontLabel), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…")), k.binary)
		} else if k.socket != "" && k.running {
			withTip(ui.Text(k.socket).Style(s.Font(MonoCode), s.FontSize(FontLabel), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…")), k.socket)
		}
	})
	ui.Textf(S("herdr.installTitle"), S(info.labelKey)).Style(s.FontSize(FontLabel), s.FontWeight(s.Bold), s.TextColor(a.pal.Text2))
	ui.Column().Style(s.Width(s.Fill), s.Gap(Space16)).Children(func() {
		a.herdrGuideStep(1, S("herdr.stepInstall"), S(info.hintKey), k.installed, func() {
			a.herdrCommandBlock("", info.command)
			if info.altCommand != "" {
				a.herdrCommandBlock(S(info.altLabelKey), info.altCommand)
			}
			ui.Row().Style(s.Gap(Space8), s.Wrap(true), s.Align(s.Center)).Children(func() {
				wordedIconButton("info", S("herdr.altDocs"), 12).Style(s.MinHeight(max(a.actionSize(), settingsControlHeight()))).OnClick(func() {
					ui.Current().OpenURL(herdrInstallDocsURL)
				})
				ui.Text(S(info.noteKey)).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text3), s.Grow(1), s.MinWidth(0))
			})
		})
		a.herdrGuideStep(2, S("herdr.stepLaunch"), S("herdr.stepLaunchHint"), k.running, func() {
			a.herdrCommandBlock("", "herdr")
		})
		a.herdrGuideStep(3, S("herdr.stepConnect"), S("herdr.stepConnectHint"), k.connected, func() {
			if !k.connected {
				a.button(S("herdr.openLocalServices")).Style(s.MinHeight(max(a.actionSize(), settingsControlHeight()))).OnClick(func() {
					a.herdrGuideOpenLocalServices()
				})
			}
		})
	})
	ui.Text(S("herdr.guideFootnote")).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text3), s.LineHeight(1.5))
}

func (a *App) herdrGuideMobile(k herdrGuideViewKey) {
	ui.Text(S("herdr.mobileTitle")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text))
	ui.Text(S("herdr.mobileIntro")).Style(s.FontSize(13), s.TextColor(a.pal.Text2), s.LineHeight(1.55))
	ui.Column().Style(s.Width(s.Fill), s.Padding(Space12), s.Gap(Space12), s.Radius(RadiusCard), s.BorderWidth(1), s.BorderColor(a.pal.Stroke)).Material(a.pal.controlGlass()).Children(func() {
		a.herdrMobileStep("monitor", S("herdr.mobileStep1"), S("herdr.mobileStep1Body"))
		a.herdrMobileStep("remote", S("herdr.mobileStep2"), S("herdr.mobileStep2Body"))
		a.herdrMobileStep("terminal", S("herdr.mobileStep3"), S("herdr.mobileStep3Body"))
	})
	ui.Text(S("herdr.mobileFootnote")).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text3), s.LineHeight(1.5))
}

func (a *App) herdrMobileStep(glyph, title, body string) {
	ui.Row().Style(s.Gap(Space12), s.Align(s.Start)).Children(func() {
		tile := ui.Box().Style(
			s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(RadiusControl),
			s.Align(s.Center), s.Justify(s.Center), s.Background(a.pal.AccentTint),
		)
		tile.Children(func() {
			ui.Icon(icon(glyph)).Style(s.Width(15), s.Height(15), s.TextColor(a.pal.AccentText))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(a.pal.Text))
			ui.Text(body).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.LineHeight(1.5))
		})
	})
}

func (a *App) herdrGuideStep(number int, title, body string, done bool, extra func()) {
	ink, bg := a.pal.Text2, a.pal.Elevated
	if done {
		ink, bg = a.pal.AccentText, a.pal.AccentTint
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(Space12), s.Align(s.Start)).Children(func() {
		badge := ui.Box().Style(
			s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(RadiusPill),
			s.Align(s.Center), s.Justify(s.Center), s.Background(bg),
		)
		badge.Children(func() {
			if done {
				ui.Icon(icon("check")).Style(s.Width(14), s.Height(14), s.TextColor(ink))
			} else {
				ui.Text(fmt.Sprint(number)).Style(s.FontSize(FontLabel), s.FontWeight(s.Bold), s.TextColor(ink))
			}
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space8)).Children(func() {
			ui.Column().Style(s.Gap(Space4)).Children(func() {
				ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(a.pal.Text))
				if body != "" {
					ui.Text(body).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.LineHeight(1.5))
				}
			})
			if extra != nil {
				extra()
			}
		})
	})
}

func (a *App) herdrStatusPill(label string, ok bool) {
	ink, bg := a.pal.Text2, a.pal.Elevated
	glyph := "info"
	if ok {
		ink, bg = a.pal.AccentText, a.pal.AccentTint
		glyph = "check"
	}
	ui.Row().Style(
		s.Gap(Space4), s.Align(s.Center), s.Padding(Space4, Space8), s.Radius(RadiusPill), s.Background(bg),
	).Children(func() {
		ui.Icon(icon(glyph)).Style(s.Width(12), s.Height(12), s.TextColor(ink), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(FontLabel), s.TextColor(ink))
	})
}

func (a *App) herdrCommandBlock(label, command string) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(Space4)).Children(func() {
		if label != "" {
			ui.Text(label).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text3))
		}
		ui.Row().Style(
			s.Width(s.Fill), s.Gap(Space8), s.Align(s.Center), s.Padding(Space8, Space12),
			s.Radius(RadiusControl), s.Background(a.pal.Code), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
		).Children(func() {
			ui.Text(command).Style(s.Font(MonoCode), s.FontSize(12), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0)).Selectable()
			a.button(S("herdr.installCopy")).Style(s.NoShrink(true), s.FontSize(FontLabel)).OnClick(func() {
				a.copyHerdrCommand(command)
			})
		})
	})
}

func (a *App) herdrGuideFooter(k herdrGuideViewKey) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(Space8), s.Wrap(true), s.Align(s.Center), s.Justify(s.End)).Children(func() {
		if k.mobile {
			a.button(S("herdr.mobileConnect")).Style(s.MinHeight(a.tapMin())).OnClick(func() {
				a.herdrGuideOpenRemoteSources()
			})
			a.primaryButton(S("herdr.guideDone")).Style(s.MinHeight(a.tapMin())).OnClick(func() { a.closeHerdrGuide() })
			return
		}
		a.button(S("herdr.checkAgain")).Style(s.MinHeight(a.tapMin())).OnClick(func() {
			a.refreshHerdrGuide()
		})
		a.button(S("herdr.altDocs")).Style(s.MinHeight(a.tapMin())).OnClick(func() {
			ui.Current().OpenURL(herdrInstallDocsURL)
		})
		a.primaryButton(S("herdr.guideDone")).Style(s.MinHeight(a.tapMin())).OnClick(func() { a.closeHerdrGuide() })
	})
}
