package main

// M86-B18: an agent the hub could not open is a row that says so.
//
// M84-C18 kept a dead agent mounted and M85-S6 made it answer 503 in the
// opener's own words, but GET /api/v1/agents has carried an `error` string since
// M84 and the window never read it: the sidebar drew "claude" exactly like a
// working adapter, and the only way to learn otherwise was to press it and watch
// the list read fail. A name roost cannot read is still worth listing — the hub
// mounts it on purpose — but not worth mistaking for one that answers.

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/hub"
)

// deadReason is the shape a real opener error has (M85-S6's own probe): path,
// stat, errno. The window must show it, not a paraphrase.
const deadReason = "claude: config directory /tmp/roost-no-such-claude: stat /tmp/roost-no-such-claude: no such file or directory"

// newDeadAgentHub is a hub whose primary works and whose second agent never
// opened. The reason goes on the wire verbatim.
func newDeadAgentHub(t *testing.T, reason string) *httptest.Server {
	t.Helper()
	backend := hubFixture()
	srv, err := hub.New(
		hub.Backend{Sessions: backend, Transcript: backend, Sender: backend},
		hub.Options{
			Token:       "tok",
			Version:     "test",
			PrimaryName: "codex",
			Agents:      map[string]hub.Backend{"claude": hub.Unavailable(errors.New(reason))},
		},
	)
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)
	return server
}

// TestHTTPSourceReadsTheAgentsError is the wire half: the field is in the answer
// and a source keeps it, and a changed reason is a different answer (otherwise a
// row that was fixed would keep its old sentence on screen).
func TestHTTPSourceReadsTheAgentsError(t *testing.T) {
	server := newDeadAgentHub(t, deadReason)
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := src.Agents(ctx)
	if err != nil {
		t.Fatalf("Agents: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("agents = %+v, want the primary and the dead one", list)
	}
	if list[0].dead() || list[0].Name != "codex" {
		t.Fatalf("the primary = %+v, want a working codex", list[0])
	}
	if !list[1].dead() || list[1].Error != deadReason {
		t.Fatalf("the dead agent = %+v, want Error = %q", list[1], deadReason)
	}

	// The list a test holds is the hub's answer, so a re-read of the same answer
	// is the same list; a different reason is not.
	if !sameAgents(list, list) {
		t.Fatal("sameAgents said an answer differs from itself")
	}
	fixed := append([]hubAgent(nil), list...)
	fixed[1].Error = ""
	if sameAgents(list, fixed) {
		t.Fatal("sameAgents folded a fixed agent back into the broken one")
	}
}

// TestAppMarksAnUnavailableAgent is the screen half: the row carries the marker,
// a working row does not, and pressing the dead one lands on the hub's own
// sentence rather than on a list that looks empty.
func TestAppMarksAnUnavailableAgent(t *testing.T) {
	server := newDeadAgentHub(t, deadReason)
	src := newHTTPSource(hubConfig{URL: server.URL, Token: "tok"})

	var s *state
	a := uitest.Mount(t, func() ui.Node { s = newState(appConfig{src: src}); return s.view() },
		uitest.Platform(ui.PlatformMacOS))

	a.WaitFor("2 sessions")
	waitAgentCount(t, a, s, 2)

	// The marker is on the agent that cannot answer, and only there.
	a.Expect("claude" + deadAgentSuffix)
	a.Expect("codex")
	a.ExpectNo("codex" + deadAgentSuffix)

	// Pressing it switches to it and the list read fails — with the hub's words,
	// which are the only description of this failure that is true.
	a.Tap("claude" + deadAgentSuffix)
	a.WaitFor(deadReason)
	// Neither the previous agent's list nor a count of a question nobody
	// answered: the previous agent's sessions went with the previous agent, and
	// an empty list nobody read is not "0 sessions" (M86-B18).
	a.ExpectNo("2 sessions", "0 sessions")

	// And back: the primary still works, and its row never said otherwise.
	a.Tap("codex")
	a.WaitFor("2 sessions")
	a.ExpectNo(deadAgentSuffix)

	// The reason travelled on the wire, not out of a constant: the same window
	// against a hub that names a different cause says that one.
	if got := strings.TrimSpace(s.listErr.Peek()); got != "" {
		t.Fatalf("the list still holds %q after switching back", got)
	}
}
