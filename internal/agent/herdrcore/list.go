package herdrcore

import (
	"context"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// listResult is `terminal.list`: this machine's terminals, then each connected
// machine's (`machine/t7`). measured on hc 0.1.21.
type listResult struct {
	Terminals      []terminal `json:"terminals"`
	HiddenFinished int        `json:"hidden_finished"`
	Machines       []machine  `json:"machines"`
}

// machine is one other machine added to this core.
type machine struct {
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	Line      string `json:"line"`
}

// statusRecord is one OSC 7501 record: "what the program says it is doing".
// herdr-core draws nothing and guesses nothing — this is the only status source
// (docs/PLAN.md §1.1), which is why it is read as-is and never inferred from a
// screen.
type statusRecord struct {
	State    string `json:"state"`
	App      string `json:"app"`
	Title    string `json:"title"`
	Msg      string `json:"msg"`
	Kind     string `json:"kind"`
	Progress *int   `json:"progress"`
}

// foreground is what runs in a terminal right now.
type foreground struct {
	Argv []string `json:"argv"`
	Name string   `json:"name"`
	Cwd  string   `json:"cwd"`
	Pid  *int     `json:"pid"`
}

// terminal is one element of terminal.list, with every field the core emits that
// roost reads. The rest is documented by `hc schema` and deliberately not
// decoded: a struct that claims to model the whole API ages badly.
type terminal struct {
	Address    string            `json:"address"`
	Argv       []string          `json:"argv"`
	Cols       int               `json:"cols"`
	Rows       int               `json:"rows"`
	CreatedMS  int64             `json:"created_ms"`
	FinishedMS *int64            `json:"finished_ms"`
	Cwd        string            `json:"cwd"`
	ExitCode   *int              `json:"exit_code"`
	Foreground *foreground       `json:"foreground"`
	Labels     map[string]string `json:"labels"`
	Name       *string           `json:"name"`
	Parent     *string           `json:"parent"`
	Pid        *int              `json:"pid"`
	Reason     *string           `json:"reason"`
	Reported   bool              `json:"reported"`
	Screen     string            `json:"screen"`
	State      string            `json:"state"`
	Status     *statusRecord     `json:"status"`
	StatusMS   *int64            `json:"status_ms"`
	Title      string            `json:"title"`
	Turn       int64             `json:"turn"`
}

// displayName is what a person calls this terminal: its name, else its title,
// else the address. The address is always non-empty (required by the schema), so
// the fallback chain cannot produce an empty label.
func (t terminal) displayName() string {
	if t.Name != nil && strings.TrimSpace(*t.Name) != "" {
		return strings.TrimSpace(*t.Name)
	}
	if s := strings.TrimSpace(t.Title); s != "" {
		return s
	}
	return t.Address
}

// session maps one terminal onto the shared session model.
//
// ID is the address (`t7`, or `machine/t7` for another machine) because that is
// the handle every other core method takes. Status comes from the program's own
// 7501 report; a terminal that never reported is `unknown`, not `idle` — "it did
// not say" and "it is doing nothing" are different facts.
func (t terminal) session() proto.Session {
	s := proto.Session{
		ID:    t.Address,
		Agent: AgentName,
		Title: t.displayName(),
		// Source names the runtime, not an agent: the core has no per-agent
		// notion. A client that wants the program reads the title / cwd.
		Source: Source,
		Cwd:    t.cwd(),
		// Turn counts completed turns, which is the closest thing the core has
		// to a message count — and it is not one, so it is reported as turns.
		MessageCount: int(t.Turn),
		Status:       mapStatus(t),
	}
	if ms := t.updatedMS(); ms > 0 {
		at := time.UnixMilli(ms).UTC()
		s.UpdatedAt = &at
	}
	return s
}

// cwd is the terminal's own cwd, else what its foreground program reports.
func (t terminal) cwd() string {
	if s := strings.TrimSpace(t.Cwd); s != "" {
		return s
	}
	if t.Foreground != nil {
		return strings.TrimSpace(t.Foreground.Cwd)
	}
	return ""
}

// updatedMS is the last time anything changed: the last status change, else the
// last finish, else when it was created. All three are ms since the epoch.
func (t terminal) updatedMS() int64 {
	if t.StatusMS != nil && *t.StatusMS > 0 {
		return *t.StatusMS
	}
	if t.FinishedMS != nil && *t.FinishedMS > 0 {
		return *t.FinishedMS
	}
	return t.CreatedMS
}

// mapStatus maps a terminal onto the five-state model (PLAN.md D2).
//
// The core's vocabulary is the Program Status Protocol's own: idle, working,
// done, blocked, error. Four of those are roost states already; `error` is not,
// and it is mapped onto `blocked` rather than `done`: a program that reported an
// error is waiting for a person, which is exactly what `blocked` means in this
// UI. A terminal that never reported, or is not live any more, is `unknown` —
// the core has no word for "finished" in the status record, and inventing one
// would put a spinner on a dead terminal.
func mapStatus(t terminal) proto.Status {
	if !strings.EqualFold(strings.TrimSpace(t.State), "live") {
		return proto.StatusUnknown
	}
	if t.Status == nil {
		return proto.StatusUnknown
	}
	return mapStatusWord(t.Status.State)
}

// mapStatusWord maps one Program Status Protocol state word onto the five-state
// model. It is separate from mapStatus because the push delivers the word without
// a terminal around it (watch.go).
func mapStatusWord(state string) proto.Status {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "idle":
		return proto.StatusIdle
	case "working":
		return proto.StatusWorking
	case "blocked":
		return proto.StatusBlocked
	case "done":
		return proto.StatusDone
	case "error":
		return proto.StatusBlocked
	default:
		return proto.StatusUnknown
	}
}

// List implements agent.Adapter: every live terminal on this core, newest
// activity first, in the same order the core returned them when the core
// reported no timestamps.
func (a *Adapter) List(ctx context.Context, opt agent.ListOptions) ([]proto.Session, error) {
	var res listResult
	if err := a.call(ctx, "terminal.list", map[string]any{"all": opt.IncludeBackground}, &res); err != nil {
		return nil, err
	}
	out := make([]proto.Session, 0, len(res.Terminals))
	for _, t := range res.Terminals {
		if strings.TrimSpace(t.Address) == "" {
			continue // unroutable: without an address nothing can be read later
		}
		s := t.session()
		// A pushed status is newer than this list answer (watch.go): the core
		// answers from memory, and a frame that arrived while the call was in
		// flight describes the world after it.
		s.Status = a.mergeStatus(t.Address, s.Status)
		out = append(out, s)
		if opt.Limit > 0 && len(out) >= opt.Limit {
			break
		}
	}
	return out, nil
}
