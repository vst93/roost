package app

import (
	"fmt"
	"slices"
	"testing"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

// A pane the saved order does not know yet keeps the place the runtime gives it,
// after the pane the runtime puts just before it.
func TestLocalOrderPlacesNewPanesByRuntimePosition(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "one", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "two", 2, "w1", "Roost", "w1:t2", false),
		groupedPane("w1:p3", "three", 3, "w1", "Roost", "w1:t3", false),
	}
	a, _, _ := dragApp(t, sessions, groupNone)
	a.settings.Update(func(s *store.Settings) {
		s.HerdrOrder = []string{
			herdrOrderKey(core.SessionKey{Source: "herdr", ID: "w1:p3"}),
			herdrOrderKey(core.SessionKey{Source: "herdr", ID: "w1:p1"}),
		}
	})
	a.rev.Set(a.rev.Peek() + 1)
	rows := sidebarSessionRows(a.herdrItems(a.orderedRows(a.filteredGroups())))
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.Session.ID)
	}
	if len(ids) != 3 || ids[0] != "w1:p3" || ids[1] != "w1:p1" || ids[2] != "w1:p2" {
		t.Fatalf("order = %v, want [w1:p3 w1:p1 w1:p2]", ids)
	}
}

// Panes of one runtime tab carry the same-screen mark, whoever they are and
// whichever group the view puts them in; a pane alone on its tab carries none.
func TestSameScreenMarksSplitPanes(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "agent", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "shell", 2, "w1", "Roost", "w1:t1", true),
		groupedPane("w1:p3", "solo", 3, "w1", "Roost", "w1:t2", false),
	}
	for _, grouping := range []int{groupNone, groupPaneType, groupWorkspace} {
		a, tt, _ := dragApp(t, sessions, grouping)
		tt.Frame()
		seen := map[string]bool{}
		for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
			switch row.Session.ID {
			case "w1:p1", "w1:p2":
				if row.ScreenSize != 2 {
					t.Fatalf("grouping %d: %s has ScreenSize %d, want 2", grouping, row.Session.ID, row.ScreenSize)
				}
				if seen[row.Session.ID] {
					t.Fatalf("grouping %d: %s appeared twice", grouping, row.Session.ID)
				}
				seen[row.Session.ID] = true
			case "w1:p3":
				if row.ScreenSize > 1 {
					t.Fatalf("grouping %d: solo pane has ScreenSize %d", grouping, row.ScreenSize)
				}
			}
		}
		if !seen["w1:p1"] || !seen["w1:p2"] {
			t.Fatalf("grouping %d: split panes missing from the list", grouping)
		}
		parts := map[string]int{}
		for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
			if row.ScreenSize == 2 {
				parts[row.Session.ID] = row.ScreenPart
			}
		}
		if parts["w1:p1"] == parts["w1:p2"] || parts["w1:p1"] < 1 || parts["w1:p2"] < 1 {
			t.Fatalf("grouping %d: parts = %v, want distinct 1 and 2", grouping, parts)
		}
	}
}

// The same-screen mark draws a rail and a part count on the row, and is
// accessible under its own label.
func TestSameScreenMarkShownOnTheRow(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "agent", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "shell", 2, "w1", "Roost", "w1:t1", true),
	}
	a, tt, _ := dragApp(t, sessions, groupNone)
	tt.Frame()
	tt.Frame()
	found := 0
	for _, id := range []string{"w1:p1", "w1:p2"} {
		if _, ok := a.sidebarRows[core.SessionKey{Source: "herdr", ID: id}]; !ok {
			t.Fatalf("no row element for %s", id)
		}
	}
	for _, text := range tt.Texts() {
		if text == "1/2" || text == "2/2" {
			found++
		}
	}
	if found < 2 {
		t.Errorf("row marks = %v, want both parts shown", tt.Texts())
	}
}

// Separate tabs created in one workspace are not a split screen: herdr gives
// each tab its own tab id, so only panes sharing one tab carry the rail.
func TestSameWorkspaceTabsCarryNoSameScreenRail(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "tab one", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "tab two", 2, "w1", "Roost", "w1:t2", true),
	}
	for _, grouping := range []int{groupNone, groupWorkspace, groupPaneType} {
		a, tt, _ := dragApp(t, sessions, grouping)
		tt.Frame()
		for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
			if row.ScreenSize > 1 {
				t.Fatalf("grouping %d: tab pane %s got ScreenSize %d", grouping, row.Session.ID, row.ScreenSize)
			}
		}
		for _, text := range tt.Texts() {
			if text == S("sidebar.sameScreen") {
				t.Fatalf("grouping %d: a tab pane drew the same-screen rail: %v", grouping, tt.Texts())
			}
		}
	}
}

