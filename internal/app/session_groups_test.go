package app

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

type groupFixture struct{}

func (groupFixture) Caps() core.Cap                                                { return core.CapList | core.CapRead }
func (groupFixture) Close() error                                                  { return nil }
func (groupFixture) Transcript(context.Context, string, int) ([]core.Event, error) { return nil, nil }
func (groupFixture) List(context.Context) ([]core.Session, error) {
	return []core.Session{
		{ID: "need", Title: "Pending approval", Status: core.StatusBlocked, Pending: 1, Updated: time.Unix(5, 0)},
		{ID: "recent", Title: "Recent conversation", Status: core.StatusIdle, Updated: time.Unix(50, 0)},
		{ID: "pin", Title: "Older pinned", Status: core.StatusIdle, Updated: time.Unix(1, 0)},
	}, nil
}

func TestGroupFilterCompositionPriorityAndSelection(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	for _, id := range []core.SourceID{"A", "B"} {
		a.client.Add(t.Context(), core.Source{ID: id, Kind: core.KindHermes, Name: "Same name"}, func(core.Source) (adapter.Adapter, error) { return groupFixture{}, nil })
	}
	deadline := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 6 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(a.client.Sessions()) != 6 {
		t.Fatal("missing fixture sessions")
	}
	id, err := a.localGroups().Create("Work")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []core.SessionKey{{Source: "A", ID: "need"}, {Source: "A", ID: "pin"}, {Source: "A", ID: "recent"}} {
		if err := a.localGroups().Assign(id, key, true); err != nil {
			t.Fatal(err)
		}
	}
	a.local.Update(core.SessionKey{Source: "A", ID: "pin"}, func(s *store.SessionLocal) { s.Pinned = true; s.Draft = "KEEP A" })
	a.selected = core.SessionKey{Source: "B", ID: "recent"}
	a.hasSel = true
	a.composer = "KEEP B"
	selected := a.selected
	a.sidebarNav.group = id
	groups := a.filteredGroups()
	if len(groups[0].Rows) != 1 || groups[0].Rows[0].Session.ID != "need" {
		t.Fatal("needs priority changed")
	}
	if len(groups[2].Rows) != 2 || groups[2].Rows[0].Session.ID != "pin" {
		t.Fatal("pin priority changed")
	}
	a.sidebarNav.drafts = true
	groups = a.filteredGroups()
	if len(groups[0].Rows) != 0 || len(groups[2].Rows) != 1 {
		t.Fatal("draft filter not combined")
	}
	a.sidebarNav.source = "B"
	groups = a.filteredGroups()
	for _, g := range groups {
		if len(g.Rows) != 0 {
			t.Fatal("source isolation failed")
		}
	}
	if a.selected != selected || a.composer != "KEEP B" {
		t.Fatal("filter changed selection/draft")
	}
	// Global pending navigation remains independent of local group/source filters.
	keys := a.needsSessions()
	if len(keys) != 2 {
		t.Fatal("pending navigation restricted", keys)
	}
	before := a.local.All()
	a.openGroupManager(core.SessionKey{Source: "A", ID: "pin"})
	a.send()
	if a.selected != selected || a.composer != "KEEP B" || !reflect.DeepEqual(a.local.All(), before) {
		t.Fatal("manager sent/changed local drafts")
	}
	a.resetSidebarFilters()
	if a.sidebarNav.group != "" {
		t.Fatal("reset retained group filter")
	}
}
func TestGroupMatchesMultiMembershipAndUngrouped(t *testing.T) {
	k := core.SessionKey{Source: "A", ID: "same"}
	other := core.SessionKey{Source: "B", ID: "same"}
	groups := []store.SessionGroup{{ID: "one", Members: []core.SessionKey{k}}, {ID: "two", Members: []core.SessionKey{k}}}
	for _, id := range []string{"", "one", "two"} {
		if !groupMatches(groups, id, k) {
			t.Fatal(id)
		}
	}
	if groupMatches(groups, ungroupedFilter, k) || groupMatches(groups, "one", other) || !groupMatches(groups, ungroupedFilter, other) {
		t.Fatal("membership isolation")
	}
}
