package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/androidinstall"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/updater"
)

func setTestVersion(t *testing.T, v string) {
	t.Helper()
	prev := mygo.App.Version()
	t.Cleanup(func() { mygo.App.SetVersion(prev) })
	mygo.App.SetVersion(v)
}

func waitUpdatePhase(t *testing.T, a *App, tt *ui.Tester, want updatePhase) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.drainPending()
		tt.Frame()
		if a.updates.phase == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.drainPending()
	tt.Frame()
	t.Fatalf("update phase = %d, want %d", a.updates.phase, want)
}

// A build that can update itself shows its version channel, checks through
// mygo's signed updater, installs with progress, and offers a restart.
func TestAboutDrivesSignedSelfUpdate(t *testing.T) {
	setTestVersion(t, "9.8.7")
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	a.updateHooks.kind = updater.KindSelf
	checkCalls := 0
	a.updateHooks.check = func(context.Context) (*mygo.Update, error) {
		checkCalls++
		return &mygo.Update{Version: "9.9.0"}, nil
	}
	installed := false
	a.updateHooks.install = func(ctx context.Context, up *mygo.Update, progress func(int64, int64)) error {
		installed = true
		if up.Version != "9.9.0" {
			t.Errorf("install got version %q", up.Version)
		}
		progress(50, 100)
		progress(100, 100)
		return nil
	}
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	if !tt.HasText(S("about.channelStable")) {
		t.Fatalf("About has no stable channel badge: %v", tt.Texts())
	}

	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateAvailable)
	if checkCalls != 1 {
		t.Fatalf("check calls = %d, want 1", checkCalls)
	}
	if !tt.HasText("Version v9.9.0 is available.") {
		t.Fatalf("About does not announce the update: %v", tt.Texts())
	}
	install, ok := tt.AccessByRole(ui.RoleButton, S("update.install"))
	if !ok {
		t.Fatalf("about has no install button: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: install.Bounds.X + install.Bounds.W/2, Y: install.Bounds.Y + install.Bounds.H/2})
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateReady)
	if !installed {
		t.Fatal("install button did not download the update")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("update.restart")); !ok {
		t.Fatalf("about offers no restart after installing: %v", tt.Texts())
	}
	if a.settings.Get().UpdateCheckedOn == "" {
		t.Error("a successful check did not record the date")
	}
}

