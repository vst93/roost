package relay

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestProbeRelayLatencyUsesLiveMuxPing(t *testing.T) {
	var healthHits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			healthHits.Add(1)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		for {
			if _, _, err := ws.Read(context.Background()); err != nil {
				return
			}
		}
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dial := DialRPCStreamMux(ts.URL, "secret-token", "herdr-tui")
	conn, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// Give the multiplexer a moment to finish opening its WebSocket.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && liveRelayMux(ts.URL, "secret-token", "herdr-tui") == nil {
		time.Sleep(5 * time.Millisecond)
	}
	rtt, err := ProbeRelayLatency(ctx, ts.URL, "secret-token", "herdr-tui")
	if err != nil {
		t.Fatal(err)
	}
	if rtt < 0 {
		t.Fatalf("rtt = %v", rtt)
	}
	if healthHits.Load() != 0 {
		t.Fatalf("health fallback ran despite a live mux: %d", healthHits.Load())
	}
}

func TestProbeRelayLatencyFallsBackToHealth(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	rtt, err := ProbeRelayLatency(ctx, ts.URL, "secret-token", "herdr-tui")
	if err != nil {
		t.Fatal(err)
	}
	if rtt < 0 || hits.Load() != 1 {
		t.Fatalf("rtt=%v health hits=%d", rtt, hits.Load())
	}
}

func TestProbeRelayLatencyReportsHealthFailure(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer ts.Close()
	if _, err := ProbeRelayLatency(context.Background(), ts.URL, "", ""); err == nil {
		t.Fatal("a failing health endpoint reported a latency")
	}
}

func TestProbeSSHLatencyUsesSharedClientKeepalive(t *testing.T) {
	f := newSSHFixture(t, "ubuntu", "s3cret", nil)
	f.withHome(t)
	defer clearSSHSpares()
	cfg := f.config("password")
	cfg.Password = "s3cret"
	if _, err := ProbeSSHLatency(context.Background(), cfg); !errors.Is(err, ErrNoLiveConnection) {
		t.Fatalf("probe without a shared client = %v, want ErrNoLiveConnection", err)
	}
	if err := f.roundTrip(t, cfg); err != nil {
		t.Fatalf("first dial: %v", err)
	}
	accepted := f.accepts.Load()
	rtt, err := ProbeSSHLatency(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if rtt < 0 {
		t.Fatalf("rtt = %v", rtt)
	}
	if f.accepts.Load() != accepted {
		t.Fatalf("latency probe dialed a new SSH connection: %d -> %d", accepted, f.accepts.Load())
	}
	f.silentRequests.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	if _, err := ProbeSSHLatency(ctx, cfg); err == nil {
		t.Fatal("silent SSH server reported a round trip")
	}
}
