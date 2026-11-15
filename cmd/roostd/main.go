// Command roostd is the roost hub daemon. M0-H exposed a read-only Hermes
// adapter; M1-H added the write side (send); M4-H1 added `serve`, the minimal
// HTTP/SSE face that Web (WASM) and mobile clients need; M5-C1 added the codex
// adapter (rollout JSONL for reading, `codex exec --json` for sending).
//
// M7-H1 replaces the Hermes transport: no child process and no SQLite any more,
// only `hermes serve`'s REST surface and its JSON-RPC WebSocket (docs/M7-H1.md).
//
//	roostd connect    --agent hermes [--hermes-url U] [--hermes-token T]
//	roostd sessions   --agent hermes|codex|herdr --json [--limit N] [--include-background]
//	roostd transcript --agent hermes|codex|herdr|claude --id ID --json [--since-id N] [--limit N] [--expand]
//	roostd search     --agent hermes --q KW --json [--limit N] [--source L]
//	roostd send       --agent hermes|codex --id ID|--new [--cwd DIR] --text T [--json|--stream] [--timeout D]
//	                  [--allow-non-git] [--dry-run]
//	roostd send       --agent herdr --id PANE --text T --probe-workspace WS [--json|--stream]
//	roostd approvals  --hub URL [--token T]
//	roostd approve    --hub URL --id REQ --choice once|session|always|deny
//	roostd approve    --hub URL --id REQ --answer qid=text [--answer …]
//	roostd interrupt  --agent hermes --id SESSION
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
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/claude"
	"github.com/vst93/roost/internal/agent/codex"
	"github.com/vst93/roost/internal/agent/herdr"
	"github.com/vst93/roost/internal/agent/hermes"
	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/hub"
	"github.com/vst93/roost/internal/proto"
)

// version is reported by /healthz and printed in the serve banner.
//
// It is a var, not a const, so a release build can stamp it without editing
// the source: scripts/dist.sh passes -X main.version=<the app's version>. A
// downloaded binary that cannot say which build it is makes every bug report
// start with a round trip.
var version = "0.9.0-m7h1"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "roostd: "+err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("missing subcommand")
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
		fmt.Println("roostd " + version)
		return nil
	case "-h", "--help", "help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("unknown subcommand %q", cmd)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `roostd — roost hub (hermes over its service API | codex | herdr)

  roostd connect    --agent hermes [--hermes-url U] [--hermes-token T] [--json]
  roostd sessions   --agent hermes|codex|herdr|claude --json [--limit N] [--include-background]
  roostd transcript --agent hermes|codex|herdr|claude --id ID --json [--since-id N] [--limit N] [--expand]
  roostd search     --agent hermes --q KW --json [--limit N] [--source L]
  roostd send       --agent hermes|codex --id ID --text T [--json|--stream] [--timeout 300s]
  roostd send       --agent hermes|codex --new [--cwd DIR] --text T [--json|--stream] [--source L]
  roostd send       --agent codex ... [--allow-non-git] [--dry-run]
  roostd send       --agent herdr --id PANE --text T --probe-workspace WS [--json|--stream]
                    [--timeout 300s]
  roostd agents     --hub http://127.0.0.1:7799 [--token T]
  roostd approvals  --hub http://127.0.0.1:7799 [--token T] [--agent NAME]
  roostd approve    --hub http://127.0.0.1:7799 [--agent NAME] --id REQ --choice once|session|always|deny
  roostd approve    --hub http://127.0.0.1:7799 [--agent NAME] --id REQ --answer qid=text [--answer qid2=text2]
  roostd interrupt  --agent hermes --id SESSION [--hermes-url U] [--hermes-token T]
  roostd token      rotate --hub http://127.0.0.1:7799 [--token T]
  roostd version    the build's version (also -X main.version at release time)
  roostd serve      --agent hermes|codex|herdr|claude [--agent …] [--listen 127.0.0.1:7799]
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

There are two different --agent flags: on the commands that read an agent
directly it picks the local adapter (hermes|codex|herdr|claude); on the commands
that talk to a hub (agents|approvals|approve) it picks which of the hub's agents
the command is about — empty means the primary one, and GET /api/v1/agents says
which names exist.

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

codex reads ~/.codex/sessions (rollout JSONL) and drives 'codex exec --json';
herdr is the TUI adapter: panes and status come from herdr's own socket API
(agent.list), transcripts from the pane's own session file (herdr:pi,
herdr:codex), and any other agent falls back to reading the pane's screen (TUI
text, prefixed "[pane] "). When the socket is unavailable — no path, a GUI launch
without the environment, no server — herdr is driven through the CLI instead
('herdr agent list' / 'herdr agent read'); every herdr command prints which
channel it used on stderr. --codex-bin overrides the codex executable (codex
also honors $CODEX_BIN). --id and --new are mutually exclusive, and --cwd only
applies to --new. --json prints one event array; --stream prints JSONL, one
native frame per line. Neither prints the final answer as text. The new session
id is reported on stderr as "session_id: <id> (via <ws|request|frame|stderr>)".

roost never adds an agent flag that relaxes its own safety rules. codex refuses
to run outside a git repository, and that refusal is shown verbatim; --allow-non-git
is the only way to make roost pass codex --skip-git-repo-check, and it is off by
default. --dry-run prints the child command line instead of running it, so what
roost would add to the agent's own command line is visible before it runs.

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

// commonFlags registers the flags every subcommand shares.
type commonFlags struct {
	agent       string
	json        bool
	hermesURL   string
	hermesToken string
}

func (c *commonFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&c.agent, "agent", hermes.AgentName, "agent adapter: hermes|codex|herdr|claude")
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
	default:
		return nil, nil, fmt.Errorf("unknown agent %q (known: %s, %s, %s, %s)", name, hermes.AgentName, codex.AgentName, herdr.AgentName, claude.AgentName)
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

