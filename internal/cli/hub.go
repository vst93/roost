package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/vst93/roost/internal/hub"
)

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
	if done, err := parseFlags(fs, args); done || err != nil {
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
		value     string
	)
	fs.StringVar(&hubURL, "hub", "", "hub base URL, e.g. http://127.0.0.1:7799 (required)")
	fs.StringVar(&token, "token", "", "hub bearer token (default: $ROOST_HUB_TOKEN)")
	fs.StringVar(&agentName, "agent", "", "which agent the hub serves (default: its primary; see `roostd agents`)")
	fs.StringVar(&id, "id", "", "request id from `roostd approvals` (required)")
	fs.StringVar(&choice, "choice", "", "approval choice, e.g. once|session|always|deny")
	fs.Var(&answer, "answer", "clarify answer as qid=text, repeatable")
	fs.StringVar(&value, "value", "", "value for a sudo/secret prompt (mutually exclusive with --choice/--answer)")
	if done, err := parseFlags(fs, args); done || err != nil {
		return err
	}
	set := 0
	if choice != "" {
		set++
	}
	if len(answer) > 0 {
		set++
	}
	if value != "" {
		set++
	}
	switch {
	case hubURL == "":
		return errors.New("approve: --hub is required: only the hub holding the agent connection can answer a pending request")
	case id == "":
		return errors.New("approve: --id is required")
	case set == 0:
		return errors.New("approve: one of --choice (approval), --answer (clarify) or --value (sudo/secret) is required")
	case set > 1:
		return errors.New("approve: --choice, --answer and --value are mutually exclusive")
	}
	payload := map[string]any{}
	switch {
	case choice != "":
		payload["choice"] = choice
	case value != "":
		payload["value"] = value
	default:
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
	if done, err := parseFlags(fs, args); done || err != nil {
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
	case "-h", "--help", "help":
		// token has its own action router, so --help used to land in the default
		// branch and read `token: unknown action "--help"` (M81-C17).
		fmt.Fprint(os.Stdout, `Usage of token:

  roostd token rotate --hub http://127.0.0.1:7799 [--token T]

rotate replaces the hub's bearer token; the old one keeps working for the
hub's --rotate-grace window (default 5m). "roostd token rotate --help" lists
that action's flags.
`)
		return nil
	default:
		return &usageError{fmt.Errorf("token: unknown action %q (supported: rotate)", args[0])}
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
	if done, err := parseFlags(fs, args); done || err != nil {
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
	return hubCallTimeout(ctx, base, token, method, path, in, 30*time.Second)
}

// hubCallTimeout is hubCall with the caller's own client deadline. Only the
// commands that wait for an agent turn pass one: a send is bounded by
// --timeout, and a 30 s client timeout would cut every real turn short.
func hubCallTimeout(ctx context.Context, base, token, method, path string, in any, timeout time.Duration) ([]byte, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, fmt.Errorf("hub: bad --hub URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("hub: --hub must be http(s), got %q", u.Scheme)
	}
	// A path may carry its query ("?limit=3"): the query belongs in
	// RawQuery, not in Path, or the hub sees one long percent-encoded segment
	// and answers 404.
	rel, raw, _ := strings.Cut(path, "?")
	u.Path = strings.TrimRight(u.Path, "/") + rel
	if raw != "" {
		u.RawQuery = raw
	}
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
	client := &http.Client{Timeout: timeout}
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
