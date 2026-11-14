// Package herdr is the herdr TUI adapter (M6-H1). It is deliberately the
// thinnest adapter in roost: herdr is a discovery + routing layer, not an agent
// protocol (docs/PLAN.md D2/D5).
//
//   - discovery: `herdr agent list` says which panes hold an agent, what that
//     agent is (pi / codex / claude / …), where its own session file is
//     (`agent_session`), its cwd and its status;
//   - routing: when `agent_session` is a file path whose source names an agent
//     roost already understands (herdr:pi, herdr:codex), the transcript comes
//     from that agent's own log — never from the terminal;
//   - fallback: only for an agent roost does not know (or a session ref that is
//     not a path) does this adapter scrape the pane with `herdr agent read`.
//     That text carries TUI borders and is a last resort, not a source of truth.
//
// Hard rules for this package:
//   - READ ONLY. The only herdr invocations are `herdr agent list` and
//     `herdr agent read`. There is no prompt / send-keys / pane close / split /
//     workspace command anywhere in this package: the user is working in that
//     TUI, and typing into it would be destructive.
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

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// AgentName is the adapter id used with --agent.
const AgentName = "herdr"

// herdrBin is looked up on PATH when Adapter.BinPath and $HERDR_BIN are empty.
const herdrBin = "herdr"

// Session sources this adapter routes natively. Anything else falls back to the
// pane screen (read.go).
const (
	piSource    = "herdr:pi"
	codexSource = "herdr:codex"
)

// Adapter is the herdr TUI adapter: discovery through `herdr agent list`,
// transcripts through the agent's own session file, pane scraping only as a
// last resort.
type Adapter struct {
	// BinPath is the herdr executable. Empty means $HERDR_BIN, then "herdr" on
	// PATH. Tests point it at testdata/fake-herdr.sh.
	BinPath string
}

// Open resolves the herdr executable. Unlike the file-based adapters there is
// no directory to validate: herdr's state lives behind its own server, so the
// only thing to check early is that the CLI can be run at all.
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

// Close implements agent.Adapter. Nothing is held open between calls: every
// call runs one short-lived herdr child and reads one file.
func (a *Adapter) Close() error { return nil }

// Capabilities implements agent.Adapter. M6-H1 is the read-only milestone:
// discovery, status and transcript. Send / New / Resume are deliberately not
// declared — the only way to talk to a pane in this milestone would be
// `herdr agent prompt`/`send-keys`, which types into the user's live terminal.
func (a *Adapter) Capabilities() agent.Cap { return agent.CapList | agent.CapRead }

// Send implements agent.Adapter by refusing. It returns before running any
// command: nothing in this package may touch the pane's input stream.
func (a *Adapter) Send(ctx context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	return nil, errors.New("herdr: send is not supported in this milestone (M6-H1 is read-only: list / status / transcript); " +
		"writing to a herdr pane would type into the user's live terminal")
}

// Search implements agent.Adapter by refusing: the capability is not declared,
// and an empty hit list would read as "no matches" instead of "unsupported".
func (a *Adapter) Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	return nil, errors.New("herdr: search is not supported (Capabilities has no search bit)")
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
	bin := a.bin()
	cmd := exec.CommandContext(ctx, bin, args...)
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
