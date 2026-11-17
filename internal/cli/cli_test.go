package cli

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/claude"
	"github.com/vst93/roost/internal/agent/codex"
	hermesagent "github.com/vst93/roost/internal/agent/hermes"
	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/hub"
	"github.com/vst93/roost/internal/proto"
)

// captureStdout runs fn with os.Stdout redirected, and returns what it printed.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	orig := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	runErr := fn()
	w.Close()
	out := <-done
	return out, runErr
}

// closedPort returns an address nothing is listening on.
func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return "http://" + addr
}

// TestConnectUnreachableExitsNonZero is the M7-H1 onboarding contract: no
// service → an error (so main exits 1) whose text carries the one copyable
// command. There is no read-only fallback to fall into.
func TestConnectUnreachableExitsNonZero(t *testing.T) {
	url := closedPort(t)
	out, err := captureStdout(t, func() error {
		return Run([]string{"connect", "--agent", "hermes",
			"--hermes-url", url, "--hermes-token", "roost-test"})
	})
	if err == nil {
		t.Fatal("connect to a closed port returned no error (exit code would be 0)")
	}
	msg := err.Error()
	for _, want := range []string{"hermes serve", "HERMES_DASHBOARD_SESSION_TOKEN", "--skip-build"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not mention %q", msg, want)
		}
	}
	if !strings.Contains(msg, url) {
		t.Errorf("error %q does not name the endpoint it tried", msg)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("stdout = %q, want nothing on a failed connect", out)
	}
}

// TestConnectReportsHealthAndCount is the happy path: the three answers a person
// wants before trusting the connection (is it up, does it want a token, how many
// sessions).
func TestConnectReportsHealthAndCount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/health":
			_, _ = w.Write([]byte(`{"ok":true,"version":"0.23.1","auth_required":true}`))
		case "/api/sessions":
			if r.Header.Get("X-Hermes-Session-Token") != "roost-test" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"detail":"invalid session token"}`))
				return
			}
			_, _ = w.Write([]byte(`{"sessions":[{"id":"s1","source":"gui"}],"total":194}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	out, err := captureStdout(t, func() error {
		return Run([]string{"connect", "--agent", "hermes", "--json",
			"--hermes-url", srv.URL, "--hermes-token", "roost-test"})
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	var got struct {
		OK           bool   `json:"ok"`
		URL          string `json:"url"`
		AuthRequired bool   `json:"auth_required"`
		Sessions     int    `json:"sessions"`
		Version      string `json:"version"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output %q is not JSON: %v", out, err)
	}
	if !got.OK || !got.AuthRequired || got.Sessions != 194 || got.Version != "0.23.1" {
		t.Errorf("connect reported %+v", got)
	}
	if got.URL != srv.URL {
		t.Errorf("url = %q, want %q", got.URL, srv.URL)
	}
}

// TestConnectRefusedTokenSaysSo: a 401 is "your token is wrong", which is a
// different instruction from "start the service".
func TestConnectRefusedTokenSaysSo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/health":
			_, _ = w.Write([]byte(`{"ok":true,"version":"0.23.1","auth_required":true}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"invalid session token"}`))
		}
	}))
	defer srv.Close()

	_, err := captureStdout(t, func() error {
		return Run([]string{"connect", "--agent", "hermes",
			"--hermes-url", srv.URL, "--hermes-token", "wrong"})
	})
	if err == nil {
		t.Fatal("connect with a refused token returned no error")
	}
	if !strings.Contains(err.Error(), "token was refused") {
		t.Errorf("error = %v, want it to name the token as the problem", err)
	}
}

// TestSearchSourceFlag: the CLI passes --source down to the adapter and the
// JSON it prints carries each hit's source, so a filtered list is auditable
// from the terminal instead of silently shorter.
func TestSearchSourceFlag(t *testing.T) {
	var sawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions/search" {
			http.NotFound(w, r)
			return
		}
		sawQuery = r.URL.Query().Get("q")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[
			{"session_id":"cli-1","id":"cli-1","snippet":"…roost…","role":"user","source":"cli"},
			{"session_id":"fs-1","id":"fs-1","snippet":"…roost…","role":"user","source":"feishu"}
		]}`))
	}))
	defer srv.Close()

	out, err := captureStdout(t, func() error {
		return cmdSearch(context.Background(), []string{
			"--q", "roost", "--source", "feishu",
			"--hermes-url", srv.URL, "--json",
		})
	})
	if err != nil {
		t.Fatalf("cmdSearch: %v", err)
	}
	if sawQuery != "roost" {
		t.Errorf("service saw q=%q, want roost", sawQuery)
	}
	var hits []struct {
		SessionID string `json:"session_id"`
		Source    string `json:"source"`
	}
	if err := json.Unmarshal([]byte(out), &hits); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if len(hits) != 1 || hits[0].SessionID != "fs-1" || hits[0].Source != "feishu" {
		t.Fatalf("hits = %+v, want only the feishu row", hits)
	}

	// Without the flag both rows come back and each still names its source.
	out, err = captureStdout(t, func() error {
		return cmdSearch(context.Background(), []string{
			"--q", "roost", "--hermes-url", srv.URL, "--json",
		})
	})
	if err != nil {
		t.Fatalf("cmdSearch (unfiltered): %v", err)
	}
	hits = nil
	if err := json.Unmarshal([]byte(out), &hits); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if len(hits) != 2 {
		t.Fatalf("hits = %+v, want both rows", hits)
	}
}

