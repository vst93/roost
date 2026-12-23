package app

// In-app update flow.
//
// Version numbers come from internal/version; the desktop self-update is
// mygo's signed updater (UpdateSource = internal/updater's mirror-aware
// source); Android and package-manager installs have no in-app installer, so
// they check the same release feed and open the matching download instead.
// Every update check writes at most once a day, remembers the version it
// announced, and never blocks the UI thread: network work runs in goroutines
// and state changes are handed back through a.update.

import (
	"context"
	"fmt"
	"log"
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
	updateReady
	updateFailed
	updateUnsupported
)

// updateCandidate is a newer version found by either updater path. self is
// set only when mygo's updater can install it in place.
type updateCandidate struct {
	Version     string
	Notes       string
	self        *mygo.Update
	releaseTag  string
	downloadURL string
	assetName   string
}

// updateState is the update UI state. It lives on the UI thread: handlers
// read and change it there, and background work hands its result over with
// a.update.
type updateState struct {
	phase       updatePhase
	stage       string // "check" or "install" while failed
	available   string
	releaseTag  string
	downloadURL string
	assetName   string
	downloaded  int64
	total       int64
	pending     *mygo.Update
	cancel      context.CancelFunc
}

// updateHooks lets tests replace the network, system clock and install
// steps. Nil fields use the real implementation.
type updateHooks struct {
	kind    updater.Kind
	check   func(context.Context) (*mygo.Update, error)
	latest  func(context.Context, bool) (updater.Release, error)
	install func(context.Context, *mygo.Update, func(downloaded, total int64)) error
	open    func(string)
	now     func() time.Time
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

// updateSource is the mirror-aware source for this process. MirrorFirst
// reads the setting on every request, so flipping the switch applies at once.
func (a *App) updateSource() updater.Source {
	return updater.Source{
		MirrorFirst: func() bool {
			return a.settings != nil && a.settings.Get().UpdateMirror
		},
	}
}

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
	mygo.Power.OnResume(func() { a.autoUpdateCheck() })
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
	running := a.updates.phase == updateChecking || a.updates.phase == updateDownloading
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
		a.updates.downloadURL = ""
		a.updates.assetName = ""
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
					Version:     up.Version,
					Notes:       up.Notes,
					self:        up,
					releaseTag:  tag,
					downloadURL: updater.ReleasePageURL(tag),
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
				cand = &updateCandidate{Version: rel.Version, releaseTag: rel.Tag, downloadURL: updater.ReleasePageURL(rel.Tag)}
				if kind == updater.KindAndroid {
					abi := updater.AndroidABI(runtime.GOARCH)
					cand.assetName = updater.APKName(rel.Version, abi)
					cand.downloadURL = src.AssetURL(rel.Tag, cand.assetName)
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
			return
		}
		a.saveUpdateSetting(func(s *store.Settings) { s.UpdateCheckedOn = today })
		return
	}
	a.saveUpdateSetting(func(s *store.Settings) { s.UpdateCheckedOn = today })
	if cand == nil {
		a.updates.pending = nil
		a.updates.available = ""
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
	a.updates.downloadURL = cand.downloadURL
	a.updates.assetName = cand.assetName
	a.updates.downloaded, a.updates.total = 0, 0
	a.updates.pending = cand.self
	notified := a.settingsSnapshot().UpdateNotifiedVersion
	if !user && notified != cand.Version {
		a.saveUpdateSetting(func(s *store.Settings) { s.UpdateNotifiedVersion = cand.Version })
		a.toast(fmt.Sprintf(S("update.notifyAvailable"), "v"+cand.Version))
	}
}

// InstallUpdate downloads and installs the available self-update, reporting
// progress inline on the About page.
func (a *App) InstallUpdate() {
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

// OpenUpdateDownload opens the release's APK or release page in the browser.
// With mirror acceleration on, the URL goes through the first mirror, since
// a browser cannot fall back between sources.
func (a *App) OpenUpdateDownload() {
	a.openUpdateURL(a.updates.downloadURL)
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
		if st.total > 0 {
			pct := st.downloaded * 100 / st.total
			return fmt.Sprintf(S("update.downloading"), "v"+st.available, pct, formatAttachmentSize(st.downloaded), formatAttachmentSize(st.total))
		}
		return fmt.Sprintf(S("update.downloadingUnknown"), "v"+st.available, formatAttachmentSize(st.downloaded))
	case updateReady:
		return fmt.Sprintf(S("update.ready"), "v"+st.available)
	case updateFailed:
		if st.stage == "install" {
			return S("update.failedInstall")
		}
		return S("update.failedCheck")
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
