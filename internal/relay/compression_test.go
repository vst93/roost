package relay

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func compressionRawRequest(t *testing.T, method, url, token, acceptEncoding string) (*http.Response, []byte) {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func compressionGunzip(t *testing.T, data []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	return out
}

func TestRelayGzipCompressesLargeOwnResponsesOnly(t *testing.T) {
	targets := make([]Target, 0, 80)
	for i := 0; i < 80; i++ {
		targets = append(targets, Target{
			ID:   fmt.Sprintf("herdr-%02d", i),
			Kind: "herdr-tui",
			Addr: "/var/run/roost/very/long/repetitive/target/socket/herdr.sock",
		})
	}
	srv := NewServer(Config{Token: "secret-token", Targets: targets, Version: strings.Repeat("v1.2.3-", 40)})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	plainResp, plainBody := compressionRawRequest(t, http.MethodGet, ts.URL+"/v1/targets", "secret-token", "")
	if plainResp.StatusCode != http.StatusOK || len(plainBody) < 1000 {
		t.Fatalf("plain targets response = %d, %d bytes", plainResp.StatusCode, len(plainBody))
	}
	gzResp, gzBody := compressionRawRequest(t, http.MethodGet, ts.URL+"/v1/targets", "secret-token", "gzip")
	if gzResp.StatusCode != http.StatusOK {
		t.Fatalf("gzip targets status = %d", gzResp.StatusCode)
	}
	if gzResp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", gzResp.Header.Get("Content-Encoding"))
	}
	if !strings.Contains(strings.Join(gzResp.Header.Values("Vary"), ","), "Accept-Encoding") {
		t.Fatalf("Vary = %q, want Accept-Encoding", gzResp.Header.Values("Vary"))
	}
	if len(gzBody)*2 >= len(plainBody) {
		t.Fatalf("gzip wire bytes = %d, plain = %d; compression did not shrink the response", len(gzBody), len(plainBody))
	}
	if got := compressionGunzip(t, gzBody); !bytes.Equal(got, plainBody) {
		t.Fatalf("gunzipped body differs from plain body (%d vs %d bytes)", len(got), len(plainBody))
	}

	// A body that gzip would enlarge stays plain, but still varies by encoding.
	smallSrv := NewServer(Config{Token: "secret-token"})
	smallTS := httptest.NewServer(smallSrv.Handler())
	defer smallTS.Close()
	smallResp, smallBody := compressionRawRequest(t, http.MethodGet, smallTS.URL+"/health", "", "gzip")
	if smallResp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", smallResp.StatusCode)
	}
	if smallResp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("small health response was compressed: %q", smallResp.Header.Get("Content-Encoding"))
	}
	var health map[string]any
	if err := json.Unmarshal(smallBody, &health); err != nil || health["ok"] != true {
		t.Fatalf("small health body = %q (%v)", smallBody, err)
	}
	if !strings.Contains(strings.Join(smallResp.Header.Values("Vary"), ","), "Accept-Encoding") {
		t.Fatalf("small Vary = %q, want Accept-Encoding", smallResp.Header.Values("Vary"))
	}
}

