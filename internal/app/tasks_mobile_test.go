package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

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
			_, _ = w.Write([]byte(`{"host":{"id":"h1","paused":false,"active":1,"queued":3}}`))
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
	// The phone board shows one full-width stage page at a time, with a
	// horizontal strip of non-empty stage tabs above it.
	first, ok := tt.Find("First card")
	if !ok || first.X < 0 || first.X+first.W > 390 || first.Y > 300 {
		t.Fatalf("queued page card is missing, off screen or too low: %+v", first)
	}
	reviewTab, ok := tt.AccessByRole(ui.RoleButton, S("tasks.board.review"))
	if !ok || reviewTab.Bounds.H < TouchTarget || reviewTab.Bounds.Y > 260 {
		t.Fatalf("review stage tab = %+v (%v)", reviewTab.Bounds, ok)
	}
	// Tapping a stage tab brings that stage's full-width page into view.
	tt.ClickAt(reviewTab.Bounds.Center())
	tt.Frame()
	tt.Frame()
	if a.tasks.boardScroll.X() <= 0 {
		t.Fatalf("stage tab did not scroll the board: x=%v", a.tasks.boardScroll.X())
	}
	second, _ := tt.Find("Second card")
	third, _ := tt.Find("Third card")
	if second.X < 0 || second.X+second.W > 390 || second.X != third.X || second.Y >= third.Y {
		t.Fatalf("review page did not fill the viewport: %+v %+v", second, third)
	}
	queuedTab, ok := tt.AccessByRole(ui.RoleButton, S("tasks.board.queued"))
	if !ok {
		t.Fatal("queued stage tab missing")
	}
	tt.ClickAt(queuedTab.Bounds.Center())
	tt.Frame()
	tt.Frame()
	if a.tasks.boardScroll.X() != 0 {
		t.Fatalf("queued tab did not return to the first page: x=%v", a.tasks.boardScroll.X())
	}
	// Vertical swipes stay inside the active lane instead of moving pages.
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
	queueY := a.tasks.columnScroll[tasks.StateQueued].Y()
	if queueY <= 0 || a.tasks.columnScroll[tasks.StateReview].Y() != 0 || a.tasks.boardScroll.X() != 0 {
		t.Fatal("vertical swipe did not stay in the queued lane")
	}
	// A horizontal swipe across the page snaps to the next stage.
	start := ui.Point{X: 250, Y: first.Center().Y}
	tt.FingerDown(start)
	tt.FingerMove(ui.Point{X: 180, Y: start.Y})
	tt.Frame()
	tt.FingerMove(ui.Point{X: 60, Y: start.Y})
	tt.Frame()
	tt.FingerUp(ui.Point{X: 60, Y: start.Y})
	for i := 0; i < 20 && tt.Animating(); i++ {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	tt.Frame()
	if a.tasks.boardScroll.X() <= 0 || a.tasks.task != "" || a.taskDragActive || len(calls()) != 0 {
		t.Fatalf("swipe x=%v task=%q calls=%v", a.tasks.boardScroll.X(), a.tasks.task, calls())
	}
	x := a.tasks.boardScroll.X()
	if second, ok := tt.Find("Second card"); !ok || second.X < 0 || second.X+second.W > 390 {
		t.Fatalf("swipe did not reveal the review page: %+v (%v)", second, ok)
	}
	if err := tt.Click("Second card"); err != nil || a.tasks.task != "review" {
		t.Fatalf("tap after swipe: %v, task=%q", err, a.tasks.task)
	}
	tt.Frame()
	if err := tt.Click(S("tasks.back")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if gotX, gotY := a.tasks.boardScroll.X(), a.tasks.columnScroll[tasks.StateQueued].Y(); gotX != x || gotY != queueY || a.tasks.task != "" || !tt.HasText("Second card") {
		t.Fatalf("returned to board at (%v,%v), want (%v,%v)", gotX, gotY, x, queueY)
	}
}

// The phone home gives most of its height to tickets: the top bar carries the
// scheduler counts, the view switch and search/filter rows stay compact, and
// the cards start high.
func TestPhoneTasksHomeUsesFullWidthAndMostOfScreen(t *testing.T) {
	list := []tasks.Task{
		{ID: "t1", SpaceID: "sp1", Number: 1, Title: "Alpha work", State: tasks.StateQueued, Revision: 1},
		{ID: "t2", SpaceID: "sp1", Number: 2, Title: "Beta work", State: tasks.StateReview, Revision: 1},
		{ID: "t3", SpaceID: "sp1", Number: 3, Title: "Gamma work", State: tasks.StateRunning, Revision: 1},
		{ID: "t4", SpaceID: "sp1", Number: 4, Title: "Delta work", State: tasks.StateDone, Revision: 1},
	}
	svc, _, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.platform = "ios"
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading })
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	search, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.search"))
	if !ok || search.Bounds.Y > 140 || search.Bounds.X < 8 || search.Bounds.X+search.Bounds.W > 382 {
		t.Fatalf("phone search row = %+v (%v), want a full-width row high on the page", search.Bounds, ok)
	}
	more, ok := tt.AccessByRole(ui.RoleButton, S("tasks.card.more"))
	if !ok || more.Bounds.Y > 210 {
		t.Fatalf("first phone card menu = %+v (%v), want the ticket list to start in the upper third", more.Bounds, ok)
	}
}

