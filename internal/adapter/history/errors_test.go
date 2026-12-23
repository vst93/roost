package history

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/core"
)

// Pi writes provider failures as an assistant record with empty content,
// stopReason "error" and the message in errorMessage. It must become a visible
// error row rather than an empty assistant turn.
func TestPiErrorRecordBecomesVisibleErrorEvent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	write(t, path, `{"type":"session","version":3,"id":"s","timestamp":"2026-01-02T10:00:00Z","cwd":"/work"}
{"type":"message","id":"u1","parentId":null,"timestamp":"2026-01-02T10:00:01Z","message":{"role":"user","content":"hi"}}
{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-01-02T10:00:02Z","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"Error reading response: malformed server-sent event JSON.","provider":"magpie","model":"group/dsv41"}}
`)
	a := New(Config{Kind: Pi, SourceID: "pi"})
	evs, err := a.Transcript(context.Background(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 {
		t.Fatalf("events = %+v", evs)
	}
	if evs[1].Kind != core.EventError || evs[1].Text != "Error reading response: malformed server-sent event JSON." {
		t.Fatalf("error event = %+v", evs[1])
	}
}

func TestPiAbortedKeepsPartialReplyAndShowsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	write(t, path, `{"type":"message","id":"u1","timestamp":"2026-01-02T10:00:01Z","message":{"role":"user","content":"hi"}}
{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-01-02T10:00:02Z","message":{"role":"assistant","content":[{"type":"text","text":"partial"}],"stopReason":"aborted","errorMessage":"Operation aborted"}}
`)
	a := New(Config{Kind: Pi, SourceID: "pi"})
	evs, err := a.Transcript(context.Background(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 || evs[1].Text != "partial" || evs[2].Kind != core.EventError || evs[2].Text != "Operation aborted" {
		t.Fatalf("events = %+v", evs)
	}
}

func TestCodexTaskCompleteErrorBecomesErrorEvent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout-abc.jsonl")
	write(t, path, `{"type":"event_msg","payload":{"type":"task_complete","error":{"message":"unexpected status 521"}},"timestamp":"2026-01-02T10:00:00Z"}
`)
	a := New(Config{Kind: Codex, Root: dir, SourceID: "cx"})
	evs, err := a.Transcript(context.Background(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != core.EventError || evs[0].Text != "unexpected status 521" {
		t.Fatalf("events = %+v", evs)
	}
}

func TestClaudeAPIErrorMessageBecomesErrorEvent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	write(t, path, `{"type":"assistant","isApiErrorMessage":true,"error":"server_error","message":{"role":"assistant","model":"<synthetic>","content":[{"type":"text","text":"API Error: 521 origin down"}]},"timestamp":"2026-01-02T10:00:00Z"}
`)
	a := New(Config{Kind: Claude, Root: dir, SourceID: "cl"})
	evs, err := a.Transcript(context.Background(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != core.EventError || evs[0].Text != "API Error: 521 origin down" {
		t.Fatalf("events = %+v", evs)
	}
}

func TestDSHErrorReasonBecomesErrorEvent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	write(t, path, `{"type":"assistant/message","time":1700000000001,"data":{"message":{"role":"assistant","content":[{"type":"text","text":"partial"}]},"error":"provider failed"}}
{"type":"turn/end","time":1700000000002,"data":{"turn":1,"reason":{"kind":"error","message":"stream closed"}}}
`)
	a := New(Config{Kind: DSH, SourceID: "dsh"})
	evs, err := a.Transcript(context.Background(), path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 || evs[0].Kind != core.EventMessage || evs[1].Kind != core.EventError || evs[1].Text != "provider failed" || evs[2].Kind != core.EventError || evs[2].Text != "stream closed" {
		t.Fatalf("events = %+v", evs)
	}
}
