package hermes

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
	"github.com/vst93/roost/internal/core"
)

// A Hermes gateway reached through an SSH tunnel listens on 127.0.0.1, but its
// filesystem is the far host's. Attachments must travel as bytes through
// Hermes's own attach methods; naming a local path would hand the remote agent
// a file it cannot open.
func TestTunneledHermesUploadsAttachmentBytesInsteadOfLocalPaths(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(local, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var fileParams, imageMethod string
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		switch method {
		case "session.resume":
			return map[string]any{"session_id": "rt1", "stored_session_id": "s1", "execution_generation": 1}
		case "image.attach_bytes":
			mu.Lock()
			imageMethod = method
			mu.Unlock()
			return map[string]any{"attached": true, "path": "/remote/upload.png", "count": 1}
		case "file.attach":
			mu.Lock()
			if p, _ := params["path"].(string); p != "" {
				fileParams = "path=" + p
			} else {
				fileParams = "data_url"
			}
			mu.Unlock()
			return map[string]any{"attached": true, "ref_text": "@file:notes.txt"}
		case "prompt.submit":
			return map[string]any{"status": "streaming"}
		}
		return nil
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		g.handle(conn)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	a := New(Config{
		BaseURL: "http://127.0.0.1:9119", SourceID: "src", Token: "t",
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+port)
		},
	})
	t.Cleanup(func() { a.Close() })
	if a.cfg.SharesFilesystem() {
		t.Fatal("a tunneled gateway was treated as sharing this filesystem")
	}
	err := a.Send(t.Context(), core.SendRequest{
		Session: "s1", Text: "see",
		Attachments: []core.Attachment{
			{Kind: core.AttachmentImage, Name: "shot.png", MIME: "image/png", Data: []byte("png")},
			{Kind: core.AttachmentFile, Name: "notes.txt", Path: local},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if imageMethod != "image.attach_bytes" {
		t.Errorf("image attach method = %q, want image.attach_bytes", imageMethod)
	}
	if !strings.HasPrefix(fileParams, "data_url") {
		t.Errorf("file attach used %q, want bytes", fileParams)
	}
}
