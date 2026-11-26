package adapter

import (
	"context"

	"github.com/vst93/roost/internal/core"
)

// Creator starts a new session, for a runtime that can.
//
// It is a separate interface rather than a method on Adapter for the reason the
// others are: a history source has nothing to create with, and must not grow a
// method that can only say "unsupported". The New session entry is drawn only
// where CapNew is set, and CapNew is set only where this interface is
// implemented.
type Creator interface {
	// Create starts a session and returns it. The runtime chooses the id; the
	// caller shows the session as soon as the source lists it.
	Create(ctx context.Context, opts CreateOptions) (core.Session, error)
}

// CreateOptions is what a person chose when starting a session.
type CreateOptions struct {
	// Title is the name the runtime should give it, empty for the runtime's own.
	Title string
	// Cwd is where it should run, empty for the runtime's default.
	Cwd string
	// Text, when set, is the first message: a session started by asking
	// something, rather than an empty one waiting to be used.
	Text string
}
