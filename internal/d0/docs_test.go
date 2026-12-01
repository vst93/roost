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

// The ledger is the project's record of what each round delivered. Its index and
// its per-round files are written by hand in the same commit, and they drift the
// same way the test count did: a round gets a file and no index row, or an index
// row whose file was never written. R25 was exactly that — an index row with no
// R25.md — until it was noticed by eye.
//
// Both directions are checked, and every file must name its parent commit: a
// round that cannot say what it was built on is not reviewable.
var (
	// The index is a plain table without a leading pipe.
	ledgerRow  = regexp.MustCompile(`(?m)^R(\d+) \|`)
	ledgerHead = regexp.MustCompile(`(?m)^- 父提交：\S`)
)

func TestLedgerIndexAndFilesAgree(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "docs", "ledger")
	index, err := os.ReadFile(filepath.Join(dir, "INDEX.md"))
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	rows := map[string]bool{}
	for _, m := range ledgerRow.FindAllStringSubmatch(string(index), -1) {
		rows[m[1]] = true
	}
	if len(rows) < 20 {
		t.Fatalf("d0: the index lists %d round(s); the reader is broken", len(rows))
	}

	files := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "R") || !strings.HasSuffix(name, ".md") {
			continue
		}
		num := strings.TrimSuffix(strings.TrimPrefix(name, "R"), ".md")
		if num == "" {
			continue
		}
		files[num] = true
		b, rerr := os.ReadFile(filepath.Join(dir, name))
		if rerr != nil {
			t.Fatalf("d0: %v", rerr)
		}
		if !ledgerHead.Match(b) {
			t.Errorf("docs/ledger/%s does not name its parent commit; a round that cannot say what it was built on is not reviewable", name)
		}
	}

	for n := range files {
		if !rows[n] {
			t.Errorf("docs/ledger/R%s.md exists but INDEX.md has no row for it", n)
		}
	}
	for n := range rows {
		if !files[n] {
			t.Errorf("INDEX.md lists R%s but docs/ledger/R%s.md does not exist", n, n)
		}
	}
	t.Logf("%d rounds, %d files, index and files agree", len(rows), len(files))
}

// A round file that names an evidence directory is making the strongest claim in
// this project: "here is where you can see it for yourself". Nine of them named
// a directory that has never existed in any commit (R10–R18, recorded before the
// ledger was split), so reading them left a person looking for files that were
// never written.
//
// Every `evidence/...` path in a round file must exist. A round whose evidence
// lives elsewhere says so in words instead of pointing at nothing.
var evidencePath = regexp.MustCompile("`(evidence/[A-Za-z0-9._/-]+)`")

func TestLedgerEvidencePathsExist(t *testing.T) {
	root := repoRoot(t)
	dir := filepath.Join(root, "docs", "ledger")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	checked := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "R") || !strings.HasSuffix(name, ".md") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("d0: %v", err)
		}
		text := string(b)
		for _, m := range evidencePath.FindAllStringSubmatchIndex(text, -1) {
			p := strings.TrimSuffix(text[m[2]:m[3]], "/")
			checked++
			if _, err := os.Stat(filepath.Join(root, "docs", p)); err != nil {
				line := strings.Count(text[:m[0]], "\n") + 1
				t.Errorf("docs/ledger/%s:%d points at %s, which does not exist; "+
					"if the evidence is elsewhere, say so in words instead of naming a path",
					name, line, p)
			}
		}
	}
	if checked < 10 {
		t.Fatalf("d0: found %d evidence path(s); the matcher is broken", checked)
	}
	t.Logf("%d evidence path(s) across the round files, all present", checked)
}

// An evidence directory nothing points at is a picture in a drawer: the work was
// done and recorded, and no reader can find it. The two Android previews sat
// unreferenced while their own record said "startup reliability remains
// unresolved" — the one place a person could learn that was a file no document
// named.
//
// Every directory under docs/evidence must be named by some shipped document
// (README, docs/**.md, or the ledger). Historical rounds keep their own naming,
// so this checks the directory, not the path a round file might spell.
func TestEveryEvidenceDirectoryIsReferenced(t *testing.T) {
	root := repoRoot(t)
	evidence := filepath.Join(root, "docs", "evidence")
	entries, err := os.ReadDir(evidence)
	if err != nil {
		t.Fatalf("d0: %v", err)
	}

	// Every shipped document's text, concatenated: a reference is a reference
	// wherever it is written.
	var prose strings.Builder
	prose.WriteString(readAll(t, filepath.Join(root, "README.md")))
	err = filepath.WalkDir(filepath.Join(root, "docs"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "evidence" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".md") {
			prose.WriteString(readAll(t, path))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("d0: %v", err)
	}

	referenced, unreferenced := 0, 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.Contains(prose.String(), "evidence/"+name) {
			referenced++
			continue
		}
		unreferenced++
		t.Errorf("docs/evidence/%s is not named by any document; move it, delete it, or say in a document why it exists", name)
	}
	if referenced < 30 {
		t.Fatalf("d0: only %d evidence director(ies) referenced; the prose reader is broken", referenced)
	}
	t.Logf("%d evidence directories, %d unreferenced", referenced+unreferenced, unreferenced)
}

// readAll is a test-local helper: one failure message per path, not per call.
func readAll(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	return string(b)
}
