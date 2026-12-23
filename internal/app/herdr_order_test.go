package app

import (
	"fmt"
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
		for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
			runs[row.Session.ID] = [2]int{row.ScreenRunPart, row.ScreenRunSize}
		}
		if runs["w1:p1"] != [2]int{1, 2} || runs["w1:p2"] != [2]int{2, 2} {
			t.Fatalf("grouping %d: first screen runs = %v, want parts 1/2 then 2/2", grouping, runs)
		}
		if runs["w1:p3"] != [2]int{1, 2} || runs["w1:p4"] != [2]int{2, 2} {
			t.Fatalf("grouping %d: second screen runs = %v, want its own parts 1/2 then 2/2", grouping, runs)
		}
	}
}

// When grouping by kind moves one pane of a split screen into Agents and its
// sibling into Shells, each becomes a one-pane run of a two-pane screen and
// names the other pane with its direction instead of drawing a dangling line.
func TestSplitScreenAcrossKindGroupsMarksSeparateRuns(t *testing.T) {
	sessions := []core.Session{
		groupedPane("w1:p1", "agent pane", 1, "w1", "Roost", "w1:t1", false),
		groupedPane("w1:p2", "shell pane", 1, "w1", "Roost", "w1:t1", true),
	}
	a, tt, _ := dragApp(t, sessions, groupPaneType)
	tt.Frame()
	for _, row := range sidebarSessionRows(a.sidebarFeed.Get()) {
		if row.ScreenSize != 2 || row.ScreenRunSize != 1 || row.ScreenRunPart != 1 {
			t.Fatalf("%s screen = size %d run %d/%d, want separated 1/1 of 2",
				row.Session.ID, row.ScreenSize, row.ScreenRunPart, row.ScreenRunSize)
		}
		switch row.Session.ID {
		case "w1:p1":
			if len(row.ScreenPeers) != 1 || row.ScreenPeers[0] != "shell pane" || row.ScreenPeerDir != 1 {
				t.Fatalf("agent pane peers = %v dir %d, want [shell pane] below", row.ScreenPeers, row.ScreenPeerDir)
			}
		case "w1:p2":
			if len(row.ScreenPeers) != 1 || row.ScreenPeers[0] != "agent pane" || row.ScreenPeerDir != -1 {
				t.Fatalf("shell pane peers = %v dir %d, want [agent pane] above", row.ScreenPeers, row.ScreenPeerDir)
			}
		}
	}
	wantAgent := fmt.Sprintf(S("sidebar.sameScreenWithPart"), 1, 2, "shell pane")
	wantShell := fmt.Sprintf(S("sidebar.sameScreenWithPart"), 2, 2, "agent pane")
	if !tt.HasText(wantAgent) || !tt.HasText(wantShell) {
		t.Fatalf("separated panes did not name their peers (%q / %q): %v", wantAgent, wantShell, tt.Texts())
	}
}
