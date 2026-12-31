package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

func disclosureFixtureEvents() []core.Event {
	var evs []core.Event
	for i := 1; i <= 6; i++ {
		evs = append(evs, core.Event{ID: fmt.Sprint(i), Kind: core.EventMessage, Role: core.RoleUser, Text: fmt.Sprintf("Question %d", i)})
		if i == 3 {
			evs = append(evs,
				core.Event{ID: "t1", Kind: core.EventTool, Role: core.RoleTool, Tool: "Read", Title: "first", Text: strings.Repeat("first output line\n", 18)},
				core.Event{ID: "t2", Kind: core.EventTool, Role: core.RoleTool, Tool: "Grep", Title: "second", Text: strings.Repeat("second output line\n", 18)},
				core.Event{ID: "t3", Kind: core.EventTool, Role: core.RoleTool, Tool: "Edit", Title: "third", Text: strings.Repeat("third output line\n", 18)},
			)
		}
		evs = append(evs, core.Event{ID: fmt.Sprintf("r%d", i), Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat(fmt.Sprintf("Reply %d paragraph.\n\n", i), 7)})
	}
	return evs
}

func disclosureTestApp(t *testing.T, phone bool, events []core.Event, setup func(*App)) (*App, *ui.Tester, float32) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	if phone {
		a.platform = "ios"
	}
	a.hasSel.Set(true)
	a.selected.Set(core.SessionKey{Source: "demo", ID: "s1"})
	if setup != nil {
		setup(a)
	}
	a.transcript.Set(events)
	a.following.Set(false)
	w := float32(1240)
	if phone {
		w = 390
	}
	tt := ui.NewTester(a.View, w, 760)
	tt.Frame()
	tt.Frame()
	return a, tt, w
}

// Locating a match inside a folded tool run or unified thinking block opens
// it and lands on the matched event itself, not on where the collapsed group
// used to be. Both desktop and phone use the same virtual transcript.
func TestLocateInsideFoldedDisclosureRevealsTheTarget(t *testing.T) {
	for _, phone := range []bool{false, true} {
		name := "desktop"
		if phone {
			name = "phone"
		}
		t.Run(name+"/tool-run", func(t *testing.T) {
			evs := disclosureFixtureEvents()
			a, tt, w := disclosureTestApp(t, phone, evs, nil)
			a.list.ScrollTo(0, style.Start)
			tt.Frame()
			tt.Frame()
			targetIndex := -1
			for i, e := range evs {
				if e.ID == "t2" {
					targetIndex = i
					break
				}
			}
			a.locateHistoryRow(targetIndex)
			for range 4 {
				tt.Frame()
			}
			if !a.folded["group:t1"] || !a.folded["t2"] {
				t.Fatalf("locate did not open the tool run and target: %v", a.folded)
			}
			target := evs[targetIndex]
			button, ok := tt.AccessByRole(ui.RoleButton, view.EventHeading(target))
			if !ok || button.Bounds.H <= 0 {
				t.Fatalf("target tool row missing or unlaid: %+v ok=%v", button.Bounds, ok)
			}
			if button.Bounds.Y < Space8 || button.Bounds.Y+button.Bounds.H > 760 {
				t.Fatalf("target tool row at %+v, want it below the header and inside the %g-wide window", button.Bounds, w)
			}
		})
		t.Run(name+"/unified-thinking", func(t *testing.T) {
			evs := []core.Event{
				{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "Question"},
				{ID: "h1", Kind: core.EventThinking, Role: core.RoleAssistant, Text: "first thought\n" + strings.Repeat("more first thought\n", 20)},
				{ID: "h2", Kind: core.EventThinking, Role: core.RoleAssistant, Text: "second thought target\n" + strings.Repeat("more second thought\n", 20)},
				{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat("Answer paragraph.\n\n", 15)},
			}
			a, tt, _ := disclosureTestApp(t, phone, evs, func(a *App) {
				a.setSettings(func(st *store.Settings) { st.ThinkingDisplay = "unified" })
			})
			a.list.ScrollTo(0, style.Start)
			tt.Frame()
			tt.Frame()
			a.locateHistoryRow(2)
			for range 4 {
				tt.Frame()
			}
			if !a.folded["think:h1"] {
				t.Fatalf("locate did not open the unified thinking block: %v", a.folded)
			}
			var rect ui.Rect
			found := false
			for _, info := range tt.AccessAll() {
				if info.Role == ui.RoleText && strings.Contains(info.Name, "second thought target") && !strings.Contains(info.Name, "first thought") && info.Bounds.H > 0 {
					rect, found = info.Bounds, true
					break
				}
			}
			if !found || rect.Y < Space8 || rect.Y+rect.H > 760 {
				t.Fatalf("second thinking block at %+v found=%v, want it revealed below the header: %v", rect, found, tt.Texts())
			}
		})
	}
}

