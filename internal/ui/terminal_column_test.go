package ui

import (
	"strings"
	"testing"
)

// The terminal view is the same reading column as the conversation
// (docs/DESIGN.md §3, M250-U16).
//
// M248-U14 gave `TranscriptPane` the 760-point column and M249-U15 measured it
// in a real window. `TerminalView` was left out: pressing the terminal switch
// replaced a 760-point paragraph with monospace across the whole right pane
// (~950 points, ~130 characters a line at 12pt mono), and the typing row
// underneath sat 52 points wider on each side than the composer that had just
// been there. The switch is supposed to change what the pane shows, not how
// wide it is.
//
// The rule is written once, in the theme, and this gate holds the view to it:
// the token exists, the terminal's outer column takes it, that column is
// centred rather than hugging the left edge, and the monospace screen is drawn
// inside it rather than above it.

// terminalColumnProblems is the rule; the gate and its fixtures read one copy.
func terminalColumnProblems(view, themeSrc string) []string {
	var problems []string
	if !strings.Contains(themeSrc, columnToken) {
		problems = append(problems, "app/theme/theme.asuka does not declare `"+columnToken+"` (docs/DESIGN.md §3)")
	}
	if !strings.Contains(view, "maxWidth: theme.columnWidth") {
		problems = append(problems, "TerminalView has no `maxWidth: theme.columnWidth` — the screen runs the pane's full width")
	}
	if !strings.Contains(view, "alignSelf: .center") {
		problems = append(problems, "the terminal column is not centred (`alignSelf: .center`) — it would hug the left edge")
	}
	// The mono screen has to be *inside* the column. A `maxWidth` on some other
	// block in this file (a caption, a card) would satisfy the checks above
	// while the thing a person reads still spans the pane.
	col := strings.Index(view, "maxWidth: theme.columnWidth")
	screen := strings.Index(view, "font: theme.monoFont()")
	switch {
	case col < 0:
		// Already reported above.
	case screen < 0:
		problems = append(problems, "no monospace screen text (`font: theme.monoFont()`) — the screen this rule is about is gone")
	case screen < col:
		problems = append(problems, "the monospace screen is drawn above the column, so it is outside it")
	}
	// One measure, one owner: a literal here is a width no token change reaches.
	for _, l := range strings.Split(view, "\n") {
		line := strings.TrimSpace(l)
		if strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "maxWidth: ") && !strings.Contains(line, "theme.") {
			problems = append(problems, "TerminalView sets a literal width: `"+line+"` — ask theme for the measure")
		}
	}
	return problems
}

func TestTheTerminalIsTheSameColumnAsTheConversation(t *testing.T) {
	view := funcBody(t, appSource(t, "app/terminalview.asuka"), "component TerminalView(", "app/terminalview.asuka")
	themeSrc := appSource(t, "app/theme/theme.asuka")
	for _, p := range terminalColumnProblems(view, themeSrc) {
		t.Error(p)
	}
}

// The gate can fail. Without this, an edit that deleted the rule and an edit
// that broke the reader look the same: green.
func TestTheTerminalColumnGateCanFail(t *testing.T) {
	view := funcBody(t, appSource(t, "app/terminalview.asuka"), "component TerminalView(", "app/terminalview.asuka")
	themeSrc := appSource(t, "app/theme/theme.asuka")

	cases := []struct {
		name  string
		view  string
		theme string
		want  string
	}{
		{
			name:  "the screen takes the pane's full width again",
			view:  strings.Replace(view, "maxWidth: theme.columnWidth", "width: 100%", 1),
			theme: themeSrc,
			want:  "no `maxWidth: theme.columnWidth`",
		},
		{
			name:  "the measure is a literal in the view",
			view:  strings.Replace(view, "maxWidth: theme.columnWidth", "maxWidth: 760", 1),
			theme: themeSrc,
			want:  "literal width",
		},
		{
			name:  "the column is not centred",
			view:  strings.Replace(view, "alignSelf: .center", "alignSelf: .start", 1),
			theme: themeSrc,
			want:  "not centred",
		},
		{
			name:  "the token is gone from the theme",
			view:  view,
			theme: strings.Replace(themeSrc, columnToken, "pub let columnWidth = 900.0", 1),
			want:  "does not declare",
		},
	}
	for _, c := range cases {
		problems := terminalColumnProblems(c.view, c.theme)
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
