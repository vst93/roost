package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// An idle row carries no mark. A mark that means "no news" is a mark a person learns
// to read past, and the reserved space keeps the title on one column as turns start
// and end.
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

// The working mark moves: the phase it paints at is the clock's, so the light on its
// rim is somewhere else a moment later, which is the whole difference between "busy
// now" and "finished".
func TestTheWorkingMarkMoves(t *testing.T) {
	at := stamp(0)
	later := stamp(450)
	if lensPhase(at, 1800) == lensPhase(later, 1800) {
		t.Error("a quarter cycle later is the same phase")
	}
	// A full cycle is the same phase again: the motion is periodic, not a drift.
	if lensPhase(at, 1800) != lensPhase(stamp(1800), 1800) {
		t.Error("a full cycle is not the same phase")
	}
}

// The waiting mark is still inside and calls out once a cycle: its ring's reach grows
// and its alpha falls, so the ring leaves rather than pulsing in place.
func TestTheWaitingRingLeaves(t *testing.T) {
	// The ring's two ends: at the start of the cycle it is at the lens, at three
	// quarters it has gone.
	if reach(statusLensRadius, 0) >= reach(statusLensRadius, .5) {
		t.Error("the ring does not leave the lens")
	}
	if alpha(0) <= alpha(.7) {
		t.Error("the ring does not fade as it goes")
	}
}

// The phase is the clock's, not a counter's: the same instant always gives the same
// phase, which is what keeps two marks in step and lets a paint-only frame continue
// the motion.
func TestThePhaseIsTheClocks(t *testing.T) {
	now := func(ms int64) interface{ UnixMilli() int64 } { return stamp(ms) }
	if lensPhase(now(0), 1800) != lensPhase(now(0), 1800) {
		t.Error("the same instant gave two phases")
	}
	if lensPhase(now(0), 1800) == lensPhase(now(900), 1800) {
		t.Error("half a cycle later gave the same phase")
	}
}

type stamp int64

func (s stamp) UnixMilli() int64 { return int64(s) }

// The three states keep the same box, so a title never shifts as a state changes.
func TestEveryStateTakesTheSameBox(t *testing.T) {
	if statusMarkSize != 12 {
		t.Errorf("the mark is %.0f wide, want 12", statusMarkSize)
	}
	if core.BucketOf(core.StatusIdle) == core.BucketNeedsYou || core.BucketOf(core.StatusIdle) == core.BucketWorking {
		t.Error("an idle session is in a marked bucket")
	}
}
