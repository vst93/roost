package main

// M66-B10: a tool body the person unfolded is the whole body, and its heading
// says how much there is.
//
// Until this round the renderer kept rui.EventText's tool branch, which cut a
// tool call or result to its first 500 runes and appended "…" — and the same
// row's Copy button copied that cut, ellipsis included. The Codex, Claude and
// herdr adapters cut at 4000 runes and the header's "Full output" switch lifts
// exactly that cut (M57-H29, M60-B9), so the 500 was a second, uncounted cut on
// top of the first.
//
// Why the criterion is the text the block holds and not WaitFor: the block
// scrolls inside itself (320 points), so the tail of a 6,616-rune body is never
// painted at once — that is what a long output is, not a defect (§4). What the
// fix changes is the body itself: before it, the node ended at 500 runes and no
// scroll position could reach the rest. The tail here is 16 characters that
// appear nowhere else, so "the block ends with it" cannot pass by accident.

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/asuka/ops"
	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
)

// screenTexts is every text the window shows, in screen order.
func screenTexts(a *uitest.App) []string {
	var out []string
	for _, v := range a.All(ops.KindText) {
		out = append(out, v.String(ops.PropTextText))
	}
	return out
}

func containsWhole(a *uitest.App, sub string) bool {
	for _, text := range screenTexts(a) {
		if strings.Contains(text, sub) {
			return true
		}
	}
	return false
}

func TestAnUnfoldedToolBodyIsTheWholeBody(t *testing.T) {
	body := strings.Repeat("0123456789\n", 600) + "TAIL-OF-THE-BODY" // 6,616 runes
	src := fixture()
	src.transcript["s1"] = append(src.transcript["s1"], proto.Event{
		ID: 6, Type: proto.EventToolResult, ToolName: "terminal", Text: body, Timestamp: time.Now(),
	})
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")
	a.Tap("Fix the build")
	a.WaitFor("▸ terminal")

	// Folded, the body is one line and none of it is on screen: the row is a
	// tool's name, not a preview.
	if containsWhole(a, "TAIL-OF-THE-BODY") {
		t.Fatal("the folded row already shows the body")
	}
	if containsWhole(a, "output · ") {
		t.Fatal("the folded row already shows the code block")
	}

	a.Tap("▸ terminal")
	a.WaitFor("▾ terminal")
	// The heading states the body's real size, in characters (not bytes). It
	// sits above the scroll, so this line is what tells a full body from a cut
	// one.
	a.WaitFor("output · 6,616 chars")

	// The block holds every rune and ends where the event's text ends.
	var got string
	for _, cand := range screenTexts(a) {
		if strings.HasSuffix(cand, "TAIL-OF-THE-BODY") {
			got = cand
		}
	}
	if got == "" {
		t.Fatalf("no unfolded body ends with the tail (%d texts on screen)", len(screenTexts(a)))
	}
	if got != body {
		t.Fatalf("the unfolded body is %d runes, want all %d", len([]rune(got)), len([]rune(body)))
	}
	if strings.HasSuffix(got, "…") {
		t.Fatal("the unfolded body still ends in the old cut marker")
	}
}
