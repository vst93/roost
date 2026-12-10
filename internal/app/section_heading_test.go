package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func sectionHeadingTestApp(t *testing.T) *ui.Tester {
	t.Helper()
	a := sectionHeadingApp(t)
	a.setInventory(inventoryHerdr)
	a.sidebarNav.grouping = groupPaneType
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	return tt
}

// sectionHeadingApp is the window behind both heading tests: a herdr source with
// four terminals and two conversations, and the demo conversations beside it.
func sectionHeadingApp(t *testing.T) *App {
	t.Helper()
	a := newTest(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "herdr", Kind: core.KindHerdrTUI, Name: "herdr"},
		func(core.Source) (adapter.Adapter, error) { return sectionHeaderFixture{}, nil })
	waitForApp(t, a, func() bool { return len(a.client.Sessions()) >= 6 })
	return a
}

// A section heading hangs outside the rows it labels.
//
// This is the one alignment a reader sees without counting points, and it is
// the thing three earlier attempts got wrong. The heading used to start on the
// row's own left edge, which made it one more left edge in a column of them;
// then it gained a chevron and a count and started eighteen points *inside* the
// rows it labels, so the bracket sat to the right of what it bracketed and the
// whole list read as ragged.
//
// The rule: the heading's name starts further out than a row's title, and the
// heading's count ends on the same column as a row's metadata. Two edges, both
// on purpose.
func TestSectionHeadingHangsOutsideItsRows(t *testing.T) {
	tt := sectionHeadingTestApp(t)
	heading, ok := tt.Find("Terminal")
	if !ok {
		t.Fatalf("no heading: %v", tt.Texts())
	}
	row, ok := tt.Find("v@vdeMacBook-Pro:~")
	if !ok {
		t.Fatalf("no row: %v", tt.Texts())
	}
	if row.X <= heading.X {
		t.Errorf("the heading's name starts at %.1f, inside the row's title at %.1f; the bracket must hang outside",
			heading.X, row.X)
	}
	// One step of the spacing scale, not a hairline: a stagger a person cannot
	// see is the same as no stagger, and 4 would be indistinguishable from a
	// rendering difference.
	if stagger := row.X - heading.X; stagger < Space8 {
		t.Errorf("the heading hangs %.1f outside its rows, want at least %.1f", stagger, Space8)
	}
}

// A herdr row is drawn from herdr's own layout, so its right edge is the layout's
// and not this window's. The heading's count therefore ends where the heading ends,
// and a row whose config asks for one field has no trailing column to align to.
// That is not ragged: it is a list whose rows are not this window's to compose.
func TestHerdrRowsFollowTheRuntimeLayout(t *testing.T) {
	tt := sectionHeadingTestApp(t)
	// The fixture's default agent layout is [state, workspace, tab] then [agent],
	// and the space layout is [state, workspace] then [branch, git_status]. Every
	// row shows its workspace, because both layouts name it.
	if !tt.HasText("roost") {
		t.Fatalf("the rows do not show the workspace the layouts ask for: %v", tt.Texts())
	}
	// A row's title is still its own: four terminals of one workspace would
	// otherwise be four identical lines.
	for _, title := range []string{"v@vdeMacBook-Pro:~", "tar-cachyos-v: roost", "go tool mygo dev"} {
		if !tt.HasText(title) {
			t.Errorf("the row %q has no title of its own", title)
		}
	}
}

// Groups are separated by more than the rows inside them, and a heading sits
// closer to its own rows than to the group above, so it belongs to the rows
// below rather than floating between two groups.
func TestSectionHeadingSeparatesGroups(t *testing.T) {
	tt := sectionHeadingTestApp(t)
	lastRow, ok1 := tt.Find("v@vdeMacBook-Pro:~/Code/goProgram/r...")
	heading, ok2 := tt.Find("Conversations")
	firstRow, ok3 := tt.Find("π - yq")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("the fixture's rows are missing: %t %t %t", ok1, ok2, ok3)
	}
	groupGap := heading.Y - (lastRow.Y + lastRow.H)
	if groupGap <= Space12 {
		t.Errorf("the gap between groups is %.1f, want more than %.1f", groupGap, Space12)
	}
	if ownGap := firstRow.Y - (heading.Y + heading.H); ownGap >= groupGap {
		t.Errorf("the heading is %.1f from its own rows and %.1f from the group above; it belongs to neither",
			ownGap, groupGap)
	}
}

// A heading is a label, not an entry: it is shorter than a row, so the two
// cannot read as siblings.
func TestSectionHeadingIsShorterThanARow(t *testing.T) {
	tt := sectionHeadingTestApp(t)
	heading, ok := tt.Find("Terminal")
	if !ok {
		t.Fatalf("no heading: %v", tt.Texts())
	}
	if heading.H >= RowHeight {
		t.Errorf("the heading is %.1f high, not shorter than a %.1f row", heading.H, RowHeight)
	}
}

func absF(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