// In one workspace a split tab and a plain tab share the heading, but only the
// split tab's panes get the rail and part count.
func TestSplitTabAndPlainTabInOneWorkspaceDifferByTheRail(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "split one", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "split two", 2, "w1", "Roost", "w1:t1", true),
		groupedPane("w1:p3", "other tab", 3, "w1", "Roost", "w1:t2", false),
	}
	a, tt, _ := dragApp(t, sessions, groupWorkspace)
	tt.Frame()
	rails := 0
	for _, text := range tt.Texts() {
		if text == S("sidebar.sameScreen") {
			rails++
		}
	}
	if rails != 2 {
		t.Fatalf("same-screen rails = %d, want 2 (only the split tab's panes): %v", rails, tt.Texts())
	}
	rows := sidebarSessionRows(a.sidebarFeed.Get())
	marked := map[string]int{}
	for _, row := range rows {
		marked[row.Session.ID] = row.ScreenSize
	}
	if marked["w1:p1"] != 2 || marked["w1:p2"] != 2 || marked["w1:p3"] != 0 {
		t.Fatalf("screen marks = %v, want split panes marked and the plain tab unmarked", marked)
	}
}

// Two split screens stacked together are separate runs: each screen's connector
// starts and ends on its own panes and cannot merge with the next screen's rail.
func TestAdjacentSplitScreensAreSeparateRuns(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "first one", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "first two", 1, "w1", "Roost", "w1:t1", true),
		groupedPane("w1:p3", "second one", 2, "w1", "Roost", "w1:t2", false),
		groupedPane("w1:p4", "second two", 2, "w1", "Roost", "w1:t2", true),
	}
	for _, grouping := range []int{groupNone, groupWorkspace} {
		a, tt, _ := dragApp(t, sessions, grouping)
		tt.Frame()
		runs := map[string][2]int{}
		tones := map[string]int{}
		for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
			runs[row.Session.ID] = [2]int{row.ScreenRunPart, row.ScreenRunSize}
			tones[row.Session.ID] = row.ScreenTone
		}
		if runs["w1:p1"] != [2]int{1, 2} || runs["w1:p2"] != [2]int{2, 2} {
			t.Fatalf("grouping %d: first screen runs = %v, want parts 1/2 then 2/2", grouping, runs)
		}
		if runs["w1:p3"] != [2]int{1, 2} || runs["w1:p4"] != [2]int{2, 2} {
			t.Fatalf("grouping %d: second screen runs = %v, want its own parts 1/2 then 2/2", grouping, runs)
		}
		if tones["w1:p1"] != tones["w1:p2"] || tones["w1:p3"] != tones["w1:p4"] || tones["w1:p1"] == tones["w1:p3"] {
			t.Fatalf("grouping %d: screen tones = %v, want one tone per split screen", grouping, tones)
		}
	}
}

// When grouping by kind moves one pane of a split screen into Agents and its
// sibling into Shells, each becomes a one-pane run of a two-pane screen and
// keeps the same tone so the left rail matches across the heading.
func TestSplitScreenAcrossKindGroupsMarksSeparateRuns(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "agent pane", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "shell pane", 1, "w1", "Roost", "w1:t1", true),
	}
	a, tt, _ := dragApp(t, sessions, groupPaneType)
	tt.Frame()
	rows := sidebarSessionRows(a.sidebarFeed.Get())
	tones := map[string]int{}
	for _, row := range rows {
		if row.ScreenSize != 2 || row.ScreenRunSize != 1 || row.ScreenRunPart != 1 {
			t.Fatalf("%s screen = size %d run %d/%d, want separated 1/1 of 2",
				row.Session.ID, row.ScreenSize, row.ScreenRunPart, row.ScreenRunSize)
		}
		tones[row.Session.ID] = row.ScreenTone
	}
	if tones["w1:p1"] != tones["w1:p2"] {
		t.Fatalf("separated panes tones = %v, want the same tone across groups", tones)
	}
	for _, want := range []string{
		fmt.Sprintf(S("sidebar.sameScreenSeparatedPart"), 1, 2),
		fmt.Sprintf(S("sidebar.sameScreenSeparatedPart"), 2, 2),
	} {
		if !tt.HasText(want) {
			t.Fatalf("separated split panes lost their colour-matched label %q: %v", want, tt.Texts())
		}
	}
}

// Grouped by pane kind, the headings keep their fixed default order when a new
// terminal or agent changes which kind owns the first row. Only a manual
// heading drag changes that order.
func TestPaneTypeGroupOrderIsStableAsPanesArrive(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:s1", "shell", 1, "w1", "Roost", "w1:t1", true),
		groupedPane("w1:a1", "agent", 2, "w1", "Roost", "w1:t2", false),
	}
	withEarlierShell := append([]core.Session{
		groupedPane("w0:s0", "new shell", 0, "w0", "Earlier", "w0:t0", true),
	}, sessions...)
	titles := func(list []core.Session) []string {
		a, tt, _ := dragApp(t, list, groupPaneType)
		tt.Frame()
		var out []string
		for _, it := range a.sidebarItems() {
			if it.header {
				out = append(out, it.group.Title)
			}
		}
		return out
	}
	want := []string{S("sidebar.agents"), S("sidebar.shells")}
	if got := titles(sessions); !slices.Equal(got, want) {
		t.Fatalf("kind headings = %v, want %v", got, want)
	}
	if got := titles(withEarlierShell); !slices.Equal(got, want) {
		t.Fatalf("kind headings after a terminal arrived = %v, want %v", got, want)
	}
}
