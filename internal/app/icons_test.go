package app

import (
	"github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

func TestIconSetIsComplete(t *testing.T) {
	set := iconSet()
	if len(set) < 15 {
		t.Fatalf("%d icons parsed, want the full set", len(set))
	}
	for name, svg := range // The icon set's promise, as a test.
	//
	// An icon is worth having only if it is consistent: drawn on the same grid, at
	// the same weight, and always paired with a name a screen reader can read. Each
	// of those has a way of rotting silently — a stray character left behind in a
	// button, a 20-point drawing sneaked into a 16-point set, an icon-only button
	// that lost its Label — so each is measured here rather than remembered.
	// TestIconSetIsComplete parses every drawing in the set, so a renamed or
	// unshipped file fails at test time rather than panicking in the first frame.
	// The names the interface asks for by string are the set: a typo here is a
	// panic in a frame, which is the worst place to find it.
	// TestIconsAreSixteenPointGrid pins the canvas. One icon drawn at another size
	// would render at a different weight beside its neighbours, which is exactly
	// what a hand-drawn set must not do.
	// An agent's own mark is a vendor's drawing, not one of roost's: it is a
	// filled path on a 24-point canvas, and it keeps its own geometry because
	// redrawing someone's logo is how a logo becomes wrong. What it must share
	// is the one rule that makes it sit in the interface at all: it takes its
	// colour from the text, and it carries no gradient or filter, so it draws
	// in the same single ink as everything beside it.
	// A vendor's mark keeps the vendor's colours, and a gradient is one
	// of them: recolouring a logo makes it a different logo, and the
	// reason to draw it is recognition. What it may not do is carry its
	// own size — the box is what makes a row of them look like a row —
	// or a filter, which is a rendering cost in a list.
	// Each vendor draws on its own canvas — 24 for the LobeHub marks, 800
	// for Pi's — so what is pinned is that there is a viewBox at all: a
	// mark without one cannot be scaled into the box, and one with its
	// own width and height ignores it.
	// TestNoCharacterIconsLeftInTheUI is the replacement's own gate: the characters
	// that used to stand in for drawings must be gone from the interface.
	//
	// It reads the source rather than the frame because a glyph that is no longer
	// drawn still compiles, and the next person would put it back. It judges string
	// literals, not characters anywhere in the file: the shortcut guide's "↑ / ↓ /
	// Enter" is the name of a key a person presses, which is a word, not a drawing.
	// The glyphs that stood in for icons before the set existed. They are not
	// forbidden characters in general — "·" separates metadata and "…" ends an
	// ellipsis — only as a mark that is drawn in place of an icon.
	// A literal carrying a letter or a digit is prose or a key name,
	// not a mark: the guide explains which keys to press.
	// stripLineComment drops a trailing // comment, so prose that explains why a
	// glyph was removed does not count as still using it.
	// stringLiterals returns the contents of the double-quoted literals on one line.
	// It does not understand every corner of Go's syntax — an escaped quote inside a
	// literal would confuse it — because the files it reads are this package's own
	// and a miss only makes the gate quieter, never wrong about a real mark.
	// TestEveryButtonHasAName walks the whole accessibility tree of the window for
	// each empty state and the main screens: no button may be nameless. An icon-only
	// button without a Label is the exact failure this task exists to prevent.
	// A name of punctuation only is a glyph with a Label of itself.
	set {
		if svg == nil {
			t.Errorf("icon %q parsed to nil", name)
		}
	}
	for _, name := range []string{"gear", "help", "plus", "close", "chevron-left", "chevron-right", "chevron-down", "arrow-left", "arrow-right", "arrow-up", "arrow-down", "search", "refresh", "more", "filter", "send", "stop", "copy", "queue", "inbox", "tasks", "sessions", "chat", "terminal", "alert", "check", "expand", "fold", "lock", "context", "monitor", "sun", "moon", "width-narrow", "width-wide", "fold-all", "unfold-all", "agent", "tool", "remote", "agent-claude", "agent-codex", "agent-copilot", "agent-openai", "agent-pi", "hermes-logo", "herdr-logo", "folder", "branch", "history", "unified", "split-right", "split-down"} {
		if _, ok := set[name]; !ok {
			t.Errorf("icon %q is named by the interface but not embedded", name)
		}
	}
}

func TestIconsAreSixteenPointGrid(t *testing.T) {
	entries, err := iconFS.ReadDir("icons")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no icons embedded")
	}
	for _, e := range entries {
		data, err := iconFS.ReadFile(filepath.Join("icons", e.Name()))
		if err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		body := string(data)
		if (strings.HasPrefix(e.Name(), "agent-") && e.Name() != "agent.svg") || strings.HasSuffix(e.Name(), "-logo.svg") {
			if strings.Contains(body, "<filter") {
				t.Errorf("%s: a vendor mark uses a filter", e.Name())
			}
			if !strings.Contains(body, "viewBox=") {
				t.Errorf("%s: a vendor mark has no viewBox", e.Name())
			}
			if strings.Contains(body, "width=\"1em\"") || strings.Contains(body, "height=\"1em\"") {
				t.Errorf("%s: a vendor mark carries its own size instead of taking the box", e.Name())
			}
			if strings.HasSuffix(e.Name(), "-logo.svg") && !strings.Contains(body, "currentColor") {
				t.Errorf("%s: a vendor mark does not take its colour from the text", e.Name())
			}
			continue
		}
		if !strings.Contains(body, `viewBox="0 0 16 16"`) {
			t.Errorf("%s: not a 16-point canvas", e.Name())
		}
		if !strings.Contains(body, `stroke-width="1.5"`) {
			t.Errorf("%s: not drawn at the set's 1.5-point weight", e.Name())
		}
		if !strings.Contains(body, "currentColor") {
			t.Errorf("%s: does not take its colour from the text", e.Name())
		}
		if strings.Contains(body, "linearGradient") || strings.Contains(body, "<filter") {
			t.Errorf("%s: uses a gradient or filter; the set is strokes only", e.Name())
		}
	}
}

