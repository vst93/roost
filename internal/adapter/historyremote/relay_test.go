package historyremote

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/relay"
)

func TestRelayHistorySourceListsAndReads(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "saved.jsonl")
	body := `{"type":"session","id":"fixture"}
{"type":"message","message":{"role":"user","content":"relay question"}}
{"type":"message","message":{"role":"assistant","content":"relay answer"}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	server := relay.NewServer(relay.Config{
		Token: "secret",
		History: history.NewHostHandler(history.HostHandlerConfig{
			Kinds: func() []history.Kind { return []history.Kind{history.Pi} },
			Roots: map[history.Kind]string{history.Pi: root},
		}),
	})
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()

	ad := NewRelay(RelayConfig{Endpoint: ts.URL, Token: "secret", SourceID: "remote-history-c1"})
	sessions, err := ad.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Source != "remote-history-c1" || !sessions[0].ReadOnly {
		t.Fatalf("sessions = %+v", sessions)
	}
	if sessions[0].Title != "relay question" {
		t.Fatalf("title = %q", sessions[0].Title)
	}
	page, err := ad.TranscriptPage(t.Context(), sessions[0].ID, "", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 2 || page.Events[0].Text != "relay question" {
		t.Fatalf("page = %+v", page)
	}
	events, err := ad.Transcript(t.Context(), sessions[0].ID, 0)
	if err != nil || len(events) != 2 {
		t.Fatalf("events = %+v (%v)", events, err)
	}
	// The same source serves a cached transcript read through TranscriptPage
	// with an older cursor, matching the local history contract.
	page2, err := ad.TranscriptPage(t.Context(), sessions[0].ID, page.Events[0].ID, 200)
	if err != nil || len(page2.Events) != 0 || page2.HasMore {
		t.Fatalf("before first = %+v (%v)", page2, err)
	}
}
