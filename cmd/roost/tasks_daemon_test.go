package main

import (
	"testing"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func TestDaemonHerdrSocketUsesDiscovery(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_SOCKET_PATH", "/tmp/roost-daemon-discovery.sock")
	if got := daemonHerdrSocket(dir); got != "/tmp/roost-daemon-discovery.sock" {
		t.Fatalf("daemonHerdrSocket fallback = %q, want HERDR_SOCKET_PATH", got)
	}
	settings, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Update(func(s *store.Settings) {
		s.Sources = []core.Source{{ID: "herdr", Kind: core.KindHerdrTUI, Addr: "/tmp/roost-explicit.sock"}}
	}); err != nil {
		t.Fatal(err)
	}
	if got := daemonHerdrSocket(dir); got != "/tmp/roost-explicit.sock" {
		t.Fatalf("daemonHerdrSocket explicit = %q, want configured source", got)
	}
}
