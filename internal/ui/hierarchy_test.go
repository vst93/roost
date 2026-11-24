package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A conversation's hierarchy, in one place (docs/DESIGN.md §4, M247-U13).
//
// V1 put five type steps in app/theme and moved every literal size there, but a
// step is only a step if the right element takes the right one. The transcript —
// the one screen a person actually reads — had two elements at the *body's* own
// weight and colour:
//
//   - the speaker line (`You` / `Agent`) was `bodyStrongFont()` in `palette.text`,
//     i.e. 15pt semibold in the same colour as the sentence it labels, so every
//     exchange drew as an even wall of bold text;
//   - the folded tool row (`▸ terminal`) was the UI step in the body's colour and
//     in the proportional face, while the same tool's output, one press later, is
//     monospaced and grey — one thing drawn two ways.
//
// §4 says: speaker `11px text2`, tool row `mono 12 text3`. The gate below holds
// those two lines to it, because a number that only lives in a document is a
// number the next edit rolls back.

type speakerLine struct {
	offset int
	block  string
}

// speakerLines finds every `Text(speakerLabel(...))` widget in Asuka source and
// returns its block. Comment lines are skipped, the same way textWidgets skips
// them: a paragraph about the speaker line is not one.
func speakerLines(src string) []speakerLine {
	var out []speakerLine
	for _, w := range textWidgets(src) {
		head := "Text(speakerLabel("
		if !strings.HasPrefix(src[w.offset:], head) {
			continue
		}
		out = append(out, speakerLine{offset: w.offset, block: w.block})
	}
	return out
}

// glyphLabelBlocks returns the body of each `icons.GlyphLabel(` call in source.
func glyphLabelBlocks(src string) []string {
	var out []string
	for i := 0; ; {
		j := strings.Index(src[i:], "icons.GlyphLabel(")
		if j < 0 {
			return out
		}
		at := i + j
		i = at + 1
		lineStart := strings.LastIndex(src[:at], "\n") + 1
		if strings.HasPrefix(strings.TrimSpace(src[lineStart:at]), "//") {
			continue
		}
		brace := -1
		depth := 0
		for k := at + len("icons.GlyphLabel(") - 1; k < len(src); k++ {
			switch src[k] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if depth == 0 {
				// the argument list closed; the body is the braced block after it
				if b := strings.IndexByte(src[k:], '{'); b >= 0 {
					brace = k + b
				}
				break
			}
		}
		if brace < 0 {
			continue
		}
		start := brace
		depth, end := 0, -1
		for k := start; k < len(src); k++ {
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
		out = append(out, src[start:end+1])
	}
}

// speakerProblems is the rule, so the gate and its own fixture read one copy.
func speakerProblems(src string) []string {
	var problems []string
	for _, l := range speakerLines(src) {
		line := 1 + strings.Count(src[:l.offset], "\n")
		where := "transcript.asuka:" + strconv.Itoa(line) + ": "
		if !strings.Contains(l.block, "theme.metaFont()") {
			problems = append(problems, where+"speaker line has no theme.metaFont() (docs/DESIGN.md §4: 11px)")
		}
		if !strings.Contains(l.block, "theme.palette.text2") {
			problems = append(problems, where+"speaker line is not drawn in theme.palette.text2")
		}
		if strings.Contains(l.block, "bodyStrongFont") {
			problems = append(problems, where+"speaker line is in the body's own step — it shouts as loud as the sentence it names")
		}
	}
	return problems
}

func appSource(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

func TestTheSpeakerLineIsNotTheSentence(t *testing.T) {
	src := appSource(t, "app/transcript.asuka")
	lines := speakerLines(src)
	if len(lines) < 2 {
		t.Fatalf("found %d speaker lines in app/transcript.asuka; the walk is looking in the wrong place", len(lines))
	}
	for _, p := range speakerProblems(src) {
		t.Error(p)
	}
}

func TestTheToolRowReadsLikeTheToolOutput(t *testing.T) {
	src := appSource(t, "app/transcript.asuka")
	var tool string
	for _, block := range glyphLabelBlocks(src) {
		if strings.Contains(block, "on press { expanded = !expanded }") {
			tool = block
		}
	}
	if tool == "" {
		t.Fatal("no folded tool row (GlyphLabel that toggles `expanded`) in app/transcript.asuka")
	}
	if !strings.Contains(tool, "font: theme.monoFont()") {
		t.Error("the folded tool row is not monospaced; its own output, one press later, is (docs/DESIGN.md §4)")
	}
	if !strings.Contains(tool, "textTint: theme.palette.text3") {
		t.Error("the folded tool row is not in theme.palette.text3 — a tool's name is not body copy")
	}
}

func TestGlyphLabelCanBeToldWhichFaceToUse(t *testing.T) {
	src := appSource(t, "app/icons/controls.asuka")
	if !strings.Contains(src, "prop font: Font = theme.uiFont()") {
		t.Error("GlyphLabel has no font: knob, so no call site can set a tool's name in the tool's face")
	}
	if !strings.Contains(src, "else { font }") {
		t.Error("GlyphLabel declares font: but does not use it in its Text(")
	}
}

// The gate's own fixture: the same rule, on a source that was rolled back to the
// old shape. Both halves have to go red, or the assertions above are decoration.
func TestTheHierarchyGateCanFail(t *testing.T) {
	const old = `        Text(speakerLabel(e.type)) { grow: 1; font: theme.bodyStrongFont(); color: theme.palette.text }`
	if got := speakerProblems(old); len(got) == 0 {
		t.Errorf("the gate passed a speaker line drawn in the body's step: %q", old)
	}
	const fixed = `        Text(speakerLabel(e.type)) { grow: 1; font: theme.metaFont(); color: theme.palette.text2 }`
	if got := speakerProblems(fixed); len(got) != 0 {
		t.Errorf("the gate is red on the shape it asks for: %v", got)
	}
}
