package cli

import (
	"errors"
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
