package main

// U4's settings-page behaviour, as tests: the three failure states each get the
// command that fixes *that* state, every field carries its explanation, and a
// Save says what it did (contract §2.6).
//
// The probes here go through the real hub (newHubServer → the real
// internal/hub handler) with a fake backend, so the envelopes are the ones a
// person's hub really sends — including the 503's `command`, which the panel used
// to read off the wire and throw away.

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/hub"
)

// TestHubProbeRejectedTokenReadsTheTokenFile is the 401 case: the hub is up and
// refused the token, so the fix is the token it wrote — not "start the hub",
// which is advice for a hub that is not running.
func TestHubProbeRejectedTokenReadsTheTokenFile(t *testing.T) {
	server := newHubServer(t, hubFixture(), "tok")
	settings := filepath.Join(t.TempDir(), "roost", "settings.json")

	res := testHubWith(context.Background(), endpoint{URL: server.URL, Token: "stale"}, hubTokenPath(settings))
	if res.OK {
		t.Fatalf("the probe accepted a refused token: %+v", res)
	}
	if !strings.Contains(res.Text, "rejected the token") {
		t.Errorf("text = %q, want it to name the refusal", res.Text)
	}
	want := "cat " + filepath.Join(filepath.Dir(settings), "token")
	if res.Command != want {
		t.Errorf("command = %q, want %q", res.Command, want)
	}
	if strings.Contains(res.Command, hubStartCommand) {
		t.Error("the 401 offers to start a hub that is already answering")
	}
}

// TestHubProbeNoDiskSaysWhatToPaste is the same refusal on a build that cannot
// read the hub's file (the web): no command, because there is nothing it could
// run, and a sentence saying where the token comes from instead.
func TestHubProbeNoDiskSaysWhatToPaste(t *testing.T) {
	server := newHubServer(t, hubFixture(), "tok")
	res := testHubWith(context.Background(), endpoint{URL: server.URL, Token: "stale"}, "")
	if res.OK {
		t.Fatalf("the probe accepted a refused token: %+v", res)
	}
	if res.Command != "" {
		t.Errorf("command = %q, want none on a build with no disk", res.Command)
	}
	if !strings.Contains(res.Text, "token rotate") {
		t.Errorf("text = %q, want it to say where a token comes from", res.Text)
	}
}

// TestHubProbeUnavailableUsesTheHubsOwnCommand is the 503 case: the hub is up and
// its agent is not, and the hub is the only party that knows what it could not
// reach. Its bare command has to reach the panel — before this round the body
// was drained and the command thrown away, so the panel said "start the hub"
// about a hub that had just answered.
func TestHubProbeUnavailableUsesTheHubsOwnCommand(t *testing.T) {
	backend := hubFixture()
	backend.listErr = &hub.UnavailableError{
		Err:     errors.New("hermes: cannot reach http://127.0.0.1:9119"),
		Hint:    "start it with: hermes serve --skip-build",
		Command: "HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build",
	}
	server := newHubServer(t, backend, "tok")

	res := testHubWith(context.Background(), endpoint{URL: server.URL, Token: "tok"}, "")
	if res.OK {
		t.Fatalf("the probe called a 503 ok: %+v", res)
	}
	if res.Command != "HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build" {
		t.Errorf("command = %q, want the hub's own", res.Command)
	}
	if !strings.Contains(res.Text, "cannot reach its agent") {
		t.Errorf("text = %q, want it to name the cause", res.Text)
	}
	if strings.Contains(res.Command, hubStartCommand) {
		t.Error("the 503 offers to start the hub, which is answering")
	}
}

// TestHubProbeUnavailableWithoutCommandKeepsTheProse is the older hub: it sent a
// hint and no bare command. The sentence carries the prose, because a panel with
// an empty command block is a Copy button that copies nothing.
func TestHubProbeUnavailableWithoutCommandKeepsTheProse(t *testing.T) {
	backend := hubFixture()
	backend.listErr = &hub.UnavailableError{
		Err:  errors.New("hermes: cannot reach http://127.0.0.1:9119"),
		Hint: "start it with: hermes serve --skip-build",
	}
	server := newHubServer(t, backend, "tok")

	res := testHubWith(context.Background(), endpoint{URL: server.URL, Token: "tok"}, "")
	if res.Command != "" {
		t.Errorf("command = %q, want none", res.Command)
	}
	if !strings.Contains(res.Text, "hermes serve --skip-build") {
		t.Errorf("text = %q, want the hub's hint in it", res.Text)
	}
}

// TestHubProbeNothingListeningStillSaysStartIt: the one state where starting the
// hub *is* the fix keeps that command.
func TestHubProbeNothingListeningStillSaysStartIt(t *testing.T) {
	res := testHub(context.Background(), endpoint{URL: "http://127.0.0.1:1", Token: "tok"})
	if res.Command != hubStartCommand {
		t.Errorf("command = %q, want %q", res.Command, hubStartCommand)
	}
}

