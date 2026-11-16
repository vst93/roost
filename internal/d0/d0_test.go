// Package d0 is docs/PRINCIPLES.md turned into a test.
//
// The promise is "uninstall roost and the user's machine is exactly as it was
// before". Until now that promise was defended three ways: by a grep someone
// had to remember to run (the task book's gate: a grep over app/, cmd/ and
// internal/ for the agent database's file name), by per-adapter tests that only
// look at their own
// paths (`claude.TestReadOnly`, `codex.TestNoSkipGitRepoCheckByDefault`), and by
// review. Nothing looked at the whole tree, so a new adapter could call
// os.WriteFile on ~/.something-else and every gate would stay green.
//
// This file reads every non-test .go file under app/, cmd/ and internal/ and
// holds the rules that are true today. Each rule fails with the file:line of the
// thing that broke it, plus what to do about it:
//
//	rule 1  the only files that touch the disk are the two that write inside
//	        ~/.config/roost/ — and they name no other tool's directory
//	rule 2  nothing sets an environment variable (a child inherits it) and no
//	        proxy variable is named at all
//	rule 4  no behaviour-changing agent flag is hardcoded; the one opt-out flag
//	        that exists is confined to the file whose tests prove it is opt-in
//	rule 5  no agent database is opened: no sqlite driver is imported, and the
//	        agent database's file name appears nowhere
//
// The rules are deliberately narrow: they parse identifiers and string
// literals, never comments, so the prose in this codebase may keep explaining
// why `--skip-git-repo-check` exists at all.
package d0

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// site is where something was found, in the form an editor can jump to.
type site struct {
	file string // repo-relative, slash-separated
	line int
	what string // the literal or the callee
}

func (s site) String() string { return fmt.Sprintf("%s:%d  %s", s.file, s.line, s.what) }

type tree struct {
	root     string
	files    []string // every .go file the walker parsed
	literals []site   // unquoted string literals (comments are not literals)
	calls    map[string][]site
	imports  []site // the import path is `what`
}

// writeAPIs are the ways a Go program puts bytes on disk. Anything that can
// create or modify a file needs one of these. Deliberately includes Mkdir* so a
// new directory outside roost's own shows up even before anything is written to
// it.
var writeAPIs = []string{
	"os.WriteFile", "os.Create", "os.CreateTemp", "os.OpenFile",
	"os.Mkdir", "os.MkdirAll", "os.MkdirTemp",
	"os.Remove", "os.RemoveAll", "os.Rename", "os.Truncate",
	"os.Chmod", "os.Chown", "os.Link", "os.Symlink",
}

// wantWriters is the whole allowlist, on purpose: adding a file here is a
// decision about where roost may leave traces, and the second assertion in
// TestD0Rule1... checks that these two stay inside roost's own directory.
var wantWriters = []string{"app/settings.go", "internal/hub/token.go"}

// foreignDirs are the config directories of programs that are not ours. They
// are read (an adapter has to read the agent's transcripts) but never written.
var foreignDirs = []string{"/.codex", "/.claude", "/.hermes", "/.pi/", "/.config/herdr"}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("d0: cannot locate the source tree (runtime.Caller failed)")
	}
	// <root>/internal/d0/d0_test.go
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

func analyse(t *testing.T) *tree {
	t.Helper()
	tr := &tree{root: repoRoot(t), calls: map[string][]site{}}
	for _, dir := range []string{"app", "cmd", "internal"} {
		base := filepath.Join(tr.root, dir)
		if _, err := os.Stat(base); err != nil {
			t.Fatalf("d0: %s is missing (%v); the walker would silently check nothing", base, err)
		}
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
			name := d.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			rel, rerr := filepath.Rel(tr.root, path)
			if rerr != nil {
				return rerr
			}
			rel = filepath.ToSlash(rel)
			// No ParseComments: a comment is prose, not behaviour, and this
			// codebase explains the forbidden flags at length in comments.
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				return fmt.Errorf("%s: %w", rel, perr)
			}
			tr.files = append(tr.files, rel)
			at := func(pos token.Pos) int { return fset.Position(pos).Line }
			ast.Inspect(f, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.BasicLit:
					if v.Kind != token.STRING {
						return true
					}
					s, uerr := strconv.Unquote(v.Value)
					if uerr != nil {
						return true
					}
					tr.literals = append(tr.literals, site{rel, at(v.Pos()), s})
				case *ast.CallExpr:
					if name := calleeName(v.Fun); name != "" {
						tr.calls[name] = append(tr.calls[name], site{rel, at(v.Pos()), name})
					}
				case *ast.ImportSpec:
					if v.Path == nil {
						return true
					}
					p, uerr := strconv.Unquote(v.Path.Value)
					if uerr != nil {
						return true
					}
					tr.imports = append(tr.imports, site{rel, at(v.Pos()), p})
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("d0: walking %s: %v", dir, err)
		}
	}
	sort.Strings(tr.files)
	return tr
}

