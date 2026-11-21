// Package cli is roostd's command surface: the subcommand router, the flags
// every subcommand shares, the two different --agent meanings (a local adapter
// vs one of a hub's agents), and the assembly of each subcommand.
//
// cmd/roostd holds nothing but the exit code and the build stamp; everything a
// subcommand does is here so that one file never has to be 1,400 lines tall
// (docs/M36-C1.md).
//
// M7-H1 replaces the Hermes transport: no child process and no SQLite any more,
// only `hermes serve`'s REST surface and its JSON-RPC WebSocket (docs/M7-H1.md).
//
//	roostd connect    --agent hermes [--hermes-url U] [--hermes-token T]
//	roostd sessions   --agent hermes|codex|herdr|herdr-core --json [--limit N] [--include-background]
//	roostd transcript --agent hermes|codex|herdr|claude --id ID --json [--since-id N] [--limit N] [--expand]
//	roostd screen     --agent herdr|herdr-core --id ID [--lines N]
//	roostd screen     --hub http://127.0.0.1:7799 [--token T] [--agent NAME] --id ID [--lines N]
//	roostd search     --agent hermes --q KW --json [--limit N] [--source L]
//	roostd search     --hub http://127.0.0.1:7799 [--token T] [--agent NAME] --q KW [--limit N] [--source L]
//	roostd send       --agent hermes --id ID|--new [--cwd DIR] --text T [--json|--stream] [--timeout D]
//	roostd send       --agent herdr --id PANE --text T --probe-workspace WS [--json|--stream]
//	roostd approvals  --hub URL [--token T]
//	roostd approve    --hub URL --id REQ --choice once|session|always|deny
//	roostd approve    --hub URL --id REQ --answer qid=text [--answer …]
//	roostd approve    --hub URL --id REQ --value SECRET  (sudo/secret prompts)
//	roostd interrupt  --agent hermes --id SESSION [--hermes-url U] [--hermes-token T]
//	roostd interrupt  --hub URL [--token T] [--agent NAME] --id SESSION
//	roostd serve      --agent hermes|codex|herdr|claude [--agent …] [--listen 127.0.0.1:7799] [--token|--token-file] [--allow-origin O] [--allow-non-loopback]
//	                  [--hermes-url U] [--hermes-token T]
//
// M6-H1 adds the herdr TUI adapter: discovery + status from `herdr agent list`,
// transcripts routed to the pane's own session file, and a screen-scrape
// fallback for agents roost does not understand.
//
// M6-H2 puts herdr's own socket in front of the CLI: `agent.list`, `agent.read`
// and one gated write, `agent.prompt`. The write is refused unless
// --probe-workspace names the workspace the pane lives in, so roost can never
// type into the pane a person is working in.
//
// M6-H3 turns the socket's push side on: `events.subscribe`. With --agent herdr
// the hub subscribes at startup (pane.agent_status_changed, pane.closed,
// pane.agent_detected, pane.created) and /api/v1/events becomes a real SSE feed
// instead of a heartbeat. Nothing is written to herdr: a subscription reads.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/claude"
	"github.com/vst93/roost/internal/agent/codex"
	"github.com/vst93/roost/internal/agent/herdr"
	coreagent "github.com/vst93/roost/internal/agent/herdrcore"
	"github.com/vst93/roost/internal/agent/hermes"
	hermesapi "github.com/vst93/roost/internal/hermes"
)

// Version is what `roostd version` prints and what /healthz and the serve
// banner report. cmd/roostd assigns it from its own `version` var, which is the
// one scripts/dist.sh stamps with -X main.version.
var Version = "0.9.0-m7h1"

// Run dispatches one roostd command line.
func Run(args []string) error {
	if len(args) == 0 {
		usage(os.Stderr)
		return &usageError{errors.New("missing subcommand")}
	}
	cmd, rest := args[0], args[1:]
	ctx := context.Background()

	switch cmd {
	case "connect":
		return cmdConnect(ctx, rest)
	case "sessions":
		return cmdSessions(ctx, rest)
	case "transcript":
		return cmdTranscript(ctx, rest)
	case "search":
		return cmdSearch(ctx, rest)
	case "screen":
		return cmdScreen(ctx, rest)
	case "keys":
		return cmdKeys(ctx, rest)
	case "send":
		return cmdSend(ctx, rest)
	case "approvals":
		return cmdApprovals(ctx, rest)
	case "agents":
		return cmdAgents(ctx, rest)
	case "approve":
		return cmdApprove(ctx, rest)
	case "interrupt":
		return cmdInterrupt(ctx, rest)
	case "token":
		return cmdToken(ctx, rest)
	case "serve":
		return cmdServe(ctx, rest)
	case "version", "--version":
		fmt.Println("roostd " + Version)
		return nil
	case "-h", "--help", "help":
		// The text is the answer, so it goes to stdout and exits 0 (M81-C17):
		// `roostd --help | less` used to be empty.
		usage(os.Stdout)
		return nil
	default:
		usage(os.Stderr)
		return &usageError{fmt.Errorf("unknown subcommand %q", cmd)}
	}
}

