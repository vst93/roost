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
	if ledLevel(1, 1, 0, false, false) == ledLevel(1, 1, .4, false, false) {
		t.Error("a different phase lit the diode the same")
	}
	// A full cycle is the same level again: the motion is periodic, not a drift.
	if ledLevel(1, 1, .2, false, false) != ledLevel(1, 1, 1.2, false, false) {
		t.Error("a full cycle is not the same level")
	}
	// The wave travels diagonally: a cell further along the diagonal fires later.
	if ledLevel(0, 0, .2, false, false) <= ledLevel(2, 2, .2, false, false) {
		t.Error("the wave does not travel diagonally")
	}
}

// The blocked matrix breathes as one: every diode is at the same level at any
// instant, and that level changes over a cycle.
func TestTheBlockedMatrixBreathes(t *testing.T) {
	if ledLevel(0, 0, .1, true, false) != ledLevel(2, 2, .1, true, false) {
		t.Error("blocked diodes are out of step")
	}
	if ledLevel(1, 1, 0, true, false) == ledLevel(1, 1, .5, true, false) {
		t.Error("blocked does not breathe")
	}
}

// Reduced motion rests the matrix lit, without asking for frames.
func TestStillMatrixRests(t *testing.T) {
	if ledLevel(0, 0, 0, false, true) != ledLevel(0, 0, .5, false, true) {
		t.Error("still working matrix moves")
	}
	if ledLevel(0, 0, 0, true, true) != ledLevel(2, 2, .5, true, true) {
		t.Error("still blocked matrix moves")
	}
}

// The states keep the same box, so a title never shifts as a state changes.
func TestEveryStateTakesTheSameBox(t *testing.T) {
	if statusMarkSize != 12 {
		t.Errorf("the mark is %.0f wide, want 12", statusMarkSize)
	}
	if core.BucketOf(core.StatusIdle) == core.BucketNeedsYou || core.BucketOf(core.StatusIdle) == core.BucketWorking {
		t.Error("an idle session is in a marked bucket")
	}
}
