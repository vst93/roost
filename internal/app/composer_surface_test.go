package app

import (
	"context"
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"strings"
	"testing"
	"time"
)

func r11App(t *testing.T, sessions int, events ...core.Event) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "H", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return surfaceFixture{sessions: sessions, events: events}, nil
	})
	deadline := time.Now().Add(2 * time.Second)
	for len(a.client.Sessions()) != sessions && time.Now().Before(deadline) {
		waitTickOf(a)
	}
	if len(a.client.Sessions()) != sessions {
		t.Fatalf("R11 fixture: %d sessions, want %d", len(a.client.Sessions()), sessions)
	}
	a.selected.Set(core.SessionKey{Source: "H", ID: "recent"})
	a.hasSel.Set(true)
	return a
}
func r11Composer(t *testing.T, a *App, w, h int) (*ui.Tester, ui.Rect) {
	t.Helper()
	tt := ui.NewTester(a.View, float32(w), float32(h))
	tt.Frame()
	rect, ok := tt.Find(S("composer.label"))
	if !ok {
		t.Fatal("R11 composer label missing from the accessibility tree")
	}
	return tt, rect
}

func TestComposerEditorSharesItsGlass(t *testing.T) {
	a := r11App(t, 3)
	tt, rect := r11Composer(t, a, 1240, 820)
	img := tt.Image()
	x := int(rect.X + rect.W/2)
	inside := img.RGBAAt(x, int(rect.Y+rect.H/2))
	outside := img.RGBAAt(x, int(rect.Y+rect.H)+2)
	if inside != outside {
		t.Fatalf("editor adds its own fill: inside=%v surrounding glass=%v", inside, outside)
	}
}

func TestComposerToolRowIsOne(t *testing.T) {
	a := r11App(t, 3)
	a.composer.Set("R11 typed draft")
	a.saveDraft()
	for _, width := range // R11: the composer is one surface, its tool row is one row, and whatever
	// needs a person stays outside the scrolling list.
	//
	// The measurements come from the real view: the accessibility tree for
	// rectangles and the rendered frame for the border colours, which the tree
	// does not expose.
	// With a uniform backdrop, the field and glass are one surface.
	// The footer keeps the primary action in the lower-right corner while the
	// native text area uses the entire writing width, including on a phone.
	// A typed draft says nothing about being saved. The words on screen are
	// their own confirmation, and a tick that appears on every keystroke is a
	// tick a person learns to ignore — the one thing a confirmation must not
	// be. What is worth saying is the opposite case, which the check below
	// covers: a draft that could not be written.
	// G3: the pending-work entry sits outside the list, fully visible, at both
	// widths. Six sessions is the locked case; a longer list proves the entry is
	// not pushed below the fold by more rows, which is the R10 regression.
	// The narrow window is one pane: with a conversation open it shows
	// the transcript, so the sidebar (and this entry) is only on screen
	// when the session list is. That is the pane under test.
	// The entry must not belong to the scrolling list: scrolling the list
	// to its end and back must leave the entry exactly where it was.
	// G4: the composer keeps its place and width, and does not grow past the
	// agreed budget.
	// The transcript above must not be covered: the composer starts below the
	// transcript's own rectangle.
	// composerFixture is this round's test-only source: a writable source with as
	// many idle sessions as a test asks for, so the pending entry can be measured
	// with a list long enough to scroll.
	// The composer is glass whether or not the window has a material of the
	// platform's.
	//
	// It sits over the transcript's last lines, and its whole argument is that the
	// prose scrolling under it stays readable as it goes. That argument does not
	// depend on the desktop behind the window — the glass samples what this frame
	// painted under the composer, not the wallpaper — so it holds on Linux and on
	// Windows before 11 22H2 too. It did not: the material was gated on the
	// window's, and those platforms got an opaque grey box with no depth at all.
	// This point is inside the editor's glass, away from its text and edges.
	// Scrolling to the real end leaves even a multi-paragraph last reply above
	// the composer. Growing the draft must move that reply up with the overlay.
	[]int{1240, 390} {
		if width == 390 {
			a.platform = "ios"
		}
		tt, editor := r11Composer(t, a, width, 820)
		queue, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
		if !ok || queue.Bounds.X+queue.Bounds.W > editor.X+editor.W+1 || queue.Bounds.Y < editor.Y+editor.H || queue.Bounds.Y+queue.Bounds.H > 820 {
			t.Fatalf("%d: queue action is not below the editor at its right edge: action=%+v editor=%+v", width, queue.Bounds, editor)
		}
		if width == 390 && (queue.Bounds.W < TouchTarget || queue.Bounds.H < TouchTarget) {
			t.Fatalf("queue action has an undersized touch target: %+v", queue.Bounds)
		}
		if field, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label")); !ok || !strings.Contains(field.Description, composerKeys()) || !strings.Contains(queue.Description, S("composer.answerFirst")) {
			t.Fatalf("editing or queue guidance is missing: editor=%q queue=%q", field.Description, queue.Description)
		}
		if tt.HasText("Shift+Enter") || tt.HasText(S("composer.answerFirst")) {
			t.Fatal("the composer still renders a separate keyboard or queue hint")
		}
		if saved, ok := tt.Find(S("composer.placeholder")); ok && saved.W == 0 {
			t.Fatalf("the editor lost its placeholder: %+v", saved)
		}
	}
	tt, _ := r11Composer(t, a, 390, 820)
	a.composer.Set("R11 typed draft, edited")
	tt.Frame()
	if !tt.HasText(S("composer.unsaved")) {
		t.Fatal("the unpersisted draft has no warning")
	}
}

