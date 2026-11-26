//go:build live

package hermes

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// These tests run against a real `hermes serve`, which is what the fake server
// cannot tell us: whether the fields the adapter reads are the fields the
// service actually sends, today.
//
//	go test -tags live ./internal/adapter/hermes -v
//
// They are read-only: nothing is created, nothing is sent. The write half is
// hermes/live_write_test.go, which works only in a session it created.

func liveConfig(t *testing.T) Config {
	t.Helper()
	base := os.Getenv("HERMES_LIVE_URL")
	if base == "" {
		base = "http://127.0.0.1:9119"
	}
	tok := os.Getenv("HERMES_LIVE_TOKEN")
	if tok == "" {
		if b, err := os.ReadFile(os.Getenv("HOME") + "/.hermes/secrets/dashboard-session-token"); err == nil {
			tok = string(trimNewline(b))
		}
	}
	if tok == "" {
		t.Skip("no token: set HERMES_LIVE_TOKEN, or HERMES_LIVE_URL to an instance that needs none")
	}
	return Config{BaseURL: base, Token: tok, SourceID: "live"}
}

func trimNewline(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

func TestLiveHealth(t *testing.T) {
	a := New(liveConfig(t))
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	h, err := a.Health(ctx)
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if !h.OK {
		t.Errorf("health ok = false")
	}
	t.Logf("hermes %s, auth_required=%v", h.Version, h.AuthRequired)
}

func TestLiveWrongTokenIsRefused(t *testing.T) {
	cfg := liveConfig(t)
	cfg.Token = "wrong-token-for-the-probe"
	a := New(cfg)
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := a.List(ctx)
	if err == nil {
		t.Fatal("a wrong token listed sessions")
	}
	if !IsUnauthorized(err) {
		t.Errorf("err = %v, want unauthorized", err)
	}
	t.Logf("refused with: %v", err)
}

func TestLiveList(t *testing.T) {
	a := New(liveConfig(t))
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ss, err := a.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(ss) == 0 {
		t.Fatal("no sessions listed from a live instance")
	}
	t.Logf("%d sessions", len(ss))
	// Every row must be usable: an id to open it with, and a source.
	untitled, noid := 0, 0
	for _, s := range ss {
		if s.ID == "" {
			noid++
		}
		if s.Title == "" {
			untitled++
		}
		if s.Source != "live" {
			t.Errorf("session %q has source %q", s.ID, s.Source)
		}
	}
	if noid > 0 {
		t.Errorf("%d sessions have no id", noid)
	}
	t.Logf("%d untitled (a row falls back to its preview)", untitled)

	// The newest first, which is what the sidebar's order relies on.
	for i := 1; i < len(ss) && i < 20; i++ {
		if ss[i-1].Updated.Before(ss[i].Updated) {
			t.Errorf("row %d is older than the one before it", i)
			break
		}
	}
	s := ss[0]
	t.Logf("newest: %q (%d msgs, %s)", s.Title, s.Messages, s.Status)
}

func TestLiveTranscript(t *testing.T) {
	a := New(liveConfig(t))
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ss, err := a.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	// Find a session with tool calls: the shapes that matter most are the ones
	// only a real conversation has.
	var pick core.Session
	for _, s := range ss {
		if s.Messages > 4 {
			pick = s
			break
		}
	}
	if pick.ID == "" {
		pick = ss[0]
	}
	evs, err := a.Transcript(ctx, pick.ID, 0)
	if err != nil {
		t.Fatalf("transcript: %v", err)
	}
	if len(evs) == 0 {
		t.Fatal("no events from a session with messages")
	}
	t.Logf("%q: %d events", pick.Title, len(evs))

	kinds := map[core.EventKind]int{}
	roles := map[core.Role]int{}
	empty := 0
	for _, e := range evs {
		kinds[e.Kind]++
		roles[e.Role]++
		if e.Text == "" && e.Title == "" {
			empty++
		}
		if e.ID == "" {
			t.Errorf("an event has no id, so the list cannot keep its place")
		}
	}
	t.Logf("kinds: %v", kinds)
	t.Logf("roles: %v", roles)
	if empty > 0 {
		t.Errorf("%d events carry neither text nor a title", empty)
	}
	// A real conversation has at least one thing the person said.
	if roles[core.RoleUser] == 0 && roles[core.RoleAssistant] == 0 {
		t.Error("no message events in a session that has messages")
	}
}

func TestLiveUnknownSessionIs404(t *testing.T) {
	a := New(liveConfig(t))
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := a.Transcript(ctx, "roost-probe-does-not-exist", 0)
	if err == nil {
		t.Fatal("an unknown session answered")
	}
	if !isNoSession(err) {
		t.Errorf("err = %v, want NoSession", err)
	}
}

func isNoSession(err error) bool {
	var n *adapter.NoSession
	return errors.As(err, &n)
}
