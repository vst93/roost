package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent"
	hermesapi "github.com/vst93/roost/internal/hermes"
)

// M84-C18: the --agent list used to be all-or-nothing. One missing directory
// (claude on a box that never ran Claude Code) made `serve` refuse to start, so
// the agents that were installed could not be served either. The rule now is
// one sentence per role: the primary must open (the bare /api/v1/* paths are
// its), a later one that does not is mounted as a 503 with the opener's words.
func TestOpenAgentsKeepsServingWhatOpened(t *testing.T) {
	cause := errors.New("claude: config directory /nobody/.claude: no such file or directory")
	fake := func(fail map[string]error) (func(string, hermesapi.Config) (agent.Adapter, func() error, error), *int) {
		closed := 0
		return func(name string, _ hermesapi.Config) (agent.Adapter, func() error, error) {
			if err, bad := fail[name]; bad {
				return nil, nil, err
			}
			return nil, func() error { closed++; return nil }, nil
		}, &closed
	}

	t.Run("the primary failing names the --agent and stops", func(t *testing.T) {
		open, closed := fake(map[string]error{"hermes": cause})
		opened, dead, closers, err := openAgents([]string{"hermes", "codex"}, hermesapi.Config{}, open)
		if err == nil {
			t.Fatalf("opened=%v dead=%v, want an error: the bare /api/v1/* paths answer with the first --agent", len(opened), len(dead))
		}
		if !strings.Contains(err.Error(), "--agent hermes") {
			t.Fatalf("error = %q, want it to name the --agent it came from", err)
		}
		if !strings.Contains(err.Error(), "no such file") {
			t.Fatalf("error = %q, want the opener's own words", err)
		}
		if len(opened) != 0 || len(dead) != 0 || len(closers) != 0 || *closed != 0 {
			t.Fatalf("opened=%d dead=%d closers=%d closed=%d, want nothing opened or leaked", len(opened), len(dead), len(closers), *closed)
		}
	})

	t.Run("a secondary failing is reported, not fatal", func(t *testing.T) {
		open, closed := fake(map[string]error{"claude": cause})
		opened, dead, closers, err := openAgents([]string{"hermes", "claude"}, hermesapi.Config{}, open)
		if err != nil {
			t.Fatalf("openAgents: %v, want the hub to keep serving the agent that opened", err)
		}
		if len(opened) != 1 || opened[0].name != "hermes" {
			t.Fatalf("opened = %v, want [hermes]", opened)
		}
		if len(dead) != 1 || dead[0].name != "claude" || !strings.Contains(dead[0].err.Error(), "no such file") {
			t.Fatalf("dead = %v, want claude with the opener's own error", dead)
		}
		if len(closers) != 1 {
			t.Fatalf("closers = %d, want the opened adapter's Close", len(closers))
		}
		if err := closers[0](); err != nil || *closed != 1 {
			t.Fatalf("close = %v, closed = %d, want the adapter closed once", err, *closed)
		}
	})

	t.Run("a failed one in the middle does not lose the one after it", func(t *testing.T) {
		open, _ := fake(map[string]error{"claude": cause})
		opened, dead, closers, err := openAgents([]string{"hermes", "claude", "codex"}, hermesapi.Config{}, open)
		if err != nil {
			t.Fatalf("openAgents: %v", err)
		}
		if len(opened) != 2 || opened[0].name != "hermes" || opened[1].name != "codex" {
			t.Fatalf("opened = %v, want [hermes codex]", opened)
		}
		if len(dead) != 1 || dead[0].name != "claude" || len(closers) != 2 {
			t.Fatalf("dead = %v closers = %d, want one dead claude and two closers", dead, len(closers))
		}
	})

	t.Run("all opening is unchanged", func(t *testing.T) {
		open, _ := fake(nil)
		opened, dead, closers, err := openAgents([]string{"hermes", "codex"}, hermesapi.Config{}, open)
		if err != nil || len(opened) != 2 || len(dead) != 0 || len(closers) != 2 {
			t.Fatalf("opened=%d dead=%d closers=%d err=%v, want both opened and nothing dead", len(opened), len(dead), len(closers), err)
		}
	})
}
