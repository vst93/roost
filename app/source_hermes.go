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

// newSource is the M0-H read-only Source over ~/.hermes/state.db, as-is. The
// app itself now picks its source in config_desktop.go (ROOST_HUB decides); this
// constructor is what the opt-in tests use to read the real database directly.
//
// The web build never has it: modernc.org/sqlite (pure Go, no cgo) still has no
// js/wasm support, so a browser cannot open the file at all. That is a real
// M3-H1 finding, recorded in docs/M3-H1.md §3.1, and it is why the web build is
// HTTP-only (source_web.go).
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

// ChannelKind implements localChannel (channel.go): this Source reads
// ~/.hermes/state.db on this machine, with no hub in between.
func (h *hermesSource) ChannelKind() channelKind { return channelDirectDB }

func (h *hermesSource) Transcript(ctx context.Context, id string) ([]proto.Event, error) {
	a, err := h.adapter()
	if err != nil {
		return nil, err
	}
	events, _, err := a.Transcript(ctx, id, agent.Cursor{}, 0)
	return events, err
}

// Send drives one headless turn through the M1-H adapter: the same `hermes chat`
// child process roostd send uses, with its timeout, its source-label ladder and
// its process-group kill. The turn's context is the UI's: cancelling it (the
// Cancel button) kills the child, and the adapter reports a ChatError.
func (h *hermesSource) Send(ctx context.Context, req SendRequest) (SendResult, error) {
	a, err := h.adapter()
	if err != nil {
		return SendResult{}, err
	}
	res, err := a.Send(ctx, agent.SendRequest{
		SessionID: req.SessionID,
		New:       req.New,
		Cwd:       req.Cwd,
		Text:      req.Text,
		OnEvent:   req.OnEvent,
	})
	if err != nil {
		// A turn that died still leaves a session behind; report the id it got so
		// the UI can keep pointing at it.
		if res == nil {
			return SendResult{}, err
		}
		return SendResult{SessionID: res.SessionID, Text: res.Text}, err
	}
	return SendResult{SessionID: res.SessionID, Text: res.Text}, nil
}
