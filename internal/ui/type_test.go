package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The type scale is a gate, not a style guide (docs/DESIGN.md §2, M235-U1).
//
// Before the round the window had 87 `Font(size:)` literals, 70 of them 12: the
// session title, the line under it, the status line and the help paragraph all
// drew at one size, so nothing on the glass was more important than anything
// else. The five steps the round put in app/theme/theme.asuka are the fix, and
// this test is what keeps a sixth from appearing: a size typed into a view is a
// size no design change can reach.
//
// Two rules, both mechanical:
//
//  1. every `Font(size: N)` in app/ is one of the five steps;
//  2. only the theme names a numeric size — a view asks for a step
//     (`theme.bodyFont()`), never a number.
//
// Rule 2 is what makes rule 1 hold after the next person adds a view.
var (
	fontSizeLiteral = regexp.MustCompile(`Font\(\s*size:\s*([0-9]+(?:\.[0-9]+)?)`)
	// The steps, from the whitelist the round was given: hero 34, title 20,
	// body 15, ui 12, meta 11.
	typeSteps = []float64{11, 12, 15, 20, 34}
	// The one file allowed to name a size.
	typeHome = "app/theme/theme.asuka"
)

// fontSizes is every `Font(size: N)` in one file of Asuka source, in the order
// they appear. Comments are not stripped: a commented-out size is still a size
// someone will restore, and the gate is cheaper to keep than to explain.
func fontSizes(src string) []float64 {
	var out []float64
	for _, m := range fontSizeLiteral.FindAllStringSubmatch(src, -1) {
		n, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		out = append(out, n)
	}
	return out
}

func isTypeStep(n float64) bool {
	for _, s := range typeSteps {
		if n == s {
			return true
		}
	}
	return false
}

func TestEveryFontSizeIsOneOfTheFiveSteps(t *testing.T) {
	root := filepath.Join("..", "..")
	var checked int
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// node_modules holds no Asuka source; the build output is not source.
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
		for _, n := range fontSizes(string(b)) {
			if !isTypeStep(n) {
				t.Errorf("%s: Font(size: %v) is not one of the five steps %v", rel, n, typeSteps)
			}
			// Rule 2: a view asks for a step; the theme is the one place a
			// number is written down.
			if rel != typeHome {
				t.Errorf("%s: Font(size: %v) names a size outside %s; ask the theme for a step instead", rel, n, typeHome)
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
}

// The theme has to hold every step, or a view that asks for one does not build —
// this says so with the step's name rather than with a compile error in a view.
func TestTheThemeHoldsEveryStep(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", typeHome))
	if err != nil {
		t.Fatalf("read %s: %v", typeHome, err)
	}
	src := string(b)
	for _, fn := range []string{"heroFont", "titleFont", "bodyFont", "bodyStrongFont", "uiFont", "uiStrongFont", "metaFont", "monoFont"} {
		if !strings.Contains(src, "fn "+fn+"()") {
			t.Errorf("%s does not declare fn %s(); a view that asks for it would not build", typeHome, fn)
		}
	}
	// And the sizes it declares are exactly the five: the gate above would pass
	// a theme that named only three of them.
	found := fontSizes(src)
	for _, step := range typeSteps {
		ok := false
		for _, n := range found {
			if n == step {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%s never declares Font(size: %v)", typeHome, step)
		}
	}
}

// The gate's own fixtures: it has to go red, or it is a test that cannot notice
// the next hardcoded size.
func TestTheFontSizeGateCanFail(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []float64
	}{
		{"a step", `Text("a") { font: Font(size: 15) }`, []float64{15}},
		{"a size between steps", `Text("a") { font: Font(size: 14) }`, []float64{14}},
		{"a decimal", `Text("a") { font: Font(size: 12.5, family: "Mono") }`, []float64{12.5}},
		{"no size at all", `Text("a") { font: theme.bodyFont() }`, nil},
	}
	for _, c := range cases {
		got := fontSizes(c.src)
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: got %v, want %v", c.name, got, c.want)
			}
		}
	}
	if !isTypeStep(15) || isTypeStep(14) || isTypeStep(13) || isTypeStep(12.5) {
		t.Errorf("the whitelist %v does not separate a step from a size between steps", typeSteps)
	}
}
