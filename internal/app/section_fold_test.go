package app

import (
	"image"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"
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

// A heading's item carries its fold state. The list keeps a row whose item did
// not change, so a heading without it kept the old chevron after a click until
// the list was rebuilt by another page; every grouped inventory shares this.
func TestSectionHeadingItemCarriesItsFoldState(t *testing.T) {
	a := searchScopeTestApp(t)
	a.setInventory(inventoryHermes)
	a.sidebarNav.grouping = groupStatus
	before := a.sidebarItems()
	heading := -1
	for i, item := range before {
		if item.header {
			heading = i
			break
		}
	}
	if heading < 0 {
		t.Fatalf("no bucket heading: %+v", before)
	}
	a.toggleSection(before[heading])
	after := a.sidebarItems()
	if len(after) == 0 || !after[0].header {
		t.Fatalf("the folded list lost its heading: %+v", after)
	}
	if reflect.DeepEqual(before[heading], after[0]) {
		t.Fatal("the heading item did not change when it folded; the list would keep the old chevron")
	}
	if !after[0].closed {
		t.Fatal("the folded heading item does not carry its closed state")
	}
}

// On a phone the heading's chevron is always drawn, so a fold has to redraw it
// at once: the rows below disappear and the arrow turns without leaving the
// list. Only the trailing strip of the heading is sampled, relative to the
// heading itself, so a row that merely shifted does not pass for one whose
// arrow turned.
func TestPhoneSectionHeadingChevronTurnsOnClick(t *testing.T) {
	a := sectionHeadingApp(t)
	a.sidebarNav.grouping = groupStatus
	a.platform = "ios"
	a.showSessionList()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	tt.Frame()
	title := S("bucket.needsYou")
	sample := func() (*image.RGBA, image.Rectangle) {
		// Park the pointer away and let the hover wash settle, so the only
		// thing that can change the strip is the chevron.
		tt.MoveTo(ui.Point{X: 4, Y: 4})
		tt.Advance(MotionDuration * 3)
		tt.Frame()
		r, ok := tt.Find(title)
		if !ok {
			t.Fatalf("no heading on the phone list: %v", tt.Texts())
		}
		box := image.Rect(int(r.X+r.W-60), int(r.Y), int(r.X+r.W), int(r.Y+r.H))
		return cloneImage(tt.Image()), box
	}
	before, box := sample()
	if err := tt.Click(title); err != nil {
		t.Fatal(err)
	}
	after, afterBox := sample()
	if box.Dx() != afterBox.Dx() || box.Dy() != afterBox.Dy() {
		t.Fatalf("the heading's size changed: %v -> %v", box, afterBox)
	}
	changed := 0
	for dy := 0; dy < box.Dy(); dy++ {
		for dx := 0; dx < box.Dx(); dx++ {
			if before.RGBAAt(box.Min.X+dx, box.Min.Y+dy) != after.RGBAAt(afterBox.Min.X+dx, afterBox.Min.Y+dy) {
				changed++
			}
		}
	}
	if changed == 0 {
		t.Fatal("the heading's chevron did not change after folding the section")
	}
}
