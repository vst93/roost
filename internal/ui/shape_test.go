package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The corner scale is a gate, not a style guide (docs/DESIGN.md §2, M254-V7).
//
// The type scale (M235-U1), the spacing grid (M236-U2) and the glyph steps
// (M253-V6) each had their own round, and each left the corner alone: nine
// `radius:` literals in the views across five values (1, 3, 6, 8, 999) plus
// five more inside the theme's own styles. Two of those were the visible ones.
// A chip (the runtime beside a row, the channel on a section) was drawn at 6 —
// a rounded *rectangle* — under a design that gives a chip a pill, and a band's
// fold row was 6 where every other row in the window is 8. So the corner was a
// measurement typed four times, not a role.
//
// The four roles the round put in app/theme/theme.asuka are the fix:
//
//  1. a view names a role (`theme.radiusRow`) or derives one from the mark it
//     is rounding (`theme.half(6)` for the status dot, `theme.half(2)` for the
//     chosen bar) — never a number;
//  2. the theme's own styles say `radius: radiusRow` and friends, and the two
//     glass layers agree with the role that clips to them.
var (
	// `radius: float` is the field of the `Glass` struct, and the three layers
	// declare their geometry inline (`Glass(… radius: 16)`) where internal/ui/
	// glass_test.go reads it. Those numbers are the layer's own; this gate is
	// about the surfaces clipped to a layer, so the declarations are taken out.
	glassRadiusDecl = regexp.MustCompile(`Glass\([^)]*radius:[ \t]*[0-9.]+[^)]*\)`)
	radiusRole      = regexp.MustCompile(`^theme\.radius(Row|Card|Pane|Pill)$`)
	radiusHalf      = regexp.MustCompile(`^theme\.half\([0-9.]+\)$`)
	radiusAnyToken  = regexp.MustCompile(`theme\.radius[A-Za-z]*`)
	radiusTokenDecl = regexp.MustCompile(`(?m)^pub let (radiusRow|radiusCard|radiusPane|radiusPill) = ([0-9.]+)`)
	radiusStepsDecl = regexp.MustCompile(`(?m)^pub let radiusSteps: \[float\] = \[([^\]]*)\]`)
	// A value runs to the end of the line or to the `;` that packs several
	// properties onto one line (`View { width: 6; radius: theme.half(6) }`).
	radiusValue = regexp.MustCompile(`radius:[ \t]*([^;\n]+)`)
	// `radius: float` is the Glass struct's own field declaration, not a corner.
	radiusTypeField = regexp.MustCompile(`(?m)^[ \t]*radius:[ \t]*(float|int|bool|string|Color)[ \t]*$`)
	layerDecl       = regexp.MustCompile(`(?m)^pub let (\w+Layer) = Glass\(rim: #[0-9A-Fa-f]{8}, shade: #[0-9A-Fa-f]{8}, alpha: [0-9.]+, radius: ([0-9.]+)\)`)
	// The corners the design names, in the order docs/DESIGN.md §2 lists them.
	radiusSteps = []float64{8, 12, 16, 999}
	// The one file allowed to name a corner.
	radiusHome = filepath.Join("theme", "theme.asuka")
)

// radiusValuesIn is every `radius:` value written in one file of Asuka source
// (whitespace trimmed, trailing comment cut). The glass layer declarations are
// removed first: they are read by glass_test.go, not by this gate.
func radiusValuesIn(src string) []string {
	src = glassRadiusDecl.ReplaceAllString(src, "")
	// `radius: float` is the Glass struct's field declaration, not a corner.
	src = radiusTypeField.ReplaceAllString(src, "")
	var out []string
	for _, m := range radiusValue.FindAllStringSubmatch(src, -1) {
		out = append(out, trimValue(m[1]))
	}
	return out
}

// trimValue cuts a property value at its first comment marker and trims the
// spaces the source uses for alignment.
func trimValue(v string) string {
	if i := strings.Index(v, "//"); i >= 0 {
		v = v[:i]
	}
	return strings.TrimRight(strings.TrimLeft(v, " \t"), " \t\r}")
}

// isRadiusRole reports whether a value names a role or derives one. A view that
// says `theme.radiusPill` is a view a design change reaches; `999` is not.
func isRadiusRole(v string) bool {
	if radiusRole.MatchString(v) || radiusHalf.MatchString(v) {
		return true
	}
	// An `if` chain over two roles is one corner chosen by state
	// (`if prominent { theme.radiusPill } else { theme.radiusRow }`). Once the
	// roles are taken out, a digit left in the value is a number someone typed.
	tokens := radiusAnyToken.FindAllString(v, -1)
	if len(tokens) == 0 {
		return false
	}
	for _, tok := range tokens {
		if !radiusRole.MatchString(tok) {
			return false
		}
	}
	stripped := radiusHalf.ReplaceAllString(v, "ROLE")
	return !strings.ContainsAny(stripped, "0123456789")
}