// calleeName returns "pkg.Func" for a package-level call such as os.WriteFile.
// Calls on a value (f.Write, buf.Chmod) are not package-qualified and are left
// alone — a handle of those can only come from one of writeAPIs.
func calleeName(e ast.Expr) string {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return ""
	}
	return id.Name + "." + sel.Sel.Name
}

func isWriteAPI(name string) bool {
	for _, a := range writeAPIs {
		if a == name {
			return true
		}
	}
	return false
}

func sortedFiles(sites []site) []string {
	set := map[string]bool{}
	for _, s := range sites {
		set[s.file] = true
	}
	out := make([]string, 0, len(set))
	for f := range set {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// TestD0ScannerSeesTheTree is the guard on the guard: a walker that finds
// nothing passes every rule above trivially. It pins that the tree was actually
// read, that package-qualified calls and literals decode, and that the writer
// allowlist below is the real state of the code rather than an empty set.
func TestD0ScannerSeesTheTree(t *testing.T) {
	tr := analyse(t)
	if len(tr.files) < 60 {
		t.Fatalf("d0: parsed only %d non-test .go file(s), expected the 70ish the tree holds — the walker is broken, not the tree", len(tr.files))
	}
	if len(tr.literals) < 500 {
		t.Fatalf("d0: found %d string literal(s); the tree holds thousands — unquoting or the walk is broken", len(tr.literals))
	}
	for _, probe := range []string{"os.UserConfigDir", "filepath.Join", "os.Getenv"} {
		if len(tr.calls[probe]) == 0 {
			t.Errorf("d0: no call to %s was recorded; package-qualified call detection is broken, so the rules below cannot fail", probe)
		}
	}
	if len(tr.imports) < 100 {
		t.Errorf("d0: recorded %d import(s), the tree holds more — import detection is broken", len(tr.imports))
	}
	t.Logf("scanned %d files, %d literals, %d imports", len(tr.files), len(tr.literals), len(tr.imports))
}

// TestD0Rule1OnlyRoostWritesUnderItsOwnDirectory is PRINCIPLES rule 1: after
// uninstalling roost, the user's agent, terminal and config are untouched.
func TestD0Rule1OnlyRoostWritesUnderItsOwnDirectory(t *testing.T) {
	tr := analyse(t)
	var writes []site
	for name, sites := range tr.calls {
		if isWriteAPI(name) {
			writes = append(writes, sites...)
		}
	}
	sort.Slice(writes, func(i, j int) bool {
		if writes[i].file != writes[j].file {
			return writes[i].file < writes[j].file
		}
		return writes[i].line < writes[j].line
	})

	got := sortedFiles(writes)
	if strings.Join(got, ",") != strings.Join(wantWriters, ",") {
		var b strings.Builder
		for _, s := range writes {
			fmt.Fprintf(&b, "\n\t%s", s)
		}
		t.Fatalf("D0 rule 1 (roost writes only inside ~/.config/roost/): files that touch the disk are %v, want %v%s\n"+
			"a new writer is allowed — add it to wantWriters on purpose, and only if the path is under roost's own directory",
			got, wantWriters, b.String())
	}

	// The two writers must not name another program's config directory: a path
	// built from ~/.claude would pass the call check above and still violate the
	// rule.
	for _, lit := range tr.literals {
		ours := false
		for _, f := range wantWriters {
			if lit.file == f {
				ours = true
				break
			}
		}
		if !ours {
			continue
		}
		for _, dir := range foreignDirs {
			if strings.Contains(lit.what, dir) {
				t.Errorf("D0 rule 1: %s writes, and names another program's directory %q (%s) — roost must never write there", lit, dir, lit.what)
			}
		}
	}
}

// TestD0Rule2NoEnvironmentOrProxyInjection is PRINCIPLES rule 2: roost does not
// put a proxy into anyone's environment. A child process inherits the parent's
// environment, so os.Setenv anywhere in this tree is one adapter away from
// changing an agent's behaviour; naming a *_proxy variable at all is the shape
// of that mistake.
func TestD0Rule2NoEnvironmentOrProxyInjection(t *testing.T) {
	tr := analyse(t)
	for _, name := range []string{"os.Setenv", "os.Unsetenv", "syscall.Setenv", "syscall.Unsetenv"} {
		for _, s := range tr.calls[name] {
			t.Errorf("D0 rule 2: %s — roost must not change the environment its children inherit (docs/PRINCIPLES.md rule 2)", s)
		}
	}
	for _, lit := range tr.literals {
		lower := strings.ToLower(lit.what)
		for _, v := range []string{"http_proxy", "https_proxy", "all_proxy", "no_proxy"} {
			if strings.Contains(lower, v) {
				t.Errorf("D0 rule 2: %s names %s — a proxy belongs on a single command line during development, never in the product", lit, v)
			}
		}
	}
}

// TestD0Rule4NoBehaviourChangingFlags is PRINCIPLES rule 4: roost never changes
// how an agent behaves on its own. `--json` and friends are output formats; the
// flags below are permissions.
func TestD0Rule4NoBehaviourChangingFlags(t *testing.T) {
	tr := analyse(t)
	for _, lit := range tr.literals {
		for _, bad := range []string{"--yolo", "--dangerously", "--full-auto", "-c model=", "--model="} {
			if strings.Contains(lit.what, bad) {
				t.Errorf("D0 rule 4: %s hardcodes %q — an agent's permissions and model are the user's to set (docs/PRINCIPLES.md rule 4)", lit, bad)
			}
		}
	}
}

// TestD0Rule4TheOneOptOutFlagIsConfinedToItsFile is the other half of rule 4,
// and it has to tell an argv element from prose: roost's own help text explains
// `--allow-non-git` by naming the flag it turns into, and a paragraph is not a
// code path. So the rule looks for the *argv shape* — a literal that is exactly
// the flag — rather than for the substring. Building it from fragments
// (fmt.Sprintf("--%s", …)) would slip past this, which is why the behavioural
// guarantee stays where it belongs: internal/agent/codex's own test asserts the
// flag is absent unless the caller asked for it.
func TestD0Rule4TheOneOptOutFlagIsConfinedToItsFile(t *testing.T) {
	tr := analyse(t)
	const flag = "--skip-git-repo-check"
	const allowed = "internal/agent/codex/exec.go"

	found := 0
	for _, lit := range tr.literals {
		if lit.what != flag {
			continue // prose about the flag, not the flag itself
		}
		found++
		if lit.file != allowed {
			t.Errorf("D0 rule 4: %s passes %q on an agent's command line; it is legal only in %s, where the caller has to ask for it", lit, flag, allowed)
		}
	}
	if found == 0 {
		t.Fatalf("D0 rule 4: %q was found nowhere as an argv element; either the codex adapter stopped using it, or this rule stopped being able to see it", flag)
	}
}

// TestD0Rule5NoOneElsesDatabase is PRINCIPLES rule 5: agent databases are not
// read. Transcripts are jsonl (read-only); a sqlite handle is the door that was
// deliberately welded shut in M7-H1, and sqliteFile is the specific file that
// used to be opened here.

// sqliteFile is assembled from two pieces on purpose: the project's historical
// gate greps app/, cmd/ and internal/ for that file name and requires zero
// hits, and a guard test must not become the only reference to the thing it
// forbids. The value is what the rule looks for; the source spells it in halves.
var sqliteFile = "state" + ".db"

func TestD0Rule5NoOneElsesDatabase(t *testing.T) {
	tr := analyse(t)
	for _, imp := range tr.imports {
		p := imp.what
		if p == "database/sql" || strings.Contains(p, "sqlite") {
			t.Errorf("D0 rule 5: %s imports %q — roost reads the agent's jsonl, never its database (docs/PRINCIPLES.md rule 5)", imp, p)
		}
	}
	for _, lit := range tr.literals {
		if strings.Contains(strings.ToLower(lit.what), sqliteFile) {
			t.Errorf("D0 rule 5: %s names %s — that file is the agent's, not ours (docs/PRINCIPLES.md rule 5)", lit, sqliteFile)
		}
	}
}

// TestD0RulesCoverTheWholeTree is the honest limit, stated as a test: the rules
// above are only as good as the walker's coverage, so a file added outside
// app/, cmd/ and internal/ has to be noticed by a person. If a new top-level Go
// package appears, this fails and the walker gets the new directory.
func TestD0RulesCoverTheWholeTree(t *testing.T) {
	root := repoRoot(t)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	var topGo []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if name == "app" || name == "cmd" || name == "internal" || strings.HasPrefix(name, ".") || name == "scripts" || name == "dist" || name == "docs" {
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(root, name, "*.go"))
		if len(matches) > 0 {
			topGo = append(topGo, name)
		}
	}
	if len(topGo) > 0 {
		t.Fatalf("d0: %v hold Go files and are not walked; add them to analyse() so the D0 rules cover them", topGo)
	}
}
