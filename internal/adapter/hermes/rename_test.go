package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// A rename is hermes's own sidebar mutation: the row's mutation snapshot gives
// the revision fence, and the PATCH carries the title with a fresh request id.
func TestRenameSessionPatchFollowsHermesProtocol(t *testing.T) {
	var snapshots, patches atomic.Int32
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/sessions/conv-1/mutation-snapshot":
			snapshots.Add(1)
			io.WriteString(w, `{"session_id":"conv-1","exists":true,"runtime_revision":7,"runtime_generation":2}`)
		case r.Method == http.MethodPatch && r.URL.Path == "/api/sessions/conv-1":
			patches.Add(1)
			json.NewDecoder(r.Body).Decode(&got)
			io.WriteString(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})
	if err := a.RenameSession(context.Background(), core.Session{Source: "src", ID: "conv-1"}, "  New title  "); err != nil {
		t.Fatal(err)
	}
	if snapshots.Load() != 1 || patches.Load() != 1 {
		t.Fatalf("snapshots=%d patches=%d", snapshots.Load(), patches.Load())
	}
	if got["title"] != "New title" {
		t.Errorf("title sent = %v", got["title"])
	}
	if got["expected_revision"] != float64(7) || got["expected_generation"] != float64(2) {
		t.Errorf("fence sent = %v / %v", got["expected_revision"], got["expected_generation"])
	}
	if id, _ := got["request_id"].(string); len(id) < 16 {
		t.Errorf("request_id = %q", id)
	}
}

func TestRenameSessionRefusesEmptyTitleBeforeNetwork(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})
	if err := a.RenameSession(context.Background(), core.Session{Source: "src", ID: "conv-1"}, "   "); err == nil {
		t.Fatal("empty title accepted")
	}
}

func TestRenameSessionMapsMissingAndUnsupported(t *testing.T) {
	var status atomic.Int32
	var snapshotStatus atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if code := snapshotStatus.Load(); code != 0 {
				w.WriteHeader(int(code))
				io.WriteString(w, `{"detail":"not_found"}`)
				return
			}
			io.WriteString(w, `{"session_id":"conv-1","exists":true,"runtime_revision":1,"runtime_generation":0}`)
			return
		}
		code := status.Load()
		if code == 0 {
			code = 200
		}
		w.WriteHeader(int(code))
		io.WriteString(w, `{"detail":"refused"}`)
	}))
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src"})
	snap := core.Session{Source: "src", ID: "conv-1"}

	snapshotStatus.Store(404)
	var noSession *adapter.NoSession
	if err := a.RenameSession(context.Background(), snap, "x"); !errors.As(err, &noSession) {
		t.Fatalf("404 snapshot = %v, want NoSession", err)
	}
	snapshotStatus.Store(0)
	status.Store(405)
	var unsupported *adapter.Unsupported
	if err := a.RenameSession(context.Background(), snap, "x"); !errors.As(err, &unsupported) {
		t.Fatalf("405 patch = %v, want Unsupported", err)
	}
	status.Store(409)
	if err := a.RenameSession(context.Background(), snap, "x"); err == nil || errors.As(err, &unsupported) {
		t.Fatalf("409 patch = %v, want plain conflict error", err)
	}
}
