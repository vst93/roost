package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// The version shown at the top of settings and on the About page follows the
// packaged build version, and About still links to the project and points at
// the files this device keeps.
func TestAboutShowsVersionLinksAndLocalPaths(t *testing.T) {
	previous := mygo.App.Version()
	t.Cleanup(func() { mygo.App.SetVersion(previous) })
	mygo.App.SetVersion("9.8.7")

	a := newTestNoSource(t)
	a.openSettings()
	a.showPreferences(settingsAboutPage)
	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()

	if _, ok := tt.Find("v9.8.7"); !ok {
		t.Fatalf("settings header has no current version: %v", tt.Texts())
	}
	if _, ok := tt.Find("Version 9.8.7"); !ok {
		t.Fatalf("About has no version line: %v", tt.Texts())
	}
	// A version number alone cannot prove a build came from the stable
	// channel (local and development builds share the stable fallback
	// version), so About does not print a channel badge at all.
	for _, label := range []string{"Stable", "Preview", "稳定版", "预览版"} {
		if tt.HasExactText(label) {
			t.Errorf("About shows a channel badge %q: %v", label, tt.Texts())
		}
	}
	for _, key := range []string{"about.tagline", "about.description", "about.runtime", "about.license", "about.updates", "about.links", "about.repository", "about.data", "about.settingsFile"} {
		if !tt.HasText(S(key)) {
			t.Errorf("About is missing %q: %v", key, tt.Texts())
		}
	}
	if !tt.HasText(a.settings.Path()) {
		t.Error("About hides the settings file path")
	}

	link, ok := tt.AccessByRole(ui.RoleButton, S("about.repository"))
	if !ok {
		t.Fatalf("GitHub repository link missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: link.Bounds.X + link.Bounds.W/2, Y: link.Bounds.Y + link.Bounds.H/2})
	tt.Frame()
	if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != "https://github.com/vst93/roost" {
		t.Fatalf("repository link opened %v", urls)
	}

	copyPath := false
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, S("about.copyPath")) && n.Bounds.W > 0 {
			tt.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
			tt.Frame()
			copyPath = true
			break
		}
	}
	if !copyPath {
		t.Fatal("About has no copy-path action")
	}
	if got := tt.Clipboard(); got != a.settings.Path() {
		t.Fatalf("copied path %q, want %q", got, a.settings.Path())
	}
	if !tt.HasText(S("about.pathCopied")) && len(a.liveToasts()) == 0 {
		t.Error("copying the path gave no confirmation")
	}

	for _, width := range []float32{320, 390} {
		phone := newTestNoSource(t)
		phone.platform = "ios"
		phone.openSettings()
		phone.showPreferences(settingsAboutPage)
		ptt := ui.NewTester(phone.View, width, 740)
		ptt.Frame()
		if _, ok := ptt.Find("Version 9.8.7"); !ok {
			t.Fatalf("phone About has no version at %g points: %v", width, ptt.Texts())
		}
		for _, n := range ptt.AccessAll() {
			if n.Role == ui.RoleText || n.Role == ui.RoleGroup || n.Role == ui.RoleDialog {
				continue
			}
			if n.Bounds.W <= 0 || n.Bounds.H <= 0 {
				continue
			}
			if n.Bounds.X < -0.5 || n.Bounds.X+n.Bounds.W > width+0.5 {
				t.Errorf("About control %q overflows the %g-point phone: %+v", n.Name, width, n.Bounds)
			}
		}
	}
}

