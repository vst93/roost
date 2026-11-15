package hermes

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

// capture swaps os.Stderr for a pipe while fn runs and returns what was
// written. The trace writes to the real os.Stderr, so this is the only honest
// way to assert on it.
func capture(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	fn()
	os.Stderr = old
	_ = w.Close()
	return <-done
}

// TestTraceOffIsSilent: with the switch off, a request frame writes nothing at
// all. The trace is opt-in; a normal `roostd serve` must not grow a log line
// per frame.
func TestTraceOffIsSilent(t *testing.T) {
	if traceEnabled {
		t.Skip("ROOST_HERMES_TRACE is set in this environment")
	}
	out := capture(t, func() {
		traceIn(frame{ID: "srq-1", Method: "approval", Params: json.RawMessage(`{"session_id":"s1"}`)}, 12)
		traceOut("call", "session.resume", "roost-1")
	})
	if out != "" {
		t.Fatalf("tracing is off but stderr got %q", out)
	}
}

// TestTraceOnNamesTheRequestAndNotItsParams: the one thing the trace exists to
// answer is "did an approval frame arrive, and for which session" — and the one
// thing it must never do is print the command (or a sudo password) it carries.
func TestTraceOnNamesTheRequestAndNotItsParams(t *testing.T) {
	old := traceEnabled
	traceEnabled = true
	defer func() { traceEnabled = old }()

	params := json.RawMessage(`{"session_id":"7d6c9e62","request_id":"req-1","command":"rm -rf /tmp/secret-path","choices":["once","deny"]}`)
	out := capture(t, func() {
		traceIn(frame{ID: "srq-ed864871bd38", Method: "approval", Params: params}, 13869)
	})
	for _, want := range []string{"in request", "method=approval", "id=srq-ed864871bd38", "session=7d6c9e62", "bytes=13869"} {
		if !strings.Contains(out, want) {
			t.Errorf("trace line %q is missing %q", out, want)
		}
	}
	if strings.Contains(out, "rm -rf") || strings.Contains(out, "secret-path") {
		t.Errorf("the trace leaked the request's params: %q", out)
	}
	if n := strings.Count(out, "\n"); n != 1 {
		t.Errorf("one frame wrote %d lines, want 1: %q", n, out)
	}
}

// TestTraceEventLineCarriesTypeAndSeq: events are the other half of the wire;
// a trace that cannot tell an approval request from a tool event is useless
// when reading a log after the fact.
func TestTraceEventLineCarriesTypeAndSeq(t *testing.T) {
	old := traceEnabled
	traceEnabled = true
	defer func() { traceEnabled = old }()

	params := json.RawMessage(`{"type":"request.cancel","session_id":"7d6c9e62","seq":1091,"payload":{"id":"srq-1"}}`)
	out := capture(t, func() { traceIn(frame{Method: "event", Params: params}, 196) })
	if !strings.Contains(out, "in event type=request.cancel") || !strings.Contains(out, "seq=1091") {
		t.Errorf("event trace = %q", out)
	}
}