// Phone detail drops the desktop double gutter and pulls its action card and
// tabs up so the timeline gets the room; the composer stays pinned at the foot.
func TestPhoneTaskDetailUsesFullWidthAndDenseHeader(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone}},
		[]tasks.Event{{Seq: 1, Kind: "task.created", Payload: map[string]any{"title": "Fix the space switcher", "body": "Some details"}}})
	a.platform = "ios"
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	title, ok := tt.Find("Fix the space switcher")
	if !ok || title.X > 44 || title.X+title.W < 376 {
		t.Fatalf("detail title = %+v (%v), want the full content width beside the progress ring", title, ok)
	}
	state, ok := tt.Find(S("tasks.state.menu"))
	if !ok || state.Y > 60 {
		t.Fatalf("state pill = %+v (%v), want it in the compact header row", state, ok)
	}
	tabs, ok := tt.Find(S("tasks.tab.activity"))
	if !ok || tabs.Y > 280 {
		t.Fatalf("detail tabs = %+v (%v), want them high above a full-height timeline", tabs, ok)
	}
	composer, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.composer.label"))
	if !ok || composer.Bounds.Y < 720 {
		t.Fatalf("follow-up composer = %+v (%v), want it pinned at the bottom", composer.Bounds, ok)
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

// A failing remote read keeps the last rendered answer on the phone instead
// of blanking the page on every poll, and recovers when the service returns.
func TestPhoneTasksRefreshFailureKeepsRenderedData(t *testing.T) {
	var mu sync.Mutex
	failing := false
	title := "Alpha work"
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fail, current := failing, title
		mu.Unlock()
		if fail {
			http.Error(w, "relay unreachable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"alpha","revision":1}]}`))
		case "/v1/task-agents":
			_, _ = w.Write([]byte(`{"agents":[{"id":"ag1","name":"Reviewer","kind":"pi","revision":1}]}`))
		case "/v1/tasks":
			_, _ = fmt.Fprintf(w, `{"tasks":[{"id":"t1","space_id":"sp1","number":1,"title":%q,"state":"done","revision":1}]}`, current)
		case "/v1/tasks/t1":
			_, _ = fmt.Fprintf(w, `{"task":{"id":"t1","space_id":"sp1","number":1,"title":%q,"state":"done","revision":1},"runs":[]}`, current)
		case "/v1/task-host":
			_, _ = w.Write([]byte(`{"host":{"id":"h1","paused":false,"active":1,"queued":2}}`))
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
	a.tasks = &tasksOverview{open: true, env: "relay", space: "sp1", loaded: true, view: "list"}
	a.screen.Set(ScreenTasks)
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 &&
			len(a.tasks.spaces) == 1 && len(a.tasks.agents) == 1 && a.tasks.host != nil
	})
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if !tt.HasText("Alpha work") || !tt.HasText("alpha") {
		t.Fatalf("phone home missing the first answer; texts = %q", tt.Texts())
	}

	mu.Lock()
	failing = true
	mu.Unlock()
	a.refreshTasks()
	waitForApp(t, a, func() bool { return !a.tasks.loading && a.tasks.err != "" })
	if !a.tasks.loaded || len(a.tasks.list) != 1 || a.tasks.list[0].Title != "Alpha work" ||
		len(a.tasks.spaces) != 1 || len(a.tasks.agents) != 1 || a.tasks.host == nil {
		t.Fatalf("failed refresh cleared data: loaded=%t list=%+v spaces=%d agents=%d host=%v",
			a.tasks.loaded, a.tasks.list, len(a.tasks.spaces), len(a.tasks.agents), a.tasks.host)
	}
	tt.Frame()
	if !tt.HasText("Alpha work") || !tt.HasText(S("tasks.error")) || tt.HasText(S("tasks.empty")) {
		t.Fatalf("failed refresh blanked the phone page; texts = %q", tt.Texts())
	}

	// A transient probe failure must keep the same local snapshot on screen.
	a.taskCaps["relay"] = taskCap{Checked: true, OK: false, Err: "relay unreachable"}
	a.refreshTasks()
	waitForApp(t, a, func() bool { return !a.tasks.loading && a.tasks.err == "relay unreachable" })
	if !a.tasks.loaded || len(a.tasks.list) != 1 || len(a.tasks.spaces) != 1 {
		t.Fatalf("probe failure cleared data: %+v", a.tasks)
	}
	tt.Frame()
	if !tt.HasText("Alpha work") || !tt.HasText("alpha") {
		t.Fatalf("phone home blanked after probe failure; texts = %q", tt.Texts())
	}

	a.taskCaps["relay"] = taskCap{Checked: true, OK: true}
	mu.Lock()
	failing = false
	title = "Alpha updated"
	mu.Unlock()
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return !a.tasks.loading && a.tasks.err == "" && len(a.tasks.list) == 1 && a.tasks.list[0].Title == "Alpha updated"
	})
	tt.Frame()
	if !tt.HasText("Alpha updated") || tt.HasText("Alpha work") || tt.HasText(S("tasks.error")) {
		t.Fatalf("phone home did not recover; texts = %q", tt.Texts())
	}
}

