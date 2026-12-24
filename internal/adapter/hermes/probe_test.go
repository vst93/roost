package hermes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestProbeLatencyCallsHealthOnExistingClient(t *testing.T) {
	var hits int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			http.NotFound(w, r)
			return
		}
		hits++
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer ts.Close()
	a := New(Config{BaseURL: ts.URL, SourceID: "demo"})
	rtt, err := a.ProbeLatency(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rtt <= 0 || rtt > 5*time.Second || hits != 1 {
		t.Fatalf("rtt=%v hits=%d", rtt, hits)
	}
}
