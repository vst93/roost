package hermes

// Opt-in frame trace: `ROOST_HERMES_TRACE=1` makes the connection print one
// line per frame it sends or receives to stderr.
//
// Why it exists: the approval/clarify half of the protocol is invisible from
// outside — a request that is never written and a request that is written and
// dropped look identical from the hub's side ("no card"). This is the probe
// that tells those two apart (docs/M48-H20.md). Every round before this one
// could only report "roost never saw a request".
//
// What it deliberately does NOT print: params. They carry sudo passwords,
// vault secrets and the approval command text; a trace that leaks them would
// be a D0 violation in log form. Only routing metadata — id, method, event
// type, session id, byte count — is traced, which is exactly what is needed to
// answer "did the frame arrive, and for which session".

import (
	"encoding/json"
	"fmt"
	"os"
)

// traceEnabled is read once at process start: a debug switch that can change
// under a running connection would make two lines of one session disagree.
var traceEnabled = os.Getenv("ROOST_HERMES_TRACE") != ""

// tracef writes one trace line when the switch is on. Never fatal: a closed
// stderr must not take the socket down.
func tracef(format string, args ...any) {
	if !traceEnabled {
		return
	}
	_, _ = fmt.Fprintf(os.Stderr, "hermes trace: "+format+"\n", args...)
}

// traceIn records one inbound frame. A server request (an id plus a method) is
// the shape approval/clarify arrive in, so it is named as such rather than as
// "an event".
func traceIn(f frame, n int) {
	switch {
	case f.Method == "event":
		tracef("in event type=%s session=%s seq=%d bytes=%d", traceEventType(f.Params), traceSession(f.Params), traceSeq(f.Params), n)
	case f.Method != "" && f.ID != "":
		tracef("in request method=%s id=%s session=%s bytes=%d", f.Method, f.ID, traceSession(f.Params), n)
	case f.Method == "" && f.ID != "":
		tracef("in response id=%s bytes=%d", f.ID, n)
	case f.Method != "":
		tracef("in notify method=%s bytes=%d", f.Method, n)
	default:
		tracef("in unclassified bytes=%d", n)
	}
}

// traceOut records one outbound frame: the method only when it is a call, and
// never its params.
func traceOut(kind, method, id string) {
	tracef("out %s method=%s id=%s", kind, method, id)
}

// The three readers below run only when tracing is on, so a hot path pays
// nothing for them in a normal run.

func traceParams(raw []byte) (eventParams, bool) {
	var p eventParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return eventParams{}, false
	}
	return p, true
}

func traceEventType(raw []byte) string {
	if p, ok := traceParams(raw); ok {
		return p.Type
	}
	return "?"
}

func traceSession(raw []byte) string {
	if p, ok := traceParams(raw); ok {
		return p.SessionID
	}
	return "?"
}

func traceSeq(raw []byte) int64 {
	if p, ok := traceParams(raw); ok {
		return p.Seq
	}
	return 0
}
