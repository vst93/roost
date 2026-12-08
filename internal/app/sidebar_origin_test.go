package app

import (
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
)

// A scheduled job's run and a webhook's run are stored by Hermes as sessions
// that read like chats. Left in the list a person browses, they bury the
// conversations someone is waiting on. They are filtered out by default, and
// one choice away — never silently gone.

// originApp builds an app whose source reports origins: two conversations a
// person started and two runs a schedule or a webhook started.
func originApp(t *testing.T) *App {
	t.Helper()
	a := newTestWith(t, func(core.Source) (adapter.Adapter, error) {
		w := fake.New()
		w.SetOrigin("s1", core.OriginGUI)
		w.SetOrigin("s2", core.OriginGUI)
		w.SetOrigin("s3", core.OriginCron)
		w.SetOrigin("s4", core.OriginWebhook)
		return w, nil
	})
	waitSessions(t, a)
	return a
}

// rowIDs lists the session ids the sidebar shows, in order.
func rowIDs(a *App) []string {
	var ids []string
	for _, it := range a.sidebarItems() {
		if it.header || it.next {
			continue
		}
		ids = append(ids, it.row.Session.ID)
	}
	return ids
}

func hasID(ids []string, id string) bool {
	for _, got := range ids {
		if got == id {
			return true
		}
	}
	return false
}

// The default list is the conversations a person started.
func TestSidebarHidesAutomatedRunsByDefault(t *testing.T) {
	a := originApp(t)
	if a.sidebarNav.origin != originPeople {
		t.Fatalf("default origin filter = %d, want people only", a.sidebarNav.origin)
	}
	ids := rowIDs(a)
	if !hasID(ids, "s1") || !hasID(ids, "s2") {
		t.Fatalf("a person's conversations are missing from %v", ids)
	}
	if hasID(ids, "s3") || hasID(ids, "s4") {
		t.Fatalf("scheduled and webhook runs are in the default list: %v", ids)
	}
}

// Choosing "Scheduled" shows them, and only them: the filter is a view of the
// same data, not a second list that could disagree with it.
func TestSidebarCanShowOnlyAutomatedRuns(t *testing.T) {
	a := originApp(t)
	a.sidebarNav.origin = originAutomated
	ids := rowIDs(a)
	if !hasID(ids, "s3") || !hasID(ids, "s4") {
		t.Fatalf("automated runs are missing from %v", ids)
	}
	if hasID(ids, "s1") || hasID(ids, "s2") {
		t.Fatalf("a person's conversations are in the automated list: %v", ids)
	}
}

// "All" is the way to see everything, which is what makes hiding by default
// honest rather than lossy.
func TestSidebarCanShowEveryOrigin(t *testing.T) {
	a := originApp(t)
	a.sidebarNav.origin = originAll
	ids := rowIDs(a)
	for _, want := range []string{"s1", "s2", "s3", "s4"} {
		if !hasID(ids, want) {
			t.Fatalf("%s is missing from the unfiltered list %v", want, ids)
		}
	}
}

// A runtime that does not say what started a session must not have that
// session hidden: an unknown origin is a person's conversation, because hiding
// it would make a session disappear with nothing to explain it.
func TestSidebarKeepsSessionsWithNoReportedOrigin(t *testing.T) {
	a := newTestWith(t, func(core.Source) (adapter.Adapter, error) {
		w := fake.New()
		w.SetOrigin("s1", core.OriginCron)
		return w, nil
	})
	waitSessions(t, a)
	ids := rowIDs(a)
	if !hasID(ids, "s2") {
		t.Fatalf("a session with no reported origin was hidden: %v", ids)
	}
	if hasID(ids, "s1") {
		t.Fatalf("a scheduled run is in the default list: %v", ids)
	}
}

// The choice is a preference, so it survives a restart the way the other list
// choices do.
func TestOriginFilterIsRemembered(t *testing.T) {
	a := originApp(t)
	a.sidebarNav.origin = originAutomated
	a.saveSidebarPreferences(true)
	saved := a.settings.Get().Sidebar[sidebarPreferenceKey(inventoryHermes)]
	if saved.Origin != originAutomated {
		t.Fatalf("stored origin = %d, want %d", saved.Origin, originAutomated)
	}
	// A fresh window over the same settings file reads it back, which is what
	// "remembered" means: the preference is in the file, not in this window.
	b := &App{settings: a.settings}
	b.restoreSidebarPreferences()
	if got := b.inventoryFilters[inventoryHermes].origin; got != originAutomated {
		t.Fatalf("restored origin = %d, want %d", got, originAutomated)
	}
}

// Clearing the filters brings the default back, rather than leaving the list
// showing scheduled runs with no visible reason.
func TestClearFiltersRestoresPeopleOnly(t *testing.T) {
	a := originApp(t)
	a.sidebarNav.origin = originAll
	a.resetSidebarFilters()
	if a.sidebarNav.origin != originPeople {
		t.Fatalf("origin after clearing = %d, want people only", a.sidebarNav.origin)
	}
	if ids := rowIDs(a); hasID(ids, "s3") {
		t.Fatalf("a scheduled run survived clearing: %v", ids)
	}
}
