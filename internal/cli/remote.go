package cli

// The read and write commands that can go through a hub instead of reading this
// machine's own agent files (M39-C6, M40-C1: search was the last read command
// the hub already served and the CLI could not reach through it).
//
// Until M39-C6 `sessions` / `transcript` / `send` constructed an adapter in this
// process: that only ever answers about *this* machine, so a person sitting on
// laptop B could not look at the agents on machine A unless the app happened to
// be open there, and the hub — the thing built for exactly that — was reachable
// only by `agents` / `approvals` / `approve` / `token`.
//
// `--hub` closes that: same commands, same JSON on stdout, the data comes from
// whatever agent the hub serves. Nothing local is opened, no adapter is built,
// and no file is touched, so a hub command on a machine with no agents of its
// own behaves exactly like one on a machine with all of them.
//
// M41-C7 brings `interrupt` along, so every command that can act on a session
// now works against a remote hub; with it gone, a person who could watch a turn
// in the app still could not stop it over ssh.
//
// The output contract is deliberate: a hub answer is unwrapped before it is
// printed, so `roostd sessions --hub X` and `roostd sessions` print the same
// bytes (`[]` of sessions, not {"sessions":…,"count":…}). A script that reads
// roost today keeps working when it is pointed at a hub.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/vst93/roost/internal/proto"
)

// hubFlags are the two flags every hub-backed command shares. They are
// registered on the same FlagSet as the local flags so `--help` stays one list,
// and `--hub` is what decides which of the two paths runs.
type hubFlags struct {
	url   string
	token string
}

func (h *hubFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&h.url, "hub", "", "read through this hub instead of this machine's agent files, e.g. http://127.0.0.1:7799")
	fs.StringVar(&h.token, "token", "", "hub bearer token for --hub (default: $ROOST_HUB_TOKEN)")
}

