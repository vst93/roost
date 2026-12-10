package history

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// A history row is named after the question that opened the conversation, not
// after the file it lives in.
//
// The file name is a timestamp and a UUID. Nobody looking for "the thing I asked
// about the upload" finds it in "rollout-2026-02-03T09-14-22-019c7f.jsonl", and a
// list of two hundred of them is a list of two hundred identical-looking rows.
func TestAHistoryRowIsNamedAfterItsFirstQuestion(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "2026", "01", "02", "rollout-abc.jsonl"), `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"why is the upload test flaky?"}]},"timestamp":"2026-01-02T10:00:00Z"}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"because it shares a fixture"}]},"timestamp":"2026-01-02T10:00:01Z"}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"and the second one?"}]},"timestamp":"2026-01-02T10:00:02Z"}
`)
	a := New(Config{Kind: Codex, Root: dir, SourceID: "cx"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 {
		t.Fatalf("sessions = %d", len(ss))
	}
	if got := ss[0].Title; got != "why is the upload test flaky?" {
		t.Errorf("title = %q, want the opening question", got)
	}
}

// The injected context an agent puts in front of a session is not a question,
// and a list titled from it would be a list of identical rows.
//
// Codex writes its instructions, the working directory and the skills manifest as
// the first user turn. Before this, every Codex conversation in the list would
// have been called "# AGENTS.md instructions".
func TestInjectedContextIsNotTheTitle(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "2026", "01", "02", "rollout-abc.jsonl"), `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions\n\n<INSTRUCTIONS>\n@/home/x/RTK.md\n</INSTRUCTIONS>"},{"type":"input_text","text":"<environment_context>\n  <cwd>/home/x</cwd>\n</environment_context>"}]},"timestamp":"2026-01-02T10:00:00Z"}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"migrate the queue to sqlite"}]},"timestamp":"2026-01-02T10:00:01Z"}
`)
	a := New(Config{Kind: Codex, Root: dir, SourceID: "cx"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 {
		t.Fatalf("sessions = %d", len(ss))
	}
	if got := ss[0].Title; got != "migrate the queue to sqlite" {
		t.Errorf("title = %q, want the first real question", got)
	}
}

// Pi's opening question is read without resolving the whole tree. The file is a
// tree, so the title scan passes over a row another row names as its parent: that
// row belongs to a branch the conversation left.
func TestPiTitleIsTheQuestionTheBranchStartsFrom(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "s.jsonl"), `{"type":"session","id":"s","version":3}
{"type":"message","id":"a","parentId":"root","message":{"role":"user","content":[{"type":"text","text":"an abandoned branch question"}]}}
{"type":"message","id":"b","parentId":"root","message":{"role":"user","content":[{"type":"text","text":"the question that is shown"}]}}
{"type":"message","id":"c","parentId":"b","message":{"role":"assistant","content":[{"type":"text","text":"an answer"}]}}
`)
	a := New(Config{Kind: Pi, Root: dir, SourceID: "pi"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 {
		t.Fatalf("sessions = %d", len(ss))
	}
	if got := ss[0].Title; got == "" || strings.HasSuffix(got, ".jsonl") {
		t.Errorf("title = %q, want a question rather than the file name", got)
	}
}

// A question too long for a row is cut at a word, so the row does not end in the
// middle of one.
func TestALongQuestionIsCutAtAWord(t *testing.T) {
	long := strings.Repeat("word ", 60)
	got := openingQuestionText(long)
	if len([]rune(got)) > questionTitleRunes+1 {
		t.Errorf("title is %d runes, want about %d", len([]rune(got)), questionTitleRunes)
	}
	if strings.HasSuffix(got, "wor…") {
		t.Errorf("title cut inside a word: %q", got)
	}
}

// A question that opens with a fenced block says nothing in its first line, so
// the first line that reads as prose is the one taken.
func TestAMessageOpeningWithCodeIsTitledFromItsProse(t *testing.T) {
	text := "```\nfunc main() {}\n```\nwhy does this deadlock?"
	if got := openingQuestionText(text); got != "why does this deadlock?" {
		t.Errorf("title = %q", got)
	}
}
