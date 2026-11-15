//go:build js

package hermes

import (
	"errors"
	"net/http"

	"github.com/coder/websocket"
)

// ErrNoDirectWS is returned when a browser build tries to talk to Hermes
// directly. The browser's WebSocket API cannot set request headers, so the
// session token could not be sent; and the hub is the only data source for the
// web build anyway (see docs/PLAN.md, M3-H1).
var ErrNoDirectWS = errors.New("hermes: a browser cannot open a direct WebSocket (no request headers); connect through a roostd hub instead")

func dialOptions(http.Header) (*websocket.DialOptions, error) {
	return nil, ErrNoDirectWS
}