// A phone's keyboard shrinks the viewport while a form is open. The task
// create form keeps its body field at a fixed, usable height and scrolls the
// rest of the form instead of squeezing the field down to a slit.
func TestPhoneTaskCreateBodyKeepsFixedHeightInShortViewport(t *testing.T) {
	svc, _, _ := cardMenuMockServer(t, []tasks.Task{{ID: "t1", SpaceID: "sp1", Title: "One", State: tasks.StateQueued}})
	a := newTasksMockApp(t, svc, "list")
	a.platform = "ios"
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading })
	a.openTaskCreate()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	body, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.field.body"))
	if !ok {
		t.Fatal("task body field missing")
	}
	wantH := body.UnclippedBounds.H
	if wantH < 80 {
		t.Fatalf("task body field is %g high, want its default multi-line height", wantH)
	}
	// Shorter than a phone with its keyboard up: the field keeps its height
	// and the form around it becomes scrollable while Create stays in reach.
	tt.Resize(390, 380)
	tt.Frame()
	body, ok = tt.AccessByRole(ui.RoleTextField, S("tasks.field.body"))
	if !ok {
		t.Fatal("task body field missing after resize")
	}
	if abs32(body.UnclippedBounds.H-wantH) > 0.5 {
		t.Fatalf("task body field height changed with the viewport: %g -> %g", wantH, body.UnclippedBounds.H)
	}
	create, ok := tt.AccessByRole(ui.RoleButton, S("tasks.create"))
	if !ok || create.Bounds.Y+create.Bounds.H > 380.5 || create.Bounds.H < TouchTarget {
		t.Fatalf("Create action fell out of the short phone form: %+v (%v)", create.Bounds, ok)
	}
	// With the optional title and priority below the description, the body
	// field is already in view when the short form opens.
	if body.Bounds.H < 80 || body.Bounds.Y < 60 || body.Bounds.Y+body.Bounds.H > 312.5 {
		t.Fatalf("short phone form clipped the body field: %+v", body.Bounds)
	}
	// The rest of the form still scrolls, so the optional row below stays
	// reachable.
	tt.Scroll(ui.Point{X: 195, Y: 180}, 0, 120)
	tt.Frame()
	title, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.field.titleOptional"))
	if !ok || title.Bounds.H <= 0 || title.Bounds.Y+title.Bounds.H > 312.5 {
		t.Fatalf("scrolling the shortened form did not reach the optional fields: %+v (%v)", title.Bounds, ok)
	}
}