// usage writes the long prose help. w is stdout for an explicit help request and
// stderr for a complaint, so one body serves both.
func usage(w io.Writer) {
	fmt.Fprint(w, `roostd — roost hub (hermes over its service API | codex | herdr)

  roostd connect    --agent hermes [--hermes-url U] [--hermes-token T] [--json]
  roostd sessions   --agent hermes|codex|herdr|herdr-core|claude --json [--limit N] [--include-background]
  roostd transcript --agent hermes|codex|herdr|claude --id ID --json [--since-id N] [--limit N] [--expand]
  roostd connect    --agent herdr-core [--json]   (capability probe: version, features, methods)
  roostd sessions   --hub http://127.0.0.1:7799 [--token T] [--agent NAME] [--limit N] [--include-background]
  roostd transcript --hub http://127.0.0.1:7799 [--token T] [--agent NAME] --id ID [--since-id N]
                    [--limit N] [--expand]
  roostd send       --hub http://127.0.0.1:7799 [--token T] [--agent NAME] --id ID --text T [--json]
  roostd send       --hub http://127.0.0.1:7799 [--token T] [--agent NAME] --new [--cwd DIR] --text T [--json]
  roostd search     --hub http://127.0.0.1:7799 [--token T] [--agent NAME] --q KW [--limit N] [--source L]
  roostd screen     --agent herdr|herdr-core --id ID [--lines N]
                    (the terminal as a terminal: what the program drew, read-only)
  roostd search     --agent hermes --q KW --json [--limit N] [--source L]
  roostd send       --agent hermes --id ID --text T [--json|--stream] [--timeout 300s]
  roostd send       --agent hermes --new [--cwd DIR] --text T [--json|--stream] [--source L]
  roostd send       --agent herdr --id PANE --text T --probe-workspace WS [--json|--stream]
                    [--timeout 300s]
  roostd agents     --hub http://127.0.0.1:7799 [--token T]
  roostd approvals  --hub http://127.0.0.1:7799 [--token T] [--agent NAME]
  roostd approve    --hub http://127.0.0.1:7799 [--agent NAME] --id REQ --choice once|session|always|deny
  roostd approve    --hub http://127.0.0.1:7799 [--agent NAME] --id REQ --answer qid=text [--answer qid2=text2]
  roostd approve    --hub http://127.0.0.1:7799 [--agent NAME] --id REQ --value SECRET  (sudo/secret)
  roostd interrupt  --agent hermes --id SESSION [--hermes-url U] [--hermes-token T]
  roostd interrupt  --hub http://127.0.0.1:7799 [--token T] [--agent NAME] --id SESSION
  roostd token      rotate --hub http://127.0.0.1:7799 [--token T]
  roostd version    the build's version (also -X main.version at release time)
  roostd serve      --agent hermes|codex|herdr|herdr-core|claude [--agent …] [--listen 127.0.0.1:7799]
                    [--token|--token-file] [--allow-origin O]... [--allow-non-loopback]
                    [--send-timeout 10m] [--hermes-url U] [--hermes-token T]

--agent may be repeated (or comma separated); the first name is the primary agent
and answers the bare /api/v1/* paths, the rest are mounted at
/api/v1/agents/<name>/… and listed by GET /api/v1/agents. It defaults to
hermes. The Hermes adapter talks to a running "hermes serve"
over its official interface only — REST for reads, JSON-RPC over /api/ws for
turns, events, interrupts and approvals. It never opens the agent's private
SQLite session store and there is no read-only fallback (docs/PRINCIPLES.md
rule 9): when the service is not there, the command fails and prints the one line
that starts it.

--hub reads through a running hub instead of this machine's agent files, which
is what makes the CLI usable from a laptop that has no agent installed: sessions,
transcript, search, send and interrupt then answer about the machine serving the
hub, with the same JSON on stdout as the local path (the hub's envelope is
unwrapped, so a script keeps working). --agent NAME names which of the hub's
agents is meant and defaults to its primary. The flags that describe something
local are refused with --hub rather than ignored: --hermes-url/--hermes-token,
and for send also --stream, --source and --probe-workspace.
search's --source is the one --source that survives --hub: it filters inside the
agent's own adapter, so it means the same thing on either side.

herdr-core is the *other* herdr runtime (the "hc" binary): a headless core with
its own terminals, spoken to over OpenRPC on its own socket
($XDG_RUNTIME_DIR/herdr-core/<session>.sock, or $HC_SOCKET). It is a separate
adapter from the TUI because the two runtimes do not share agents
(docs/PLAN.md §1.1). --agent hc is the same adapter under the binary's own name.
This build probes the core, lists terminals, reads one (the screen plus history,
a snapshot rather than a log — milestones C1/C2) and types into one (C3). The
write is gated: roost only sends to a terminal whose roost-workspace label
equals the --probe-workspace value, because a core terminal is a program a person
is working in. A core that is not running fails with the command that starts one
— roost never starts a core and never writes herdr-core's config.

There are two different --agent flags: on the commands that read an agent
directly it picks the local adapter (hermes|codex|herdr|herdr-core|claude); on the commands
that talk to a hub (agents|approvals|approve|interrupt) it picks which of the
hub's agents the command is about — empty means the primary one, and
GET /api/v1/agents says which names exist. sessions/transcript/search/send/
interrupt take the hub meaning when --hub is given and the local one otherwise.

The endpoint is resolved as: --hermes-url/--hermes-token, then
$ROOST_HERMES_URL/$ROOST_HERMES_TOKEN, then ~/.config/roost/settings.json
({"hermes":{"url":…,"token":…}}, mode 0600), then http://127.0.0.1:9119.

claude is read-only: it lists ~/.claude/history.jsonl and ~/.claude/transcripts
(read-only, streamed, nothing cached) and declares no send surface, because
Claude Code has no headless stream roost may drive without changing the
person's configuration. History and transcripts are not joined — history keys
sessions by uuid, transcripts are named ses_*.jsonl — so the sidebar says which
source a session came from, and a history-only session's transcript says plainly
that no transcript was written. $CLAUDE_CONFIG_DIR moves the root.

codex only reads ~/.codex/sessions (rollout JSONL); replies go through an existing herdr pane.
herdr is the TUI adapter: panes and status come from herdr's own socket API
(agent.list), transcripts from the pane's own session file (herdr:pi,
herdr:codex), and any other agent falls back to reading the pane's screen (TUI
text, prefixed "[pane] "). When the socket is unavailable — no path, a GUI launch
without the environment, no server — herdr is driven through the CLI instead
('herdr agent list' / 'herdr agent read'); every herdr command prints which
channel it used on stderr. --id and --new are mutually exclusive, and --cwd only
applies to --new. --json prints one event array; --stream prints JSONL, one
native frame per line. Neither prints the final answer as text. The new session
id is reported on stderr as "session_id: <id> (via <ws|request|frame|stderr>)".

roost does not start or take over agent processes.

'send --agent herdr' types text into a pane, exactly as if the person had typed
it: herdr's agent.prompt submits the text and presses enter, and roost adds
nothing to it. Because the pane is a live terminal, it is refused unless
--probe-workspace names the workspace the pane belongs to (roost checks the
pane's workspace_id against it, from herdr's own answer). A pane in a workspace
the person is working in is never a target, and --new is not supported: roost
does not start agents in herdr.

serve --agent herdr also subscribes to herdr's event stream (events.subscribe:
pane.agent_status_changed, pane.closed, pane.agent_detected, pane.created). The
banner prints "events: subscribed (N methods)" only after herdr acknowledged the
subscription, and GET /api/v1/events then pushes one "event:"/"data:" frame per
event next to the 15s ": ping" heartbeat. serve --agent hermes subscribes to the
gateway's JSON-RPC event stream the same way.

serve binds loopback only unless --allow-non-loopback is passed, requires a
bearer token on every endpoint except /healthz, and emits no CORS headers
unless --allow-origin is given. The token precedence is
--token > --token-file > $ROOST_TOKEN > ~/.config/roost/token (auto-generated
with mode 0600 on first run). The startup banner prints where the token is, not
the token.
`)
}

