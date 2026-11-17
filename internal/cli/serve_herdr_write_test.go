package cli

// M146-F4: the hub's herdr write scope.
//
// `roostd serve --agent herdr` could list and read panes but every send answered
// 502 "no probe workspace was named", because the adapter's ProbeWorkspace was
// never set on the hub path. There was no way to set it: the flag only existed
// on `roostd send`. A window (whose only route to herdr is a hub) could
// therefore never write to a pane at all.
//
// The fix is one flag and one rule: the operator names the workspace, and a hub
// that was not given one says `send:false` instead of advertising a composer
// that can only fail.

import (
	"context"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/herdr"
)

// fakeHerdrAdapter is an opened herdr adapter with no socket behind it: enough
// to test the wiring, and it never talks to a real herdr.
func fakeHerdrAdapter(t *testing.T) *herdr.Adapter {
	t.Helper()
	t.Setenv("HERDR_SOCKET_PATH", "/nonexistent/herdr.sock")
	a, err := herdr.Open("/bin/false") // the CLI fallback must never be used
	if err != nil {
		t.Fatalf("herdr.Open: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
}

// A hub with no workspace named must not advertise send: the window draws a
// composer from that bit, and a composer that can only fail is a lie.
func TestServeHerdrWithoutProbeWorkspaceDoesNotAdvertiseSend(t *testing.T) {
	a := fakeHerdrAdapter(t)
	if a.Capabilities()&agent.CapSend == 0 {
		t.Fatal("herdr no longer advertises send: this test's premise is gone")
	}
	hb, _ := servedBackend(context.Background(), a)
	if hb.Sender != nil {
		t.Fatalf("a hub with no --herdr-probe-workspace was wired as a sender (%T)", hb.Sender)
	}
}

// With the workspace named, the send bit is on and the adapter carries the
// scope it will enforce.
func TestServeHerdrWithProbeWorkspaceAdvertisesSend(t *testing.T) {
	a := fakeHerdrAdapter(t)
	if err := applyProbeWorkspace([]servedAgent{{name: "herdr", a: a}}, " wPROBE "); err != nil {
		t.Fatalf("applyProbeWorkspace: %v", err)
	}
	if a.ProbeWorkspace != "wPROBE" {
		t.Fatalf("ProbeWorkspace = %q, want the trimmed wPROBE", a.ProbeWorkspace)
	}
	hb, _ := servedBackend(context.Background(), a)
	if hb.Sender == nil {
		t.Fatal("a scoped hub was not wired as a sender")
	}
}

// A flag that cannot do anything is refused, not ignored: "I passed it and
// sends still failed" is the silent no-op this whole milestone is about.
func TestServeRefusesProbeWorkspaceWithoutHerdr(t *testing.T) {
	err := applyProbeWorkspace(nil, "wPROBE")
	if err == nil {
		t.Fatal("--herdr-probe-workspace with no herdr agent was accepted")
	}
	if !strings.Contains(err.Error(), "--agent herdr") {
		t.Fatalf("error should say what to add, got %v", err)
	}
}

// Empty is the default and must stay a no-op: every existing invocation of
// `roostd serve` has no such flag and must behave exactly as before.
func TestApplyProbeWorkspaceEmptyIsNoOp(t *testing.T) {
	a := fakeHerdrAdapter(t)
	if err := applyProbeWorkspace([]servedAgent{{name: "herdr", a: a}}, "  "); err != nil {
		t.Fatalf("an empty workspace was refused: %v", err)
	}
	if a.ProbeWorkspace != "" {
		t.Fatalf("ProbeWorkspace = %q, want empty", a.ProbeWorkspace)
	}
}

// The flag reaches applyProbeWorkspace through Run, not only through the
// helper: a typo in the flag name would otherwise leave every test above green.
// A hub serving only codex cannot use the flag, so the refusal proves the value
// was parsed and carried all the way to the check.
func TestServeFlagReachesTheProbeWorkspaceCheck(t *testing.T) {
	err := Run([]string{"serve", "--agent", "codex", "--token", "t",
		"--listen", "127.0.0.1:0", "--herdr-probe-workspace", "wPROBE"})
	if err == nil || !strings.Contains(err.Error(), "wPROBE") {
		t.Fatalf("err = %v, want a refusal naming the workspace", err)
	}
}
