package herdrtui

import (
	"context"
	"testing"
)

func TestProbeLatencyRoundTripsOnPool(t *testing.T) {
	a := New(Config{Socket: fakeHerdr(t), SourceID: "demo"})
	rtt, err := a.ProbeLatency(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rtt < 0 {
		t.Fatalf("rtt = %v", rtt)
	}
}