type commonFlags struct {
	agent       string
	json        bool
	hermesURL   string
	hermesToken string
}

func (c *commonFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&c.agent, "agent", hermes.AgentName, "agent adapter: hermes|codex|herdr|herdr-core|claude")
	fs.BoolVar(&c.json, "json", false, "emit JSON (currently the only format)")
	fs.StringVar(&c.hermesURL, "hermes-url", "", "Hermes service base URL (default $ROOST_HERMES_URL, then ~/.config/roost/settings.json, then http://127.0.0.1:9119)")
	fs.StringVar(&c.hermesToken, "hermes-token", "", "Hermes dashboard session token (default $ROOST_HERMES_TOKEN, then ~/.config/roost/settings.json)")
}

// hermesConfig resolves the service endpoint from the flags, the environment
// and roost's own settings file (internal/hermes/config.go owns the order).
func (c commonFlags) hermesConfig() (hermesapi.Config, error) {
	return hermesapi.LoadConfig(c.hermesURL, c.hermesToken)
}

// openAdapter constructs the requested adapter and returns its close hook.
// The adapters are deliberately constructed the same way and used through the
// agent.Adapter interface only: nothing downstream knows which one it got.
//
// The Hermes adapter needs a service endpoint and nothing else: no path, no
// database. Codex and herdr keep their own "Open(path)" shapes and ignore the
// endpoint.
func openAdapter(name string, hcfg hermesapi.Config) (agent.Adapter, func() error, error) {
	switch name {
	case "", hermes.AgentName:
		a, err := hermes.Open(hcfg)
		if err != nil {
			return nil, nil, err
		}
		return a, a.Close, nil
	case codex.AgentName:
		// Codex has no database: the read side is ~/.codex/sessions (or
		// $CODEX_HOME/sessions).
		a, err := codex.Open("")
		if err != nil {
			return nil, nil, err
		}
		return a, a.Close, nil
	case claude.AgentName:
		// Claude Code has no service either: the read side is ~/.claude
		// (history.jsonl + transcripts/ + projects/), read-only, no send.
		a, err := claude.Open("")
		if err != nil {
			return nil, nil, err
		}
		return a, a.Close, nil
	case herdr.AgentName:
		// herdr has no database either: its state is behind its own server, and
		// the read side is the CLI ($HERDR_BIN overrides the executable).
		a, err := herdr.Open("")
		if err != nil {
			return nil, nil, err
		}
		return a, a.Close, nil
	case coreagent.AgentName, coreagent.AliasName:
		// herdr-core is a *different* runtime from the TUI (docs/PLAN.md §1.1):
		// its own server, its own terminals, OpenRPC over its own socket. The
		// two names are one adapter; "hc" is what the binary is called.
		a, err := coreagent.Open("")
		if err != nil {
			return nil, nil, err
		}
		return a, a.Close, nil
	default:
		return nil, nil, fmt.Errorf("unknown agent %q (known: %s, %s, %s, %s, %s)", name, hermes.AgentName, codex.AgentName, herdr.AgentName, coreagent.AgentName, claude.AgentName)
	}
}

