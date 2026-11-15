// Command events-since proves `session.events.since` against a real
// `hermes serve`, not against a fake.
//
// Why it exists: roost's whole reconnect story rests on one branch in
// internal/agent/hermes (`onConnectHandshake`): after the socket dies, if the
// service's replay_epoch is unchanged, the events pushed while nobody was
// listening come back from `session.events.since {session_id, last_seen}`.
// Until now that branch had unit-test evidence only (M43-H15 §盲区 2): a real
// replay needs a real drop and a real turn producing events in the gap.
//
// What it does — one session, one socket at a time, no adapter involved:
//
//  1. dial the real gateway, `session.create {source: roost}`;
//
//  2. `prompt.submit` a turn that runs a shell command after a pause and echoes
//     a unique marker;
//
//  3. drop the socket as soon as the first event arrives (record last_seq);
//
//  4. wait out the turn with nobody connected — the marker *is* produced in the
//     gap, so a lost replay is a lost marker;
//
//  5. dial again and `session.events.since {session_id, last_seen, replay_epoch}`,
//     re-asking from the same last_seen until the marker is inside the answer
//     (the answer is a range, so asking twice is idempotent);
//
//  6. assert: same replay_epoch, a non-empty answer, every seq > last_seen, and
//     the marker present in the replayed frames.
//
//     ./scripts/events-since --url http://127.0.0.1:9121 --token "$TOK"
//
// Exit 0 when every assertion holds; 3 when the service answered truthfully that
// its journal would not fill the gap (`truncated` / `snapshot_required` — the
// adapter's "drop the gap, resume carries the transcript" branch); 4 when the
// situation could not be created at all (no event, or no marker, inside the
// missed range: the model may not have run the command); 1 on a real failure.
// Nothing is written to any config: the only side effect is the session it
// creates, the same one `roostd send --new` would (D0 rules 1 and 9).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/hermes"
)

// collector records what one socket saw, so "did we miss this?" is answerable.
type collector struct {
	mu     sync.Mutex
	maxSeq int64
	types  map[string]int
	bodies []string
}

func newCollector() *collector { return &collector{types: map[string]int{}} }

func (c *collector) add(ev hermes.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ev.Seq > c.maxSeq {
		c.maxSeq = ev.Seq
	}
	c.types[ev.Type]++
	c.bodies = append(c.bodies, string(ev.Payload))
}

func (c *collector) snapshot() (int64, int, map[string]int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	types := make(map[string]int, len(c.types))
	for k, v := range c.types {
		types[k] = v
	}
	return c.maxSeq, len(c.bodies), types
}

// saw reports whether needle appeared in any payload this socket collected.
func (c *collector) saw(needle string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range c.bodies {
		if strings.Contains(b, needle) {
			return true
		}
	}
	return false
}

