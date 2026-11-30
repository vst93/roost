package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/view"
)

// R19: a pending approval is part of the conversation, so it reads in the same
// column as the prose. Left to fill the pane it reached past the prose on both
// sides — the one block that ignored the reading column.

// r19Column is where the prose column sits: the same width the transcript uses,
// centred in the chat pane.
func r19Column(a *App, window float32) (left, width float32) {
	pane, w := float32(0), window
	if window > 880 {
		pane = a.sidebarWidth + 1
		w = window - pane
	}
	width = min(readingWidth, w-2*transcriptPad)
	return pane + (w-width)/2, width
}

// r19Ask is an app whose selected session has a pending approval.
func r19Ask(t *testing.T) (*App, string) {
	t.Helper()
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key()) // the blocked session carries an ask
	waitLoad(t, a)
	asks := a.asksOf(a.selected)
	if len(asks) == 0 {
		t.Fatal("R19 the fixture has no pending ask to measure")
	}
	return a, view.AskTitle(asks[0])
}

// TestAskCardStaysInTheReadingColumn is G0 and G1: every text the card draws
// sits inside the prose column, and the longest of them still fits the card's
// own inner width instead of running past it.
func TestAskCardStaysInTheReadingColumn(t *testing.T) {
	a, title := r19Ask(t)
	for _, tc := range []struct {
		name   string
		window float32
	}{{"1240", 1240}, {"640", 640}} {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(a.View, int(tc.window), 820)
			tt.Frame()
			left, width := r19Column(a, tc.window)
			t.Logf("G0 %s column %.1f..%.1f", tc.name, left, left+width)

			// The card's own texts: the title and the body it explains.
			var texts []ui.AccessInfo
			for _, info := range tt.AccessAll() {
				if info.Role != ui.RoleText || info.Name == "" {
					continue
				}
				if info.Name == title || strings.HasPrefix(info.Name, "This runs") {
					texts = append(texts, info)
				}
			}
			if len(texts) < 2 {
				t.Fatalf("G0 %s the ask card's title and body are not both on screen (%d found)", tc.name, len(texts))
			}
			maxInner := width - 28 // the card's own horizontal padding
			for _, info := range texts {
				b := info.Bounds
				t.Logf("G0 %s card text %.1f..%.1f w=%.1f h=%.1f %.34q", tc.name, b.X, b.X+b.W, b.W, b.H, info.Name)
				if b.X < left-0.5 || b.X+b.W > left+width+0.5 {
					t.Errorf("G0 %s the card's text %q spans %.1f..%.1f, outside the reading column %.1f..%.1f",
						tc.name, info.Name, b.X, b.X+b.W, left, left+width)
				}
				// G1: the text fits the card's inner width, and a long one wraps
				// instead of being cut into one ellipsised line.
				if b.W > maxInner+0.5 {
					t.Errorf("G1 %s the card's text is %.1f wide, want <= %.1f inside the card", tc.name, b.W, maxInner)
				}
				if strings.HasSuffix(strings.TrimSpace(info.Name), "…") {
					t.Errorf("G1 %s the card's text ends in an ellipsis, so it was cut instead of wrapped: %q", tc.name, info.Name)
				}
			}

			// The card's frame is inside the column too.
			for _, info := range tt.AccessAll() {
				b := info.Bounds
				if info.Role != ui.RoleGroup || info.Name == "" || b.W <= 0 {
					continue
				}
				if !strings.Contains(info.Name, strings.TrimSuffix(title, "?")) {
					continue
				}
				t.Logf("G0 %s card frame %.1f..%.1f", tc.name, b.X, b.X+b.W)
				if b.X < left-0.5 || b.X+b.W > left+width+0.5 {
					t.Errorf("G0 %s the card's frame spans %.1f..%.1f, outside the reading column %.1f..%.1f",
						tc.name, b.X, b.X+b.W, left, left+width)
				}
			}
		})
	}
}
