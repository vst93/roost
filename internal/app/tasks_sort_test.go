package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

func taskSortFixture(base time.Time) []tasks.Task {
	return []tasks.Task{
		{ID: "tk_a", SpaceID: "sp1", Number: 10, Title: "Alpha", State: tasks.StateBacklog, StageRank: 1, Priority: 1,
			CreatedAt: base.Add(1 * time.Hour), UpdatedAt: base.Add(4 * time.Hour)},
		{ID: "tk_b", SpaceID: "sp1", Number: 2, Title: "Beta", State: tasks.StateDone, StageRank: 2, Priority: 3,
			CreatedAt: base.Add(2 * time.Hour), UpdatedAt: base.Add(1 * time.Hour)},
		{ID: "tk_c", SpaceID: "sp1", Number: 5, Title: "Gamma", State: tasks.StateRunning, StageRank: 3, Priority: 2,
			CreatedAt: base.Add(3 * time.Hour), UpdatedAt: base.Add(2 * time.Hour)},
		{ID: "tk_d", SpaceID: "sp1", Number: 1, Title: "Delta", State: tasks.StateQueued, Position: 1, StageRank: 4,
			CreatedAt: base.Add(4 * time.Hour), UpdatedAt: base.Add(3 * time.Hour)},
	}
}

func taskSortIDs(list []tasks.Task) string {
	out := ""
	for _, tk := range list {
		if out != "" {
			out += ","
		}
		out += tk.ID
	}
	return out
}

// Sorting by ID, created time, updated time and priority follows the chosen
// dimension and direction; the default keeps queue/stage order.
func TestTaskSortOrdersCards(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	base := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	a.tasks = &tasksOverview{open: true, list: taskSortFixture(base)}

	cases := []struct {
		key, dir string
		want     string
	}{
		{taskSortDefault, "desc", "tk_d,tk_a,tk_b,tk_c"},
		{taskSortID, "asc", "tk_d,tk_b,tk_c,tk_a"},
		{taskSortID, "desc", "tk_a,tk_c,tk_b,tk_d"},
		{taskSortCreated, "asc", "tk_a,tk_b,tk_c,tk_d"},
		{taskSortCreated, "desc", "tk_d,tk_c,tk_b,tk_a"},
		{taskSortUpdated, "asc", "tk_b,tk_c,tk_d,tk_a"},
		{taskSortUpdated, "desc", "tk_a,tk_d,tk_c,tk_b"},
		{taskSortPriority, "desc", "tk_b,tk_c,tk_a,tk_d"},
		{taskSortPriority, "asc", "tk_d,tk_a,tk_c,tk_b"},
	}
	for _, tc := range cases {
		a.setSettings(func(st *store.Settings) {
			st.TasksSort = tc.key
			st.TasksSortDir = tc.dir
		})
		if got := taskSortIDs(a.filteredTasks(a.tasks)); got != tc.want {
			t.Errorf("sort %q %s = %s, want %s", tc.key, tc.dir, got, tc.want)
		}
	}
}

// Selecting a time sort from the task menu persists it and shows the relevant
// timestamp compactly on the cards; a direction change reverses the cards.
func TestTaskSortMenuAndTimeMarks(t *testing.T) {
	now := time.Now()
	list := []tasks.Task{
		{ID: "tk_a", SpaceID: "sp1", Number: 10, Title: "Alpha", State: tasks.StateBacklog, Revision: 1,
			CreatedAt: now.Add(-3 * time.Hour), UpdatedAt: now.Add(-1 * time.Hour)},
		{ID: "tk_b", SpaceID: "sp1", Number: 2, Title: "Beta", State: tasks.StateBacklog, Revision: 1,
			CreatedAt: now.Add(-1 * time.Hour), UpdatedAt: now.Add(-3 * time.Hour)},
	}
	svc, _, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 2 })

	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if err := tt.Click(S("tasks.sort.menu")); err != nil {
		t.Fatalf("open sort menu: %v", err)
	}
	tt.Frame()
	if !tt.HasText(S("tasks.sort.created")) || !tt.HasText(S("tasks.sort.asc")) || !tt.HasText(S("tasks.sort.desc")) {
		t.Fatalf("sort menu missing choices; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.sort.created")); err != nil {
		t.Fatalf("choose created sort: %v", err)
	}
	tt.Frame()
	st := a.settings.Get()
	if st.TasksSort != taskSortCreated || st.TasksSortDir != "desc" {
		t.Fatalf("saved sort = %q/%q, want created/desc", st.TasksSort, st.TasksSortDir)
	}
	mark, _ := taskCardTimeMark(list[0], taskSortCreated)
	if mark == "" || !hasTextContaining(tt.Texts(), S("tasks.card.created")) {
		t.Fatalf("created mark missing on cards; want %q texts=%q", mark, tt.Texts())
	}
	if hasTextContaining(tt.Texts(), S("tasks.card.updated")) {
		t.Fatalf("updated mark shown while sorting by created; texts=%q", tt.Texts())
	}
	// Newest created (Beta, -1h) is on the list flat and above older Alpha.
	beta, okB := tt.Find("#2 Beta")
	alpha, okA := tt.Find("#10 Alpha")
	if !okA || !okB || beta.Y >= alpha.Y {
		t.Fatalf("created desc order wrong: beta=%+v/%v alpha=%+v/%v", beta, okB, alpha, okA)
	}

	if err := tt.Click(S("tasks.sort.menu")); err != nil {
		t.Fatalf("reopen sort menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("tasks.sort.updated")); err != nil {
		t.Fatalf("choose updated sort: %v", err)
	}
	tt.Frame()
	if !hasTextContaining(tt.Texts(), S("tasks.card.updated")) {
		t.Fatalf("updated mark missing while sorting by updated; texts=%q", tt.Texts())
	}
	if err := tt.Click(S("tasks.sort.menu")); err != nil {
		t.Fatalf("reopen sort menu for direction: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("tasks.sort.asc")); err != nil {
		t.Fatalf("choose ascending: %v", err)
	}
	tt.Frame()
	if st := a.settings.Get(); st.TasksSort != taskSortUpdated || st.TasksSortDir != "asc" {
		t.Fatalf("saved sort = %q/%q, want updated/asc", st.TasksSort, st.TasksSortDir)
	}
}

func hasTextContaining(texts []string, want string) bool {
	for _, text := range texts {
		for i := 0; i+len(want) <= len(text); i++ {
			if text[i:i+len(want)] == want {
				return true
			}
		}
	}
	return false
}

// On a phone the sort key sits beside search, opens the same choices and
// appends the active time mark to the card's single meta line.
func TestPhoneTaskSortAndTimeMark(t *testing.T) {
	now := time.Now()
	list := []tasks.Task{
		{ID: "tk_a", SpaceID: "sp1", Number: 1, Title: "Alpha", State: tasks.StateBacklog, Revision: 1,
			CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-1 * time.Hour)},
	}
	svc, _, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.platform = "ios"
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 })

	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("tasks.sort.menu")); err != nil {
		t.Fatalf("open phone sort menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(S("tasks.sort.updated")); err != nil {
		t.Fatalf("choose phone updated sort: %v", err)
	}
	tt.Frame()
	if st := a.settings.Get(); st.TasksSort != taskSortUpdated || st.TasksSortDir != "desc" {
		t.Fatalf("phone saved sort = %q/%q, want updated/desc", st.TasksSort, st.TasksSortDir)
	}
	if !hasTextContaining(tt.Texts(), S("tasks.card.updated")) {
		t.Fatalf("phone card missing updated time mark; texts=%q", tt.Texts())
	}
}
