//go:build !js

package hermes

import (
	"context"
	"net/http"

	"github.com/coder/websocket"
)

// dialWebSocket sends the browser-only Origin header, the relay credential
// when this Hermes connection is proxied, and the adapter's own HTTP transport
// so SSH tunnels work for WebSockets too.
func dialWebSocket(ctx context.Context, url string, hdr http.Header, client *http.Client, relayBase, token string) (*websocket.Conn, error) {
	if relayBase != "" && token != "" {
		hdr.Set("Authorization", "Bearer "+token)
	}
	opts := &websocket.DialOptions{HTTPHeader: hdr}
	if client != nil {
		opts.HTTPClient = client
	}
	c, _, err := websocket.Dial(ctx, url, opts)
	return c, err
}
