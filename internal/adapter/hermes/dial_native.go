//go:build !js

package hermes

import (
	"context"
	"net/http"

	"github.com/coder/websocket"
)

// dialWebSocket sends the browser-only Origin header and a custom transport.
// The wasm build has no such options: the browser owns the handshake.
func dialWebSocket(ctx context.Context, url string, hdr http.Header, client *http.Client) (*websocket.Conn, error) {
	opts := &websocket.DialOptions{HTTPHeader: hdr}
	if client != nil {
		opts.HTTPClient = client
	}
	c, _, err := websocket.Dial(ctx, url, opts)
	return c, err
}
