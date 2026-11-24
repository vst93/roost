package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The interaction states are a gate, not a style guide (docs/DESIGN.md §4,
// M237-U3).
//
// Before the round the window had four unrelated answers to "what does this look
// like when I touch it":
//
//   - two views styled `hovered` themselves (app/searchview, app/localsearchview,
//     both `borderColor: text3`) and one styled a single key of it (the session
//     row), so three files held the same border in three copies;
//   - the channel chips drew nothing at all until the press had landed — their
//     "selected" was a `Button` variant flipping between `.filled` and `.gray`,
//     a second way of saying "one of N" that no other screen used;
//   - the two button shapes in app/icons and the terminal's `KeyChip` had no
//     hover, no press and no focus ring: a person could tab into a band header
//     and no pixel on the screen changed.
//
// `app/theme/theme.asuka` now holds the four states once (`tap` for hover/press/
// focus, `chosen` for the row that is open), and this test is what keeps a fifth
// copy from appearing. Three rules:
//
//  1. a `hovered` / `pressed` / `focusVisible` / `dragging` / `dragOver` block
//     exists only in the theme — a view takes `theme.tap`, it does not restate
//     the border;
//  2. every element block that declares `role: .button` also carries
//     `theme.tap`, so the four shapes in the window cannot drift apart again;
//  3. the theme's own `tap` names all three of the states it is made of, and
//     `chosen` is a separate style — "one of N is the answer" is not an
//     interaction and must survive a hover landing on the same row.
var (
	// The state blocks. `hovered {` at the start of a line is the declaration
	// form; a comment that merely says the word is not matched because the brace
	// is required and `//` lines start with a slash.
	stateBlock = regexp.MustCompile(`(?m)^[ \t]*(hovered|pressed|focusVisible|dragging|dragOver)[ \t]*\{`)
	// A view that calls itself a button, and whether its block asks for the
	// shared states. Both are read off the same block, so a `role: .button` with
	// no `theme.tap` is one line to fix rather than a hunt.
	roleButton = regexp.MustCompile(`(?m)^[ \t]*role:[ \t]*\.button[ \t]*$`)
	// The one file allowed to name a state.
	stateHome = "app/theme/theme.asuka"
	// The style a pressable surface takes.
	tapToken = "theme.tap"
)

// asukaFiles walks app/ and hands back every .asuka file with its path relative
// to the repository root, so a failure names the file a person has to open.
func asukaFiles(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..")
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "dist", "release", "build", ".git":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".asuka") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !strings.HasPrefix(rel, "app/") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = string(b)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	if len(out) < 10 {
		t.Fatalf("only %d Asuka files read; the walk is looking in the wrong place", len(out))
	}
	return out
}

// blockAround is the text of the element block that holds the byte offset `at`:
// it walks back to the line that opened the block and forward to the line that
// closes it, counting braces. Asuka's blocks are brace-balanced, and the strings
// that carry `{…}` interpolation (`"{s.id}"`) are stripped first, because a
// session id's braces are not a block.
func blockAround(src string, at int) string {
	clean := func(s string) string {
		return regexp.MustCompile(`"[^"\n]*"`).ReplaceAllString(s, `""`)
	}
	// The innermost block that *contains* `at`, not the nearest `{` before it.
	// The two are not the same once a prop can hold an inline block: GlyphLabel
	// writes `style: [theme.tap, if prominent { theme.liquid }]` and then
	// `role: .button`, and "the nearest `{`" is the `if`'s — a four-token
	// expression that cannot contain `theme.tap`, so the gate failed on the one
	// control that had always had it (measured: the same failure on the commit
	// before this round, so it was the gate's reading and not the window's
	// defect). Scanning from the top with a stack picks the enclosing element.
	start := -1
	var stack []int
	for i := 0; i < len(src) && i < at; i++ {
		switch src[i] {
		case '{':
			stack = append(stack, i)
		case '}':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if len(stack) > 0 {
		start = stack[len(stack)-1]
	}
	if start < 0 {
		return ""
	}
	depth := 0
	for i := start; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return clean(src[start : i+1])
			}
		}
	}
	return clean(src[start:])
}

// Rule 1: the states live in one file.
func TestOnlyTheThemeNamesAnInteractionState(t *testing.T) {
	var seen int
	for rel, src := range asukaFiles(t) {
		for _, m := range stateBlock.FindAllStringSubmatchIndex(src, -1) {
			seen++
			if rel == stateHome {
				continue
			}
			line := 1 + strings.Count(src[:m[0]], "\n")
			t.Errorf("%s:%d: declares `%s` itself; take `%s` instead — a second copy of the "+
				"border is how the window ended up with three", rel, line, src[m[2]:m[3]], tapToken)
		}
	}
	if seen == 0 {
		t.Fatalf("no state blocks found in app/ at all; the pattern is looking for the wrong thing")
	}
}

// Rule 2: every view that calls itself a button takes the shared states.
func TestEveryButtonRoleTakesTheSharedStates(t *testing.T) {
	var checked int
	for rel, src := range asukaFiles(t) {
		for _, m := range roleButton.FindAllStringIndex(src, -1) {
			checked++
			block := blockAround(src, m[0])
			if block == "" {
				t.Errorf("%s: a `role: .button` with no enclosing block; the gate cannot read it", rel)
				continue
			}
			if !strings.Contains(block, tapToken) {
				line := 1 + strings.Count(src[:m[0]], "\n")
				t.Errorf("%s:%d: `role: .button` without `%s`; the control has no hover, no press "+
					"and no focus ring", rel, line, tapToken)
			}
		}
	}
	// The four shapes the window has: GlyphLabel, IconButton, KeyChip, and the
	// foldable band header. A number below this means the pattern stopped
	// matching, not that the window lost its buttons.
	if checked < 4 {
		t.Fatalf("only %d `role: .button` blocks found; the window has at least four", checked)
	}
}

