package fake

import (
	"context"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func TestListHasEveryStatus(t *testing.T) {
	w := New()
	ss, err := w.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[core.Status]bool{}
	for _, s := range ss {
		seen[s.Status] = true
		if s.Source != "demo" {
			t.Errorf("source = %q", s.Source)
		}
	}
	for _, want := range []core.Status{core.StatusBlocked, core.StatusWorking, core.StatusDone} {
		if !seen[want] {
			t.Errorf("no %s session in the fixture", want)
		}
	}
}

func TestTranscriptUnknownSessionIs404(t *testing.T) {
	w := New()
	_, err := w.Transcript(context.Background(), "nope", 0)
	if !adapter.IsNoSession(err) {
		t.Fatalf("err = %v, want NoSession", err)
	}
}

func TestSendStreamsAndFinishes(t *testing.T) {
	w := New()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	notices := make(chan core.Notice, 256)
	go w.Watch(ctx, func(n core.Notice) { notices <- n })
	time.Sleep(20 * time.Millisecond)

	if err := w.Send(ctx, core.SendRequest{Session: "s1", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	var streamed, finished bool
	deadline := time.After(8 * time.Second)
	for !(streamed && finished) {
		select {
		case n := <-notices:
			if n.Event == nil {
				continue
			}
			if n.Event.Streaming {
				streamed = true
			}
			if n.Status == core.StatusDone {
				finished = true
			}
		case <-deadline:
			t.Fatalf("streamed=%v finished=%v", streamed, finished)
		}
	}
	evs, err := w.Transcript(ctx, "s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	last := evs[len(evs)-1]
	if last.Streaming {
		t.Error("the last event is still streaming after the turn finished")
	}
	if last.Role != core.RoleAssistant {
		t.Errorf("last role = %v", last.Role)
	}
}

func TestAnswerRemovesTheAsk(t *testing.T) {
	w := New()
	if len(w.Pending()) != 1 {
		t.Fatalf("pending = %d", len(w.Pending()))
	}
	ask := w.Pending()[0]
	if err := w.Answer(context.Background(), ask.Key(), "once", nil, ""); err != nil {
		t.Fatal(err)
	}
	if len(w.Pending()) != 0 {
		t.Error("the ask is still pending after it was answered")
	}
	if err := w.Answer(context.Background(), ask.Key(), "once", nil, ""); err != adapter.NoAsk {
		t.Errorf("second answer = %v, want NoAsk", err)
	}
}

func TestSearchFindsText(t *testing.T) {
	w := New()
	hits, err := w.Search(context.Background(), "httptest", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 {
		t.Fatal("no hits for a word the fixture contains")
	}
}

func TestCapsAreHonest(t *testing.T) {
	w := New()
	caps := w.Caps()
	for _, bit := range []core.Cap{core.CapRead, core.CapSend, core.CapApprove, core.CapInterrupt} {
		if !caps.Has(bit) {
			t.Errorf("missing %v", bit)
		}
	}
}
