package ui

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// A band's words start on the column its rows' titles start on
// (docs/M257-V9.md).
//
// The sidebar is a headed list. `SessionRow` opens with the 2-point accent
// gutter (`theme.gutter`, docs/M237-U3) then a column padded `theme.space16`, so
// every title starts 18 points in from the pane's edge. `BandLabel` — the mark
// and the words of "Needs you · 2" — put its mark on that same edge, which is
// right, but then a `space8` gap: a 14-point mark plus 8 is 22, four points
// right of the titles it counts.
//
// Four points is not a number a person names. It is, though, what makes a headed
// list read as two columns that nearly line up, and it was on every band in every
// theme. scripts/smoke/desktop-header.py measures it on the real window: before
// the band word's x read 69 against the first title word's 65; after, 65 and 65.
//
// The rule, in one sentence: the gap after a band's mark is whatever puts its
// words on `gutter + space16`, which is `space4` for a `glyphSmall` mark — so the
// gap is a named step of the grid and the arithmetic that picks it is written
// down where a person retuning either number will see it.

const (
	bandHome  = "app/app.asuka"
	themeHome = "app/theme/theme.asuka"
)

// bandProblems answers what puts a band's words off its rows' column. The gate
// and its fixtures share this one copy.
func bandProblems(name, themeSrc, appSrc string) []string {
	var problems []string

	// 1. The two numbers the column is made of, both named by the theme: the
	// accent gutter and the row's own padding. A header that agreed with a
	// column the rows did not draw would be agreeing with nothing.
	if !strings.Contains(themeSrc, "pub let gutter = 2") {
		problems = append(problems, name+": `theme.gutter` is not declared as 2 in the theme")
	}
	if !strings.Contains(themeSrc, "pub let space16 = 16") {
		problems = append(problems, name+": `theme.space16` is not declared as 16 in the theme")
	}

	// 2. `BandLabel`'s gap is the one that puts the words on that column.
	at := strings.Index(appSrc, "component BandLabel(")
	if at < 0 {
		problems = append(problems, name+": no `component BandLabel(` — this rule is about a line that is gone")
		return problems
	}
	end := strings.Index(appSrc[at:], "\ncomponent ")
	if end < 0 {
		end = len(appSrc) - at
	}
	body := appSrc[at : at+end]
	if !strings.Contains(body, "gap: theme.space4") {
		problems = append(problems, name+": `BandLabel` does not use `gap: theme.space4` — a `glyphSmall` mark plus 8 puts the words four points off the titles' column")
	}
	// The mark's size is what the 4 is derived from, so the gate reads it: a
	// `glyph` (16) or a `glyphLarge` (20) mark under the same 4-point gap would
	// land at 20 or 24 and the arithmetic in the comment would be a lie.
	if !strings.Contains(body, "size: theme.glyphSmall") {
		problems = append(problems, name+": `BandLabel`'s mark is not `theme.glyphSmall` — the 4-point gap is derived from a 14-point mark")
	}

	// 3. Nobody re-writes the row's column as a number in the header: the
	// gutter and the padding have to be the row's own, or the next retune of one
	// drifts the other.
	if regexp.MustCompile(`(?m)gap: 4[ \t]*$`).MatchString(body) {
		problems = append(problems, name+": `BandLabel` writes `gap: 4` — the gap is `theme.space4`")
	}

	return problems
}

func readSources(t *testing.T) (string, string) {
	t.Helper()
	theme, err := os.ReadFile("../../" + themeHome)
	if err != nil {
		t.Fatalf("read %s: %v", themeHome, err)
	}
	app, err := os.ReadFile("../../" + bandHome)
	if err != nil {
		t.Fatalf("read %s: %v", bandHome, err)
	}
	return string(theme), string(app)
}

func TestBandWordsOnTheTitleColumn(t *testing.T) {
	theme, app := readSources(t)
	for _, p := range bandProblems("app", theme, app) {
		t.Error(p)
	}
}

func TestBandColumnFixtures(t *testing.T) {
	theme, app := readSources(t)

	cases := []struct {
		name  string
		theme string
		app   string
		want  string
	}{
		{
			name:  "the gap goes back to 8",
			theme: theme,
			app:   strings.Replace(app, "    gap: theme.space4", "    gap: theme.space8", 1),
			want:  "does not use `gap: theme.space4`",
		},
		{
			name:  "the mark grows to the row size",
			theme: theme,
			app:   strings.Replace(app, "      size: theme.glyphSmall\n      tint: if key == \"needs\"", "      size: theme.glyph\n      tint: if key == \"needs\"", 1),
			want:  "mark is not `theme.glyphSmall`",
		},
		{
			name:  "the gap is re-written as a number",
			theme: theme,
			app:   strings.Replace(app, "    gap: theme.space4", "    gap: 4", 1),
			want:  "writes `gap: 4`",
		},
		{
			name:  "the gutter token is gone",
			theme: strings.Replace(theme, "pub let gutter = 2", "pub let gutter = 3", 1),
			app:   app,
			want:  "`theme.gutter` is not declared as 2",
		},
		{
			name:  "the row's padding is retuned under the header",
			theme: strings.Replace(theme, "pub let space16 = 16", "pub let space16 = 20", 1),
			app:   app,
			want:  "`theme.space16` is not declared as 16",
		},
	}

	for _, c := range cases {
		problems := bandProblems(c.name, c.theme, c.app)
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

	// The control: the untouched sources must be clean, or every fixture above
	// would pass for the wrong reason.
	if problems := bandProblems("control", theme, app); len(problems) != 0 {
		t.Errorf("the untouched sources report %v", problems)
	}
}