// cmdConnect is the M7-H1 onboarding step: it asks the service three questions
// (is it up, does it want a token, how many sessions does it have) and prints
// the answers. When it cannot reach the service it prints the one command that
// starts it and exits non-zero — roost never silently degrades to reading
// somebody else's database (docs/PRINCIPLES.md rule 9).
func cmdConnect(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	var cf commonFlags
	cf.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if cf.agent != "" && cf.agent != hermes.AgentName {
		return fmt.Errorf("connect: only --agent %s is supported (codex and herdr have no service to connect to)",
			hermes.AgentName)
	}

	cfg, err := cf.hermesConfig()
	if err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	client := hermesapi.NewREST(cfg)
	defer client.Close()
	health, err := client.Health(probeCtx)
	if err != nil {
		return fmt.Errorf("%w\nhint: %s", err, hermesapi.Hint(cfg))
	}

	a, closeFn, err := openAdapter(hermes.AgentName, cfg)
	if err != nil {
		return err
	}
	defer closeFn()
	adapter := a.(*hermes.Adapter)

	// The session count comes from the same list the sidebar uses, so "connected"
	// means "the thing roost will actually render works", not just "the port is
	// open".
	sessions, listErr := adapter.List(probeCtx, agent.ListOptions{})
	total, countErr := adapter.Count(probeCtx, false)
	if countErr != nil {
		total = len(sessions)
	}

	// A token that is not accepted is a different failure from a service that is
	// down: say which one it is. Both sub-cases of 401 (an interactive-login
	// instance with no token to send, and a wrong token) come from the service's
	// own public facts — see internal/hermes/authmode.go.
	if listErr != nil {
		if hermesapi.IsUnauthorized(listErr) {
			if hint := adapter.AuthHint(listErr); hint != "" {
				return fmt.Errorf("%w\nhint: %s", listErr, hint)
			}
		}
		return fmt.Errorf("%w\nhint: %s", listErr, hermesapi.Hint(cfg))
	}

	if cf.json {
		return emit(struct {
			OK           bool   `json:"ok"`
			URL          string `json:"url"`
			URLSource    string `json:"url_source"`
			TokenSource  string `json:"token_source"`
			Version      string `json:"version"`
			AuthRequired bool   `json:"auth_required"`
			Sessions     int    `json:"sessions"`
			Listed       int    `json:"listed"`
		}{
			OK:           health.OK,
			URL:          cfg.URL,
			URLSource:    cfg.URLSource,
			TokenSource:  cfg.TokenSource,
			Version:      health.Version,
			AuthRequired: health.AuthRequired,
			Sessions:     total,
			Listed:       len(sessions),
		})
	}

	fmt.Printf("hermes:  %s (%s)\n", cfg.URL, cfg.URLSource)
	fmt.Printf("ok:      %v\n", health.OK)
	if health.Version != "" {
		fmt.Printf("version: %s\n", health.Version)
	}
	fmt.Printf("auth:    %v (token from %s)\n", health.AuthRequired, cfg.TokenSource)
	fmt.Printf("sessions: %d (foreground; %d in this page)\n", total, len(sessions))
	if warn := hermesapi.SettingsPermWarning(cfg.SettingsPath); warn != "" {
		fmt.Fprintf(os.Stderr, "warning: %s\n", warn)
	}
	return nil
}

func cmdSessions(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	var (
		cf         commonFlags
		limit      int
		background bool
	)
	cf.register(fs)
	fs.IntVar(&limit, "limit", 0, "maximum sessions (0 = all)")
	fs.BoolVar(&background, "include-background", false, "also list cron/subagent sessions")
	if err := fs.Parse(args); err != nil {
		return err
	}
	a, closeFn, err := openFor(cf)
	if err != nil {
		return err
	}
	defer closeFn()

	sessions, err := a.List(ctx, agent.ListOptions{Limit: limit, IncludeBackground: background})
	reportChannel(a)
	if err != nil {
		return withHint(a, err)
	}
	// Adapters always return a non-nil slice, so this encodes as [] not null.
	return emit(sessions)
}

// reportChannel says, on stderr, which transport answered. The JSON on stdout
// stays exactly the adapter's data; D0 rule 8 wants the channel visible, and
// stderr is where a diagnostic belongs.
func reportChannel(a agent.Adapter) {
	if h, ok := a.(*hermes.Adapter); ok {
		// M7-H1: the Hermes channel is a service, not a file. Saying which one
		// is the whole point of D0 rule 8 ("which channel am I on?").
		fmt.Fprintf(os.Stderr, "hermes: channel service %s\n", h.Endpoint())
		return
	}
	h, ok := a.(*herdr.Adapter)
	if !ok {
		return
	}
	// "unresolved" means the call refused before it touched any transport, so
	// there is no channel to report (the error already says why).
	if ch := h.Channel(); ch != "unresolved" {
		fmt.Fprintf(os.Stderr, "herdr: channel %s\n", ch)
	}
}

func cmdTranscript(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("transcript", flag.ContinueOnError)
	var (
		cf      commonFlags
		id      string
		sinceID int64
		limit   int
		expand  bool
	)
	cf.register(fs)
	fs.StringVar(&id, "id", "", "session id (required)")
	fs.Int64Var(&sinceID, "since-id", 0, "resume after this messages.id cursor")
	fs.IntVar(&limit, "limit", 0, "maximum message rows (0 = all)")
	fs.BoolVar(&expand, "expand", false, "return full tool bodies instead of the display prefix")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if id == "" {
		return errors.New("transcript: --id is required")
	}
	a, closeFn, err := openFor(cf)
	if err != nil {
		return err
	}
	defer closeFn()

	events, _, err := a.Transcript(ctx, id, agent.Cursor{SinceID: sinceID, Expand: expand}, limit)
	reportChannel(a)
	if err != nil {
		return withHint(a, err)
	}
	return emit(events)
}

