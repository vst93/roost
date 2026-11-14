package main

import (
	"context"

	"github.com/vst93/roost/internal/proto"
)

// Source is the read-only data the UI needs. The Asuka view layer talks to this
// and nothing else, so the app can be mounted in a test with a fake (see
// app_test.go), and the desktop build reads state.db while the web build does
// not have to (source_web.go).
//
// Both methods block (they hit the disk or the network), so callers must run
// them off the main thread and ui.Post the result back (docs/data.md).
type Source interface {
	Sessions(ctx context.Context) ([]proto.Session, error)
	Transcript(ctx context.Context, id string) ([]proto.Event, error)
}
