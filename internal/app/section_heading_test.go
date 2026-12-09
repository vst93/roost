package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// The section heading is a chapter label, not an entry.
//
// Measured on a real render before this rule existed, in the sidebar the user
// reported: the count sat nine points from the name, in the same size, weight
// and ink, so "Terminal 4" read as one word. The distance from the first
// group's last row to the second group's heading was two points more than the
// row pitch, so the two groups read as one run of rows. And the heading's
// centre sat 33 points from its own first row, less than the row pitch, so the
// heading did not own the space above the rows it labels.
//
// The rules below are the ones that made it a label. They read geometry, not
// pixels, because the heading's block has asymmetric padding and inferring its
// edges from ink would be a guess.
func TestSectionHeadingReadsAsAChapterNotARow(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "herdr"},
		func(core.Source) (adapter.Adapter, error) { return sectionHeaderFixture{}, nil })
	waitForApp(t, a, func() bool { return len(a.client.Sessions()) == 6 })
	a.setInventory(inventoryHerdr)
	a.sidebarNav.grouping = groupPaneType
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	// The two headings this fixture draws: four terminals, two conversations.
	terminal, ok := tt.Find("Terminal")
	if !ok {
		t.Fatalf("no terminal heading: %v", tt.Texts())
	}
	conversations, ok := tt.Find("Conversations")
	if !ok {
		t.Fatalf("no conversations heading: %v", tt.Texts())
	}

	// A heading is shorter than a row. The block was the row's height before,
	// which is what made the two read as siblings.
	if terminal.H >= RowHeight {
		t.Errorf("the heading is %.1f high, not shorter than a %.1f row", terminal.H, RowHeight)
	}

	// Groups are separated by more than the rows inside them. The gap belongs
	// above a heading, so the heading sits with the rows it labels.
	lastRow, lastOK := tt.Find("v@vdeMacBook-Pro:~/Code/goProgram/r...")
	firstRow, firstOK := tt.Find("π - yq")
	if !lastOK || !firstOK || lastRow.W <= 0 || firstRow.W <= 0 {
		t.Fatalf("the fixture's rows are missing: last=%v first=%v", lastRow, firstRow)
	}
	groupGap := conversations.Y - (lastRow.Y + lastRow.H)
	if groupGap <= Space12 {
		t.Errorf("the gap between groups is %.1f, want more than %.1f", groupGap, Space12)
	}
	// ...and a heading sits closer to its own rows than to the group above it,
	// so it belongs to the rows below rather than floating between two groups.
	ownGap := firstRow.Y - (conversations.Y + conversations.H)
	if ownGap >= groupGap {
		t.Errorf("the heading is %.1f from its own rows and %.1f from the group above; it belongs to neither",
			ownGap, groupGap)
	}
	if ownGap < 0 {
		t.Errorf("the heading overlaps its first row by %.1f", -ownGap)
	}
}

// The count is a fact about the section, so it sits at the far end of the
// heading's block rather than inside the name. Pressed against the name in the
// same ink it read as one word, "Terminal4".
func TestSectionCountSitsAtTheFarEnd(t *testing.T) {
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "herdr"},
		func(core.Source) (adapter.Adapter, error) { return sectionHeaderFixture{}, nil })
	waitForApp(t, a, func() bool { return len(a.client.Sessions()) == 6 })
	a.setInventory(inventoryHerdr)
	a.sidebarNav.grouping = groupPaneType
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()

	heading, ok := tt.Find("Terminal")
	if !ok {
		t.Fatalf("no terminal heading: %v", tt.Texts())
	}
	count, ok := tt.Find("4")
	if !ok {
		t.Fatalf("no count on the terminal heading: %v", tt.Texts())
	}
	// The count ends at the block's right padding, not after the name. That is
	// the whole point: a number about the section belongs at the far end of the
	// line, where it reads as a count rather than as the rest of the word.
	wantRight := heading.X + heading.W - Space16
	if got := count.X + count.W; absF(got-wantRight) > 1 {
		t.Errorf("the count ends at %.1f, want the block's right padding at %.1f", got, wantRight)
	}
	// It is also clear of the name: the name starts after the chevron, and the
	// count is nowhere near it.
	nameLeft := heading.X + Space16 + 10 + Space8
	if count.X <= nameLeft+Space8 {
		t.Errorf("the count starts at %.1f, pressed against the name at %.1f", count.X, nameLeft)
	}
}

func absF(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