func cmdSearch(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	var (
		cf     commonFlags
		query  string
		limit  int
		source string
	)
	cf.register(fs)
	fs.StringVar(&query, "q", "", "search keyword (required)")
	fs.IntVar(&limit, "limit", hermes.DefaultSearchLimit, "maximum hits")
	fs.StringVar(&source, "source", "", "keep only hits from this session source (e.g. cli, feishu)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if query == "" {
		return errors.New("search: --q is required")
	}
	a, closeFn, err := openFor(cf)
	if err != nil {
		return err
	}
	defer closeFn()
	if a.Capabilities()&agent.CapSearch == 0 {
		return fmt.Errorf("search: agent %q does not support search", a.Name())
	}

	hits, err := a.Search(ctx, query, agent.SearchOptions{Limit: limit, Source: source})
	if err != nil {
		return withHint(a, err)
	}
	return emit(hits)
}

// cmdSend is the write side: one headless turn, either resumed (--id) or new
// (--new). It never touches the user's interactive sessions unless they pass
// that session's id, and it always runs a bounded child process.
func cmdSend(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	var (
		cf       commonFlags
		id       string
		text     string
		cwd      string
		source   string
		newSess  bool
		stream   bool
		timeout  time.Duration
		allowGit bool
		dryRun   bool
		probeWS  string
		codexEx  string
	)
	cf.register(fs)
	fs.StringVar(&id, "id", "", "session id to send to (mutually exclusive with --new)")
	fs.BoolVar(&newSess, "new", false, "start a new session instead of resuming one")
	fs.StringVar(&cwd, "cwd", "", "working directory for --new")
	fs.StringVar(&text, "text", "", "message text (required)")
	fs.StringVar(&source, "source", hermes.DefaultSource, "session source label for --new (roost falls back if the gateway refuses it)")
	fs.BoolVar(&stream, "stream", false, "emit JSONL: one event per native frame, as it arrives")
	fs.DurationVar(&timeout, "timeout", hermes.DefaultTimeout, "hard limit for the whole turn; the process group is killed on expiry")
	fs.BoolVar(&allowGit, "allow-non-git", false, "pass codex --skip-git-repo-check (off by default: roost never relaxes an agent's own safety check)")
	fs.BoolVar(&dryRun, "dry-run", false, "print the child command line instead of running it")
	fs.StringVar(&probeWS, "probe-workspace", "", "herdr only: the workspace id whose panes roost may type into (required for --agent herdr)")
	fs.StringVar(&codexEx, "codex-bin", "", "codex executable (default: $CODEX_BIN, then codex on PATH)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// The flag-level check duplicates the adapter's own validation on purpose:
	// the CLI should fail before opening a database, and the adapter must still
	// refuse an ambiguous request when called as a library.
	switch {
	case newSess && id != "":
		return errors.New("send: --id and --new are mutually exclusive")
	case !newSess && id == "":
		return errors.New("send: one of --id or --new is required")
	case !newSess && cwd != "":
		return errors.New("send: --cwd only applies to --new")
	case text == "":
		return errors.New("send: --text is required")
	}
	// herdr types into a live pane, so the workspace that may be typed into has
	// to be named before anything is opened. Refusing here (not in the adapter)
	// means a mistaken invocation runs no herdr command at all.
	if cf.agent == herdr.AgentName && strings.TrimSpace(probeWS) == "" {
		return errors.New("send: --agent herdr requires --probe-workspace <workspace_id>: " +
			"roost only types into a pane inside a workspace created for a test, and a pane in the " +
			"workspace you are working in is never a target (docs/PRINCIPLES.md rule 6)")
	}

	a, closeFn, err := openFor(cf)
	if err != nil {
		return err
	}
	defer closeFn()
	// Gate on the capability, not on the adapter type: an adapter that does not
	// declare send must fail here, before it runs anything. For herdr that is
	// the whole point — writing to a pane would type into the user's live TUI.
	if a.Capabilities()&agent.CapSend == 0 {
		return fmt.Errorf("send: agent %q does not support send (capabilities: %s)", a.Name(), a.Capabilities())
	}
	if h, ok := a.(*herdr.Adapter); ok {
		h.ProbeWorkspace = probeWS
	}
	if c, ok := a.(*codex.Adapter); ok && codexEx != "" {
		c.BinPath = codexEx
	}

	req := agent.SendRequest{
		SessionID:   id,
		New:         newSess,
		Cwd:         cwd,
		Text:        text,
		Source:      source,
		Timeout:     timeout,
		AllowNonGit: allowGit,
	}
	if dryRun {
		// Nothing runs: the point is to see what roost would add to the agent's
		// own command line (D0 rule 4).
		argv, ok := commandLine(a, req)
		if !ok {
			return fmt.Errorf("send: --dry-run: agent %q does not expose a command line", a.Name())
		}
		fmt.Println(strings.Join(argv, " "))
		return nil
	}
	if stream {
		req.OnEvent = func(ev proto.SendEvent) error {
			enc := json.NewEncoder(os.Stdout)
			enc.SetEscapeHTML(false)
			return enc.Encode(ev)
		}
	}

	res, err := a.Send(ctx, req)
	reportChannel(a)
	if res != nil && res.SessionID != "" {
		fmt.Fprintf(os.Stderr, "session_id: %s (via %s)\n", res.SessionID, res.SessionFrom)
	}
	if err != nil {
		return withHint(a, err)
	}
	switch {
	case stream:
		// frames already went out one per line
	case cf.json:
		if err := emit(res.Events); err != nil {
			return err
		}
	default:
		fmt.Println(res.Text)
	}
	return nil
}

// dryRunner is an adapter that can say what child command line a request would
// run, without running it (send --dry-run).
type dryRunner interface {
	Command(agent.SendRequest) []string
}

// commandLine is the argv a request would run, when the adapter can say.
func commandLine(a agent.Adapter, req agent.SendRequest) ([]string, bool) {
	r, ok := a.(dryRunner)
	if !ok {
		return nil, false
	}
	return r.Command(req), true
}

// --- serve: the HTTP/SSE hub ---------------------------------------------

// cmdServe starts the hub. Everything security-relevant is a flag default, not
// a hope: loopback bind, token required, CORS off.
// cmdApprovals lists what the agent is blocked on. It talks to a *hub*, not to
// an agent directly: a pending approval lives in the process that holds the
// WebSocket, so a fresh `roostd approve` process can never see one — its own
// pending map is empty by construction. Explaining that beats a silent "[]".
func cmdApprovals(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("approvals", flag.ContinueOnError)
	var (
		hubURL    string
		token     string
		agentName string
	)
	fs.StringVar(&hubURL, "hub", "", "hub base URL, e.g. http://127.0.0.1:7799 (required)")
	fs.StringVar(&token, "token", "", "hub bearer token (default: $ROOST_HUB_TOKEN)")
	fs.StringVar(&agentName, "agent", "", "which agent the hub serves (default: its primary; see `roostd agents`)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if hubURL == "" {
		return errors.New("approvals: --hub is required: the pending request lives in the hub that holds the agent connection (start `roostd serve`, then `roostd approvals --hub http://127.0.0.1:7799`)")
	}
	prefix, err := hubPrefix(agentName, "approvals")
	if err != nil {
		return err
	}
	body, err := hubCall(ctx, hubURL, hubToken(token), http.MethodGet, prefix+"/approvals", nil)
	if err != nil {
		return err
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("approvals: hub returned non-JSON: %w", err)
	}
	return emit(v)
}

// cmdApprove answers one pending request through the hub: --choice for an
// approval (one of the choices `roostd approvals` listed) or --answer qid=text
// for a clarify. Both at once is refused, because the two payloads are not
// interchangeable.
func cmdApprove(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("approve", flag.ContinueOnError)
	var (
		hubURL    string
		token     string
		agentName string
		id        string
		choice    string
		answer    stringList
	)
	fs.StringVar(&hubURL, "hub", "", "hub base URL, e.g. http://127.0.0.1:7799 (required)")
	fs.StringVar(&token, "token", "", "hub bearer token (default: $ROOST_HUB_TOKEN)")
	fs.StringVar(&agentName, "agent", "", "which agent the hub serves (default: its primary; see `roostd agents`)")
	fs.StringVar(&id, "id", "", "request id from `roostd approvals` (required)")
	fs.StringVar(&choice, "choice", "", "approval choice, e.g. once|session|always|deny")
	fs.Var(&answer, "answer", "clarify answer as qid=text, repeatable")
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch {
	case hubURL == "":
		return errors.New("approve: --hub is required: only the hub holding the agent connection can answer a pending request")
	case id == "":
		return errors.New("approve: --id is required")
	case choice == "" && len(answer) == 0:
		return errors.New("approve: --choice (approval) or --answer (clarify) is required")
	case choice != "" && len(answer) > 0:
		return errors.New("approve: --choice and --answer are mutually exclusive")
	}
	payload := map[string]any{}
	if choice != "" {
		payload["choice"] = choice
	} else {
		answers := make(map[string]string, len(answer))
		for _, kv := range answer {
			k, v, ok := strings.Cut(kv, "=")
			if !ok || k == "" {
				return fmt.Errorf("approve: --answer %q is not qid=text", kv)
			}
			answers[k] = v
		}
		payload["answers"] = answers
	}
	prefix, err := hubPrefix(agentName, "approve")
	if err != nil {
		return err
	}
	body, err := hubCall(ctx, hubURL, hubToken(token), http.MethodPost, prefix+"/approvals/"+url.PathEscape(id), payload)
	if err != nil {
		return err
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("approve: hub returned non-JSON: %w", err)
	}
	return emit(v)
}

// hubPrefix is the /api/v1 root of the agent a hub command is about: the bare
// paths for the hub's primary agent, /api/v1/agents/{name} for a mounted one.
//
// Before this, every hub command hard-coded /api/v1/*, so a hub started with
// `--agent codex --agent hermes` was half-reachable from the CLI: the app could
// switch agents (M20-H11), the CLI could not, and nothing listed the names to
// switch to (M19-H10's GET /api/v1/agents had no client). The name is validated
// here with the hub's own rule (hub.AgentNameOK) instead of being escaped, so a
// typo is a sentence from the CLI and not a 404 from the hub.
func hubPrefix(agentName, cmd string) (string, error) {
	if agentName == "" {
		return "/api/v1", nil
	}
	if !hub.AgentNameOK(agentName) {
		return "", fmt.Errorf("%s: --agent %q is not a name a hub can serve (lower case letters, digits, '-' and '_', 1-32 chars, not starting with '-' or '_', and not \"agents\")", cmd, agentName)
	}
	return "/api/v1/agents/" + agentName, nil
}

// cmdAgents asks a hub which adapters it serves and what each can do. It is the
// other half of --agent: without it a person has to remember (or re-read) the
// `roostd serve` command line to know the names, and the mounted capability
// flags (send/watch/approvals/interrupt/search) are the difference between a
// command that works and a 501.
func cmdAgents(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("agents", flag.ContinueOnError)
	var (
		hubURL string
		token  string
	)
	fs.StringVar(&hubURL, "hub", "", "hub base URL, e.g. http://127.0.0.1:7799 (required)")
	fs.StringVar(&token, "token", "", "hub bearer token (default: $ROOST_HUB_TOKEN)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if hubURL == "" {
		return errors.New("agents: --hub is required: the list lives in the running hub (start `roostd serve`, then `roostd agents --hub http://127.0.0.1:7799`)")
	}
	body, err := hubCall(ctx, hubURL, hubToken(token), http.MethodGet, "/api/v1/agents", nil)
	if err != nil {
		return err
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("agents: hub returned non-JSON: %w", err)
	}
	return emit(v)
}

// cmdToken is the operator's side of token rotation (M15-H6): a hub that has
// been up for weeks should not have to be restarted to replace a leaked token,
// and the CLI should not have to read the token file to do it.
func cmdToken(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("token: missing action (supported: rotate)")
	}
	switch args[0] {
	case "rotate":
		return cmdTokenRotate(ctx, args[1:])
	default:
		return fmt.Errorf("token: unknown action %q (supported: rotate)", args[0])
	}
}

