package historyremote

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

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

func TestRelayHistorySourcePagesAndLoadsMore(t *testing.T) {
	root := t.TempDir()
	base := time.Unix(1700000000, 0)
	for i := 0; i < 35; i++ {
		name := filepath.Join(root, "s"+strconv.Itoa(i)+".jsonl")
		body := `{"type":"message","message":{"role":"user","content":"question ` + strconv.Itoa(i) + `"}}` + "\n"
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := base.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(name, ts, ts); err != nil {
			t.Fatal(err)
		}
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
	if len(sessions) != remoteHistoryPage || !ad.ListHasMore() || ad.ListTotal() != 35 {
		t.Fatalf("first page = %d more=%v total=%d", len(sessions), ad.ListHasMore(), ad.ListTotal())
	}
	if sessions[0].Title != "question 34" {
		t.Fatalf("first page not newest first: %q", sessions[0].Title)
	}
	more, err := ad.ListMore(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(more) != 35 || ad.ListHasMore() || ad.ListTotal() != 35 || more[0].Title != "question 34" {
		t.Fatalf("second page = %d more=%v total=%d", len(more), ad.ListHasMore(), ad.ListTotal())
	}
}
