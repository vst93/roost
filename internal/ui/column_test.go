package ui

import (
	"strings"
	"testing"
)

// The reading column (docs/DESIGN.md §3, M248-U14).
//
// §3 says the transcript's content column is "max-width: 760，左右留白自动；窗口
// 窄于 900 时取消居中". That was implemented in the Go/uitest window (M3-H3, a
// `Row{Justify: JustifyCenter}` around a 760-wide `Column`) and did not survive
// the Asuka rewrite: the conversation drew at the full width of the right pane,
// so a 1280-point window set 15pt prose in ~950-point lines — every paragraph
// read by swiping to the left edge and back.
//
// A number that lives only in a document is a number the next edit rolls back,
// which is what happened here once already. This gate holds three things: the
// measure is declared once in app/theme, the pane takes it from there, and the
// column is centred by `alignSelf` rather than by widening the toolbar above it.

const columnToken = "pub let columnWidth = 760.0"

// columnProblems is the rule; the gate and its own fixtures read one copy.
func columnProblems(pane, themeSrc string) []string {
	var problems []string
	if !strings.Contains(themeSrc, columnToken) {
		problems = append(problems, "app/theme/theme.asuka does not declare `"+columnToken+"` (docs/DESIGN.md §3)")
	}
	if !strings.Contains(pane, "maxWidth: theme.columnWidth") {
		problems = append(problems, "TranscriptPane has no `maxWidth: theme.columnWidth` — the conversation runs the pane's full width")
	}
	if !strings.Contains(pane, "alignSelf: .center") {
		problems = append(problems, "the reading column is not centred (`alignSelf: .center`) — it would hug the left edge")
	}
	// The title is the top of the column, not a caption above it: if it fell
	// outside, the pane would have one width for its heading and another for the
	// text, which is the layout this round is removing.
	at := strings.Index(pane, "maxWidth: theme.columnWidth")
	title := strings.Index(pane, "font: theme.titleFont()")
	if at >= 0 && title >= 0 && title < at {
		problems = append(problems, "the session title is drawn above the reading column instead of inside it")
	}
	// One measure, one owner: a literal here is a width no token change reaches.
	for _, l := range strings.Split(pane, "\n") {
		line := strings.TrimSpace(l)
		if strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "maxWidth: ") && !strings.Contains(line, "theme.") {
			problems = append(problems, "TranscriptPane sets a literal width: `"+line+"` — ask theme for the measure")
		}
	}
	return problems
}

func TestTheConversationIsOneReadingColumn(t *testing.T) {
	pane := funcBody(t, appSource(t, "app/transcript.asuka"), "component TranscriptPane(", "app/transcript.asuka")
	themeSrc := appSource(t, "app/theme/theme.asuka")
	for _, p := range columnProblems(pane, themeSrc) {
		t.Error(p)
	}
}

// The gate has teeth: each rule is broken on purpose and must go red.
func TestTheColumnGateCanFail(t *testing.T) {
	pane := funcBody(t, appSource(t, "app/transcript.asuka"), "component TranscriptPane(", "app/transcript.asuka")
	themeSrc := appSource(t, "app/theme/theme.asuka")

	cases := []struct {
		name  string
		pane  string
		theme string
		want  string
	}{
		{
			name:  "the column takes the pane's full width again",
			pane:  strings.Replace(pane, "maxWidth: theme.columnWidth", "width: 100%", 1),
			theme: themeSrc,
			want:  "no `maxWidth: theme.columnWidth`",
		},
		{
			name:  "the column is not centred",
			pane:  strings.Replace(pane, "alignSelf: .center", "alignSelf: .start", 1),
			theme: themeSrc,
			want:  "not centred",
		},
		{
			name:  "the measure is a literal in the view",
			pane:  strings.Replace(pane, "maxWidth: theme.columnWidth", "maxWidth: 760", 1),
			theme: themeSrc,
			want:  "literal width",
		},
		{
			name:  "the token is gone from the theme",
			pane:  pane,
			theme: strings.Replace(themeSrc, columnToken, "pub let columnWidth = 900.0", 1),
			want:  "does not declare",
		},
	}
	for _, c := range cases {
		problems := columnProblems(c.pane, c.theme)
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
