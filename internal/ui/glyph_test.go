package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The glyph scale is a gate, not a style guide (docs/DESIGN.md §4, M253-V6).
//
// The type scale and the spacing grid were each pulled into the theme in their
// own round, and each left the marks alone: `size:` was typed into the views in
// eight values — 12 (2), 13 (6), 14 (5), 15 (5), 16 (15), 18 (3), 20 (2), 22 (1)
// — so the five marks on one session row drew at three sizes (13 for the
// runtime, 13 for the folder, 13 for the clock, 14 for the agent, 6 for the
// status dot), a band's mark was 15 while the rows it counted were 13, and the
// Settings glyph in the header was 22 against a 20-point page title. The three
// component defaults were three more numbers again (24 / 18 / 20), so a call
// site that said nothing drew a fourth size.
//
// The three steps the round put in app/theme/theme.asuka are the fix, and this
// test is what keeps a fourth from appearing. Same two rules as the type scale:
//
//  1. every `size:` literal in app/ is one of 14 / 16 / 20;
//  2. only the theme names a number — a view asks for a step
//     (`theme.glyphSmall`), never writes one.
//
// `size:` is the glyph's own property in this language (a `Font` carries its
// size, a `View` its width), so a literal `size:` in a view is a mark whose size
// no design change can reach — which is the whole complaint.
var (
	// `Font(size: N)` is the *type* scale's property (type_test.go owns it), and
	// a `Font` is the one place `size:` is not a mark's. It is taken out before
	// the numbers are counted, so this gate reads glyphs only.
	fontSizeDecl = regexp.MustCompile(`Font\([^)]*size:[ \t]*[0-9.]+[^)]*\)`)
	glyphSizeLiteral = regexp.MustCompile(`\bsize:[ \t]*([0-9]+(?:\.[0-9]+)?)`)
	// The steps, from the theme: small 14 (inline with a line of text), 16 (a
	// leading mark, a labelled button), 20 (a block's mark, the primary action).
	glyphSizes = []float64{14, 16, 20}
	// The one file allowed to name a mark's size.
	glyphHome = "app/theme/theme.asuka"
)

// glyphSizesIn is every `size:` literal in one file of Asuka source. Comments
// are not stripped, for the same reason the font gate keeps them: a
// commented-out size is a size someone will restore.
func glyphSizesIn(src string) []float64 {
	var out []float64
	src = fontSizeDecl.ReplaceAllString(src, "")
	for _, m := range glyphSizeLiteral.FindAllStringSubmatch(src, -1) {
		n, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		out = append(out, n)
	}
	return out
}

func isGlyphStep(n float64) bool {
	for _, s := range glyphSizes {
		if n == s {
			return true
		}
	}
	return false
}

func TestEveryGlyphSizeIsOneOfTheThreeSteps(t *testing.T) {
	root := filepath.Join("..", "..")
	var checked, literals int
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
		for _, n := range glyphSizesIn(string(b)) {
			literals++
			if !isGlyphStep(n) {
				t.Errorf("%s: size: %v is not one of the three glyph steps %v", rel, n, glyphSizes)
			}
			// Rule 2: a view asks for a step; the theme is the one place a
			// number is written down.
			if rel != glyphHome {
				t.Errorf("%s: size: %v names a mark's size outside %s; ask the theme for a step (theme.glyphSmall / glyph / glyphLarge) instead", rel, n, glyphHome)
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
	// No literal left in a view is the *end state* this round reached (the
	// numbers live in the theme's three `pub let`s), so a zero here is the pass,
	// not a stopped regex: `TestTheGlyphSizeGateCanFail` is what proves the
	// regex still matches a literal, and `TestTheGlyphDefaultsAreThemeSteps`
	// proves the component defaults are steps.
	_ = literals
}

// The theme has to hold every step, or a view that asks for one does not build.
// This says so with the step's name rather than with a compile error in a view.
func TestTheThemeHoldsEveryGlyphStep(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", glyphHome))
	if err != nil {
		t.Fatalf("read %s: %v", glyphHome, err)
	}
	src := string(b)
	for _, name := range []string{"glyphSmall", "glyph", "glyphLarge", "glyphSteps"} {
		if !strings.Contains(src, "pub let "+name) {
			t.Errorf("%s does not declare pub let %s; a view that asks for it would not build", glyphHome, name)
		}
	}
	// And the values it declares are exactly the three: the gate above would
	// pass a theme that named only one of them, or named `glyphSmall = 13`.
	decl := regexp.MustCompile(`(?m)^pub let glyph(Small|Large)? = ([0-9.]+)`)
	byName := map[string]float64{}
	for _, m := range decl.FindAllStringSubmatch(src, -1) {
		n, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			t.Errorf("%s: `glyph%s = %s` is not a number", glyphHome, m[1], m[2])
			continue
		}
		byName[m[1]] = n
	}
	for _, c := range []struct {
		name string
		want float64
	}{{"Small", 14}, {"", 16}, {"Large", 20}} {
		got, ok := byName[c.name]
		if !ok {
			t.Errorf("%s does not declare `pub let glyph%s`", glyphHome, c.name)
			continue
		}
		if got != c.want {
			t.Errorf("%s: glyph%s = %v, want %v", glyphHome, c.name, got, c.want)
		}
	}
}

// The three component defaults are steps too, and they are the theme's: a
// `prop size: float = 24` is a mark nobody asked for at a size nobody chose.
func TestTheGlyphDefaultsAreThemeSteps(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "app", "icons", "controls.asuka"))
	if err != nil {
		t.Fatalf("read app/icons/controls.asuka: %v", err)
	}
	src := string(b)
	defaults := regexp.MustCompile(`prop size: float = ([^\n]+)`).FindAllStringSubmatch(src, -1)
	if len(defaults) == 0 {
		t.Fatalf("no `prop size: float = ...` found in app/icons/controls.asuka")
	}
	for _, m := range defaults {
		v := strings.TrimSpace(m[1])
		if !strings.HasPrefix(v, "theme.glyph") {
			t.Errorf("app/icons/controls.asuka: `prop size: float = %s` names a size; the default is a theme step (theme.glyph / theme.glyphLarge)", v)
		}
	}
}

// The gate's own fixtures: it has to go red, or it is a test that cannot notice
// the next hardcoded mark.
func TestTheGlyphSizeGateCanFail(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []float64
	}{
		{"a step", `icons.Glyph(icons.check) { size: 16 }`, []float64{16}},
		{"a size between steps", `icons.Glyph(icons.check) { size: 18 }`, []float64{18}},
		{"the old leading default", `icons.Glyph(icons.check) { size: 24 }`, []float64{24}},
		{"a decimal", `icons.Glyph(icons.check) { size: 12.5 }`, []float64{12.5}},
		{"a theme step", `icons.Glyph(icons.check) { size: theme.glyphSmall }`, nil},
		// `width: size` in the component is not a literal and must not be read
		// as one — the gate counts sizes, not the property that consumes them.
		{"the component's own pass-through", "svg.View(icon) {\n  width: size\n}", nil},
	}
	for _, c := range cases {
		got := glyphSizesIn(c.src)
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: got %v, want %v", c.name, got, c.want)
			}
		}
	}
	if !isGlyphStep(14) || !isGlyphStep(16) || !isGlyphStep(20) || isGlyphStep(18) || isGlyphStep(24) {
		t.Errorf("the whitelist %v does not separate a step from a size between steps", glyphSizes)
	}
}