func TestNoCharacterIconsLeftInTheUI(t *testing.T) {
	banned := []string{"⚙", "◇", "⇢", "★", "☆", "✕", "‹", "›", "⌕", "⟳", "⋯", "▸", "▾", "↑", "↓"}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			for _, lit := range stringLiterals(stripLineComment(line)) {
				if hasLetterOrDigit(lit) {
					continue
				}
				for _, g := range banned {
					if strings.Contains(lit, g) {
						t.Errorf("%s:%d still draws %q as a mark (in %q); use the icon set", name, i+1, g, lit)
					}
				}
			}
		}
	}
	if checked < 20 {
		t.Fatalf("scanned only %d files; the walker is broken, not the tree", checked)
	}
}

func stripLineComment(line string) string {
	if i := strings.Index(line, "//"); i >= 0 {
		return line[:i]
	}
	return line
}

func stringLiterals(line string) []string {
	var out []string
	for {
		i := strings.IndexByte(line, '"')
		if i < 0 {
			return out
		}
		line = line[i+1:]
		j := strings.IndexByte(line, '"')
		if j < 0 {
			return out
		}
		out = append(out, line[:j])
		line = line[j+1:]
	}
}

func TestEveryButtonHasAName(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	a.open(g[0].Rows[0].Session.Key())
	waitLoad(t, a)
	for _, scene := range []struct {
		name string
		set  func()
	}{{"chat", func() {
	}}, {"no-session", func() {
		a.hasSel.Set(false)
	}}, {"settings", func() {
		a.openSettings()
	}}, {"help", func() {
		a.screen.Set(ScreenChat)
		a.openShortcutHelp()
	}}} {
		scene.set()
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		named := 0
		for _, node := range tt.AccessAll() {
			if node.Role != ui.RoleButton {
				continue
			}
			named++
			if strings.TrimSpace(node.Name) == "" {
				t.Errorf("%s: a button at %v has no accessible name", scene.name, node.Bounds)
			}
			if !hasLetterOrDigit(node.Name) {
				t.Errorf("%s: button %q is named by a mark, not a word", scene.name, node.Name)
			}
		}
		if named == 0 {
			t.Errorf("%s: no buttons in the tree; the screen is not what this test thinks", scene.name)
		}
	}
}
func hasLetterOrDigit(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}
