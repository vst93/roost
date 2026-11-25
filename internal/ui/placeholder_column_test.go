package ui

import (
	"strings"
	"testing"
)

// The first screen and the second screen start on the same column (M259-V11).
//
// The right pane before a conversation is picked draws `Pick a session`, a hint
// and the hub's URL/token form. It was drawn at the pane's own top-left corner
// at full width, while everything from the transcript's title down lives in a
// 760-point column in the middle of the pane (M249-U15). Pressing a row
// therefore moved the words a whole margin to the right, and the hub's URL field
// was ~950 points wide — a line nobody reads to the end.
//
// The rule is one column, not two numbers: the empty pane's block declares the
// same `maxWidth: theme.columnWidth` and centres itself (`alignSelf: .center`),
// and both halves of that block — the placeholder and the connection form — are
// drawn inside it. `DeskPlaceholder` itself owns neither measurement, so a later
// edit cannot give the empty state a second width that disagrees with this one.

const placeholderCall = "DeskPlaceholder { page: page }"
// The call, not the component's own declaration (`component ConnectForm {`),
// which is what a bare token would find first.
const attachCall = "ConnectForm {"
const attachDecl = "component ConnectForm"

// emptyPaneProblems is the rule; the gate and its fixtures read one copy.
func emptyPaneProblems(name, src string) []string {
	var problems []string
	if i := strings.Index(src, placeholderCall); i < 0 {
		return []string{name + ": no `" + placeholderCall + "` in the window — the empty pane this rule is about is gone"}
	}
	// The column the transcript is read in is the reference; the empty pane has
	// to declare the same measure. Both names are found by token so that a
	// literal 760 is not accepted by either half.
	colStart, colEnd := -1, -1
	for at := 0; ; {
		j := strings.Index(src[at:], columnRef)
		if j < 0 {
			break
		}
		j += at
		start, end := blockRange(src, j)
		// Only the block that wraps the placeholder is this rule's subject: the
		// transcript's own column also declares the measure.
		if p := strings.Index(src, placeholderCall); start >= 0 && p > start && p < end {
			colStart, colEnd = start, end
			if !strings.Contains(src[start:end], "alignSelf: .center") {
				problems = append(problems, name+": the empty pane takes the reading measure but does not centre itself (`alignSelf: .center`) — the block sits on the pane's left edge again")
			}
			break
		}
		at = j + len(columnRef)
	}
	if colStart < 0 {
		problems = append(problems, name+": the empty pane's placeholder is not drawn inside a `"+columnRef+"` column — the first screen and the conversation then start on different columns")
	}
	if colStart >= 0 {
		// Both halves of the block are inside it. The form is the half a later
		// edit is most likely to move back out (it "belongs to the hub", not to
		// the reading column), and a form back at full width would be the same
		// defect in the other half.
		if !strings.Contains(src[colStart:colEnd], attachCall) {
			if strings.Contains(src, attachDecl) {
				problems = append(problems, name+": the connection form is outside the reading column — it spans the whole pane")
			} else {
				problems = append(problems, name+": no `"+attachCall+"` — the other half of this pane is missing")
			}
		}
	}
	return append(problems, placeholderOwnsNoMeasure(name, src)...)
}

// placeholderOwnsNoMeasure: `DeskPlaceholder` is a block inside that column, so
// it must not carry a width of its own or grow to fill the pane (a growing block
// pushes the hub's form to the bottom of the window).
//
// Comments are stripped first: the block's own comment names the measurement it
// does not take ("see the maxWidth wrapper"), and a rule that reads prose would
// fail on the sentence explaining it.
func placeholderOwnsNoMeasure(name, src string) []string {
	body := stripComments(componentBody(src, "component DeskPlaceholder"))
	if body == "" {
		return []string{name + ": no `component DeskPlaceholder` body"}
	}
	var problems []string
	for _, bad := range []struct{ tok, why string }{
		{"grow:", "grows to fill the pane — the block under it is pushed to the window's bottom"},
		{"maxWidth:", "declares a measure of its own — the column around it is the one that decides where words start"},
		{"alignSelf:", "centres itself — its column already does, and two centrings are two rules"},
	} {
		if strings.Contains(body, bad.tok) {
			problems = append(problems, name+": `DeskPlaceholder` "+bad.why)
		}
	}
	return problems
}

