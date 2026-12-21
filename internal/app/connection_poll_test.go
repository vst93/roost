package app

import (
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

// A terminal without a live control stream polls its screen; a remote pane's
// read is a network round trip, so it polls slower than a local socket and
// still refreshes quickly right after input.
func TestTerminalPollDelayIsSlowerForRemotePanes(t *testing.T) {
	a := &App{}
	local := &termPane{source: core.Source{Transport: ""}}
	remote := &termPane{source: core.Source{Transport: "ssh", Remote: true}}
	if got := a.terminalPollDelay(local); got != 250*time.Millisecond {
		t.Fatalf("local terminal poll = %v, want 250ms", got)
	}
	if got := a.terminalPollDelay(remote); got != time.Second {
		t.Fatalf("remote terminal poll = %v, want 1s", got)
	}
	local.inputReceived, remote.inputReceived = true, true
	if got := a.terminalPollDelay(local); got != 40*time.Millisecond {
		t.Fatalf("local input poll = %v, want 40ms", got)
	}
	if got := a.terminalPollDelay(remote); got != 150*time.Millisecond {
		t.Fatalf("remote input poll = %v, want 150ms", got)
	}
}
