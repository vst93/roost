package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// A message raised after the window was drawn has to appear: the toast layer
// used to be built once with the page, so anything raised later never showed at
// all, and a copy that said nothing looks exactly like a copy that failed.
func TestAToastRaisedAfterTheFirstFrameAppears(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.toast("hello-toast")
	tt.Frame()
	if !tt.HasText("hello-toast") {
		t.Fatalf("a toast raised after the first frame is not on screen; texts = %q", tt.Texts())
	}
}

// A message leaves on its own: nothing else has to happen in the window for it
// to go, and its time is the same four seconds a notice always had.
func TestAToastGoesWhenItsTimeIsUp(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.toast("short-lived")
	tt.Frame()
	if !tt.HasText("short-lived") {
		t.Fatal("the toast never appeared")
	}
	tt.Advance(5 * time.Second)
	if tt.HasText("short-lived") {
		t.Fatalf("the toast is still on screen after its time; texts = %q", tt.Texts())
	}
	if len(a.toasts) != 0 {
		t.Errorf("toasts = %+v, want none left", a.toasts)
	}
}

// A failure stays longer than a notice, because it asks to be read, and it
// leaves the same way: by its own clock, not by something else redrawing.
func TestAFailureStaysUpLongerAndThenGoes(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.toastErr("something-failed")
	tt.Frame()
	tt.Advance(5 * time.Second)
	if !tt.HasText("something-failed") {
		t.Fatal("a failure left after the notice's four seconds")
	}
	tt.Advance(5 * time.Second)
	if tt.HasText("something-failed") {
		t.Fatal("a failure stayed past its nine seconds")
	}
}

// Two copies of the same word are two messages: the one whose time ran out
// goes, and the newer one stays.
func TestExpiringOneToastKeepsTheNewerCopy(t *testing.T) {
	a := &App{}
	a.initSignals()
	a.toasts = []toast{
		{text: "copied", at: time.Now().Add(-5 * time.Second)},
		{text: "copied", at: time.Now()},
	}
	a.expireToast(toast{text: "copied", at: time.Now().Add(-5 * time.Second)})
	live := a.liveToasts()
	if len(live) != 1 {
		t.Fatalf("live toasts = %+v, want the newer copy to stay", live)
	}
}

// A message raised while the Tasks window is open belongs to the window's one
// global toast layer: it used to be drawn once by the page behind the window
// and again inside the window.
func TestToastIsShownOnceOverTasksWindow(t *testing.T) {
	svc, _, _ := cardMenuMockServer(t, []tasks.Task{{ID: "tb1", SpaceID: "sp1", Number: 1, Title: "One", State: tasks.StateBacklog}})
	a := newTasksMockApp(t, svc, "board")
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 })
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	a.toast("once-only")
	tt.Frame()
	n := 0
	for _, text := range tt.Texts() {
		if text == "once-only" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the toast appeared %d times over the Tasks window, want once; texts = %q", n, tt.Texts())
	}
	if err := tt.Click(S("toast.dismiss")); err != nil {
		t.Fatalf("click toast dismiss: %v", err)
	}
	tt.Frame()
	if tt.HasText("once-only") {
		t.Fatalf("the toast stayed after its close button; texts = %q", tt.Texts())
	}
	if len(a.toasts) != 0 {
		t.Fatalf("toasts = %+v, want none after dismissing", a.toasts)
	}
}

// The global layer sits above modal dialogs too, so a message raised from a
// form over the Tasks window can still be closed.
func TestToastIsAboveTheTasksFormDialog(t *testing.T) {
	svc, _, _ := cardMenuMockServer(t, []tasks.Task{{ID: "tb1", SpaceID: "sp1", Number: 1, Title: "One", State: tasks.StateBacklog}})
	a := newTasksMockApp(t, svc, "board")
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading && len(a.tasks.list) == 1 })
	a.openTaskCreate()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if !tt.HasText(S("tasks.create")) {
		t.Fatalf("create dialog missing; texts = %q", tt.Texts())
	}
	a.toastErr("topmost-message")
	tt.Frame()
	if !tt.HasText("topmost-message") {
		t.Fatal("a toast over the form dialog was not drawn")
	}
	if err := tt.Click(S("toast.dismiss")); err != nil {
		t.Fatalf("click toast dismiss over dialog: %v", err)
	}
	tt.Frame()
	if tt.HasText("topmost-message") {
		t.Fatalf("the toast over the dialog was not dismissed; texts = %q", tt.Texts())
	}
}
