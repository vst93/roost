//go:build !js

package relay

import (
	"context"
	"net/http"

	"github.com/coder/websocket"
)

// dialStream opens the relay's event stream over a caller's transport, which is
// how an SSH tunnel or a pinned dialer reaches it.
func dialStream(ctx context.Context, url string, tr *http.Transport, headers http.Header, _, _ string) (*websocket.Conn, error) {
	ws, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPClient:      &http.Client{Transport: tr},
		HTTPHeader:      headers,
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		if resp != nil {
			return nil, &relayDialStatusError{status: resp.StatusCode, err: err}
		}
		return nil, err
	}
	return ws, nil
}