// TestTokenRotateCLI is the M15-H6 operator path: `roostd token rotate` posts to
// the hub with the current bearer token and prints the new one as JSON, so a
// script can read it with jq -r .token.
func TestTokenRotateCLI(t *testing.T) {
	const current = "old-token"
	var sawMethod, sawPath, sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawMethod, sawPath, sawAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"` + strings.Repeat("ab", 32) + `",
			"previous_valid_until":"2026-11-15T12:05:00Z","grace_seconds":300,"persisted":true}`))
	}))
	defer srv.Close()

	out, err := captureStdout(t, func() error {
		return Run([]string{"token", "rotate", "--hub", srv.URL, "--token", current})
	})
	if err != nil {
		t.Fatalf("token rotate: %v", err)
	}
	if sawMethod != http.MethodPost || sawPath != "/api/v1/token/rotate" {
		t.Errorf("hub saw %s %s, want POST /api/v1/token/rotate", sawMethod, sawPath)
	}
	if sawAuth != "Bearer "+current {
		t.Errorf("Authorization = %q, want the current token", sawAuth)
	}
	var rot struct {
		Token              string `json:"token"`
		PreviousValidUntil string `json:"previous_valid_until"`
		Persisted          bool   `json:"persisted"`
	}
	if err := json.Unmarshal([]byte(out), &rot); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if len(rot.Token) != 64 || !rot.Persisted || rot.PreviousValidUntil == "" {
		t.Fatalf("rotation = %+v, want a 64-char persisted token with a grace window", rot)
	}

	// A hub that refuses the rotation must fail the command (exit 1), with the
	// hub's own words rather than a generic message.
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"rotation requires the current token"}}`))
	}))
	defer denied.Close()
	_, err = captureStdout(t, func() error {
		return Run([]string{"token", "rotate", "--hub", denied.URL, "--token", "stale"})
	})
	if err == nil || !strings.Contains(err.Error(), "current token") {
		t.Fatalf("err = %v, want the hub's refusal text", err)
	}

	// `token` with no action, and `token --hub`, are usage errors, not silence.
	if err := Run([]string{"token"}); err == nil || !strings.Contains(err.Error(), "rotate") {
		t.Errorf("bare token err = %v, want it to name the actions", err)
	}
}

