package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestHerdrInstallCommandsByPlatform(t *testing.T) {
	unix := herdrInstallFor("darwin")
	if unix.command != "curl -fsSL https://herdr.dev/install.sh | sh" || unix.altCommand != "brew install herdr" {
		t.Fatalf("darwin install = %+v", unix)
	}
	linux := herdrInstallFor("linux")
	if !strings.Contains(linux.command, "herdr.dev/install.sh") {
		t.Fatalf("linux install = %+v", linux)
	}
	win := herdrInstallFor("windows")
	if !strings.Contains(win.command, "herdr.dev/install.ps1") || !strings.Contains(win.altCommand, "herdr.dev/install.cmd") {
		t.Fatalf("windows install = %+v", win)
	}
	for _, p := range []string{"android", "ios", "js"} {
		if !herdrGuideIsMobile(p) {
			t.Errorf("platform %s should use the remote guide", p)
		}
	}
	for _, p := range []string{"darwin", "linux", "windows"} {
		if herdrGuideIsMobile(p) {
			t.Errorf("platform %s should use the install guide", p)
		}
	}
}

func TestDetectHerdrStatus(t *testing.T) {
	home := t.TempDir()
	pathBin := filepath.Join(home, "bin", "herdr")
	localBin := filepath.Join(home, ".local", "bin", "herdr")
	sock := filepath.Join(home, "herdr.sock")
	if err := os.MkdirAll(filepath.Dir(pathBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(localBin), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{pathBin, localBin, sock} {
		if err := os.WriteFile(f, []byte("binary"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	getenv := func(key string) string {
		if key == "PATH" {
			return filepath.Dir(pathBin)
		}
		return ""
	}
	got := detectHerdrStatus("linux", home, sock, true, getenv, os.Stat)
	if !got.installed || got.binary != pathBin || !got.running || !got.connected {
		t.Fatalf("detected = %+v", got)
	}
	got = detectHerdrStatus("linux", home, sock, false, func(string) string { return "" }, os.Stat)
	if !got.installed || got.binary != localBin || got.connected {
		t.Fatalf("home detection = %+v", got)
	}
	missing := detectHerdrStatus("linux", t.TempDir(), filepath.Join(home, "missing.sock"), false, func(string) string { return "" }, os.Stat)
	if missing.installed || missing.running {
		t.Fatalf("missing status = %+v", missing)
	}
}

func TestHerdrGuideDesktopShowsPlatformStepsAndCopies(t *testing.T) {
	a := newTest(t)
	a.platform = "darwin"
	a.openHerdrGuide()
	a.herdrGuide.status = herdrGuideStatus{}
	a.refresh()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, text := range []string{
		S("herdr.guideTitle"), S("herdr.platformDarwin"),
		S("herdr.stepInstall"), S("herdr.stepLaunch"), S("herdr.stepConnect"),
		S("herdr.statusInstalled"), S("herdr.checkAgain"),
	} {
		if !tt.HasText(text) {
			t.Fatalf("guide is missing %q", text)
		}
	}
	if !tt.HasText("curl -fsSL https://herdr.dev/install.sh | sh") {
		t.Fatal("darwin install command is missing")
	}
	if err := tt.Click(S("herdr.installCopy")); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "curl -fsSL https://herdr.dev/install.sh | sh" {
		t.Fatalf("clipboard = %q", got)
	}
	if err := tt.Click(S("herdr.guideDone")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.herdrGuide != nil {
		t.Fatal("guide stayed open after Continue")
	}
	if !a.settings.Get().HerdrGuideSeen {
		t.Fatal("first-run guide dismissal was not saved")
	}
	if tt.HasText(S("herdr.guideTitle")) {
		t.Fatal("guide stayed visible after Continue")
	}
}

func TestHerdrGuideWindowsShowsBothCommands(t *testing.T) {
	a := newTest(t)
	a.platform = "windows"
	a.openHerdrGuide()
	a.herdrGuide.status = herdrGuideStatus{installed: true, binary: `C:\Users\me\herdr.exe`, running: true, socket: `C:\Users\me\herdr.sock`}
	a.refresh()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, text := range []string{
		S("herdr.platformWindows"),
		"herdr.dev/install.ps1",
		"herdr.dev/install.cmd",
		S("herdr.altWindowsCmd"),
	} {
		if !tt.HasText(text) {
			t.Fatalf("windows guide is missing %q", text)
		}
	}
	if !tt.HasText(S("herdr.stepConnect")) {
		t.Fatal("connect step missing")
	}
}

func TestHerdrGuideMobileExplainsWithoutInstalling(t *testing.T) {
	a := newTest(t)
	a.platform = "android"
	a.openHerdrGuide()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	for _, text := range []string{
		S("herdr.mobileTitle"), S("herdr.mobileIntro"),
		S("herdr.mobileStep1"), S("herdr.mobileStep2"), S("herdr.mobileStep3"),
		S("herdr.mobileConnect"), S("herdr.guideDone"),
	} {
		if !tt.HasText(text) {
			t.Fatalf("mobile guide is missing %q", text)
		}
	}
	for _, forbidden := range []string{S("herdr.stepInstall"), "herdr.dev/install.sh", "herdr.dev/install.ps1", S("herdr.checkAgain")} {
		if tt.HasText(forbidden) {
			t.Fatalf("mobile guide should not show install guidance: %q", forbidden)
		}
	}
	if err := tt.Click(S("herdr.mobileConnect")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.Get().HerdrGuideSeen {
		t.Fatal("closing the mobile guide did not save first-run state")
	}
	if a.herdrGuide != nil {
		t.Fatal("mobile guide stayed open")
	}
	if a.screen.Get() != ScreenSettings {
		t.Fatalf("screen = %v, want settings", a.screen.Get())
	}
}

func TestHerdrGuideEscapeClosesAndRemembers(t *testing.T) {
	a := newTest(t)
	a.platform = "linux"
	a.openHerdrGuide()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.herdrGuide != nil {
		t.Fatal("Escape did not close the guide")
	}
	if !a.settings.Get().HerdrGuideSeen {
		t.Fatal("Escape did not record that the guide was seen")
	}
}

func TestHerdrGuideCanBeOpenedFromSettings(t *testing.T) {
	a := newTest(t)
	a.platform = "linux"
	a.openSettings()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("herdr.guideSettingsTitle")) {
		t.Fatal("general settings lacks the herdr guide entry")
	}
	if err := tt.Click(S("herdr.guideOpen")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.herdrGuide == nil || !tt.HasText(S("herdr.guideTitle")) {
		t.Fatal("guide did not open from settings")
	}
}