// Android cannot use the signed desktop manifest: it checks the release feed
// and streams the APK for its ABI into the cache, then hands it to the system
// installer through the native bridge. Coming back to the app re-checks and
// keeps the downloaded file for a retry.
func TestAndroidUpdateCheckDownloadsMatchingAPK(t *testing.T) {
	setTestVersion(t, "0.3.12")
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	a.updateHooks.kind = updater.KindAndroid
	preSeen := false
	latestCalls := 0
	a.updateHooks.latest = func(_ context.Context, prereleases bool) (updater.Release, error) {
		latestCalls++
		preSeen = prereleases
		return updater.Release{Version: "0.4.0", Tag: "v0.4.0"}, nil
	}
	dir := t.TempDir()
	a.updateHooks.downloadDir = func() (string, error) { return dir, nil }
	var fetchedURL string
	a.updateHooks.openAsset = func(_ context.Context, url string) (io.ReadCloser, int64, error) {
		fetchedURL = url
		body := "fake apk bytes"
		return io.NopCloser(strings.NewReader(body)), int64(len(body)), nil
	}
	var installedPath string
	installCalls := 0
	a.updateHooks.installAPK = func(_ context.Context, path string) error {
		installCalls++
		installedPath = path
		return nil
	}
	a.setSettings(func(s *store.Settings) { s.UpdateMirror = true })
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()

	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateAvailable)
	if preSeen {
		t.Error("a stable build asked for pre-releases with the auto channel")
	}
	wantAsset := updater.APKName("0.4.0", updater.AndroidABI(runtime.GOARCH))
	if a.updates.assetName != wantAsset {
		t.Fatalf("asset = %q, want %q", a.updates.assetName, wantAsset)
	}
	if !tt.HasText(wantAsset) {
		t.Fatalf("About does not name the APK: %v", tt.Texts())
	}
	download, ok := tt.AccessByRole(ui.RoleButton, S("update.installAndroid"))
	if !ok {
		t.Fatalf("about has no in-app APK download button: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: download.Bounds.X + download.Bounds.W/2, Y: download.Bounds.Y + download.Bounds.H/2})
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateReady)
	if fetchedURL != "https://github.com/vst93/roost/releases/download/v0.4.0/"+wantAsset {
		t.Fatalf("fetched URL = %q, want the release APK through the source", fetchedURL)
	}
	wantPath := filepath.Join(dir, wantAsset)
	if installedPath != wantPath {
		t.Fatalf("installer path = %q, want %q", installedPath, wantPath)
	}
	if data, err := os.ReadFile(installedPath); err != nil || string(data) != "fake apk bytes" {
		t.Fatalf("downloaded APK = %q, %v", data, err)
	}
	if !tt.HasText(S("update.androidReady")) && !strings.Contains(strings.Join(tt.Texts(), "\n"), "Installer opened for v0.4.0") {
		t.Fatalf("About does not say the installer opened: %v", tt.Texts())
	}
	if tt.HasText(S("update.restart")) || tt.HasText(S("update.ready")) {
		t.Fatalf("Android shows desktop restart copy: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("update.restart")); ok {
		t.Fatal("Android offered the desktop restart action")
	}

	// Returning to the foreground after the installer activity re-checks,
	// keeps the cached APK for the same release, and offers Install rather
	// than downloading it again.
	a.onUpdateResume()
	waitUpdatePhase(t, a, tt, updateAvailable)
	if latestCalls != 2 {
		t.Fatalf("resume check ran %d checks, want 2", latestCalls)
	}
	if a.updates.downloadedPath != wantPath {
		t.Fatalf("downloaded path lost after re-check: %q", a.updates.downloadedPath)
	}
	install, ok := tt.AccessByRole(ui.RoleButton, S("update.installAPK"))
	if !ok {
		t.Fatalf("About does not offer Install for the cached APK: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: install.Bounds.X + install.Bounds.W/2, Y: install.Bounds.Y + install.Bounds.H/2})
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateReady)
	if installCalls != 2 {
		t.Fatalf("installer calls = %d, want 2", installCalls)
	}
}

// The installer permission and no-installer branches keep the cached APK,
// show their own copy, and retry without downloading again.
func TestAndroidInstallerPermissionAndNoInstallerBranches(t *testing.T) {
	setTestVersion(t, "0.3.12")
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	a.updateHooks.kind = updater.KindAndroid
	a.updateHooks.latest = func(context.Context, bool) (updater.Release, error) {
		return updater.Release{Version: "0.4.0", Tag: "v0.4.0"}, nil
	}
	dir := t.TempDir()
	a.updateHooks.downloadDir = func() (string, error) { return dir, nil }
	fetches := 0
	a.updateHooks.openAsset = func(context.Context, string) (io.ReadCloser, int64, error) {
		fetches++
		body := "apk"
		return io.NopCloser(strings.NewReader(body)), int64(len(body)), nil
	}
	installErr := androidinstall.ErrPermissionRequired
	installCalls := 0
	a.updateHooks.installAPK = func(context.Context, string) error {
		installCalls++
		return installErr
	}
	var opened string
	a.updateHooks.open = func(u string) { opened = u }
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()

	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateAvailable)
	download, ok := tt.AccessByRole(ui.RoleButton, S("update.installAndroid"))
	if !ok {
		t.Fatalf("no download button: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: download.Bounds.X + download.Bounds.W/2, Y: download.Bounds.Y + download.Bounds.H/2})
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateFailed)
	if a.updates.stage != "permission" {
		t.Fatalf("failed stage = %q, want permission", a.updates.stage)
	}
	if !tt.HasText(S("update.failedPermission")) {
		t.Fatalf("About does not ask for install permission: %v", tt.Texts())
	}
	if a.updates.downloadedPath == "" || fetches != 1 {
		t.Fatalf("cached APK path = %q, fetches = %d", a.updates.downloadedPath, fetches)
	}
	retry, ok := tt.AccessByRole(ui.RoleButton, S("update.retryInstall"))
	if !ok {
		t.Fatalf("no retry-install button: %v", tt.Texts())
	}
	installErr = nil
	tt.ClickAt(ui.Point{X: retry.Bounds.X + retry.Bounds.W/2, Y: retry.Bounds.Y + retry.Bounds.H/2})
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateReady)
	if installCalls != 2 || fetches != 1 {
		t.Fatalf("install calls = %d, fetches = %d; retry must not re-download", installCalls, fetches)
	}

	// A device without any package installer gets its own failure copy and
	// the release page as a way out.
	a.updates.phase = updateAvailable
	a.updates.downloadedPath = ""
	a.updates.assetName = ""
	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateAvailable)
	installErr = androidinstall.ErrNoInstaller
	download, _ = tt.AccessByRole(ui.RoleButton, S("update.installAndroid"))
	tt.ClickAt(ui.Point{X: download.Bounds.X + download.Bounds.W/2, Y: download.Bounds.Y + download.Bounds.H/2})
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateFailed)
	if a.updates.stage != "noInstaller" || !tt.HasText(S("update.failedNoInstaller")) {
		t.Fatalf("no-installer failure: stage=%q texts=%v", a.updates.stage, tt.Texts())
	}
	page, ok := tt.AccessByRole(ui.RoleButton, S("update.openReleasePage"))
	if !ok {
		t.Fatalf("no release-page fallback: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: page.Bounds.X + page.Bounds.W/2, Y: page.Bounds.Y + page.Bounds.H/2})
	tt.Frame()
	if !strings.HasSuffix(opened, "/releases/tag/v0.4.0") {
		t.Fatalf("release-page button opened %q", opened)
	}
}

// A failed or truncated download shows the download failure copy and a
// retry, leaving no partial file behind.
func TestAndroidDownloadFailureAndRetry(t *testing.T) {
	setTestVersion(t, "0.3.12")
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	a.updateHooks.kind = updater.KindAndroid
	a.updateHooks.latest = func(context.Context, bool) (updater.Release, error) {
		return updater.Release{Version: "0.4.0", Tag: "v0.4.0"}, nil
	}
	dir := t.TempDir()
	a.updateHooks.downloadDir = func() (string, error) { return dir, nil }
	truncate := true
	a.updateHooks.openAsset = func(context.Context, string) (io.ReadCloser, int64, error) {
		if truncate {
			return io.NopCloser(strings.NewReader("abc")), 10, nil
		}
		return io.NopCloser(strings.NewReader("abcd")), 4, nil
	}
	a.updateHooks.installAPK = func(context.Context, string) error { return nil }
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateAvailable)
	download, _ := tt.AccessByRole(ui.RoleButton, S("update.installAndroid"))
	tt.ClickAt(ui.Point{X: download.Bounds.X + download.Bounds.W/2, Y: download.Bounds.Y + download.Bounds.H/2})
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateFailed)
	if a.updates.stage != "download" || !tt.HasText(S("update.failedDownload")) {
		t.Fatalf("download failure: stage=%q texts=%v", a.updates.stage, tt.Texts())
	}
	if a.updates.downloadedPath != "" {
		t.Fatalf("failed download kept a path: %q", a.updates.downloadedPath)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".part") {
			t.Fatalf("partial file left behind: %s", e.Name())
		}
	}
	retry, ok := tt.AccessByRole(ui.RoleButton, S("update.retry"))
	if !ok {
		t.Fatalf("no retry button after download failure: %v", tt.Texts())
	}
	truncate = false
	tt.ClickAt(ui.Point{X: retry.Bounds.X + retry.Bounds.W/2, Y: retry.Bounds.Y + retry.Bounds.H/2})
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateReady)
}