// TestSettingsPanelExplainsEveryField is the contract's §2.6 as an assertion:
// every labelled field in the Connection group has a line under it, and the line
// is a real sibling in the layout (it sits below the field's row and above the
// next one), not an overlay.
//
// The check is positional on purpose. A help constant that is declared but never
// rendered is the failure this catches, and so is a hint drawn on top of the form
// instead of in it.
func TestSettingsPanelExplainsEveryField(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{
			src: fixture(), channel: channelDirectHermes,
			endpoint: "http://127.0.0.1:9119", showHermes: true,
			settingsPath: "/home/u/.config/roost/settings.json",
		})
	}, uitest.Platform(ui.PlatformMacOS))
	a.Tap(settingsLabel)

	// Every explanation the Connection group owns, in the order the fields
	// appear. hermesAuthNote is the picker's (it is the long one, from main.go).
	a.WaitFor(helpHermesURL)
	a.WaitFor(hermesAuthNote)
	a.WaitFor(helpHermesToken)
	a.WaitFor(helpHubURL)
	a.WaitFor(helpHubToken)
	// The About group's facts.
	a.WaitFor(aboutStoreLabel)
	a.WaitFor(aboutChannelLabel)
	a.WaitFor(helpAboutIntro)
	a.WaitFor("/home/u/.config/roost/settings.json")

	// The URL's line is below its field and above the next field: inside the
	// form, not floating over it.
	url := a.Get(hermesURLLabel).Frame
	help := a.Get(helpHermesURL).Frame
	picker := a.Get(hermesAuthLabel).Frame
	if help[1] < url[1] {
		t.Errorf("the URL's explanation is at %v, above its field at %v", help, url)
	}
	if help[1] > picker[1] {
		t.Errorf("the URL's explanation is at %v, below the next field at %v", help, picker)
	}
}

// TestSettingsGroupsAreNamed is the grouping (§2.6): the three eyebrows are on
// screen and each group answers to its own accessibility name, so a field's
// group is a fact a screen reader can report.
func TestSettingsGroupsAreNamed(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{
			src: fixture(), channel: channelDirectHermes,
			endpoint: "http://127.0.0.1:9119", showHermes: true,
			settingsPath: "/home/u/.config/roost/settings.json",
		})
	}, uitest.Platform(ui.PlatformMacOS))
	a.Tap(settingsLabel)
	a.WaitFor(groupConnection)
	a.WaitFor(groupAppearance)
	a.WaitFor(groupAbout)
	a.Expect(groupConnection+" group", groupAppearance+" group", groupAbout+" group")
	// Each group holds what it says it does.
	a.In(uitest.Under(a.Get(groupConnection+" group"))).Expect(hermesSectionName, hubSectionName)
	a.In(uitest.Under(a.Get(groupAbout + " group"))).Expect(aboutSectionName)
}

// TestSettingsWebHasNoHermesSection: the browser has no loopback service to
// reach, so its Connection group is the hub alone — and it still has the
// appearance and about groups.
func TestSettingsWebHasNoHermesSection(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node {
		return newApp(webConfig(getenvFrom(nil), &fakeStore{}))
	}, uitest.Platform(ui.PlatformWeb))
	a.Tap(settingsLabel)
	a.WaitFor(groupConnection)
	a.WaitFor(groupAppearance)
	a.WaitFor(groupAbout)
	a.ExpectNo(hermesSectionName)
	a.WaitFor(helpHubURL)
	a.WaitFor(helpHubToken)
	a.WaitFor(aboutWebStore)
}

// TestSettingsSaveSaysWhatItDid is the feedback half of §2.6: a Save that worked
// used to close the sheet and say nothing, which is the same frame as a Save
// that did nothing. It now stays open and says which endpoint the window is on.
//
// The line is cleared when the sheet is reopened: a "Saved." left over from last
// time would be a claim about the endpoint that is no longer in the fields.
func TestSettingsSaveSaysWhatItDid(t *testing.T) {
	var saved []appSettings
	cfg := appConfig{
		src: fixture(), channel: channelDirectHermes,
		endpoint:     "http://127.0.0.1:9119",
		showHermes:   true,
		settingsPath: "/home/u/.config/roost/settings.json",
		saveSettings: func(s appSettings) error { saved = append(saved, s); return nil },
	}
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformMacOS))

	a.Tap(settingsLabel)
	a.ExpectNo(savedHermesText)
	a.In(uitest.Under(a.Get(hermesSectionName))).Tap(saveLabel)
	a.WaitFor(savedHermesText)
	if len(saved) == 0 {
		t.Fatal("Save wrote nothing")
	}

	// Done, then reopened: the confirmation belonged to that Save.
	a.Tap(doneLabel)
	a.Tap(settingsLabel)
	a.ExpectNo(savedHermesText)
}
