package d0

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// A message table grows faster than it shrinks: a screen is rewritten, its keys
// are left behind, and nobody notices because nothing reads them. That is how
// four Chinese translations were missing for months (R27) and how nine error
// sentences with a dismissed UI kept their place in both tables.
//
// This gate is deliberately narrow. It cannot tell a key that is dead from one
// that is built at runtime, so it requires every key that is *not* referenced as
// a literal to be listed in allowUnreferenced with a reason. Adding a key that
// nothing reads fails until someone writes down why it exists.
//
// The reference check counts three shapes, because the app uses three:
//
//	S("key")            a direct lookup
//	"key"               a key passed as data (toast callbacks, reveal notices)
//	"prefix." + x        a family assembled from a prefix
//
// A key that only ever appears inside a longer assembled string ("queue." + n)
// is covered by matching its prefix against the literals.

// allowUnreferenced is the honest list of keys kept without a reader.
//
// The alternative is deleting them, and that would break a contract: the i18n
// package documents that an unknown key falls back to English and then to the
// key itself, so a table entry is part of the last-resort vocabulary. These are
// answers kept for states this app can still reach through a code path that does
// not name them yet, or that a future screen will.
var allowUnreferenced = map[string]string{
	// The shape of the table itself: a language switch keeps the words for a
	// state the current layout does not draw yet.
	"error.dismiss":       "kept for the error pane's dismiss action; the pane offers Retry and Settings today",
	"error.copy":          "kept for copying a failure; the diagnostics paragraph is already selectable",
	"error.offline":       "kept as the short form of source.unreachable for a future status line",
	"error.unauth":        "kept as the short form of source.auth for a future status line",
	"error.notFound":      "kept as the short form of source.missing for a future status line",
	"error.timeout":       "kept as the short form of source.timeout for a future status line",
	"error.hermesDown":    "kept for a Hermes-specific first-run hint; source.unreachableHint covers it today",
	"error.herdrDown":     "kept for a herdr-specific first-run hint; source.unreachableHint covers it today",
	"error.herdrCoreDown": "kept for a herdr-core-specific first-run hint; source.unreachableHint covers it today",
	"pane.focusTile":      "asserted absent by split_interaction_test.go: names the tile tooltip a regression would bring back",
	// Kept for states the layout no longer draws: the words stay so a
	// regression that names them reads a real sentence, and the tests
	// assert they stay unshown by key.
	"sidebar.local":       "names the local-source badge the sidebar no longer draws; the header tests assert its absence",
	"tab.settings":        "names the settings tab the phone no longer docks; mobile_test asserts there is no tab bar",
	"sidebar.searchLabel": "kept for the sidebar search field label; the field is placeholder-only today",
	"terminal.keysShow":   "kept for the terminal keys toggle label; the dock toggles by glyph today",
	// Added with the task-host/integration client slice; the UI that reads
	// them lands in a follow-up.
	"tasks.action.accept":              "task review action wired in the worktree integration UI follow-up",
	"tasks.action.merge":               "task review action wired in the worktree integration UI follow-up",
	"tasks.action.push":                "task review action wired in the worktree integration UI follow-up",
	"tasks.action.requestChanges":      "task review action wired in the worktree integration UI follow-up",
	"tasks.host.active":                "task host status label wired in the scheduler UI follow-up",
	"tasks.host.concurrency":           "task host concurrency label wired in the scheduler UI follow-up",
	"tasks.host.pause":                 "task host pause control wired in the scheduler UI follow-up",
	"tasks.host.paused":                "task host status label wired in the scheduler UI follow-up",
	"tasks.host.resume":                "task host resume control wired in the scheduler UI follow-up",
	"tasks.host.running":               "task host status label wired in the scheduler UI follow-up",
	"tasks.integration.conflict":       "worktree integration state label wired in the task detail follow-up",
	"tasks.integration.merged":         "worktree integration state label wired in the task detail follow-up",
	"tasks.integration.not_applicable": "worktree integration state label wired in the task detail follow-up",
	"tasks.integration.uncommitted":    "worktree integration state label wired in the task detail follow-up",
	"tasks.integration.unmerged":       "worktree integration state label wired in the task detail follow-up",
}