// Preferences are grouped by the job they answer: General owns language and
// notifications, Appearance owns theme and the sidebar modules, and Chat owns
// thinking, sending and composer history. The compact navigation still offers
// every group inside a narrow window.
func TestSettingsPagesAreGroupedByTaskAndFitCompactNav(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()

	tt := ui.NewTester(a.View, 1240, 1000)
	tt.Frame()
	if a.settingsPage != settingsGeneralPage {
		t.Fatalf("settings opened on %d, want general", a.settingsPage)
	}
	if !tt.HasText(S("settings.notificationsHint")) || !tt.HasText(S("settings.confirmCloseHint")) {
		t.Fatalf("general page is missing its hints: %v", tt.Texts())
	}
	for _, group := range []string{S("settings.groupPreferences"), S("settings.groupSharing")} {
		if !tt.HasText(group) {
			t.Errorf("desktop navigation has no %q group heading: %v", group, tt.Texts())
		}
	}
	prefsNav, okPrefs := tt.Find(S("settings.groupPreferences"))
	sourcesNav, okSources := tt.Find(S("settings.sources"))
	if !okPrefs || !okSources || prefsNav.Y >= sourcesNav.Y {
		t.Fatalf("preferences should be the first navigation group: preferences=%+v sources=%+v", prefsNav, sourcesNav)
	}
	if _, ok := tt.AccessByRole(ui.RoleRadio, S("settings.themeDark")); ok {
		t.Fatal("theme leaked from Appearance into General")
	}

	if err := tt.Click(S("settings.appearance")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleRadio, S("settings.themeDark")); !ok {
		t.Fatalf("Appearance lost the theme control: %v", tt.Texts())
	}
	if !tt.HasText(S("settings.sidebarTabsHint")) {
		t.Fatalf("Appearance lost the sidebar module settings: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleRadio, "English"); ok {
		t.Fatal("language leaked from General into Appearance")
	}

	if err := tt.Click(S("settings.chat")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{S("settings.thinking"), S("settings.enterSends"), S("settings.historyLimit"), S("settings.historyOrder")} {
		if !tt.HasText(label) {
			t.Errorf("Chat is missing %q: %v", label, tt.Texts())
		}
	}
	if !tt.HasText(S("settings.enterSendsHint")) {
		t.Fatalf("Chat is missing the send-key hint: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleSwitch, S("settings.confirmClose")); ok {
		t.Fatal("close confirmation leaked from General into Chat")
	}

	// A narrow desktop window keeps every destination in the top strip.
	narrow := ui.NewTester(a.View, 520, 820)
	narrow.Frame()
	for _, page := range settingsPreferencePages {
		label := page.navTitle()
		node, ok := narrow.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Errorf("compact settings navigation has no %q button: %v", label, narrow.Texts())
			continue
		}
		if node.Bounds.W <= 0 || node.Bounds.X < 0 || node.Bounds.X+node.Bounds.W > 520 {
			t.Errorf("compact settings button %q is clipped: %+v", label, node.Bounds)
		}
	}
	sources, ok := narrow.AccessByRole(ui.RoleButton, S("settings.sources"))
	if !ok || sources.Bounds.X < 0 || sources.Bounds.X+sources.Bounds.W > 520 {
		t.Errorf("compact Sources button is missing or clipped: %+v (%v)", sources.Bounds, ok)
	}
	firstCompact, ok := narrow.AccessByRole(ui.RoleButton, settingsPreferenceGroups[0].pages[0].navTitle())
	if !ok || ok && sources.Bounds.X <= firstCompact.Bounds.X {
		t.Errorf("compact navigation should start with preferences: first=%+v sources=%+v", firstCompact.Bounds, sources.Bounds)
	}

	phone := newTestNoSource(t)
	phone.platform = "ios"
	phone.openSettings()
	pt := ui.NewTester(phone.View, 390, 844)
	pt.Frame()
	generalRow, okGeneral := pt.AccessByRole(ui.RoleButton, S("settings.general"))
	phoneSources, okPhoneSources := pt.AccessByRole(ui.RoleButton, S("settings.sources"))
	if !okGeneral || !okPhoneSources || generalRow.Bounds.Y >= phoneSources.Bounds.Y {
		t.Fatalf("phone settings index should list preferences before sources: general=%+v sources=%+v", generalRow.Bounds, phoneSources.Bounds)
	}
}
