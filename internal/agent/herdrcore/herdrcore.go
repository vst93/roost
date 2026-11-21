// Package herdrcore is the herdr-core (`hc`) adapter: the second half of
// roost's double attachment to herdr (docs/PLAN.md §1.1, D2).
//
// herdr-core is a *different runtime* from the Herdr TUI: its own server, its
// own terminals, its own agents, and its own status protocol (OSC 7501, spoken
// by the program itself). roost therefore has two adapters, not one adapter
// with a mode: internal/agent/herdr talks to the TUI's `agent.*` methods,
// this one talks to the core's `terminal.*` methods.
//
// Scope (milestones C1–C2, docs/M149-C1.md, docs/M150-C2.md): capability
// probe, read-only list, and reading a terminal.
//
//   - Probe: `hello` answers the core's version, features and method list, and
//     `server.status` answers its pid and uptime. Both are read-only and are
//     what "is there a core, and what can it do" means.
//   - List: `terminal.list` maps every terminal onto the shared session model.
//     A terminal is a *terminal*, not a conversation: the core draws nothing
//     and keeps no message log, so a session here is a live program plus the
//     status it reports about itself.
//   - Read: `terminal.read` returns the screen plus lines of history as text
//     (read.go). It is a snapshot, not a log, and the event says so.
//
// Send is a later milestone (C3) and is deliberately *not* declared: a
// capability bit that is not implemented would make a client offer a button
// that can only fail.
//
// Hard rules (docs/PRINCIPLES.md):
//   - read-only here: this adapter opens one socket and writes nothing;
//   - no configuration: roost never writes herdr-core's config
//     (~/.config/herdr-core) and never starts a core behind the user's back —
//     the hint names the command instead;
//   - status is what the program reported (7501), never a screen guess.
package herdrcore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/vst93/roost/internal/agent"
	core "github.com/vst93/roost/internal/herdrcore"
	"github.com/vst93/roost/internal/proto"
)

// AgentName is the adapter id used with --agent.
const AgentName = "herdr-core"

// AliasName is what herdr-core's own binary is called. `--agent hc` and
// `--agent herdr-core` name the same adapter; the alias exists because that is
// the name on the user's PATH and in herdr's own documentation.
const AliasName = "hc"

// Source is the session source label this adapter reports. It is the same word
// for every terminal: the core has no per-agent notion, only programs.
const Source = "herdr-core"

// Adapter is the herdr-core adapter. It holds one socket client for the life of
// the process; nothing is dialled until the first call.
type Adapter struct {
	// Socket overrides discovery (tests point it at a stand-in core).
	Socket string

	// ProbeWorkspace is the only workspace Send may type into, expressed as the
	// value of a terminal's `roost-workspace` label (send.go). Empty means Send
	// refuses: there is no "default" workspace for roost to write to.
	ProbeWorkspace string

	mu      sync.Mutex
	client  *core.Client
	end     core.Endpoint
	chanErr error
	channel string

	// Watch state (watch.go). One upstream subscription shared by every
	// subscriber; wmu guards all of it.
	wmu      sync.Mutex
	wstarted bool
	werr     error
	wctx     context.Context
	wstop    context.CancelFunc
	wsub     *core.Subscription
	wsubs    map[chan proto.Event]struct{}
	wseen    map[string]int
	status   map[string]statusCache
}

// Open resolves the core's socket. Unlike the TUI adapter there is no binary to
// look for: the transport is the socket, and a core that is not running is a
// normal state that List reports with the command that starts one (D0 rule 8:
// say which channel, and what to do about it).
func Open(socket string) (*Adapter, error) {
	a := &Adapter{Socket: strings.TrimSpace(socket)}
	if a.Socket == "" {
		a.Socket = strings.TrimSpace(envSocket())
	}
	return a, nil
}

// envSocket is a seam for tests; it reads HC_SOCKET through the transport's own
// constant so the two packages cannot drift.
func envSocket() string { return os.Getenv(core.EnvSocket) }

// Name implements agent.Adapter.
func (a *Adapter) Name() string { return AgentName }

// Runtime implements agent.RuntimeNamer (M152-C4): this is herdr's headless core,
// reached over OpenRPC. The TUI socket is the other runtime ("tui"); the two are
// separate programs, and a hub serving both must be able to say which one this
// adapter is.
func (a *Adapter) Runtime() string { return "core" }

// Capabilities implements agent.Adapter. C3 adds send: it is gated by
// ProbeWorkspace exactly like the TUI adapter's, and the gate is checked against
// the core's own terminal.get answer. C5 adds watch: `events.subscribe` is wired
// (watch.go), so a client that opens the feed gets real status changes instead of
// a heartbeat-only stream. C6 adds interrupt: `terminal.interrupt` is an observed
// stop (interrupt.go), gated by the same ProbeWorkspace check — without the bit a
// window would not draw Stop for a core terminal that is working, even though the
// core can stop it and say what it saw. The bit is still a *runtime* answer: a core that is not
// running cannot push, and the hub then reports the stream as unavailable rather
// than pretending (docs/PRINCIPLES.md rule 9).
func (a *Adapter) Capabilities() agent.Cap {
	// CapTerminal: the core's `terminal.read` answers the screen, so a client
	// can show the terminal as a terminal instead of folding it into a
	// transcript (read.go's Screen).
	return agent.CapList | agent.CapRead | agent.CapWatch | agent.CapSend | agent.CapInterrupt | agent.CapTerminal
}

