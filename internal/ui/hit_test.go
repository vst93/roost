package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// How tall a control is where a person presses it is one question with one
// answer, and the window had it in three (M261-V13).
//
// `theme.hitMin()` has been in the theme since the hit floor was first measured
// — 44 on a desk, 48 on a phone, with the reason written above it (the Android
// bundle is the same web build, so the branch reads the width class rather than
// the platform). Twenty-five call sites asked it. Then every round that added a
// control typed the number again: 37 `hit: 48`, 5 `minHeight: 48`, and two
// `prop hit: float = 44` defaults in the shared components. On a desk those 44
// rows sat 4 points taller than the 48 rows beside them, which is exactly the
// "the sizes are inconsistent" complaint in miniature: not two designs, one
// number written by whoever wrote that row.
//
// Two steps, and only two:
//
//  1. `theme.hitMin()` — every control a finger or a pointer presses;
//  2. `theme.hitDense()` — a band header, the one full-width line that
//     summarises the rows under it. 44 of those would push the rows they
//     summarise off a phone screen before the rows were read; the number is
//     named in the theme so a reader can see it is an exception, not a slip.
//
// A third number is a mistake the gate refuses: `hit:`/`minHeight:` values in
// the views may only be one of those two calls or a prop the component already
// received (`minHeight: hit`).
var (
	// A value runs to the end of the line or to the `;` that packs two
	// properties onto one line. A component's own default is written
	// `prop hit: float = 44`, so the type and the `=` are taken in front.
	hitValue = regexp.MustCompile(`(?m)^[ \t]*(?:prop )?(hit|minHeight):[ \t]*(?:float = )?([^;\n]+)`)
	hitCall  = regexp.MustCompile(`^theme\.(hitMin|hitDense)\(\)$`)
	hitProp  = regexp.MustCompile(`^hit$`)
	// The floor's own declaration: 48 compact, 44 desk, and never lower.
	hitMinDecl  = regexp.MustCompile(`(?s)pub fn hitMin\(\) -> float \{.*?compact\(\).*?(\d+).*?(\d+)`)
	hitDenseDef = regexp.MustCompile(`(?s)pub fn hitDense\(\) -> float \{\s*return (\d+)`)
	hitHome     = filepath.Join("theme", "theme.asuka")
)

// hitValuesIn is every hit-floor value written in one file of Asuka source.
func hitValuesIn(src string) []struct{ Prop, Value string } {
	var out []struct{ Prop, Value string }
	for _, m := range hitValue.FindAllStringSubmatch(src, -1) {
		out = append(out, struct{ Prop, Value string }{m[1], trimValue(m[2])})
	}
	return out
}

// isHitStep reports whether a value names one of the two steps (or is the prop
// the component was handed).
func isHitStep(v string) bool {
	return hitCall.MatchString(v) || hitProp.MatchString(v)
}

// TestEveryHitFloorInTheViewsIsAStep is the round's gate: the numbers live in
// the theme, and a view that presses something asks for a step.
func TestEveryHitFloorInTheViewsIsAStep(t *testing.T) {
	root := filepath.Join("..", "..", "app")
	var files, values int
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
		files++
		for _, v := range hitValuesIn(string(src)) {
			values++
			if rel == hitHome {
				continue // the theme names the numbers; checked below
			}
			if !isHitStep(v.Value) {
				t.Errorf("%s: %s is %q — a hit floor is theme.hitMin() or theme.hitDense(), never a number (docs/M261-V13.md)",
					rel, v.Prop, v.Value)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if files < 20 || values < 40 {
		t.Fatalf("the gate read %d files and %d hit floors: it is not reading the app (docs/M261-V13.md)", files, values)
	}
}

// TestTheThemeHoldsTheTwoHitSteps pins the two numbers themselves: a gate that
// only checked the call sites would pass a theme with a floor of 20.
func TestTheThemeHoldsTheTwoHitSteps(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "app", hitHome))
	if err != nil {
		t.Fatalf("read theme: %v", err)
	}
	text := string(src)
	m := hitMinDecl.FindStringSubmatch(text)
	if m == nil {
		t.Fatal("theme.hitMin() is gone or no longer branches on compact(): the phone floor and the desk floor are the point")
	}
	compact, desk := m[1], m[2]
	deskN, err := strconv.Atoi(desk)
	if err != nil {
		t.Fatalf("hitMin's desk floor %q is not an integer: %v", desk, err)
	}
	compactN, err := strconv.Atoi(compact)
	if err != nil {
		t.Fatalf("hitMin's phone floor %q is not an integer: %v", compact, err)
	}
	if compactN < 48 {
		t.Errorf("hitMin's phone floor is %d: the UI contract §2.3 floor is 48", compactN)
	}
	if deskN < 44 {
		t.Errorf("hitMin's desk floor is %d: below the 44 every field in the window measured", deskN)
	}
	if compactN <= deskN {
		t.Errorf("the phone floor (%d) is not above the desk floor (%d): the branch is upside down", compactN, deskN)
	}
	d := hitDenseDef.FindStringSubmatch(text)
	if d == nil {
		t.Fatal("theme.hitDense() is gone: the band header needs a name of its own")
	}
	if n, err := strconv.Atoi(d[1]); err != nil || n != 32 {
		t.Errorf("hitDense() is %q, want 32: it is the one row below the floor, and 32 is the number already measured", d[1])
	}
}

// TestTheHitGateCanFail is the gate's own control: the reader must reject the
// three shapes the round removed, and accept the ones it left.
func TestTheHitGateCanFail(t *testing.T) {
	cases := []struct {
		src  string
		good bool
	}{
		{"      hit: 48\n", false},
		{"            minHeight: 48\n", false},
		{"  prop hit: float = 44\n", false},
		{"              minHeight: 32\n", false},
		{"      hit: theme.hitMin()\n", true},
		{"      minHeight: theme.hitDense()\n", true},
		{"  prop hit: float = theme.hitMin()\n", true},
		{"    minHeight: hit\n", true},
		{"  // hit: 48 stays a comment\n", true},
	}
	for _, c := range cases {
		got := true
		for _, v := range hitValuesIn(c.src) {
			if !isHitStep(v.Value) {
				got = false
			}
		}
		if got != c.good {
			t.Errorf("%q: want accepted=%v, got %v", strings.TrimSpace(c.src), c.good, got)
		}
	}
	// A file whose only mention is a comment has no floors at all: the reader
	// must not invent one, or the fixture above would pass for the wrong reason.
	if got := hitValuesIn("  // hit: 48 stays a comment\n"); len(got) != 0 {
		t.Errorf("a comment is not a hit floor, read %v", got)
	}
}
