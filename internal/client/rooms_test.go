package client

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// roomConn is a connection whose groups read the test drives: it answers the
// sessions the fake world has, and the rooms and failures the test sets.
type roomConn struct {
	adapter.Adapter
	mu    sync.Mutex
	rooms []core.Room
	err   error
}

func (r *roomConn) Rooms(context.Context) ([]core.Room, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	return append([]core.Room(nil), r.rooms...), nil
}

func (r *roomConn) set(rooms []core.Room, err error) {
	r.mu.Lock()
	r.rooms, r.err = rooms, err
	r.mu.Unlock()
}

// refresh is one re-read through the path the runtime's own announcement takes:
// the client owns the connection, so this is how a test drives a re-read without
// reaching into it.
func refresh(t *testing.T, c *Client) {
	t.Helper()
	c.Apply(core.Notice{Source: "demo", RoomsChanged: true})
}

func (r *roomConn) RoomTranscript(_ context.Context, k core.SessionKey, _ int) (adapter.TranscriptPage, error) {
	if _, ok := core.RoomIDOf(k); !ok {
		return adapter.TranscriptPage{}, &adapter.NoSession{ID: k.ID}
	}
	return adapter.TranscriptPage{}, nil
}

// A failed groups read is not a disbanded room: the last known rooms stay, and
// the failure is kept where the window can draw it. Nothing read roomErr before,
// so a genuine failure was invisible.
func TestAFailedGroupsReadKeepsTheRoomsAndReportsWhy(t *testing.T) {
	c := New()
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	world := fake.New()
	world.SetSource("demo")
	conn := &roomConn{Adapter: world}
	conn.set([]core.Room{{ID: "r1", Name: "Room", Updated: time.Unix(10, 0)}}, nil)
	c.Add(ctx, core.Source{ID: "demo", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return conn, nil
	})
	waitFor(t, func() bool { return len(c.Rooms()) == 1 })

	failure := errors.New("groups.list: internal error")
	conn.set(nil, failure)
	refresh(t, c)
	waitFor(t, func() bool { return c.RoomErr("demo") != nil })
	if rooms := c.Rooms(); len(rooms) != 1 || rooms[0].ID != "r1" {
		t.Fatalf("a failed re-read dropped the rooms: %+v", rooms)
	}

	// A read that works retires the failure: the line describes a state, and the
	// state has ended.
	conn.set([]core.Room{{ID: "r1", Name: "Room", Updated: time.Unix(10, 0)}}, nil)
	refresh(t, c)
	waitFor(t, func() bool { return c.RoomErr("demo") == nil })

	// Unsupported is a runtime without groups, not a failure: it says nothing.
	conn.set(nil, &adapter.Unsupported{What: "group chats"})
	refresh(t, c)
	if err := c.RoomErr("demo"); err != nil {
		t.Fatalf("a runtime without groups reported %v", err)
	}
}
