package app

// In-app update flow.
//
// Version numbers come from internal/version; the desktop self-update is
// mygo's signed updater (UpdateSource = internal/updater's mirror-aware
// source). Android, Windows/macOS installers that cannot replace themselves,
// and package-manager builds all stream the matching release asset through the
// same source with progress inside the About page: Android hands the APK to
// the system installer through a native plugin, desktop builds open the
// downloaded DMG/installer or its Downloads folder.
// Every update check writes at most once a day, remembers the version it
// announced, and never blocks the UI thread: network work runs in goroutines
// and state changes are handed back through a.update.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/updater"
	roostversion "github.com/vst93/roost/internal/version"
)

const (
	updateFirstCheckDelay = 8 * time.Second
	updateCheckEvery      = time.Hour
	updateDateLayout      = "2006-01-02"
)

type updatePhase int

const (
	updateIdle updatePhase = iota
	updateChecking
	updateUpToDate
	updateAvailable
	updateDownloading
	updateInstalling
	updateReady
	updateFailed
	updateUnsupported
)

// updateCandidate is a newer version found by either updater path. self is
// set only when mygo's updater can install it in place.
type updateCandidate struct {
	Version    string
	Notes      string
	self       *mygo.Update
	releaseTag string
	assetName  string
	assetURL   string
}

// updateState is the update UI state. It lives on the UI thread: handlers
// read and change it there, and background work hands its result over with
// a.update.
type updateState struct {
	phase          updatePhase
	stage          string // "check", "download", "install", "permission" or "noInstaller" while failed
	available      string
	releaseTag     string
	assetName      string
	assetURL       string
	downloadedPath string
	downloaded     int64
	total          int64
	pending        *mygo.Update
	cancel         context.CancelFunc
}

// updateHooks lets tests replace the network, system clock, download,
// opening and install steps. Nil fields use the real implementation.
type updateHooks struct {
	kind        updater.Kind
	check       func(context.Context) (*mygo.Update, error)
	latest      func(context.Context, bool) (updater.Release, error)
	install     func(context.Context, *mygo.Update, func(downloaded, total int64)) error
	open        func(string)
	now         func() time.Time
	openAsset   func(context.Context, string) (io.ReadCloser, int64, error)
	installAPK  func(context.Context, string) error
	openPath    func(string) error
	downloadDir func() (string, error)
}

func (a *App) settingsSnapshot() store.Settings {
	if a.settings == nil {
		return store.Defaults()
	}
	return a.settings.Get()
}

func (a *App) updateKind() updater.Kind {
	if a.updateHooks.kind != "" {
		return a.updateHooks.kind
	}
	return updater.KindNow()
}

func (a *App) updateNow() time.Time {
	if a.updateHooks.now != nil {
		return a.updateHooks.now()
	}
	return time.Now()
}

// updateSource is the mirror-aware source for this process. MirrorEnabled
// reads the setting on every request, so flipping the switch applies at once.
// Off means direct GitHub only; on probes GitHub first and falls back to the
// mirrors when it fails or is too slow.
func (a *App) updateSource() updater.Source {
	return updater.Source{
		MirrorEnabled: func() bool {
			return a.settings != nil && a.settings.Get().UpdateMirror
		},
		Route: &a.updateRoute,
	}
}

// resetUpdateRoute forgets the source that last answered, so toggling mirror
// acceleration probes from the start of the new order.
func (a *App) resetUpdateRoute() { a.updateRoute.Reset() }

// effectivePrerelease decides whether checks may offer pre-releases: the
// setting when set, else follow the running build (a preview build keeps
// getting previews; a stable build gets releases only).
func effectivePrerelease(s store.Settings, current string) bool {
	switch s.UpdateChannel {
	case "stable":
		return false
	case "preview":
		return true
	default:
		return roostversion.IsPrerelease(current)
	}
}

// configureUpdates installs the mirror-aware source and channel choice into
// mygo's updater. It runs at startup and whenever the update settings move.
func (a *App) configureUpdates() {
	mygo.Updater.SetSource(a.updateSource())
	mygo.Updater.SetPrereleases(effectivePrerelease(a.settingsSnapshot(), roostversion.Current()))
}

