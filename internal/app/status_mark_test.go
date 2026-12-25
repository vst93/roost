package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// An idle row carries no mark: stopped says nothing, and reserves nothing.
func TestAnIdleRowCarriesNoMark(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// The mark is painted, so what a test can see is its accessible name: an idle
	// conversation must not announce a state, and one that does is a row saying
	// "nothing" in words.
	idle := 0
	for _, n := range tt.AccessAll() {
		if n.Name == S("status.working") || n.Name == S("status.blocked") {
			idle++
		}
	}
	// The fixture holds one working conversation and one blocked; an idle one among
	// them must not add to the count.
	if idle > 2 {
		t.Errorf("%d rows announce a state; the idle ones should say nothing", idle)
	}
}

// The working matrix moves: a diode's level is the clock's, so the crest reaches
// it a moment later, which is the whole difference between "busy now" and
// "finished".
func TestTheWorkingMatrixMoves(t *testing.T) {
	if ledLevel(1, 1, 0, markWorking, false) == ledLevel(1, 1, .4, markWorking, false) {
		t.Error("a different phase lit the diode the same")
	}
	// A full cycle is the same level again: the motion is periodic, not a drift.
	if ledLevel(1, 1, .2, markWorking, false) != ledLevel(1, 1, 1.2, markWorking, false) {
		t.Error("a full cycle is not the same level")
	}
	// The wave travels diagonally: a cell further along the diagonal fires later.
	if ledLevel(0, 0, .2, markWorking, false) <= ledLevel(2, 2, .2, markWorking, false) {
		t.Error("the wave does not travel diagonally")
	}
}

// The blocked matrix breathes as one: every diode is at the same level at any
// instant, and that level changes over a cycle.
func TestTheBlockedMatrixBreathes(t *testing.T) {
	if ledLevel(0, 0, .1, markBlocked, false) != ledLevel(2, 2, .1, markBlocked, false) {
		t.Error("blocked diodes are out of step")
	}
	if ledLevel(1, 1, 0, markBlocked, false) == ledLevel(1, 1, .5, markBlocked, false) {
		t.Error("blocked does not breathe")
	}
}

// Finished and unread stays lit: nothing is running, so the grid does not
// move, and every diode is the same so it reads as one steady light.
func TestTheFinishedMatrixStaysLit(t *testing.T) {
	if ledLevel(1, 1, 0, markDoneUnread, false) != ledLevel(1, 1, .4, markDoneUnread, false) {
		t.Error("the finished matrix moves")
	}
	if ledLevel(0, 0, .2, markDoneUnread, false) != ledLevel(2, 2, .2, markDoneUnread, false) {
		t.Error("finished diodes are uneven")
	}
	if ledLevel(1, 1, 0, markDoneUnread, false) == 0 {
		t.Error("the finished matrix is unlit")
	}
}

// Reduced motion rests the matrix lit, without asking for frames.
func TestStillMatrixRests(t *testing.T) {
	if ledLevel(0, 0, 0, markWorking, true) != ledLevel(0, 0, .5, markWorking, true) {
		t.Error("still working matrix moves")
	}
	if ledLevel(0, 0, 0, markBlocked, true) != ledLevel(2, 2, .5, markBlocked, true) {
		t.Error("still blocked matrix moves")
	}
}

// A finished row carries the steady light only while unread; once read it
// says nothing, and neither does a quiet row that never finished a turn.
func TestWhichRowsCarryAMark(t *testing.T) {
	cases := []struct {
		name   string
		status core.Status
		unread int
		want   statusMarkKind
		marked bool
	}{
		{"working", core.StatusWorking, 0, markWorking, true},
		{"background", core.StatusBackground, 0, markWorking, true},
		{"blocked", core.StatusBlocked, 1, markBlocked, true},
		{"finished unread", core.StatusDone, 2, markDoneUnread, true},
		{"finished read", core.StatusDone, 0, 0, false},
		{"idle", core.StatusIdle, 0, 0, false},
		{"idle with unread", core.StatusIdle, 1, 0, false},
		{"unknown", core.StatusUnknown, 0, 0, false},
	}
	for _, c := range cases {
		kind, marked := statusMarkKindFor(c.status, c.unread)
		if marked != c.marked || (marked && kind != c.want) {
			t.Errorf("%s: mark = (%v, %t), want (%v, %t)", c.name, kind, marked, c.want, c.marked)
		}
	}
}