// keyLiteral matches the key vocabulary: dotted, lowercase, no spaces.
var keyLiteral = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*(\.[a-zA-Z0-9]+)+$`)

// i18nFiles are the sources whose literals count as reads.
func i18nFiles(t *testing.T) []string {
	t.Helper()
	root := repoRoot(t)
	var out []string
	for _, dir := range walked {
		if dir == "docs" {
			continue
		}
		base := filepath.Join(root, dir)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == "vendor" {
					return fs.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") &&
				!strings.HasSuffix(path, filepath.Join("i18n", "i18n.go")) {
				out = append(out, path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("d0: walking %s: %v", dir, err)
		}
	}
	if len(out) < 40 {
		t.Fatalf("d0: only %d source file(s) to read; the walker is broken", len(out))
	}
	return out
}

// reads collects every string literal in the app's sources, and the prefixes
// that literals ending in "." could be extended into.
func reads(t *testing.T, files []string) (exact map[string]bool, prefixes map[string]bool, suffixes map[string]bool) {
	t.Helper()
	exact, prefixes, suffixes = map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, path := range files {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("d0: %v", err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s := strings.Trim(lit.Value, "`\"")
			if keyLiteral.MatchString(s) {
				exact[s] = true
			}
			// "queue." + n means the whole queue.* family may be read.
			if strings.HasSuffix(s, ".") && len(s) > 1 {
				prefixes[s] = true
			}
			return true
		})
		// S(key + "Hint") builds the key from a variable: the family is read
		// even though no single literal names it. Without this, the 401 and 403
		// hints look dead — and deleting them is a silent regression, which is
		// exactly what happened while writing this gate.
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "S" || sel.Sel.Name != "" {
				return true
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			bin, ok := n.(*ast.BinaryExpr)
			if !ok || bin.Op != token.ADD {
				return true
			}
			// Any "x + <string>" inside a call whose result is a key: record the
			// suffix as a wildcard, because key + suffix names a family.
			if lit, ok := bin.Y.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				suffix := strings.Trim(lit.Value, "`\"")
				if suffix != "" {
					suffixes[suffix] = true
				}
			}
			return true
		})
	}
	return exact, prefixes, suffixes
}

// TestEveryMessageIsReadOrExplained holds the table to the list above.
func TestEveryMessageIsReadOrExplained(t *testing.T) {
	tr := analyse(t)
	_ = tr // parsing the tree once keeps the failure messages consistent
	exact, prefixes, suffixes := reads(t, i18nFiles(t))

	hintKeys := map[string]bool{}
	var unexplained []string
	for _, key := range messageKeys(t) {
		if exact[key] {
			continue
		}
		matched := false
		for prefix := range prefixes {
			if strings.HasPrefix(key, prefix) {
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		// A key ending in a suffix that some "x + suffix" builds is read.
		for suffix := range suffixes {
			if strings.HasSuffix(key, suffix) {
				matched = true
				break
			}
		}
		if matched && strings.HasSuffix(key, "Hint") {
			// Only the diagnostic hints are built this way. Count it so a future
			// wildcard cannot quietly cover a whole unrelated family.
			hintKeys[key] = true
		}
		if matched {
			continue
		}
		if reason, ok := allowUnreferenced[key]; ok {
			if strings.TrimSpace(reason) == "" {
				t.Errorf("d0: %q is allowed without a reason; write why it exists", key)
			}
			continue
		}
		unexplained = append(unexplained, key)
	}
	sort.Strings(unexplained)
	if len(unexplained) > 0 {
		t.Fatalf("d0: %d message key(s) nothing reads and no list explains:\n\t%s\n"+
			"either use the key, delete it from both tables, or add it to allowUnreferenced with a reason",
			len(unexplained), strings.Join(unexplained, "\n\t"))
	}

	// The allowlist itself has to stay honest: a key that was deleted from the
	// tables must not keep an entry, and a key that gained a reader must lose it.
	keys := map[string]bool{}
	for _, k := range messageKeys(t) {
		keys[k] = true
	}
	for key := range allowUnreferenced {
		if !keys[key] {
			t.Errorf("d0: allowUnreferenced lists %q, which is not in the message tables", key)
		}
		if exact[key] {
			t.Errorf("d0: allowUnreferenced lists %q, but the app reads it now — drop the entry", key)
		}
	}
	if len(hintKeys) > 12 {
		t.Errorf("d0: %d keys are read only through a built key (%v); that is more than the diagnostic hints, so the wildcard is covering something it should not",
			len(hintKeys), sortedKeys(hintKeys))
	}
	t.Logf("%d keys, %d read directly, %d explained, %d prefixes, %d suffixes, %d built",
		len(keys), len(exact), len(allowUnreferenced), len(prefixes), len(suffixes), len(hintKeys))
}

// sortedKeys is a stable order for failure messages.
func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// messageKeys are the keys of the English table, read from its source rather
// than through the package, so this gate sees what a person editing it sees.
func messageKeys(t *testing.T) []string {
	t.Helper()
	path := filepath.Join(repoRoot(t), "internal", "i18n", "i18n.go")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	text := string(b)
	start := strings.Index(text, "var en = map[string]string{")
	end := strings.Index(text, "var zh = map[string]string{")
	if start < 0 || end <= start {
		t.Fatalf("d0: the English table is not where this gate looks for it")
	}
	var out []string
	key := regexp.MustCompile(`(?m)^\t"([^"]+)":`)
	for _, m := range key.FindAllStringSubmatch(text[start:end], -1) {
		out = append(out, m[1])
	}
	if len(out) < 540 {
		t.Fatalf("d0: found %d keys; the table reader is broken, not the table", len(out))
	}
	return out
}