// TestServeAgentFlagIsRepeatable covers the flag shape of M19-H10: one hub can
// serve several adapters, written either as repeated flags or one comma list.
func TestServeAgentFlagIsRepeatable(t *testing.T) {
	var m multiAgent
	for _, v := range []string{"hermes,herdr", "codex"} {
		if err := m.Set(v); err != nil {
			t.Fatalf("Set(%q): %v", v, err)
		}
	}
	want := []string{"hermes", "herdr", "codex"}
	if len(m) != len(want) {
		t.Fatalf("agents = %v, want %v", []string(m), want)
	}
	for i, name := range want {
		if m[i] != name {
			t.Fatalf("agents = %v, want %v", []string(m), want)
		}
	}
	if err := m.Set(" , "); err == nil {
		t.Error("an empty agent name was accepted")
	}
	if got := m.String(); got != "hermes,herdr,codex" {
		t.Errorf("String() = %q", got)
	}
}

func TestServeRefusesDuplicateAgent(t *testing.T) {
	// Two surfaces with one name would make /api/v1/agents/{name} ambiguous, so
	// the command refuses before opening anything.
	err := Run([]string{"serve", "--agent", "codex", "--token", "t",
		"--agent", "codex", "--listen", "127.0.0.1:0"})
	if err == nil || !strings.Contains(err.Error(), "given twice") {
		t.Fatalf("err = %v, want a duplicate-agent refusal", err)
	}
}

// TestServedBackendWiresTheCredentialHint is the wiring half of M30-H13: the
// hub can only forward an agent's explanation of a refused credential if
// `serve` handed it the value that can produce one. Hermes can (it reads the
// service's public /api/status); codex and claude have no credential of their
// own to explain, so their backend stays without it and their 502s keep the
// envelope they had.
func TestServedBackendWiresTheCredentialHint(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ha, err := hermesagent.Open(hermesapi.Config{URL: "http://127.0.0.1:9120"})
	if err != nil {
		t.Fatalf("hermes.Open: %v", err)
	}
	hb, _ := servedBackend(ctx, ha)
	if hb.AuthHinter == nil {
		t.Fatal("serve did not wire the hermes adapter's hint: a browser would read the bare 401")
	}

	ca, err := codex.Open(t.TempDir())
	if err != nil {
		t.Fatalf("codex.Open: %v", err)
	}
	hbc, _ := servedBackend(ctx, ca)
	if hbc.AuthHinter != nil {
		t.Errorf("codex was given a credential hinter (%T); it has no credential to explain", hbc.AuthHinter)
	}
}

// TestServedBackendSendsOnlyWhereTheAdapterCan (M94-S11): the hub's `send` bit
// and its 501 both come from this wiring. Every adapter has Send on the
// interface — claude's only ever refuses — so a `serve --agent claude` that
// handed the hub that method made the hub answer `send:true` and turn the
// refusal into a 502. The capability bit is the fact; the method is not.
func TestServedBackendSendsOnlyWhereTheAdapterCan(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dir := t.TempDir()
	// One empty history file is enough to open: this test is about the wiring,
	// not about what the adapter can read.
	if err := os.WriteFile(dir+"/history.jsonl", nil, 0o600); err != nil {
		t.Fatalf("history.jsonl: %v", err)
	}
	ca, err := claude.Open(dir)
	if err != nil {
		t.Fatalf("claude.Open: %v", err)
	}
	hb, _ := servedBackend(ctx, ca)
	if hb.Sender != nil {
		t.Fatalf("a read-only claude adapter was wired as the hub's sender (%T): a press would be a 502", hb.Sender)
	}
	if ca.Capabilities()&agent.CapSend != 0 {
		t.Fatalf("claude advertises send (%s): this test's premise is gone", ca.Capabilities())
	}

	xa, err := codex.Open(t.TempDir())
	if err != nil {
		t.Fatalf("codex.Open: %v", err)
	}
	hbx, _ := servedBackend(ctx, xa)
	if hbx.Sender != nil {
		t.Fatal("read-only codex was wired as a sender")
	}
}

// --- hub-side --agent: the mounted agents a CLI could not reach (M34) --------

// fakeAgent is a hub.Backend good enough to start a real hub: the three
// mandatory surfaces, plus Approver so that approvals/approve have something to
// route. It records what was answered, because "the request reached this agent"
// is the only claim these tests make.
type fakeAgent struct {
	pending  []proto.Approval
	answered []string
	replied  []string
}