// stripComments drops `// …` to the end of each line, leaving the code.
func stripComments(src string) string {
	var out []string
	for _, line := range strings.Split(src, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// componentBody returns the innermost `{ ... }` of the named component, numeric
// literals included, so the rule can read what the block declares.
func componentBody(src, decl string) string {
	at := strings.Index(src, decl)
	if at < 0 {
		return ""
	}
	brace := strings.Index(src[at+len(decl):], "{")
	if brace < 0 {
		return ""
	}
	start, end := blockRange(src, at+len(decl)+brace+1)
	if start < 0 {
		return ""
	}
	return src[start:end]
}

func TestTheEmptyPaneStandsOnTheReadingColumn(t *testing.T) {
	src := appSource(t, "app/app.asuka")
	for _, p := range emptyPaneProblems("app/app.asuka", src) {
		t.Error(p)
	}
	// The transcript's column is the reference this rule borrows; if that ever
	// stops being the token, both halves of this test would be reading nothing.
	if !strings.Contains(appSource(t, "app/transcript.asuka"), columnRef) {
		t.Error("app/transcript.asuka no longer declares `" + columnRef + "` — the column this rule compares against is gone")
	}
}

// The gate can fail. Without these, "the empty pane moved back to the corner"
// and "the reader broke" look the same: green.
func TestTheEmptyPaneGateCanFail(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "the block sits at the pane's corner",
			src: `component Roost() {
  Column {
    if empty {
      DeskPlaceholder { page: page }
      ConnectForm {
        url: u
      }
    }
  }
}
component DeskPlaceholder {
  Column { width: 100%; gap: theme.space16 }
}`,
			want: "is not drawn inside a",
		},
		{
			name: "the block takes the measure but does not centre itself",
			src: `component Roost() {
  Column {
    if empty {
      Column {
        width: 100%
        maxWidth: theme.columnWidth
        DeskPlaceholder { page: page }
        ConnectForm { url: u; token: t }
      }
    }
  }
}
component DeskPlaceholder {
  Column { width: 100%; gap: theme.space16 }
}`,
			want: "does not centre itself",
		},
		{
			name: "the form stayed at full width",
			src: `component Roost() {
  Column {
    if empty {
      Column {
        maxWidth: theme.columnWidth
        alignSelf: .center
        DeskPlaceholder { page: page }
      }
      ConnectForm { url: u; token: t }
    }
  }
}
component DeskPlaceholder {
  Column { width: 100%; gap: theme.space16 }
}
component ConnectForm {
  Column { width: 100% }
}`,
			want: "outside the reading column",
		},
		{
			name: "the control for a form that was never drawn",
			src: `component Roost() {
  Column {
    if empty {
      Column {
        maxWidth: theme.columnWidth
        alignSelf: .center
        DeskPlaceholder { page: page }
      }
    }
  }
}
component DeskPlaceholder {
  Column { width: 100%; gap: theme.space16 }
}`,
			want: "the other half of this pane is missing",
		},
		{
			name: "the placeholder grew to fill the pane",
			src: `component Roost() {
  Column {
    if empty {
      Column {
        maxWidth: theme.columnWidth
        alignSelf: .center
        DeskPlaceholder { page: page }
        ConnectForm { url: u; token: t }
      }
    }
  }
}
component DeskPlaceholder {
  Column { width: 100%; grow: 1; gap: theme.space16 }
}`,
			want: "grows to fill the pane",
		},
		{
			name: "the control: the empty pane is one centred column",
			src: `component Roost() {
  Column {
    if empty {
      Column {
        width: 100%
        maxWidth: theme.columnWidth
        alignSelf: .center
        DeskPlaceholder { page: page }
        ConnectForm { url: u; token: t }
      }
    }
  }
}
component DeskPlaceholder {
  Column { width: 100%; gap: theme.space16 }
}`,
			want: "",
		},
	}
	for _, c := range cases {
		problems := emptyPaneProblems("fixture", c.src)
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
