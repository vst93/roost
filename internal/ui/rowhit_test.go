package ui

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Rule 4: a session row is one press target (M241-U7).
//
// The window's most-pressed surface is a session in the sidebar, and until this
// round the card said one thing and did another: it carried `theme.tap` (hover,
// press, focus ring) and the `chosen` glass, so the whole rectangle read as
// pressable — and the only element that actually opened the conversation was a
// `Button` wrapped around the title. Pressing the metadata line, the working
// directory, the timestamp, or the empty space beside them did nothing at all.
// That is a "switching feels wrong" complaint that can be read off the source:
// the states are on the card, the action was in a child.
//
// Three assertions, each of which the round before this one would have failed:
//
//  1. exactly one thing in app/ opens a session, and it is the block that calls
//     itself a button (not a title-sized child inside it);
//  2. that block is a keyboard target (`focusable: true`) and holds the
//     contract's hit floor — the title button was the only thing meeting it,
//     which is why the row was tall and still unclickable. The floor moved into
//     the theme in `dda19b8` (37 `hit: 48` and 5 `minHeight: 48` became
//     `theme.hitMin()`), so the assertion reads the token and the token's value:
//     a literal here would be the drift that round removed.
//  3. the title is not a `Button` again: no `Button(` block carries the row's
//     title type (`bodyStrongFont()`). A button inside a button is two tab stops
//     for one action, and one of them does nothing.
var (
	// The declaration form: `on press {`, at the start of a token on its own line.
	onPress = regexp.MustCompile(`(?m)^[ \t]*on press[ \t]*\{`)
	// The row's title type, used to tell the title's block from the answer chips
	// that legitimately ride inside the same card.
	titleType = "bodyStrongFont()"
)

func TestTheSessionRowOpensFromTheWholeCard(t *testing.T) {
	src := asukaFiles(t)["app/app.asuka"]
	if src == "" {
		t.Fatal("app/app.asuka was not read; the walk is looking in the wrong place")
	}

	// 1. The one place that opens a session.
	var openers []string
	for _, m := range onPress.FindAllStringIndex(src, -1) {
		block := blockAround(src, m[0])
		if strings.Contains(block, "emit open()") {
			openers = append(openers, block)
		}
	}
	if len(openers) != 1 {
		t.Fatalf("found %d blocks that `emit open()`; a session row must have exactly one "+
			"press target, and it must be the card", len(openers))
	}
	card := openers[0]

	// 2. The card is the button, and it is big enough to be one.
	if !roleButton.MatchString(card) {
		t.Errorf("the block that opens a session does not declare `role: .button`; the card " +
			"answers presses but is not a button in the accessibility tree")
	}
	if !strings.Contains(card, "focusable: true") {
		t.Errorf("the block that opens a session is not focusable; the keyboard cannot reach it")
	}
	if !strings.Contains(card, "minHeight: theme.hitMin()") {
		t.Errorf("the block that opens a session declares no `minHeight: theme.hitMin()`; the " +
			"contract's hit floor belonged to the title, not to the card")
	}
	// The token's value, read from the theme: 48 is the phone's floor and 44 the
	// desk's, and neither may drop below 44 (the contract's own number).
	theme := asukaFiles(t)["app/theme/theme.asuka"]
	hit := regexp.MustCompile(`(?s)pub fn hitMin\(\) -> float \{.*?if compact\(\) \{ (\d+) \} else \{ (\d+) \}`)
	m := hit.FindStringSubmatch(theme)
	if m == nil {
		t.Fatalf("app/theme/theme.asuka: hitMin() is not the compact/desk pair this test reads")
	}
	for _, v := range m[1:] {
		if n, _ := strconv.Atoi(v); n < 44 {
			t.Errorf("theme.hitMin() answers %s, under the contract's 44-point floor", v)
		}
	}

	// 3. The title is not a button again.
	for _, m := range regexp.MustCompile(`Button\(`).FindAllStringIndex(src, -1) {
		block := blockAround(src, m[0])
		if strings.Contains(block, titleType) {
			line := 1 + strings.Count(src[:m[0]], "\n")
			t.Errorf("app/app.asuka:%d: a `Button(` carries the row title's type (`%s`); the "+
				"press belongs to the card, so a title button is a second tab stop for one "+
				"action", line, titleType)
		}
	}
}