// openFor builds the adapter named by the shared flags. Only the Hermes adapter
// consults the endpoint, so codex/herdr runs do not read a Hermes settings file
// (and cannot fail because one is malformed).
func openFor(cf commonFlags) (agent.Adapter, func() error, error) {
	var hcfg hermesapi.Config
	if cf.agent == "" || cf.agent == hermes.AgentName {
		cfg, err := cf.hermesConfig()
		if err != nil {
			return nil, nil, err
		}
		hcfg = cfg
	}
	return openAdapter(cf.agent, hcfg)
}

// hintOf returns the "start it with …" guidance an adapter carries, if any.
func hintOf(a agent.Adapter) string {
	if h, ok := a.(interface{ Hint() string }); ok {
		return h.Hint()
	}
	return ""
}

// commandOf returns the same fix as hintOf, but bare: one line to paste, with no
// "start it with: … (then check: …)" around it (M148-F6). A client that draws
// the fix in a block with a Copy button needs this one; the prose hint stays for
// the terminal, where the wrapper is the explanation.
func commandOf(a agent.Adapter) string {
	if c, ok := a.(interface{ StartCommand() string }); ok {
		return c.StartCommand()
	}
	return ""
}

// withHint turns "the agent's service is not running" into a message a person
// can act on: the transport's own words, then one line to copy. Every CLI
// subcommand goes through it, so no path degrades silently.
func withHint(a agent.Adapter, err error) error {
	if err == nil {
		return nil
	}
	// A refused credential is not a dead service. Ask the adapter that knows the
	// endpoint for the auth story first; it says nothing when it has no better
	// answer than the generic hint (internal/hermes/authmode.go).
	if hermesapi.IsUnauthorized(err) {
		if ah, ok := a.(interface{ AuthHint(error) string }); ok {
			if hint := ah.AuthHint(err); hint != "" {
				return fmt.Errorf("%w\nhint: %s", err, hint)
			}
		}
	}
	// An adapter that knows which failures its fix covers must be asked: a core
	// that answered "no terminal" is running, and "start it with hc server
	// start" would send the person to fix something that is already up (D0
	// rule 8). Adapters that do not implement this keep the generic behaviour.
	if ha, ok := a.(interface{ HintApplies(error) bool }); ok && !ha.HintApplies(err) {
		return err
	}
	hint := hintOf(a)
	if hint == "" || strings.Contains(err.Error(), hint) {
		return err
	}
	return fmt.Errorf("%w\nhint: %s", err, hint)
}

func emit(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