// Long expanded thinking or tool blocks end in a small collapse control, so
// the reader can fold the block from the bottom without scrolling back up.
func TestExpandedDisclosuresOfferBottomCollapse(t *testing.T) {
	for _, phone := range []bool{false, true} {
		name := "desktop"
		if phone {
			name = "phone"
		}
		t.Run(name+"/tool-run", func(t *testing.T) {
			var evs []core.Event
			evs = append(evs, core.Event{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "Question"})
			for i := 0; i < 16; i++ {
				evs = append(evs, core.Event{ID: fmt.Sprintf("t%d", i), Kind: core.EventTool, Role: core.RoleTool, Tool: "Read", Title: fmt.Sprintf("file %d", i), Text: "line"})
			}
			evs = append(evs, core.Event{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat("After the tool run.\n\n", 12)})
			a, tt, _ := disclosureTestApp(t, phone, evs, func(a *App) {
				a.folded = map[string]bool{"group:t0": true}
			})
			row := a.transcriptItemIndex(1)
			a.list.ScrollTo(row, style.Start)
			tt.Frame()
			tt.Frame()
			for step := 0; step < 30; step++ {
				if b, ok := tt.AccessNamed(S("event.collapse")); ok && b.Bounds.H > 0 && b.Bounds.Y > 100 && b.Bounds.Y+b.Bounds.H < 500 {
					break
				}
				a.list.ScrollBy(80)
				tt.Frame()
				tt.Frame()
			}
			if b, ok := tt.AccessNamed(S("event.collapse")); !ok || b.Bounds.H <= 0 || b.Bounds.Y <= 100 || b.Bounds.Y+b.Bounds.H >= 500 {
				t.Fatalf("bottom collapse control is not clear of the header and composer at the end of the run: %+v ok=%v", b.Bounds, ok)
			}
			if err := tt.Click(S("event.collapse")); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				tt.Frame()
			}
			if a.folded["group:t0"] {
				t.Fatal("bottom collapse did not fold the tool run")
			}
			_, _, label := toolGroupSummary(evs[1:17])
			header, ok := tt.AccessByRole(ui.RoleButton, label)
			if !ok || header.Bounds.H <= 0 || header.Bounds.Y < 0 || header.Bounds.Y+header.Bounds.H > 760 {
				t.Fatalf("collapsed tool run header at %+v ok=%v, want it brought back on screen", header.Bounds, ok)
			}
		})
		t.Run(name+"/unified-thinking", func(t *testing.T) {
			evs := []core.Event{
				{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "Question"},
				{ID: "h1", Kind: core.EventThinking, Role: core.RoleAssistant, Text: strings.Repeat("long thought line\n", 30)},
				{ID: "h2", Kind: core.EventThinking, Role: core.RoleAssistant, Text: strings.Repeat("another thought line\n", 30)},
				{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat("Answer paragraph.\n\n", 12)},
			}
			a, tt, _ := disclosureTestApp(t, phone, evs, func(a *App) {
				a.setSettings(func(st *store.Settings) { st.ThinkingDisplay = "unified" })
				a.folded = map[string]bool{"think:h1": true}
			})
			tt.Frame()
			if len(a.transcriptFeed.Peek()) == 0 {
				t.Fatal("fixture has no rows")
			}
			row := a.transcriptItemIndex(1)
			a.list.ScrollTo(row, style.Start)
			tt.Frame()
			tt.Frame()
			for step := 0; step < 30; step++ {
				if b, ok := tt.AccessNamed(S("event.collapse")); ok && b.Bounds.H > 0 && b.Bounds.Y > 100 && b.Bounds.Y+b.Bounds.H < 500 {
					break
				}
				a.list.ScrollBy(80)
				tt.Frame()
				tt.Frame()
			}
			if b, ok := tt.AccessNamed(S("event.collapse")); !ok || b.Bounds.H <= 0 || b.Bounds.Y <= 100 || b.Bounds.Y+b.Bounds.H >= 500 {
				t.Fatalf("bottom collapse control is not clear of the header and composer at the end of the thinking block: %+v ok=%v", b.Bounds, ok)
			}
			if err := tt.Click(S("event.collapse")); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				tt.Frame()
			}
			if a.folded["think:h1"] {
				t.Fatal("bottom collapse did not fold the thinking block")
			}
			header, ok := tt.AccessByRole(ui.RoleButton, S("event.thinking")+" · 2")
			if !ok || header.Bounds.H <= 0 || header.Bounds.Y < 0 || header.Bounds.Y+header.Bounds.H > 760 {
				t.Fatalf("collapsed thinking header at %+v ok=%v, want it brought back on screen", header.Bounds, ok)
			}
		})
		t.Run(name+"/single-tool", func(t *testing.T) {
			evs := []core.Event{
				{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "Question"},
				{ID: "t1", Kind: core.EventTool, Role: core.RoleTool, Tool: "Read", Title: "file", Text: strings.Repeat("output line\n", 18)},
				{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat("Answer paragraph.\n\n", 12)},
			}
			a, tt, _ := disclosureTestApp(t, phone, evs, func(a *App) {
				a.folded = map[string]bool{"t1": true}
			})
			tt.Frame()
			if _, ok := tt.AccessNamed(S("event.collapse")); !ok {
				t.Fatal("an expanded single tool has no bottom collapse control")
			}
			for step := 0; step < 30; step++ {
				if b, ok := tt.AccessNamed(S("event.collapse")); ok && b.Bounds.H > 0 && b.Bounds.Y > 100 && b.Bounds.Y+b.Bounds.H < 500 {
					break
				}
				a.list.ScrollBy(80)
				tt.Frame()
				tt.Frame()
			}
			if err := tt.Click(S("event.collapse")); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				tt.Frame()
			}
			if a.folded["t1"] {
				t.Fatal("bottom collapse did not fold the single tool")
			}
			if tt.HasText(strings.Repeat("output line\n", 18)) {
				t.Fatal("folded single tool kept its output on screen")
			}
		})
	}
}
