package relay

import (
	"context"
	"net/http/httptest"
	"testing"
)

func TestDiscoverTargetsListsServerTargets(t *testing.T) {
	srv := NewServer(Config{Token: "secret-token", Targets: []Target{
		{ID: "herdr-tui", Kind: "herdr-tui", Addr: "/tmp/herdr.sock"},
		{ID: "cloud", Kind: "hermes", Addr: "http://127.0.0.1:9119", Token: "hidden"},
	}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	got, err := DiscoverTargets(context.Background(), ts.URL, "secret-token")
	if err != nil {
		t.Fatalf("DiscoverTargets: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("targets = %+v, want 2", got)
	}
	if got[0].ID != "cloud" || got[0].Kind != "hermes" || got[1].ID != "herdr-tui" {
		t.Fatalf("targets = %+v", got)
	}
	if got[0].Token != "" {
		t.Fatal("target token leaked to the client")
	}
	if _, err := DiscoverTargets(context.Background(), ts.URL, "wrong-token"); err == nil {
		t.Fatal("wrong token was accepted")
	}
}

func TestPickTargetID(t *testing.T) {
	cases := []struct {
		name    string
		targets []Target
		kind    string
		want    string
	}{
		{"single", []Target{{ID: "solo", Kind: "hermes"}}, "hermes", "solo"},
		{"many same kind", []Target{{ID: "b", Kind: "herdr-tui"}, {ID: "a", Kind: "herdr-tui"}}, "herdr-tui", "a"},
		{"kind alias wins", []Target{{ID: "a", Kind: "herdr-core"}, {ID: "herdr-core", Kind: "herdr-core"}}, "herdr-core", "herdr-core"},
		{"none of kind", []Target{{ID: "x", Kind: "hermes"}}, "herdr-tui", ""},
	}
	for _, tc := range cases {
		if got := PickTargetID(tc.targets, tc.kind); got != tc.want {
			t.Errorf("%s: PickTargetID = %q, want %q", tc.name, got, tc.want)
		}
	}
}
