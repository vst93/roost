package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A text field is a surface, not a platform widget (docs/M243-U9.md).
//
// V4 gave the window three glass layers and put the composer on L2, but the
// *field* inside that card was still a GTK `GtkEntry`: the desktop's own frame,
// its own inset, its own corner radius. Nineteen `TextField`s in app/ and
// eighteen of them said nothing at all about how they look, so:
//
//   - the settings sheet drew a platform box with a platform border inside an
//     L1 glass pane, at the platform's 11-point interface size — one step below
//     the 12-point metadata beside it and two below the 15-point body;
//   - the composer drew a card around a native frame, i.e. two boxes for one
//     input, with two different corner radii;
//   - every search row put a dark framed entry between two flat icons.
//
// `theme.field` (app/theme/theme.asuka) is the surface: `elevated` at the card
// layer's own numbers, an 8-point corner, a 1px hairline, `[8, 12]` of padding.
// `plain: true` is what makes it the *only* thing drawn — it drops the
// platform's frame (`entry.asuka-plain { background: none; box-shadow: none;
// padding: 0 }`, asuka v0.2.12 platform/linux/src/theme.c) and hands the field's
// look to the style.
//
// Three rules, because all three had a way of regressing:
//
//  1. every `TextField {` in app/ takes `style: theme.field` — a field styled by
//     the platform again is the bug this round fixed;
//  2. every one of them also says `plain: true` — a style under a native frame
//     is a surface nobody can see;
//  3. every one of them says `font:` from the theme, because the absence of a
//     size is what fell back to the platform's 11 points.
var (
	fieldWidget = "TextField {"
	fieldStyle  = "style: theme.field"
	fieldPlain  = "plain: true"
)

// fieldBlocks returns each `TextField {` in one file with the block that
// follows it, up to the brace that closes it.
func fieldBlocks(src string) []string {
	var out []string
	for i := 0; ; {
		j := strings.Index(src[i:], fieldWidget)
		if j < 0 {
			return out
		}
		at := i + j
		i = at + len(fieldWidget)
		// A comment that mentions the widget is not a widget.
		lineStart := strings.LastIndex(src[:at], "\n") + 1
		if strings.Contains(src[lineStart:at], "//") {
			continue
		}
		depth := 1
		end := len(src)
		for k := i; k < len(src); k++ {
			switch src[k] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					end = k
				}
			}
			if end != len(src) {
				break
			}
		}
		out = append(out, src[i:end])
		i = end
	}
}

// TestEveryTextFieldIsTheThemesSurface is rules 1–3.
func TestEveryTextFieldIsTheThemesSurface(t *testing.T) {
	files := asukaFiles(t)
	total := 0
	for path, src := range files {
		if strings.HasPrefix(path, "app/theme/") {
			continue
		}
		for n, block := range fieldBlocks(src) {
			total++
			if !strings.Contains(block, fieldStyle) {
				t.Errorf("%s: text field #%d does not take `%s` — a field drawn by the platform is a second, differently-coloured box", path, n+1, fieldStyle)
			}
			if !strings.Contains(block, fieldPlain) {
				t.Errorf("%s: text field #%d does not set `%s` — the platform frame paints over the style", path, n+1, fieldPlain)
			}
			if !strings.Contains(block, "font: theme.") {
				t.Errorf("%s: text field #%d names no theme font — it falls back to the platform's 11 points", path, n+1)
			}
		}
	}
	// A gate that finds nothing passes for the wrong reason.
	if total < 19 {
		t.Fatalf("found %d text fields in app/, want at least 19 (the round's own count)", total)
	}
}

// TestTheFieldStyleIsTheCardLayerQuietly pins the surface itself: the same three
// numbers as `card` (an 8-point corner, a 1px hairline, a background), so a
// later edit cannot quietly turn the field into a third, louder layer.
func TestTheFieldStyleIsTheCardLayerQuietly(t *testing.T) {
	files := asukaFiles(t)
	theme, ok := files["app/theme/theme.asuka"]
	if !ok {
		t.Fatal("app/theme/theme.asuka is missing")
	}
	at := strings.Index(theme, "pub style field {")
	if at < 0 {
		t.Fatal("theme.field is gone: a field's surface is a contract item (docs/M243-U9.md)")
	}
	end := strings.Index(theme[at:], "\n}")
	if end < 0 {
		t.Fatal("theme.field has no closing brace")
	}
	body := theme[at : at+end]
	for _, want := range []string{"radius: radiusRow", "border: 1", "borderColor: palette.hairline", "background: palette.elevated"} {
		if !strings.Contains(body, want) {
			t.Errorf("theme.field does not say `%s`: the field is L2's own numbers, not a new layer", want)
		}
	}
}

// TestTheFieldGateCanFail is the variant fixture: the same reader against a
// field that forgot the style, and one that forgot `plain`, must both be caught.
// Without it a passing gate is a gate nobody has seen work.
func TestTheFieldGateCanFail(t *testing.T) {
	bad := "component X {\n  TextField {\n    font: theme.uiFont()\n    plain: true\n  }\n}"
	if blocks := fieldBlocks(bad); len(blocks) != 1 || strings.Contains(blocks[0], fieldStyle) {
		t.Fatalf("the reader did not find a field without the style: %v", blocks)
	}
	bad = "component X {\n  TextField {\n    style: theme.field\n    font: theme.uiFont()\n  }\n}"
	if blocks := fieldBlocks(bad); len(blocks) != 1 || strings.Contains(blocks[0], fieldPlain) {
		t.Fatalf("the reader did not find a field without plain: %v", blocks)
	}
	good := "component X {\n  TextField {\n    style: theme.field\n    plain: true\n    font: theme.bodyFont()\n  }\n}"
	if blocks := fieldBlocks(good); len(blocks) != 1 ||
		!strings.Contains(blocks[0], fieldStyle) || !strings.Contains(blocks[0], fieldPlain) ||
		!strings.Contains(blocks[0], "font: theme.") {
		t.Fatalf("the reader rejected a field that is correct: %v", blocks)
	}
}

// TestTheFieldGateWalksTheWindow guards the reader itself: it has to see every
// file, or rule 1 is only true of the files it happened to open.
func TestTheFieldGateWalksTheWindow(t *testing.T) {
	files := asukaFiles(t)
	if len(files) < 20 {
		t.Fatalf("walked %d .asuka files under app/, want the window's own count", len(files))
	}
	if _, err := os.Stat(filepath.Join("..", "..", "app", "theme", "theme.asuka")); err != nil {
		t.Fatalf("stat: %v", err)
	}
}