// cmdTokenRotate asks a running hub for a new bearer token and prints it. The
// new token is printed as JSON (jq -r .token) and the grace window as a note on
// stderr, so a scripted rotate does not have to parse prose.
func cmdTokenRotate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("token rotate", flag.ContinueOnError)
	var (
		hubURL string
		token  string
	)
	fs.StringVar(&hubURL, "hub", "", "hub base URL, e.g. http://127.0.0.1:7799 (required)")
	fs.StringVar(&token, "token", "", "current hub bearer token (default: $ROOST_HUB_TOKEN)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if hubURL == "" {
		return errors.New("token rotate: --hub is required: only the running hub can mint its successor")
	}
	body, err := hubCall(ctx, hubURL, hubToken(token), http.MethodPost, "/api/v1/token/rotate", nil)
	if err != nil {
		return err
	}
	var v struct {
		Token              string `json:"token"`
		PreviousValidUntil string `json:"previous_valid_until"`
		GraceSeconds       int    `json:"grace_seconds"`
		Persisted          bool   `json:"persisted"`
		Note               string `json:"note"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("token rotate: hub returned non-JSON: %w", err)
	}
	if v.Token == "" {
		return errors.New("token rotate: hub returned an empty token")
	}
	if err := emit(v); err != nil {
		return err
	}
	if v.Note != "" {
		fmt.Fprintln(os.Stderr, "note: "+v.Note)
	}
	if v.PreviousValidUntil != "" {
		fmt.Fprintf(os.Stderr, "the previous token works until %s; update every client (app: Settings \u2192 Hub) before then\n", v.PreviousValidUntil)
	}
	return nil
}

// hubToken is the bearer token for hub calls: the flag wins, then
// $ROOST_HUB_TOKEN. It is read from the environment rather than a roost config
// file because a token in ~/.config/roost is one more secret on disk.
func hubToken(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	return os.Getenv("ROOST_HUB_TOKEN")
}

// hubCall performs one authenticated JSON request against a hub and returns the
// body. A hub error is returned with its code/message/hint intact: the point of
// the hub envelope is that a client does not have to invent prose for a 503.
func hubCall(ctx context.Context, base, token, method, path string, in any) ([]byte, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, fmt.Errorf("hub: bad --hub URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("hub: --hub must be http(s), got %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("hub: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var env struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Hint    string `json:"hint"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &env) == nil && env.Error.Message != "" {
			if env.Error.Hint != "" {
				return nil, fmt.Errorf("hub %s: %s\nhint: %s", env.Error.Code, env.Error.Message, env.Error.Hint)
			}
			return nil, fmt.Errorf("hub %s: %s", env.Error.Code, env.Error.Message)
		}
		return nil, fmt.Errorf("hub: %s on %s", resp.Status, u.Path)
	}
	return data, nil
}

