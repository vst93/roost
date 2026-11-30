package d0

import (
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
