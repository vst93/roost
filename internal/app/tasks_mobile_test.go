package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

// The phone home shows the space name, the scheduler numbers and the
// full-width view switch, and its space button switches spaces from a menu.
func TestPhoneTasksHomeRedesign(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"alpha","revision":1},{"id":"sp2","name":"beta","revision":1}]}`))
		case "/v1/task-agents":
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case "/v1/tasks":
			mu.Lock()
			asked = append(asked, r.URL.Query().Get("space_id"))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"tasks":[{"id":"t1","space_id":"sp1","number":1,"position":0,"title":"Alpha work","state":"queued","revision":1}]}`))
		case "/v1/task-host":
			_, _ = w.Write([]byte(`{"host":{"id":"h1","max_concurrency":2,"paused":false,"active":1,"queued":3}}`))
		case "/v1/inbox":
			_, _ = w.Write([]byte(`{"items":[],"counts":{"open":0,"by_kind":{}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(svc.Close)

	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "ios"
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{
			ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true,
			Transport: "relay-http", Addr: svc.URL,
		}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{
		open: true, env: "relay", space: "sp1", loaded: true, view: "list",
		spaces: []tasks.Space{{ID: "sp1", Name: "alpha"}, {ID: "sp2", Name: "beta"}},
	}
	a.screen.Set(ScreenTasks)
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && a.tasks.host != nil && !a.tasks.loading && len(a.tasks.list) == 1
	})

	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	for _, want := range []string{"alpha", S("tasks.stats.running"), S("tasks.stats.queued"), S("tasks.view.queue"), "Alpha work"} {
		if !tt.HasText(want) {
			t.Fatalf("phone home missing %q; texts = %q", want, tt.Texts())
		}
	}
	if err := tt.Click(S("tasks.phone.spaceSwitch")); err != nil {
		t.Fatalf("open space menu: %v", err)
	}
	tt.Frame()
	if !tt.HasText("beta") {
		t.Fatalf("space menu missing the second space; texts = %q", tt.Texts())
	}
	// Tapping outside the dialog closes it again.
	tt.ClickAt(ui.Point{X: 8, Y: 820})
	tt.Frame()
	if tt.HasText("beta") {
		t.Fatalf("space menu stayed open after an outside tap")
	}
	if err := tt.Click(S("tasks.phone.spaceSwitch")); err != nil {
		t.Fatalf("reopen space menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click("beta"); err != nil {
		t.Fatalf("pick the second space: %v", err)
	}
	waitForApp(t, a, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, id := range asked {
			if id == "sp2" {
				return true
			}
		}
		return false
	})
	tt.Frame()
	if err := tt.Click(S("tasks.new")); err != nil || !a.tasks.creating {
		t.Fatalf("phone new task button: %v", err)
	}
}

func TestPhoneTasksBoardSwipe(t *testing.T) {
	list := []tasks.Task{
		{ID: "waiting", Title: "First card", State: tasks.StateQueued, SpaceID: "sp1"},
		{ID: "review", Title: "Second card", State: tasks.StateReview, SpaceID: "sp1"},
		{ID: "blocked", Title: "Third card", State: tasks.StateBlocked, SpaceID: "sp1"},
	}
	for i := 1; i <= 12; i++ {
		id := fmt.Sprintf("Waiting %d", i)
		list = append(list, tasks.Task{ID: id, Title: id, State: tasks.StateQueued, Position: i, SpaceID: "sp1"})
	}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.platform = "android"
	a.screen.Set(ScreenTasks)
	a.refreshTasks()
	waitForApp(t, a, func() bool { return !a.tasks.loading })
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("tasks.view.board")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	first, ok := tt.Find("First card")
	second, _ := tt.Find("Second card")
	third, _ := tt.Find("Third card")
	if !ok || second.X <= first.X || second.X != third.X || second.Y >= third.Y || a.tasks.boardScroll == nil || a.tasks.boardScroll.MaxX() <= 0 {
		t.Fatalf("wrong lanes: %+v %+v %+v %q", first, second, third, tt.Texts())
	}
	row, ok := tt.Find("Waiting 2")
	if !ok {
		t.Fatal("queue missing")
	}
	p := row.Center()
	tt.FingerDown(p)
	tt.FingerMove(ui.Point{X: p.X, Y: p.Y - 20})
	p.Y -= 100
	tt.FingerMove(p)
	tt.FingerUp(p)
	tt.Frame()
	if a.tasks.columnScroll[tasks.StateQueued].Y() <= 0 || a.tasks.columnScroll[tasks.StateReview].Y() != 0 || a.tasks.boardScroll.X() != 0 {
		t.Fatal("vertical swipe did not stay in the queue lane")
	}
	start := ui.Point{X: 210, Y: first.Center().Y}
	tt.FingerDown(start)
	tt.FingerMove(ui.Point{X: 180, Y: start.Y})
	end := ui.Point{X: 35, Y: start.Y}
	tt.FingerMove(end)
	tt.FingerUp(end)
	tt.Frame()
	if a.tasks.boardScroll.X() <= 0 || a.tasks.task != "" || a.taskDragActive || len(calls()) != 0 {
		t.Fatalf("swipe x=%v task=%q calls=%v", a.tasks.boardScroll.X(), a.tasks.task, calls())
	}
	x, y := a.tasks.boardScroll.X(), a.tasks.columnScroll[tasks.StateQueued].Y()
	if err := tt.Click("Second card"); err != nil || a.tasks.task != "review" {
		t.Fatalf("tap after swipe: %v, task=%q", err, a.tasks.task)
	}
	tt.Frame()
	if err := tt.Click(S("tasks.back")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if gotX, gotY := a.tasks.boardScroll.X(), a.tasks.columnScroll[tasks.StateQueued].Y(); gotX != x || gotY != y || a.tasks.task != "" || !tt.HasText("Second card") {
		t.Fatalf("returned to board at (%v,%v), want (%v,%v)", gotX, gotY, x, y)
	}
}

func TestPhoneTasksSpaceMenu(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "ios"
	a.tasks = &tasksOverview{open: true, spaces: []tasks.Space{{ID: "sp1", Name: "alpha"}}}
	a.tasks.inboxCounts.Open = 3
	for _, tc := range []struct {
		space, view       string
		checked, fallback bool
	}{
		{"sp1", "list", true, false},
		{"sp1", "queue", false, false},
		{"sp1", "inbox", false, false},
		{"", "queue", false, false},
		{"", "inbox", false, false},
		{"", "", false, true},
	} {
		a.tasks.space, a.tasks.view = tc.space, tc.view
		m := &appMenu{}
		a.tasksPhoneSpaceMenu(a.tasks)(m)
		items := make(map[string]*appMenuItem)
		for _, item := range m.items {
			items[item.label] = item
		}
		if items["alpha"] == nil || items["alpha"].checked != tc.checked || items[S("tasks.spaces.manage")] == nil {
			t.Errorf("wrong space selection or missing manager for %+v", tc)
		}
		for label, view := range map[string]string{S("tasks.view.inbox") + " 3": "inbox", S("tasks.view.queue"): "queue"} {
			item := items[label]
			if (item != nil) != tc.fallback {
				t.Fatalf("unexpected visibility of %q for %+v", label, tc)
			}
			if tc.fallback {
				a.tasks.view = tc.view
				item.onClick()
				if a.tasks.view != view {
					t.Fatalf("after clicking %q, view = %q", label, a.tasks.view)
				}
			}
		}
	}
}

func TestPhoneTasksHomeViewSwitch(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "android"
	a.tasks = &tasksOverview{open: true, space: "sp1"}
	a.screen.Set(ScreenTasks)
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "A very long space name that must leave room for the new task button"}}
	a.tasks.inboxCounts.Open = 37
	tt := ui.NewTester(a.View, 320, 640)
	tt.Frame()
	for _, label := range []string{S("tasks.phone.spaceSwitch"), S("tasks.new"), S("tasks.host.pause"),
		S("tasks.view.board"), S("tasks.view.list"), S("tasks.view.queue"), S("tasks.view.inbox")} {
		r, ok := tt.Find(label)
		if !ok || r.X < 0 || r.X+r.W > 320 || r.W < TouchTarget || r.H < TouchTarget {
			t.Fatalf("%q missing, off screen or too small: %+v, texts = %q", label, r, tt.Texts())
		}
	}
	button, _ := tt.Find(S("tasks.phone.spaceSwitch"))
	name, ok := tt.Find(a.tasks.spaces[0].Name)
	if !ok || name.W <= 0 || name.X+name.W+Space4+14 > button.X+button.W {
		t.Fatalf("space name %+v leaves no room for the chevron in %+v", name, button)
	}
	inbox, _ := tt.Find(S("tasks.view.inbox"))
	if badge, ok := tt.Find("37"); !ok || badge.X < inbox.X || badge.X+badge.W > inbox.X+inbox.W {
		t.Fatalf("open count %+v missing or outside inbox %+v", badge, inbox)
	}
	for _, view := range []string{"board", "queue", "inbox", "list"} {
		if err := tt.Click(S("tasks.view." + view)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.tasks.view != view {
			t.Fatalf("after clicking %s, view = %q", view, a.tasks.view)
		}
	}
}

func TestPhoneTaskDetailSwipe(t *testing.T) {
	for _, state := range []tasks.State{tasks.StateBlocked, tasks.StateQueued, tasks.StateReview} {
		t.Run(string(state), func(t *testing.T) {
			a := detailTestApp(t, state, []tasks.Run{{ID: "r1", Seq: 1, Workspace: tasks.Workspace{WorkspaceID: "w1"}, Delivery: tasks.Delivery{CandidateSHA: "abc123"}}}, nil)
			a.platform = "android"
			tt := ui.NewTester(a.View, 390, 844)
			tt.Frame()
			for _, label := range []string{S("tasks.action.openSession"), S("tasks.next.cancel"), S("tasks.tab.changes")} {
				r, ok := tt.Find(label)
				if !ok || r.X < 0 || r.X+r.W > 390 || r.Y+r.H > 844 {
					t.Fatalf("%s off screen: %+v, %q", label, r, tt.Texts())
				}
			}
			back, ok := tt.Find(S("tasks.back"))
			if !ok {
				t.Fatal("no back button")
			}
			start := ui.Point{X: 195, Y: back.Center().Y}
			for _, delta := range []ui.Point{{X: 80, Y: 10}, {Y: 90}} {
				if a.tasks.task == "" {
					t.Fatal("horizontal drag dismissed detail")
				}
				end := ui.Point{X: start.X + delta.X, Y: start.Y + delta.Y}
				tt.FingerDown(start)
				tt.FingerMove(end)
				tt.FingerUp(end)
				tt.Frame()
			}
			if a.tasks.task != "" || !a.tasks.open {
				t.Fatal("swipe did not return to list")
			}
		})
	}
}

// The phone detail page offers the state pill as a menu instead of a form.
func TestPhoneTaskDetailStateMenu(t *testing.T) {
	list := []tasks.Task{
		{ID: "t1", SpaceID: "sp1", Number: 2, Title: "Review me", State: tasks.StateReview, Revision: 1},
	}
	svc, calls, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.platform = "ios"
	tk := list[0]
	a.tasks.task = "t1"
	a.tasks.detail = &tk

	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if tt.HasText(S("tasks.move")) {
		t.Fatalf("phone detail still shows the old move form; texts = %q", tt.Texts())
	}
	if !tt.HasText(S("tasks.tab.activity")) || !tt.HasText(S("tasks.tab.changes")) {
		t.Fatalf("phone detail missing the tab switch; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.state.menu")); err != nil {
		t.Fatalf("open the state menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(moveStateLabel("backlog")); err != nil {
		t.Fatalf("pick the backlog state: %v", err)
	}
	waitForApp(t, a, func() bool { return len(calls()) > 0 })
	if got := calls()[0]; got != `POST /v1/tasks/t1/move {"state":"backlog"}` {
		t.Fatalf("move call = %s, want POST /v1/tasks/t1/move {\"state\":\"backlog\"}", got)
	}
}
