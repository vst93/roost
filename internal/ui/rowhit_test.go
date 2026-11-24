package ui

import (
	"regexp"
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
//     contract's 48-point hit floor (`minHeight: 48`) — the title button was the
//     only thing meeting it, which is why the row was tall and still unclickable;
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
	if !strings.Contains(card, "minHeight: 48") {
		t.Errorf("the block that opens a session declares no `minHeight: 48`; the contract's hit " +
			"floor belonged to the title, not to the card")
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
