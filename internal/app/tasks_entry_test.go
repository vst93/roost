package app

import (
	"image"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

func entryBox(r ui.Rect) image.Rectangle {
	return image.Rect(int(r.X)-16, int(r.Y)-16, int(r.X+r.W)+16, int(r.Y+r.H)+16)
}

// The sidebar Tasks entry breathes with liquid glass light while a task runs
// in the background, and rests dark again once nothing is running.
func TestTasksEntryGlowWhileBackgroundWorkRuns(t *testing.T) {
	a := desktopTasksZoomApp(t)
	a.tasks.open = false
	a.tasks.host = &tasks.Host{ID: "h", Active: 0}
	a.screen.Set(ScreenChat)
	const w, h = 1240, 820
	tt := ui.NewTester(a.View, w, h)
	tt.Frame()
	entry, ok := tt.AccessByRole(ui.RoleButton, S("tasks.title"))
	if !ok {
		t.Fatal("desktop tasks entry missing")
	}
	box := entryBox(entry.Bounds)
	quiet := cloneImage(tt.Image())

	a.tasks.host.Active = 1
	a.refresh()
	tt.Frame()
	glow := cloneImage(tt.Image())
	if changedRatio(quiet.SubImage(box).(*image.RGBA), glow.SubImage(box).(*image.RGBA), 1) == 0 {
		t.Fatal("the running glow painted no light on the tasks entry")
	}
	tt.Advance(600 * time.Millisecond)
	later := cloneImage(tt.Image())
	if changedRatio(glow.SubImage(box).(*image.RGBA), later.SubImage(box).(*image.RGBA), 1) == 0 {
		t.Fatal("the running glow did not breathe over time")
	}

	a.tasks.host.Active = 0
	a.refresh()
	tt.Frame()
	rested := cloneImage(tt.Image())
	if changedRatio(quiet.SubImage(box).(*image.RGBA), rested.SubImage(box).(*image.RGBA), 1) != 0 {
		t.Fatal("the tasks entry kept glowing after the task stopped")
	}

	// Under Reduce Motion the entry holds a steady glow instead of breathing
	// or drifting.
	t.Run("reduce motion rests", func(t *testing.T) {
		a := desktopTasksZoomApp(t)
		a.tasks.open = false
		a.tasks.host = &tasks.Host{ID: "h", Active: 0}
		a.screen.Set(ScreenChat)
		tt := ui.NewTester(a.View, 1240, 820)
		tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		tt.Frame()
		entry, ok := tt.AccessByRole(ui.RoleButton, S("tasks.title"))
		if !ok {
			t.Fatal("desktop tasks entry missing")
		}
		box := entryBox(entry.Bounds)
		quiet := cloneImage(tt.Image())

		a.tasks.host.Active = 1
		a.refresh()
		tt.Frame()
		glow := cloneImage(tt.Image())
		if changedRatio(quiet.SubImage(box).(*image.RGBA), glow.SubImage(box).(*image.RGBA), 1) == 0 {
			t.Fatal("the running glow painted no light under Reduce Motion")
		}
		tt.Advance(900 * time.Millisecond)
		later := cloneImage(tt.Image())
		if changedRatio(glow.SubImage(box).(*image.RGBA), later.SubImage(box).(*image.RGBA), 1) != 0 {
			t.Fatal("the running glow moved under Reduce Motion")
		}
	})
}

// The entry learns about background runs even while the Tasks window is shut:
// it polls the host status and lights up when the host reports active runs.
func TestTasksEntryGlowFollowsBackgroundPoll(t *testing.T) {
	var active atomic.Int32
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-host":
			if active.Load() > 0 {
				_, _ = w.Write([]byte(`{"host":{"id":"h","max_concurrency":2,"paused":false,"active":1,"queued":0}}`))
				return
			}
			_, _ = w.Write([]byte(`{"host":{"id":"h","max_concurrency":2,"paused":false,"active":0,"queued":0}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(svc.Close)
	a := newTestNoSource(t)
	t.Cleanup(func() { a.client.Close() })
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	entry, ok := tt.AccessByRole(ui.RoleButton, S("tasks.title"))
	if !ok {
		t.Fatal("desktop tasks entry missing")
	}
	box := entryBox(entry.Bounds)
	quiet := cloneImage(tt.Image())

	active.Store(1)
	tt.Advance(tasksRunningPollInterval)
	waitForApp(t, a, func() bool { return a.tasksRunning.Peek() == 1 })
	tt.Frame()
	glow := cloneImage(tt.Image())
	if changedRatio(quiet.SubImage(box).(*image.RGBA), glow.SubImage(box).(*image.RGBA), 1) == 0 {
		t.Fatal("the entry did not light up from the background poll")
	}

	active.Store(0)
	tt.Advance(tasksRunningPollInterval)
	waitForApp(t, a, func() bool { return a.tasksRunning.Peek() == 0 })
	tt.Frame()
	rested := cloneImage(tt.Image())
	if changedRatio(quiet.SubImage(box).(*image.RGBA), rested.SubImage(box).(*image.RGBA), 1) != 0 {
		t.Fatal("the entry kept glowing after the host reported no active runs")
	}
}

// The Tasks entry carries a red count badge while tasks wait for acceptance,
// fed by the same background host poll that lights the running glow.
func TestTasksEntryShowsReviewCountBadge(t *testing.T) {
	var review atomic.Int32
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-host":
			_, _ = w.Write([]byte(`{"host":{"id":"h","paused":false,"active":0,"queued":0,"review":` + strconv.Itoa(int(review.Load())) + `}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(svc.Close)
	a := newTestNoSource(t)
	t.Cleanup(func() { a.client.Close() })
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	a.screen.Set(ScreenChat)
	review.Store(2)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Advance(tasksRunningPollInterval)
	waitForApp(t, a, func() bool { return a.tasksReview.Peek() == 2 })
	tt.Frame()
	entry, ok := tt.AccessByRole(ui.RoleButton, S("tasks.title"))
	if !ok {
		t.Fatal("desktop tasks entry missing")
	}
	badge, ok := tt.Find("2")
	if !ok {
		t.Fatalf("review count badge missing; texts = %q", tt.Texts())
	}
	if badge.X < entry.Bounds.X || badge.X+badge.W > entry.Bounds.X+entry.Bounds.W ||
		badge.Y < entry.Bounds.Y || badge.Y+badge.H > entry.Bounds.Y+entry.Bounds.H {
		t.Fatalf("review badge %+v is outside the entry %+v", badge, entry.Bounds)
	}

	review.Store(0)
	tt.Advance(tasksRunningPollInterval)
	waitForApp(t, a, func() bool { return a.tasksReview.Peek() == 0 })
	tt.Frame()
	if tt.HasText("2") {
		t.Fatalf("review badge stayed after all tasks were accepted; texts = %q", tt.Texts())
	}
}

// The phone list's Tasks key carries the same red pending-acceptance badge.
func TestPhoneTasksEntryShowsReviewCountBadge(t *testing.T) {
	var review atomic.Int32
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"server_id":"srv","hostname":"box","protocol":1,"tasks":{"supported":true,"enabled":true,"executors":["herdr-tui"]}}`))
		case "/v1/task-host":
			_, _ = w.Write([]byte(`{"host":{"id":"h","paused":false,"active":0,"queued":0,"review":` + strconv.Itoa(int(review.Load())) + `}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(svc.Close)
	a := newTestNoSource(t)
	t.Cleanup(func() { a.client.Close() })
	a.platform = "android"
	a.setSettings(func(st *store.Settings) {
		st.Sources = []core.Source{{ID: "relay", Kind: core.KindHermes, Name: "Box", Remote: true, Transport: "relay-http", Addr: svc.URL}}
	})
	a.taskCaps = map[core.SourceID]taskCap{"relay": {Checked: true, OK: true}}
	review.Store(3)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Advance(tasksRunningPollInterval)
	waitForApp(t, a, func() bool { return a.tasksReview.Peek() == 3 })
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, S("tasks.title"))
	if !ok {
		t.Fatalf("phone tasks key missing; texts = %q", tt.Texts())
	}
	badge, ok := tt.Find("3")
	if !ok {
		t.Fatalf("phone review count badge missing; texts = %q", tt.Texts())
	}
	if badge.X < btn.Bounds.X || badge.X+badge.W > btn.Bounds.X+btn.Bounds.W ||
		badge.Y < btn.Bounds.Y || badge.Y+badge.H > btn.Bounds.Y+btn.Bounds.H {
		t.Fatalf("phone review badge %+v is outside the key %+v", badge, btn.Bounds)
	}

	// Leaving the list stops the poll; the badge's count goes with the entry.
	review.Store(0)
	tt.Advance(tasksRunningPollInterval)
	waitForApp(t, a, func() bool { return a.tasksReview.Peek() == 0 })
	tt.Frame()
	if tt.HasText("3") {
		t.Fatalf("phone review badge stayed after all tasks were accepted; texts = %q", tt.Texts())
	}
}
