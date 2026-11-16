package main

import (
	"testing"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"
)

// The control follows the hub's answer, including when the adapter is unknown
// to this client. Switching agents must not latch the old answer or draft.
func TestNewSessionFollowsHubSendCapability(t *testing.T) {
	for _, name := range []string{"codex", "another-reader"} {
		t.Run(name, func(t *testing.T) {
			reader := hubFixture()
			reader.sendless = true
			writer := mountedFixture()
			srv := newAgentHubServer(t, reader, name, "tok", map[string]*hubFake{"writer": writer})
			src := newHTTPSource(hubConfig{URL: srv.URL, Token: "tok"})
			a := uitest.Mount(t, func() ui.Node { return newApp(appConfig{src: src}) }, uitest.Platform(ui.PlatformMacOS))

			a.WaitFor("2 sessions")
			a.WaitFor(sendOffText)
			if !a.Disabled(newLabel) {
				t.Fatal("New session is enabled on a channel with send:false")
			}
			a.Tap("Fix the build")
			a.WaitFor("why is it red")
			if !a.Disabled(placeholder) {
				t.Fatal("the read-only transcript has an editable composer")
			}
			a.ExpectNo(newTitle)

			a.Tap("writer")
			a.WaitFor("1 session")
			a.WaitGone(sendOffText)
			if a.Disabled(newLabel) {
				t.Fatal("New session stayed disabled after switching to send:true")
			}
			a.Tap(newLabel)
			a.WaitFor(newTitle)
			if a.Disabled(placeholder) {
				t.Fatal("the writable channel's new draft cannot be edited")
			}
			a.Type(placeholder, "unsent draft")

			a.Tap(name)
			a.WaitFor("2 sessions")
			a.WaitFor(sendOffText)
			if !a.Disabled(newLabel) || !a.Disabled(placeholder) {
				t.Fatal("write controls remained enabled after switching back to send:false")
			}
			a.ExpectNo(newTitle)
			a.Tap("Fix the build")
			a.WaitFor("why is it red")
			if got := len(reader.turns()) + len(writer.turns()); got != 0 {
				t.Fatalf("creating or switching a draft sent %d turns", got)
			}
		})
	}
}

// The action must also refuse stale presses, preserving the selected history
// and any text instead of clearing them into a draft that cannot be sent.
func TestNewSessionPreservesStateWhenUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sendOff bool
		sending bool
	}{
		{name: "read-only", sendOff: true},
		{name: "turn in flight", sending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fixture()
			s := quietState(src)
			s.selected.Set("s1")
			s.draft.Set("keep this text")
			s.evs = src.transcript["s1"]
			s.setRows()
			s.sendOff.Set(tc.sendOff)
			s.sending.Set(tc.sending)

			s.newSession()

			if s.newDraft.Peek() || s.selected.Peek() != "s1" || s.draft.Peek() != "keep this text" {
				t.Fatal("an unavailable New session action changed the selection or draft")
			}
			if len(s.evs) != len(src.transcript["s1"]) || len(s.rows.Peek()) == 0 {
				t.Fatal("an unavailable New session action cleared the transcript")
			}
		})
	}
}
