package hub

import (
	"testing"
	"time"
)

// TestPublishAndDisconnectShareOneLock pins the fix for a hub-killing panic.
//
// publish used to snapshot the subscriber channels under f.mu and send to them
// after unlocking. A client whose handler returned inside that window closes its
// own channel (unsubscribe → close), and the in-flight `ch <- fr` panicked with
// "send on closed channel". In Go a panic in any goroutine takes the whole
// process down, so one SSE client leaving at the wrong microsecond could kill a
// hub that was serving every other client in the room.
//
// The window is a few instructions wide, so the test hammers it: two producers
// on the same feed while a third goroutine subscribes and immediately leaves.
// Before the fix it panicked on the first run in about 8 ms.
func TestPublishAndDisconnectShareOneLock(t *testing.T) {
	w := newFakeWatcher()
	f := newFeed(w, 256, 0)

	const publishes = 20000
	done := make(chan struct{})
	produce := func() {
		for i := 0; i < publishes; i++ {
			f.publish(frame{typ: "status", data: []byte("{}")})
		}
		done <- struct{}{}
	}
	go produce()
	go produce()
	// Same feed, a client coming and going the way a browser tab does.
	for i := 0; i < 2000; i++ {
		sub, err := f.subscribe(0)
		if err != nil {
			t.Fatalf("subscribe: %v", err)
		}
		sub.exit()
	}
	<-done
	<-done

	// The feed must still work afterwards: a live subscriber gets the next frame
	// and the drops above left no wedged lock behind.
	if f.started {
		t.Fatalf("feed still running with no subscribers (drop did not linger/stop)")
	}
	sub, err := f.subscribe(0)
	if err != nil {
		t.Fatalf("subscribe after the storm: %v", err)
	}
	defer sub.exit()
	f.publish(frame{typ: "status", data: []byte("{}")})
	select {
	case fr := <-sub.ch:
		if fr.typ != "status" {
			t.Errorf("frame type = %q", fr.typ)
		}
	default:
		t.Fatal("a fresh subscriber got no frame after the storm")
	}
}

// TestAStaleProducerCannotTearDownItsSuccessor is the deterministic version of
// the interleaving that made TestPublishAndDisconnectShareOneLock fail on CI
// (run 43779091139) with "frame type = \"\"".
//
// When the last client leaves, the producer is cancelled; when a new client
// arrives the feed starts a second producer. The cancelled one is still inside
// produce() and its adapter channel is closed by the adapter moments later, so
// it can leave through `ev, ok := <-ch` (!ok) instead of `<-ctx.Done()` — two
// ready cases in one select, a coin flip. That path called f.finish(), which
// closes *every* subscriber and stops the feed: the brand-new client's stream
// died at birth because a dead producer was cleaning up. The window is one
// scheduling decision wide, which is why the storm test only failed sometimes.
func TestAStaleProducerCannotTearDownItsSuccessor(t *testing.T) {
	w := newFakeWatcher()
	f := newFeed(w, 256, 0)

	for i := 0; i < 300; i++ {
		first, err := f.subscribe(0)
		if err != nil {
			t.Fatalf("subscribe: %v", err)
		}
		first.exit() // linger 0: the producer is cancelled right here

		next, err := f.subscribe(0)
		if err != nil {
			t.Fatalf("resubscribe: %v", err)
		}
		// Let the cancelled producer's channel close and the producer notice.
		time.Sleep(time.Millisecond)

		f.publish(frame{typ: "status", data: []byte("{}")})
		select {
		case fr := <-next.ch:
			if fr.typ != "status" {
				t.Fatalf("iteration %d: the successor's stream is dead (frame %#v)", i, fr)
			}
		default:
			t.Fatalf("iteration %d: the successor got no frame", i)
		}
		next.exit()
	}
}
