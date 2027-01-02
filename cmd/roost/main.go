// Command roost is the desktop client: where your agents come home to roost.
//
// It reads and answers agents that the person already runs (Hermes, herdr),
// and it never starts one: see docs/PRINCIPLES.md.
package main

import (
	"fmt"
	"log"
	"os"
	"runtime/debug"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/app"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	roostversion "github.com/vst93/roost/internal/version"
)

// version is the fallback for builds that carry no packaged version, such as
// `go build` during development. `mygo build` links mygo.json's version into
// the binary as mygo's package version, and that is what a release reports, so
// the app's own version always agrees with the tag and the installer.
var version = roostversion.Fallback

// appVersion is the version this build reports: the packaged one when the
// build linked it, else the source default. The settings pages read the same
// value so the window and the command line cannot disagree.
func appVersion() string { return roostversion.Current() }

func main() {
	if runTasksDaemonIfAsked() {
		return
	}
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println("Roost", appVersion())
		if bi, ok := debug.ReadBuildInfo(); ok {
			fmt.Println(bi.GoVersion)
		}
		return
	}

	dir, err := configDir()
	if err != nil {
		log.Fatal(err)
	}
	settings, err := store.Open(dir)
	if err != nil {
		// A corrupt settings file must not stop the window: the person can
		// still read their sessions, and the file is left untouched until
		// they save over it deliberately.
		log.Printf("Roost: settings: %v", err)
	}
	local := store.OpenLocal(dir)
	windowStates := newWindowStateStore(dir)
	mygo.App.SetWindowStateStore(windowStates)

	// One instance: a second launch brings the running window forward and hands
	// it its command line, which on Windows and Linux is how a deep link
	// arrives. Without this, a `roost://` link would start a second copy that
	// reads the same settings and fights the first for the same sockets.
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	if err := mygo.App.RegisterURLScheme("roost"); err != nil {
		// Not fatal: the window works without links, and a system that refuses
		// the registration is not a reason to refuse to start.
		log.Printf("Roost: url scheme: %v", err)
	}

	var application *app.App
	// A link that arrived before the window existed waits for it.
	pendingURL := app.CommandLineURL(os.Args)
	mygo.App.OnOpenURL(func(raw string) {
		if application == nil {
			pendingURL = raw
			return
		}
		if !application.HandleURL(raw) {
			log.Printf("Roost: unknown link %q", raw)
		} else {
			log.Printf("Roost: opened %s", raw)
		}
	})
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		if application == nil {
			if u := app.CommandLineURL(args); u != "" {
				pendingURL = u
			}
			return
		}
		application.Restore()
		if u := app.CommandLineURL(args); u != "" {
			if application.HandleURL(u) {
				log.Printf("Roost: opened %s from a second launch", u)
			}
		}
	})
	mygo.App.WhenReady(func() {
		s := settings.Get()
		switch s.Lang {
		case "zh-Hans":
			i18n.Set(i18n.ZH)
		case "en":
			i18n.Set(i18n.EN)
		default:
			if isChinese() {
				i18n.Set(i18n.ZH)
			}
		}
		// The app is made first, then the window, because the view is a
		// function of the app's state: the window keeps the view, and the app
		// keeps the window.
		application = app.New(nil, settings, local)
		win := mygo.NewWindow(mainWindowOptions(ui.View(application.View)))
		application.SetWindow(win)
		trackWindowState(win, windowStates, mainWindowStateKey)
		mygo.App.SetMenu(application.Menu())
		win.OnClosed(func() {
			windowStates.Flush()
			application.Close()
		})
		application.NewTray()
		application.Start()
		// Coming back to the foreground or onto a new network is the moment
		// connections need a nudge: mobile OSes kill sockets while an app is
		// away, and laptops lose Wi-Fi links. Waiting out a backoff made the
		// app look offline long after the network was back.
		mygo.Power.OnResume(func() { application.ResumeConnections() })
		mygo.Network.OnChanged(func(status mygo.NetworkStatus) {
			if status.Online {
				application.ResumeConnections()
			}
		})
		if pendingURL != "" {
			application.HandleURL(pendingURL)
			pendingURL = ""
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// mainWindowStateKey names the main window's remembered state. MyGo stores it
// in the app's data directory beside the settings: the normal bounds, whether
// the window was maximized or full screen, and on Windows the pixel bounds
// alongside the DIPs so displays with different scales restore the right
// place. Linux and macOS use the DIP bounds; off-screen or too-large bounds
// from a disconnected display are fitted back onto a connected one.
const mainWindowStateKey = "main"

// mainWindowOptions is the desktop window's frame. StateKey makes it open where
// it was closed, at its last size, and maximized or full screen as it was;
// mobile and browser builds keep no window state.
func mainWindowOptions(content mygo.Content) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:     "Roost",
		Width:     windowDefaultWidth,
		Height:    windowDefaultHeight,
		MinWidth:  windowMinWidth,
		MinHeight: windowMinHeight,
		StateKey:  mainWindowStateKey,
		// The view draws its own title bar under the window buttons, so
		// the sidebar runs to the top of the window as it does in Codex.
		TitleBarStyle: mygo.TitleBarHidden,
		Content:       content,
	}
}

// isChinese reads the system language, which every platform sets and none of
// them agrees on: a settings file wins over it (see the call site).
func isChinese() bool { return languageIsChinese(os.Getenv) }

// languageIsChinese is the rule, with the environment passed in: four variables
// in priority order, a two-letter tag, and only the "zh" prefix — "zh-Hans",
// "zh_CN.UTF-8" and "zh" all count, while empty, "en" and a one-letter value do
// not, because slicing a shorter string would panic.
//
// The order matters when a system sets several: LANG is the broadest and comes
// first, LANGUAGE is a message list and can be empty, and a person who sets only
// LC_MESSAGES wants that to decide.
func languageIsChinese(getenv func(string) string) bool {
	for _, k := range []string{"LANG", "LC_ALL", "LC_MESSAGES", "LANGUAGE"} {
		v := getenv(k)
		if len(v) >= 2 && v[:2] == "zh" {
			return true
		}
	}
	return false
}