// The edit form's multi-line fields keep their own fixed heights too when
// the phone viewport shrinks for the keyboard.
func TestPhoneTaskEditTextAreasKeepFixedHeight(t *testing.T) {
	a := detailTestApp(t, tasks.StateBacklog, nil, nil)
	a.platform = "ios"
	a.tasks.editScroll = ui.NewScrollState()
	a.tasks.formScroll = ui.NewScrollState()
	a.openTaskEdit()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	heights := map[string]float32{}
	for _, label := range []string{S("tasks.field.body"), S("tasks.field.acceptance")} {
		n, ok := tt.AccessByRole(ui.RoleTextField, label)
		if !ok || n.UnclippedBounds.H < 50 {
			t.Fatalf("%q missing or too short: %+v (%v)", label, n.UnclippedBounds, ok)
		}
		heights[label] = n.UnclippedBounds.H
	}
	tt.Resize(390, 340)
	tt.Frame()
	for _, label := range []string{S("tasks.field.body"), S("tasks.field.acceptance")} {
		n, ok := tt.AccessByRole(ui.RoleTextField, label)
		if !ok || abs32(n.UnclippedBounds.H-heights[label]) > 0.5 {
			t.Fatalf("%q height followed the shrunk viewport: %+v, want %g", label, n.UnclippedBounds, heights[label])
		}
	}
}

// Switching the phone view from Queue back to Board must reread the list's
// runs; otherwise cards fall back to state-only progress while the detail
// ring shows the real delivery stage.
func TestPhoneBoardRingsMatchDetailAfterQueueView(t *testing.T) {
	list := []tasks.Task{
		{ID: "t1", SpaceID: "sp1", Number: 1, Title: "Delivered work", State: tasks.StateDone, Revision: 3},
		{ID: "t2", SpaceID: "sp1", Number: 2, Title: "Running work", State: tasks.StateRunning, Revision: 2},
	}
	runs := map[string][]tasks.Run{
		"t1": {{ID: "r1", TaskID: "t1", Seq: 1, State: tasks.RunDone, Delivery: tasks.Delivery{Integration: "merged", FinalSHA: "def", Pushed: true}}},
		"t2": {{ID: "r2", TaskID: "t2", Seq: 1, State: tasks.RunRunning}},
	}
	var mu sync.Mutex
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case path == "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case path == "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","name":"demo","revision":1}]}`))
		case path == "/v1/task-agents":
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case path == "/v1/task-host":
			_, _ = w.Write([]byte(`{"host":{"id":"h1","paused":false,"active":1,"queued":0}}`))
		case path == "/v1/inbox":
			_, _ = w.Write([]byte(`{"items":[],"counts":{}}`))
		case path == "/v1/task-events":
			_, _ = w.Write([]byte(`{"events":[],"last":0}`))
		case path == "/v1/tasks":
			mu.Lock()
			cur := append([]tasks.Task(nil), list...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": cur})
		case len(path) > len("/v1/tasks/") && r.Method == http.MethodGet:
			id := path[len("/v1/tasks/"):]
			mu.Lock()
			defer mu.Unlock()
			for _, tk := range list {
				if tk.ID == id {
					_ = json.NewEncoder(w).Encode(map[string]any{"task": tk, "runs": runs[id]})
					return
				}
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(svc.Close)

	a := newTasksMockApp(t, svc, "queue")
	a.platform = "ios"
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 2 &&
			a.tasks.queueRuns != nil && len(a.tasks.queueRuns) == 1
	})
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if err := tt.Click(S("tasks.view.board")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && len(a.tasks.queueRuns) == 2
	})
	pushedLabel := fmt.Sprintf(S("tasks.progress.label"), 5, 5, S("tasks.progress.pushed"))
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleProgress, pushedLabel); !ok {
		t.Fatalf("board missing the delivered ring %q; progress labels = %q", pushedLabel, progressLabelsOf(tt))
	}

	a.openTaskDetail("t1")
	waitForApp(t, a, func() bool { return a.tasks.detail != nil && len(a.tasks.runs) == 1 })
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleProgress, pushedLabel); !ok {
		t.Fatalf("detail missing the delivered ring %q; progress labels = %q", pushedLabel, progressLabelsOf(tt))
	}
}

