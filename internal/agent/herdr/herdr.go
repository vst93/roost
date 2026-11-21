// Package herdr is the herdr TUI adapter. It is deliberately the thinnest
// adapter in roost: herdr is a discovery + routing layer, not an agent protocol
// (docs/PLAN.md D2/D5).
//
//   - discovery: herdr says which panes hold an agent, what that agent is
//     (pi / codex / claude / …), where its own session file is
//     (`agent_session`), its cwd and its status;
//   - routing: when `agent_session` is a file path whose source names an agent
//     roost already understands (herdr:pi, herdr:codex), the transcript comes
//     from that agent's own log — never from the terminal;
//   - fallback: only for an agent roost does not know (or a session ref that is
//     not a path) does this adapter scrape the pane. That text carries TUI
//     borders and is a last resort, not a source of truth.
//
// Two channels (M6-H2). Since M6-H2 the adapter talks to herdr's own socket API
// first (internal/herdr: `agent.list`, `agent.read`, `agent.prompt`) and only
// falls back to the CLI (`herdr agent list` / `herdr agent read`) when the
// socket is unavailable — no path, a GUI launch without the environment, a
// server that is not running. Both channels return the same payload (the CLI is
// a thin client of the same API), so the mapping below is shared. Channel()
// reports which one answered; the CLI prints it on every herdr command.
//
// Hard rules for this package:
//   - READ ONLY, except for one narrowly gated write: `agent.prompt` against a
//     pane inside the probe workspace the caller named with --probe-workspace.
//     Send() refuses before any I/O when that is not set, and refuses again when
//     the pane's workspace_id does not match. The user's own pane is never a
//     target (docs/PRINCIPLES.md rule 6: no keystrokes into a live pane the user
//     is working in).
//   - no writes outside the adapters' own files: this package writes nothing at
//     all (it only opens session files read-only);
//   - session files are streamed line by line, so a 28 MB pi session is fine;
//   - the child herdr process is bounded by the caller's context.
package herdr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/agent"
	sock "github.com/vst93/roost/internal/herdr"
	"github.com/vst93/roost/internal/proto"
)

// AgentName is the adapter id used with --agent.
const AgentName = "herdr"

// herdrBin is looked up on PATH when Adapter.BinPath and $HERDR_BIN are empty.
const herdrBin = "herdr"

// DefaultPromptTimeout bounds one `agent.prompt` turn. It matches the hermes
// adapter's default: five minutes, which is a long agent turn and still shorter
// than a person's patience.
const DefaultPromptTimeout = 5 * time.Minute

// Session sources this adapter routes natively. Anything else falls back to the
// pane screen (read.go).
const (
	piSource    = "herdr:pi"
	codexSource = "herdr:codex"
)

// Adapter is the herdr TUI adapter: discovery through herdr's socket API (CLI
// as fallback), transcripts through the agent's own session file, pane scraping
// only as a last resort.
type Adapter struct {
	// BinPath is the herdr executable, used when the socket is unavailable.
	// Empty means $HERDR_BIN, then "herdr" on PATH. Tests point it at
	// testdata/fake-herdr.sh.
	BinPath string

	// ProbeWorkspace is the only workspace Send may type into. Empty means Send
	// refuses: there is no "default" workspace for roost to write to.
	ProbeWorkspace string

	mu         sync.Mutex
	sockTried  bool
	sockClient *sock.Client
	sockEnd    sock.Endpoint
	sockErr    error
	channel    string

	// Watch state (M6-H3). wmu guards everything below and the status cache;
	// it is separate from mu so a fan-out never waits on socket discovery.
	wmu      sync.Mutex
	wctx     context.Context
	wstop    context.CancelFunc
	wsubs    map[chan proto.Event]struct{}
	wstarted bool
	werr     error
	wseen    map[string]int
	status   map[string]statusCache
}