// startUpdateLoop checks once a day after launch (and on waking from sleep or
// a new network), unless automatic checks are off or the build cannot use
// them. The first check is a little after startup so the window comes first.
func (a *App) startUpdateLoop() {
	kind := a.updateKind()
	if kind == updater.KindDev || kind == updater.KindWeb || kind == updater.KindStore {
		return
	}
	if a.ctx == nil {
		return
	}
	mygo.Power.OnResume(func() { a.update(func() { a.onUpdateResume() }) })
	go func() {
		timer := time.NewTimer(updateFirstCheckDelay)
		defer timer.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-timer.C:
				a.autoUpdateCheck()
				timer.Reset(updateCheckEvery)
			}
		}
	}()
}

func (a *App) autoUpdateCheck() {
	a.update(func() { a.StartUpdateCheck(false) })
}

// onUpdateResume is the foreground pass. Android's installer is a separate
// system activity: when roost comes back after opening it (the version is
// still the running one), re-check right away so the person is not stuck on
// a desktop "restart" state. Other kinds keep the once-a-day gate.
func (a *App) onUpdateResume() {
	if a.updateKind() == updater.KindAndroid && a.updates.phase == updateReady {
		a.StartUpdateCheck(true)
		return
	}
	a.StartUpdateCheck(false)
}

func (a *App) saveUpdateSetting(fn func(*store.Settings)) {
	if a.settings == nil {
		return
	}
	if err := a.settings.Update(fn); err != nil {
		log.Printf("roost: saving update settings: %v", err)
	}
}

// OpenUpdates is the menu's Check for Updates: it opens Settings → About,
// where the version, install kind and progress live, and checks right away.
func (a *App) OpenUpdates() {
	a.openSettings()
	a.settingsRoot = false
	a.showPreferences(settingsAboutPage)
	a.StartUpdateCheck(true)
}

