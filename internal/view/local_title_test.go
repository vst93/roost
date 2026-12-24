package view

import (
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

// A sidebar row's name is the runtime's own title: roost keeps no local
// override, and a stale local title in an older local store changes nothing.
func TestSidebarTitlesComeFromTheRuntime(t *testing.T) {
	sessions := []core.Session{
		{Source: "A", ID: "same", Title: "Runtime A", Status: core.StatusIdle, Updated: time.Unix(10, 0)},
		{Source: "B", ID: "same", Title: "Runtime B", Status: core.StatusIdle, Updated: time.Unix(20, 0)},
		{Source: "A", ID: "needs", Title: "Ask", Status: core.StatusBlocked, Pending: 1, Updated: time.Unix(1, 0)},
	}
	project := func(k core.SessionKey) LocalState {
		if k.Source == "A" && k.ID == "same" {
			return LocalState{Pinned: true}
		}
		return LocalState{}
	}
	got := Sidebar(sessions, project)
	if got[0].Rows[0].Session.ID != "needs" || got[2].Rows[0].Session.Source != "A" || got[2].Rows[0].Title != "Runtime A" || got[2].Rows[1].Title != "Runtime B" {
		t.Fatalf("sidebar = %+v", got)
	}
	if !got[2].Rows[0].Pinned {
		t.Fatal("pin lost")
	}
}
