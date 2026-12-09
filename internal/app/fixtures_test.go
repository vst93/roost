package app

import (
	"context"
	"time"

	"github.com/vst93/roost/internal/core"
)

// testFixture is the conversation set the interaction tests share: a session
// needing attention, a recent one and an older pinned one. It lives here rather
// than beside the feature that first needed it, because deleting that feature
// must not take the fixture the other tests embed.
type testFixture struct{}

func (testFixture) Caps() core.Cap                                                { return core.CapList | core.CapRead }
func (testFixture) Close() error                                                  { return nil }
func (testFixture) Transcript(context.Context, string, int) ([]core.Event, error) { return nil, nil }
func (testFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{
		{ID: "need", Title: "Pending approval", Status: core.StatusBlocked, Pending: 1, Updated: time.Unix(5, 0)},
		{ID: "recent", Title: "Recent conversation", Status: core.StatusIdle, Updated: time.Unix(50, 0)},
		{ID: "pin", Title: "Older pinned", Status: core.StatusIdle, Updated: time.Unix(1, 0)},
	}, nil
}
