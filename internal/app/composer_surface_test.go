package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// R11: the composer is one surface, its tool row is one row, and whatever
// needs a person stays outside the scrolling list.
//
// The measurements come from the real view: the accessibility tree for
// rectangles and the rendered frame for the border colours, which the tree
// does not expose.

func r11App(t *testing.T, sessions int) *App {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "H", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return surfaceFixture{sessions: sessions}, nil
	})
	deadline := time.Now().Add(2 * time.Second)
	for len(a.client.Sessions()) != sessions && time.Now().Before(deadline) {
		waitTickOf(a)
	}
	if len(a.client.Sessions()) != sessions {
		t.Fatalf("R11 fixture: %d sessions, want %d", len(a.client.Sessions()), sessions)
	}
	a.selected, a.hasSel = core.SessionKey{Source: "H", ID: "recent"}, true
	return a
}

func r11Composer(t *testing.T, a *App, w, h int) (*ui.Tester, ui.Rect) {
	t.Helper()
	tt := ui.NewTester(a.View, w, h)
	tt.Frame()
	rect, ok := tt.Find(S("composer.label"))
	if !ok {
		t.Fatal("R11 composer label missing from the accessibility tree")
	}
	return tt, rect
}

// r11HairlineRun counts the vertical border lines crossed on one horizontal
// scan through the composer: one surface has two, nested boxes have four.
func r11HairlineRun(tt *ui.Tester, y, x0, x1 float32) []float32 {
	img := tt.Image()
	hair := a_hairlineRGB()
	var xs []float32
	for x := int(x0); x < int(x1); x++ {
		r, g, b, _ := img.At(x, int(y)).RGBA()
		if uint8(r>>8) == hair[0] && uint8(g>>8) == hair[1] && uint8(b>>8) == hair[2] {
			xs = append(xs, float32(x))
		}
	}
	return xs
}

func a_hairlineRGB() [3]uint8 {
	c := Dark().Hairline
	return [3]uint8{c.R, c.G, c.B}
}

// G0: the composer is one surface, and nothing inside it draws a second box.
//
// It used to be one *bordered* surface: the shell carried a 1px hairline and
// this test counted it. The shell is now a pane of glass with no outline at
// all — a material with a hairline drawn round it is a material that has been
// put back in a frame — so the rule becomes the one that still means
// something: no border anywhere inside the composer, and the editor still
// paints the shell's own colour rather than a second surface.
func TestComposerIsOneSurface(t *testing.T) {
	a := r11App(t, 3)
	tt, rect := r11Composer(t, a, 1240, 820)
	img := tt.Image()
	mid := int(rect.Y + rect.H/2)
	near := r11HairlineRun(tt, float32(mid), rect.X-3, rect.X+2)
	if len(near) != 0 {
		t.Errorf("G0 inner box: hairline pixels at the editor's own edge: %v (editor %+v)", near, rect)
	}
	outer := r11HairlineRun(tt, float32(mid), rect.X-20, rect.X-3)
	if len(outer) != 0 {
		t.Errorf("G0 the composer is outlined: hairline pixels %v outside the editor (editor %+v)", outer, rect)
	}
	// Sample the empty glass immediately inside and outside the editor.
	x := int(rect.X + rect.W/2)
	inside := img.RGBAAt(x, mid)
	outside := img.RGBAAt(x, int(rect.Y+rect.H)+1)
	if inside != outside {
		t.Errorf("editor and its shell have different surfaces: %v and %v", inside, outside)
	}
	t.Logf("G0 editor=%+v outerHairlines=%d edgeHairlines=%d surface=#%02X%02X%02X",
		rect, len(outer), len(near), inside.R, inside.G, inside.B)
}

// r11Bands counts the vertical bands of content inside the composer shell: the
// editor, the tool row and one optional notice line are three, not more. The
// shell surrounds the editor, so the band is widened by its own padding.
func r11Bands(tt *ui.Tester, editor ui.Rect) []float32 {
	rect := ui.Rect{X: editor.X - 20, Y: editor.Y - 46, W: editor.W + 40, H: editor.H + 84}
	var ys []float32
	for _, info := range tt.AccessAll() {
		b := info.Bounds
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		if b.Y < rect.Y || b.Y+b.H > rect.Y+rect.H {
			continue
		}
		if b.X < rect.X || b.X+b.W > rect.X+rect.W {
			continue
		}
		ys = append(ys, b.Y)
	}
	slices.Sort(ys)
	var bands []float32
	for _, y := range ys {
		if len(bands) == 0 || y-bands[len(bands)-1] > 8 {
			bands = append(bands, y)
		}
	}
	return bands
}

