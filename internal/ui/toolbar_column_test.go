package ui

import (
	"strings"
	"testing"
)

// Two views of one pane keep their toolbar in the same place (M252-U18).
//
// The conversation's toolbar (back / refresh / terminal) sits at the pane's
// edge; the terminal's own (back / pause / refresh / copy) sat inside the
// 760-point reading column for one round, on the argument that a terminal's
// buttons belong on the axis of the row a person types into. The argument was
// wrong about what a person sees: the same two controls — Back and Refresh, in
// that order — moved ~36 points to the right the instant the terminal switch
// was pressed, and moved back on Back. Pressing a switch is not supposed to
// move the button next to the one you pressed.
//
// The rule: a toolbar belongs to the pane, so it is drawn *outside* the column
// that caps the reading measure. The gate reads the source the same way the
// window lays it out — the innermost block around the Back control must not be
// the block that declares `maxWidth: theme.columnWidth`.

// columnRef is what a view writes to take the reading measure; a toolbar drawn
// inside that block is drawn inside the column.
const columnRef = "maxWidth: theme.columnWidth"

// toolbarColumnProblems is the rule; the gate and its fixtures read one copy.
func toolbarColumnProblems(name, src string) []string {
	back := strings.Index(src, "icons.GlyphLabel(icons.back")
	if back < 0 {
		return []string{name + ": no Back control (`icons.GlyphLabel(icons.back`) — the toolbar this rule is about is gone"}
	}
	tok := strings.Index(src, columnRef)
	if tok < 0 {
		// The column itself is terminalColumnProblems' subject; there is no
		// column here to be inside of.
		return nil
	}
	// The block that declares the measure, and the extent it covers. Asking the
	// *innermost* block around the Back control would answer "the toolbar Row",
	// which never holds a `maxWidth` — the question is whether the column that
	// does hold one wraps the button, however deep.
	start, end := blockRange(src, tok)
	if start >= 0 && back > start && back < end {
		return []string{name + ": the Back control is inside the `" + columnRef + "` column — switching between the two views of this pane moves it sideways"}
	}
	return nil
}

// blockRange is the innermost `{ ... }` around `at`, as byte offsets.
func blockRange(src string, at int) (int, int) {
	var stack []int
	for i := 0; i < len(src) && i < at; i++ {
		switch src[i] {
		case '{':
			stack = append(stack, i)
		case '}':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if len(stack) == 0 {
		return -1, -1
	}
	start := stack[len(stack)-1]
	depth := 0
	for i := start; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return start, i
			}
		}
	}
	return start, len(src)
}

func TestBothPanesPutTheirToolbarOutsideTheColumn(t *testing.T) {
	for _, f := range []string{"app/transcript.asuka", "app/terminalview.asuka"} {
		for _, p := range toolbarColumnProblems(f, appSource(t, f)) {
			t.Error(p)
		}
	}
}

// The gate can fail. Without this, an edit that moved the toolbar back into the
// column and an edit that broke the reader look the same: green.
func TestTheToolbarGateCanFail(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "the toolbar is inside the reading column",
			src: `component X() {
  Column {
    maxWidth: theme.columnWidth
    Row {
      icons.GlyphLabel(icons.back, tr.back()) { hit: 48 }
    }
  }
}`,
			want: "inside the",
		},
		{
			name: "the toolbar is at the pane's edge",
			src: `component X() {
  Column {
    Row {
      icons.GlyphLabel(icons.back, tr.back()) { hit: 48 }
    }
    Column {
      maxWidth: theme.columnWidth
    }
  }
}`,
			want: "",
		},
		{
			name: "the toolbar is gone",
			src:  `component X() { Column { maxWidth: theme.columnWidth } }`,
			want: "no Back control",
		},
	}
	for _, c := range cases {
		problems := toolbarColumnProblems("fixture", c.src)
		if c.want == "" {
			if len(problems) > 0 {
				t.Errorf("%s: expected no problem, got %v", c.name, problems)
			}
			continue
		}
		found := false
		for _, p := range problems {
			if strings.Contains(p, c.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: expected a problem containing %q, got %v", c.name, c.want, problems)
		}
	}
}
