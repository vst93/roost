package hermes

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestHermesCommandRepliesBecomeText(t *testing.T) {
	a := New(Config{})
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"exec output", `{"output":"Compacted the conversation"}`, "Compacted the conversation"},
		{"exec with warning", `{"output":"Done","warning":"some tools skipped"}`, "Done\nsome tools skipped"},
		{"plugin output", `{"type":"plugin","output":"Plugin ran"}`, "Plugin ran"},
		{"prefill", `{"type":"prefill","message":"draft prompt","notice":"write it out"}`, "draft prompt\nwrite it out"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := a.handleCommandReply(context.Background(), &attachedSession{a: a}, core.Session{ID: "s"}, json.RawMessage(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("reply = %q, want %q", got, tc.want)
			}
		})
	}
}
