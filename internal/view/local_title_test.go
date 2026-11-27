package view

import (
	"reflect"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func TestLocalTitlesDoNotChangeIdentityPriorityOrActivity(t *testing.T) {
	sessions := []core.Session{
		{Source: "A", ID: "same", Title: "Runtime A", Status: core.StatusIdle, Updated: time.Unix(10, 0)},
		{Source: "B", ID: "same", Title: "Runtime B", Status: core.StatusIdle, Updated: time.Unix(20, 0)},
		{Source: "A", ID: "needs", Title: "Ask", Status: core.StatusBlocked, Pending: 1, Updated: time.Unix(1, 0)},
	}
	before := append([]core.Session(nil), sessions...)
	project := func(k core.SessionKey) LocalState {
		if k.Source == "A" && k.ID == "same" {
			return LocalState{Title: "Different name", Pinned: true}
		}
		return LocalState{}
	}
	got := Sidebar(sessions, project)
	if got[0].Rows[0].Session.ID != "needs" || got[2].Rows[0].Session.Source != "A" || got[2].Rows[0].Title != "Different name" {
		t.Fatal("alias changed priority/pin")
	}
	if got[2].Rows[0].Session.Title != "Runtime A" || got[2].Rows[1].Title != "Runtime B" || !reflect.DeepEqual(before, sessions) {
		t.Fatal("alias changed original/source identity")
	}
	newer := sessions[0]
	newer.Title = "New runtime title"
	if TitleWithLocal(newer, "Different name") != "Different name" || TitleWithLocal(newer, "") != "New runtime title" {
		t.Fatal("reset did not reflect latest runtime title")
	}
}
