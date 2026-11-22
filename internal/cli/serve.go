package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/herdr"
	coreagent "github.com/vst93/roost/internal/agent/herdrcore"
	"github.com/vst93/roost/internal/agent/hermes"
	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/hub"
	"github.com/vst93/roost/internal/proto"
)

// --- serve: the HTTP/SSE hub ---

// cmdServe starts the hub. Everything security-relevant is a flag default, not
// a hope: loopback bind, token required, CORS off.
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
		probeWS     string
		coreWS      string
	)
	fs.StringVar(&listen, "listen", "127.0.0.1:7799", "TCP address to bind (loopback only unless --allow-non-loopback)")
	fs.BoolVar(&allowRemote, "allow-non-loopback", false, "allow binding a non-loopback address (the bearer token is then the only protection)")
	fs.Var(&origins, "allow-origin", "allow this CORS origin, repeatable, canonicalised and validated at start-up (default: CORS off)")
	fs.StringVar(&tokenFlag, "token", "", "bearer token (default: --token-file, then $ROOST_TOKEN, then ~/.config/roost/token)")
	fs.StringVar(&tokenFile, "token-file", "", "read the bearer token from this file")
	fs.StringVar(&hermesURL, "hermes-url", "", "Hermes service base URL (default $ROOST_HERMES_URL, then ~/.config/roost/settings.json, then http://127.0.0.1:9119)")
	fs.StringVar(&hermesToken, "hermes-token", "", "Hermes dashboard session token (default $ROOST_HERMES_TOKEN, then ~/.config/roost/settings.json)")
	fs.Var(&agentList, "agent", "agents to serve, repeatable or comma separated: hermes|codex|herdr|herdr-core|claude (the first one is the primary: it answers the bare /api/v1/* paths)")
	fs.DurationVar(&sendTimeout, "send-timeout", hub.DefaultSendTimeout, "default bound for one synchronous send")
	fs.DurationVar(&heartbeat, "heartbeat", hub.DefaultHeartbeat, "SSE heartbeat interval")
	fs.DurationVar(&rotateGrace, "rotate-grace", hub.DefaultRotateGrace, "how long the replaced token keeps working after a rotation (0 = no grace)")
	fs.StringVar(&probeWS, "herdr-probe-workspace", "", "herdr only: the one workspace id this hub may type into (send is refused without it, and a pane in any other workspace is refused too)")
	fs.StringVar(&coreWS, "herdr-core-probe-workspace", "", "herdr-core only: the one workspace this hub may type into or stop (matched against the value of a terminal label; send and interrupt are refused without it)")
	if done, err := parseFlags(fs, args); done || err != nil {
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

	opened, dead, closers, err := openAgents(names, hcfg, openAdapter)
	if err != nil {
		return err
	}
	defer func() {
		for i := len(closers) - 1; i >= 0; i-- {
			_ = closers[i]()
		}
	}()
	// M146-F4: a hub can now reach herdr's write side, but only inside the one
	// workspace the operator named. The flag is set on the adapter here, before
	// any request, so no endpoint can be called in a state where the check is
	// still unset. A flag that would do nothing is refused rather than ignored:
	// "I passed --herdr-probe-workspace and sends still failed" is exactly the
	// kind of silent no-op roost must not ship.
	if err := applyProbeWorkspace(opened, probeWS); err != nil {
		return err
	}
	// C3: herdr-core is a different runtime with a different notion of "where":
	// a core terminal has labels, not a workspace object. The same rule applies
	// (name the one place writing is allowed, or writing is off), with its own
	// flag, because one flag naming two runtimes' coordinates would be a lie.
	if err := applyCoreProbeWorkspace(opened, coreWS); err != nil {
		return err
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
	// M84-C18: a secondary agent that could not be opened is still mounted, but
	// as an explanation instead of an adapter. One missing directory must not
	// turn a hub serving three agents into a process that refuses to start; the
	// banner says so and every endpoint for that agent answers 503 in the
	// opener's own words.
	var deadLn []string
	for _, d := range dead {
		mounted[d.name] = hub.Unavailable(d.err)
		deadLn = append(deadLn, d.name+" ("+d.err.Error()+")")
	}
	eventsLine := strings.Join(eventsLn, " · ")

	handler, err := hub.New(hb, hub.Options{
		PrimaryName:    opened[0].name,
		Agents:         mounted,
		Token:          tok.Value,
		AllowedOrigins: origins,
		Version:        Version,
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

	fmt.Fprintf(os.Stderr, "roostd serve %s\n", Version)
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
	if len(deadLn) > 0 {
		fmt.Fprintf(os.Stderr, "unavailable: %s — still mounted, answers 503; every other agent is served\n", strings.Join(deadLn, " · "))
	}
	for _, o := range opened {
		h, ok := o.a.(*hermes.Adapter)
		if !ok {
			continue
		}
		cfg := h.Config()
		line, warning := hermesBanner(cfg)
		fmt.Fprintln(os.Stderr, line)
		if warning != "" {
			fmt.Fprintln(os.Stderr, "warning: "+warning)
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
			// D0 rule 8: a client must be able to answer "can this channel be
			// written to, and where?" before it tries. Empty is the honest
			// default and says so.
			if ws := strings.TrimSpace(h.ProbeWorkspace); ws != "" {
				fmt.Fprintf(os.Stderr, "write:   pane prompts only into workspace %s (any other workspace is refused)\n", ws)
				fmt.Fprintf(os.Stderr, "keys:    keystrokes only into workspace %s (the same gate as write)\n", ws)
			} else {
				fmt.Fprintln(os.Stderr, "write:   refused (no --herdr-probe-workspace; herdr panes are read-only here)")
				fmt.Fprintln(os.Stderr, "keys:    refused (same reason: typing into a pane needs the one workspace named)")
			}
		}
	}
	for _, o := range opened {
		if c, ok := o.a.(*coreagent.Adapter); ok {
			fmt.Fprintf(os.Stderr, "channel: %s (herdr-core)\n", c.Channel())
			// D0 rule 8, same question as for the TUI: can this channel be
			// written to, and where?
			if ws, writable := c.Scope(); writable {
				fmt.Fprintf(os.Stderr, "write:   terminal.send only into a terminal labelled %s=%s (any other terminal is refused)\n",
					coreagent.WorkspaceLabel, ws)
			} else {
				fmt.Fprintln(os.Stderr, "write:   refused (no --herdr-core-probe-workspace; herdr-core terminals are read-only here)")
			}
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

// servedAgent is one adapter opened for `serve`, paired with the name the
// operator used: that name is what appears in the URL and in the banner.
type servedAgent struct {
	name string
	a    agent.Adapter
}

// deadAgent is a named agent whose adapter never opened, with the opener's own
// words as the reason (M84-C18).
type deadAgent struct {
	name string
	err  error
}

// openAgents opens the named agents in order. The first name is the primary: the
// bare /api/v1/* paths answer with it, so a hub that dropped it would answer old
// clients with an agent they never named — that failure is the whole command's
// and it names the --agent it came from. A later name that cannot be opened is
// not fatal: it comes back as a dead entry, which serve mounts as a 503 carrying
// the same sentence, while the agents that did open are served as usual.
//
// open is a parameter so the rule above can be tested without a machine that is
// missing one particular agent's directory.
func openAgents(names []string, hcfg hermesapi.Config, open func(string, hermesapi.Config) (agent.Adapter, func() error, error)) (opened []servedAgent, dead []deadAgent, closers []func() error, err error) {
	opened = make([]servedAgent, 0, len(names))
	closeAll := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			_ = closers[i]()
		}
	}
	for _, name := range names {
		a, closeFn, oerr := open(name, hcfg)
		if oerr != nil {
			if len(opened) == 0 {
				closeAll()
				return nil, nil, nil, fmt.Errorf("serve: --agent %s: %w", name, oerr)
			}
			dead = append(dead, deadAgent{name: name, err: oerr})
			continue
		}
		if closeFn != nil {
			closers = append(closers, closeFn)
		}
		opened = append(opened, servedAgent{name: name, a: a})
	}
	return opened, dead, closers, nil
}

// applyProbeWorkspace hands the operator's --herdr-probe-workspace to every
// opened herdr adapter. Empty is the default and means "this hub does not
// write": the adapter refuses every send on its own, with its own sentence.
//
// The flag names a workspace, not a pane: which pane inside it receives the text
// is still the request's business, and the adapter re-checks it against herdr's
// own answer (docs/PRINCIPLES.md rule 6).
func applyProbeWorkspace(opened []servedAgent, ws string) error {
	ws = strings.TrimSpace(ws)
	if ws == "" {
		return nil
	}
	set := 0
	for _, o := range opened {
		if h, ok := o.a.(*herdr.Adapter); ok {
			h.ProbeWorkspace = ws
			set++
		}
	}
	if set == 0 {
		return fmt.Errorf("serve: --herdr-probe-workspace %q was given but no herdr agent is served "+
			"(add --agent herdr); the flag only scopes herdr's write side", ws)
	}
	return nil
}

// applyCoreProbeWorkspace is applyProbeWorkspace for herdr-core (C3). The
// workspace is carried as a terminal label, not a herdr workspace id, so it gets
// its own flag: a person who passed the TUI's workspace id here would otherwise
// get a hub that silently types nowhere.
func applyCoreProbeWorkspace(opened []servedAgent, ws string) error {
	ws = strings.TrimSpace(ws)
	if ws == "" {
		return nil
	}
	set := 0
	for _, o := range opened {
		if c, ok := o.a.(*coreagent.Adapter); ok {
			c.ProbeWorkspace = ws
			set++
		}
	}
	if set == 0 {
		return fmt.Errorf("serve: --herdr-core-probe-workspace %q was given but no herdr-core agent is served "+
			"(add --agent herdr-core); the flag only scopes herdr-core's write side", ws)
	}
	return nil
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
	hb := hub.Backend{Sessions: backend, Transcript: backend}
	// M152-C4: the adapter's runtime word goes on the wire untouched. A hub that
	// serves `herdr` and `herdr-core` at once is serving two different programs,
	// and a client that lists them has to be able to say which channel a session
	// goes through. Adapters with one runtime (hermes, codex, claude) say
	// nothing, and the key is then absent rather than an empty string.
	if rn, ok := a.(agent.RuntimeNamer); ok {
		hb.Runtime = rn.Runtime()
	}
	// A method alone is insufficient (Claude's stub refuses); a capability bit
	// without a runtime channel cannot accept turns either.
	if _, ok := a.(agent.Sender); ok && a.Capabilities()&agent.CapSend != 0 {
		hb.Sender = backend
	}
	// M146-F4: herdr's send is gated on a named workspace, so a hub that was
	// not given one cannot send — and must say so instead of advertising a
	// composer that can only fail. Unwiring Sender here is what makes
	// /api/v1/agents report `send:false` for that channel; the adapter's own
	// refusal stays as the second line of defence for any other caller.
	if h, ok := a.(*herdr.Adapter); ok && strings.TrimSpace(h.ProbeWorkspace) == "" {
		hb.Sender = nil
	}
	// C3: same rule for herdr-core. A hub whose core has no probe workspace
	// must report `send:false` instead of offering a composer that can only
	// fail; the adapter's own refusal stays as the second line of defence.
	if c, ok := a.(*coreagent.Adapter); ok {
		if _, writable := c.Scope(); !writable {
			hb.Sender = nil
		}
	}

	// The two herdr runtimes subscribe eagerly (their runtimes only answer the
	// count after acknowledging), so the banner can say what was accepted. The
	// type switch here is a type assertion on the optional interface rather than
	// on a concrete adapter: herdr-core grew the same bit in M186-C5, and the hub
	// must not learn adapter names to find it.
	eventsLine := "off (this adapter has no push feed)"
	if ws, ok := a.(agent.WatchStarter); ok {
		n, werr := ws.StartWatch(watchCtx)
		if werr != nil {
			eventsLine = "unavailable (" + werr.Error() + ")"
		} else {
			hb.Watch = backend
			eventsLine = fmt.Sprintf("subscribed (%d kinds)", n)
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
	// M58-H30: a sudo/secret prompt's answer is one string, not a choice or a
	// question map. Same type-assertion wiring: the adapters that do not know
	// this shape leave the field nil and the hub answers 501.
	if rep, ok := a.(agent.Replier); ok {
		hb.Replier = rep
	}
	// M60-B9: whether this channel cuts long tool bodies (and so whether its
	// expand=1 is a different read) is the adapter's fact, advertised as
	// CapExpand. Only an adapter that says yes is wired, so the hub's
	// /api/v1/agents reports "expand": false for a Hermes channel — the window
	// then stops offering a switch that could only re-read the same text.
	if a.Capabilities()&agent.CapExpand != 0 {
		hb.Expander = backend
	}
	// The experience axis' fourth item: the terminal as a terminal. Gated on the
	// bit like search and expand, because every adapter could grow the method
	// and one that cannot read a screen must answer 501 instead of an empty one
	// (hermes keeps conversation history, not a terminal).
	if a.Capabilities()&agent.CapTerminal != 0 {
		if _, ok := a.(agent.Screen); ok {
			// hubBackend, not the adapter: its Screen runs the same
			// classifyUpstream the other reads do, which is what turns a
			// missing pane into a 404 instead of a blanket 502 (M93-S10).
			hb.Screener = backend
		}
	}
	// The terminal's write side. Wired on the bit *and* the probe workspace: a
	// hub that was never told which workspace it may type into must report
	// `keys:false` rather than offer an input line that can only fail — the same
	// rule send follows above, applied to the key path so the two cannot drift
	// apart (docs/PRINCIPLES.md rule 6).
	if a.Capabilities()&agent.CapKeys != 0 {
		if _, ok := a.(agent.KeySender); ok {
			hb.Keyser = backend
		}
	}
	if h, ok := a.(*herdr.Adapter); ok && strings.TrimSpace(h.ProbeWorkspace) == "" {
		hb.Keyser = nil
	}
	// M216-U15: the "new conversation" bit, wired unconditionally because the
	// answer is the adapter's own CapNew and "no" is a fact worth publishing. An
	// adapter that runs turns but refuses to start one (herdr types into a pane
	// that already exists; herdr-core refuses to create a terminal in the user's
	// workspace) then advertises `send:true, new:false`, and POST
	// /api/v1/sessions answers 501 instead of forwarding its refusal as a 502.
	hb.Newer = backend
	// M22-S1: search is gated on the capability bit, not on the method existing.
	// Every adapter has Search on its Adapter interface (the CLI's `search` calls
	// it), but codex and claude answer with "not supported" — a hub that wired
	// them in would turn that refusal into a 502 and a retry loop instead of the
	// 501 that says "this agent cannot do it".
	if a.Capabilities()&agent.CapSearch != 0 {
		hb.Searcher = a
	}
	if a.Capabilities()&agent.CapWatch != 0 {
		if _, ok := a.(agent.WatchStarter); !ok {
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

// hubBackend adapts an adapter to the hub's three interfaces, and is the only
// place that translates the adapter's error vocabulary into the hub's
// status-code sentinels. The hub package stays free of adapter types; this is
// the assembly point the CLI is allowed to be.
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
	sender, ok := b.a.(agent.Sender)
	if !ok || b.a.Capabilities()&agent.CapSend == 0 {
		return nil, fmt.Errorf("agent %q does not support send", b.a.Name())
	}
	res, err := sender.Send(ctx, req)
	return res, classifyUpstream(b.a, err)
}

// Screen is the terminal as a terminal (the experience axis' fourth item). The
// type assertion is on the adapter because not every adapter has a screen to
// read; the error goes through classifyUpstream for the same reason the other
// reads do — a pane that is gone is a 404, and the adapter's own NoSession is
// the type that says so (M93-S10), not a phrase the hub would have to parse.
func (b hubBackend) Screen(ctx context.Context, id string, lines int) (agent.ScreenText, error) {
	screener, ok := b.a.(agent.Screen)
	if !ok || b.a.Capabilities()&agent.CapTerminal == 0 {
		return agent.ScreenText{}, fmt.Errorf("agent %q has no terminal to read", b.a.Name())
	}
	screen, err := screener.Screen(ctx, id, lines)
	return screen, classifyUpstream(b.a, err)
}

// Keys is the terminal's write side (the fourth item, option A: read the pane,
// type into it). Same shape as Screen: the type assertion keeps the hub free of
// adapter types, and the error goes through classifyUpstream so a pane that is
// gone is a 404 and a refused workspace is not reported as "the agent broke".
func (b hubBackend) Keys(ctx context.Context, req agent.KeysRequest) (*agent.KeysResult, error) {
	ks, ok := b.a.(agent.KeySender)
	if !ok || b.a.Capabilities()&agent.CapKeys == 0 {
		return nil, fmt.Errorf("agent %q has no terminal to type into", b.a.Name())
	}
	res, err := ks.Keys(ctx, req)
	return res, classifyUpstream(b.a, err)
}

// StartsSessions reports the adapter's CapNew bit (M216-U15): this channel can
// open a conversation of its own, so the window may offer "new".
func (b hubBackend) StartsSessions() bool {
	return b.a.Capabilities()&agent.CapNew != 0
}

// ExpandsTranscript reports the adapter's CapExpand bit (M60-B9): its reads cut
// tool bodies, so the hub's expand=1 asks for a different, whole one.
func (b hubBackend) ExpandsTranscript() bool {
	return b.a.Capabilities()&agent.CapExpand != 0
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
		return &hub.UnavailableError{Err: err, Hint: hintOf(a), Command: commandOf(a)}
	}
	// A session id the adapter looked for and did not find is a type, not a
	// phrase (M93-S10): each adapter searches something different and the
	// sentence names it, so matching on "unknown session" made the 404 depend on
	// prose. The upstream cause, if there was one, stays on the value.
	var noSession *agent.NoSession
	if errors.As(err, &noSession) {
		// Two %w, so the sentence and the adapter's cause both survive the wrap
		// (the text is byte-identical to the single-%v form).
		return fmt.Errorf("%w: %w", hub.ErrNotFound, err)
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

// hermesBanner is the one line `roostd serve` prints for the Hermes endpoint —
// the URL, where it came from, and the credential mechanism that will really be
// used — plus the warning that applies when no credential is configured.
//
// Naming the mechanism is not cosmetics (M59-B8): before this, a hub logging in
// with an account said nothing about it *and* warned "no Hermes token
// configured", which sends the operator to look for a token the endpoint does
// not use. In token mode the line now also says `auth token`, so the two
// configurations are distinguishable from the log alone.
func hermesBanner(cfg hermesapi.Config) (line, warning string) {
	mode := cfg.EffectiveMode()
	account := ""
	if mode == hermesapi.AuthPassword {
		account = ", account from " + cfg.AccountSource
		if cfg.TokenSource != "none" {
			// Prepare() drops the token in password mode; say it out loud so
			// nobody thinks both credentials are being sent.
			account += "; the session token is not sent"
		}
	}
	line = fmt.Sprintf("hermes:  %s (%s, auth %s%s)", cfg.URL, cfg.URLSource, mode, account)
	if cfg.TokenSource == "none" && mode != hermesapi.AuthPassword {
		// No credential is a working configuration only on a service started
		// without one; say so instead of letting the first 401 explain it.
		warning = "no Hermes credential configured; if the service requires one, " +
			"set --hermes-token / $ROOST_HERMES_TOKEN / ~/.config/roost/settings.json, " +
			"or the account ($ROOST_HERMES_USERNAME / $ROOST_HERMES_PASSWORD)"
	}
	return line, warning
}
