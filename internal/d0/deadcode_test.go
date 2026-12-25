package d0

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// An exported function in `internal/` is not public API — nothing outside this
// module can import it — but it still reads as "someone uses this". Seven of them
// had no caller at all, including a "testable helper" that no test called, and a
// `StatusColor` that returned its argument. Each one is a place a reader can
// spend time believing there is a mechanism where there is none.
//
// The rule: every exported function or method in internal/ must be named
// somewhere else — another file, a test, or a doc. Interface satisfaction counts
// only if the name is written down, which is why allowUncalled exists for the
// cases where it is not.

// uncalled lists what this gate is not allowed to judge, with a reason.
//
// It should stay empty or nearly so: a method that exists only to satisfy an
// interface is real code, and adding it here is the moment to say why it cannot
// be found by name.
var uncalled = map[string]string{
	// ui.TextClient is handed to the terminal element (box.TextClient(s)); the
	// element calls these through the interface, never by name.
	"app.InsertText":         "ui.TextClient: the element types through the interface while the soft keyboard is up",
	"app.EndComposition":     "ui.TextClient: the element drops the composition through the interface on blur",
	"app.KeyReleased":        "ui's key-release hook: the window tells the focused element that a key came up",
	"app.RefusesComposition": "ui's compositionRefuser: an input method asks this before it starts composing",
}

// exportedFuncs finds every exported package-level function and method in
// internal/, by file.
type exported struct {
	pkg  string
	name string
	file string
}

func exportedFuncs(t *testing.T) []exported {
	t.Helper()
	root := repoRoot(t)
	var out []exported
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "vendor" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if perr != nil {
			return perr
		}
		rel, _ := filepath.Rel(root, path)
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() || fn.Name.Name == "main" || fn.Name.Name == "init" {
				continue
			}
			out = append(out, exported{pkg: f.Name.Name, name: fn.Name.Name, file: filepath.ToSlash(rel)})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	if len(out) < 80 {
		t.Fatalf("d0: found %d exported function(s); the reader is broken", len(out))
	}
	return out
}

// identUse counts how often each name appears as an identifier, per file. Comments
// and strings are not identifiers, so a doc comment that mentions a name — or a
// comment beside a dead function saying what it would do — does not count as a
// caller. That was the first version's hole: a dead function whose own comment
// named it looked alive.
type identUse map[string]map[string]int // name -> file -> count

func scanIdents(t *testing.T) identUse {
	t.Helper()
	root := repoRoot(t)
	uses := identUse{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" || name == "dist") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if perr != nil {
			return perr
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name != "" {
				if uses[id.Name] == nil {
					uses[id.Name] = map[string]int{}
				}
				uses[id.Name][rel]++
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	return uses
}

// TestNoExportedFunctionIsUncalled is the gate.
func TestNoExportedFunctionIsUncalled(t *testing.T) {
	funcs := exportedFuncs(t)
	uses := scanIdents(t)

	// How many files declare each name, so the declaration in its own file can be
	// discounted exactly once.
	declFiles := map[string][]string{}
	for _, fn := range funcs {
		declFiles[fn.name] = append(declFiles[fn.name], fn.file)
	}

	var dead []string
	for _, fn := range funcs {
		if reason, ok := uncalled[fn.pkg+"."+fn.name]; ok {
			if strings.TrimSpace(reason) == "" {
				t.Errorf("d0: %s.%s is allowed without a reason", fn.pkg, fn.name)
			}
			continue
		}
		// Mentions outside its own declaration file are callers, whatever file they
		// are in (another package, the same package, or a test).
		elsewhere := 0
		for file, n := range uses[fn.name] {
			if file != fn.file {
				elsewhere += n
			}
		}
		if elsewhere > 0 {
			continue
		}
		// Same file only: the declaration itself is one identifier, so anything
		// above one is a use in that file.
		if n := uses[fn.name][fn.file]; n > 1 {
			continue
		}
		dead = append(dead, fn.pkg+"."+fn.name+" ("+fn.file+")")
	}
	sort.Strings(dead)
	if len(dead) > 0 {
		t.Fatalf("d0: %d exported function(s) in internal/ are never named anywhere else:\n\t%s\n"+
			"delete them, give them a caller, or add the name to `uncalled` with the reason it only satisfies an interface",
			len(dead), strings.Join(dead, "\n\t"))
	}
	t.Logf("%d exported function(s) in internal/, all named elsewhere", len(funcs))
}
