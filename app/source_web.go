//go:build js

package main

import (
	"context"
	"errors"

	"github.com/vst93/roost/internal/proto"
)

// errWebNoDatabase is what the browser build shows: it cannot read the local
// state.db, so it needs the hub's HTTP/SSE source (M4). Saying so beats an empty
// list that looks like "no sessions".
var errWebNoDatabase = errors.New(
	"web build: a browser cannot open ~/.hermes/state.db " +
		"(modernc.org/sqlite has no js/wasm build); the web UI needs the roostd " +
		"HTTP source, which lands in M4")

// newSource is the web Source: a placeholder that reports the limitation
// instead of pretending to have data. The desktop build uses source_hermes.go.
func newSource() Source { return webSource{} }

type webSource struct{}

func (webSource) Sessions(context.Context) ([]proto.Session, error) {
	return nil, errWebNoDatabase
}

func (webSource) Transcript(context.Context, string) ([]proto.Event, error) {
	return nil, errWebNoDatabase
}

// Send fails the same way: a browser has no way to spawn `hermes chat`, so the
// web build's composer shows the error instead of pretending to send.
func (webSource) Send(context.Context, SendRequest) (SendResult, error) {
	return SendResult{}, errWebNoDatabase
}
