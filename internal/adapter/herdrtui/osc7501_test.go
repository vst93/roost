package herdrtui

import (
	"strings"
	"testing"
)

func TestParseOSC7501ReportsAndRejectsInvalidRecords(t *testing.T) {
	msg := "waiting for approval"
	encoded := "d2FpdGluZyBmb3IgYXBwcm92YWw"
	r, err := ParseOSC7501([]byte("state=blocked:id=child:kind=permission:progress=40:app=claude:msg=" + encoded))
	if err != nil {
		t.Fatal(err)
	}
	if r.State != "blocked" || r.ID != "child" || r.Kind != "permission" || r.Progress != 40 || r.App != "claude" || r.Msg != msg {
		t.Fatalf("report = %+v", r)
	}
	for _, body := range []string{
		"id=child",
		"state=future",
		"state=working:msg=not-base64",
		"state=working:id=a//b",
		"state=working:msg=" + strings.Repeat("a", 2733),
	} {
		if _, err := ParseOSC7501([]byte(body)); err == nil {
			t.Errorf("ParseOSC7501(%q) accepted an invalid report", body)
		}
	}
}

func TestOSC7501ScannerFiltersBELAndSTAcrossChunks(t *testing.T) {
	var scanner OSC7501Scanner
	clean, reports := scanner.Feed([]byte("before\x1b]7501;state=working:progress=12"))
	if string(clean) != "before" || len(reports) != 0 {
		t.Fatalf("first chunk = %q, %+v", clean, reports)
	}
	clean, reports = scanner.Feed([]byte("\x07middle\x1b]7501;state=done\x1b\\after"))
	if string(clean) != "middleafter" || len(reports) != 2 {
		t.Fatalf("second chunk = %q, %+v", clean, reports)
	}
	if reports[0].State != "working" || reports[0].Progress != 12 || reports[1].State != "done" {
		t.Fatalf("reports = %+v", reports)
	}
}

func TestOSC7501ScannerKeepsMalformedAndUnknownSequences(t *testing.T) {
	var scanner OSC7501Scanner
	in := []byte("a\x1b]7501;state=future\x07b\x1b]0;title\x07c")
	clean, reports := scanner.Feed(in)
	if len(reports) != 0 {
		t.Fatalf("reports = %+v", reports)
	}
	if string(clean) != "ab\x1b]0;title\x07c" {
		t.Fatalf("clean = %q", clean)
	}
	var other OSC7501Scanner
	clean, _ = other.Feed([]byte("x\x1b]0;title\x1b\\y"))
	if string(clean) != "x\x1b]0;title\x1b\\y" {
		t.Fatalf("non-7501 ST clean = %q", clean)
	}
	var aborted OSC7501Scanner
	in = []byte("x\x1b]7501;state=working\x18y")
	clean, _ = aborted.Feed(in)
	if string(clean) != string(in) {
		t.Fatalf("aborted report = %q, want original", clean)
	}
}

func TestOSC7501RootReportsMapToAgentStatus(t *testing.T) {
	for _, tt := range []struct {
		state string
		want  string
	}{
		{"idle", "idle"}, {"working", "working"}, {"done", "done"},
		{"blocked", "blocked"}, {"clear", "idle"}, {"error", "unknown"},
	} {
		t.Run(tt.state, func(t *testing.T) {
			if got := statusOf(tt.state); string(got) != tt.want {
				t.Fatalf("statusOf(%q) = %q, want %q", tt.state, got, tt.want)
			}
		})
	}
}
