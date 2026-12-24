package herdrcore

import (
	"context"
	"testing"
)

func TestProbeLatencyRoundTripsOnCore(t *testing.T) {
	a := New(Config{Socket: fakeCore(t), SourceID: "demo"})
	rtt, err := a.ProbeLatency(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rtt < 0 {
		t.Fatalf("rtt = %v", rtt)
	}
}