func TestEveryCornerInTheViewsIsARole(t *testing.T) {
	root := filepath.Join("..", "..", "app")
	var checked, values int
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
		if filepath.Ext(path) != ".asuka" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		for _, v := range radiusValuesIn(string(src)) {
			values++
			if rel == radiusHome {
				// The theme names the numbers; its styles must name a role, and
				// the tokens themselves are checked below.
				if isRadiusRole(v) || v == "radiusRow" || v == "radiusCard" || v == "radiusPane" || v == "radiusPill" {
					continue
				}
				t.Errorf("%s: radius %q is a number in a style: a style says a role", rel, v)
				continue
			}
			if !isRadiusRole(v) {
				t.Errorf("%s: radius %q is a literal: a view asks for a role (theme.radiusRow / theme.half(n))", rel, v)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if checked < 20 || values < 10 {
		t.Fatalf("the gate read %d files and %d corners: it is not reading the app (docs/M254-V7.md)", checked, values)
	}
}

func TestTheThemeHoldsEveryCornerStep(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "app", radiusHome))
	if err != nil {
		t.Fatalf("read theme: %v", err)
	}
	text := string(src)
	got := map[string]float64{}
	for _, m := range radiusTokenDecl.FindAllStringSubmatch(text, -1) {
		n, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			t.Fatalf("%s is not a number: %v", m[1], err)
		}
		got[m[1]] = n
	}
	want := map[string]float64{"radiusRow": 8, "radiusCard": 12, "radiusPane": 16, "radiusPill": 999}
	for name, w := range want {
		if g, ok := got[name]; !ok || g != w {
			t.Errorf("%s: want %v (docs/DESIGN.md §2), got %v (found %v)", name, w, g, ok)
		}
	}
	m := radiusStepsDecl.FindStringSubmatch(text)
	if m == nil {
		t.Fatal("radiusSteps is gone: the gate and the theme must agree on the scale")
	}
	listed := map[float64]bool{}
	for _, part := range strings.Split(m[1], ",") {
		part = strings.TrimSpace(part)
		n, err := strconv.ParseFloat(part, 64)
		if err != nil {
			t.Fatalf("radiusSteps holds %q: %v", part, err)
		}
		listed[n] = true
	}
	for _, s := range radiusSteps {
		if !listed[s] {
			t.Errorf("radiusSteps does not hold %v", s)
		}
	}
	if len(listed) != len(radiusSteps) {
		t.Errorf("radiusSteps holds %d steps, the design names %d", len(listed), len(radiusSteps))
	}
}

// The glass and the surface clipped to it must be one number: a card drawn at a
// corner its own layer's gradient was not built for shows a seam at the mask.
func TestTheStyleCornersAgreeWithTheGlassLayers(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "app", radiusHome))
	if err != nil {
		t.Fatalf("read theme: %v", err)
	}
	text := string(src)
	layers := map[string]float64{}
	for _, m := range layerDecl.FindAllStringSubmatch(text, -1) {
		n, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			t.Fatalf("%s radius %q is not a number", m[1], m[2])
		}
		layers[m[1]] = n
	}
	tokens := map[string]float64{}
	for _, m := range radiusTokenDecl.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.ParseFloat(m[2], 64)
		tokens[m[1]] = n
	}
	for layer, token := range map[string]string{"paneLayer": "radiusPane", "cardLayer": "radiusCard"} {
		if layers[layer] == 0 || layers[layer] != tokens[token] {
			t.Errorf("%s is %v but %s is %v: one surface, one corner", layer, layers[layer], token, tokens[token])
		}
	}
}

// TestTheCornerGateCanFail is the variant fixture: the reader against the
// previous round's source (a chip at 6, a band row at 6, a dot at 3) must be red,
// and against the roles it must be green.
func TestTheCornerGateCanFail(t *testing.T) {
	cases := []struct {
		value string
		ok    bool
	}{
		{"theme.radiusPill", true},
		{"theme.radiusRow", true},
		{"theme.half(6)", true},
		{"theme.half(2)", true},
		{"radiusRow", true}, // inside the theme's own styles
		{"6", false},
		{"3", false},
		{"8", false},
		{"999", false},
		{"theme.half()", false},
		{"theme.radiusStep", false},
	}
	for _, c := range cases {
		if got := isRadiusRole(c.value) || c.value == "radiusRow"; got != c.ok {
			t.Errorf("value %q: want ok=%v, got %v", c.value, c.ok, got)
		}
	}
	// The same reader over a view: the old literal is caught, the new call is not.
	old := "View {\n  radius: 6\n}\n"
	if got := radiusValuesIn(old); len(got) != 1 || isRadiusRole(got[0]) {
		t.Errorf("the reader did not catch a literal: %v", got)
	}
	fixed := "View {\n  radius: theme.radiusPill\n}\n"
	if got := radiusValuesIn(fixed); len(got) != 1 || !isRadiusRole(got[0]) {
		t.Errorf("the reader rejected a role: %v", got)
	}
	// A glass declaration is the layer's own number, not a view's corner.
	glass := "pub let paneLayer = Glass(rim: #FFFFFF2E, shade: #00000026, alpha: 0.62, radius: 16)\n"
	if got := radiusValuesIn(glass); len(got) != 0 {
		t.Errorf("the reader counted a layer declaration as a surface: %v", got)
	}
}