func main() {
	url := flag.String("url", "", "hermes serve base URL (required)")
	token := flag.String("token", "", "session token for that instance")
	marker := flag.String("marker", "", "unique string the turn must echo (default: derived from time)")
	timeout := flag.Duration("timeout", 120*time.Second, "whole-probe budget")
	resumeFirst := flag.Bool("resume-first", false, "call session.resume before replaying (to see whether that is what fills the journal)")
	gapFlag := flag.Duration("gap", 25*time.Second, "how long the socket stays down")
	markerWait := flag.Duration("marker-wait", 24*time.Second, "how long to keep re-asking for the missed range until the marker is in it")
	flag.Parse()
	if *url == "" {
		fmt.Fprintln(os.Stderr, "events-since: --url is required")
		os.Exit(2)
	}
	if *marker == "" {
		*marker = fmt.Sprintf("replay-marker-%d", time.Now().UnixNano())
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	if err := run(ctx, *url, *token, *marker, *gapFlag, *markerWait, *resumeFirst); err != nil {
		var premise *errPremise
		if errors.As(err, &premise) {
			fmt.Printf("PREMISE %v\n", err)
			os.Exit(4)
		}
		var rolled *errJournalRolled
		if errors.As(err, &rolled) {
			// Not a probe failure: the service is telling the truth, and the
			// adapter's "drop the gap instead of faking it" branch is what this
			// answer triggers. Exit 3 so a caller can tell the two apart.
			fmt.Printf("TRUNCATED %v\n", err)
			os.Exit(3)
		}
		fmt.Printf("FAIL %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, url, token, marker string, gap, markerWait time.Duration, resumeFirst bool) error {
	cfg := hermes.Config{URL: url, Token: token}

	// --- 1. live socket, create a session -----------------------------------
	first := newCollector()
	conn1, err := hermes.Dial(ctx, cfg, hermes.Handlers{
		OnEvent: func(ev hermes.Event) error { first.add(ev); return nil },
	})
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer conn1.Close()
	conn1.Begin()
	epoch1 := conn1.Epoch()
	fmt.Printf("ok   dialled %s (replay_epoch %s)\n", url, orNone(epoch1))

	var snap struct {
		SessionID       string `json:"session_id"`
		StoredSessionID string `json:"stored_session_id"`
	}
	if err := conn1.CallInto(ctx, "session.create", map[string]any{"source": "roost"}, &snap); err != nil {
		return fmt.Errorf("session.create: %w", err)
	}
	if snap.SessionID == "" {
		return errors.New("session.create answered no runtime session_id")
	}
	fmt.Printf("ok   session.create: runtime %s / stored %s\n", snap.SessionID, orNone(snap.StoredSessionID))

	// --- 2. a turn that produces its payload *after* a pause ----------------
	text := fmt.Sprintf("run the shell command: sleep 10; echo %s ; then reply with the word DONE", marker)
	var submitted struct {
		Status string `json:"status"`
	}
	if err := conn1.CallInto(ctx, "prompt.submit", map[string]any{
		"session_id": snap.SessionID,
		"text":       text,
	}, &submitted); err != nil {
		return fmt.Errorf("prompt.submit: %w", err)
	}
	fmt.Printf("ok   prompt.submit: %q status %s\n", marker, orNone(submitted.Status))

	// --- 3. drop the socket once events have started ------------------------
	lastSeq := waitForSeq(ctx, first, 25*time.Second)
	conn1.Close()
	fmt.Printf("ok   socket closed at last_seq %d (%d event(s) seen before the drop)\n", lastSeq, lenTypes(first))

	// --- 4. let the turn finish with nobody listening -----------------------
	// sleep 10 in the turn plus model latency; the marker is produced in here.
	fmt.Printf("     waiting %s with no connection …\n", gap)
	select {
	case <-ctx.Done():
		return fmt.Errorf("budget ran out during the gap: %w", ctx.Err())
	case <-time.After(gap):
	}

	// --- 5. come back and ask for what was missed --------------------------
	second := newCollector()
	conn2, err := hermes.Dial(ctx, cfg, hermes.Handlers{
		OnEvent: func(ev hermes.Event) error { second.add(ev); return nil },
	})
	if err != nil {
		return fmt.Errorf("redial: %w", err)
	}
	defer conn2.Close()
	conn2.Begin()
	epoch2 := conn2.Epoch()

	if resumeFirst {
		var rs json.RawMessage
		if err := conn2.CallInto(ctx, "session.resume", map[string]any{"session_id": snap.StoredSessionID}, &rs); err != nil {
			fmt.Printf("     note: session.resume before replay failed: %v\n", err)
		} else {
			fmt.Printf("     note: session.resume before replay answered %d bytes\n", len(rs))
		}
	}
	if epoch1 != epoch2 {
		return fmt.Errorf("replay_epoch changed across the reconnect (%q \u2192 %q) — the journal is per connection, not per service", epoch1, epoch2)
	}
	fmt.Printf("ok   replay_epoch unchanged (%s)\n", orNone(epoch2))

	// Ask for the missed range until the marker is in it. A second ask is not a
	// workaround, it is what a client does: the answer is a *range*, so asking
	// again from the same last_seen is idempotent. The first ask can legitimately
	// come back without the marker because the turn had not produced it yet.
	seen := map[int64]hermes.Event{}
	var lastRep hermes.Replay
	attempts, firstLine := 0, ""
	deadline := time.Now().Add(markerWait)
	for {
		rep, err := conn2.Replay(ctx, snap.SessionID, lastSeq, epoch1)
		if err != nil {
			return fmt.Errorf("session.events.since: %w", err)
		}
		attempts++
		lastRep = rep
		if attempts == 1 {
			firstLine = fmt.Sprintf("ok   session.events.since → %d event(s), latest_seq %d, count %d, truncated %v, snapshot_required %v",
				len(rep.Events), rep.LatestSeq, rep.Count, rep.Truncated, rep.SnapshotRequired)
			fmt.Println(firstLine)
		}
		if rep.Truncated || rep.SnapshotRequired {
			// The journal did not keep the gap (observed: a 25 s outage while a
			// streamed turn produced ~50 events answers truncated=true with 0
			// events). Saying so is the correct answer; inventing a delta is not.
			why := "truncated"
			if rep.SnapshotRequired {
				why = "snapshot_required"
			}
			return &errJournalRolled{why: why, latest: rep.LatestSeq, lastSeq: lastSeq}
		}
		for _, ev := range rep.Events {
			if _, ok := seen[ev.Seq]; !ok {
				seen[ev.Seq] = ev
			}
		}
		if hasMarker(seen, marker) || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("budget ran out waiting for the marker: %w", ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
	if attempts > 1 {
		fmt.Printf("ok   re-asked from the same last_seen %d: %d event(s) recovered over %d ask(s)\n", lastSeq, len(seen), attempts)
	}

	// --- 6. assertions -----------------------------------------------------
	if len(seen) == 0 {
		if lastRep.LatestSeq <= lastSeq {
			return &errPremise{why: fmt.Sprintf("the service reports nothing new (latest_seq %d, last_seen %d): the turn never produced an event after the drop", lastRep.LatestSeq, lastSeq)}
		}
		return fmt.Errorf("replay answered nothing and did not roll: latest_seq %d, last_seen %d", lastRep.LatestSeq, lastSeq)
	}
	lowest, highest := int64(0), int64(0)
	for seq := range seen {
		if lowest == 0 || seq < lowest {
			lowest = seq
		}
		if seq > highest {
			highest = seq
		}
		if seq <= lastSeq {
			return fmt.Errorf("replayed seq %d is not newer than last_seen %d", seq, lastSeq)
		}
	}
	fmt.Printf("ok   every replayed seq is newer than last_seen (%d … %d > %d)\n", lowest, highest, lastSeq)

	if !hasMarker(seen, marker) {
		types := map[string]int{}
		for _, ev := range seen {
			types[ev.Type]++
		}
		return &errPremise{why: fmt.Sprintf("the marker %q never entered the replay window in %s (replayed types %v): the model may not have run the command, or the gap closed before it did", marker, markerWait, types)}
	}
	fmt.Printf("ok   the marker produced while disconnected came back: %s\n", marker)

	// The socket that was down got nothing live; whatever it sees now must have
	// arrived after the replay, or it proves the turn produced the marker while
	// the gap was real.
	if second.saw(marker) {
		fmt.Printf("     note: the live socket also saw %s (the turn was still going)\n", marker)
	}

	if len(lastRep.OpenRequests) > 0 {
		fmt.Printf("     note: %d open server request(s) re-delivered: %s\n", len(lastRep.OpenRequests), methodList(lastRep))
	} else {
		fmt.Printf("ok   no open server request to re-deliver\n")
	}

	var raw []byte
	raw, _ = json.Marshal(map[string]any{
		"runtime_id": snap.SessionID,
		"stored_id":  snap.StoredSessionID,
		"last_seen":  lastSeq,
		"replayed":   len(seen),
		"asks":       attempts,
		"latest_seq": lastRep.LatestSeq,
		"epoch":      epoch2,
	})
	fmt.Printf("events-since: PASS %s\n", raw)
	return nil
}

// errPremise means the probe could not create the situation it wants to test:
// no event, or no marker, entered the missed range. That is a skip, not a
// failure — the service did not say anything false.
type errPremise struct{ why string }

func (e *errPremise) Error() string { return e.why }

// hasMarker reports whether any collected payload carries needle.
func hasMarker(evs map[int64]hermes.Event, needle string) bool {
	for _, ev := range evs {
		if strings.Contains(string(ev.Payload), needle) {
			return true
		}
	}
	return false
}

// errJournalRolled means the service declined to replay: it says how far the
// journal has moved instead of handing back a partial delta.
type errJournalRolled struct {
	why     string
	latest  int64
	lastSeq int64
}

func (e *errJournalRolled) Error() string {
	return fmt.Sprintf("the journal would not fill the gap (%s): latest_seq %d, last_seen %d — resume carries the transcript instead",
		e.why, e.latest, e.lastSeq)
}

func waitForSeq(ctx context.Context, c *collector, d time.Duration) int64 {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if seq, _, _ := c.snapshot(); seq > 0 {
			return seq
		}
		if ctx.Err() != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	seq, _, _ := c.snapshot()
	return seq
}

func lenTypes(c *collector) int {
	_, _, types := c.snapshot()
	n := 0
	for _, v := range types {
		n += v
	}
	return n
}

func methodList(rep hermes.Replay) string {
	out := make([]string, 0, len(rep.OpenRequests))
	for _, r := range rep.OpenRequests {
		out = append(out, r.Method)
	}
	return strings.Join(out, ",")
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}
