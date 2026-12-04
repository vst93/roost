package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestRelayRequiresAuthAndProxiesRPC(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "herdr.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				line, err := bufio.NewReader(nc).ReadBytes('\n')
				if err != nil {
					return
				}
				var req map[string]any
				_ = json.Unmarshal(line, &req)
				_ = json.NewEncoder(nc).Encode(map[string]any{
					"id":     req["id"],
					"result": map[string]any{"echo": req["method"]},
				})
			}(c)
		}
	}()

	srv := NewServer(Config{
		Token:   "secret-token",
		Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: sock}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unauthenticated request must be rejected.
	resp, err := http.Get(ts.URL + "/v1/targets")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", resp.StatusCode)
	}

	// Authenticated RPC over DialRPCStream round-trips JSON-RPC lines.
	conn, err := DialRPCStream(context.Background(), ts.URL, "secret-token", "herdr-tui", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(`{"id":"1","method":"pane.list","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ID     string            `json:"id"`
		Result map[string]string `json:"result"`
	}
	if err := json.Unmarshal(line, &out); err != nil {
		t.Fatal(err)
	}
	if out.ID != "1" || out.Result["echo"] != "pane.list" {
		t.Fatalf("unexpected rpc response: %+v", out)
	}
}

func TestRelayBinaryStreamProxiesHerdrClientSocket(t *testing.T) {
	dir := t.TempDir()
	apiSocket := filepath.Join(dir, "herdr.sock")
	clientSocket := filepath.Join(dir, "herdr-client.sock")
	ln, err := net.Listen("unix", clientSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		msg := make([]byte, 4)
		if _, err := io.ReadFull(conn, msg); err != nil {
			return
		}
		_, _ = conn.Write([]byte("pong"))
	}()

	srv := NewServer(Config{Token: "secret-token", Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: apiSocket}}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := DialBinaryStream(ctx, ts.URL, "secret-token", "herdr-tui", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != "pong" {
		t.Fatalf("binary stream response = %q, want pong", got)
	}
}

func TestRelayRefusesStartWithoutToken(t *testing.T) {
	srv := NewServer(Config{ListenAddr: "127.0.0.1:0"})
	if err := srv.Start(context.Background()); err == nil {
		t.Fatal("expected error starting relay without token")
	}
}