func progressLabelsOf(tt *ui.Tester) []string {
	var out []string
	for _, el := range tt.AccessAll() {
		if el.Role == ui.RoleProgress {
			out = append(out, el.Name)
		}
	}
	return out
}

// Opening Tasks on a phone with no space chosen lands on the first space and
// shows its tickets instead of a blank page.
func TestPhoneTasksDefaultsToFirstSpace(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-spaces":
			_, _ = w.Write([]byte(`{"spaces":[{"id":"sp1","archived":false,"name":"alpha","revision":1},{"id":"sp2","name":"beta","revision":1}]}`))
		case "/v1/task-agents":
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case "/v1/tasks":
			space := r.URL.Query().Get("space_id")
			mu.Lock()
			asked = append(asked, space)
			mu.Unlock()
			if space != "sp1" {
				_, _ = w.Write([]byte(`{"tasks":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"tasks":[{"id":"t1","space_id":"sp1","number":1,"title":"Alpha work","state":"queued","revision":1}]}`))
		case "/v1/task-host":
			_, _ = w.Write([]byte(`{"host":{"id":"h1","paused":false,"active":0,"queued":1}}`))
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
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{open: true, env: "relay", view: "list"}
	a.screen.Set(ScreenTasks)
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && a.tasks.space == "sp1" && len(a.tasks.list) == 1
	})
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	for _, want := range []string{"alpha", "Alpha work"} {
		if !tt.HasText(want) {
			t.Fatalf("phone home missing %q after defaulting to the first space; texts = %q", want, tt.Texts())
		}
	}
	if _, ok := tt.Find(S("tasks.phone.spaceSwitch")); !ok {
		t.Fatalf("space selector missing on the phone home; texts = %q", tt.Texts())
	}
}

// A phone with several servers can switch between them, and each switch lands
// on that server's first space instead of an empty list.
func TestPhoneTasksSwitchesServers(t *testing.T) {
	mk := func(hostname, space, title string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v1/capabilities":
				_, _ = fmt.Fprintf(w, `{"server_id":%q,"hostname":%q,"protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`, hostname, hostname)
			case "/v1/task-spaces":
				_, _ = fmt.Fprintf(w, `{"spaces":[{"id":%q,"name":%q,"revision":1}]}`, space, space)
			case "/v1/task-agents":
				_, _ = w.Write([]byte(`{"agents":[]}`))
			case "/v1/tasks":
				if r.URL.Query().Get("space_id") != space {
					_, _ = w.Write([]byte(`{"tasks":[]}`))
					return
				}
				_, _ = fmt.Fprintf(w, `{"tasks":[{"id":"t-%s","space_id":%q,"number":1,"title":%q,"state":"queued","revision":1}]}`, space, space, title)
			case "/v1/task-host":
				_, _ = w.Write([]byte(`{"host":{"id":"h1","paused":false,"active":0,"queued":0}}`))
			case "/v1/inbox":
				_, _ = w.Write([]byte(`{"items":[],"counts":{"open":0,"by_kind":{}}}`))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	first := mk("one", "sp-a", "First server work")
	second := mk("two", "sp-b", "Second server work")

	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "android"
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{
			{ID: "relay-a", Kind: core.KindHermes, Name: "Alpha", Remote: true, Transport: "relay-http", Addr: first.URL},
			{ID: "relay-b", Kind: core.KindHermes, Name: "Beta", Remote: true, Transport: "relay-http", Addr: second.URL},
		}
	})
	a.taskCaps = map[core.SourceID]taskCap{
		"relay-a": {Checked: true, OK: true},
		"relay-b": {Checked: true, OK: true},
	}
	a.tasks = &tasksOverview{open: true, env: "relay-a", view: "list"}
	a.screen.Set(ScreenTasks)
	a.refreshTasks()
	waitForApp(t, a, func() bool {
		return a.tasks != nil && !a.tasks.loading && a.tasks.space == "sp-a" && len(a.tasks.list) == 1
	})
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if !tt.HasText("sp-a") || !tt.HasText("First server work") {
		t.Fatalf("phone home missing the first server's selection; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.phone.spaceSwitch")); err != nil {
		t.Fatalf("open server menu: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Beta") {
		t.Fatalf("server menu missing the second server; texts = %q", tt.Texts())
	}
	if err := tt.Click("Beta"); err != nil {
		t.Fatalf("pick the second server: %v", err)
	}
	waitForApp(t, a, func() bool {
		return a.tasks.env == "relay-b" && a.tasks.space == "sp-b" && len(a.tasks.list) == 1 &&
			a.tasks.list[0].Title == "Second server work"
	})
	tt.Frame()
	if !tt.HasText("sp-b") || !tt.HasText("Second server work") {
		t.Fatalf("phone home did not switch servers; texts = %q", tt.Texts())
	}
}