// cmdInterrupt stops the turn a session is running. It sends no text: the whole
// point is that the agent stops, and the transcript keeps what it already did.
func cmdInterrupt(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("interrupt", flag.ContinueOnError)
	var (
		cf commonFlags
		id string
	)
	cf.register(fs)
	fs.StringVar(&id, "id", "", "session id whose turn should stop (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if id == "" {
		return errors.New("interrupt: --id is required")
	}
	a, closeFn, err := openFor(cf)
	if err != nil {
		return err
	}
	defer closeFn()
	reportChannel(a)
	intr, ok := a.(agent.Interrupter)
	if !ok {
		return fmt.Errorf("agent %s cannot interrupt a turn", a.Name())
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := intr.Interrupt(ctx, id); err != nil {
		return withHint(a, err)
	}
	return emit(map[string]any{"ok": true, "session_id": id})
}
func cmdServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var (
		listen      string
		allowRemote bool
		origins     stringList
		tokenFlag   string
		tokenFile   string
		hermesURL   string
		hermesToken string
		agentList   multiAgent
		sendTimeout time.Duration
		heartbeat   time.Duration
		rotateGrace time.Duration
	)
	fs.StringVar(&listen, "listen", "127.0.0.1:7799", "TCP address to bind (loopback only unless --allow-non-loopback)")
	fs.BoolVar(&allowRemote, "allow-non-loopback", false, "allow binding a non-loopback address (the bearer token is then the only protection)")
	fs.Var(&origins, "allow-origin", "allow this CORS origin, repeatable, canonicalised and validated at start-up (default: CORS off)")
	fs.StringVar(&tokenFlag, "token", "", "bearer token (default: --token-file, then $ROOST_TOKEN, then ~/.config/roost/token)")
	fs.StringVar(&tokenFile, "token-file", "", "read the bearer token from this file")
	fs.StringVar(&hermesURL, "hermes-url", "", "Hermes service base URL (default $ROOST_HERMES_URL, then ~/.config/roost/settings.json, then http://127.0.0.1:9119)")
	fs.StringVar(&hermesToken, "hermes-token", "", "Hermes dashboard session token (default $ROOST_HERMES_TOKEN, then ~/.config/roost/settings.json)")
	fs.Var(&agentList, "agent", "agents to serve, repeatable or comma separated: hermes|codex|herdr|claude (the first one is the primary: it answers the bare /api/v1/* paths)")
	fs.DurationVar(&sendTimeout, "send-timeout", hub.DefaultSendTimeout, "default bound for one synchronous send")
	fs.DurationVar(&heartbeat, "heartbeat", hub.DefaultHeartbeat, "SSE heartbeat interval")
	fs.DurationVar(&rotateGrace, "rotate-grace", hub.DefaultRotateGrace, "how long the replaced token keeps working after a rotation (0 = no grace)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("serve: unexpected arguments %q", fs.Args())
	}

	// Refuse a remote bind before opening anything: a hub on 0.0.0.0 is a
	// remote-control port, and D6 says that must be a deliberate act.
	if err := checkListen(listen, allowRemote); err != nil {
		return err
	}
	// The hub reads a negative TokenGrace as "no grace window"; a flag value of
	// 0 from the operator means exactly that, while an omitted flag was already
	// filled in with the default by flag.DurationVar.
	rotateOff := rotateGrace == 0
	if rotateGrace < 0 {
		return fmt.Errorf("serve: --rotate-grace cannot be negative (0 disables the grace window)")
	}
	if rotateOff {
		rotateGrace = -1
	}

	tok, err := hub.ResolveToken(tokenFlag, tokenFile)
	if err != nil {
		return err
	}

	// M19-H10: --agent is repeatable. The first name is the primary agent (the
	// bare /api/v1/* paths keep answering with it, so one-agent hubs and every
	// existing client are unchanged); the rest are mounted at
	// /api/v1/agents/{name}/… and listed by GET /api/v1/agents.
	names := agentList
	if len(names) == 0 {
		names = multiAgent{hermes.AgentName}
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if seen[name] {
			return fmt.Errorf("serve: --agent %s given twice", name)
		}
		seen[name] = true
	}

	// Hermes is the only adapter with an endpoint to resolve; resolving it once
	// means `--agent hermes --agent herdr` reads the settings file once.
	hcfg := hermesapi.Config{}
	if seen[hermes.AgentName] {
		cfg, err := hermesapi.LoadConfig(hermesURL, hermesToken)
		if err != nil {
			return err
		}
		hcfg = cfg
	}

	opened := make([]servedAgent, 0, len(names))
	var closers []func() error
	defer func() {
		for i := len(closers) - 1; i >= 0; i-- {
			_ = closers[i]()
		}
	}()
	for _, name := range names {
		a, closeFn, err := openAdapter(name, hcfg)
		if err != nil {
			return err
		}
		closers = append(closers, closeFn)
		opened = append(opened, servedAgent{name: name, a: a})
	}

	// Any agent.Adapter can be served: the hub talks to the three interfaces,
	// not to a concrete adapter, so adding codex did not change the endpoints.
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()

	var (
		mounted  = make(map[string]hub.Backend, len(opened)-1)
		eventsLn []string
	)
	hb, line := servedBackend(watchCtx, opened[0].a)
	eventsLn = append(eventsLn, opened[0].name+": "+line)
	for _, o := range opened[1:] {
		b, l := servedBackend(watchCtx, o.a)
		mounted[o.name] = b
		eventsLn = append(eventsLn, o.name+": "+l)
	}
	eventsLine := strings.Join(eventsLn, " · ")

	handler, err := hub.New(hb, hub.Options{
		PrimaryName:    opened[0].name,
		Agents:         mounted,
		Token:          tok.Value,
		AllowedOrigins: origins,
		Version:        version,
		SendTimeout:    sendTimeout,
		Heartbeat:      heartbeat,
		TokenGrace:     rotateGrace,
		PersistToken:   rotatePersister(tok),
		Logf: func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "rotate:  "+format+"\n", args...)
		},
	})
	if err != nil {
		return err
	}

	graceLabel := rotateGrace.String()
	if rotateOff {
		graceLabel = "none (--rotate-grace 0)"
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}

	fmt.Fprintf(os.Stderr, "roostd serve %s\n", version)
	fmt.Fprintf(os.Stderr, "listen:  http://%s\n", ln.Addr())
	// Only the source is printed. A token in a terminal scrollback or a log
	// file is a leaked token.
	fmt.Fprintf(os.Stderr, "token:   %s\n", tok.Source)
	if tok.Path != "" {
		if warn := hub.PermWarning(tok.Path); warn != "" {
			fmt.Fprintln(os.Stderr, "warning: "+warn)
		}
	}
	// A rotation is only worth having if it survives a restart, so say up
	// front whether this hub can persist one. Nothing is written here.
	if tok.Path != "" {
		fmt.Fprintf(os.Stderr, "rotate:  POST /api/v1/token/rotate (writes %s; previous token valid %s)\n", tok.Path, graceLabel)
	} else {
		fmt.Fprintf(os.Stderr, "rotate:  POST /api/v1/token/rotate (in-memory only: no token file to write)\n")
	}
	var apprOn, apprOff []string
	for _, o := range opened {
		if _, ok := o.a.(agent.Approver); ok {
			apprOn = append(apprOn, o.name)
		} else {
			apprOff = append(apprOff, o.name)
		}
	}
	caps := make([]string, 0, len(opened))
	for _, o := range opened {
		caps = append(caps, fmt.Sprintf("%s (%s)", o.name, o.a.Capabilities()))
	}
	fmt.Fprintf(os.Stderr, "agent:   %s\n", strings.Join(caps, ", "))
	fmt.Fprintf(os.Stderr, "events:  %s\n", eventsLine)
	if len(apprOn) > 0 {
		fmt.Fprintf(os.Stderr, "approvals: on for %s (/api/v1/approvals; POST answers, nothing is approved by roost)\n", strings.Join(apprOn, ", "))
	}
	if len(apprOff) > 0 {
		fmt.Fprintf(os.Stderr, "approvals: unsupported by %s (/api/v1/approvals answers 501)\n", strings.Join(apprOff, ", "))
	}
	// The primary keeps the bare paths; every other agent is reached by name.
	for _, o := range opened[1:] {
		fmt.Fprintf(os.Stderr, "mounted: %s at /api/v1/agents/%s/… (GET /api/v1/agents lists every agent)\n", o.name, o.name)
	}
	for _, o := range opened {
		h, ok := o.a.(*hermes.Adapter)
		if !ok {
			continue
		}
		cfg := h.Config()
		fmt.Fprintf(os.Stderr, "hermes:  %s (%s)\n", cfg.URL, cfg.URLSource)
		if cfg.TokenSource == "none" {
			// No token is a working configuration only on a service started
			// without one; say so instead of letting the first 401 explain it.
			fmt.Fprintln(os.Stderr, "warning: no Hermes token configured; if the service requires one, "+
				"set --hermes-token / $ROOST_HERMES_TOKEN / ~/.config/roost/settings.json")
		}
		if warn := hermesapi.SettingsPermWarning(cfg.SettingsPath); warn != "" {
			fmt.Fprintln(os.Stderr, "warning: "+warn)
		}
		// A hub must start even when the service is down (the UI then shows the
		// 503 and its hint), but the operator should not have to guess.
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		health, herr := h.Health(probeCtx)
		cancel()
		switch {
		case herr != nil:
			fmt.Fprintf(os.Stderr, "service: unreachable (%v)\n", herr)
			fmt.Fprintf(os.Stderr, "hint:    %s\n", h.Hint())
		case health.OK:
			fmt.Fprintf(os.Stderr, "service: ok (version %s, auth_required %v)\n", health.Version, health.AuthRequired)
		default:
			fmt.Fprintln(os.Stderr, "service: answered /api/health with ok=false")
		}
	}
	for _, o := range opened {
		if h, ok := o.a.(*herdr.Adapter); ok {
			// Discovery only: no request is made here, and the answer is the same
			// string a call would report afterwards.
			fmt.Fprintf(os.Stderr, "channel: %s\n", h.Transport(ctx))
		}
	}
	for _, o := range opened {
		if p, ok := o.a.(interface{ Path() string }); ok {
			fmt.Fprintf(os.Stderr, "source:  %s (read-only)\n", p.Path())
		}
	}
	if len(origins) == 0 {
		fmt.Fprintln(os.Stderr, "cors:    off (no --allow-origin)")
	} else {
		fmt.Fprintf(os.Stderr, "cors:    %s\n", strings.Join(origins, ", "))
	}
	if !isLoopbackHost(listen) {
		fmt.Fprintln(os.Stderr, "WARNING: bound to a non-loopback address (--allow-non-loopback).")
		fmt.Fprintln(os.Stderr, "WARNING: traffic is plain HTTP and the bearer token is the only protection; use an SSH tunnel or Tailscale instead.")
	}

	// Every request context derives from baseCtx, so shutdown can end the live
	// SSE streams instead of waiting for them: Shutdown alone does not cancel a
	// request, and an attached curl -N would hold the process for the whole
	// shutdown grace period (docs/PRINCIPLES.md rule 7: clean exit).
	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve: %w", err)
	case <-sigCtx.Done():
		fmt.Fprintln(os.Stderr, "roostd serve: shutting down")
		// End the SSE streams (and their subscriptions) first; then Shutdown
		// only has to wait for ordinary requests.
		cancelBase()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("serve: shutdown: %w", err)
		}
		return nil
	}
}

