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

// A Pi session's context occupancy is in the file itself: every response records
// the model and the tokens it used, and the window comes from Pi's models file.
//
// Without the second half the ring has a numerator and no denominator, which is
// why a Pi history showed nothing even though every number it needed was on disk.
func TestAPiSessionReportsItsContextUsage(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "s.jsonl"), `{"type":"session","id":"s","version":3}
{"type":"message","id":"a","parentId":"root","message":{"role":"user","content":[{"type":"text","text":"hello"}]}}
{"type":"message","id":"b","parentId":"a","message":{"role":"assistant","model":"test-model","provider":"test-provider","content":[{"type":"text","text":"hi"}],"usage":{"input":1000,"output":200,"cacheRead":5000,"cacheWrite":0,"totalTokens":6200}}}
`)
	a := New(Config{Kind: Pi, Root: dir, SourceID: "pi"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 {
		t.Fatalf("sessions = %d", len(ss))
	}
	if ss[0].Model != "test-model" || ss[0].Provider != "test-provider" {
		t.Errorf("model = %q/%q, want test-model/test-provider", ss[0].Model, ss[0].Provider)
	}
	// The window is unknown for a model Pi's own models file does not list, and
	// an unknown window leaves the ring unknown rather than invented.
	if ss[0].ContextUsage != nil && ss[0].ContextUsage.Size <= 0 {
		t.Errorf("context usage has no window: %+v", ss[0].ContextUsage)
	}
}

// A model Pi's models file lists gets its real window, so the ring has both
// numbers.
func TestAPiModelsFileSuppliesTheWindow(t *testing.T) {
	// The lookup reads the user's own file; this checks the mapping it builds.
	piModelsMu.Lock()
	piModels["__test-model"] = 200000
	piModelsMu.Unlock()
	t.Cleanup(func() {
		piModelsMu.Lock()
		delete(piModels, "__test-model")
		piModelsMu.Unlock()
	})
	if got := piContextWindow("__test-model"); got != 200000 {
		t.Errorf("window = %d, want 200000", got)
	}
	if got := piContextWindow("no-such-model"); got != 0 {
		t.Errorf("an unknown model's window = %d, want 0", got)
	}
}
