// Command roost is the desktop client: where your agents come home to roost.
//
// It reads and answers agents that the person already runs (Hermes, herdr),
// and it never starts one: see docs/PRINCIPLES.md.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/app"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
)

// version is set by the build: -X main.version=…
var version = "0.3.0"

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println("roost", version)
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
		log.Printf("roost: settings: %v", err)
	}
	local := store.OpenLocal(dir)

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
		log.Printf("roost: url scheme: %v", err)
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
			log.Printf("roost: unknown link %q", raw)
		} else {
			log.Printf("roost: opened %s", raw)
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
				log.Printf("roost: opened %s from a second launch", u)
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
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     "roost",
			Width:     1240,
			Height:    820,
			MinWidth:  520,
			MinHeight: 460,
			StateKey:  "main",
			// The view draws its own title bar under the window buttons, so
			// the sidebar runs to the top of the window as it does in Codex.
			TitleBarStyle: mygo.TitleBarHidden,
			// The sidebar is a sheet of frosted glass over the desktop, and
			// the content beside it is opaque: that is the layering the whole
			// interface is built on. The window is transparent so the
			// material shows where the view draws nothing, and the view asks
			// Context.Vibrancy() before leaving the sidebar bare — Linux and
			// Windows before 11 22H2 have no material, and there the sidebar
			// paints its own surface instead.
			Transparent: true,
			Vibrancy:    mygo.VibrancySidebar,
			Content:     ui.View(application.View),
		})
		application.SetWindow(win)
		mygo.App.SetMenu(application.Menu())
		win.OnClosed(func() {
			application.Close()
		})
		application.NewTray()
		application.Start()
		if pendingURL != "" {
			application.HandleURL(pendingURL)
			pendingURL = ""
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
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

// configDir is roost's own directory, and only its own: nothing here writes to
// an agent's configuration.
func configDir() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", err
		}
		dir = filepath.Join(home, ".roost")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}
