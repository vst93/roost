package main

import (
	"context"

	"github.com/vst93/roost/internal/proto"
)

// SendRequest is one user turn as the UI asks for it: resume SessionID, or
// start a new session (New) in Cwd. It mirrors the adapter's own request
// (internal/agent.SendRequest) without making the view layer depend on the
// adapter package, so the web build and the tests can implement it too.
type SendRequest struct {
	// SessionID resumes an existing session. Empty with New false is invalid.
	SessionID string
	// New starts a new session instead of resuming one.
	New bool
	// Cwd is where a new session is created (New only).
	Cwd string
	// Text is the user turn.
	Text string
	// OnEvent, when set, receives each event as the turn produces it. It runs on
	// the sending goroutine, so it must hand its work to ui.Post instead of
	// touching a signal.
	OnEvent func(proto.SendEvent) error
}

// SendResult is what one turn ended with.
type SendResult struct {
	// SessionID is the session the turn ran in. For New it is the id the backend
	// created; "" when the adapter could not recover one.
	SessionID string
	// Text is the turn's whole reply as its terminal frame reported it.
	Text string
}

// Source is the data the UI needs: the read surface (Sessions / Transcript) and,
// from M3-H2 on, the write surface (Send). The Asuka view layer talks to this
// and nothing else, so the app can be mounted in a test with a fake (see
// app_test.go), and the desktop build talks to the local service while the web
// build goes through a hub (source_web.go).
//
// Every method blocks (it hits the disk or spawns a process), so callers must
// run them off the main thread and ui.Post the result back (docs/data.md).
type Source interface {
	Sessions(ctx context.Context) ([]proto.Session, error)
	Transcript(ctx context.Context, id string) ([]proto.Event, error)
	Send(ctx context.Context, req SendRequest) (SendResult, error)
}
