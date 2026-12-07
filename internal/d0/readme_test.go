package d0

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The technical document's test count is a number a reader may use to judge
// the project, and it has been wrong before: it said "runs 80 tests" long
// after the suite passed 300. Counting it by hand every round is exactly the
// kind of chore that gets skipped, so the count is measured here and compared.
//
// Only that one sentence is checked — `runs N tests (M counting subtests)
// across K packages`. Other numbers in the prose (sizes, key counts, scene
// counts) are a reviewer's job, and pretending otherwise would make this gate
// either brittle or dishonest.

// counted is what the tree actually holds.
type counted struct {
	tests, subtests, packages int
}

// countTree measures the two numbers a reader checks against `go test ./...`:
// test functions in the source, and packages `go list` would report. It counts
// from source rather than by running, because a test cannot start `go test`.
func countTree(t *testing.T) counted {
	t.Helper()
	root := repoRoot(t)
	c := counted{}
	for _, dir := range walked {
		base := filepath.Join(root, dir)
		err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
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
				fn, ok := decl.(*ast.FuncDecl)
				if ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") {
					c.tests++
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("d0: walking %s for test functions: %v", dir, err)
		}
	}

	// Packages: directories holding Go files, which is what `go list ./...`
	// reports. Dot-directories and build output are not packages.
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if path != root && (strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" || name == "dist") {
			return filepath.SkipDir
		}
		entries, rerr := os.ReadDir(path)
		if rerr != nil {
			return rerr
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") {
				rel, _ := filepath.Rel(root, path)
				seen[filepath.ToSlash(rel)] = true
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("d0: walking for packages: %v", err)
	}
	c.packages = len(seen)
	if c.tests < 250 || c.packages < 15 {
		t.Fatalf("d0: counted %d tests in %d packages; the walker is broken, not the tree",
			c.tests, c.packages)
	}
	return c
}

// The technical document's sentence.
var technicalCounts = regexp.MustCompile(`runs (\d+) tests \((\d+) counting\s+subtests\) across (\d+) packages`)

func TestREADMEStatesTheRealTestCount(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "docs", "TECHNICAL.md"))
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	m := technicalCounts.FindStringSubmatch(string(b))
	if m == nil {
		t.Fatalf("d0: docs/TECHNICAL.md no longer states \"runs N tests (M counting subtests) across K packages\"; " +
			"update this gate and the sentence together, or the count goes unmeasured again")
	}
	stated, _ := strconv.Atoi(m[1])
	statedSubtests, _ := strconv.Atoi(m[2])
	statedPackages, _ := strconv.Atoi(m[3])

	c := countTree(t)
	if stated != c.tests {
		t.Errorf("d0: TECHNICAL.md says %d tests, the tree holds %d", stated, c.tests)
	}
	if statedPackages != c.packages {
		t.Errorf("d0: TECHNICAL.md says %d packages, the tree holds %d", statedPackages, c.packages)
	}
	// Subtests drift fastest of all (a table case here, a breakpoint there), so
	// they are held to a band rather than an exact number: the technical document
	// says "M counting subtests", and being within a few dozen of the truth is the
	// honest claim; being off by an order of magnitude is not.
	if statedSubtests < c.tests || statedSubtests > c.tests*2 {
		t.Errorf("d0: TECHNICAL.md says %d counting subtests, which is not a plausible count for %d tests",
			statedSubtests, c.tests)
	}
	t.Logf("TECHNICAL.md: %d tests / %d counting subtests / %d packages; tree: %d tests / %d packages",
		stated, statedSubtests, statedPackages, c.tests, c.packages)
}

// The scene count is the same kind of number: the technical document promises
// the picture count, ACCEPTANCE lists the scenes, and both drift the moment a
// scene is added. It is
// counted from the cases table itself rather than from a run, so the gate works
// without a display.
var (
	shotCases     = regexp.MustCompile(`(?m)^\t\t\{"([a-z0-9-]+)",`)
	shotScene     = regexp.MustCompile(`(?m)^\t\tscene:\s*"([a-z0-9-]+)"`)
	technicalShot = regexp.MustCompile(`only writes its (\d+) pictures`)
)

// The scene-count check holds the pictures claim to the
// cases table, and requires every case to have an expectation row: the table is
// what makes a picture's content a gate rather than a screenshot.
func TestREADMEAndAcceptanceStateTheRealSceneCount(t *testing.T) {
	root := repoRoot(t)
	shot, err := os.ReadFile(filepath.Join(root, "internal", "app", "shot_test.go"))
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	exp, err := os.ReadFile(filepath.Join(root, "internal", "app", "shot_expectations_test.go"))
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	cases := map[string]bool{}
	for _, m := range shotCases.FindAllStringSubmatch(string(shot), -1) {
		cases[m[1]] = true
	}
	scenes := map[string]bool{}
	for _, m := range shotScene.FindAllStringSubmatch(string(exp), -1) {
		scenes[m[1]] = true
	}
	if len(cases) < 20 {
		t.Fatalf("d0: found %d scene case(s); the reader is broken, not the table", len(cases))
	}
	for name := range cases {
		if scenes[name] {
			continue
		}
		// A "-glass" scene is the same state photographed with the window's
		// material on, and TestShots judges it by the row of the scene it
		// mirrors: the material must not change a single word on screen, so a
		// second row saying the same thing would be a second copy that could
		// drift. What it may not be is unjudged — the mirrored row has to
		// exist, or the picture is written and nobody reads it.
		base := strings.TrimSuffix(name, "-glass")
		if base == name || !scenes[base] {
			t.Errorf("d0: scene %q has no expectation row, so its picture is written but not judged", name)
		}
	}
	for name := range scenes {
		if !cases[name] {
			t.Errorf("d0: expectation row %q has no scene, so it judges nothing", name)
		}
	}

	technical, err := os.ReadFile(filepath.Join(root, "docs", "TECHNICAL.md"))
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	m := technicalShot.FindStringSubmatch(string(technical))
	if m == nil {
		t.Fatalf("d0: docs/TECHNICAL.md no longer states how many pictures TestShots writes")
	}
	stated, _ := strconv.Atoi(m[1])
	if stated != len(cases) {
		t.Errorf("d0: docs/TECHNICAL.md says %d pictures, the cases table has %d", stated, len(cases))
	}

	// ACCEPTANCE also names the count; it is the document a reader checks for
	// what was verified, so the same number has to appear there.
	acc, err := os.ReadFile(filepath.Join(root, "docs", "ACCEPTANCE.md"))
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	if !strings.Contains(string(acc), strconv.Itoa(len(cases))+" 张") {
		t.Errorf("d0: ACCEPTANCE does not state the %d scenes the cases table holds", len(cases))
	}
	t.Logf("%d scenes, each with an expectation row; TECHNICAL.md and ACCEPTANCE agree", len(cases))
}
