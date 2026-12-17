package history

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/vst93/roost/internal/core"
)

func writeZstd(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw, err := zstd.NewWriter(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

const dshSample = `{"type":"session","version":2,"id":"sess-1","cwd":"/work/app","createdAt":1700000000000}
{"type":"session/title","time":1700000000001,"data":{"title":"Fix the flaky upload","source":{"kind":"generated"}}}
{"type":"user/message","time":1700000000002,"data":{"source":{"kind":"context"},"content":"injected context"}}
{"type":"user/message","time":1700000000003,"data":{"source":{"kind":"user"},"content":"why is upload flaky?"}}
{"type":"assistant/message","time":1700000000004,"data":{"message":{"id":"m2","source":{"provider":"deepseek","model":"deepseek-chat"},"content":[{"type":"output_text","text":"looking"}]},"usage":{"inputTokens":100,"cacheReadTokens":20,"outputTokens":30,"totalTokens":150,"modelContextWindow":128000}}}
{"type":"tool/call","time":1700000000005,"data":{"callId":"c1","name":"bash","arguments":"{\"command\":\"ls\"}"}}
{"type":"tool/result","time":1700000000006,"data":{"message":{"toolCallId":"c1","content":"a.go\nb.go","isError":false}}}
`

func TestDSHListTranscriptMetadataAndResume(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DSH_HOME", home)
	cwd := "/work/app"
	sessionDir := filepath.Join(home, "sessions", dshEncodedCwdBucket(cwd), "sess-1")
	path := filepath.Join(sessionDir, "session.v2.jsonl")
	write(t, path, dshSample)
	// An older generation in the same session directory must not be listed.
	write(t, filepath.Join(sessionDir, "session.jsonl"), strings.Replace(dshSample, "Fix the flaky upload", "Old generation", 1))
	// Subagent and unsupported future versions are not conversations.
	write(t, filepath.Join(home, "sessions", "bucket", "child", "session.jsonl"), `{"type":"session","version":4,"id":"child","cwd":"/work/app","origin":"subagent"}`+"\n")
	write(t, filepath.Join(home, "sessions", "bucket", "future", "session.v9.jsonl"), `{"type":"session","version":9,"id":"future","cwd":"/work/app"}`+"\n")

	a := New(Config{Kind: DSH, SourceID: "dsh"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 {
		t.Fatalf("sessions = %d: %+v", len(ss), ss)
	}
	s := ss[0]
	if s.Agent != "dsh" || s.Title != "Fix the flaky upload" || s.Cwd != cwd {
		t.Errorf("row = agent %q title %q cwd %q", s.Agent, s.Title, s.Cwd)
	}
	if s.Model != "deepseek-chat" || s.Provider != "deepseek" || s.ContextUsage == nil ||
		*s.ContextUsage != (core.ContextUsage{Used: 150, Size: 128000}) {
		t.Errorf("metadata = model %q provider %q context %+v", s.Model, s.Provider, s.ContextUsage)
	}
	if meta := ReadMetadata(DSH, path); meta.Tokens == nil || meta.Tokens.In != 120 || meta.Tokens.Out != 30 {
		t.Errorf("metadata tokens = %+v", meta.Tokens)
	}
	events, err := a.Transcript(context.Background(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	// user question, assistant text, folded tool call; synthetic context dropped.
	if len(events) != 3 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].Role != core.RoleUser || events[0].Text != "why is upload flaky?" {
		t.Errorf("user event = %+v", events[0])
	}
	if events[1].Role != core.RoleAssistant || events[1].Text != "looking" || events[1].Model != "deepseek-chat" || events[1].Provider != "deepseek" {
		t.Errorf("assistant event = %+v", events[1])
	}
	if events[2].Kind != core.EventTool || events[2].Tool != "bash" || events[2].Output != "a.go\nb.go" || events[2].ToolStatus != "completed" {
		t.Errorf("tool event = %+v", events[2])
	}

	saved, err := a.SavedSession(context.Background(), path)
	if err != nil || saved.Kind != core.KindDSH || saved.ID != "sess-1" || saved.Cwd != cwd {
		t.Fatalf("saved session = %+v, %v", saved, err)
	}
	if got := ResolveSessionFile(DSH, &core.SessionRef{Kind: "id", Value: "sess-1"}, ""); got != path {
		t.Errorf("resolve by id = %q, want %q", got, path)
	}
	if got := ResolveSessionFile(DSH, nil, cwd); got != path {
		t.Errorf("resolve by cwd = %q, want %q", got, path)
	}
}

func TestDSHCompressedGenerationAndFallbackTitle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DSH_HOME", home)
	sessionDir := filepath.Join(home, "sessions", "--bucket--", "sess-z")
	// The same generation plain file is older; the compressed log wins on mtime.
	write(t, filepath.Join(sessionDir, "session.v3.jsonl"), `{"type":"session","version":3,"id":"sess-z","cwd":"/work/z"}`+"\n")
	compressed := filepath.Join(sessionDir, "session.v3.jsonl.zstd")
	writeZstd(t, compressed, `{"type":"session","version":3,"id":"sess-z","cwd":"/work/z"}
{"type":"session/title","data":{"title":"Auto title","source":{"kind":"fallback"}}}
{"type":"user/message","data":{"source":{"kind":"user"},"content":"real opening question"}}
{"type":"assistant/message","data":{"message":{"content":"answer"}}}
`)
	a := New(Config{Kind: DSH, SourceID: "dsh"})
	ss, err := a.List(context.Background())
	if err != nil || len(ss) != 1 {
		t.Fatalf("list = %+v, %v", ss, err)
	}
	if ss[0].ID != compressed {
		t.Errorf("canonical file = %q, want compressed %q", ss[0].ID, compressed)
	}
	if ss[0].Title != "Auto title" {
		t.Errorf("title = %q, want the fallback title", ss[0].Title)
	}
	events, err := a.Transcript(context.Background(), compressed, 0)
	if err != nil || len(events) != 2 || events[1].Text != "answer" {
		t.Fatalf("compressed transcript = %+v, %v", events, err)
	}
}

func TestDSHEncodedCwdBucket(t *testing.T) {
	cases := map[string]string{
		"/home/u/app":    "--home-u-app--",
		`C:\Users\u\app`: "--C-Users-u-app--",
		"/home/u/my app": "--home-u-my~0020app--",
		"/home/u/a~b":    "--home-u-a~007Eb--",
		"":               "",
	}
	for cwd, want := range cases {
		if got := dshEncodedCwdBucket(cwd); got != want {
			t.Errorf("dshEncodedCwdBucket(%q) = %q, want %q", cwd, got, want)
		}
	}
}