// Desktop builds that cannot replace themselves download the matching
// release asset to Downloads, open its folder (Linux archive) or the file
// (macOS/Windows installer), and keep the release page as a secondary way
// out. They never show the desktop restart action.
func TestDesktopNonSelfDownloadsAssetAndOpens(t *testing.T) {
	setTestVersion(t, "0.3.12")
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	a.updateHooks.kind = updater.KindManual
	a.updateHooks.latest = func(context.Context, bool) (updater.Release, error) {
		return updater.Release{Version: "0.4.0", Tag: "v0.4.0"}, nil
	}
	dir := t.TempDir()
	a.updateHooks.downloadDir = func() (string, error) { return dir, nil }
	a.updateHooks.openAsset = func(context.Context, string) (io.ReadCloser, int64, error) {
		body := "release archive"
		return io.NopCloser(strings.NewReader(body)), int64(len(body)), nil
	}
	var openedPath string
	a.updateHooks.openPath = func(p string) error {
		openedPath = p
		return nil
	}
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateAvailable)
	wantAsset := updater.DesktopAssetName(runtime.GOOS, runtime.GOARCH, "0.4.0")
	download, ok := tt.AccessByRole(ui.RoleButton, S("update.download"))
	if !ok {
		t.Fatalf("desktop manual update has no in-app download button: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: download.Bounds.X + download.Bounds.W/2, Y: download.Bounds.Y + download.Bounds.H/2})
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateReady)
	wantPath := filepath.Join(dir, wantAsset)
	if a.updates.downloadedPath != wantPath {
		t.Fatalf("downloaded path = %q, want %q", a.updates.downloadedPath, wantPath)
	}
	if data, err := os.ReadFile(wantPath); err != nil || string(data) != "release archive" {
		t.Fatalf("downloaded asset = %q, %v", data, err)
	}
	wantOpen := wantPath
	if updateOpensFolder(updater.KindManual, runtime.GOOS) {
		wantOpen = dir
	}
	if openedPath != wantOpen {
		t.Fatalf("opened path = %q, want %q", openedPath, wantOpen)
	}
	wantStatusKey := "update.downloadedInstaller"
	if updateOpensFolder(updater.KindManual, runtime.GOOS) {
		wantStatusKey = "update.downloadedArchive"
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), fmt.Sprintf(S(wantStatusKey), "v0.4.0")) {
		t.Fatalf("About lacks the next-step hint: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("update.openReleasePage")); !ok {
		t.Fatalf("manual update lost the release-page fallback: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("update.restart")); ok {
		t.Fatal("manual update offered the desktop restart action")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("update.check")); !ok {
		t.Fatalf("manual update cannot re-check: %v", tt.Texts())
	}
}

// The menu's Check for Updates opens Settings → About and checks right away
// for builds that do not self-update.
func TestOpenUpdatesMenuOpensAboutAndChecks(t *testing.T) {
	setTestVersion(t, "0.3.12")
	a := newTestNoSource(t)
	a.updateHooks.kind = updater.KindAndroid
	a.updateHooks.latest = func(context.Context, bool) (updater.Release, error) {
		return updater.Release{Version: "0.4.0", Tag: "v0.4.0"}, nil
	}
	a.OpenUpdates()
	if a.settingsPage != settingsAboutPage || a.screen.Get() != ScreenSettings {
		t.Fatal("Check for Updates did not open Settings → About")
	}
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateAvailable)
}

