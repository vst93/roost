package main

import (
	"net"
	"testing"

	"github.com/egoist/asuka/ops"
	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
)

// TestAppOverHub is ① at the UI level: the app's whole read and write path over
// the real hub, with a fake backend. Nothing here touches a database, a hub
// process or a model.
func TestAppOverHub(t *testing.T) {
	backend := hubFixture()
	server := newHubServer(t, backend, "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Expect("Fix the build", "Ship it")
	// D0 rule 8 / §4: the header names the channel this window is on.
	a.Expect(hubLabelPrefix + src.addr())

	a.Tap("Fix the build")
	a.WaitFor("why is it red")
	a.Expect("fixed it")

	a.Type(placeholder, "reply with exactly: OK")
	a.Tap(sendLabel)
	// s1 came from the GUI, so roost does not own it: the first press arms and
	// says why, the second one sends (docs/M2-D0.md §3).
	a.Expect(externalConfirmTxt)
	if n := len(backend.turns()); n != 0 {
		t.Fatalf("the first press sent %d turns, want none", n)
	}
	a.Tap(sendLabel)
	a.WaitGone(sendingLabel)
	// The re-read that follows a turn is the authority: the hub's transcript for
	// s1 is unchanged (the fake does not write the turn), so the app shows it
	// rather than the turn's streamed frames. TestHTTPSourceSend is what proves
	// those frames arrived.
	a.Expect("fixed it")
	if got := fieldText(t, a); got != "" {
		t.Errorf("field after the turn = %q, want empty", got)
	}

	turns := backend.turns()
	if len(turns) != 1 || turns[0].SessionID != "s1" || turns[0].Text != "reply with exactly: OK" {
		t.Fatalf("turns = %+v, want one resume of s1", turns)
	}
}

// TestAppShowsHubTokenRejection is ② at the UI level: a wrong token is not an
// empty list. The hub is up and refused the token, so the main area is the
// connect guidance with its own second sentence (M3-H6 §3) — no "0 sessions",
// no "Pick a session" — and, since M16-H7, the header says (token) instead of
// (offline): the hub answered, it is not the address that is wrong.
func TestAppShowsHubTokenRejection(t *testing.T) {
	server := newHubServer(t, hubFixture(), "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "stale"})

	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, settingsPath: "/home/u/.config/roost/settings.json"})
	}, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(connectHubTitle)
	a.Expect(connectHubLine, connectHubUnauthorized, openSettingsLabel, retryLabel)
	a.Expect("hub · " + endpointAddr(server.URL) + tokenSuffix)
	// M148-F6: the hub is up and refused the token, so the command shown is the
	// one that reads the token it wrote — not the one that starts it again.
	a.Expect("cat " + hubTokenFile("/home/u/.config/roost/settings.json"))
	a.ExpectNo("0 sessions", pickText, offlineSuffix, hubStartCommand)
}

// TestAppShowsHubUnreachable is ③ at the UI level, in M3-H6's shape: no hub
// process, so the main area is the connect guidance — not an empty list.
func TestAppShowsHubUnreachable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	src := newHTTPSource(hubConfig{URL: "http://" + addr, Token: "tok"})
	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: src, channel: channelHub, endpoint: "http://" + addr})
	}, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor(connectHubTitle)
	a.Expect(connectHubLine, hubStartCommand, openSettingsLabel, retryLabel)
	a.Expect("hub · " + addr + " (offline)")
	a.ExpectNo("0 sessions")
}

// TestAppWebNeedsHub is the web build's first run: no source, so the main area
// says "Set a hub to continue" (not a blank pane) and the composer is unusable.
func TestAppWebNeedsHub(t *testing.T) {
	cfg := webConfig(getenvFrom(nil), &fakeStore{})
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformWeb))

	a.Expect("Set a hub to continue", settingsLabel, refreshLabel, newLabel)
	// M3-H6 §1: the settings entry is at the top of the sidebar, left of the
	// main area; the notice is in the main area, under the header.
	settingsFrame := a.Get(settingsLabel).Frame
	emptyFrame := a.Get(hubNeededText).Frame
	refreshFrame := a.Get(refreshLabel).Frame
	if settingsFrame[0] > refreshFrame[0]+200 || settingsFrame[1] > refreshFrame[1]+80 {
		t.Errorf("Settings button at %v, want the sidebar's top", settingsFrame)
	}
	if emptyFrame[0] < refreshFrame[0]+300 || emptyFrame[1] < settingsFrame[1]+settingsFrame[3] {
		t.Errorf("notice at %v, want it in the main area below the sidebar's top", emptyFrame)
	}
	a.ExpectNo(pickText)
	if !a.Disabled(placeholder) {
		t.Error("the composer is usable with no hub configured")
	}
}

