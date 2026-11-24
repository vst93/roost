package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every `Text(` in app/ has to ask the theme for a step (docs/DESIGN.md §2,
// M240-U6).
//
// V1 put the five steps in app/theme and moved the 87 `Font(size:)` literals
// there, but it only moved the lines that had said a size at all. Twenty-one
// `Text(` blocks in app/ said nothing, so they drew at the platform default —
// 11pt on Linux GTK, smaller than the 12pt metadata beside them and a long way
// under the 15pt body. They were exactly the lines a person reads when
// something is not working: `Nothing here yet`, `Loading transcript…`, the
// composer's `Sending…`, the hub's `refused live updates: HTTP 401`.
//
// So the rule is the same shape as the size gate: the *absence* of a size is
// the bug, and a view that forgets one now fails here rather than falling back
// to whatever the platform picked.
//
// Two rules:
//
//  1. every `Text(` widget in app/ declares `font:`;
//  2. what it declares comes from the theme (`theme.` …), never a number.
//
// `ScreenText(`, `turnText(` and `blockedText(` are functions, not widgets:
// the identifier check below is what keeps them out.

type textWidget struct {
	offset int
	block  string
}

// textWidgets finds every `Text(` widget call in one file of Asuka source and
// returns its block (`{ … }`), which is where a `font:` has to live. Comment
// lines are skipped: a paragraph of prose that mentions `Text(` is not a widget.
func textWidgets(src string) []textWidget {
	var out []textWidget
	for i := 0; ; {
		j := strings.Index(src[i:], "Text(")
		if j < 0 {
			break
		}
		at := i + j
		i = at + len("Text(")
		// A widget, not a function whose name ends in Text: look at the byte
		// before the call.
		if at > 0 {
			c := src[at-1]
			if c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
				continue
			}
		}
		// Skip a whole comment line, wherever the call sits on it.
		lineStart := strings.LastIndex(src[:at], "\n") + 1
		head := strings.TrimSpace(src[lineStart:at])
		if strings.HasPrefix(head, "//") {
			continue
		}
		// Skip the copy gate's own fixture lines: they are source-in-a-string,
		// and the gate that owns them reads them on purpose.
		lineEnd := strings.Index(src[at:], "\n")
		if lineEnd < 0 {
			lineEnd = len(src)
		} else {
			lineEnd += at
		}
		if strings.Contains(src[lineStart:lineEnd], "copy-gate: fixture") {
			continue
		}
		// The call's block: skip the argument list, then take the braced body.
		brace := -1
		depth := 1 // inside Text(
		for k := at + len("Text("); k < len(src); k++ {
			switch src[k] {
			case '(', '{':
				depth++
			case ')', '}':
				depth--
				if depth == 0 {
					if src[k] == ')' {
						// argument list closed: the body follows
						if b := strings.IndexByte(src[k:], '{'); b >= 0 {
							brace = k + b
						}
					}
					k = len(src)
				}
			}
			if brace >= 0 {
				break
			}
		}
		if brace < 0 {
			continue
		}
		depth = 0
		end := -1
		for k := brace; k < len(src); k++ {
			switch src[k] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					end = k
				}
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			continue
		}
		out = append(out, textWidget{offset: at, block: src[brace : end+1]})
	}
	return out
}

// fontOf is the value a block gives `font:`, up to the end of its clause. A
// multi-line value (`font: if prominent { … } else { … }`) is read up to the
// newline, which is enough to tell a theme step from a number.
func fontOf(block string) (string, bool) {
	k := strings.Index(block, "font:")
	if k < 0 {
		return "", false
	}
	rest := block[k+len("font:"):]
	if e := strings.IndexAny(rest, ";\n}"); e >= 0 {
		rest = rest[:e]
	}
	return strings.TrimSpace(rest), true
}

func TestEveryTextWidgetAsksTheThemeForAStep(t *testing.T) {
	root := filepath.Join("..", "..")
	var checked int
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "dist", "release", "build":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".asuka") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if !strings.HasPrefix(rel, "app/") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(b)
		for _, w := range textWidgets(src) {
			checked++
			line := 1 + strings.Count(src[:w.offset], "\n")
			font, ok := fontOf(w.block)
			if !ok {
				t.Errorf("%s:%d: Text( has no font: — it would draw at the platform default instead of a theme step", rel, line)
				continue
			}
			if !strings.Contains(font, "theme.") {
				t.Errorf("%s:%d: font: %s does not come from the theme (%s); ask for a step", rel, line, font, typeHome)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	if checked < 100 {
		t.Fatalf("only %d Text( widgets scanned; the walk is looking in the wrong place", checked)
	}
}

// The gate's own fixtures: it has to go red on a widget with no font, and stay
// quiet about the functions whose names happen to end in Text.
func TestTheTextFontGateCanFail(t *testing.T) {
	missing := `Text(tr.empty()) { color: theme.palette.text2 }`
	if w := textWidgets(missing); len(w) != 1 {
		t.Fatalf("a one-line widget should be one block, got %d", len(w))
	} else if _, ok := fontOf(w[0].block); ok {
		t.Errorf("%q has no font: but the gate read one", missing)
	}

	present := `Text(status) {
  grow: 1
  font: theme.uiFont()
  color: theme.palette.blocked
}`
	if w := textWidgets(present); len(w) != 1 {
		t.Fatalf("a multi-line widget should be one block, got %d", len(w))
	} else if f, ok := fontOf(w[0].block); !ok || f != "theme.uiFont()" {
		t.Errorf("font: read as %q (ok=%v), want theme.uiFont()", f, ok)
	}

	// A number is not a step: the same rule the size gate enforces, seen from
	// this side.
	num := `Text(status) { font: Font(size: 13) }`
	if w := textWidgets(num); len(w) != 1 {
		t.Fatalf("want one block, got %d", len(w))
	} else if f, _ := fontOf(w[0].block); strings.Contains(f, "theme.") {
		t.Errorf("font: %s should not look like a theme step", f)
	}

	// Functions named …Text are not widgets, and a comment that mentions one
	// is not either.
	for _, fn := range []string{`let s = ScreenText(text: x)`, `let s = turnText(raw)`, `Text(x)`} {
		if got := textWidgets(fn); len(got) != 0 {
			t.Errorf("%q should not be read as a widget, got %d", fn, len(got))
		}
	}
	if got := textWidgets("// the copy gate reads `Text(if kind == \"secret\" …)` as a word"); len(got) != 0 {
		t.Errorf("a comment line is not a widget, got %d", len(got))
	}
}