// Pure progress-copy logic, size validation, installer failure mapping and
// platform open commands.
func TestUpdateDownloadTextAndValidation(t *testing.T) {
	known := updateDownloadText("0.4.0", 512, 1024)
	for _, want := range []string{"v0.4.0", "50%", "512 B", "1.0 KB"} {
		if !strings.Contains(known, want) {
			t.Errorf("known download text %q lacks %q", known, want)
		}
	}
	unknown := updateDownloadText("0.4.0", 1536, 0)
	if strings.Contains(unknown, "%") || !strings.Contains(unknown, "1.5 KB") || !strings.Contains(unknown, "v0.4.0") {
		t.Errorf("unknown download text = %q, want downloaded size and no percent", unknown)
	}
	if zero := updateDownloadText("0.4.0", 0, 0); !strings.Contains(zero, "0 B") || strings.Contains(zero, "%") {
		t.Errorf("zero downloaded text = %q, want 0 B without percent", zero)
	}
	if got := updateDownloadPercent(150, 100); got != 100 {
		t.Errorf("percent clamp = %d, want 100", got)
	}
	if got := updateDownloadPercent(1, 0); got != 0 {
		t.Errorf("percent with unknown total = %d, want 0", got)
	}
	cases := []struct {
		n, total int64
		ok       bool
	}{
		{0, 0, false},
		{5, 0, true},
		{5, 5, true},
		{4, 5, false},
		{6, 5, false},
	}
	for _, tc := range cases {
		if err := validateUpdateDownload(tc.n, tc.total); (err == nil) != tc.ok {
			t.Errorf("validateUpdateDownload(%d, %d) = %v, ok=%v", tc.n, tc.total, err, tc.ok)
		}
	}
}

