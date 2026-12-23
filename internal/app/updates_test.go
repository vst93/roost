package app

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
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
// and downloads the APK for its ABI, through a mirror when that is on.
func TestAndroidUpdateCheckDownloadsMatchingAPK(t *testing.T) {
	setTestVersion(t, "0.3.12")
	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	a.updateHooks.kind = updater.KindAndroid
	preSeen := false
	a.updateHooks.latest = func(_ context.Context, prereleases bool) (updater.Release, error) {
		preSeen = prereleases
		return updater.Release{Version: "0.4.0", Tag: "v0.4.0"}, nil
	}
	var opened string
	a.updateHooks.open = func(u string) { opened = u }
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
		t.Fatalf("about has no APK download button: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: download.Bounds.X + download.Bounds.W/2, Y: download.Bounds.Y + download.Bounds.H/2})
	tt.Frame()
	if opened == "" || !strings.HasSuffix(opened, "/releases/download/v0.4.0/"+wantAsset) {
		t.Fatalf("opened URL = %q, want the APK asset", opened)
	}
	if !strings.HasPrefix(opened, "https://ghfast.top/https://github.com/") {
		t.Fatalf("mirror acceleration was on but URL = %q", opened)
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
