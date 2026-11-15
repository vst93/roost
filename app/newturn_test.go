package main

// A brand-new session's first turn, seen from the source's side.
//
// When the window sends a turn into a *new* session, the session only gets its
// id from the turn's result. Everything the turn wrote therefore reaches the
// window through two different doors: the live frames the source streams while
// the turn runs, and the re-read of the stored transcript once it ends.
//
// M65-H35 found the second door shut: a real browser answered an approval card
// with `once`, the released command really ran (it wrote its own marker to
// /tmp), the hub's transcript read carried that marker — and the panel never
// showed it, because the window asked for no transcript after the turn. The
// screen kept the live bubbles only, and nothing on it carried the tool rows
// the service had written (a tool's output arrives as a stored row, not as a
// live frame: `tool.complete` does stream, but the *body* the transcript read
// has is the service's record).

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
)

// turnReadLog is a Source that remembers which sessions were re-read. It is a
// pointer type: fakeSource's methods are values, so a wrapper is how a test
// observes them without changing the fixture.
type turnReadLog struct {
	fakeSource
	mu    sync.Mutex
	reads []string
}

func (r *turnReadLog) Transcript(ctx context.Context, id string) ([]proto.Event, error) {
	r.mu.Lock()
	r.reads = append(r.reads, id)
	r.mu.Unlock()
	return r.fakeSource.Transcript(ctx, id)
}

func (r *turnReadLog) ids() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.reads...)
}

func TestANewSessionsTurnIsReReadFromTheSource(t *testing.T) {
	src := &turnReadLog{fakeSource: fixture()}
	src.fakeSource.transcript["s-new"] = []proto.Event{
		{ID: 1, Type: proto.EventUserMessage, Text: "run it", Timestamp: time.Now()},
		{ID: 2, Type: proto.EventToolResult, ToolName: "terminal", Text: "MARKER-1", Timestamp: time.Now()},
		{ID: 3, Type: proto.EventAssistantText, Text: "done", Timestamp: time.Now()},
	}
	src.fakeSource.send = func(_ context.Context, _ SendRequest) (SendResult, error) {
		return SendResult{SessionID: "s-new", Text: "done"}, nil
	}

	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap(newLabel)
	a.Type(placeholder, "run it")
	a.Tap(sendLabel)
	a.WaitGone(sendingLabel)
	// The re-read is a request to the source, so it lands after the turn's own
	// post returns: wait for it rather than for a fixed sleep.
	deadline := time.Now().Add(2 * time.Second)
	for {
		for _, id := range src.ids() {
			if id == "s-new" {
				// The read is what puts the stored rows on screen, and a tool
				// result is one of them — folded, so the body is one tap away
				// rather than on screen already (the window's rows start
				// collapsed: a turn with 400 lines of output must not swallow
				// the transcript).
				a.WaitFor("▸ terminal")
				a.Tap("▸ terminal")
				a.WaitFor("MARKER-1")
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the window never re-read the new session: reads = %v", src.ids())
		}
		time.Sleep(time.Millisecond)
	}
}
