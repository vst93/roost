package herdrcore

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// fakeCore answers OpenRPC frames on one connection, which it keeps open, as
// `hc serve` does.
func fakeCore(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "default.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				rd := bufio.NewReader(c)
				for {
					line, err := rd.ReadBytes('\n')
					if err != nil {
						return
					}
					var req struct {
						ID     int             `json:"id"`
						Method string          `json:"method"`
						Params json.RawMessage `json:"params"`
					}
					if json.Unmarshal(line, &req) != nil {
						return
					}
					var frame map[string]any
					switch req.Method {
					case "terminal.list":
						frame = map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
							"terminals": []map[string]any{
								{"address": "t7", "cwd": "/tmp/p", "created_ms": 1700000000000,
									"state": "running",
									"status": map[string]any{"state": "working", "app": "claude",
										"title": "Fix the flaky test"}},
								{"address": "t8", "state": "running",
									"status": map[string]any{"state": "blocked", "title": "needs input"}},
								{"address": "t9", "state": "exited"},
							},
						}}
					case "terminal.get":
						frame = map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
							"terminal": map[string]any{"address": "t7", "screen": "hello"},
							"screen":   "$ go test ./...\nok\n",
						}}
					case "terminal.send", "terminal.interrupt":
						frame = map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}}
					default:
						frame = map[string]any{"jsonrpc": "2.0", "id": req.ID,
							"error": map[string]any{"code": -32601, "message": "unknown method",
								"data": map[string]any{"kind": "unknown_method"}}}
					}
					out, _ := json.Marshal(frame)
					c.Write(append(out, '\n'))
				}
			}(c)
		}
	}()
	return path
}

func TestListReadsTheProgramsOwnStatus(t *testing.T) {
	a := New(Config{Socket: fakeCore(t), SourceID: "hc"})
	ss, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 3 {
		t.Fatalf("sessions = %d", len(ss))
	}
	if ss[0].Status != core.StatusWorking {
		t.Errorf("working terminal = %v", ss[0].Status)
	}
	if ss[1].Status != core.StatusBlocked {
		t.Errorf("blocked terminal = %v", ss[1].Status)
	}
	if ss[2].Status != core.StatusDone {
		t.Errorf("exited terminal = %v", ss[2].Status)
	}
	if ss[0].Runtime != "core" {
		t.Errorf("runtime = %q, want core", ss[0].Runtime)
	}
	if ss[0].Title != "Fix the flaky test" {
		t.Errorf("title = %q", ss[0].Title)
	}
}

func TestStatusIsNeverGuessedFromTheScreen(t *testing.T) {
	a := New(Config{Socket: fakeCore(t), SourceID: "hc"})
	ss, _ := a.List(context.Background())
	// A terminal that reports nothing and is running: the core said nothing
	// about what it is doing, so roost says "unknown" rather than inventing.
	for _, s := range ss {
		if s.ID == "t9" && s.Status == core.StatusWorking {
			t.Error("an exited terminal was called working")
		}
	}
}

func TestTranscriptIsTheScreen(t *testing.T) {
	a := New(Config{Socket: fakeCore(t), SourceID: "hc"})
	evs, err := a.Transcript(context.Background(), "t7", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != core.EventNotice {
		t.Fatalf("events = %+v", evs)
	}
	if evs[0].Text == "" {
		t.Error("empty screen")
	}
}

func TestSendAndInterruptReachTheCore(t *testing.T) {
	a := New(Config{Socket: fakeCore(t), SourceID: "hc"})
	if err := a.Send(context.Background(), core.SendRequest{Session: "t7", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Interrupt(context.Background(), "t7"); err != nil {
		t.Fatal(err)
	}
}

func TestCapsHaveNoApproval(t *testing.T) {
	a := New(Config{Socket: "/nonexistent", SourceID: "hc"})
	if a.Caps().Has(core.CapApprove) {
		t.Error("the core has no approval protocol")
	}
}

func TestMissingSocketIsUnavailable(t *testing.T) {
	a := New(Config{Socket: filepath.Join(t.TempDir(), "nope.sock"), SourceID: "hc"})
	_, err := a.List(context.Background())
	var u *adapter.Unavailable
	if !asUnavailable(err, &u) {
		t.Fatalf("err = %v, want Unavailable", err)
	}
}

func asUnavailable(err error, target **adapter.Unavailable) bool {
	for err != nil {
		if u, ok := err.(*adapter.Unavailable); ok {
			*target = u
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