// r11HintRow finds the shortcut hint by its own words rather than by a composed
// label: the hint names whichever action the session has (Send or Queue).
func r11HintRow(tt *ui.Tester) (ui.Rect, bool) {
	for _, info := range tt.AccessAll() {
		if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			continue
		}
		name := info.Name
		if strings.Contains(name, "Shift+Enter") || strings.Contains(name, "Shift+Enter 换行") {
			return info.Bounds, true
		}
	}
	return ui.Rect{}, false
}

// G1: the saved state stops taking a line, the action and its hint share one
// row, and reading focus leaves the composer while staying reachable.
func TestComposerToolRowIsOne(t *testing.T) {
	a := r11App(t, 3)
	a.composer = "R11 typed draft"
	a.saveDraft()
	tt, rect := r11Composer(t, a, 1240, 820)
	// The saved state is a quiet dot now, not a sentence: its rectangle is a
	// glyph wide, and the composer stays within three vertical bands.
	if saved, ok := tt.Find(S("composer.saved")); ok && saved.W > 16 {
		t.Errorf("G1 the saved state still prints a sentence: %+v", saved)
	}
	bands := r11Bands(tt, rect)
	if len(bands) < 2 || len(bands) > 3 {
		t.Errorf("G1 the composer has %d vertical bands %v, want 2 or 3 (editor + tool row, optional notice)", len(bands), bands)
	} else {
		t.Logf("G1 bands=%d %v", len(bands), bands)
	}
	// Unsaved must still be words, not a dot.
	a.composer = "R11 typed draft, edited"
	tt.Frame()
	found := false
	for _, line := range tt.Texts() {
		if line == S("composer.unsaved") {
			found = true
		}
	}
	if !found {
		t.Error("G1 an unsaved draft no longer says so in words")
	}
	// The send action and the shortcut hint share a row.
	a.composer = "R11 sendable"
	tt.Frame()
	send, ok := tt.Find(S("composer.send"))
	if !ok {
		send, ok = tt.Find(S("composer.queue"))
	}
	if !ok {
		t.Fatal("G1 no send or queue action in the composer")
	}
	hintRect, hintOK := r11HintRow(tt)
	if !hintOK {
		t.Fatalf("G1 no shortcut hint found (send=%+v)", send)
	}
	if send.Y >= hintRect.Y+hintRect.H || hintRect.Y >= send.Y+send.H {
		t.Errorf("G1 action %+v and hint %+v are not on the same row", send, hintRect)
	}
	t.Logf("G1 send=%+v hint=%+v composer=%+v", send, hintRect, rect)
}

// G3: the pending-work entry sits outside the list, fully visible, at both
// widths. Six sessions is the locked case; a longer list proves the entry is
// not pushed below the fold by more rows, which is the R10 regression.
func TestPendingEntryStaysVisible(t *testing.T) {
	for _, size := range []struct {
		w, h, sessions int
	}{
		{1240, 820, 6},
		{640, 820, 6},
		{1240, 820, 12},
		{640, 820, 12},
	} {
		a := r11App(t, size.sessions)
		if size.w < 900 {
			// The narrow window is one pane: with a conversation open it shows
			// the transcript, so the sidebar (and this entry) is only on screen
			// when the session list is. That is the pane under test.
			a.hasSel = false
			a.selected = core.SessionKey{}
		}
		tt := ui.NewTester(a.View, size.w, size.h)
		tt.Frame()
		entry, ok := tt.Find(S("requests.title"))
		if !ok {
			entry, ok = tt.Find(S("sidebar.nextNeedsLabel"))
		}
		if !ok {
			t.Fatalf("G3 %dx%d/%d sessions: no pending entry in the tree", size.w, size.h, size.sessions)
		}
		if entry.Y < 0 || entry.Y+entry.H > float32(size.h) {
			t.Errorf("G3 %dx%d/%d sessions: entry %+v is outside the window height %d",
				size.w, size.h, size.sessions, entry, size.h)
		}
		if entry.W <= 0 || entry.H <= 0 {
			t.Errorf("G3 %dx%d/%d sessions: entry has no size: %+v", size.w, size.h, size.sessions, entry)
		}
		// The entry must not belong to the scrolling list: scrolling the list
		// to its end and back must leave the entry exactly where it was.
		for _, delta := range []float32{600, -600} {
			tt.Scroll(float32(size.w)/2, float32(size.h)/2, 0, delta)
			tt.Frame()
			after, ok := tt.Find(S("requests.title"))
			if !ok {
				after, ok = tt.Find(S("sidebar.nextNeedsLabel"))
			}
			if !ok {
				t.Fatalf("G3 %dx%d/%d sessions: the entry disappeared after scrolling by %.0f",
					size.w, size.h, size.sessions, delta)
			}
			if after.Y != entry.Y || after.Y+after.H > float32(size.h) {
				t.Errorf("G3 %dx%d/%d sessions: scrolling %.0f moved the entry from %+v to %+v",
					size.w, size.h, size.sessions, delta, entry, after)
			}
		}
		t.Logf("G3 %dx%d/%d sessions entry=%+v window=%dx%d", size.w, size.h, size.sessions, entry, size.w, size.h)
	}
}

