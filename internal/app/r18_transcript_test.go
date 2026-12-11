package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"testing"
	"time"
)

func r18ProseSpan(t *testing.T, tt *ui.Tester, wide bool) (left, right, widest float32) {
	t.Helper()
	left, right = 1e9, -1e9
	comp, hasComp := tt.Find(S("composer.label"))
	for _, info := range // R18: the transcript's prose is a reading column, not the whole window. On a
	// wide window it stops at readingWidth and sits centred in the chat pane; on a
	// narrow one it keeps the pane's gutter width and does not indent further.
	//
	// The gate reads the text the person reads: the RoleText nodes of the
	// transcript. The list's row wrapper (RoleListItem) is the scroll viewport's
	// width by construction and is not the column.
	// r18ProseSpan measures the transcript's text: the left edge, the right edge,
	// and the widest single node. The chat pane is the part of the window right of
	// the sidebar in the wide layout, and the whole window in the narrow one.
	// the chat header carries its own text
	// the composer's hint line is not the transcript
	// the sidebar is its own column
	// TestTranscriptProseIsAReadingColumn is G0: the prose never grows past 760
	// points, and on a wide window the column is centred in the chat pane with
	// equal gutters.
	// The chat pane runs from the sidebar's edge to the window's edge, so the
	// column is centred when the two gutters match.
	// The narrow window has room for one pane: the prose keeps the pane's own
	// gutter rather than indenting for a column that would fit on a wide one.
	// The live tail is an ordinary transcript row, so it is drawn by the
	// same renderer the saved history uses.
	// The header button draws the width in use, so in the standard column it
	// draws the standard column and its tooltip offers the full width.
	// Switching conversations preserves WideChat.
	// The model is its own chip in the composer footer, and the agent's name is
	// no longer glued to it: the footer answers "what will this run on", and the
	// agent is the connection, not the model.
	tt.AccessAll() {
		b := info.Bounds
		if info.Role != ui.RoleText || b.W <= 0 || b.H <= 0 || info.Name == "" {
			continue
		}
		if b.Y < 60 {
			continue
		}
		if hasComp && b.Y >= comp.Y-4 {
			continue
		}
		if wide && b.X < SidebarWidth {
			continue
		}
		if b.X < left {
			left = b.X
		}
		if b.X+b.W > right {
			right = b.X + b.W
		}
		if b.W > widest {
			widest = b.W
		}
	}
	return left, right, widest
}

func TestTranscriptProseIsAReadingColumn(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[1].Rows[0].Session.Key())
	waitLoad(t, a)
	t.Run("wide", func(t *testing.T) {
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		left, right, widest := r18ProseSpan(t, tt, true)
		if right <= left {
			t.Fatalf("G0 no transcript text to measure: left=%.1f right=%.1f", left, right)
		}
		span := right - left
		t.Logf("G0 wide text %.1f..%.1f span=%.1f widest=%.1f", left, right, span, widest)
		if span > 760 {
			t.Errorf("G0 the prose spans %.1f points, want <= 760", span)
		}
		if widest > 760 {
			t.Errorf("G0 a single text node is %.1f points wide, want <= 760", widest)
		}
		paneLeft, paneRight := SidebarWidth, float32(1240)
		if a.sidebarWidth > 0 {
			paneLeft = a.sidebarWidth
		}
		leftGap, rightGap := left-paneLeft, paneRight-right
		t.Logf("G0 wide gutters left=%.1f right=%.1f diff=%.1f", leftGap, rightGap, leftGap-rightGap)
		if d := leftGap - rightGap; d < -2 || d > 2 {
			t.Errorf("G0 the prose is not centred in the chat pane: left gutter %.1f, right gutter %.1f", leftGap, rightGap)
		}
	})
	t.Run("narrow", func(t *testing.T) {
		tt := ui.NewTester(a.View, 640, 820)
		tt.Frame()
		left, right, widest := r18ProseSpan(t, tt, false)
		if right <= left {
			t.Fatalf("G0 no transcript text at 640: left=%.1f right=%.1f", left, right)
		}
		t.Logf("G0 narrow text %.1f..%.1f span=%.1f widest=%.1f", left, right, right-left, widest)
		if left < 16 {
			t.Errorf("G0 the prose starts at %.1f at 640, want >= 16", left)
		}
		if right > 624 {
			t.Errorf("G0 the prose reaches %.1f at 640, want <= 624", right)
		}
		if right-left < 560 {
			t.Errorf("G0 at 640 the prose only spans %.1f points, so it is indented as if the window were wide", right-left)
		}
	})
}
func TestTranscriptRendersMarkdownInUserMessagesAndLivePreview(t *testing.T) {
	a := newTest(t)
	user := core.Event{ID: "user", Kind: core.EventMessage, Role: core.RoleUser, Text: "**Checklist**\n\n- [x] Build\n\n| Stage | Result |\n| --- | --- |\n| Compile | OK |"}
	a.preview.Set(&core.Event{Kind: core.EventMessage, Role: core.RoleAssistant, Streaming: true, Text: "### Live result\n\n> Ready to test\n\n```go\nfmt.Println(1)\n"})
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		a.md.WrapCode = true
		a.eventRow(user, core.Event{}, a.proseWidth())
		a.eventRow(*a.preview.Get(), user, a.proseWidth())
	}, 390, 844)
	tt.Advance(time.Second)
	tt.Frame()
	for _, text := range []string{"Checklist", "Stage", "Compile", "Live result", "Ready to test", "Code, go"} {
		if r, ok := tt.Find(text); !ok || r.H <= 0 {
			t.Errorf("Markdown content %q is not rendered", text)
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleTable, ""); !ok {
		t.Error("the Markdown table was not rendered as a table")
	}
	if tt.HasText("**Checklist**") || tt.HasText("### Live result") || tt.HasText("```go") {
		t.Error("raw Markdown syntax is visible")
	}
	if bad := layoutOverflow(tt, 390); len(bad) != 0 {
		t.Errorf("Markdown overflows the phone-width reading column: %v", bad)
	}
}
func TestWideChatModePersistsAndComposerShowsMetadata(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	first := a.groups()[0].Rows[0].Session.Key()
	second := a.groups()[1].Rows[0].Session.Key()
	a.open(first)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if a.settings.Get().WideChat {
		t.Fatal("default WideChat should be false")
	}
	stdField, ok := tt.Find(S("composer.label"))
	if !ok {
		t.Fatal("composer field not found")
	}
	if err := tt.Click(S("header.readingStandard")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.Get().WideChat {
		t.Fatal("clicking the reading-width button did not persist WideChat")
	}
	wideField, ok := tt.Find(S("composer.label"))
	if !ok || wideField.W <= stdField.W {
		t.Fatalf("expected wider composer in WideChat mode: std=%+v wide=%+v", stdField, wideField)
	}
	a.open(second)
	waitLoad(t, a)
	tt.Frame()
	if !a.settings.Get().WideChat {
		t.Fatal("switching session reset WideChat")
	}
	s, ok := a.session()
	if !ok || s.Model == "" || !tt.HasText(s.Model) {
		t.Fatalf("composer metadata missing for session %+v (texts=%v)", s, tt.Texts())
	}
}
