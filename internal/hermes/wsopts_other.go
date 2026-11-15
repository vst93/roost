//go:build !js

package hermes

import (
	"net/http"

	"github.com/coder/websocket"
)

// dialOptions is the handshake configuration for a direct Hermes connection.
// The token rides in a header, which only a non-browser dialer can set.
func dialOptions(header http.Header) (*websocket.DialOptions, error) {
	return &websocket.DialOptions{
		HTTPHeader:      header,
		CompressionMode: websocket.CompressionDisabled,
	}, nil
}