func TestAPKInstallStageAndOpenCommands(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{androidinstall.ErrPermissionRequired, "permission"},
		{androidinstall.ErrNoInstaller, "noInstaller"},
		{androidinstall.ErrDenied, "install"},
		{errors.New("boom"), "install"},
	}
	for _, tc := range cases {
		if got := apkInstallStage(tc.err); got != tc.want {
			t.Errorf("apkInstallStage(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
	if got, args := openPathCommand("darwin", "/tmp/a.dmg"); got != "open" || len(args) != 1 || args[0] != "/tmp/a.dmg" {
		t.Errorf("darwin open = %q %v", got, args)
	}
	if got, args := openPathCommand("windows", `C:\x\setup.exe`); got != "cmd" || len(args) != 4 || args[3] != `C:\x\setup.exe` {
		t.Errorf("windows open = %q %v", got, args)
	}
	if got, args := openPathCommand("linux", "/tmp"); got != "xdg-open" || len(args) != 1 || args[0] != "/tmp" {
		t.Errorf("linux open = %q %v", got, args)
	}
	if !updateOpensFolder(updater.KindManual, "linux") || updateOpensFolder(updater.KindManual, "darwin") || updateOpensFolder(updater.KindManual, "windows") {
		t.Error("updateOpensFolder should open folders only for Linux archives")
	}
	if updateOpensFolder(updater.KindSelf, "linux") || updateOpensFolder(updater.KindAndroid, "linux") {
		t.Error("self and Android updates do not open a folder")
	}
}

// Preview builds follow previews automatically; the channel setting overrides
// that, and the chosen channel is what the check asks the feed for.
func TestUpdateChannelFollowsBuildOrSetting(t *testing.T) {
	setTestVersion(t, "0.4.0-preview.1")
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	var seen []bool
	a.updateHooks.kind = updater.KindPackage
	a.updateHooks.latest = func(_ context.Context, prereleases bool) (updater.Release, error) {
		seen = append(seen, prereleases)
		if prereleases {
			return updater.Release{Version: "9.0.0-preview.2", Tag: "v9.0.0-preview.2"}, nil
		}
		return updater.Release{Version: "0.3.12", Tag: "v0.3.12"}, nil
	}
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateAvailable)
	if len(seen) != 1 || !seen[0] {
		t.Fatalf("preview build asked prereleases=%v, want true", seen)
	}

	a.setSettings(func(s *store.Settings) { s.UpdateChannel = "stable" })
	a.updates.phase = updateIdle
	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateUpToDate)
	if len(seen) != 2 || seen[1] {
		t.Fatalf("stable channel asked prereleases=%v, want false", seen)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), S("about.channelPreview")) {
		t.Fatal("the About hero lost the preview badge of a preview build")
	}
}

// Automatic checks run at most once a day, announce a version once, and do
// not run for builds that cannot update; a manual check always runs.
func TestAutomaticUpdateCheckIsDailyAndNotifiesOnce(t *testing.T) {
	setTestVersion(t, "0.3.12")
	a := newTestNoSource(t)
	a.updateHooks.kind = updater.KindPackage
	day := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	a.updateHooks.now = func() time.Time { return day }
	checks := 0
	a.updateHooks.latest = func(_ context.Context, _ bool) (updater.Release, error) {
		checks++
		return updater.Release{Version: "0.4.0", Tag: "v0.4.0"}, nil
	}
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()

	a.StartUpdateCheck(false)
	waitUpdatePhase(t, a, tt, updateAvailable)
	if checks != 1 {
		t.Fatalf("first auto check ran %d times, want 1", checks)
	}
	if got := a.settings.Get().UpdateCheckedOn; got != "2026-12-24" {
		t.Fatalf("checked date = %q", got)
	}
	if got := a.settings.Get().UpdateNotifiedVersion; got != "0.4.0" {
		t.Fatalf("notified version = %q", got)
	}
	// Same day, already announced: the daily gate skips even if the state was
	// cleared to idle.
	a.updates.phase = updateIdle
	a.StartUpdateCheck(false)
	tt.Frame()
	if checks != 1 {
		t.Fatalf("second auto check the same day ran; checks = %d", checks)
	}
	// Next day: runs again, but the same version is not toasted twice.
	a.toasts = nil
	day = day.Add(24 * time.Hour)
	a.StartUpdateCheck(false)
	waitUpdatePhase(t, a, tt, updateAvailable)
	if checks != 2 {
		t.Fatalf("next day auto check did not run; checks = %d", checks)
	}
	if len(a.liveToasts()) != 0 {
		t.Fatalf("the same version was announced again: %+v", a.liveToasts())
	}
	// Manual checks ignore the daily gate.
	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateAvailable)
	if checks != 3 {
		t.Fatalf("manual check did not run; checks = %d", checks)
	}
	// Automatic checks stay off when the person turns them off.
	a.setSettings(func(s *store.Settings) { s.UpdateAutoCheck = false })
	a.updates.phase = updateIdle
	day = day.Add(24 * time.Hour)
	a.StartUpdateCheck(false)
	tt.Frame()
	if checks != 3 {
		t.Fatalf("automatic check ran while disabled; checks = %d", checks)
	}
}