// StartUpdateCheck begins a check, from the button (user) or the daily
// background pass. Automatic checks are gated to once per local day; manual
// checks always run and show their result inline on the About page.
func (a *App) StartUpdateCheck(user bool) {
	if a.ctx == nil {
		return
	}
	kind := a.updateKind()
	cur := roostversion.Current()
	s := a.settingsSnapshot()
	running := a.updates.phase == updateChecking || a.updates.phase == updateDownloading || a.updates.phase == updateInstalling
	if running {
		return
	}
	if !user {
		if !s.UpdateAutoCheck || kind == updater.KindDev || kind == updater.KindWeb || kind == updater.KindStore {
			return
		}
		if a.updates.phase == updateAvailable || a.updates.phase == updateReady {
			return
		}
		if s.UpdateCheckedOn == a.updateNow().Format(updateDateLayout) {
			return
		}
	}
	if kind == updater.KindDev || kind == updater.KindWeb || kind == updater.KindStore {
		a.updates.phase = updateUnsupported
		a.refresh()
		return
	}
	a.configureUpdates()
	pre := effectivePrerelease(s, cur)
	if a.updates.cancel != nil {
		a.updates.cancel()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.updates.cancel = cancel
	if user {
		a.updates.phase = updateChecking
		a.updates.stage = ""
		a.updates.available = ""
		a.updates.releaseTag = ""
		a.updates.assetURL = ""
		a.updates.downloaded, a.updates.total = 0, 0
		a.updates.pending = nil
		a.refresh()
	}
	// Read hooks before the goroutine: tests set them before starting a
	// check, and the goroutine must not race with later edits.
	hooks := a.updateHooks
	src := a.updateSource()
	go func() {
		var cand *updateCandidate
		var err error
		if kind == updater.KindSelf {
			var up *mygo.Update
			if hooks.check != nil {
				up, err = hooks.check(ctx)
			} else {
				up, err = mygo.Updater.Check(ctx)
			}
			if up != nil {
				tag := roostversion.Tag(up.Version)
				cand = &updateCandidate{
					Version:    up.Version,
					Notes:      up.Notes,
					self:       up,
					releaseTag: tag,
				}
			}
		} else {
			var rel updater.Release
			if hooks.latest != nil {
				rel, err = hooks.latest(ctx, pre)
			} else {
				rel, err = src.Latest(ctx, pre)
			}
			if err == nil && roostversion.Compare(rel.Version, cur) > 0 {
				cand = &updateCandidate{Version: rel.Version, releaseTag: rel.Tag}
				switch kind {
				case updater.KindAndroid:
					abi := updater.AndroidABI(runtime.GOARCH)
					cand.assetName = updater.APKName(rel.Version, abi)
				case updater.KindPackage, updater.KindManual:
					cand.assetName = updater.DesktopAssetName(runtime.GOOS, runtime.GOARCH, rel.Version)
				}
				if cand.assetName != "" {
					cand.assetURL = src.AssetURL(rel.Tag, cand.assetName)
				}
			}
		}
		a.update(func() { a.finishUpdateCheck(user, kind, cand, err) })
	}()
}

func (a *App) finishUpdateCheck(user bool, kind updater.Kind, cand *updateCandidate, err error) {
	a.updates.cancel = nil
	today := a.updateNow().Format(updateDateLayout)
	if err != nil {
		log.Printf("roost: update check failed: %v", err)
		if user {
			a.updates.phase = updateFailed
			a.updates.stage = "check"
			a.updates.assetName = ""
			a.updates.assetURL = ""
			a.updates.downloadedPath = ""
			return
		}
		a.saveUpdateSetting(func(s *store.Settings) { s.UpdateCheckedOn = today })
		return
	}
	a.saveUpdateSetting(func(s *store.Settings) { s.UpdateCheckedOn = today })
	oldAsset := a.updates.assetName
	oldPath := a.updates.downloadedPath
	if cand == nil {
		a.updates.pending = nil
		a.updates.available = ""
		a.updates.releaseTag = ""
		a.updates.assetName = ""
		a.updates.assetURL = ""
		a.updates.downloadedPath = ""
		if user {
			a.updates.phase = updateUpToDate
		} else {
			a.updates.phase = updateIdle
		}
		return
	}
	a.updates.phase = updateAvailable
	a.updates.stage = ""
	a.updates.available = cand.Version
	a.updates.releaseTag = cand.releaseTag
	a.updates.assetName = cand.assetName
	a.updates.assetURL = cand.assetURL
	a.updates.downloaded, a.updates.total = 0, 0
	if cand.assetName != "" && cand.assetName == oldAsset {
		a.updates.downloadedPath = oldPath
	} else {
		a.updates.downloadedPath = ""
		if oldPath != "" {
			_ = os.Remove(oldPath)
		}
	}
	a.updates.pending = cand.self
	notified := a.settingsSnapshot().UpdateNotifiedVersion
	if !user && notified != cand.Version {
		a.saveUpdateSetting(func(s *store.Settings) { s.UpdateNotifiedVersion = cand.Version })
		a.toast(fmt.Sprintf(S("update.notifyAvailable"), "v"+cand.Version))
	}
}

// InstallUpdate starts the download (and for the signed desktop updater the
// install) of the available update, reporting progress inline on the About
// page.
func (a *App) InstallUpdate() {
	if a.ctx == nil {
		return
	}
	kind := a.updateKind()
	if kind == updater.KindSelf {
		a.installSelfUpdate()
		return
	}
	if a.updates.phase == updateChecking || a.updates.phase == updateDownloading || a.updates.phase == updateInstalling {
		return
	}
	if a.updates.assetURL == "" || a.updates.assetName == "" {
		return
	}
	if a.updates.phase != updateAvailable && !(a.updates.phase == updateFailed && (a.updates.stage == "download" || a.updates.stage == "install" || a.updates.stage == "permission" || a.updates.stage == "noInstaller")) {
		return
	}
	a.startAssetDownload(kind)
}

func (a *App) installSelfUpdate() {
	if a.updates.pending == nil || a.ctx == nil {
		return
	}
	if a.updates.phase != updateAvailable && !(a.updates.phase == updateFailed && a.updates.stage == "install") {
		return
	}
	if a.updates.cancel != nil {
		a.updates.cancel()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.updates.cancel = cancel
	a.updates.phase = updateDownloading
	a.updates.stage = ""
	a.updates.downloaded, a.updates.total = 0, 0
	a.refresh()
	up := a.updates.pending
	install := a.updateHooks.install
	go func() {
		var last time.Time
		progress := func(downloaded, total int64) {
			now := time.Now()
			if now.Sub(last) < 150*time.Millisecond && downloaded != total {
				return
			}
			last = now
			a.update(func() {
				if a.updates.phase == updateDownloading {
					a.updates.downloaded, a.updates.total = downloaded, total
				}
			})
		}
		var err error
		if install != nil {
			err = install(ctx, up, progress)
		} else {
			err = up.Install(ctx, progress)
		}
		a.update(func() {
			if a.updates.phase != updateDownloading {
				return
			}
			a.updates.cancel = nil
			if err != nil {
				if ctx.Err() != nil {
					a.updates.phase = updateAvailable
					a.updates.downloaded, a.updates.total = 0, 0
					return
				}
				log.Printf("roost: installing update failed: %v", err)
				a.updates.phase = updateFailed
				a.updates.stage = "install"
				return
			}
			a.updates.phase = updateReady
		})
	}()
}

// startAssetDownload streams the release asset (APK, installer, archive)
// into the app's cache or Downloads directory through the mirror-aware source.
func (a *App) startAssetDownload(kind updater.Kind) {
	dir, err := a.updateDownloadDir(kind)
	if err != nil {
		log.Printf("roost: preparing update download: %v", err)
		a.updates.phase = updateFailed
		a.updates.stage = "download"
		a.updates.downloaded, a.updates.total = 0, 0
		a.refresh()
		return
	}
	if a.updates.cancel != nil {
		a.updates.cancel()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.updates.cancel = cancel
	a.updates.phase = updateDownloading
	a.updates.stage = ""
	a.updates.downloadedPath = ""
	a.updates.downloaded, a.updates.total = 0, 0
	a.refresh()
	assetURL, assetName := a.updates.assetURL, a.updates.assetName
	dest := filepath.Join(dir, assetName)
	hooks := a.updateHooks
	src := a.updateSource()
	open := hooks.openAsset
	if open == nil {
		open = src.OpenWithLength
	}
	go func() {
		body, total, err := open(ctx, assetURL)
		if err != nil {
			a.finishAssetDownload(kind, dest, err)
			return
		}
		defer body.Close()
		if total < 0 {
			total = 0
		}
		a.update(func() {
			if a.updates.phase == updateDownloading {
				a.updates.downloaded, a.updates.total = 0, total
			}
		})
		_, err = saveUpdateAsset(ctx, body, total, dest, func(downloaded, total int64) {
			a.update(func() {
				if a.updates.phase == updateDownloading {
					a.updates.downloaded, a.updates.total = downloaded, total
				}
			})
		})
		a.finishAssetDownload(kind, dest, err)
	}()
}

func (a *App) finishAssetDownload(kind updater.Kind, dest string, err error) {
	a.update(func() {
		if a.updates.phase != updateDownloading {
			return
		}
		a.updates.cancel = nil
		if err != nil {
			if errors.Is(err, context.Canceled) {
				a.updates.phase = updateAvailable
				a.updates.downloaded, a.updates.total = 0, 0
				return
			}
			log.Printf("roost: downloading update failed: %v", err)
			a.updates.phase = updateFailed
			a.updates.stage = "download"
			a.updates.downloaded, a.updates.total = 0, 0
			return
		}
		a.updates.downloadedPath = dest
		if kind == updater.KindAndroid {
			a.startAPKInstall(dest)
			return
		}
		a.updates.phase = updateReady
		a.updates.stage = ""
		if err := a.openDownloadedUpdate(); err != nil {
			log.Printf("roost: opening downloaded update: %v", err)
			a.updates.phase = updateFailed
			a.updates.stage = "install"
		}
	})
}

// InstallDownloadedUpdate opens the already-downloaded file again: Android
// hands the cached APK to the installer, desktops reopen the file or folder.
func (a *App) InstallDownloadedUpdate() {
	if a.ctx == nil || a.updates.downloadedPath == "" {
		return
	}
	if a.updates.phase == updateChecking || a.updates.phase == updateDownloading || a.updates.phase == updateInstalling {
		return
	}
	path := a.updates.downloadedPath
	if a.updateKind() == updater.KindAndroid {
		a.startAPKInstall(path)
		return
	}
	if err := a.openDownloadedUpdate(); err != nil {
		log.Printf("roost: opening downloaded update: %v", err)
		a.updates.phase = updateFailed
		a.updates.stage = "install"
		a.refresh()
		return
	}
	a.updates.phase = updateReady
	a.updates.stage = ""
	a.refresh()
}

func (a *App) startAPKInstall(path string) {
	if a.ctx == nil {
		return
	}
	a.updates.cancel = nil
	a.updates.phase = updateInstalling
	a.updates.stage = ""
	a.refresh()
	installer := a.apkInstaller()
	go func() {
		err := installer.Install(a.ctx, path)
		a.update(func() { a.finishAPKInstall(path, err) })
	}()
}

func (a *App) finishAPKInstall(path string, err error) {
	if a.updates.phase != updateInstalling {
		return
	}
	a.updates.cancel = nil
	if err != nil {
		if errors.Is(err, context.Canceled) || a.ctx.Err() != nil {
			a.updates.phase = updateReady
			return
		}
		log.Printf("roost: opening the Android installer: %v", err)
		a.updates.phase = updateFailed
		a.updates.stage = apkInstallStage(err)
		return
	}
	// The system installer is a separate activity; the process is killed
	// when the new package is installed, so the About page only says the
	// installer opened and invites a re-check, never "restart".
	a.updates.phase = updateReady
	a.updates.stage = ""
}

func (a *App) CancelUpdateInstall() {
	if a.updates.phase != updateDownloading {
		return
	}
	if a.updates.cancel != nil {
		a.updates.cancel()
		a.updates.cancel = nil
	}
	a.updates.phase = updateAvailable
	a.updates.downloaded, a.updates.total = 0, 0
	a.refresh()
}

func (a *App) RestartToUpdate() {
	mygo.App.Relaunch()
}

func (a *App) OpenUpdateReleaseNotes() {
	tag := a.updates.releaseTag
	if tag == "" {
		tag = a.updates.available
	}
	a.openUpdateURL(updater.ReleasePageURL(tag))
}

func (a *App) openUpdateURL(raw string) {
	if raw == "" {
		return
	}
	u := a.updateSource().ExternalURL(raw)
	if hook := a.updateHooks.open; hook != nil {
		hook(u)
		return
	}
	ui.Current().OpenURL(u)
}

// updateKindLabel is the one-line explanation of how this installation
// updates, shown on the About page.
func updateKindLabel(kind updater.Kind) string {
	switch kind {
	case updater.KindSelf:
		return S("update.kindSelf")
	case updater.KindPackage:
		return S("update.kindPackage")
	case updater.KindAndroid:
		return S("update.kindAndroid")
	case updater.KindStore:
		return S("update.kindStore")
	case updater.KindDev:
		return S("update.kindDev")
	case updater.KindWeb:
		return S("update.kindWeb")
	default:
		return S("update.kindManual")
	}
}

// updateStatusText is the current stage in words, for the About page.
func (a *App) updateStatusText() string {
	kind := a.updateKind()
	st := a.updates
	switch st.phase {
	case updateChecking:
		return S("update.checking")
	case updateUpToDate:
		return S("update.upToDate")
	case updateAvailable:
		return fmt.Sprintf(S("update.available"), "v"+st.available)
	case updateDownloading:
		return updateDownloadText(st.available, st.downloaded, st.total)
	case updateInstalling:
		return S("update.installing")
	case updateReady:
		switch kind {
		case updater.KindAndroid:
			return fmt.Sprintf(S("update.androidReady"), "v"+st.available)
		case updater.KindSelf:
			return fmt.Sprintf(S("update.ready"), "v"+st.available)
		default:
			key := "update.downloadedInstaller"
			if updateOpensFolder(kind, runtime.GOOS) {
				key = "update.downloadedArchive"
			}
			return fmt.Sprintf(S(key), "v"+st.available)
		}
	case updateFailed:
		switch st.stage {
		case "check":
			return S("update.failedCheck")
		case "download":
			return S("update.failedDownload")
		case "permission":
			return S("update.failedPermission")
		case "noInstaller":
			return S("update.failedNoInstaller")
		default:
			return S("update.failedInstall")
		}
	case updateUnsupported:
		return ""
	default:
		if !kind.CanSelfUpdate() && !kind.CanDownload() {
			return ""
		}
		if d := a.settingsSnapshot().UpdateCheckedOn; d != "" {
			return fmt.Sprintf(S("update.lastChecked"), d)
		}
		return S("update.notChecked")
	}
}