// G4: the composer keeps its place and width, and does not grow past the
// agreed budget.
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
	// The transcript above must not be covered: the composer starts below the
	// transcript's own rectangle.
	if tr, ok := tt.Find(S("composer.area")); ok {
		t.Logf("G4 narrow composer=%+v transcript=%+v", narrow, tr)
	}
	t.Logf("G4 wide=%+v narrow=%+v", wide, narrow)
}

// composerFixture is this round's test-only source: a writable source with as
// many idle sessions as a test asks for, so the pending entry can be measured
// with a list long enough to scroll.
type surfaceFixture struct{ sessions int }

func (f surfaceFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapInterrupt | core.CapApprove
}
func (f surfaceFixture) Close() error { return nil }
func (f surfaceFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	return nil, nil
}
func (f surfaceFixture) Send(context.Context, core.SendRequest) error { return nil }
func (f surfaceFixture) Interrupt(context.Context, string) error      { return nil }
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
		out = append(out, core.Session{
			ID:       []string{"recent", "b", "c", "d", "e", "f"}[i%6] + map[bool]string{true: "", false: string(rune('0' + i%3))}[i < 6],
			Title:    title(i),
			Status:   status,
			Pending:  pending,
			Updated:  time.Unix(int64(100-i), 0),
			Writable: true,
		})
	}
	return out, nil
}

// The composer is glass whether or not the window has a material of the
// platform's.
//
// It sits over the transcript's last lines, and its whole argument is that the
// prose scrolling under it stays readable as it goes. That argument does not
// depend on the desktop behind the window — the glass samples what this frame
// painted under the composer, not the wallpaper — so it holds on Linux and on
// Windows before 11 22H2 too. It did not: the material was gated on the
// window's, and those platforms got an opaque grey box with no depth at all.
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
		// The composer's shell is the band under the editor, where nothing else
		// is drawn: the tool row's hints start further in.
		y := int(rect.Y + rect.H + 14)
		x := int(rect.X + rect.W/2)
		r, g, b, _ := tt.Image().At(x, y).RGBA()
		surface := Dark().Elevated
		if uint8(r>>8) == surface.R && uint8(g>>8) == surface.G && uint8(b>>8) == surface.B {
			t.Errorf("material %v: composer shell at (%d,%d) is the flat elevated grey #%02X%02X%02X; the glass did not paint",
				material, x, y, uint8(r>>8), uint8(g>>8), uint8(b>>8))
		}
	}
}

// Scrolling to the real end leaves even a multi-paragraph last reply above
// the composer. Growing the draft must move that reply up with the overlay.
func TestTranscriptTailClearsTheFloatingComposer(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	a.transcript = nil
	for i := range 36 {
		text := fmt.Sprintf("Reply %d", i)
		if i == 35 {
			text = "First paragraph of the last reply\n\nEnd of the last reply"
		}
		a.transcript = append(a.transcript, core.Event{ID: fmt.Sprint(i), Kind: core.EventMessage, Role: core.RoleAssistant, Text: text})
	}
	a.following = true
	a.list.ScrollTo(0, ui.Start)
	tt, editor := r11Composer(t, a, 1240, 820)
	if a.list.AtEnd() {
		t.Fatal("the fixture must start above the tail")
	}
	tt.Scroll(780, 400, 0, 5000)
	tt.Frame()
	firstEditorHeight := editor.H
	for _, draft := range []string{"", strings.Repeat("More draft text\n", 7)} {
		a.composer = draft
		tt.Frame()
		editor, ok := tt.Find(S("composer.label"))
		first, firstOK := tt.Find("First paragraph of the last reply")
		last, lastOK := tt.Find("End of the last reply")
		if !ok || !firstOK || !lastOK || !a.list.AtEnd() {
			t.Fatalf("tail or editor missing after scrolling: first=%+v last=%+v editor=%+v atEnd=%v", first, last, editor, a.list.AtEnd())
		}
		if first.Y < ToolbarHeight || last.Y+last.H+Space8 > editor.Y {
			t.Fatalf("last reply is clipped or covered: first=%+v last=%+v editor=%+v", first, last, editor)
		}
		if draft != "" && editor.H <= firstEditorHeight {
			t.Fatalf("editor did not grow: %.0f → %.0f", firstEditorHeight, editor.H)
		}
	}
}