// Search is not supported: the core keeps no searchable history of its own (a
// terminal's screen is a snapshot, not an index), and an empty hit list would
// read as "no matches" instead of "unsupported".
func (a *Adapter) Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	return nil, errors.New("herdr-core: search is not supported (Capabilities has no search bit)")
}

// Hello is the capability probe: version, features and the method list the core
// advertises. It is the one call that says "there is a core here, and this is
// what it can do" without touching a terminal.
type Hello struct {
	Version  string   `json:"version"`
	CoreID   string   `json:"core_id"`
	CoreName string   `json:"core_name"`
	Features []string `json:"features"`
	Methods  []string `json:"methods"`
	Framed   bool     `json:"framed"`
}

// Hello implements the probe. It answers the core's own words, unedited.
func (a *Adapter) Hello(ctx context.Context) (Hello, error) {
	var res struct {
		Core struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"core"`
		Features []string `json:"features"`
		Methods  []string `json:"methods"`
		Version  string   `json:"version"`
		Framed   bool     `json:"framed"`
	}
	if err := a.call(ctx, "hello", struct{}{}, &res); err != nil {
		return Hello{}, err
	}
	return Hello{
		Version:  res.Version,
		CoreID:   res.Core.ID,
		CoreName: res.Core.Name,
		Features: res.Features,
		Methods:  res.Methods,
		Framed:   res.Framed,
	}, nil
}

// Supports reports whether the core advertises one method. It is how a caller
// checks a capability before offering it, instead of assuming a version.
func (h Hello) Supports(method string) bool {
	for _, m := range h.Methods {
		if m == method {
			return true
		}
	}
	return false
}

// Scope reports the write scope in the same words the hub banner uses for the
// TUI adapter: which workspace may be typed into, and whether writing is on at
// all (D0 rule 8: a client must be able to answer "can I write, and where?"
// before it tries).
func (a *Adapter) Scope() (workspace string, writable bool) {
	ws := strings.TrimSpace(a.ProbeWorkspace)
	return ws, ws != ""
}
func (a *Adapter) Hint() string {
	return "start it with: hc server start (then check: hc server status)"
}

// HintApplies reports whether that fix is the answer to *this* error. A core
// that answered "no terminal \"t9\"" is running fine; sending the person to
// start it would make them fix the wrong thing (D0 rule 8).
func (a *Adapter) HintApplies(err error) bool { return errors.Is(err, ErrNoCore) }

// StartCommand is the same fix, bare, for a client that draws it in a block with
// a Copy button (M148-F6).
func (a *Adapter) StartCommand() string { return "hc server start" }

// Channel reports which socket answered the last call, in a form a person can
// read in a log.
func (a *Adapter) Channel() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.channel == "" {
		return "unresolved"
	}
	return a.channel
}

func (a *Adapter) setChannel(s string) {
	a.mu.Lock()
	a.channel = s
	a.mu.Unlock()
}

// Close implements agent.Adapter: it ends the push subscription and drops the
// socket this adapter opened. Nothing else is held between calls.
func (a *Adapter) Close() error {
	a.stopWatch()
	a.mu.Lock()
	c := a.client
	a.mu.Unlock()
	if c != nil {
		return c.Close()
	}
	return nil
}

// call resolves the endpoint once, then performs one request.
func (a *Adapter) call(ctx context.Context, method string, params, out any) error {
	c, err := a.clientFor()
	if err != nil {
		return err
	}
	err = c.Call(ctx, method, params, out)
	a.setChannel("socket " + a.end.String())
	return withCoreHint(err)
}

// withCoreHint keeps the core's own data.hint when it sent one: "no terminal
// \"t9\"" alone does not say what to do next, and hc's answer ("see `hc ls
// --all`") does. The core's words, not roost's.
func withCoreHint(err error) error {
	if err == nil {
		return nil
	}
	hint := HintOf(err)
	if hint == "" || strings.Contains(err.Error(), hint) {
		return err
	}
	return fmt.Errorf("%w\nhint: %s", err, hint)
}

// clientFor resolves discovery once per adapter, so every later call reports
// the same reason instead of re-probing the filesystem.
func (a *Adapter) clientFor() (*core.Client, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.client != nil {
		return a.client, nil
	}
	if a.chanErr != nil {
		return nil, a.chanErr
	}
	var ep core.Endpoint
	if a.Socket != "" {
		ep = core.Endpoint{Path: a.Socket, Source: core.EnvSocket, Explicit: true}
	} else {
		found, err := core.Discover()
		if err != nil {
			a.chanErr = err
			return nil, err
		}
		ep = found
	}
	a.end = ep
	a.client = core.NewClient(ep.Path)
	return a.client, nil
}

// ErrNoCore reports "no core answered". It is the transport's sentinel, exposed
// so the hub can answer 503 with the start command rather than 502.
var ErrNoCore = core.ErrUnavailable

// KindOf and HintOf re-export the transport's error readers, so the CLI and the
// hub can classify a core error without importing the transport package.
func KindOf(err error) string { return core.KindOf(err) }
func HintOf(err error) string { return core.HintOf(err) }