// hubBackend adapts the Hermes adapter to the hub's three interfaces, and is
// the only place that translates Hermes' error vocabulary into the hub's
// status-code sentinels. The hub package stays free of Hermes types; this is
// the assembly point main.go is allowed to be.
// servedAgent is one adapter opened for `serve`, paired with the name the
// operator used: that name is what appears in the URL and in the banner.
type servedAgent struct {
	name string
	a    agent.Adapter
}

// servedBackend wires one adapter into the hub surface and reports what the
// push feed actually did.
//
// M6-H3: --agent herdr turns the push feed on by itself; there is no flag for
// it, because a subscription is read-only and the whole point is that a client
// does not have to poll. The subscription is started here, before the banner, so
// the banner reports what herdr acknowledged rather than what roost intends.
func servedBackend(watchCtx context.Context, a agent.Adapter) (hub.Backend, string) {
	backend := hubBackend{a: a}
	hb := hub.Backend{Sessions: backend, Transcript: backend, Sender: backend}

	eventsLine := "off (this adapter has no push feed)"
	if h, ok := a.(*herdr.Adapter); ok {
		n, werr := h.StartWatch(watchCtx)
		if werr != nil {
			eventsLine = "unavailable (" + werr.Error() + ")"
		} else {
			hb.Watch = backend
			eventsLine = fmt.Sprintf("subscribed (%d methods)", n)
		}
	}
	// M7-H2: approvals and interrupts are the two writes that only exist at
	// runtime. Capability is advertised, but the wiring is a type assertion: an
	// adapter that cannot do it leaves the field nil and the hub answers 501.
	if appr, ok := a.(agent.Approver); ok {
		hb.Approvals = appr
	}
	if intr, ok := a.(agent.Interrupter); ok {
		hb.Interrupter = intr
	}
	// M22-S1: search is gated on the capability bit, not on the method existing.
	// Every adapter has Search on its Adapter interface (the CLI's `search` calls
	// it), but codex and claude answer with "not supported" — a hub that wired
	// them in would turn that refusal into a 502 and a retry loop instead of the
	// 501 that says "this agent cannot do it".
	if a.Capabilities()&agent.CapSearch != 0 {
		hb.Searcher = a
	}
	if a.Capabilities()&agent.CapWatch != 0 {
		if _, ok := a.(*herdr.Adapter); !ok {
			// M7-H1: the Hermes adapter watches the gateway's JSON-RPC event
			// stream. The subscription itself starts on the first SSE client, so
			// a hub with no viewer opens no socket.
			hb.Watch = backend
			eventsLine = "on demand (json-rpc /api/ws; subscribes when a client attaches)"
		}
	}
	// M30-H13: a refused credential is explained in the backend's own words, so
	// a browser (which can only reach the agent through this hub) reads the same
	// instruction a person at a terminal gets from `roostd connect`.
	if h, ok := a.(hub.AuthHinter); ok {
		hb.AuthHinter = h
	}
	return hb, eventsLine
}

