package app

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

func TestTaskTimelineRendersMessagesAsMarkdown(t *testing.T) {
	events := []tasks.Event{
		{Seq: 1, TS: time.Now(), RunID: "r1", Kind: "task.steer", Payload: map[string]any{"text": "Please fix **bold** item"}},
		{Seq: 2, TS: time.Now(), RunID: "r1", Kind: "task.agent.reply", Payload: map[string]any{"text": "## Done\n\nFixed **bold** with `code`."}},
	}
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", Seq: 1, State: tasks.RunDone}}, events)
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	for _, want := range []string{"Please fix", "bold", "Done", "Fixed", "code"} {
		if !tt.HasText(want) {
			t.Fatalf("timeline missing rendered %q; texts = %q", want, tt.Texts())
		}
	}
	for _, raw := range []string{"**bold**", "## Done", "`code`"} {
		if tt.HasText(raw) {
			t.Fatalf("timeline still shows raw Markdown %q; texts = %q", raw, tt.Texts())
		}
	}
}

func TestParseUnifiedDiffAndSplitRows(t *testing.T) {
	patch := `diff --git a/main.go b/main.go
index 1111111..2222222 100644
--- a/main.go
+++ b/main.go
@@ -1,4 +1,5 @@
 package main
-var x = 1
+var x = 2
+var y = 3
 
 func main() {}
`
	hunks := parseUnifiedDiff(patch)
	if len(hunks) != 1 {
		t.Fatalf("hunks = %d, want 1", len(hunks))
	}
	h := hunks[0]
	if h.oldStart != 1 || h.oldCount != 4 || h.newStart != 1 || h.newCount != 5 {
		t.Fatalf("hunk range = -%d,%d +%d,%d", h.oldStart, h.oldCount, h.newStart, h.newCount)
	}
	if len(h.lines) != 6 {
		t.Fatalf("lines = %d, want 6", len(h.lines))
	}
	want := []struct {
		kind         diffLineKind
		oldNo, newNo int
		text         string
	}{
		{diffContext, 1, 1, "package main"},
		{diffDel, 2, 0, "var x = 1"},
		{diffAdd, 0, 2, "var x = 2"},
		{diffAdd, 0, 3, "var y = 3"},
		{diffContext, 3, 4, ""},
		{diffContext, 4, 5, "func main() {}"},
	}
	for i, w := range want {
		got := h.lines[i]
		if got.kind != w.kind || got.oldNo != w.oldNo || got.newNo != w.newNo || got.text != w.text {
			t.Errorf("line %d = %+v, want %+v", i, got, w)
		}
	}
	rows := splitDiffRows(h)
	if len(rows) != 5 {
		t.Fatalf("split rows = %d, want 5", len(rows))
	}
	if rows[1].left == nil || rows[1].left.text != "var x = 1" || rows[1].right == nil || rows[1].right.text != "var x = 2" {
		t.Errorf("replacement row = %+v / %+v", rows[1].left, rows[1].right)
	}
	if rows[2].left != nil || rows[2].right == nil || rows[2].right.text != "var y = 3" {
		t.Errorf("extra addition row = %+v / %+v", rows[2].left, rows[2].right)
	}
}

func TestDiffHighlighterColorsCodeTokens(t *testing.T) {
	hl := newDiffHighlighter("main.go", s.Hex("#ffffff"))
	spans := hl.spans("func main() {", false)
	if len(spans) < 2 {
		t.Fatalf("Go line produced %d spans, want syntax tokens", len(spans))
	}
	plain := newDiffHighlighter("notes.txt", s.Hex("#ffffff"))
	if got := plain.spans("plain text", false); len(got) != 1 {
		t.Fatalf("plain text produced %d spans, want 1", len(got))
	}
}

func TestTaskChangesRendersUnifiedAndSplitDiff(t *testing.T) {
	patch := `diff --git a/main.go b/main.go
--- a/main.go
+++ b/main.go
@@ -1,3 +1,3 @@
 package main
-var x = 1
+var x = 2
`
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", State: tasks.RunDone}}, nil)
	d := a.tasks
	d.detailTab = "changes"
	d.changes = &tasks.TaskChanges{Git: true, Branch: "roost/task-t1", Files: []tasks.ChangeFile{
		{Path: "main.go", Status: "M", Additions: 1, Deletions: 1},
	}}
	d.patchPath = "main.go"
	d.patchLoaded = true
	d.patch = patch
	tt := ui.NewTester(a.View, 1240, 900)
	tt.Frame()
	if !tt.HasText("var x = 1") || !tt.HasText("var x = 2") {
		t.Fatalf("unified diff missing changed lines; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.diff.split")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.diffMode != "split" {
		t.Fatalf("diffMode = %q, want split", d.diffMode)
	}
	if !tt.HasText("var x = 1") || !tt.HasText("var x = 2") {
		t.Fatalf("split diff missing changed lines; texts = %q", tt.Texts())
	}
	if err := tt.Click(S("tasks.diff.unified")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.diffMode != "unified" {
		t.Fatalf("diffMode = %q, want unified", d.diffMode)
	}
}
