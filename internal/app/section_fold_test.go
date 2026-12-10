package app

import (
	"testing"
)

// A section heading folds the section it labels. Every heading in the sidebar
// draws through one block, and the click has to reach the section's own state.
//
// The archive's groups are the case that broke: they carry no source, and the
// fold used to be chosen by asking whether the row had one. A group without a
// source went to the navigation's bucket map under an empty bucket, so the click
// wrote a key nothing ever read and the heading never closed. History groups by
// tool and by project is where a person meets it.
func TestHistorySectionHeadingFoldsItsGroup(t *testing.T) {
	for _, mode := range []struct {
		name string
		mode int
	}{{"tool", groupTool}, {"project", groupProject}} {
		t.Run(mode.name, func(t *testing.T) {
			a := searchScopeTestApp(t)
			a.setInventory(inventoryHistory)
			a.sidebarNav.grouping = mode.mode
			items := a.sidebarItems()

			heading := -1
			for i, item := range items {
				if item.header {
					heading = i
					break
				}
			}
			if heading < 0 {
				t.Fatalf("grouping by %s produced no heading: %+v", mode.name, items)
			}
			if items[heading].fold == nil {
				t.Fatal("a history heading has no fold key; its click would go nowhere")
			}
			// The heading must be followed by its rows, not by another heading:
			// otherwise there is nothing to fold and the test proves nothing.
			if heading+1 >= len(items) || items[heading+1].header {
				t.Fatalf("the first heading labels no rows: %+v", items[:2])
			}
			key := *items[heading].fold

			a.toggleSection(items[heading])
			if !a.collapsedWorkspaces[key] {
				t.Fatal("clicking the heading did not fold the group")
			}
			folded := a.sidebarItems()
			if len(folded) != 1 || !folded[0].header {
				t.Fatalf("a folded group still lists rows: %+v", folded)
			}
			if !a.sectionClosed(folded[0]) {
				t.Fatal("the folded heading does not read as closed")
			}

			a.toggleSection(folded[0])
			if a.collapsedWorkspaces[key] {
				t.Fatal("clicking the heading again did not unfold the group")
			}
			if got := a.sidebarItems(); len(got) != len(items) {
				t.Fatalf("unfolding restored %d rows, want %d", len(got), len(items))
			}
		})
	}
}

// A status bucket still folds through the navigation's own map, which is what
// the explicit fold key must not take away.
func TestBucketSectionHeadingStillFolds(t *testing.T) {
	a := searchScopeTestApp(t)
	a.setInventory(inventoryHermes)
	a.sidebarNav.grouping = groupStatus
	items := a.sidebarItems()
	heading := -1
	for i, item := range items {
		if item.header {
			heading = i
			break
		}
	}
	if heading < 0 {
		t.Fatalf("no bucket heading: %+v", items)
	}
	if items[heading].fold != nil {
		t.Fatal("a status bucket carried a workspace fold key")
	}
	bucket := items[heading].group.Bucket
	a.toggleSection(items[heading])
	if !a.sidebarNav.collapsed[bucket] {
		t.Fatal("clicking a bucket heading did not fold it")
	}
	a.toggleSection(a.sidebarItems()[heading])
	if a.sidebarNav.collapsed[bucket] {
		t.Fatal("clicking a bucket heading again did not unfold it")
	}
}
