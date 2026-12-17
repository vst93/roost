package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// A message sent while a turn is running waits above the editor rather than going to
// the runtime, which has no queue: herdr's pane takes the bytes into an input buffer
// the agent may never read, and ACP refuses outright.
func TestASendDuringATurnWaits(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := busySession(t, a)
	a.open(k)
	waitLoad(t, a)
	a.composer.Set("the next thing")
	a.send()
	if got := a.queuedOf(k); len(got) != 1 || got[0].text != "the next thing" {
		t.Fatalf("the queue holds %+v, want the message", got)
	}
	// The editor is emptied: a person who pressed the key expects their words to
	// leave the box, and they land somewhere they can see.
	if a.composer.Get() != "" {
		t.Errorf("the editor still holds %q", a.composer.Get())
	}
	// And nothing was sent.
	if a.draining[k] {
		t.Error("the message went to the runtime mid-turn")
	}
}

// Several messages stack, oldest first, and each keeps its own text.
func TestQueuedMessagesStack(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := busySession(t, a)
	a.open(k)
	waitLoad(t, a)
	for _, text := range []string{"first", "second", "third"} {
		a.composer.Set(text)
		a.send()
	}
	got := a.queuedOf(k)
	if len(got) != 3 {
		t.Fatalf("the queue holds %d messages, want 3", len(got))
	}
	for i, want := range []string{"first", "second", "third"} {
		if got[i].text != want {
			t.Errorf("entry %d = %q, want %q", i, got[i].text, want)
		}
	}
}

// A queued message can be taken back, and it returns to the editor above whatever is
// already typed: the person wrote it, and taking it out is how they change it.
func TestAQueuedMessageCanBeTakenBack(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := busySession(t, a)
	a.open(k)
	waitLoad(t, a)
	a.composer.Set("held back")
	a.send()
	a.composer.Set("a new draft")
	a.takeQueuedMessage(k, 0)
	if len(a.queuedOf(k)) != 0 {
		t.Errorf("the queue still holds %+v", a.queuedOf(k))
	}
	if want := "held back\n\na new draft"; a.composer.Get() != want {
		t.Errorf("the editor holds %q, want %q", a.composer.Get(), want)
	}
}

// The bars are above the editor, one per waiting message, and each says it is waiting.
func TestTheQueueIsDrawnAboveTheEditor(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := busySession(t, a)
	a.open(k)
	waitLoad(t, a)
	a.composer.Set("waiting one")
	a.send()
	a.composer.Set("waiting two")
	a.send()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	var bars []ui.Rect
	for _, n := range tt.AccessAll() {
		if strings.HasPrefix(n.Name, S("queue.waiting")+": ") {
			bars = append(bars, n.Bounds)
		}
	}
	if len(bars) != 2 {
		t.Fatalf("the queue drew %d bars, want 2", len(bars))
	}
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("no editor")
	}
	for _, b := range bars {
		if b.Y+b.H > editor.Bounds.Y+1 {
			t.Errorf("a bar is not above the editor: %+v vs %+v", b, editor.Bounds)
		}
	}
	// The stack reads oldest first, so the newest is nearest the editor.
	if bars[1].Y <= bars[0].Y {
		t.Errorf("the bars are in the wrong order: %+v", bars)
	}
}

// The first line of a message is what a bar shows; the whole of it is in the tooltip.
func TestAQueuedBarIsOneLine(t *testing.T) {
	got := firstLine("do the thing\nand then the other thing")
	if strings.Contains(got, "\n") {
		t.Errorf("the bar keeps a newline: %q", got)
	}
	if got != "do the thing" {
		t.Errorf("the bar = %q, want the first line", got)
	}
}

// busySession is a conversation whose turn is running, which is what makes a send
// wait.
func busySession(t *testing.T, a *App) core.SessionKey {
	t.Helper()
	for _, g := range a.groups() {
		for _, row := range g.Rows {
			k := row.Session.Key()
			if a.turnBusy(k) && a.capsOf(k).Has(core.CapSend) && len(a.asksOf(k)) == 0 {
				return k
			}
		}
	}
	t.Fatal("the fixture has no running turn")
	return core.SessionKey{}
}

// A waiting message can be sent at once, whatever the turn is doing: the queue waits
// because the runtime has no queue, and a person who knows their agent better than the
// runtime reports it can override that.
func TestAWaitingMessageCanBeSentAtOnce(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := busySession(t, a)
	a.open(k)
	waitLoad(t, a)
	a.composer.Set("send this one now")
	a.send()
	if len(a.queuedOf(k)) != 1 {
		t.Fatalf("the message did not wait: %+v", a.queuedOf(k))
	}
	a.sendQueuedNow(k, 0)
	// While the transport is in flight the row stays visible as sending, and
	// the local line is drawn at once, as a typed send's is.
	if got := a.queuedOf(k); len(got) != 1 || got[0].state != queueSending {
		t.Fatalf("sending row = %+v", got)
	}
	if !a.draining[k] {
		t.Error("the message was not handed to the runtime")
	}
	if sent := a.sent[k]; sent == nil || sent.Text != "send this one now" {
		t.Errorf("the sent line is %+v, want the message", a.sent[k])
	}
	waitForApp(t, a, func() bool { return len(a.queuedOf(k)) == 0 && !a.draining[k] })
}

// Sending one is not an instruction to empty the queue: the rest keep waiting, because
// they would otherwise be written into the same buffer this one was.
func TestSendingOneLeavesTheRest(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := busySession(t, a)
	a.open(k)
	waitLoad(t, a)
	for _, text := range []string{"first", "second", "third"} {
		a.composer.Set(text)
		a.send()
	}
	a.sendQueuedNow(k, 1)
	waitForApp(t, a, func() bool {
		got := a.queuedOf(k)
		return len(got) == 2 && got[0].text == "first" && got[1].text == "third"
	})
}

// The bar carries the control, and it says what it does.
func TestTheBarOffersSendNow(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	k := busySession(t, a)
	a.open(k)
	waitLoad(t, a)
	a.composer.Set("held")
	a.send()
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	// The control is a button named by its action, and its tooltip says what pressing
	// it does.
	found := false
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == S("queue.sendNow") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the bar has no send-now control: %v", tt.Texts())
	}
}
