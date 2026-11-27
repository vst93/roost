package client

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

type searchProbe struct {
	accessProbe
	search func(context.Context, string, int) ([]core.SearchHit, error)
	calls  atomic.Int32
}

func (p *searchProbe) Search(ctx context.Context, q string, limit int) ([]core.SearchHit, error) {
	p.calls.Add(1)
	return p.search(ctx, q, limit)
}
func addSearchProbe(c *Client, id string, p *searchProbe, state State) {
	c.conns[core.SourceID(id)] = &Conn{Source: core.Source{ID: core.SourceID(id), Name: id}, Adapter: p, State: state}
}
func awaitSearchUpdate(t *testing.T, ch <-chan SearchUpdate) SearchUpdate {
	t.Helper()
	select {
	case u := <-ch:
		return u
	case <-time.After(time.Second):
		t.Fatal("fast search blocked behind slow source")
		return SearchUpdate{}
	}
}
func awaitSearchEnd(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(time.Second):
		t.Fatal("search failed to stop promptly")
		return nil
	}
}
func TestSearchProgressFastResultsAndCancellation(t *testing.T) {
	c := New()
	defer c.Close()
	started := make(chan struct{})
	exited := make(chan struct{})
	slow := &searchProbe{search: func(ctx context.Context, _ string, _ int) ([]core.SearchHit, error) {
		close(started)
		<-ctx.Done()
		close(exited)
		return nil, ctx.Err()
	}}
	original := []core.SearchHit{{Session: "same", Event: "4"}}
	fast := &searchProbe{search: func(context.Context, string, int) ([]core.SearchHit, error) { return original, nil }}
	addSearchProbe(c, "A-slow", slow, StateConnected)
	addSearchProbe(c, "B-fast", fast, StateConnected)
	addSearchProbe(c, "C-offline", fast, StateOffline)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	updates := make(chan SearchUpdate, 4)
	done := make(chan error, 1)
	go func() { done <- c.SearchProgress(ctx, "", "needle", 60, func(u SearchUpdate) { updates <- u }) }()
	u1, u2 := awaitSearchUpdate(t, updates), awaitSearchUpdate(t, updates)
	if u1.Completed != 1 || u2.Completed != 2 || u1.Total != 3 || u2.Total != 3 {
		t.Fatal("progress", u1, u2)
	}
	fastSeen, offlineSeen := false, false
	for _, u := range []SearchUpdate{u1, u2} {
		if u.Source == "B-fast" {
			fastSeen = u.Err == nil && len(u.Hits) == 1 && u.Hits[0].Session == "B-fast\x00same"
		}
		if u.Source == "C-offline" {
			offlineSeen = u.Err != nil
		}
	}
	if !fastSeen || !offlineSeen || original[0].Session != "same" || fast.calls.Load() != 1 {
		t.Fatal("source isolation or adapter slice mutation")
	}
	<-started
	cancel()
	if !errors.Is(awaitSearchEnd(t, done), context.Canceled) {
		t.Fatal("missing cancel")
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("adapter did not receive cancellation")
	}
	if len(updates) != 0 {
		t.Fatal("late callback after cancel")
	}
}
func TestSearchProgressBoundAcrossCancelledQueries(t *testing.T) {
	c := New()
	defer c.Close()
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{}, 20)
	var active, maximum, calls atomic.Int32
	p := &searchProbe{search: func(context.Context, string, int) ([]core.SearchHit, error) {
		calls.Add(1)
		n := active.Add(1)
		for prev := maximum.Load(); n > prev && !maximum.CompareAndSwap(prev, n); prev = maximum.Load() {
		}
		started <- struct{}{}
		<-release
		active.Add(-1)
		return nil, nil // deliberately ignores cancellation
	}}
	for i := 0; i < 9; i++ {
		addSearchProbe(c, fmt.Sprintf("s-%d", i), p, StateConnected)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.SearchProgress(ctx, "", "one", 60, nil) }()
	for range searchConcurrency {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("workers not started")
		}
	}
	cancel()
	if !errors.Is(awaitSearchEnd(t, done), context.Canceled) {
		t.Fatal("blocked cancel")
	}
	ctx2, cancel2 := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel2()
	if err := c.SearchProgress(ctx2, "", "two", 60, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("gate wait ignored deadline", err)
	}
	if maximum.Load() != searchConcurrency || calls.Load() != searchConcurrency {
		t.Fatal("cancelled query multiplied active requests", maximum.Load(), calls.Load())
	}
}
func TestSearchProgressAggregatePartialFailureScopeAndCopy(t *testing.T) {
	c := New()
	defer c.Close()
	raw := []core.SearchHit{{Session: "same", Event: "1"}, {Session: "same", Event: "4"}, {Session: "same", Event: "10"}}
	good := &searchProbe{search: func(_ context.Context, _ string, n int) ([]core.SearchHit, error) {
		if n != 2 {
			t.Error("per-source limit changed", n)
		}
		return raw, nil
	}}
	badErr := errors.New("PRIVATE FIXTURE FAILURE")
	bad := &searchProbe{search: func(context.Context, string, int) ([]core.SearchHit, error) { return nil, badErr }}
	addSearchProbe(c, "Z", good, StateConnected)
	addSearchProbe(c, "A", good, StateConnected)
	addSearchProbe(c, "B", bad, StateConnected)
	c.conns["R"] = &Conn{Source: core.Source{ID: "R"}, Adapter: &accessProbe{}, State: StateConnected}
	hits, err := c.Search(t.Context(), "", "query", 2)
	if !errors.Is(err, badErr) || len(hits) != 4 || hits[0].Session != "A\x00same" || hits[2].Session != "Z\x00same" {
		t.Fatal("aggregate ordering/partial success", hits, err)
	}
	if raw[0].Session != "same" || raw[2].Session != "same" {
		t.Fatal("adapter-owned slice changed")
	}
	calls := good.calls.Load()
	hits, err = c.Search(t.Context(), "A", "query", 2)
	if err != nil || len(hits) != 2 || good.calls.Load() != calls+1 || bad.calls.Load() != 1 {
		t.Fatal("explicit scope broadened")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	calls = good.calls.Load()
	if _, err = c.Search(canceled, "", "query", 2); !errors.Is(err, context.Canceled) || good.calls.Load() != calls {
		t.Fatal("pre-canceled work started")
	}
	c.Close()
	if _, err = c.Search(t.Context(), "", "query", 2); err == nil || good.calls.Load() != calls {
		t.Fatal("closed client searched")
	}
	if !reflect.DeepEqual(raw, []core.SearchHit{{Session: "same", Event: "1"}, {Session: "same", Event: "4"}, {Session: "same", Event: "10"}}) {
		t.Fatal("cross-query alias")
	}
}
func TestSearchProgressClientCloseCancelsWorkers(t *testing.T) {
	c := New()
	started := make(chan struct{}, 10)
	exited := make(chan struct{}, 10)
	p := &searchProbe{search: func(ctx context.Context, _ string, _ int) ([]core.SearchHit, error) {
		started <- struct{}{}
		<-ctx.Done()
		exited <- struct{}{}
		return nil, ctx.Err()
	}}
	for i := 0; i < 8; i++ {
		addSearchProbe(c, fmt.Sprint(i), p, StateConnected)
	}
	done := make(chan error, 1)
	var callbacks atomic.Int32
	go func() { done <- c.SearchProgress(t.Context(), "", "query", 2, func(SearchUpdate) { callbacks.Add(1) }) }()
	for range searchConcurrency {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("workers missing")
		}
	}
	c.Close()
	if awaitSearchEnd(t, done) == nil {
		t.Fatal("close reported success")
	}
	for range searchConcurrency {
		select {
		case <-exited:
		case <-time.After(time.Second):
			t.Fatal("close not propagated to adapter")
		}
	}
	if callbacks.Load() != 0 || p.calls.Load() != searchConcurrency {
		t.Fatal("closed work leaked", callbacks.Load(), p.calls.Load())
	}
}

func TestSearchProgressDeadlineRetainsCompletedBatch(t *testing.T) {
	c := New()
	defer c.Close()
	slow := &searchProbe{search: func(ctx context.Context, _ string, _ int) ([]core.SearchHit, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	fast := &searchProbe{search: func(context.Context, string, int) ([]core.SearchHit, error) {
		return []core.SearchHit{{Session: "same", Event: "4"}}, nil
	}}
	addSearchProbe(c, "A", slow, StateConnected)
	addSearchProbe(c, "B", fast, StateConnected)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	hits, err := c.Search(ctx, "", "needle", 60)
	if !errors.Is(err, context.DeadlineExceeded) || len(hits) != 1 || hits[0].Session != "B\x00same" {
		t.Fatal("deadline discarded complete source", hits, err)
	}
}