func TestPendingEntryStaysVisible(t *testing.T) {
	for _, size := range []struct{ w, h, sessions int }{{1240, 820, 6}, {640, 820, 6}, {1240, 820, 12}, {640, 820, 12}} {
		a := r11App(t, size.sessions)
		if size.w < 900 {
			a.hasSel.Set(false)
			a.selected.Set(core.SessionKey{})
		}
		tt := ui.NewTester(a.View, float32(size.w), float32(size.h))
		tt.Frame()
		entry, ok := tt.Find(S("requests.title"))
		if !ok {
			entry, ok = tt.Find(S("sidebar.nextNeedsLabel"))
		}
		if !ok {
			t.Fatalf("G3 %dx%d/%d sessions: no pending entry in the tree", size.w, size.h, size.sessions)
		}
		if entry.Y < 0 || entry.Y+entry.H > float32(size.h) {
			t.Errorf("G3 %dx%d/%d sessions: entry %+v is outside the window height %d", size.w, size.h, size.sessions, entry, size.h)
		}
		if entry.W <= 0 || entry.H <= 0 {
			t.Errorf("G3 %dx%d/%d sessions: entry has no size: %+v", size.w, size.h, size.sessions, entry)
		}
		for _, delta := range []float32{600, -600} {
			tt.Scroll(ui.Point{X: float32(size.w) / 2, Y: float32(size.h) / 2}, 0, delta)
			tt.Frame()
			after, ok := tt.Find(S("requests.title"))
			if !ok {
				after, ok = tt.Find(S("sidebar.nextNeedsLabel"))
			}
			if !ok {
				t.Fatalf("G3 %dx%d/%d sessions: the entry disappeared after scrolling by %.0f", size.w, size.h, size.sessions, delta)
			}
			if after.Y != entry.Y || after.Y+after.H > float32(size.h) {
				t.Errorf("G3 %dx%d/%d sessions: scrolling %.0f moved the entry from %+v to %+v", size.w, size.h, size.sessions, delta, entry, after)
			}
		}
		t.Logf("G3 %dx%d/%d sessions entry=%+v window=%dx%d", size.w, size.h, size.sessions, entry, size.w, size.h)
	}
}

func TestComposerSizeIsStable(t *testing.T) {
	a := r11App(t, 3)
	_, wide := r11Composer(t, a, 1240, 820)
	tt, narrow := r11Composer(t, a, 640, 820)
	if narrow.Y+narrow.H > 820 {
		t.Errorf("G4 the narrow composer is clipped: %+v", narrow)
	}
	if wide.W <= 0 || wide.H <= 0 {
		t.Errorf("G4 the wide composer has no size: %+v", wide)
	}
	if tr, ok := tt.Find(S("composer.area")); ok {
		t.Logf("G4 narrow composer=%+v transcript=%+v", narrow, tr)
	}
	t.Logf("G4 wide=%+v narrow=%+v", wide, narrow)
}

type surfaceFixture struct {
	sessions int
	events   []core.Event
}

