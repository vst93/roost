package ui

import (
	"strings"
	"testing"
)

// Fix owns the available command width while Copy keeps its intrinsic width.
// A wrapped command remains selectable and copies its original, unbroken text.
func fixWrapProblems(src string) []string {
	var problems []string
	fix := componentBody(src, "component Fix(")
	selectable := componentBody(fix, "Selectable")
	if selectable == "" {
		problems = append(problems, "command must remain selectable")
	}
	for _, prop := range []string{"basis: 0", "grow: 1", "shrink: 1", "minWidth: 0"} {
		if !strings.Contains(selectable, prop) {
			problems = append(problems, "command cannot flex: missing "+prop)
		}
	}
	text := componentBody(selectable, "Text(command)")
	if !strings.Contains(text, "width: 100%") {
		problems = append(problems, "command text must inherit its available width")
	}
	if !strings.Contains(text, "lines: 0") {
		problems = append(problems, "command must show all lines")
	}
	// GlyphLabel arguments contain conditional braces; its action is the final child.
	copy := ""
	if at := strings.Index(fix, "icons.GlyphLabel("); at >= 0 {
		copy = fix[at:]
	}
	if !strings.Contains(copy, "shrink: 0") {
		problems = append(problems, "Copy must keep its width")
	}
	if !strings.Contains(copy, "device.copy(command)") {
		problems = append(problems, "Copy must preserve the original command")
	}
	return problems
}

func TestFixCommandWrapsWithinTheReadingColumn(t *testing.T) {
	for _, problem := range fixWrapProblems(appSource(t, settingsPath)) {
		t.Error(problem)
	}
}

func TestFixWrapGateCanFail(t *testing.T) {
	const good = `component Fix(command: string) {
 Row {
  Selectable {
   basis: 0
   grow: 1
   shrink: 1
   minWidth: 0
   Text(command) { width: 100%; lines: 0 }
  }
  icons.GlyphLabel("Copy") { shrink: 0; on press { device.copy(command) } }
 }
}`
	for _, c := range []struct{ name, from, to, want string }{
		{"intrinsic width", "basis: 0", "basis: .auto", "cannot flex"},
		{"unbounded text", "width: 100%", "", "inherit"},
		{"truncation", "lines: 0", "lines: 1", "all lines"},
		{"collapsing Copy", "shrink: 0", "shrink: 1", "keep its width"},
		{"selection lost", "Selectable", "Column", "selectable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			problems := fixWrapProblems(strings.Replace(good, c.from, c.to, 1))
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Fatalf("mutation escaped its rule (%s): %v", c.want, problems)
			}
		})
	}
	if problems := fixWrapProblems(good); len(problems) != 0 {
		t.Fatalf("valid fixture rejected: %v", problems)
	}
}
