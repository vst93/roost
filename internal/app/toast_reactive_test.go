package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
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
