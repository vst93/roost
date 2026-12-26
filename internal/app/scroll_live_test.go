package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// A reply still streaming is one row with one key while its text grows: the
// list does not remake it on every chunk, and someone reading above it stays
// where they were. At the end of the conversation it keeps following.
func TestAStreamingReplyKeepsItsRowAndTheReadersPlace(t *testing.T) {
	a, tt := followTestApp(t)
	settle := func() { tt.Advance(500 * time.Millisecond); tt.Frame(); tt.Frame() }
	a.transcript.Set(append(a.transcript.Get(), core.Event{ID: "anchor", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "anchor marker line"}))
	a.refresh()
	tt.Frame()
	settle()
	preview := core.Event{ID: "p1", Kind: core.EventMessage, Role: core.RoleAssistant,
		Text: strings.Repeat("stream line\n", 20), Streaming: true}
	a.preview.Set(&preview)
	tt.Frame()
	settle()
	items := a.transcriptFeed.Peek()
	live := items[len(items)-1]
	if !live.preview || live.ev.ID != livePreviewID {
		t.Fatalf("the streaming reply is not one stable row: %+v", live)
	}

	tt.Wheel(ui.Point{X: 620, Y: 400}, 0, -200, false, 0)
	tt.Frame()
	settle()
	if a.following.Get() {
		t.Fatal("scrolling up kept following the stream")
	}
	anchor := "anchor marker line"
	before, ok := tt.Find(anchor)
	if !ok {
		t.Fatalf("the row being read is not on screen: %v", tt.Texts())
	}

	preview.Text += strings.Repeat("more stream line\n", 20)
	a.preview.Set(&preview)
	tt.Frame()
	settle()
	items = a.transcriptFeed.Peek()
	if got := items[len(items)-1]; !got.preview || got.ev.ID != livePreviewID {
		t.Fatalf("growing the reply changed its row: %+v", got)
	}
	after, ok := tt.Find(anchor)
	if !ok {
		t.Fatalf("the row being read left the screen")
	}
	if abs32(after.Y-before.Y) > 1 {
		t.Fatalf("growing the reply moved the reader from %g to %g", before.Y, after.Y)
	}

	tt.Wheel(ui.Point{X: 620, Y: 400}, 0, 10_000, false, 0)
	tt.Frame()
	settle()
	if !a.following.Get() || !a.list.AtEnd() {
		t.Fatalf("back at the end did not follow: following=%v atEnd=%v", a.following.Get(), a.list.AtEnd())
	}
	preview.Text += "tail line\n"
	a.preview.Set(&preview)
	tt.Frame()
	settle()
	if !a.list.AtEnd() || !a.following.Get() {
		t.Fatalf("the end was lost while the reply grew: y=%g max=%g", a.transcriptScroll.Y(), a.transcriptScroll.MaxY())
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "tail line") {
		t.Fatalf("the grown text is not on screen at the end: %v", tt.Texts())
	}
}

// A long reply that has finished streams is measured once the row settles:
// the live tail row used to be built with Streaming always true, so after the
// snapshot replaced the streamed tail the tall row kept its stale streaming
// height and only a refresh (a fold click) re-measured it and revealed the
// content above the folds.
func TestAFinishedLongReplySettlesWithoutARelayout(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "ios"
	a.hasSel.Set(true)
	a.selected.Set(core.SessionKey{Source: "demo", ID: "s1"})

	var answer strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&answer, "PARA%04d the answer grows here.\n\n", i)
	}
	a.transcript.Set([]core.Event{{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "question"}})
	a.following.Set(true)
	a.preview.Set(&core.Event{ID: "delta", Kind: core.EventMessage, Role: core.RoleAssistant, Streaming: true, Text: answer.String()})

	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	// The snapshot carries the reply and the folds that follow it.
	a.transcript.Set(append(a.transcript.Get(),
		core.Event{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: answer.String()},
		core.Event{ID: "th1", Kind: core.EventThinking, Role: core.RoleAssistant, Text: "thinking one"},
		core.Event{ID: "th2", Kind: core.EventThinking, Role: core.RoleAssistant, Text: "thinking two"},
		core.Event{ID: "tl1", Kind: core.EventTool, Role: core.RoleTool, Tool: "Read", Title: "r", Text: "x"},
		core.Event{ID: "tl2", Kind: core.EventTool, Role: core.RoleTool, Tool: "Grep", Title: "g", Text: "y"},
	))
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	// The turn ends: the reply is done and the window refreshes.
	a.finishStream()
	a.refresh()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	items := a.transcriptFeed.Peek()
	last := items[len(items)-1]
	if !last.preview || last.ev.Streaming {
		t.Fatalf("the finished reply's tail row is still streaming: %+v", last)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "PARA0399") {
		t.Fatalf("the tail of the long finished reply is not on screen: %v", tt.Texts())
	}
}
