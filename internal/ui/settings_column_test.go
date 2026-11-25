package ui

import (
	"strings"
	"testing"
)

// The settings form is read at the reading column (docs/DESIGN.md §3, M269-V13).
//
// The sheet fills the window: its groups were `width: 100%` inside a Scroll
// whose only horizontal number was the 24-point padding, so on a 1280-point
// window every field was 1232 points wide and every explanation (`lines: 3`)
// ran the whole way across. That is the same defect M259-V11 fixed in the empty
// pane, one screen over, and the answer is the same one: a form is read, so it
// stands on the column the transcript already uses — `theme.columnWidth`,
// centred, with `100%` still winning when the pane is narrower than the column.
//
// What this gate holds:
//
//	Group owns the measure and the centring, and keeps its `width: 100%` so a
//	narrow pane still fills;
//	Field, the block every input and explanation sits in, declares no measure of
//	its own — two owners of one width is how the two halves drift apart;
//	no literal width in the file: a number here is a measure no token change
//	reaches.
//
// The sheet's header row and its Save row stay on the pane's edges, and this
// gate does not ask them to move: they belong to the window, not to the
// paragraph (the same call M252-U18 made for the transcript's toolbar).

const settingsPath = "app/views/settings.asuka"

// settingsColumnProblems is the rule; the gate and its fixtures read one copy.
func settingsColumnProblems(name, src string) []string {
	var problems []string
	group := componentBody(src, "component Group")
	if group == "" {
		return []string{name + ": no `component Group` body — the form's groups are where this measure lives"}
	}
	if !strings.Contains(group, columnRef) {
		problems = append(problems, name+": the form's Group has no `"+columnRef+"` — every field spans the sheet's full width")
	}
	if !strings.Contains(group, "alignSelf: .center") {
		problems = append(problems, name+": the Group takes the measure but does not centre itself (`alignSelf: .center`) — the form hugs the sheet's left edge")
	}
	if !strings.Contains(group, "width: 100%") {
		problems = append(problems, name+": the Group lost `width: 100%` — a pane narrower than the column would shrink the form instead of filling it")
	}

	// One owner. A `maxWidth` inside Field (the block that wraps every input)
	// would be a second measure in the same form, and the two would disagree the
	// first time one of them moved.
	field := componentBody(src, "component Field")
	if field == "" {
		problems = append(problems, name+": no `component Field` body — the block every input sits in is gone")
	} else {
		for _, bad := range []struct{ tok, why string }{
			{"maxWidth:", "declares a measure of its own — the Group around it is the one that decides the form's width"},
			{"alignSelf:", "centres itself — its Group already does, and two centrings are two rules"},
		} {
			if strings.Contains(field, bad.tok) {
				problems = append(problems, name+": `Field` "+bad.why)
			}
		}
	}

	// A literal is a width no token change reaches (internal/ui/column_test.go's
	// rule, applied to this file).
	for _, l := range strings.Split(src, "\n") {
		line := strings.TrimSpace(l)
		if strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "maxWidth: ") && !strings.Contains(line, "theme.") {
			problems = append(problems, name+": a literal width `"+line+"` — ask the theme for the measure")
		}
	}
	return problems
}

func TestTheSettingsFormStandsOnTheReadingColumn(t *testing.T) {
	src := appSource(t, settingsPath)
	for _, p := range settingsColumnProblems(settingsPath, src) {
		t.Error(p)
	}
	// The token this rule borrows has to exist, or both halves read nothing.
	if !strings.Contains(appSource(t, "app/theme/theme.asuka"), columnToken) {
		t.Error("app/theme/theme.asuka does not declare `" + columnToken + "` — the measure this rule compares against is gone")
	}
}

// The gate can fail: without these, "the form went back to full width" and "the
// reader broke" look the same — green.
func TestTheSettingsColumnGateCanFail(t *testing.T) {
	const okField = "component Field(label: string, help: string) {\n  prop children: View\n  Column { width: 100% }\n}\n"
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "the form spans the sheet again",
			src:  "component Group(title: string) {\n  prop children: View\n  Column {\n    style: theme.pane\n    width: 100%\n    padding: theme.space16\n    children\n  }\n}\n" + okField,
			want: "has no `" + columnRef + "`",
		},
		{
			name: "the form takes the measure but hugs the left edge",
			src:  "component Group(title: string) {\n  prop children: View\n  Column {\n    width: 100%\n    maxWidth: theme.columnWidth\n    children\n  }\n}\n" + okField,
			want: "does not centre itself",
		},
		{
			name: "the form forgot its 100%, so a narrow pane shrinks it",
			src:  "component Group(title: string) {\n  prop children: View\n  Column {\n    maxWidth: theme.columnWidth\n    alignSelf: .center\n    children\n  }\n}\n" + okField,
			want: "lost `width: 100%`",
		},
		{
			name: "Field grew a second measure",
			src:  "component Group(title: string) {\n  prop children: View\n  Column {\n    width: 100%\n    maxWidth: theme.columnWidth\n    alignSelf: .center\n    children\n  }\n}\ncomponent Field(label: string, help: string) {\n  prop children: View\n  Column {\n    width: 100%\n    maxWidth: 620\n  }\n}\n",
			want: "declares a measure of its own",
		},
		{
			name: "a literal width appeared",
			src:  "component Group(title: string) {\n  prop children: View\n  Column {\n    width: 100%\n    maxWidth: theme.columnWidth\n    alignSelf: .center\n    children\n  }\n}\n" + okField + "component Odd {\n  Column {\n    maxWidth: 900\n  }\n}\n",
			want: "a literal width",
		},
	}
	for _, c := range cases {
		got := settingsColumnProblems(c.name, c.src)
		if len(got) == 0 {
			t.Errorf("%s: the gate stayed green on a form that breaks the rule", c.name)
			continue
		}
		found := false
		for _, p := range got {
			if strings.Contains(p, c.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: the gate failed for another reason than %q: %v", c.name, c.want, got)
		}
	}
	// And the rule passes on a form that obeys it — otherwise the fixtures above
	// would only be proving that it always complains.
	good := "component Group(title: string) {\n  prop children: View\n  Column {\n    width: 100%\n    maxWidth: theme.columnWidth\n    alignSelf: .center\n    children\n  }\n}\n" + okField
	if got := settingsColumnProblems("good", good); len(got) != 0 {
		t.Errorf("the rule rejects a form that obeys it: %v", got)
	}
}
