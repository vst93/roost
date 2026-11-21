package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/herdr"
	coreagent "github.com/vst93/roost/internal/agent/herdrcore"
	"github.com/vst93/roost/internal/agent/hermes"
	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/proto"
)

// cmdConnect is the M7-H1 onboarding step: it asks the service three questions
// (is it up, does it want a token, how many sessions does it have) and prints
// the answers. When it cannot reach the service it prints the one command that
// starts it and exits non-zero — roost never silently degrades to reading
// somebody else's database (docs/PRINCIPLES.md rule 9).
func cmdConnect(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	var cf commonFlags
	cf.register(fs)
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	if cf.agent != "" && cf.agent != hermes.AgentName && cf.agent != coreagent.AgentName && cf.agent != coreagent.AliasName {
		return fmt.Errorf("connect: --agent %s or %s is supported (codex and the herdr TUI have no service to connect to)",
			hermes.AgentName, coreagent.AgentName)
	}
	if cf.agent == coreagent.AgentName || cf.agent == coreagent.AliasName {
		return connectCore(ctx, cf)
	}

	cfg, err := cf.hermesConfig()
	if err != nil {
		return err
	}
	// One login for the whole command (M51-H23): Prepare builds the session the
	// REST probe and the adapter then share, so `connect` logs in once even
	// though it asks the service four questions.
	cfg = cfg.Prepare()
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	client := hermesapi.NewREST(cfg)
	defer client.Close()
	health, err := client.Health(probeCtx)
	if err != nil {
		return fmt.Errorf("%w\nhint: %s", err, hermesapi.Hint(cfg))
	}
	// A login that failed is not a 401 to explain: the service never got as far
	// as refusing a request. Its own sentence (a wrong password, a rate limit)
	// is the one to print.
	if cfg.Session != nil {
		if _, tokErr := cfg.Session.Token(probeCtx); tokErr != nil {
			if hint := hermesapi.LoginHint(tokErr); hint != "" {
				return fmt.Errorf("%w\nhint: %s", tokErr, hint)
			}
			return tokErr
		}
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
			Credential   string `json:"credential"`
			AuthMode     string `json:"auth_mode"`
			Version      string `json:"version"`
			AuthRequired bool   `json:"auth_required"`
			Sessions     int    `json:"sessions"`
			Listed       int    `json:"listed"`
		}{
			OK:           health.OK,
			URL:          cfg.URL,
			URLSource:    cfg.URLSource,
			TokenSource:  cfg.TokenSource,
			Credential:   hermesapi.CredentialKind(cfg),
			AuthMode:     cfg.EffectiveMode(),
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
	// M50-H22: which credential mechanism this endpoint actually uses. The
	// value is a description, never the token; a remote dashboard and a local
	// instance take the same secret over different headers, and that difference
	// is the one thing that explains a 401 from one but not the other.
	// M51-H23 adds the account + password mode, whose four round trips happen
	// on first use — so the line says which mode, not which header.
	fmt.Printf("sent:    %s (mode: %s)\n", hermesapi.CredentialKind(cfg), cfg.EffectiveMode())
	fmt.Printf("sessions: %d (foreground; %d in this page)\n", total, len(sessions))
	if warn := hermesapi.SettingsPermWarning(cfg.SettingsPath); warn != "" {
		fmt.Fprintf(os.Stderr, "warning: %s\n", warn)
	}
	return nil
}

// connectCore is the herdr-core capability probe: what version, which features,
// which methods, how many terminals, and the one command to start a core when
// none answers.
//
// It is the C1 half of "is this runtime usable at all". Every answer is the
// core's own word (hello / server.status), so a person can paste this output
// into a bug report and it means something without roost's interpretation.
func connectCore(ctx context.Context, cf commonFlags) error {
	a, closeFn, err := openAdapter(coreagent.AgentName, hermesapi.Config{})
	if err != nil {
		return err
	}
	defer closeFn()
	core, ok := a.(*coreagent.Adapter)
	if !ok {
		return errors.New("connect: the herdr-core adapter did not open")
	}

	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	hello, err := core.Hello(probeCtx)
	if err != nil {
		return withHint(a, err)
	}
	sessions, listErr := core.List(probeCtx, agent.ListOptions{})
	if listErr != nil {
		return withHint(a, listErr)
	}

	if cf.json {
		return emit(struct {
			OK       bool              `json:"ok"`
			Channel  string            `json:"channel"`
			Version  string            `json:"version"`
			CoreID   string            `json:"core_id"`
			CoreName string            `json:"core_name"`
			Features []string          `json:"features"`
			Methods  []string          `json:"methods"`
			Probe    map[string]bool   `json:"probe"`
			Sessions []proto.Session   `json:"sessions"`
			Notes    map[string]string `json:"notes"`
		}{
			OK:       true,
			Channel:  core.Channel(),
			Version:  hello.Version,
			CoreID:   hello.CoreID,
			CoreName: hello.CoreName,
			Features: hello.Features,
			Methods:  hello.Methods,
			// Probe answers "what can this build offer" with the core's own
			// method list rather than a version table: a version says nothing
			// about whether `terminal.read` exists.
			Probe: map[string]bool{
				"terminal.list":    hello.Supports("terminal.list"),
				"terminal.read":    hello.Supports("terminal.read"),
				"terminal.send":    hello.Supports("terminal.send"),
				"events.subscribe": hello.Supports("events.subscribe"),
			},
			Sessions: sessions,
			Notes: map[string]string{
				// Read is `terminal.read`: the screen plus history, which is a
				// snapshot of a screen — there is no message log to replay.
				"read": "terminal.read: screen + 200 lines of history (a snapshot, not a log)",
				// C3: send exists now, and it is gated on a label the caller had
				// to put on the terminal. The note says which label, because
				// "send is supported" without the gate would read as "any
				// terminal is a target".
				"send": "terminal.send: paste + enter, waits for the turn; only into a terminal labelled " +
					coreagent.WorkspaceLabel + "=<workspace> (--probe-workspace)",
			},
		})
	}

	fmt.Printf("herdr-core: %s\n", core.Channel())
	fmt.Printf("version:    %s (%s, core id %s)\n", hello.Version, hello.CoreName, hello.CoreID)
	fmt.Printf("features:   %s\n", strings.Join(hello.Features, ", "))
	fmt.Printf("methods:    %d (%s)\n", len(hello.Methods), strings.Join(hello.Methods, ", "))
	fmt.Printf("terminals:  %d\n", len(sessions))
	for _, s := range sessions {
		fmt.Printf("  %-10s %-8s %s\n", s.ID, s.Status, s.Title)
	}
	fmt.Printf("read:       terminal.read — screen + 200 lines of history, snapshot (not a log)\n")
	if ws, writable := core.Scope(); writable {
		fmt.Printf("send:       terminal.send — only into a terminal labelled %s=%s\n", coreagent.WorkspaceLabel, ws)
	} else {
		fmt.Printf("send:       terminal.send exists, but refused here: no --probe-workspace "+
			"(roost only types into a terminal labelled %s=<workspace>)\n", coreagent.WorkspaceLabel)
	}
	return nil
}

func cmdSessions(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	var (
		cf         commonFlags
		hf         hubFlags
		limit      int
		background bool
	)
	cf.register(fs)
	hf.register(fs)
	fs.IntVar(&limit, "limit", 0, "maximum sessions (0 = all)")
	fs.BoolVar(&background, "include-background", false, "also list cron/subagent sessions")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	if hf.url != "" {
		if err := localOnly(fs, "sessions", "hermes-url", "hermes-token"); err != nil {
			return err
		}
		return sessionsViaHub(ctx, hf, hubAgentName(fs, cf), "sessions", limit, background)
	}
	a, closeFn, err := openFor(cf)
	if err != nil {
		return err
	}
	defer closeFn()

	sessions, err := a.List(ctx, agent.ListOptions{Limit: limit, IncludeBackground: background})
	reportChannel(a)
	reportCoreChannel(a)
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

// reportCoreChannel is reportChannel for the herdr-core adapter: same rule (the
// JSON on stdout stays the adapter's data; the channel is a stderr diagnostic),
// different word, because "herdr" alone would hide which of the two runtimes
// answered (docs/PLAN.md §1.1).
func reportCoreChannel(a agent.Adapter) {
	h, ok := a.(*coreagent.Adapter)
	if !ok {
		return
	}
	if ch := h.Channel(); ch != "unresolved" {
		fmt.Fprintf(os.Stderr, "herdr-core: channel %s\n", ch)
	}
}
func cmdTranscript(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("transcript", flag.ContinueOnError)
	var (
		cf      commonFlags
		hf      hubFlags
		id      string
		sinceID int64
		limit   int
		expand  bool
	)
	cf.register(fs)
	hf.register(fs)
	fs.StringVar(&id, "id", "", "session id (required)")
	fs.Int64Var(&sinceID, "since-id", 0, "resume after this messages.id cursor")
	fs.IntVar(&limit, "limit", 0, "maximum message rows (0 = all)")
	fs.BoolVar(&expand, "expand", false, "return full tool bodies instead of the display prefix")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	if id == "" {
		return errors.New("transcript: --id is required")
	}
	if hf.url != "" {
		if err := localOnly(fs, "transcript", "hermes-url", "hermes-token"); err != nil {
			return err
		}
		return transcriptViaHub(ctx, hf, hubAgentName(fs, cf), "transcript", id, sinceID, limit, expand)
	}
	a, closeFn, err := openFor(cf)
	if err != nil {
		return err
	}
	defer closeFn()

	// A capability that is not declared is refused before any I/O, and it is
	// not a service that needs starting: the "start it with …" hint would send
	// the person to fix the wrong thing (an adapter with list but no read).
	if a.Capabilities()&agent.CapRead == 0 {
		return fmt.Errorf("transcript: agent %q does not support reading a transcript yet", a.Name())
	}

	events, _, err := a.Transcript(ctx, id, agent.Cursor{SinceID: sinceID, Expand: expand}, limit)
	reportChannel(a)
	reportCoreChannel(a)
	if err != nil {
		return withHint(a, err)
	}
	return emit(events)
}

// cmdScreen is `roostd screen`: the session's terminal as a terminal, which is
// a different read from `transcript` and the reason the experience axis' fourth
// item exists ("the terminal is still there", docs/POSITIONING.md §1).
//
// It is a read, not an attach: nothing is typed, no pty is opened, and the
// user's live pane is not taken over (D0 rules 5–6). What comes back is what
// the program drew, plus the runtime's own account of how that text was
// produced.
func cmdScreen(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("screen", flag.ContinueOnError)
	var (
		cf    commonFlags
		hf    hubFlags
		id    string
		lines int
	)
	cf.register(fs)
	hf.register(fs)
	fs.StringVar(&id, "id", "", "session id (required)")
	fs.IntVar(&lines, "lines", 0, "how far back to read (0 = the adapter's default)")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	if id == "" {
		return errors.New("screen: --id is required")
	}
	if lines < 0 {
		return errors.New("screen: --lines cannot be negative")
	}
	if hf.url != "" {
		if err := localOnly(fs, "screen", "hermes-url", "hermes-token"); err != nil {
			return err
		}
		return screenViaHub(ctx, hf, hubAgentName(fs, cf), "screen", id, lines)
	}
	a, closeFn, err := openFor(cf)
	if err != nil {
		return err
	}
	defer closeFn()
	// The bit, not the method: every adapter has the Adapter interface, and one
	// whose runtime keeps no terminal must be refused before any I/O rather
	// than answering an empty screen (the same rule `transcript` follows).
	if a.Capabilities()&agent.CapTerminal == 0 {
		return fmt.Errorf("screen: agent %q has no terminal to read (its runtime keeps a conversation, not a screen)", a.Name())
	}
	sc, ok := a.(agent.Screen)
	if !ok {
		return fmt.Errorf("screen: agent %q advertises a terminal but cannot read one", a.Name())
	}
	screen, err := sc.Screen(ctx, id, lines)
	reportChannel(a)
	reportCoreChannel(a)
	if err != nil {
		return withHint(a, err)
	}
	return emit(screen)
}

// cmdKeys is `roostd keys`: keystrokes into a session's terminal — the write
// half of the experience axis' fourth item ("the terminal is still there",
// docs/POSITIONING.md §1, option A). `screen` shows the program's own interface;
// this types into it.
//
// It is not `send`. Send submits a prompt to an agent and waits for a turn; keys
// presses what a terminal takes — a line, an arrow, an Enter, a y/n. That is why
// it is a separate command with its own capability bit (CapKeys), its own
// refusal when no probe workspace was named, and its own bound (one call types a
// line, not a file).
func cmdKeys(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("keys", flag.ContinueOnError)
	var (
		cf    commonFlags
		hf    hubFlags
		id    string
		text  string
		probe string
		keys  keyList
	)
	cf.register(fs)
	hf.register(fs)
	fs.StringVar(&id, "id", "", "session id (required)")
	fs.StringVar(&text, "text", "", "literal text to type (no submit unless a key says so)")
	fs.Var(&keys, "key", "named key to press, repeatable (enter, tab, esc, ctrl+c …)")
	fs.StringVar(&probe, "probe-workspace", "",
		"herdr only, required: the one workspace roost may type into (a pane in any other workspace is refused)")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	if id == "" {
		return errors.New("keys: --id is required")
	}
	if strings.TrimSpace(text) == "" && len(keys) == 0 {
		return errors.New("keys: give --text, --key, or both")
	}
	if hf.url != "" {
		// The hub owns the workspace gate: a client does not name it from here,
		// because the connection's own setting is what the operator decided
		// (--probe-workspace on `roostd serve`). Passing a second one would let
		// a caller override the gate that exists to stop exactly that.
		if err := localOnly(fs, "keys", "hermes-url", "hermes-token", "probe-workspace"); err != nil {
			return err
		}
		return keysViaHub(ctx, hf, hubAgentName(fs, cf), id, text, keys)
	}
	a, closeFn, err := openFor(cf)
	if err != nil {
		return err
	}
	defer closeFn()
	if a.Capabilities()&agent.CapKeys == 0 {
		return fmt.Errorf("keys: agent %q has no terminal to type into (its runtime keeps a conversation, not a screen)", a.Name())
	}
	ks, ok := a.(agent.KeySender)
	if !ok {
		return fmt.Errorf("keys: agent %q advertises keys but has no key path", a.Name())
	}
	if h, isHerdr := a.(*herdr.Adapter); isHerdr {
		if strings.TrimSpace(probe) == "" {
			return errors.New("keys: --agent herdr requires --probe-workspace <workspace_id>: " +
				"roost only types into a pane inside a workspace you name; there is no default")
		}
		h.ProbeWorkspace = probe
	}
	res, err := ks.Keys(ctx, agent.KeysRequest{SessionID: id, Text: text, Keys: keys})
	reportChannel(a)
	if err != nil {
		return withHint(a, err)
	}
	return emit(res)
}

// keyList collects repeated --key values.
type keyList []string

func (k *keyList) String() string { return strings.Join(*k, ",") }

func (k *keyList) Set(v string) error {
	if strings.TrimSpace(v) == "" {
		return errors.New("--key cannot be empty")
	}
	*k = append(*k, strings.TrimSpace(v))
	return nil
}

func cmdSearch(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	var (
		cf     commonFlags
		hf     hubFlags
		query  string
		limit  int
		source string
	)
	cf.register(fs)
	hf.register(fs)
	fs.StringVar(&query, "q", "", "search keyword (required)")
	fs.IntVar(&limit, "limit", hermes.DefaultSearchLimit, "maximum hits")
	fs.StringVar(&source, "source", "", "keep only hits from this session source (e.g. cli, feishu)")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	if query == "" {
		return errors.New("search: --q is required")
	}
	if hf.url != "" {
		// --source is not refused here: the hub passes it through to the agent's
		// own adapter, where the filtering already happens (M13-C4), so it means
		// the same thing on both sides.
		if err := localOnly(fs, "search", "hermes-url", "hermes-token"); err != nil {
			return err
		}
		return searchViaHub(ctx, hf, hubAgentName(fs, cf), "search", query, limit, source)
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
		cf      commonFlags
		hf      hubFlags
		id      string
		text    string
		cwd     string
		source  string
		newSess bool
		stream  bool
		timeout time.Duration
		probeWS string
	)
	cf.register(fs)
	hf.register(fs)
	fs.StringVar(&id, "id", "", "session id to send to (mutually exclusive with --new)")
	fs.BoolVar(&newSess, "new", false, "start a new session instead of resuming one")
	fs.StringVar(&cwd, "cwd", "", "working directory for --new")
	fs.StringVar(&text, "text", "", "message text (required)")
	fs.StringVar(&source, "source", hermes.DefaultSource, "session source label for --new (roost falls back if the gateway refuses it)")
	fs.BoolVar(&stream, "stream", false, "emit JSONL: one event per native frame, as it arrives")
	fs.DurationVar(&timeout, "timeout", hermes.DefaultTimeout, "hard limit for the remote turn")
	fs.StringVar(&probeWS, "probe-workspace", "", "herdr/herdr-core only, required for both: the one workspace roost may type into (herdr: a workspace id; herdr-core: the value of the terminal's roost-workspace label)")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	// The flag-level check duplicates the adapter's own validation on purpose:
	// the CLI should fail before opening an adapter, and the adapter must still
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
	// With --hub, local connection and pane flags must not be silently ignored.
	if hf.url != "" {
		if err := localOnly(fs, "send", "hermes-url", "hermes-token", "source", "probe-workspace"); err != nil {
			return err
		}
		return sendViaHub(ctx, hf, hubAgentName(fs, cf), "send", sendVia{
			id:         id,
			newSession: newSess,
			text:       text,
			cwd:        cwd,
			timeout:    timeout,
			stream:     stream,
			jsonOut:    cf.json,
		})
	}
	// herdr (both runtimes) types into a live terminal, so the workspace that may
	// be typed into has to be named before anything is opened. Refusing here (not
	// in the adapter) means a mistaken invocation runs no herdr command at all.
	switch cf.agent {
	case herdr.AgentName:
		if strings.TrimSpace(probeWS) == "" {
			return errors.New("send: --agent herdr requires --probe-workspace <workspace_id>: " +
				"roost only types into a pane inside a workspace created for a test, and a pane in the " +
				"workspace you are working in is never a target (docs/PRINCIPLES.md rule 6)")
		}
	case coreagent.AgentName, coreagent.AliasName:
		if strings.TrimSpace(probeWS) == "" {
			return errors.New("send: --agent herdr-core requires --probe-workspace <workspace>: " +
				"roost only types into a terminal labelled `" + coreagent.WorkspaceLabel + "=<workspace>` " +
				"(hc run --label " + coreagent.WorkspaceLabel + "=<workspace> …); a terminal you are working " +
				"in is never a target (docs/PRINCIPLES.md rule 6)")
		}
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
	sender, ok := a.(agent.Sender)
	if !ok {
		return fmt.Errorf("send: agent %q has no sending channel", a.Name())
	}
	switch h := a.(type) {
	case *herdr.Adapter:
		h.ProbeWorkspace = probeWS
	case *coreagent.Adapter:
		h.ProbeWorkspace = probeWS
	}

	req := agent.SendRequest{
		SessionID: id,
		New:       newSess,
		Cwd:       cwd,
		Text:      text,
		Source:    source,
		Timeout:   timeout,
	}
	if stream {
		req.OnEvent = func(ev proto.SendEvent) error {
			enc := json.NewEncoder(os.Stdout)
			enc.SetEscapeHTML(false)
			return enc.Encode(ev)
		}
	}

	res, err := sender.Send(ctx, req)
	reportChannel(a)
	reportCoreChannel(a)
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

// cmdInterrupt stops the turn a session is running. It sends no text: the whole
// point is that the agent stops, and the transcript keeps what it already did.
//
// With --hub the stop is delivered to the hub's agent instead of this machine's
// (M41-C7): the hub has had POST /sessions/{id}/interrupt since M25-I1, so a
// person watching a remote session in the app could stop it from the UI while
// the CLI — the only thing that works over ssh — could not.
func cmdInterrupt(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("interrupt", flag.ContinueOnError)
	var (
		cf      commonFlags
		hf      hubFlags
		id      string
		probeWS string
	)
	cf.register(fs)
	hf.register(fs)
	fs.StringVar(&id, "id", "", "session id whose turn should stop (required)")
	fs.StringVar(&probeWS, "probe-workspace", "", "herdr-core only, required: the value of the terminal's `"+coreagent.WorkspaceLabel+"` label; roost never stops a terminal it cannot prove is a probe terminal")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	if id == "" {
		return errors.New("interrupt: --id is required")
	}
	if hf.url != "" {
		if err := localOnly(fs, "interrupt", "hermes-url", "hermes-token", "probe-workspace"); err != nil {
			return err
		}
		return interruptViaHub(ctx, hf, hubAgentName(fs, cf), "interrupt", id)
	}
	// The stop is a write, so the core's gate has to be satisfiable from the CLI
	// before anything is opened: `interrupt` without it would always refuse in the
	// adapter, which reads as "Stop is broken" rather than "you did not say where".
	if cf.agent == coreagent.AgentName || cf.agent == coreagent.AliasName {
		if strings.TrimSpace(probeWS) == "" {
			return errors.New("interrupt: --agent herdr-core requires --probe-workspace <workspace>: " +
				"roost only stops a terminal labelled `" + coreagent.WorkspaceLabel + "=<workspace>` " +
				"(hc run --label " + coreagent.WorkspaceLabel + "=<workspace> …); a terminal you are working " +
				"in is never a target (docs/PRINCIPLES.md rule 6)")
		}
	}
	a, closeFn, err := openFor(cf)
	if err != nil {
		return err
	}
	defer closeFn()
	if c, ok := a.(*coreagent.Adapter); ok {
		c.ProbeWorkspace = probeWS
	}
	reportChannel(a)
	intr, ok := a.(agent.Interrupter)
	if !ok {
		return fmt.Errorf("agent %s cannot interrupt a turn", a.Name())
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// An adapter whose stop verb reports what it observed (herdr-core's
	// terminal.interrupt answers the key it pressed and the outcome it saw) is
	// asked for that account and passes it through: "ok" alone leaves a person
	// unable to tell a stop that took from one that did not (M188-C7).
	out := map[string]any{"ok": true, "session_id": id}

	if rep, isReporter := a.(agent.InterruptReporter); isReporter {
		var report agent.InterruptReport
		report, err = rep.InterruptWithReport(ctx, id)
		if report.Key != "" {
			out["key"] = report.Key
		}
		if report.Outcome != "" {
			out["outcome"] = report.Outcome
		}
	} else {
		err = intr.Interrupt(ctx, id)
	}
	if err != nil {
		return withHint(a, err)
	}
	return emit(out)
}
