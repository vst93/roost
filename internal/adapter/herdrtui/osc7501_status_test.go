package herdrtui

import (
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestOSC7501ChildRecordsDoNotReplaceRootAgentState(t *testing.T) {
	a := New(Config{SourceID: "tui"})
	a.agentPanes["w1:p1"] = true
	notices := make(chan core.Notice, 2)
	a.watchEmit = func(n core.Notice) { notices <- n }

	a.handleOSC7501("w1:p1", OSC7501Report{State: "working", ID: "tool/1"})
	select {
	case n := <-notices:
		t.Fatalf("child report emitted notice: %+v", n)
	default:
	}
	a.handleOSC7501("w1:p1", OSC7501Report{State: "blocked", Msg: "approve"})
	select {
	case n := <-notices:
		if n.Session != "w1:p1" || n.Status != core.StatusBlocked || n.Message != "approve" {
			t.Fatalf("notice = %+v", n)
		}
	default:
		t.Fatal("root report emitted no notice")
	}
}
