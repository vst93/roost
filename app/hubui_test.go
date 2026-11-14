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
	a.Expect(externalConfirmText)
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

// TestAppShowsHubTokenRejection is ②: a wrong token reaches the screen as a
// sentence, and the list stays empty instead of pretending.
func TestAppShowsHubTokenRejection(t *testing.T) {
	server := newHubServer(t, hubFixture(), "tok")
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "stale"})

	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("hub rejected the token")
	a.Expect("0 sessions")
}

// TestAppShowsHubUnreachable is ③ at the UI level: no hub process, one sentence
// naming the address to check.
func TestAppShowsHubUnreachable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	src := newHTTPSource(hubConfig{URL: "http://" + addr, Token: "tok"})
	a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("hub unreachable: " + addr)
}

// TestAppWebNeedsHub is the web build's first run: no source, so the main area
// says "Set a hub to continue" (not a blank pane) and the composer is unusable.
func TestAppWebNeedsHub(t *testing.T) {
	cfg := webConfig(getenvFrom(nil), &fakeStore{})
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformWeb))

	a.Expect("Set a hub to continue", hubLabel, refreshLabel, newLabel)
	// The Hub button is the top-right corner of the window; the notice is in the
	// main area, under it and right of the session pane.
	hubFrame := a.Get(hubLabel).Frame
	emptyFrame := a.Get(hubNeededText).Frame
	refreshFrame := a.Get(refreshLabel).Frame
	if hubFrame[0] < 600 || hubFrame[1] > 60 {
		t.Errorf("Hub button at %v, want the top right", hubFrame)
	}
	if emptyFrame[0] < refreshFrame[0]+300 || emptyFrame[1] < hubFrame[1]+hubFrame[3] {
		t.Errorf("notice at %v, want it in the main area below the hub bar", emptyFrame)
	}
	a.ExpectNo(pickText)
	if !a.Disabled(placeholder) || !a.Disabled(sendLabel) {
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

	a.Tap(hubLabel)
	a.Expect(hubURLLabel, hubTokenLabel, saveLabel)
	a.Type(hubURLLabel, server.URL) // a bare URL: no scheme, no trailing slash
	a.Type(hubTokenLabel, "tok")
	a.Tap(saveLabel)

	a.WaitFor("2 sessions")
	a.ExpectNo(hubURLLabel) // the panel closed on a successful save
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

	a.Tap(hubLabel)
	a.Type(hubURLLabel, "127.0.0.1:7799")
	a.Tap(saveLabel)

	a.WaitFor(errHubIncomplete.Error())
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
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformWeb))

	a.Tap(hubLabel)
	a.Type(hubURLLabel, "127.0.0.1:7799")
	a.Type(hubTokenLabel, "tok")
	if got := a.Get(hubURLLabel).String(ops.PropTextFieldValue); got != "127.0.0.1:7799" {
		t.Errorf("Hub URL field = %q, want what was typed", got)
	}
	a.Tap(saveLabel)
	a.Tap(hubLabel) // reopen
	if got := a.Get(hubURLLabel).String(ops.PropTextFieldValue); got != "http://127.0.0.1:7799" {
		t.Errorf("Hub URL field after Save = %q, want the normalized value", got)
	}
	if got := a.Get(hubTokenLabel).String(ops.PropTextFieldValue); got != "tok" {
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