// The phone space-list branch key carries the environment after a "|"; the
// renderer must match the branch tag so the space cards still show instead of
// falling through to an empty ticket list.
func TestPhoneTasksSpaceListStillShowsSpacesWithEnvKey(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	a.platform = "ios"
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: "http://127.0.0.1:1"}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.tasks = &tasksOverview{
		open: true, env: "relay", loaded: true,
		spaces: []tasks.Space{{ID: "sp1", Name: "alpha"}, {ID: "sp2", Name: "beta"}},
	}
	a.screen.Set(ScreenTasks)
	if key := a.tasksPhoneSpaceListKey(a.tasks); key != "spaces|relay" {
		t.Fatalf("branch key = %q, want spaces|relay", key)
	}
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	for _, want := range []string{"alpha", "beta"} {
		if !tt.HasText(want) {
			t.Fatalf("space list missing %q; texts = %q", want, tt.Texts())
		}
	}
	if tt.HasText(S("tasks.noMatch")) {
		t.Fatalf("space list fell through to the empty ticker list; texts = %q", tt.Texts())
	}
}

// The phone create page leads with the description, keeps the optional title
// and priority in one compact row below it instead of two labelled rows,
// shares the full-width action row between Create and Cancel, and gives the
// auto-start checkbox a thumb-high hit target.
func TestPhoneTaskCreateUsesFullWidth(t *testing.T) {
	svc, _, _ := cardMenuMockServer(t, []tasks.Task{{ID: "t1", SpaceID: "sp1", Title: "One", State: tasks.StateQueued}})
	a := newTasksMockApp(t, svc, "list")
	a.platform = "ios"
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading })
	a.openTaskCreate()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	title, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.field.titleOptional"))
	if !ok {
		t.Fatal("title field missing")
	}
	prio, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.field.priority"))
	if !ok {
		t.Fatal("priority field missing")
	}
	if abs32(title.Bounds.Y-prio.Bounds.Y) > 0.5 {
		t.Fatalf("title %+v and priority %+v are not on one compact row", title.Bounds, prio.Bounds)
	}
	if prio.Bounds.W >= title.Bounds.W {
		t.Fatalf("priority field is %g wide, want it narrower than the title's %g", prio.Bounds.W, title.Bounds.W)
	}
	if title.Bounds.H < TouchTarget || prio.Bounds.H < TouchTarget {
		t.Fatalf("optional fields are not thumb high: title %+v, priority %+v", title.Bounds, prio.Bounds)
	}
	body, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.field.body"))
	if !ok || body.Bounds.Y > title.Bounds.Y {
		t.Fatalf("body field should lead the form above the optional row: body %+v, title %+v", body.Bounds, title.Bounds)
	}
	create, ok := tt.AccessByRole(ui.RoleButton, S("tasks.create"))
	if !ok {
		t.Fatal("create button missing")
	}
	cancel, ok := tt.AccessByRole(ui.RoleButton, S("tasks.cancel"))
	if !ok {
		t.Fatal("cancel button missing")
	}
	if create.Bounds.W < 150 || cancel.Bounds.W < 150 || abs32(create.Bounds.Y-cancel.Bounds.Y) > 0.5 {
		t.Fatalf("phone actions are not full-width: create %+v, cancel %+v", create.Bounds, cancel.Bounds)
	}
	if cancel.Bounds.X+cancel.Bounds.W < 377.5 {
		t.Fatalf("action row leaves wasted space: create %+v, cancel %+v", create.Bounds, cancel.Bounds)
	}
	auto, ok := tt.AccessByRole(ui.RoleCheckBox, S("tasks.create.autoStart"))
	if !ok || auto.Bounds.H < TouchTarget {
		t.Fatalf("auto-start checkbox hit target = %+v (%v), want thumb high", auto.Bounds, ok)
	}
}