// Rule 3: the theme holds the states it says it holds.
func TestTheThemeHoldsTheInteractionStates(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", stateHome))
	if err != nil {
		t.Fatalf("read %s: %v", stateHome, err)
	}
	src := string(b)

	// `tap` is the pressable surface, and it names all three of the states that
	// are not "rest". A style that lost one would be a control that lost it too,
	// because the views take the style rather than restating it.
	tap := styleBlock(t, src, "tap")
	for _, want := range []string{"hovered", "pressed", "focusVisible"} {
		if !regexp.MustCompile(`(?m)^[ \t]*` + want + `[ \t]*\{`).MatchString(tap) {
			t.Errorf("`tap` does not declare `%s`; a view that takes it would be missing that state", want)
		}
	}
	// Pressed is opacity, not a fill: a background step is invisible under a
	// card's gradient (the gradient paints over it), and opacity is the one
	// signal that reads on both a card and a flat chip.
	if !strings.Contains(tap, "opacity:") {
		t.Errorf("`tap` does not set `opacity` on press; a fill is painted over by `card`'s gradient")
	}
	// The border is declared at rest, at the same width as the two states that
	// paint it. A border that appears only on hover moves everything inside the
	// control by a point every time the pointer crosses it.
	if !strings.Contains(tap, "border: 1") || !strings.Contains(tap, "borderColor: .clear") {
		t.Errorf("`tap` does not declare a transparent border at rest; hover and focus would move the layout")
	}

	// `chosen` is the fourth state and is deliberately not one of the three: it
	// says which row is the answer, and it has to survive a hover landing on it.
	chosen := styleBlock(t, src, "chosen")
	if !strings.Contains(chosen, "palette.selected") {
		t.Errorf("`chosen` does not paint `palette.selected`; the token the palettes carry is unused")
	}
	if regexp.MustCompile(`(?m)^[ \t]*(hovered|pressed|focusVisible)[ \t]*\{`).MatchString(chosen) {
		t.Errorf("`chosen` declares an interaction state; it is laid over `tap`, which owns them")
	}

	// The two tokens the palettes carried unused since the first commit are now
	// read by these two styles. If either style loses one, the token goes back to
	// being a color nothing on the screen has.
	for _, token := range []string{"palette.hover", "palette.selected"} {
		if !strings.Contains(src, token) {
			t.Errorf("%s is declared by all three palettes and read by nothing", token)
		}
	}

	// The four states, named once, in the order the platform lays them on.
	if !strings.Contains(src, `pub let interactionStates = ["rest", "hovered", "pressed", "focus"]`) {
		t.Errorf("the theme does not name the four states in one list; the registry is what the report quotes")
	}
}

// styleBlock is one `pub style NAME { … }` body, braces counted.
func styleBlock(t *testing.T, src, name string) string {
	t.Helper()
	open := regexp.MustCompile(`(?m)^pub style ` + name + `[ \t]*\{`).FindStringIndex(src)
	if open == nil {
		t.Fatalf("%s does not declare `pub style %s`", stateHome, name)
	}
	depth := 0
	for i := open[1] - 1; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return src[open[1]:i]
			}
		}
	}
	t.Fatalf("`pub style %s` is never closed", name)
	return ""
}

// The gate's own fixtures: it has to go red, or it is a test that cannot notice
// the next hand-written state.
func TestTheStateGateCanFail(t *testing.T) {
	// A view restating a border: the shape the window had three of.
	dup := "Column {\n  hovered { borderColor: theme.palette.text3 }\n}\n"
	if !stateBlock.MatchString(dup) {
		t.Errorf("the state pattern does not see a hand-written `hovered` block")
	}
	// A button with no states: the shape all four controls had.
	plain := "  View {\n    role: .button\n    minHeight: 44\n  }"
	if !roleButton.MatchString(plain) {
		t.Fatalf("the button pattern does not see `role: .button`")
	}
	if block := blockAround(plain, roleButton.FindStringIndex(plain)[0]); strings.Contains(block, tapToken) {
		t.Errorf("a button with no `theme.tap` read as having it; the gate cannot fail")
	}
	// And the block reader finds the whole control, not just the line.
	withTap := "  View {\n    style: theme.tap\n    role: .button\n    Row {\n      Text(\"x\")\n    }\n  }"
	if block := blockAround(withTap, roleButton.FindStringIndex(withTap)[0]); !strings.Contains(block, tapToken) {
		t.Errorf("a button that takes the states read as not having them")
	}
	// A string's braces are not a block: `"{s.id}"` must not unbalance the count.
	braced := "  View {\n    style: theme.tap\n    role: .button\n    Text(\"{s.id}\") { }\n  }"
	if block := blockAround(braced, roleButton.FindStringIndex(braced)[0]); !strings.Contains(block, tapToken) {
		t.Errorf("an interpolated string unbalanced the block reader")
	}
}
