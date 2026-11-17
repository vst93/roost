package hermes

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/vst93/roost/internal/agent"
	api "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/proto"
)

// Recent REST activity includes completed/interrupted turns. A terminal WS
// event must win, and a subsequent start must make the same session working.
func TestTurnEventsOverrideRecentRESTActivity(t *testing.T) {
	f := newFakeService(t)
	f.sessions = []map[string]any{{"id": "stored", "is_active": true,
		"last_activity_at": float64(time.Now().Unix())}}
	a := f.open(t)
	a.remember(snapshot{SessionID: "runtime", StoredSessionID: "stored"}, "stored")
	for _, step := range []struct {
		frame string
		want  proto.Status
	}{{"message.start", proto.StatusWorking}, {"message.complete", proto.StatusIdle},
		{"message.start", proto.StatusWorking}, {"message.complete", proto.StatusIdle}} {
		if err := a.onEvent(api.Event{Type: step.frame, SessionID: "runtime",
			Payload: json.RawMessage(`{"status":"interrupted"}`)}); err != nil {
			t.Fatal(err)
		}
		rows, err := a.List(context.Background(), agent.ListOptions{})
		if err != nil || len(rows) != 1 {
			t.Fatalf("List: %v, %v", rows, err)
		}
		if rows[0].Status != step.want {
			t.Fatalf("after %s: status=%s, want %s", step.frame, rows[0].Status, step.want)
		}
	}
}
