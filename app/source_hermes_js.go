//go:build js

package main

import "errors"

// newHermesSource builds the direct-from-Hermes source. The browser cannot open
// Hermes' WebSocket (no request headers on a browser WebSocket, so the token
// could not be sent), so the web build refuses instead of silently degrading:
// it has to go through a hub (docs/PLAN.md, M3-H1).
func newHermesSource(endpoint) (Source, error) {
	return nil, errors.New("the browser build connects through a hub: run roostd serve --agent hermes and use its URL and token")
}