// Open resolves the herdr executable. Unlike the file-based adapters there is
// no directory to validate: herdr's state lives behind its own server, so the
// only thing to check early is that the CLI can be run at all. The CLI stays a
// requirement even when the socket works: it is the fallback channel, and a
// missing binary is a broken install worth failing on now rather than at the
// first socket hiccup.
func Open(binPath string) (*Adapter, error) {
	a := &Adapter{BinPath: strings.TrimSpace(binPath)}
	if a.BinPath == "" {
		a.BinPath = strings.TrimSpace(os.Getenv("HERDR_BIN"))
	}
	if a.BinPath == "" {
		a.BinPath = herdrBin
	}
	if _, err := exec.LookPath(a.BinPath); err != nil {
		return nil, fmt.Errorf("herdr: %s is not executable (set HERDR_BIN): %w", a.BinPath, err)
	}
	return a, nil
}

// Name implements agent.Adapter.
func (a *Adapter) Name() string { return AgentName }

// Runtime implements agent.RuntimeNamer (M152-C4): this is herdr's TUI runtime,
// the newline-delimited JSON-RPC socket of the `herdr` program. herdr-core is
// the other one, and a hub can serve both — so the word is on the wire.
func (a *Adapter) Runtime() string { return "tui" }

// Close implements agent.Adapter: it ends the event subscription and drops the
// socket connections this adapter opened. Nothing else is held between calls.
func (a *Adapter) Close() error {
	a.stopWatch()
	a.mu.Lock()
	client := a.sockClient
	a.mu.Unlock()
	if client != nil {
		return client.Close()
	}
	return nil
}

// Capabilities implements agent.Adapter. List and read come from herdr; watch is
// the socket's push channel (M6-H3), which is a real subscription, not a poll.
// Send is the one write this adapter declares, and it is gated twice: by the
// adapter (ProbeWorkspace) and by the CLI flag that sets it.
func (a *Adapter) Capabilities() agent.Cap {
	// CapTerminal is the pane screen (read.go's Screen): the runtime can hand
	// back what the program drew, which is what makes "switch back to the real
	// terminal" an offer this channel can keep rather than a 501.
	//
	// CapKeys is the same terminal's write side (keys.go): herdr's own
	// `pane.send_input` types text and named keys into a pane. It is a
	// capability of the adapter, not of the hub: a hub that was never given
	// --probe-workspace unsets the key surface on its way in (internal/cli), the
	// same way it does for send, so this bit alone never means "anyone may type".
	return agent.CapList | agent.CapRead | agent.CapExpand | agent.CapWatch | agent.CapSend | agent.CapTerminal | agent.CapKeys
}

// Search implements agent.Adapter by refusing: the capability is not declared,
// and an empty hit list would read as "no matches" instead of "unsupported".
func (a *Adapter) Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	return nil, errors.New("herdr: search is not supported (Capabilities has no search bit)")
}

// Channel reports which transport answered the last call, in a form a person
// can read in a log:
//
//	socket /home/tar/.config/herdr/herdr.sock (HERDR_SOCKET_PATH)
//	cli /home/tar/.local/bin/herdr (socket unavailable: …)
//
// "unresolved" means no call has been made yet.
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

// Transport reports which channel a call would use right now, without making
// one: it resolves discovery only. The serve banner prints it so an operator
// knows which path a hub will take before the first request arrives.
func (a *Adapter) Transport(ctx context.Context) string {
	if _, ep, err := a.socket(ctx); err == nil {
		return "socket " + ep.String()
	} else {
		return "cli " + a.bin() + " (" + err.Error() + ")"
	}
}

// socket resolves the socket transport once per adapter. The error is kept so
// every later call reports the same reason instead of re-probing a login shell.
func (a *Adapter) socket(ctx context.Context) (*sock.Client, sock.Endpoint, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sockTried {
		if a.sockErr != nil {
			return nil, sock.Endpoint{}, a.sockErr
		}
		return a.sockClient, a.sockEnd, nil
	}
	a.sockTried = true
	ep, err := sock.Discover(ctx)
	if err != nil {
		a.sockErr = err
		return nil, sock.Endpoint{}, err
	}
	a.sockClient = sock.NewClient(ep.Path)
	a.sockEnd = ep
	return a.sockClient, ep, nil
}

