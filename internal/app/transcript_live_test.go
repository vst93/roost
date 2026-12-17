package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"strings"
	"testing"
	"time"
)

func TestLiveTailIsATranscriptRow(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(core.SessionKey{Source: "demo", ID: "s1"})
	waitLoad(t, a)
	a.drainPending()
	if a.loadCancel != nil {
		a.loadCancel()
		a.loadSeq++
		a.loadCancel = nil
	}
	a.loading.Set(false)
	saved := len(a.transcript.Get())
	a.preview.Set(&core.Event{ID: "live", Kind: core.EventMessage, Role: core.RoleAssistant, Streaming: true, Text: "Streaming **Markdown** reply"})
	rows, live := a.transcriptRows()
	if live != saved {
		t.Fatalf("the live row is at %d, want it after the %d saved rows", live, saved)
	}
	if len(rows) != saved+1 {
		t.Fatalf("rows = %d, want %d", len(rows), saved+1)
	}
	if rows[live].ID != "live" {
		t.Errorf("last row = %q, want the live one", rows[live].ID)
	}
	a.transcript.Set(append(a.transcript.Get(), core.Event{ID: "runtime-1", Kind: core.EventMessage, Role: core.RoleAssistant, Streaming: true, Text: "Streaming **Markdown**"}))
	a.preview.Set(&core.Event{ID: "delta-1", Kind: core.EventMessage, Role: core.RoleAssistant, Streaming: true, Text: "Streaming **Markdown** reply"})
	rows, live = a.transcriptRows()
	if len(rows) != saved+1 {
		t.Fatalf("rows = %d, want the reply drawn once (%d)", len(rows), saved+1)
	}
	if rows[live].Text != "Streaming **Markdown** reply" {
		t.Errorf("the drawn row says %q, want the preview's fuller text", rows[live].Text)
	}
}
func TestLiveTailRendersMarkdownWhileStreaming(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.preview.Set(&core.Event{ID: "live", Kind: core.EventMessage, Role: core.RoleAssistant, Streaming: true, Text: "### Result\n\n| Step | State |\n| --- | --- |\n| Build | OK |\n\n```go\nfmt.Println(1)\n```"})
	a.hasSel.Set(true)
	a.selected.Set(core.SessionKey{Source: "demo", ID: "s1"})
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		a.md.WrapCode = true
		rows, live := a.transcriptRows()
		a.eventRow(rows[live], core.Event{}, a.proseWidth())
	}, 720, 800)
	tt.Advance(time.Second)
	tt.Frame()
	for _, want := range // The live tail is a transcript row, not a separate panel.
	//
	// It used to be a bordered "Live preview" card with its own heading and hint,
	// drawn below the saved history. A reply therefore changed shape halfway through
	// its life — a chat message while it streamed, a differently drawn block until
	// the next history refresh replaced it — and the same text could appear twice,
	// once in the card and once in the history. Drawing it as the row it will become
	// removes both.
	// The same reply must not be drawn twice when the snapshot already has it
	// under a runtime id: a mid-stream refresh stores the reply under the
	// runtime's own id while the preview keeps the delta's.
	// The live row is rendered by the same renderer as a saved assistant message,
	// so Markdown, tables and code blocks are parsed while the text is still
	// arriving. This is the gate for "the answer was listed as raw text".
	// A pane the runtime cannot name a session file for is a screen, not a
	// conversation. It is drawn as a labelled terminal block: monospace, in the code
	// surface, folded when long, and never as a paragraph.
	// A short capture is drawn whole; a long one folds, and its label says how many
	// lines it holds so the folded row still accounts for the content.
	[]string{"Result", "Build", "Code, go"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("the streaming reply does not render %q", want)
		}
	}
	for _, raw := range []string{"### Result", "| Step | State |", "```go"} {
		if tt.HasText(raw) {
			t.Errorf("raw Markdown %q is visible in the streaming reply", raw)
		}
	}
}
func TestScreenCaptureIsDrawnAsATerminal(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	text := strings.Join([]string{"✓ tools done", "└ ✓ bash go build (2.0s)", "", "TPS 140.5 tok/s · TTFT 4.0s", "", "── ⠹ Working ──────────────────────────", "~/workspace/roost (main)", "↑770k ↓73k R12M CH99.1% 27.2%/1.0M"}, "\n")
	screen := core.Event{ID: "screen", Kind: core.EventScreen, Role: core.RoleSystem, Text: text}
	a.hasSel.Set(true)
	a.selected.Set(core.SessionKey{Source: "demo", ID: "s1"})
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		a.eventRow(screen, core.Event{}, a.proseWidth())
	}, 720, 800)
	tt.Frame()
	label := S("event.screen")
	if !strings.Contains(label, "%") {
		t.Fatal("the screen label is not a format string")
	}
	if !tt.HasText("Terminal screen") && !tt.HasText(strings.Split(label, " · ")[0]) {
		t.Errorf("the capture is not labelled as a screen: %v", tt.Texts())
	}
	if !tt.HasText(S("event.screenSource")) {
		t.Error("the capture does not say why it is a screen")
	}
	if !tt.HasText("TPS 140.5 tok/s · TTFT 4.0s") {
		t.Error("the capture's own text is not shown")
	}
}
func TestLongScreenCaptureFoldsAndSaysHowLong(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	var lines []string
	for i := 0; i < 40; i++ {
		lines = append(lines, "line "+string(rune('a'+i%26)))
	}
	a.hasSel.Set(true)
	a.selected.Set(core.SessionKey{Source: "demo", ID: "s1"})
	screen := core.Event{ID: "long", Kind: core.EventScreen, Role: core.RoleSystem, Text: strings.Join(lines, "\n")}
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		a.eventRow(screen, core.Event{}, a.proseWidth())
	}, 720, 800)
	tt.Advance(time.Second)
	tt.Frame()
	if tt.HasText("line a") {
		t.Error("a long capture is drawn open by default")
	}
	label := strings.SplitN(S("event.screen"), "%d", 2)[0] + "40"
	if !tt.HasText(label) && !tt.HasText(S("event.screenHeading")) {
		t.Errorf("no folded label: %v", tt.Texts())
	}
}