func (f *fakeAgent) List(context.Context, agent.ListOptions) ([]proto.Session, error) {
	return nil, nil
}

func (f *fakeAgent) Transcript(context.Context, string, agent.Cursor, int) ([]proto.Event, agent.Cursor, error) {
	return nil, agent.Cursor{}, nil
}

func (f *fakeAgent) Send(context.Context, agent.SendRequest) (*agent.SendResult, error) {
	return &agent.SendResult{}, nil
}

func (f *fakeAgent) Pending() []proto.Approval { return f.pending }

func (f *fakeAgent) Approve(requestID, choice string) error {
	f.answered = append(f.answered, requestID+":"+choice)
	return nil
}

func (f *fakeAgent) Answer(requestID string, answers map[string]string) error {
	f.answered = append(f.answered, requestID+":answers")
	return nil
}

// Reply is the one-string answer a sudo/secret prompt takes (M58-H30).
func (f *fakeAgent) Reply(requestID, value string) error {
	f.replied = append(f.replied, requestID+":"+value)
	return nil
}

// backendOf fills in the hub's optional capability struct: the three mandatory
// surfaces plus Approver, which is what makes the approvals endpoints 200 here
// instead of 501.
func backendOf(f *fakeAgent) hub.Backend {
	return hub.Backend{Sessions: f, Transcript: f, Sender: f, Approvals: f, Replier: f}
}

// twoAgentHub serves `codex` at the bare paths and `herdr` mounted, which is how
// `roostd serve --agent codex --agent herdr` looks from the outside. Each agent
// has its own pending request, so the tests can tell whose answer came back.
func twoAgentHub(t *testing.T, primary, extra *fakeAgent) *httptest.Server {
	t.Helper()
	srv, err := hub.New(backendOf(primary), hub.Options{
		Token:       "tok",
		PrimaryName: "codex",
		Agents:      map[string]hub.Backend{"herdr": backendOf(extra)},
	})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return ts
}