// multiAgent collects --agent values: "serve --agent hermes --agent herdr" and
// "serve --agent hermes,herdr" mean the same thing. Order matters, because the
// first name is the primary agent.
type multiAgent []string

func (m *multiAgent) String() string { return strings.Join(*m, ",") }

func (m *multiAgent) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return errors.New("agent must not be empty")
		}
		*m = append(*m, part)
	}
	return nil
}

type hubBackend struct{ a agent.Adapter }

func (b hubBackend) List(ctx context.Context, opt agent.ListOptions) ([]proto.Session, error) {
	sessions, err := b.a.List(ctx, opt)
	return sessions, classifyUpstream(b.a, err)
}

func (b hubBackend) Transcript(ctx context.Context, id string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	events, next, err := b.a.Transcript(ctx, id, cur, limit)
	return events, next, classifyUpstream(b.a, err)
}

func (b hubBackend) Send(ctx context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	res, err := b.a.Send(ctx, req)
	return res, classifyUpstream(b.a, err)
}

// Watch is the push feed (M6-H3). Only an adapter that declares CapWatch is
// handed to the hub as a Watcher, so this method is never called for one that
// cannot push; the type assertion keeps the hub package free of adapter types.
func (b hubBackend) Watch(ctx context.Context) (<-chan proto.Event, error) {
	w, ok := b.a.(interface {
		Watch(context.Context) (<-chan proto.Event, error)
	})
	if !ok {
		return nil, fmt.Errorf("hub: agent %q has no push feed", b.a.Name())
	}
	return w.Watch(ctx)
}