// set reports whether a flag was given on the command line. It is used for
// --agent, whose default ("hermes") is a local adapter name and therefore must
// not be mistaken for "the hub agent called hermes" when --hub is used.
func set(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// hubAgentName is the --agent value to put in a hub path. commonFlags defaults
// it to a local adapter name, so only an explicitly given --agent means "this
// hub agent"; anything else means the hub's primary (the bare /api/v1 paths),
// which is what `roostd sessions --hub …` ought to read.
func hubAgentName(fs *flag.FlagSet, cf commonFlags) string {
	if !set(fs, "agent") {
		return ""
	}
	return cf.agent
}

// localOnly refuses the flags that mean "act on this machine" when the request
// is going to a hub. Silently ignoring them is the one behavior that would be
// worse than an error: `send --hub … --dry-run` would appear to have shown the
// command line it was never going to run.
func localOnly(fs *flag.FlagSet, cmd string, names ...string) error {
	for _, name := range names {
		if set(fs, name) {
			return fmt.Errorf("%s: --%s only applies to a local agent; it has no meaning for --hub "+
				"(the hub's own adapter owns that side, see docs/PRINCIPLES.md rule 8)", cmd, name)
		}
	}
	return nil
}

// sessionsViaHub is `roostd sessions --hub`: the same list, from the hub.
func sessionsViaHub(ctx context.Context, hf hubFlags, name, cmd string, limit int, background bool) error {
	prefix, err := hubPrefix(name, cmd)
	if err != nil {
		return err
	}
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", fmt.Sprint(limit))
	}
	if background {
		q.Set("include_background", "1")
	}
	path := prefix + "/sessions"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	body, err := hubCall(ctx, hf.url, hubToken(hf.token), http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	var v struct {
		Sessions []proto.Session `json:"sessions"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("%s: hub returned non-JSON: %w", cmd, err)
	}
	// Adapters always answer with a slice, so this encodes as [] and not null —
	// the same bytes the local path prints.
	if v.Sessions == nil {
		v.Sessions = []proto.Session{}
	}
	fmt.Fprintf(os.Stderr, "hub: channel service %s\n", strings.TrimRight(hf.url, "/"))
	return emit(v.Sessions)
}

// transcriptViaHub is `roostd transcript --hub`: one session's events, with the
// same cursor the local adapter takes. `--expand` is expand=1 (M11-C3).
func transcriptViaHub(ctx context.Context, hf hubFlags, name, cmd, id string, sinceID int64, limit int, expand bool) error {
	prefix, err := hubPrefix(name, cmd)
	if err != nil {
		return err
	}
	q := url.Values{}
	if sinceID > 0 {
		q.Set("since_id", fmt.Sprint(sinceID))
	}
	if limit > 0 {
		q.Set("limit", fmt.Sprint(limit))
	}
	if expand {
		q.Set("expand", "1")
	}
	path := prefix + "/sessions/" + url.PathEscape(id) + "/transcript"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	body, err := hubCall(ctx, hf.url, hubToken(hf.token), http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	var v struct {
		Events []proto.Event `json:"events"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("%s: hub returned non-JSON: %w", cmd, err)
	}
	if v.Events == nil {
		v.Events = []proto.Event{}
	}
	fmt.Fprintf(os.Stderr, "hub: channel service %s\n", strings.TrimRight(hf.url, "/"))
	return emit(v.Events)
}

// screenViaHub is `roostd screen --hub`: the terminal as the terminal, read
// from the machine the hub serves. It prints the runtime's own answer whole
// (text, how, complete, why) rather than only the text, because the point of
// this read over `transcript` is precisely that a screen is not a message: a
// caller that dropped "how"/"complete" would be showing text it cannot
// describe.
func screenViaHub(ctx context.Context, hf hubFlags, name, cmd, id string, lines int) error {
	prefix, err := hubPrefix(name, cmd)
	if err != nil {
		return err
	}
	path := prefix + "/sessions/" + url.PathEscape(id) + "/screen"
	if lines > 0 {
		path += "?lines=" + url.QueryEscape(fmt.Sprint(lines))
	}
	body, err := hubCall(ctx, hf.url, hubToken(hf.token), http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	var v struct {
		Text     string `json:"text"`
		Lines    int    `json:"lines"`
		How      string `json:"how"`
		Complete *bool  `json:"complete"`
		Why      string `json:"why"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("%s: hub returned non-JSON: %w", cmd, err)
	}
	fmt.Fprintf(os.Stderr, "hub: channel service %s\n", strings.TrimRight(hf.url, "/"))
	return emit(v)
}

// keysViaHub is `roostd keys --hub`: keystrokes into the pane the hub's screen
// read shows. The workspace gate stays on the serving side (--probe-workspace on
// `roostd serve`) — the command refuses the flag outright rather than sending
// one the hub would ignore, so a caller cannot come to believe they chose it.
func keysViaHub(ctx context.Context, hf hubFlags, name, id, text string, keys []string) error {
	prefix, err := hubPrefix(name, "keys")
	if err != nil {
		return err
	}
	body, err := json.Marshal(struct {
		Text string   `json:"text,omitempty"`
		Keys []string `json:"keys,omitempty"`
	}{Text: text, Keys: keys})
	if err != nil {
		return fmt.Errorf("keys: encode body: %w", err)
	}
	path := prefix + "/sessions/" + url.PathEscape(id) + "/keys"
	answer, err := hubCall(ctx, hf.url, hubToken(hf.token), http.MethodPost, path, body)
	if err != nil {
		return err
	}
	var v struct {
		SessionID string   `json:"session_id"`
		Text      string   `json:"text"`
		Keys      []string `json:"keys"`
		Screen    struct {
			Text     string `json:"text"`
			Lines    int    `json:"lines"`
			How      string `json:"how"`
			Complete *bool  `json:"complete"`
			Why      string `json:"why"`
		} `json:"screen"`
	}
	if err := json.Unmarshal(answer, &v); err != nil {
		return fmt.Errorf("keys: hub returned non-JSON: %w", err)
	}
	fmt.Fprintf(os.Stderr, "hub: channel service %s"+"\n", strings.TrimRight(hf.url, "/"))
	return emit(v)
}

// searchViaHub is `roostd search --hub`: the agent's own index, queried on the
// machine serving the hub, printed as the same bare hit array the local path
// prints.
//
// `--source` travels with the query instead of being applied here, because the
// filter already lives inside the adapter (M13-C4: the service has no source
// parameter, so the adapter over-fetches and cuts). Filtering on this side as
// well would only shrink the window the adapter was told to ask for.
//
// A hub whose agent has no index answers 501 `unsupported`; that error surfaces
// as an error, never as `[]`, so "nothing matched" stays distinguishable from
// "this channel cannot search" (the same distinction the app draws with
// errUnsupported).
func searchViaHub(ctx context.Context, hf hubFlags, name, cmd, query string, limit int, source string) error {
	prefix, err := hubPrefix(name, cmd)
	if err != nil {
		return err
	}
	// limit is always sent: the CLI's default (20) is what the hub would default
	// to anyway, and sending it keeps `--limit 0` ("the adapter's own default")
	// meaning the same thing on both sides instead of being replaced by 20.
	q := url.Values{}
	q.Set("q", query)
	q.Set("limit", fmt.Sprint(limit))
	if source != "" {
		q.Set("source", source)
	}
	body, err := hubCall(ctx, hf.url, hubToken(hf.token), http.MethodGet, prefix+"/search?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	var v struct {
		Hits []proto.SearchHit `json:"hits"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("%s: hub returned non-JSON: %w", cmd, err)
	}
	if v.Hits == nil {
		v.Hits = []proto.SearchHit{}
	}
	fmt.Fprintf(os.Stderr, "hub: channel service %s\n", strings.TrimRight(hf.url, "/"))
	return emit(v.Hits)
}

// sendViaHub runs one turn on the hub's agent. The turn runs in the hub
// process, not here: there is no child process to own, which is the point —
// a phone-sized shell or a laptop with no agent installed can send into a
// session that lives on the machine serving the hub.
//
// `--stream` is refused rather than faked: the hub's /send answers one JSON
// body when the turn ends (it has no per-frame channel to this client), so
// "print each frame as it arrives" would be a promise this path cannot keep.
func sendViaHub(ctx context.Context, hf hubFlags, name, cmd string, req sendVia) error {
	if req.stream {
		return fmt.Errorf("%s: --stream is not available with --hub: the hub answers one body when the turn ends "+
			"(open the app, or run the turn on the hub's machine, to watch it frame by frame)", cmd)
	}
	prefix, err := hubPrefix(name, cmd)
	if err != nil {
		return err
	}
	timeout := req.timeout
	var path string
	payload := map[string]any{"text": req.text}
	if req.newSession {
		path = prefix + "/sessions"
		if req.cwd != "" {
			payload["cwd"] = req.cwd
		}
	} else {
		path = prefix + "/sessions/" + url.PathEscape(req.id) + "/send"
	}
	// The hub bounds the turn with --send-timeout; asking for more than that is
	// answered honestly by the hub (a timeout error), not silently shortened
	// here. timeout_ms is only sent when the caller named one: the hub's own
	// default stays the default, and the client's deadline is the turn plus
	// slack for the reply.
	wait := 30 * time.Second
	if timeout > 0 {
		path += "?timeout_ms=" + url.QueryEscape(fmt.Sprint(timeout.Milliseconds()))
		wait = timeout + 30*time.Second
	}
	body, err := hubCallTimeout(ctx, hf.url, hubToken(hf.token), http.MethodPost, path, payload, wait)
	if err != nil {
		return err
	}
	var v struct {
		SessionID string            `json:"session_id"`
		Events    []proto.SendEvent `json:"events"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("%s: hub returned non-JSON: %w", cmd, err)
	}
	if v.SessionID != "" {
		fmt.Fprintf(os.Stderr, "session_id: %s (via %s)\n", v.SessionID, "hub")
	}
	switch {
	case req.jsonOut:
		if v.Events == nil {
			v.Events = []proto.SendEvent{}
		}
		return emit(v.Events)
	default:
		// The hub's reply carries the frames, not a rendered answer, so the
		// answer is rebuilt by the same rule the Hermes adapter uses to fill
		// SendResult.Text (internal/agent/hermes/send.go): concatenate assistant
		// text, and let a turn result's own text replace it.
		if text := answerText(v.Events); text != "" {
			fmt.Println(text)
		}
	}
	return nil
}

// interruptViaHub is `roostd interrupt --hub`: the same stop, delivered to the
// hub's agent (M41-C7). The hub answers `{ok, session_id}`, and that is exactly
// the shape the local path prints, so stdout stays the bytes a script already
// parses (`{"ok":true,"session_id":"…"}`) whether the turn is here or there.
//
// A hub whose agent cannot stop a turn answers 501 `unsupported`; that surfaces
// as the hub's own words ("this adapter cannot interrupt a turn") rather than a
// silent success — a stop that did not happen must never look like one.
func interruptViaHub(ctx context.Context, hf hubFlags, name, cmd, id string) error {
	prefix, err := hubPrefix(name, cmd)
	if err != nil {
		return err
	}
	path := prefix + "/sessions/" + url.PathEscape(id) + "/interrupt"
	body, err := hubCall(ctx, hf.url, hubToken(hf.token), http.MethodPost, path, nil)
	if err != nil {
		return err
	}
	var v struct {
		OK        bool   `json:"ok"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("%s: hub returned non-JSON: %w", cmd, err)
	}
	if !v.OK {
		// A 200 without ok would otherwise print a success nobody claimed.
		return fmt.Errorf("%s: hub answered without ok for session %s", cmd, id)
	}
	fmt.Fprintf(os.Stderr, "hub: channel service %s\n", strings.TrimRight(hf.url, "/"))
	return emit(map[string]any{"ok": true, "session_id": id})
}

// sendVia is what sendViaHub needs from the parsed `send` flags: no adapter, no
// agent process, just the request.
type sendVia struct {
	id         string
	newSession bool
	text       string
	cwd        string
	timeout    time.Duration
	stream     bool
	jsonOut    bool
}

// answerText is the final answer as the frames carry it. It is the Hermes
// adapter's own rule, spelled once here because the hub transports frames and
// not a SendResult.
func answerText(events []proto.SendEvent) string {
	var b strings.Builder
	for _, ev := range events {
		switch ev.Type {
		case proto.EventAssistantText:
			b.WriteString(ev.Text)
		case proto.EventTurnResult:
			if ev.Text != "" {
				b.Reset()
				b.WriteString(ev.Text)
			}
		}
	}
	return b.String()
}
