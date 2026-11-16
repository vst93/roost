package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/hub"
)

// M92-S9: the real pipeline is adapter → hubBackend → classifyUpstream → hub.
// classifyUpstream rewrites several error shapes (%w-wrapping them onto hub
// sentinels); the "listed but no body" type has to survive it untouched, or the
// hub sees a plain error and answers 502 again. Passing nil as the adapter is
// safe here: classifyUpstream only reaches for it on the unreachable branch.
func TestClassifyUpstreamKeepsNoBody(t *testing.T) {
	noBody := &agent.NoBody{Msg: `claude: session "s-1" has no transcript: …`}

	got := classifyUpstream(nil, noBody)
	if got != error(noBody) {
		t.Fatalf("classifyUpstream returned %T %q, want the same *agent.NoBody", got, got)
	}
	var typed *agent.NoBody
	if !errors.As(got, &typed) {
		t.Fatalf("classifyUpstream returned %T, want something wrapping *agent.NoBody", got)
	}
	if errors.Is(got, hub.ErrNotFound) {
		t.Fatal("classifyUpstream turned it into hub.ErrNotFound: the hub would prefix the sentence with \"not found: \"")
	}
	if got.Error() != noBody.Msg {
		t.Fatalf("message = %q, want the adapter's sentence verbatim", got.Error())
	}
}

// M93-S10: an id the adapter looked for and did not find is 404 because of the
// *type*, not because the sentence happens to contain "unknown session".
//
// The two directions are the point: a NoSession whose wording nobody has ever
// seen still becomes ErrNotFound (so an adapter may reword its message), and a
// plain error that merely reads "unknown session" is *not* promoted (the hub
// stops guessing from prose). Before M93 the first case was a 502 and the second
// a 404.
func TestUnknownSessionIsATypeNotASubstring(t *testing.T) {
	typed := &agent.NoSession{
		Msg: "herdr: no pane 9 in herdr agent list (it was closed)",
		Err: errors.New("pane 9 is gone"),
	}
	got := classifyUpstream(nil, typed)
	if !errors.Is(got, hub.ErrNotFound) {
		t.Fatalf("classifyUpstream(%q) = %v, want hub.ErrNotFound", typed.Msg, got)
	}
	if !strings.Contains(got.Error(), typed.Msg) {
		t.Fatalf("message = %q, want the adapter's sentence kept", got.Error())
	}
	if !errors.Is(got, typed.Err) {
		t.Fatal("the upstream cause must stay reachable through the wrap")
	}

	prose := errors.New("codex: unknown session \"s-1\"")
	if got := classifyUpstream(nil, prose); errors.Is(got, hub.ErrNotFound) {
		t.Fatalf("a bare sentence still decided the status: %v", got)
	}
}
