package hermes

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// A gateway that accepts the socket and then says nothing is what a suspended
// laptop or a restarted runtime looks like. The read loop must give up on it,
// and the connection must report why, so the adapter can dial again instead of
// letting every request sit on its own timeout.
func TestSilentGatewayEndsTheReadLoop(t *testing.T) {
	prev := wsReadTimeout
	wsReadTimeout = 120 * time.Millisecond
	defer func() { wsReadTimeout = prev }()

	release := make(chan struct{})
	defer close(release)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		// Accepted and silent: never reads, so the client's frames are never
		// acknowledged either.
		<-release
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &wsConn{
		c:       c,
		pending: map[string]chan frame{},
		asks:    map[string]core.Ask{},
		stored:  map[string]string{},
		lastSeq: map[string]int64{},
		closed:  make(chan struct{}),
	}
	go w.readLoop()

	select {
	case <-w.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the read loop never ended: a silent gateway blocked it forever")
	}
	cause := w.cause()
	if cause == nil {
		t.Fatal("the read loop ended without recording why")
	}
	var un *adapter.Unavailable
	if !errors.As(cause, &un) {
		t.Fatalf("cause = %v, want an Unavailable error so the adapter reconnects", cause)
	}
}

// A caller waiting for an answer must hear about the dead link immediately,
// not wait out its own deadline.
func TestCallReturnsWhenTheLinkDies(t *testing.T) {
	prev := wsReadTimeout
	wsReadTimeout = 120 * time.Millisecond
	defer func() { wsReadTimeout = prev }()

	release := make(chan struct{})
	defer close(release)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		<-release
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &wsConn{
		c:       c,
		pending: map[string]chan frame{},
		asks:    map[string]core.Ask{},
		stored:  map[string]string{},
		lastSeq: map[string]int64{},
		closed:  make(chan struct{}),
	}
	go w.readLoop()

	// A request the gateway will never answer.
	callCtx, callCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer callCancel()
	done := make(chan error, 1)
	go func() {
		_, err := w.call(callCtx, "session.list", nil)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a request on a dead link reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the request waited for its own 30s deadline instead of noticing the dead link")
	}
}
