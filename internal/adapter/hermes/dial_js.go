//go:build js

package hermes

import (
	"context"
	"net/http"

	"github.com/coder/websocket"
)

// The browser's WebSocket API owns the handshake: headers, Origin and the
// transport are not a page's to set, so only the subprotocol list is passed.
func dialWebSocket(ctx context.Context, url string, _ http.Header, _ *http.Client) (*websocket.Conn, error) {
	c, _, err := websocket.Dial(ctx, url, nil)
	return c, err
}
