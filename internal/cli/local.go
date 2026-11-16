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
	"github.com/vst93/roost/internal/agent/codex"
	"github.com/vst93/roost/internal/agent/herdr"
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
	if cf.agent != "" && cf.agent != hermes.AgentName {
		return fmt.Errorf("connect: only --agent %s is supported (codex and herdr have no service to connect to)",
			hermes.AgentName)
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
		cf       commonFlags
		hf       hubFlags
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
	hf.register(fs)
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
	if done, err := parseFlags(fs, args); done || err != nil {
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
	// --hub runs the turn in the hub process, so the flags that describe a local
	// child process or a local pane are refused instead of ignored: a `--dry-run`
	// that printed nothing would look like a command line that ran.
	if hf.url != "" {
		if err := localOnly(fs, "send", "hermes-url", "hermes-token", "source", "allow-non-git", "dry-run", "probe-workspace", "codex-bin"); err != nil {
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
		cf commonFlags
		hf hubFlags
		id string
	)
	cf.register(fs)
	hf.register(fs)
	fs.StringVar(&id, "id", "", "session id whose turn should stop (required)")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	if id == "" {
		return errors.New("interrupt: --id is required")
	}
	if hf.url != "" {
		if err := localOnly(fs, "interrupt", "hermes-url", "hermes-token"); err != nil {
			return err
		}
		return interruptViaHub(ctx, hf, hubAgentName(fs, cf), "interrupt", id)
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
