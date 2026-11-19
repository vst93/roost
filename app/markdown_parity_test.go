package main

// R5 parity oracle (docs/ASUKA-V2.md §3.7, M166-A10).
//
// The Asuka v0.2 probe renders testdata/markdown-parity.md through
// std/markdown; this test writes what *roost's own* renderer (app/markdown.go)
// shows for the same file, as the text a person reads. Without this the
// comparison "v0.2 vs 现在的 app/markdown.go 输出" would be a person squinting at
// two screenshots.
//
// The dump goes to $ROOST_MD_DUMP (the probe runner points it at a scratch
// file). Without it the test compares against the committed golden, so a change
// to the renderer shows up as a diff in `go test ./app`.

import (
	"os"
	"strings"
	"testing"
)

const (
	mdParityFixture = "testdata/markdown-parity.md"
	mdParityGolden  = "testdata/markdown-parity.visible.txt"
)

// mdParityVisible is the fixture's visible text: no markers, no fences.
func mdParityVisible(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(mdParityFixture)
	if err != nil {
		t.Fatalf("read %s: %v", mdParityFixture, err)
	}
	return visibleBlocks(parseMarkdown(string(src)))
}

func TestMarkdownParityDump(t *testing.T) {
	visible := mdParityVisible(t)

	if out := os.Getenv("ROOST_MD_DUMP"); out != "" {
		if err := os.WriteFile(out, []byte(visible), 0o644); err != nil {
			t.Fatalf("write %s: %v", out, err)
		}
		return
	}

	want, err := os.ReadFile(mdParityGolden)
	if err != nil {
		t.Fatalf("read %s: %v (regenerate with ROOST_MD_DUMP=... go test ./app -run TestMarkdownParityDump)", mdParityGolden, err)
	}
	if got, exp := strings.TrimRight(visible, "\n"), strings.TrimRight(string(want), "\n"); got != exp {
		t.Fatalf("visible text changed\n--- got ---\n%s\n--- want ---\n%s", got, exp)
	}
}

// TestMarkdownParityHasNoSyntax pins the other half: the visible text must not
// contain the Markdown it dropped. A renderer that keeps "**" on screen is
// worse than no renderer (docs/M153-S1.md).
func TestMarkdownParityHasNoSyntax(t *testing.T) {
	visible := mdParityVisible(t)
	for _, marker := range []string{"**", "##", "](", "```", "~~", "| --- |"} {
		if strings.Contains(visible, marker) {
			t.Fatalf("visible text still has the marker %q:\n%s", marker, visible)
		}
	}
}
