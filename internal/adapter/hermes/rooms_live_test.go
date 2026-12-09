//go:build live

package hermes

import (
	"context"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// The room shapes are read from a real gateway, not from the method names. This
// is the check that keeps them honest: `groups.context` is a writer, `groups.log`
// pages by sequence, and `groups.state` is where the live half of a room lives.
//
//	go test -tags live ./internal/adapter/hermes -run LiveRooms -v
//
// It is read-only: nothing is created, renamed or sent.
func TestLiveRooms(t *testing.T) {
	a := New(liveConfig(t))
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rooms, err := a.Rooms(ctx)
	if err != nil {
		if adapter.IsUnsupported(err) {
			t.Skip("this gateway has no group chats")
		}
		t.Fatalf("rooms: %v", err)
	}
	if len(rooms) == 0 {
		t.Skip("no rooms on this gateway")
	}
	t.Logf("%d rooms", len(rooms))
	for _, r := range rooms {
		t.Logf("room %q id=%s members=%d latest=%d updated=%s",
			r.Name, r.ID, len(r.Members), r.LatestSeq, r.Updated.Format(time.RFC3339))
		if r.ID == "" || r.Name == "" {
			t.Errorf("room %+v has no id or name", r)
		}
		if r.Source != "live" {
			t.Errorf("room %q has source %q", r.ID, r.Source)
		}
		for _, m := range r.Members {
			if m.ID == "" || m.Name() == "" {
				t.Errorf("room %q has an unnamed member: %+v", r.ID, m)
			}
		}
		if r.Purpose != "" || r.Notes != "" || r.Lead != "" {
			t.Logf("  context: purpose=%q lead=%q notes=%d chars", r.Purpose, r.Lead, len(r.Notes))
		}
		if r.Driver.Settled > 0 || r.Driver.Running {
			t.Logf("  driver: running=%v working=%v settled=%d cancelled=%d",
				r.Driver.Running, r.Driver.Working, r.Driver.Settled, r.Driver.Cancelled)
		}
		for _, act := range r.Activity {
			t.Logf("  activity: member=%s status=%s tool=%s round=%d", act.MemberID, act.Status, act.Tool, act.Round)
		}
	}

	// The newest room's log: the two kinds a person reads, and nothing else.
	room := rooms[0]
	page, err := a.RoomTranscript(ctx, room.Key(), 500)
	if err != nil {
		t.Fatalf("transcript: %v", err)
	}
	evs := page.Events
	if len(evs) == 0 {
		t.Fatal("a room with a log returned no readable events")
	}
	if page.HasMore {
		t.Logf("the room's log is longer than one read: %d events, cursor %s", len(evs), page.Cursor)
	}
	speakers := map[string]int{}
	for _, e := range evs {
		if e.Kind != core.EventMessage {
			t.Errorf("event %q has kind %v", e.ID, e.Kind)
		}
		if e.Text == "" {
			t.Errorf("event %q is blank", e.ID)
		}
		if e.Role == core.RoleAssistant {
			if e.Speaker == "" {
				t.Errorf("reply %q has no speaker", e.ID)
			}
			speakers[e.Speaker]++
		}
	}
	t.Logf("%d readable events from %d speakers: %v", len(evs), len(speakers), speakers)
	if len(speakers) == 0 {
		t.Error("no agent replies in the room's log")
	}
}
