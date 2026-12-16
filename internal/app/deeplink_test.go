package app

import (
	"github.com/vst93/roost/internal/core"
	"testing"
)

func TestSessionURLRoundTrips(t *testing.T) {
	cases := []core. // TestSessionURLRoundTrips is the contract a notification relies on: the link
		// it carries opens the session it names, whatever characters the runtime chose
		// for the id.
		// TestUnknownLinkIsNotAnError: a stale shortcut must not open a dialog.
		SessionKey{{Source: "demo", ID: "s1"}, {Source: "hermes", ID: "20261126_121937_7a69152e"}, {Source: "local-abc", ID: "local-3725da899b7877641c0e4e27744487e8c2b88c527d385bc48243a562a9024ede"}, {Source: "herdr-tui", ID: "w4G:p1"}}
	for _, k := range cases {
		link := SessionURL(k)
		a := newTest(t)
		waitSessions(t, a)
		if !a.HandleURL(link) {
			t.Errorf("%s was not understood", link)
			continue
		}
		if !a.hasSel.Get() {
			t.Errorf("%s did not open a session", link)
			continue
		}
		if a.selected.Get().Source != k.Source || a.selected.Get().ID != k.ID {
			t.Errorf("%s opened %+v, want %+v", link, a.selected.Get(), k)
		}
	}
}
func TestDeepLinks(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	if !a.HandleURL("roost://settings") {
		t.Fatal("settings link refused")
	}
	if a.screen.Get() != ScreenSettings {
		t.Errorf("screen = %v after roost://settings", a.screen.Get())
	}
	a.screen.Set(ScreenChat)
	if !a.HandleURL("roost://search?q=upload") {
		t.Fatal("search link refused")
	}
	if a.sidebarNav.query != "upload" {
		t.Errorf("query = %q, want upload in the sidebar search", a.sidebarNav.query)
	}
	if !a.focusSidebarSearchPending && a.sidebarSearchFieldEl == nil {
		t.Error("the search link did not focus the sidebar search")
	}
	a.setSidebarQuery("")
	if !a.HandleURL("roost://open") {
		t.Error("open link refused")
	}
}

func TestUnknownLinkIsNotAnError(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	for _, raw := range []string{"roost://nonsense", "https://example.com", "not a url at all", "roost://session/onlysource"} {
		if a.HandleURL(raw) {
			t.Errorf("%q was accepted", raw)
		}
	}
}
func TestCommandLineURL(t *testing.T) {
	cases := map[string]string{"roost://session/demo/s1": "roost://session/demo/s1", "ROOST://session/demo/s1": "ROOST://session/demo/s1", "": "", "--flag": ""}
	for arg, want := range cases {
		var args []string
		if arg != "" {
			args = []string{"/usr/bin/roost", arg}
		}
		if got := CommandLineURL(args); got != want {
			t.Errorf("CommandLineURL(%v) = %q, want %q", args, got, want)
		}
	}
}
