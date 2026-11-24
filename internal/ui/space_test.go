package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The spacing grid is a gate, not a style guide (docs/DESIGN.md §2, M236-U2).
//
// Before the round the window had 134 `gap:` and 29 `padding:` declarations in
// ten different values — 8 (51 times) beside 10 (17), 6 (17), 14 (6), 5, 2, 16,
// 20, 24. Seven of those ten were not a step of anything: a card's inner gap was
// 5 in one place and 6 in the next, a section's 10 sat beside a list's 12, and
// one pane was padded 14 while the pane next to it was 16. That is what made the
// window read as hand-tuned rather than laid out.
//
// The six steps the round put in app/theme/theme.asuka are the fix, and this
// test is what keeps a seventh from appearing. Same two rules as the type scale:
//
//  1. every `gap:` / `padding:` value in app/ is one of 0, 4, 8, 12, 16, 24, 32;
//  2. only the theme names a number — a view asks for a step (`theme.space8`),
//     never writes one.
//
// Zero is allowed in a view because zero is the absence of a distance, not a
// small one: `padding: [12, 0]` is a row that reaches the edge, and rounding it
// up to 4 would put a gap where the view asked for none.
var (
	// `gap: 8`, `padding: [8, 12]`, `padding: 16` — the two declaration forms the
	// window uses. The value has to be there: a `padding:` with a computed value
	// is not matched, and does not need to be, because no view computes one.
	spaceLiteral = regexp.MustCompile(`(?m)^[ \t]*(?:gap|padding):[ \t]*(\[[^\]]*\]|[0-9]+(?:\.[0-9]+)?)[ \t]*$`)
	spaceNumbers = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?`)
	// A step the view asked the theme for. The digits in `theme.space12` are not
	// a distance the view wrote, so they are taken out before the numbers are
	// counted — otherwise every migrated declaration would read as a literal.
	spaceToken = regexp.MustCompile(`theme\.space[0-9]+`)
	// The steps, from the contract's grid. 0 is not a step: it is the absence of
	// one, and it is allowed anywhere.
	spaceSteps = []float64{0, 4, 8, 12, 16, 24, 32}
	// The one file allowed to name a distance.
	spaceHome = "app/theme/theme.asuka"
)

// spaceLiterals is every distance a file names, one entry per number, so a
// `padding: [8, 10]` reports 10 rather than passing as a pair.
func spaceLiterals(src string) []float64 {
	var out []float64
	for _, m := range spaceLiteral.FindAllStringSubmatch(src, -1) {
		for _, num := range spaceNumbers.FindAllString(spaceToken.ReplaceAllString(m[1], ""), -1) {
			n, err := strconv.ParseFloat(num, 64)
			if err != nil {
				continue
			}
			out = append(out, n)
		}
	}
	return out
}

func isSpaceStep(n float64) bool {
	for _, s := range spaceSteps {
		if n == s {
			return true
		}
	}
	return false
}

func TestEverySpaceLiteralIsOnTheGrid(t *testing.T) {
	root := filepath.Join("..", "..")
	var checked, seen int
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == "node_modules" || name == "dist" || name == "release" || name == "build" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".asuka") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if !strings.HasPrefix(rel, "app/") {
			return nil
		}
		checked++
		for _, n := range spaceLiterals(string(b)) {
			seen++
			if !isSpaceStep(n) {
				t.Errorf("%s: %v is not one of the grid's steps %v", rel, n, spaceSteps)
			}
			// Rule 2: a view asks for a step; the theme is the one place a
			// number is written down. Zero is the exception, above.
			if rel != spaceHome && n != 0 {
				t.Errorf("%s: gap/padding %v names a distance outside %s; ask the theme for a step instead", rel, n, spaceHome)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	if checked < 10 {
		t.Fatalf("only %d Asuka files scanned; the walk is looking in the wrong place", checked)
	}
	if seen == 0 {
		t.Fatalf("no gap/padding declarations read at all; the pattern is looking for the wrong thing")
	}
}

// The theme has to hold every step, or a view that asks for one does not build.
func TestTheThemeHoldsEverySpaceStep(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", spaceHome))
	if err != nil {
		t.Fatalf("read %s: %v", spaceHome, err)
	}
	src := string(b)
	for _, name := range []string{"space4", "space8", "space12", "space16", "space24", "space32"} {
		// `4.0`, not `4`: an int here would make `gap: theme.space8` a type
		// error in every view that reads it — the round's first build failed on
		// exactly that, so the float is part of what this test holds.
		if !strings.Contains(src, "pub let "+name+" = ") {
			t.Errorf("%s does not declare pub let %s; a view that asks for it would not build", spaceHome, name)
		}
	}
	// And `snap` is what turns the values the window already had into steps, so
	// the mapping the report gives is the mapping the code uses.
	for _, fn := range []string{"snap", "lead"} {
		if !strings.Contains(src, "pub fn "+fn+"(") {
			t.Errorf("%s does not declare pub fn %s(); the grid has no arithmetic behind it", spaceHome, fn)
		}
	}
}

// The gate's own fixtures: it has to go red, or it is a test that cannot notice
// the next off-grid number.
func TestTheSpaceGateCanFail(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []float64
	}{
		{"a step", "Column {\n    gap: 8\n  }", []float64{8}},
		{"off the grid", "Column {\n    gap: 10\n  }", []float64{10}},
		{"a pair", "Column {\n    padding: [8, 14]\n  }", []float64{8, 14}},
		{"zero", "Column {\n    padding: [12, 0]\n  }", []float64{12, 0}},
		{"a computed value", "Column {\n    gap: theme.lead(15)\n  }", nil},
		{"a word that is not a declaration", "// a feed that admits a gap\n  gap: 4", []float64{4}},
	}
	for _, c := range cases {
		got := spaceLiterals(c.src)
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: got %v, want %v", c.name, got, c.want)
			}
		}
	}
	if !isSpaceStep(8) || isSpaceStep(10) || isSpaceStep(14) || isSpaceStep(5) || isSpaceStep(20) {
		t.Errorf("the whitelist %v does not separate a step from the values the window used to be drawn from", spaceSteps)
	}
}
