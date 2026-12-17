package history

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCodexListsSessionsAndArchivedSessions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	base := filepath.Join(home, ".codex")
	write(t, filepath.Join(base, "sessions", "2026", "12", "01", "rollout-live.jsonl"),
		`{"type":"session_meta","payload":{"id":"01a1a587-19e0-7452-9593-323db642c877","cwd":"/work/app"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"live question"}]}}`+"\n")
	write(t, filepath.Join(base, "archived_sessions", "rollout-archived.jsonl"),
		`{"type":"session_meta","payload":{"id":"01a1a587-19e0-7452-9593-323db642c878","cwd":"/work/app","thread_source":"automation"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"archived question"}]}}`+"\n")
	a := New(Config{Kind: Codex, SourceID: "cx"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 2 {
		t.Fatalf("sessions = %d: %+v", len(ss), ss)
	}
	titles := map[string]bool{}
	for _, s := range ss {
		titles[s.Title] = true
	}
	if !titles["live question"] || !titles["archived question"] {
		t.Fatalf("titles = %v", titles)
	}
}

func TestCodexSkipsInternalAndSubagentRollouts(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "rollout-internal.jsonl"),
		`{"type":"session_meta","payload":{"id":"i","cwd":"/repo","source":"internal"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"internal"}]}}`+"\n")
	write(t, filepath.Join(dir, "rollout-child.jsonl"),
		`{"type":"session_meta","payload":{"id":"c","cwd":"/repo","thread_source":"subagent"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"child"}]}}`+"\n")
	write(t, filepath.Join(dir, "rollout-user.jsonl"),
		`{"type":"session_meta","payload":{"id":"u","cwd":"/repo","source":"cli"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"user question"}]}}`+"\n")
	a := New(Config{Kind: Codex, Root: dir, SourceID: "cx"})
	ss, err := a.List(context.Background())
	if err != nil || len(ss) != 1 || ss[0].Title != "user question" {
		t.Fatalf("sessions = %+v, %v", ss, err)
	}
}

func TestCodexPaginatedDesktopRolloutMapsCompletedItems(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout-desktop.jsonl")
	write(t, path, `{"type":"session_meta","payload":{"id":"01a1a587-19e0-7452-9593-323db642c877","cwd":"/work/app","history_mode":"paginated","thread_source":"automation"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"duplicate legacy message"}]}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"id":"u1","type":"UserMessage","content":[{"type":"input_text","text":"desktop question"}]}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"id":"a1","type":"AgentMessage","content":[{"type":"output_text","text":"desktop answer"}]}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"id":"cmd1","type":"CommandExecution","command":["bash","-lc","ls"],"aggregated_output":"a.go"}}}
{"type":"response_item","payload":{"type":"local_shell_call","call_id":"c2","action":{"command":["pwd"]}}}
`)
	a := New(Config{Kind: Codex, Root: dir, SourceID: "cx"})
	events, err := a.Transcript(context.Background(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	var users, assistants int
	var sawDesktopQuestion, sawDesktopAnswer, sawCommand, sawLocalShell bool
	for _, e := range events {
		if e.Role == "user" && e.Text == "desktop question" {
			sawDesktopQuestion = true
			users++
		}
		if e.Role == "user" && e.Text == "duplicate legacy message" {
			t.Error("paginated rollout repeated legacy response_item message")
		}
		if e.Role == "assistant" && e.Text == "desktop answer" {
			sawDesktopAnswer = true
			assistants++
		}
		if e.Kind == "tool" && e.Tool == "shell" && e.Output == "a.go" {
			sawCommand = true
		}
		if e.Kind == "tool" && e.Tool == "shell" && e.Title == "pwd" {
			sawLocalShell = true
		}
	}
	if !sawDesktopQuestion || !sawDesktopAnswer || !sawCommand || !sawLocalShell || users != 1 || assistants != 1 {
		t.Fatalf("events = %+v", events)
	}
	// A desktop rollout is still resumable from its session_meta.
	saved, err := a.SavedSession(context.Background(), path)
	if err != nil || saved.ID != "01a1a587-19e0-7452-9593-323db642c877" || saved.Cwd != "/work/app" {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
	_ = os.PathSeparator
}

func TestCodexResolveFindsArchivedRollout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	cwd := "/work/app"
	path := filepath.Join(home, ".codex", "archived_sessions", "rollout-old.jsonl")
	write(t, path, `{"type":"session_meta","payload":{"cwd":"/work/app"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"archived"}]}}
`)
	if got := ResolveSessionFile(Codex, nil, cwd); got != path {
		t.Fatalf("resolve archived = %q, want %q", got, path)
	}
}