// TestAgentsListsWhatTheHubServes covers `roostd agents`: the hub has been able
// to answer GET /api/v1/agents since M19-H10 and the app has read it since
// M20-H11, but the CLI had no way to ask — so a person had to remember the
// `roostd serve` command line to know which --agent names exist.
func TestAgentsListsWhatTheHubServes(t *testing.T) {
	primary := &fakeAgent{pending: []proto.Approval{{RequestID: "req-primary", Kind: "approval"}}}
	extra := &fakeAgent{pending: []proto.Approval{{RequestID: "req-herdr", Kind: "approval"}}}
	ts := twoAgentHub(t, primary, extra)

	out, err := captureStdout(t, func() error {
		return Run([]string{"agents", "--hub", ts.URL, "--token", "tok"})
	})
	if err != nil {
		t.Fatalf("agents: %v", err)
	}
	var got struct {
		Agents []struct {
			Name      string `json:"name"`
			Primary   bool   `json:"primary"`
			Approvals bool   `json:"approvals"`
			Send      bool   `json:"send"`
		} `json:"agents"`
		Count   int    `json:"count"`
		Primary string `json:"primary"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v %s", err, out)
	}
	if got.Count != 2 || got.Primary != "codex" {
		t.Fatalf("count/primary = %d/%q, want 2/codex (%s)", got.Count, got.Primary, out)
	}
	names := map[string]bool{}
	for _, a := range got.Agents {
		names[a.Name] = true
		// Both fakes implement Approver and Sender, so both flags must be true:
		// capability flags are how a caller knows a command will not 501.
		if !a.Approvals || !a.Send {
			t.Errorf("%s capabilities = approvals:%v send:%v, want both true", a.Name, a.Approvals, a.Send)
		}
	}
	if !names["codex"] || !names["herdr"] {
		t.Fatalf("names = %v, want codex and herdr", names)
	}

	// No --hub is a usage error that names the fix, not an empty list.
	if err := Run([]string{"agents"}); err == nil || !strings.Contains(err.Error(), "--hub") {
		t.Errorf("bare agents err = %v, want it to name --hub", err)
	}
}

// TestApprovalsReachTheMountedAgent is the bug this round fixes: every hub
// command used to hard-code /api/v1/*, so on a hub with more than one agent the
// CLI could only ever see the primary one — and `roostd approve` would answer
// into the wrong agent's pending map, which is worse than not answering.
func TestApprovalsReachTheMountedAgent(t *testing.T) {
	primary := &fakeAgent{pending: []proto.Approval{{RequestID: "req-primary", Kind: "approval"}}}
	extra := &fakeAgent{pending: []proto.Approval{{RequestID: "req-herdr", Kind: "approval"}}}
	ts := twoAgentHub(t, primary, extra)

	// Default: the primary agent, exactly as before.
	out, err := captureStdout(t, func() error {
		return Run([]string{"approvals", "--hub", ts.URL, "--token", "tok"})
	})
	if err != nil {
		t.Fatalf("approvals (primary): %v", err)
	}
	if !strings.Contains(out, "req-primary") || strings.Contains(out, "req-herdr") {
		t.Fatalf("primary approvals = %s, want only req-primary", out)
	}

	// --agent herdr: the mounted one.
	out, err = captureStdout(t, func() error {
		return Run([]string{"approvals", "--hub", ts.URL, "--token", "tok", "--agent", "herdr"})
	})
	if err != nil {
		t.Fatalf("approvals --agent herdr: %v", err)
	}
	if !strings.Contains(out, "req-herdr") || strings.Contains(out, "req-primary") {
		t.Fatalf("mounted approvals = %s, want only req-herdr", out)
	}

	// An agent the hub does not serve is the hub's refusal in the hub's words.
	_, err = captureStdout(t, func() error {
		return Run([]string{"approvals", "--hub", ts.URL, "--token", "tok", "--agent", "claude"})
	})
	if err == nil || !strings.Contains(err.Error(), "no such agent") {
		t.Fatalf("unknown agent err = %v, want the hub's \"no such agent\"", err)
	}
}

// TestApproveSendsAValue is M58-H30 in the CLI: a sudo/secret prompt has no
// choices and no question ids, so `--choice`/`--answer` could not answer it —
// `--value` sends the one string the service reads. The three flags are
// mutually exclusive, and each one lands in its own field on the wire.
func TestApproveSendsAValue(t *testing.T) {
	a := &fakeAgent{pending: []proto.Approval{{RequestID: "sudo-1", Kind: "sudo", WantsValue: true}}}
	ts := twoAgentHub(t, a, &fakeAgent{})

	if _, err := captureStdout(t, func() error {
		return Run([]string{"approve", "--hub", ts.URL, "--token", "tok",
			"--id", "sudo-1", "--value", "hunter2"})
	}); err != nil {
		t.Fatalf("approve --value: %v", err)
	}
	if len(a.replied) != 1 || a.replied[0] != "sudo-1:hunter2" {
		t.Fatalf("replied = %v, want one sudo-1:hunter2", a.replied)
	}
	if len(a.answered) != 0 {
		t.Fatalf("a value answer was counted as a clarify: %v", a.answered)
	}

	// Two answers in one command is refused before any round trip.
	if _, err := captureStdout(t, func() error {
		return Run([]string{"approve", "--hub", ts.URL, "--token", "tok",
			"--id", "sudo-1", "--value", "hunter2", "--choice", "once"})
	}); err == nil {
		t.Fatal("approve with both --value and --choice succeeded, want a local refusal")
	}
	if len(a.replied) != 1 {
		t.Fatalf("the refused command still sent a value: %v", a.replied)
	}
}

// TestApproveAnswersThroughTheMountedAgent is the other half: the answer has to
// land in the mounted agent's pending map, not the primary's.
func TestApproveAnswersThroughTheMountedAgent(t *testing.T) {
	primary := &fakeAgent{pending: []proto.Approval{{RequestID: "req-primary"}}}
	extra := &fakeAgent{pending: []proto.Approval{{RequestID: "req-herdr"}}}
	ts := twoAgentHub(t, primary, extra)

	if _, err := captureStdout(t, func() error {
		return Run([]string{"approve", "--hub", ts.URL, "--token", "tok",
			"--agent", "herdr", "--id", "req-herdr", "--choice", "once"})
	}); err != nil {
		t.Fatalf("approve --agent herdr: %v", err)
	}
	if len(extra.answered) != 1 || extra.answered[0] != "req-herdr:once" {
		t.Fatalf("mounted agent answered %v, want [req-herdr:once]", extra.answered)
	}
	if len(primary.answered) != 0 {
		t.Fatalf("primary agent answered %v; the answer went to the wrong agent", primary.answered)
	}

	// Without --agent the same command answers the primary one, so the flag is
	// additive rather than a changed default.
	if _, err := captureStdout(t, func() error {
		return Run([]string{"approve", "--hub", ts.URL, "--token", "tok",
			"--id", "req-primary", "--answer", "q-branch=main"})
	}); err != nil {
		t.Fatalf("approve (primary): %v", err)
	}
	if len(primary.answered) != 1 || primary.answered[0] != "req-primary:answers" {
		t.Fatalf("primary answered %v, want [req-primary:answers]", primary.answered)
	}
}

// TestHubAgentNameIsRefusedLocally pins the rule to the hub's own: a name the hub
// would never serve is a sentence from the CLI, not a 404 after a round trip —
// and above all not a path the CLI built by escaping its way out of /api/v1.
func TestHubAgentNameIsRefusedLocally(t *testing.T) {
	hit := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"approvals":[],"count":0}`))
	}))
	defer ts.Close()

	for _, name := range []string{"agents", "Herdr", "../admin", "a b", "-x", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		_, err := captureStdout(t, func() error {
			return Run([]string{"approvals", "--hub", ts.URL, "--agent", name})
		})
		if err == nil || !strings.Contains(err.Error(), "--agent") {
			t.Errorf("--agent %q err = %v, want a local refusal naming --agent", name, err)
		}
	}
	if hit {
		t.Fatal("a refused --agent still made a hub request")
	}

	// The two prefixes the CLI may build: the bare root and one escaped-free
	// segment, never a path with a slash in the agent's place.
	for in, want := range map[string]string{"": "/api/v1", "herdr": "/api/v1/agents/herdr"} {
		got, err := hubPrefix(in, "approvals")
		if err != nil || got != want {
			t.Errorf("hubPrefix(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

// TestCommandOfIsBare is M148-F6's seam on the hub's side: `serve` fills the 503
// envelope's command from commandOf, and commandOf must answer with the line to
// paste — not the "start it with: … (then check: …)" wrapper the terminal prints,
// which a window would put in a Copy block and hand back as a broken command.
func TestCommandOfIsBare(t *testing.T) {
	cfg := hermesapi.Config{URL: "http://127.0.0.1:9120"}
	a, err := hermesagent.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer a.Close()

	got := commandOf(a)
	want := "HERMES_DASHBOARD_SESSION_TOKEN='<token>' hermes serve --skip-build --port 9120"
	if got != want {
		t.Errorf("commandOf = %q, want %q", got, want)
	}
	// And the wrapper stays where it belongs: the prose hint.
	if hint := hintOf(a); !strings.Contains(hint, want) || hint == want {
		t.Errorf("hintOf = %q, want the command inside its sentence", hint)
	}
	// An adapter with no single command offers none, rather than a guess: a
	// claude-shaped adapter has files, not a service, so there is no line to run.
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "history.jsonl"), nil, 0o600); err != nil {
		t.Fatalf("seed claude history: %v", err)
	}
	claudeAdapter, err := claude.Open(root)
	if err != nil {
		t.Fatalf("open claude: %v", err)
	}
	if got := commandOf(claudeAdapter); got != "" {
		t.Errorf("commandOf(no StartCommand) = %q, want empty", got)
	}
}