// socketOrCLI runs the socket call first and, only when the socket is
// unavailable, the CLI call. An error the server itself returned is *not* a
// reason to fall back: the CLI talks to the same server and would fail the same
// way, so the caller sees herdr's own words.
//
// overCLI receives the environment the child should get (nil = inherit); see
// cliEnv for the single case where it is not inherited.
func (a *Adapter) socketOrCLI(ctx context.Context, overSocket func(*sock.Client, sock.Endpoint) error, overCLI func(env []string) error) error {
	client, ep, err := a.socket(ctx)
	if err == nil {
		err = overSocket(client, ep)
		if err == nil {
			a.setChannel("socket " + ep.String())
			return nil
		}
		if !errors.Is(err, sock.ErrUnavailable) {
			a.setChannel("socket " + ep.String())
			return err
		}
		a.setChannel("cli " + a.bin() + " (socket " + ep.Path + " unavailable: " + err.Error() + a.cliEnvNote(ep) + ")")
		return overCLI(a.cliEnv(ep))
	}
	a.setChannel("cli " + a.bin() + " (" + err.Error() + ")")
	return overCLI(nil)
}

// cliEnv is the environment for a CLI fallback. It is nil (inherit) in every
// case but one: an environment variable named a socket that does not exist.
// Handing herdr's own client a path that is not there reproduces the exact
// failure roost just had, so that variable is dropped for that one child and
// herdr's own default discovery applies. Nothing is ever added, and no other
// variable is touched — roost does not rewrite a user's environment, it only
// declines to pass on a value it just proved wrong.
func (a *Adapter) cliEnv(ep sock.Endpoint) []string {
	if !ep.Explicit || !ep.Missing {
		return nil
	}
	drop := map[string]bool{sock.EnvSocketPath: true, sock.EnvSocket: true, sock.EnvSession: true}
	inherited := os.Environ()
	env := make([]string, 0, len(inherited))
	for _, kv := range inherited {
		name, _, _ := strings.Cut(kv, "=")
		if drop[name] {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// cliEnvNote says, in the channel line, why the child's environment differs.
func (a *Adapter) cliEnvNote(ep sock.Endpoint) string {
	if !ep.Explicit || !ep.Missing {
		return ""
	}
	return "; dropped " + ep.Source + " for the CLI (that path does not exist)"
}

// bin resolves the executable at call time, so $HERDR_BIN set after Open still
// wins when BinPath was left empty.
func (a *Adapter) bin() string {
	if a != nil && a.BinPath != "" {
		return a.BinPath
	}
	if env := strings.TrimSpace(os.Getenv("HERDR_BIN")); env != "" {
		return env
	}
	return herdrBin
}

// run executes one read-only herdr subcommand and returns its stdout. The child
// gets no stdin (a nil Stdin is /dev/null) and is killed by ctx on expiry.
func (a *Adapter) run(ctx context.Context, args ...string) ([]byte, error) {
	return a.runEnv(ctx, nil, args...)
}

// runEnv is run with an explicit environment; nil means inherit.
func (a *Adapter) runEnv(ctx context.Context, env []string, args ...string) ([]byte, error) {
	bin := a.bin()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	var stdout bytes.Buffer
	var stderr limitedBuffer
	stderr.limit = 4 << 10
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	invocation := bin + " " + strings.Join(args, " ")
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("herdr: %s: %w (stderr: %s)", invocation, err, truncateRunes(msg, 300))
		}
		return nil, fmt.Errorf("herdr: %s: %w", invocation, err)
	}
	return stdout.Bytes(), nil
}

// limitedBuffer keeps the last limit bytes written to it: enough for a herdr
// error line, bounded even if the CLI dumps a stack trace.
type limitedBuffer struct {
	buf   []byte
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if b.limit > 0 && len(b.buf) > b.limit {
		b.buf = b.buf[len(b.buf)-b.limit:]
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return string(b.buf) }

// truncateRunes cuts s to n runes and marks the cut.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
