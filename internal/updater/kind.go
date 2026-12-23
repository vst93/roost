package updater

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

// Kind is how this build is installed, which decides how (or whether) it can
// update itself.
type Kind string

const (
	// KindSelf is a desktop install the app can replace in place: a macOS
	// .app bundle, a portable directory, or a Windows setup installation.
	KindSelf Kind = "self"
	// KindPackage is a desktop install owned by a package manager (deb, rpm,
	// Nix, Snap, flatpak); the system updates it.
	KindPackage Kind = "package"
	// KindAndroid is the side-loaded Android client. It has no in-app
	// installer: it checks the release feed and downloads the new APK.
	KindAndroid Kind = "android"
	// KindStore is a Microsoft Store installation, updated by the Store.
	KindStore Kind = "store"
	// KindDev is an unpackaged development build.
	KindDev Kind = "dev"
	// KindWeb is the browser build, updated with its deployment.
	KindWeb Kind = "web"
	// KindManual is any other unpackaged or unwritable desktop copy; the
	// person downloads the new release.
	KindManual Kind = "manual"
)

// CanSelfUpdate reports whether mygo's signed in-app updater can replace
// this build.
func (k Kind) CanSelfUpdate() bool { return k == KindSelf }

// CanDownload reports whether a newer release can be fetched and opened from
// the app (Android APK or the release page for manual/package builds).
func (k Kind) CanDownload() bool {
	switch k {
	case KindAndroid, KindPackage, KindManual:
		return true
	}
	return false
}

// KindNow classifies the running build.
func KindNow() Kind {
	return classify(runtime.GOOS, mygo.IsDev(), mygo.Updater.Enabled())
}

// classify is the pure part of KindNow, kept separate for tests.
func classify(goos string, dev, selfUpdate bool) Kind {
	if goos == "js" {
		return KindWeb
	}
	if dev {
		return KindDev
	}
	if goos == "android" {
		return KindAndroid
	}
	if goos == "windows" && isWindowsAppsPath(executablePath()) {
		return KindStore
	}
	if selfUpdate {
		return KindSelf
	}
	if goos == "linux" && isPackagePath(executablePath()) {
		return KindPackage
	}
	return KindManual
}

func executablePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		return real
	}
	return exe
}

// isPackagePath reports whether a Linux executable lives under a system or
// package-manager prefix rather than the person's own directory.
func isPackagePath(path string) bool {
	p := "/" + strings.TrimPrefix(strings.ToLower(filepath.ToSlash(path)), "/")
	for _, prefix := range []string{
		"/usr/", "/opt/", "/nix/store/", "/snap/", "/var/lib/flatpak/", "/app/", "/home/linuxbrew/",
	} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func isWindowsAppsPath(path string) bool {
	p := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(path), "\\", "/"))
	return strings.Contains(p, "/windowsapps/")
}
