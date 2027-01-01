package client

import (
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func TestListTimeoutGivesRemoteHistoryLonger(t *testing.T) {
	if got := listTimeout(core.Source{Kind: core.KindHistory, Remote: true}); got != 90*time.Second {
		t.Fatalf("remote history timeout = %s, want 90s", got)
	}
	if got := listTimeout(core.Source{Kind: core.KindPi, Remote: true}); got != 90*time.Second {
		t.Fatalf("read-only remote timeout = %s, want 90s", got)
	}
	if got := listTimeout(core.Source{Kind: core.KindHermes, Remote: true}); got != 20*time.Second {
		t.Fatalf("hermes timeout = %s, want 20s", got)
	}
}