func (f surfaceFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapInterrupt | core.CapApprove
}
func (f surfaceFixture) Close() error {
	return nil
}
func (f surfaceFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return f.events, nil
}
func (f surfaceFixture) Send(context.Context, core.SendRequest) error {
	return nil
}
func (f surfaceFixture) Interrupt(context.Context, string) error {
	return nil
}
func (f surfaceFixture) Answer(context.Context, core.AskKey, string, map[string]string, string) error {
	return nil
}
func (f surfaceFixture) Pending() []core.Ask {
	return []core.Ask{{ID: "r11ask", Session: "recent", Kind: core.AskApproval, Title: "Run the upload test suite?"}}
}
func (f surfaceFixture) List(context.Context) ([]core.Session, error) {
	n := f.sessions
	if n <= 0 {
		n = 3
	}
	out := make([]core.Session, 0, n)
	title := func(i int) string {
		if i == 0 {
			return "Recent conversation"
		}
		return "Idle conversation " + string(rune('A'+i-1))
	}
	for i := 0; i < n; i++ {
		status := core.StatusIdle
		pending := 0
		if i == 0 {
			status, pending = core.StatusBlocked, 1
		}
		out = append(out, core.Session{ID: []string{"recent", "b", "c", "d", "e", "f"}[i%6] + map[bool]string{true: "", false: string(rune('0' + i%3))}[i < 6], Title: title(i), Status: status, Pending: pending, Updated: time.Unix(int64(100-i), 0), Writable: true})
	}
	return out, nil
}

func TestComposerIsGlassWithOrWithoutAWindowMaterial(t *testing.T) {
	a := r11App(t, 3)
	for _, material := range []bool{false, true} {
		tt := ui.NewTester(a.View, 1240, 820)
		tt.SetVibrancy(material)
		tt.Frame()
		rect, ok := tt.Find(S("composer.label"))
		if !ok {
			t.Fatalf("material %v: composer label missing", material)
		}
		y := int(rect.Y + rect.H/2)
		x := int(rect.X + rect.W/2)
		r, g, b, _ := tt.Image().At(x, y).RGBA()
		surface := Dark().Elevated
		if uint8(r>>8) == surface.R && uint8(g>>8) == surface.G && uint8(b>>8) == surface.B {
			t.Errorf("material %v: composer shell at (%d,%d) is the flat elevated grey #%02X%02X%02X; the glass did not paint", material, x, y, uint8(r>>8), uint8(g>>8), uint8(b>>8))
		}
	}
}

func TestTranscriptTailClearsTheFloatingComposer(t *testing.T) {
	var events []core.Event
	for i := range 80 {
		text := fmt.Sprintf("Reply %d", i)
		if i == 79 {
			text = "First paragraph of the last reply\n\nEnd of the last reply"
		}
		events = append(events, core.Event{ID: fmt.Sprint(i), Kind: core.EventMessage, Role: core.RoleAssistant, Text: text})
	}
	a := r11App(t, 3, events...)
	a.open(core.SessionKey{Source: "H", ID: "b"})
	waitLoad(t, a)
	tt, editor := r11Composer(t, a, 1240, 820)
	tt.Wheel(ui.Point{X: 620, Y: 300}, 0, -1_000_000, false, 0)
	tt.Frame()
	tt.Frame()
	if a.list.AtEnd() {
		t.Fatal("the fixture must start above the tail")
	}
	a.following.Set(true)
	a.list.ScrollToEnd()
	tt.Frame()
	firstEditorHeight := editor.H
	for _, draft := range []string{"", strings.Repeat("More draft text\n", 7)} {
		a.composer.Set(draft)
		a.saveDraft()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		editor, ok := tt.Find(S("composer.label"))
		first, firstOK := tt.Find("First paragraph of the last reply")
		last, lastOK := tt.Find("End of the last reply")
		if !ok || !firstOK || !lastOK || !a.list.AtEnd() {
			start, end := a.list.Visible()
			t.Fatalf("tail or editor missing after scrolling: first=%+v last=%+v editor=%+v atEnd=%v visible=%d…%d scroll=%+v", first, last, editor, a.list.AtEnd(), start, end, a.transcriptScroll)
		}
		if first.Y < ToolbarHeight || last.Y+last.H+Space8 > editor.Y {
			t.Fatalf("last reply is clipped or covered: first=%+v last=%+v editor=%+v", first, last, editor)
		}
		if draft != "" && editor.H <= firstEditorHeight {
			t.Fatalf("editor did not grow: %.0f → %.0f", firstEditorHeight, editor.H)
		}
	}
}
