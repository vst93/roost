package d0

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Doc links rot silently: a page moves, a milestone is archived under legacy/,
// and the sentence around the dead link still reads as if the target exists.
// This walks the documents shipped with the product and requires every relative
// link to resolve on disk.
//
// Historical records are exempt on purpose — docs/legacy/ and docs/evidence/
// describe what was true when they were written, and rewriting them would make
// the archive lie about itself.
func TestDocLinksResolve(t *testing.T) {
	root := repoRoot(t)
	var files []string
	readme := filepath.Join(root, "README.md")
	if _, err := os.Stat(readme); err != nil {
		t.Fatalf("d0: README.md is missing: %v", err)
	}
	files = append(files, readme)
	docs := filepath.Join(root, "docs")
	err := filepath.WalkDir(docs, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "legacy", "evidence":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("d0: walking docs: %v", err)
	}
	if len(files) < 8 {
		t.Fatalf("d0: only %d document(s) found; the walker is broken, not the docs", len(files))
	}

	link := regexp.MustCompile(`\]\(([^)]+)\)`)
	checked, broken := 0, 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("d0: %v", err)
		}
		text := string(b)
		rel, _ := filepath.Rel(root, f)
		for _, m := range link.FindAllStringSubmatchIndex(text, -1) {
			raw := strings.TrimSpace(text[m[2]:m[3]])
			target := strings.SplitN(strings.SplitN(raw, "#", 2)[0], "?", 2)[0]
			if target == "" || strings.HasPrefix(target, "http://") ||
				strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			checked++
			resolved := filepath.Join(filepath.Dir(f), target)
			if _, err := os.Stat(resolved); err != nil {
				line := strings.Count(text[:m[0]], "\n") + 1
				t.Errorf("%s:%d links to %q, which does not exist", rel, line, raw)
				broken++
			}
		}
	}
	if checked < 20 {
		t.Fatalf("d0: found only %d relative link(s); the matcher is broken, so this gate proves nothing", checked)
	}
	t.Logf("checked %d relative links in %d documents, %d broken", checked, len(files), broken)
}

// A document that names a test is making a checkable claim: "this is guarded by
// TestFoo". Renaming or deleting that test leaves the sentence pointing at
// nothing, and nothing fails — which is how docs/PRINCIPLES.md came to cite
// TestDocCountsMatchTheTree, a name I invented while writing it and never wrote.
//
// Every `TestName` in backticks across the shipped prose must exist.
var namedTest = regexp.MustCompile("`(Test[A-Za-z0-9_]+)`")

func TestNamedTestsExist(t *testing.T) {
	root := repoRoot(t)
	var files []string
	files = append(files, filepath.Join(root, "README.md"))
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "legacy", "evidence":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("d0: %v", err)
	}

	// Every test function in the tree, by name.
	declared := map[string]bool{}
	for _, dir := range walked {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				return perr
			}
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
					declared[fn.Name.Name] = true
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("d0: %v", err)
		}
	}
	if len(declared) < 250 {
		t.Fatalf("d0: found %d test functions; the reader is broken, not the tree", len(declared))
	}

	named := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("d0: %v", err)
		}
		text := string(b)
		rel, _ := filepath.Rel(root, f)
		for _, m := range namedTest.FindAllStringSubmatchIndex(text, -1) {
			name := text[m[2]:m[3]]
			named++
			if !declared[name] {
				line := strings.Count(text[:m[0]], "\n") + 1
				t.Errorf("%s:%d names %q, which is not a test in this tree", rel, line, name)
			}
		}
	}
	if named < 10 {
		t.Fatalf("d0: only %d test name(s) found in the prose; the matcher is broken", named)
	}
	t.Logf("%d test names across %d document(s), all declared", named, len(files))
}