// classifyUpstream maps adapter errors onto hub sentinels so the HTTP layer can
// answer 404/400/503/504 instead of a blanket 502.
func classifyUpstream(a agent.Adapter, err error) error {
	if err == nil {
		return nil
	}
	var turnTimeout *hermes.TimeoutError
	if errors.As(err, &turnTimeout) {
		return fmt.Errorf("%w: %v", hub.ErrTimeout, err)
	}
	if hermesapi.IsUnreachable(err) {
		// 503 + hint: the service is not running, and the client gets the one
		// line that starts it instead of a bare "502".
		return &hub.UnavailableError{Err: err, Hint: hintOf(a)}
	}
	var execErr *codex.ExecError
	if errors.As(err, &execErr) && execErr.TimedOut {
		return fmt.Errorf("%w: %v", hub.ErrTimeout, err)
	}
	if strings.Contains(err.Error(), "unknown session") {
		return fmt.Errorf("%w: %v", hub.ErrNotFound, err)
	}
	return err
}

// rotatePersister is the hub's persistence hook for a rotated token (M15-H6).
//
// nil when the token did not come from a file (--token or $ROOST_TOKEN): there
// is then nothing to overwrite, and inventing a ~/.config/roost/token behind the
// operator's back would silently change which credential the next start uses.
// The hub reports persisted=false in that case instead of pretending.
//
// D0: the only file written is the one this hub was already reading, inside
// roost's own config dir.
func rotatePersister(tok hub.Token) func(string) error {
	if tok.Path == "" {
		return nil
	}
	path := tok.Path
	return func(value string) error { return hub.WriteTokenFile(path, value) }
}

// checkListen enforces the loopback default (PLAN.md D6).
func checkListen(addr string, allowNonLoopback bool) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("--listen %q: %w", addr, err)
	}
	if port == "" {
		return fmt.Errorf("--listen %q: missing port", addr)
	}
	if host == "" {
		// ":7799" is every interface, i.e. exactly what the default forbids.
		if !allowNonLoopback {
			return fmt.Errorf("--listen %q binds every interface; refusing without --allow-non-loopback", addr)
		}
		return nil
	}
	if isLoopbackHost(addr) {
		return nil
	}
	if allowNonLoopback {
		return nil
	}
	return fmt.Errorf("--listen %q is not a loopback address; refusing to expose a remote-control port. "+
		"Pass --allow-non-loopback to override (the bearer token is then the only protection, over plain HTTP)", addr)
}

func isLoopbackHost(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// stringList collects a repeatable flag.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return errors.New("origin must not be empty")
	}
	*s = append(*s, v)
	return nil
}
