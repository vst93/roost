package herdrcore

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestSendUploadsAttachmentsForRemoteCore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "default.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	sent := make(chan string, 1)
	uploaded := make(chan string, 1)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				rd := bufio.NewReader(c)
				for {
					line, err := rd.ReadBytes('\n')
					if err != nil {
						return
					}
					var req struct {
						ID     json.RawMessage `json:"id"`
						Method string          `json:"method"`
						Params json.RawMessage `json:"params"`
					}
					if json.Unmarshal(line, &req) != nil {
						return
					}
					if req.Method == "terminal.send" {
						var p struct {
							Text string `json:"text"`
						}
						_ = json.Unmarshal(req.Params, &p)
						sent <- p.Text
					}
					out, _ := json.Marshal(map[string]any{
						"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{},
					})
					_, _ = c.Write(append(out, '\n'))
				}
			}(c)
		}
	}()
	local := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(local, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := New(Config{
		Socket: path, SourceID: "hc",
		Upload: func(_ context.Context, name string, data []byte) (string, error) {
			uploaded <- name + ":" + string(data)
			return "/tmp/roost-uploads-1000/roost-xyz-" + name, nil
		},
	})
	defer a.Close()
	err = a.Send(t.Context(), core.SendRequest{
		Session: "t7", Text: "see",
		Attachments: []core.Attachment{{Kind: core.AttachmentFile, Name: "notes.txt", Path: local}},
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-uploaded:
		if got != "notes.txt:hello" {
			t.Fatalf("uploaded = %q", got)
		}
	default:
		t.Fatal("attachment was not uploaded")
	}
	gotSent := <-sent
	if !strings.Contains(gotSent, "/tmp/roost-uploads-1000/roost-xyz-notes.txt") || strings.Contains(gotSent, local) {
		t.Fatalf("sent = %q", gotSent)
	}
}