// The edit form gets the same phone widths as the create form.
func TestPhoneTaskEditUsesFullWidth(t *testing.T) {
	a := detailTestApp(t, tasks.StateBacklog, nil, nil)
	a.platform = "ios"
	a.tasks.editScroll = ui.NewScrollState()
	a.tasks.formScroll = ui.NewScrollState()
	a.openTaskEdit()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	title, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.field.title"))
	if !ok {
		t.Fatal("title field missing")
	}
	prio, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.field.priority"))
	if !ok || prio.Bounds.W < title.Bounds.W-0.5 {
		t.Fatalf("edit priority field = %+v (%v), want full width %g", prio.Bounds, ok, title.Bounds.W)
	}
	save, ok := tt.AccessByRole(ui.RoleButton, S("tasks.save"))
	if !ok || save.Bounds.W < 150 {
		t.Fatalf("edit save button = %+v (%v), want a full-width phone action", save.Bounds, ok)
	}
}

// The phone detail page shows the branch integration and push state just like
// the desktop delivery strip.
func TestPhoneTaskDetailShowsDeliveryIntegrationAndPush(t *testing.T) {
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{
		ID: "r1", TaskID: "t1", State: tasks.RunDone,
		Delivery:  tasks.Delivery{CandidateSHA: "abc12345", Integration: "merged", BranchPushed: true, Pushed: true, Verified: true},
		Workspace: tasks.Workspace{Branch: "roost/task-t1", BaseSHA: "12345678"},
	}}, nil)
	a.platform = "ios"
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	for _, want := range []string{
		S("tasks.delivery"), S("tasks.integration.merged"), S("tasks.delivery.branchPushed"),
		S("tasks.delivery.pushed"), "roost/task-t1",
	} {
		if !tt.HasText(want) {
			t.Fatalf("phone detail missing %q; texts = %q", want, tt.Texts())
		}
	}
}

// The phone task home is a full page over the session list, so it carries a
// visible back key that closes the tasks page like the system back gesture.
func TestPhoneTasksHomeHasBackButton(t *testing.T) {
	list := []tasks.Task{
		{ID: "t1", SpaceID: "sp1", Number: 1, Title: "Alpha work", State: tasks.StateQueued, Revision: 1},
	}
	svc, _, _ := cardMenuMockServer(t, list)
	a := newTasksMockApp(t, svc, "list")
	a.platform = "ios"
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 })
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	back, ok := tt.AccessByRole(ui.RoleButton, S("tasks.back"))
	if !ok || back.Bounds.W < TouchTarget || back.Bounds.H < TouchTarget || back.Bounds.X > 24 || back.Bounds.Y > 80 {
		t.Fatalf("phone tasks home back key = %+v (%v), want a thumb-high key at the leading edge of the top bar", back.Bounds, ok)
	}
	tt.ClickAt(back.Bounds.Center())
	tt.Frame()
	if a.screen.Peek() != ScreenChat || a.tasks.open {
		t.Fatalf("back key did not close the tasks page: screen=%v open=%t", a.screen.Peek(), a.tasks.open)
	}
}
