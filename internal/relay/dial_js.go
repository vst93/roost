//go:build js

package relay

import (
	"context"
	"net/http"

	"github.com/coder/websocket"
)

// A browser cannot dial through a caller's transport or set handshake headers:
// the page's own WebSocket carries the request, and the relay authenticates it
// with the ticket in the URL.
func dialStream(ctx context.Context, url string, _ *http.Transport, _ http.Header) (*websocket.Conn, error) {
	ws, _, err := websocket.Dial(ctx, url, nil)
	return ws, err
}