// TestAppWebHubPanelSavesAndReconnects is ④ and the web settings panel: Hub →
// Hub URL + Token → Save stores both in localStorage and reconnects at once, so
// the list under the panel is the new hub's. A new session then sends with no
// cwd, because a browser has no home directory.
func TestAppWebHubPanelSavesAndReconnects(t *testing.T) {
	backend := hubFixture()
	server := newHubServer(t, backend, "tok")
	store := &fakeStore{}

	cfg := webConfig(getenvFrom(nil), store)
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformWeb))
	a.Expect("Set a hub to continue")

	a.Tap(settingsLabel)
	// The web build's panel is the Hub section only: a browser cannot reach a
	// loopback service, so there is nothing else to configure.
	hub := a.In(uitest.Under(a.Get(hubSectionName)))
	a.Expect(hubURLLabel, hubTokenLabel, saveLabel, testLabel)
	a.ExpectNo(hermesSectionName)
	hub.Type(hubURLLabel, server.URL) // a bare URL: no scheme, no trailing slash
	hub.Type(hubTokenLabel, "tok")
	hub.Tap(saveLabel)

	a.WaitFor("2 sessions")
	// M157-U4: a successful Save keeps the sheet open and says what it did —
	// closing silently was the same frame as a Save that did nothing.
	a.Expect(savedHubText)
	a.Tap(doneLabel)
	a.WaitGone(hubURLLabel)
	a.Expect("Pick a session")

	saved := store.all()
	if saved[hubURLKey] != server.URL || saved[hubTokenKey] != "tok" {
		t.Fatalf("store = %v, want roost.hub=%s roost.token=tok", saved, server.URL)
	}

	// The reconnected source is the one the hub accepts, and a new session's
	// turn goes out with an empty cwd (the hub's adapter picks).
	a.Tap(newLabel)
	a.Type(placeholder, "first turn")
	a.Tap(sendLabel)
	a.WaitGone(sendingLabel)
	a.Expect("hub-new-session") // the header follows the session the hub created

	turns := backend.turns()
	if len(turns) != 1 || !turns[0].New || turns[0].Cwd != "" {
		t.Fatalf("turns = %+v, want one New with no cwd", turns)
	}
}

// TestAppWebHubPanelNeedsBothHalves: Save with half a config keeps the panel
// open and says what is missing; nothing is stored.
func TestAppWebHubPanelNeedsBothHalves(t *testing.T) {
	store := &fakeStore{}
	a := uitest.Mount(t, func() ui.Node { return newApp(webConfig(getenvFrom(nil), store)) }, uitest.Platform(ui.PlatformWeb))

	a.Tap(settingsLabel)
	hub := a.In(uitest.Under(a.Get(hubSectionName)))
	hub.Type(hubURLLabel, "127.0.0.1:7799")
	hub.Tap(saveLabel)

	a.WaitFor(errHubIncomplete().Error())
	a.Expect(hubTokenLabel) // still open, so the token can be typed
	if got := store.all(); len(got) != 0 {
		t.Errorf("store = %v, want nothing saved from an incomplete config", got)
	}
}

// TestAppWebUsesStoredHubOnStartup is ④'s other half: the page's remembered hub
// is used at startup, with no panel interaction at all.
func TestAppWebUsesStoredHubOnStartup(t *testing.T) {
	backend := hubFixture()
	server := newHubServer(t, backend, "stored")
	store := &fakeStore{}
	_ = store.Set(hubURLKey, server.URL)
	_ = store.Set(hubTokenKey, "stored")

	a := uitest.Mount(t, func() ui.Node { return newApp(webConfig(getenvFrom(nil), store)) }, uitest.Platform(ui.PlatformWeb))
	a.WaitFor("2 sessions")
	a.ExpectNo(hubNeededText)
	a.Expect("Pick a session")
}

// TestHubPanelFieldsHoldWhatWasTyped keeps the panel honest: the URL field shows
// the normalized value after Save, so a typo is visible, not silently rewritten.
func TestHubPanelFieldsHoldWhatWasTyped(t *testing.T) {
	store := &fakeStore{}
	cfg := webConfig(getenvFrom(nil), store)
	var s *state
	a := uitest.Mount(t, func() ui.Node { s = newState(cfg); return s.view() }, uitest.Platform(ui.PlatformWeb))

	a.Tap(settingsLabel)
	hub := a.In(uitest.Under(a.Get(hubSectionName)))
	hub.Type(hubURLLabel, "127.0.0.1:7799")
	hub.Type(hubTokenLabel, "tok")
	if got := hub.Get(hubExampleURL).String(ops.PropTextFieldValue); got != "127.0.0.1:7799" {
		t.Errorf("Hub URL field = %q, want what was typed", got)
	}
	a.Tap(doneLabel)     // the sheet's own close
	a.Tap(settingsLabel) // reopen
	hub = a.In(uitest.Under(a.Get(hubSectionName)))
	if got := hub.Get(hubExampleURL).String(ops.PropTextFieldValue); got != "127.0.0.1:7799" {
		t.Errorf("Hub URL field after closing = %q, want what was typed", got)
	}
	hub.Tap(saveLabel)
	hub.Expect(savedHubText) // a successful Save says so, in the sheet it saved
	a.Tap(doneLabel)
	a.WaitGone(hubURLLabel)
	a.Tap(settingsLabel) // and it opens on what was saved
	hub = a.In(uitest.Under(a.Get(hubSectionName)))
	if got := hub.Get(hubExampleURL).String(ops.PropTextFieldValue); got != "http://127.0.0.1:7799" {
		t.Errorf("Hub URL field after Save = %q, want the normalized value", got)
	}
	if got := s.hubToken.Peek(); got != "tok" {
		t.Errorf("Token field after Save = %q, want the token back", got)
	}
}

// TestHubTurnText: the reply is the terminal result frame's text when it has
// one, else the assistant frames joined — the same rule as the direct adapter.
func TestHubTurnText(t *testing.T) {
	events := []proto.SendEvent{
		{Type: proto.EventAssistantText, Text: "AG"},
		{Type: proto.EventAssistantText, Text: "AIN"},
	}
	if got := turnText(events); got != "AGAIN" {
		t.Errorf("turnText = %q, want AGAIN", got)
	}
	events = append(events, proto.SendEvent{Type: proto.EventTurnResult, Text: "AGAIN."})
	if got := turnText(events); got != "AGAIN." {
		t.Errorf("turnText with a result frame = %q, want AGAIN.", got)
	}
	if got := turnText(nil); got != "" {
		t.Errorf("turnText(nil) = %q, want empty", got)
	}
}
