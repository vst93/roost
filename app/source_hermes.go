//go:build !js

package main

import (
	"context"
	"log"
	"sync"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/hermes"
	"github.com/vst93/roost/internal/proto"
)

// newSource is the desktop/mobile Source: the M0-H read-only adapter over
// ~/.hermes/state.db.
//
// The web build uses source_web.go instead: modernc.org/sqlite (pure Go, no cgo)
// still has no js/wasm support, so a browser cannot open the file at all. That
// is a real M3-H1 finding, recorded in docs/M3-H1.md.
func newSource() Source { return &hermesSource{} }

// hermesSource keeps one adapter open for the app's lifetime; the adapter is
// read-only (mode=ro + query_only) and single-connection, so concurrent
// List/Transcript calls serialize instead of racing.
type hermesSource struct {
	path string // "" means hermes.DefaultDBPath

	mu sync.Mutex
	a  *hermes.Adapter
}

// adapter opens the database on first use. Opening validates the schema, which
// reads the file, so it must not happen on the main thread.
func (h *hermesSource) adapter() (*hermes.Adapter, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.a != nil {
		return h.a, nil
	}
	a, err := hermes.Open(h.path)
	if err != nil {
		return nil, err
	}
	h.a = a
	log.Printf("roost: hermes state.db = %s (read-only)", a.Path())
	return a, nil
}

func (h *hermesSource) Sessions(ctx context.Context) ([]proto.Session, error) {
	a, err := h.adapter()
	if err != nil {
		return nil, err
	}
	// Default listing: foreground sources only, newest activity first (M0-H).
	return a.List(ctx, agent.ListOptions{})
}

func (h *hermesSource) Transcript(ctx context.Context, id string) ([]proto.Event, error) {
	a, err := h.adapter()
	if err != nil {
		return nil, err
	}
	events, _, err := a.Transcript(ctx, id, agent.Cursor{}, 0)
	return events, err
}