// The General page carries the update preferences, and they persist.
func TestGeneralSettingsExposeUpdatePreferences(t *testing.T) {
	a := newTestNoSource(t)
	a.openSettings()
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	for _, key := range []string{"update.autoCheck", "update.autoCheckHint", "update.mirror", "update.mirrorHint", "update.channel", "update.channelHint", "update.channelAuto", "update.channelStable", "update.channelPreview"} {
		if !tt.HasText(S(key)) {
			t.Errorf("General is missing %q: %v", key, tt.Texts())
		}
	}
	if !a.settings.Get().UpdateAutoCheck {
		t.Error("automatic update checks should default on")
	}
	a.setSettings(func(s *store.Settings) {
		s.UpdateMirror = true
		s.UpdateChannel = "preview"
	})
	saved := a.settings.Get()
	if !saved.UpdateMirror || saved.UpdateChannel != "preview" {
		t.Fatalf("update preferences = mirror:%v channel:%q", saved.UpdateMirror, saved.UpdateChannel)
	}
}

// Package-manager installs on Linux use the same in-app download flow and
// open the Downloads folder with the next-step hint.
func TestDesktopPackageUpdateUsesSameDownloadFlow(t *testing.T) {
	setTestVersion(t, "0.3.12")
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	a.updateHooks.kind = updater.KindPackage
	a.updateHooks.latest = func(context.Context, bool) (updater.Release, error) {
		return updater.Release{Version: "0.4.0", Tag: "v0.4.0"}, nil
	}
	dir := t.TempDir()
	a.updateHooks.downloadDir = func() (string, error) { return dir, nil }
	a.updateHooks.openAsset = func(context.Context, string) (io.ReadCloser, int64, error) {
		body := "deb or archive"
		return io.NopCloser(strings.NewReader(body)), int64(len(body)), nil
	}
	opened := ""
	a.updateHooks.openPath = func(p string) error { opened = p; return nil }
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateAvailable)
	download, ok := tt.AccessByRole(ui.RoleButton, S("update.download"))
	if !ok {
		t.Fatalf("package update has no in-app download button: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: download.Bounds.X + download.Bounds.W/2, Y: download.Bounds.Y + download.Bounds.H/2})
	tt.Frame()
	waitUpdatePhase(t, a, tt, updateReady)
	if opened == "" {
		t.Fatal("package update did not open the downloaded file or its folder")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("update.openReleasePage")); !ok {
		t.Fatalf("package update lost the release-page fallback: %v", tt.Texts())
	}
}

// The Android update block fits 320- and 390-point phones in every state,
// including unknown-total downloads and installer failures, and unknown-size
// copy shows the downloaded amount without a percentage.
func TestAndroidUpdateAboutFitsNarrowPhones(t *testing.T) {
	setTestVersion(t, "0.3.12")
	a := newTestNoSource(t)
	a.platform = "ios"
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	a.updateHooks.kind = updater.KindAndroid
	a.updates.available = "0.4.0"
	a.updates.releaseTag = "v0.4.0"
	a.updates.assetName = updater.APKName("0.4.0", updater.AndroidABI(runtime.GOARCH))
	a.updates.assetURL = "https://github.com/vst93/roost/releases/download/v0.4.0/" + a.updates.assetName
	states := []struct {
		name string
		edit func()
		want []string
	}{
		{"available", func() { a.updates.phase = updateAvailable }, []string{S("update.installAndroid")}},
		{"downloading", func() {
			a.updates.phase = updateDownloading
			a.updates.downloaded = 2048
			a.updates.total = 4096
		}, []string{"50%"}},
		{"unknown", func() {
			a.updates.phase = updateDownloading
			a.updates.downloaded = 2048
			a.updates.total = 0
		}, []string{"2.0 KB"}},
		{"permission", func() {
			a.updates.phase = updateFailed
			a.updates.stage = "permission"
			a.updates.downloadedPath = filepath.Join(t.TempDir(), a.updates.assetName)
		}, []string{S("update.failedPermission"), S("update.retryInstall")}},
		{"ready", func() {
			a.updates.phase = updateReady
			a.updates.stage = ""
			a.updates.downloadedPath = filepath.Join(t.TempDir(), a.updates.assetName)
		}, []string{S("update.installAPK"), fmt.Sprintf(S("update.androidReady"), "v0.4.0")}},
	}
	for _, width := range []float32{320, 390} {
		tt := ui.NewTester(a.View, width, 760)
		for _, st := range states {
			a.updates.phase = updateIdle
			a.updates.stage = ""
			a.updates.downloadedPath = ""
			st.edit()
			a.bump()
			tt.Frame()
			joined := strings.Join(tt.Texts(), "\n")
			for _, want := range st.want {
				if !strings.Contains(joined, want) {
					t.Errorf("%s at %g points lacks %q: %v", st.name, width, want, tt.Texts())
				}
			}
			if st.name == "unknown" && strings.Contains(joined, "0%") {
				t.Errorf("unknown-size download at %g points shows a percentage: %v", width, tt.Texts())
			}
			if st.name == "downloading" && strings.Contains(joined, "Installer opened") {
				t.Errorf("downloading at %g points shows ready copy", width)
			}
			for _, n := range tt.AccessAll() {
				if n.Role == ui.RoleText || n.Role == ui.RoleGroup || n.Role == ui.RoleDialog {
					continue
				}
				if n.Bounds.W <= 0 || n.Bounds.H <= 0 {
					continue
				}
				if n.Bounds.X < -0.5 || n.Bounds.X+n.Bounds.W > width+0.5 {
					t.Errorf("%s control %q overflows %g points: %+v", st.name, n.Name, width, n.Bounds)
				}
			}
		}
	}
}

type cancelReader struct {
	ctx     context.Context
	started chan struct{}
	once    bool
}

func (r *cancelReader) Read([]byte) (int, error) {
	if !r.once {
		r.once = true
		close(r.started)
	}
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

// Cancelling an Android download stops the stream, restores the available
// state, and removes the partial file.
func TestAndroidDownloadCanBeCancelled(t *testing.T) {
	setTestVersion(t, "0.3.12")
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	a.updateHooks.kind = updater.KindAndroid
	a.updateHooks.latest = func(context.Context, bool) (updater.Release, error) {
		return updater.Release{Version: "0.4.0", Tag: "v0.4.0"}, nil
	}
	dir := t.TempDir()
	a.updateHooks.downloadDir = func() (string, error) { return dir, nil }
	started := make(chan struct{})
	a.updateHooks.openAsset = func(ctx context.Context, _ string) (io.ReadCloser, int64, error) {
		return io.NopCloser(&cancelReader{ctx: ctx, started: started}), 100, nil
	}
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	a.StartUpdateCheck(true)
	waitUpdatePhase(t, a, tt, updateAvailable)
	download, _ := tt.AccessByRole(ui.RoleButton, S("update.installAndroid"))
	tt.ClickAt(ui.Point{X: download.Bounds.X + download.Bounds.W/2, Y: download.Bounds.Y + download.Bounds.H/2})
	tt.Frame()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("download did not start")
	}
	waitUpdatePhase(t, a, tt, updateDownloading)
	cancel, ok := tt.AccessByRole(ui.RoleButton, S("settings.cancel"))
	if !ok {
		t.Fatalf("no cancel button while downloading: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: cancel.Bounds.X + cancel.Bounds.W/2, Y: cancel.Bounds.Y + cancel.Bounds.H/2})
	tt.Frame()
	if a.updates.phase != updateAvailable {
		t.Fatalf("phase after cancel = %d, want available", a.updates.phase)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		entries, _ := os.ReadDir(dir)
		left := 0
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".part") {
				left++
			}
		}
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("partial download left behind after cancel")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
