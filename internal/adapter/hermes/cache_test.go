package hermes

import (
	"context"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/vst93/roost/internal/core"
)

// A large listing whose newest page and total did not change is answered from
// cache after one request instead of walking every page again.
func TestListReusesOlderPagesWhenTheHeadIsUnchanged(t *testing.T) {
	var specs []rowSpec
	for i := 0; i < 250; i++ {
		specs = append(specs, rowSpec{id: "c" + itoa(i), source: core.OriginGUI, title: "conversation"})
	}
	srv := &listingServer{rows: listingRows(specs...)}
	server := httptest.NewServer(srv)
	defer server.Close()
	a := New(Config{BaseURL: server.URL, SourceID: "src"})

	first, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 250 {
		t.Fatalf("first list = %d rows, want 250", len(first))
	}
	afterFirst := srv.requests.Load()
	second, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 250 {
		t.Fatalf("cached list = %d rows, want 250", len(second))
	}
	if got := srv.requests.Load() - afterFirst; got != 1 {
		t.Fatalf("unchanged re-list made %d request(s), want 1", got)
	}
	// A changed head invalidates the cache and walks every page again.
	srv.rows = append([]map[string]any{{
		"id": "new", "source": core.OriginGUI, "title": "fresh",
		"message_count": 1, "last_active": 1800000000.0,
	}}, srv.rows...)
	beforeChange := srv.requests.Load()
	third, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(third) != 251 {
		t.Fatalf("re-walked list = %d rows, want 251", len(third))
	}
	if got := srv.requests.Load() - beforeChange; got < 3 {
		t.Fatalf("changed head re-list made %d request(s), want a full walk", got)
	}
}

// ensure reuses the runtime id it already resumed: a second send/command does
// not issue another session.resume. Stopping refreshes the generation right
// before the interrupt, as the gateway requires.
func TestEnsureDoesNotResumeOnEveryOperation(t *testing.T) {
	g := &roomsGateway{answer: func(method string, _ map[string]any) any {
		switch method {
		case "session.resume":
			return map[string]any{"session_id": "rt1", "stored_session_id": "s1", "execution_generation": 1}
		case "prompt.submit":
			return map[string]any{"status": "streaming"}
		case "session.interrupt":
			return map[string]any{}
		case "commands.catalog":
			return map[string]any{"pairs": [][]string{}}
		}
		return nil
	}}
	a := startRoomsGateway(t, g)
	ctx := context.Background()
	if err := a.Send(ctx, core.SendRequest{Session: "s1", Text: "one"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Send(ctx, core.SendRequest{Session: "s1", Text: "two"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Commands(ctx, core.Session{ID: "s1"}); err != nil {
		t.Fatal(err)
	}
	if got := g.count("session.resume"); got != 1 {
		t.Fatalf("session.resume count = %d for two sends and a command, want 1", got)
	}
	if err := a.Interrupt(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	if got := g.count("session.resume"); got != 2 {
		t.Fatalf("session.resume count after interrupt = %d, want 2 (a fresh generation before stop)", got)
	}
	if got := g.count("session.interrupt"); got != 1 {
		t.Fatalf("session.interrupt count = %d, want 1", got)
	}
}

// Opening a session repeatedly does not re-read its usage on each visit; a
// forced read after a route change does.
func TestReadUsageIsCachedAndForceable(t *testing.T) {
	g := &roomsGateway{answer: func(method string, _ map[string]any) any {
		switch method {
		case "session.stats", "session.info":
			return map[string]any{"model": "m", "provider": "p"}
		}
		return nil
	}}
	a := startRoomsGateway(t, g)
	ctx := context.Background()
	if _, err := a.conn(ctx); err != nil {
		t.Fatal(err)
	}
	a.ReadUsage(ctx, "s1")
	a.ReadUsage(ctx, "s1")
	if got := g.count("session.stats"); got != 1 {
		t.Fatalf("session.stats calls = %d for two reads inside the cache window, want 1", got)
	}
	a.readUsage(ctx, "s1", true)
	if got := g.count("session.stats"); got != 2 {
		t.Fatalf("forced session.stats calls = %d, want 2", got)
	}
}

// Group-chat state is only re-read for a room whose list revision, sequence or
// timestamp changed; idle rooms keep their cached state.
func TestRoomsReuseStateForUnchangedRooms(t *testing.T) {
	var seq atomic.Int64
	seq.Store(1)
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		switch method {
		case "groups.capabilities":
			return groupsCapable(method, params)
		case "groups.list":
			return map[string]any{"rooms": []map[string]any{{
				"room_id": "r1", "name": "Room", "revision": 1,
				"latest_seq": seq.Load(), "updated_at": 1796790001.0,
			}}}
		case "groups.state":
			return map[string]any{"room": map[string]any{"room_id": "r1", "latest_seq": seq.Load()}}
		}
		return nil
	}}
	a := startRoomsGateway(t, g)
	ctx := context.Background()
	if _, err := a.Rooms(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Rooms(ctx); err != nil {
		t.Fatal(err)
	}
	if got := g.count("groups.state"); got != 1 {
		t.Fatalf("groups.state calls for an unchanged room = %d, want 1", got)
	}
	seq.Store(2)
	rooms, err := a.Rooms(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := g.count("groups.state"); got != 2 {
		t.Fatalf("groups.state calls after the room changed = %d, want 2", got)
	}
	if len(rooms) != 1 || rooms[0].LatestSeq != 2 {
		t.Fatalf("rooms after refresh = %+v", rooms)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[pos:])
}