func TestRelayGzipDoesNotDoubleCompressHermesProxy(t *testing.T) {
	payload := []byte(strings.Repeat("hermes-upstream-event-", 2000))
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	if _, err := zw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	upstream := compressed.Bytes()

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "gzip" {
			http.Error(w, "expected forwarded Accept-Encoding", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(upstream)
	}))
	defer backend.Close()

	srv := NewServer(Config{
		Token:   "secret-token",
		Targets: []Target{{ID: "h", Kind: "hermes", Addr: backend.URL}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, body := compressionRawRequest(t, http.MethodGet, ts.URL+"/v1/hermes/api/events", "secret-token", "gzip")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hermes proxy status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want single gzip", got)
	}
	if len(resp.Header.Values("Content-Encoding")) != 1 {
		t.Fatalf("Content-Encoding headers = %q, want one", resp.Header.Values("Content-Encoding"))
	}
	if !bytes.Equal(body, upstream) {
		t.Fatalf("proxied body was re-encoded: %d bytes, want untouched %d", len(body), len(upstream))
	}
	if got := compressionGunzip(t, body); !bytes.Equal(got, payload) {
		t.Fatalf("single gunzip did not recover upstream payload")
	}
}

type compressionCountingConn struct {
	net.Conn
	readBytes  atomic.Int64
	writeBytes atomic.Int64
}

func (c *compressionCountingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.readBytes.Add(int64(n))
	return n, err
}

func (c *compressionCountingConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.writeBytes.Add(int64(n))
	return n, err
}

func startCompressionRPCRelay(t *testing.T, reply string) *httptest.Server {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "relay-rpc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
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
				var req struct {
					ID json.RawMessage `json:"id"`
				}
				_ = json.Unmarshal(line, &req)
				id := string(bytes.TrimSpace(req.ID))
				if id == "" {
					id = "null"
				}
				_, _ = nc.Write([]byte(`{"id":` + id + `,"result":{"text":"` + reply + `"}}` + "\n"))
			}(c)
		}
	}()
	srv := NewServer(Config{
		Token:   "secret-token",
		Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: sock}},
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestRelayRPCMuxWebSocketCompressionShrinksWireAndRoundTrips(t *testing.T) {
	bigText := strings.Repeat("relay-compressible-response-", 4000)
	ts := startCompressionRPCRelay(t, bigText)
	expected := []byte(`{"id":"1","result":{"text":"` + bigText + `"}}`)

	var gotWire atomic.Pointer[compressionCountingConn]
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			cc := &compressionCountingConn{Conn: c}
			gotWire.Store(cc)
			return cc, nil
		},
	}
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/rpc-stream?target_id=herdr-tui"
	headers := http.Header{"Authorization": {"Bearer secret-token"}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, err := dialStream(ctx, wsURL, tr, headers, "", "")
	if err != nil {
		t.Fatalf("compressed dialStream: %v", err)
	}
	defer ws.CloseNow()
	cc := gotWire.Load()
	if cc == nil {
		t.Fatal("dial did not use recording transport")
	}
	cc.readBytes.Store(0)
	stream := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	if _, err := stream.Write([]byte(`{"id":"1","method":"pane.list"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReaderSize(stream, 64<<10).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	if got := bytes.TrimSpace(line); !bytes.Equal(got, expected) {
		t.Fatalf("decompressed response mismatch: got %d bytes, want %d", len(got), len(expected))
	}
	onWire := cc.readBytes.Load()
	if onWire*2 >= int64(len(expected)) {
		t.Fatalf("wire bytes = %d for %d-byte JSON response; permessage-deflate did not negotiate", onWire, len(expected))
	}
}

func TestRelayOldUncompressedWebSocketClientStillWorks(t *testing.T) {
	bigText := strings.Repeat("old-client-plain-text-", 3000)
	ts := startCompressionRPCRelay(t, bigText)
	expected := []byte(`{"id":"2","result":{"text":"` + bigText + `"}}`)

	var gotWire atomic.Pointer[compressionCountingConn]
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			cc := &compressionCountingConn{Conn: c}
			gotWire.Store(cc)
			return cc, nil
		},
	}
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/rpc-stream?target_id=herdr-tui"
	headers := http.Header{"Authorization": {"Bearer secret-token"}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient:      &http.Client{Transport: tr},
		HTTPHeader:      headers,
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		t.Fatalf("old client dial: %v", err)
	}
	defer ws.CloseNow()
	cc := gotWire.Load()
	if cc == nil {
		t.Fatal("dial did not use recording transport")
	}
	cc.readBytes.Store(0)
	stream := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	if _, err := stream.Write([]byte(`{"id":"2","method":"pane.list"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReaderSize(stream, 64<<10).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	if got := bytes.TrimSpace(line); !bytes.Equal(got, expected) {
		t.Fatalf("uncompressed response mismatch: got %d bytes, want %d", len(got), len(expected))
	}
	if onWire := cc.readBytes.Load(); onWire < int64(len(expected)) {
		t.Fatalf("old client wire bytes = %d for %d-byte response; uncompressed peer still got compressed", onWire, len(expected))
	}
}

func startCompressionCountingProxy(t *testing.T, target string) (string, *atomic.Int64, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var down atomic.Int64
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			go func(client net.Conn) {
				server, err := net.Dial("tcp", target)
				if err != nil {
					_ = client.Close()
					return
				}
				go func() {
					_, _ = io.Copy(server, client)
					_ = server.Close()
					_ = client.Close()
				}()
				buf := make([]byte, 32<<10)
				for {
					n, err := server.Read(buf)
					if n > 0 {
						down.Add(int64(n))
						if _, werr := client.Write(buf[:n]); werr != nil {
							break
						}
					}
					if err != nil {
						break
					}
				}
				_ = server.Close()
				_ = client.Close()
			}(client)
		}
	}()
	return ln.Addr().String(), &down, func() { _ = ln.Close() }
}

func TestRelayBinaryStreamCompressionPreservesBytes(t *testing.T) {
	dir := t.TempDir()
	apiSocket := filepath.Join(dir, "herdr.sock")
	clientSocket := filepath.Join(dir, "herdr-client.sock")
	ln, err := net.Listen("unix", clientSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(conn)
		}
	}()

	srv := NewServer(Config{Token: "secret-token", Targets: []Target{{ID: "herdr-tui", Kind: "herdr-tui", Addr: apiSocket}}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	var payload bytes.Buffer
	chunk := make([]byte, 256)
	for i := range chunk {
		chunk[i] = byte(i)
	}
	for i := 0; i < 400; i++ {
		payload.Write(chunk)
	}
	raw := payload.Bytes()

	proxyAddr, down, stopProxy := startCompressionCountingProxy(t, ts.Listener.Addr().String())
	defer stopProxy()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := DialBinaryStream(ctx, "http://"+proxyAddr, "secret-token", "herdr-tui", "")
	if err != nil {
		t.Fatalf("binary stream dial: %v", err)
	}
	defer conn.Close()

	before := down.Load()
	if _, err := conn.Write(raw); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(raw))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("binary stream read: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatal("binary stream payload changed after compression")
	}
	after := down.Load() - before
	if after*2 >= int64(len(raw)) {
		t.Fatalf("binary stream wire bytes = %d for %d-byte payload; tunnel was not compressed", after, len(raw))
	}
}
