package tasks

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/core"
)

// Module is the Tasks scheduler: it reconciles persisted runs, polls active
// agent panes and dispatches queued tasks. Only one tick runs at a time.
type Module struct {
	st    *Store
	dir   string
	herdr *herdrClient
	tick  time.Duration // default 2s; tests may shorten

	// idleDelay is how long a run must sit idle before its work is committed.
	// Defaults to 10s; tests may shorten.
	idleDelay time.Duration

	// promptWait bounds how long executeRun retries a prompt while the agent
	// is not yet ready. Defaults to 120s; tests may shorten.
	promptWait time.Duration

	// busyGrace is how long a run may sit idle without ever reporting
	// "working" before it is considered finished. Defaults to 45s; tests may
	// disable it.
	busyGrace time.Duration

	// integrationGrace bounds how long a run may sit in the integrating
	// phase before the periodic sweep hands the task back to review with its
	// work preserved. Defaults to 5m; tests may shorten it.
	integrationGrace time.Duration

	// maintainEvery is how often the periodic safety sweep repairs stale
	// task/run states and retries interrupted cleanup. Defaults to 30s; tests
	// may shorten it.
	maintainEvery time.Duration

	// staleGrace keeps the periodic sweep from racing a normal transition
	// between a run ending and its task state being written. Defaults to 5s;
	// tests may zero it.
	staleGrace time.Duration

	mu      sync.Mutex
	started bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	// wake asks the loop to reconcile and dispatch now instead of waiting for
	// the next tick, so configuration and queue changes apply immediately.
	wake chan struct{}

	// runCancels lets a stop/cancel action interrupt in-flight prompt and
	// finish work (ACP or herdr). Entries are slices so a run that moved from
	// prompting to finishing keeps both cancels active.
	cancelMu   sync.Mutex
	runCancels map[string][]*runCancelEntry

	// finishMu guards finishing, which claims one asynchronous finish pass per
	// run so two ticks or a recovery sweep cannot integrate the same run twice.
	finishMu  sync.Mutex
	finishing map[string]bool

	// bootReconciled is set by the first reconcile call, which runs at Start
	// and handles runs persisted by a previous process as interrupted.
	bootReconciled bool

	// integMu guards integLocks, which serializes integration work per repo.
	integMu    sync.Mutex
	integLocks map[string]*sync.Mutex

	// changesMu guards changeChecks, a small cache of the per-task
	// has-file-changes answer for idle tasks so list refreshes do not run a
	// git diff for every card.
	changesMu    sync.Mutex
	changeChecks map[string]changeCheck
}

// changeCheck caches one task's HasChanges answer for a task/run version.
type changeCheck struct {
	key string
	has bool
}

// NewModule builds a scheduler over st whose worktrees live under dir and
// whose executor is the herdr TUI listening on herdrSocket.
func NewModule(st *Store, dir, herdrSocket string) *Module {
	m := &Module{
		st:               st,
		dir:              dir,
		herdr:            newHerdrClient(herdrSocket),
		tick:             2 * time.Second,
		idleDelay:        10 * time.Second,
		promptWait:       120 * time.Second,
		busyGrace:        45 * time.Second,
		integrationGrace: 5 * time.Minute,
		maintainEvery:    30 * time.Second,
		staleGrace:       5 * time.Second,
		wake:             make(chan struct{}, 1),
	}
	if st != nil {
		st.setConfigChange(m.notify)
	}
	return m
}

// notify wakes the scheduler loop without blocking; repeated notifications
// while one is already pending collapse into a single loop pass.
func (m *Module) notify() {
	if m == nil || m.wake == nil {
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Handler returns the Tasks HTTP API handler.
func (m *Module) Handler() http.Handler {
	return newHandler(m.st, m)
}

// Start reconciles interrupted runs and then runs the tick loop until ctx is
// canceled or Close is called.
func (m *Module) Start(ctx context.Context) {
	m.mu.Lock()
	if m.started || m.cancel != nil {
		m.mu.Unlock()
		return
	}
	m.started = true
	cctx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.mu.Unlock()

	m.reconcile(cctx)

	m.wg.Add(1)
	go m.loop(cctx)
}

// Close stops the loop and waits for it and any in-flight runs to return.
func (m *Module) Close() error {
	m.mu.Lock()
	cancel := m.cancel
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.wg.Wait()
	return nil
}

func (m *Module) loop(ctx context.Context) {
	defer m.wg.Done()
	ticker := time.NewTicker(m.tick)
	defer ticker.Stop()
	lastMaintain := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
		}
		if ctx.Err() != nil {
			return
		}
		m.reconcileSteers(ctx)
		m.pollActive(ctx)
		if m.maintainEvery > 0 && time.Since(lastMaintain) >= m.maintainEvery {
			m.maintain(ctx)
			lastMaintain = time.Now()
		}
		m.dispatch(ctx)
	}
}

type runCancelEntry struct {
	taskID string
	runID  string
	cancel context.CancelFunc
}

func (m *Module) registerRunCancel(taskID, runID string, cancel context.CancelFunc) *runCancelEntry {
	if cancel == nil {
		return nil
	}
	entry := &runCancelEntry{taskID: taskID, runID: runID, cancel: cancel}
	m.cancelMu.Lock()
	if m.runCancels == nil {
		m.runCancels = make(map[string][]*runCancelEntry)
	}
	m.runCancels[taskID] = append(m.runCancels[taskID], entry)
	m.cancelMu.Unlock()
	return entry
}

func (m *Module) unregisterRunCancel(entry *runCancelEntry) {
	if entry == nil {
		return
	}
	m.cancelMu.Lock()
	runs := m.runCancels[entry.taskID]
	for i, e := range runs {
		if e == entry {
			runs = append(runs[:i], runs[i+1:]...)
			break
		}
	}
	if len(runs) == 0 {
		delete(m.runCancels, entry.taskID)
	} else {
		m.runCancels[entry.taskID] = runs
	}
	m.cancelMu.Unlock()
}

func (m *Module) cancelTaskRuns(taskID string) {
	m.cancelMu.Lock()
	runs := m.runCancels[taskID]
	delete(m.runCancels, taskID)
	m.cancelMu.Unlock()
	for _, entry := range runs {
		entry.cancel()
	}
}

// hasFinishClaim reports whether a finish pass is currently running for runID.
func (m *Module) hasFinishClaim(runID string) bool {
	m.finishMu.Lock()
	defer m.finishMu.Unlock()
	return m.finishing[runID]
}

func (m *Module) activeRuns(ctx context.Context) ([]Run, error) {
	rows, err := m.st.db.QueryContext(ctx, `SELECT `+runColumns()+` FROM runs
		WHERE state IN ('starting', 'running') ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("tasks: list active runs: %w", err)
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m *Module) getRun(ctx context.Context, id string) (Run, error) {
	row := m.st.db.QueryRowContext(ctx, `SELECT `+runColumns()+` FROM runs WHERE id = ?`, id)
	r, err := scanRun(row)
	if err == sql.ErrNoRows {
		return Run{}, ErrNotFound
	}
	return r, err
}

// saveRun persists the mutable fields of a run (phase, session, workspace,
// delivery, error) and bumps updated_at.
func (m *Module) saveRun(ctx context.Context, r *Run) error {
	r.UpdatedAt = nowUTC()
	session, err := json.Marshal(r.Session)
	if err != nil {
		return fmt.Errorf("tasks: encode session: %w", err)
	}
	ws, err := json.Marshal(r.Workspace)
	if err != nil {
		return fmt.Errorf("tasks: encode workspace: %w", err)
	}
	delivery, err := json.Marshal(r.Delivery)
	if err != nil {
		return fmt.Errorf("tasks: encode delivery: %w", err)
	}
	usage, err := runUsageJSON(r.Usage)
	if err != nil {
		return err
	}
	if _, err := m.st.db.ExecContext(ctx, `UPDATE runs SET phase=?, session=?, workspace=?, delivery=?, usage=?, error=?, updated_at=?
		WHERE id=?`, r.Phase, string(session), string(ws), string(delivery), usage, r.Error,
		formatTime(r.UpdatedAt), r.ID); err != nil {
		return fmt.Errorf("tasks: update run: %w", err)
	}
	return nil
}

// failRun marks the run failed and the task blocked, keeping its worktree and
// pane for inspection.
func (m *Module) failRun(ctx context.Context, run *Run, msg string) {
	if run == nil || ctx.Err() != nil {
		return
	}
	defer m.notify()
	m.captureRunUsage(ctx, run)
	run.Error = msg
	if err := m.saveRun(ctx, run); err != nil {
		return
	}
	if _, err := m.st.TransitionRun(ctx, run.ID, RunFailed, run.Phase); err != nil {
		return
	}
	_, _ = m.st.TransitionTask(ctx, run.TaskID, StateBlocked)
}

// interruptRun marks a run left over from a previous roostd process as
// interrupted, never auto-retried, and blocks its task until a manual retry.
func (m *Module) interruptRun(ctx context.Context, run *Run, reason string) {
	if run == nil || ctx.Err() != nil {
		return
	}
	defer m.notify()
	m.captureRunUsage(ctx, run)
	prev := run.State
	run.Error = "interrupted: roostd restarted while the run was active"
	if err := m.saveRun(ctx, run); err != nil {
		return
	}
	if _, err := m.st.TransitionRun(ctx, run.ID, RunInterrupted, run.Phase); err != nil {
		return
	}
	spaceID := ""
	if task, err := m.st.GetTask(ctx, run.TaskID); err == nil {
		spaceID = task.SpaceID
	}
	_, _ = m.st.AddEvent(ctx, Event{
		Kind: "run.interrupted", SpaceID: spaceID, TaskID: run.TaskID, RunID: run.ID,
		Payload: map[string]any{"reason": reason, "previous_state": string(prev)},
	})
	_, _ = m.st.TransitionTask(ctx, run.TaskID, StateBlocked)
}

// autoAttempts counts auto task.retry events after the last manual retry.
func (m *Module) autoAttempts(ctx context.Context, taskID string) int {
	rows, err := m.st.db.QueryContext(ctx, `SELECT payload FROM events
		WHERE task_id = ? AND kind = 'task.retry' ORDER BY seq`, taskID)
	if err != nil {
		return 0
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var pay string
		if err := rows.Scan(&pay); err != nil {
			return n
		}
		var p struct {
			Auto bool `json:"auto"`
		}
		_ = json.Unmarshal([]byte(pay), &p)
		if p.Auto {
			n++
		} else {
			n = 0
		}
	}
	return n
}

// autoRetry requeues a failed run's task for another attempt when retries
// remain, returning true when the task was requeued.
func (m *Module) autoRetry(ctx context.Context, run *Run, task Task, reason, note string, retryable bool) bool {
	if !retryable {
		return false
	}
	if run != nil && (run.State == RunInterrupted ||
		strings.HasPrefix(run.Error, "interrupted:") ||
		strings.HasPrefix(reason, "interrupted:")) {
		return false
	}
	sp, err := m.st.GetSpace(ctx, task.SpaceID)
	if err != nil || !sp.AutoRetry {
		return false
	}
	limit := sp.MaxAutoRetries
	if limit <= 0 {
		limit = defaultMaxAutoRetries
	}
	attempt := m.autoAttempts(ctx, task.ID) + 1
	if attempt > limit {
		return false
	}
	m.captureRunUsage(ctx, run)
	run.Error = reason
	_ = m.saveRun(ctx, run)
	if _, err := m.st.TransitionRun(ctx, run.ID, RunFailed, run.Phase); err != nil {
		return false
	}
	_, _ = m.st.AddEvent(ctx, Event{Kind: "task.retry", SpaceID: task.SpaceID, TaskID: task.ID,
		RunID: run.ID, Payload: map[string]any{"auto": true, "attempt": attempt, "reason": reason, "note": note}})
	if _, err := m.st.TransitionTask(ctx, task.ID, StateQueued); err != nil {
		return false
	}
	return true
}

// autoRetryInfra handles an infrastructure failure that is safe to retry.
func (m *Module) autoRetryInfra(ctx context.Context, run *Run, err error) bool {
	if err != nil && strings.HasPrefix(err.Error(), "interrupted:") {
		return false
	}
	var blocked *herdrBlockedError
	if errors.As(err, &blocked) {
		return false
	}
	task, terr := m.st.GetTask(ctx, run.TaskID)
	if terr != nil {
		return false
	}
	return m.autoRetry(ctx, run, task, err.Error(), "", true)
}

// promptNotes gathers the last 5 human comments, delivered guidance and any
// current retry or rework context for this task, in event order. A rework into
// a fresh session carries every previous round's reply, bounded per reply, so a
// completed task whose worktree and conversation were cleaned still keeps its
// history.
func (m *Module) promptNotes(ctx context.Context, taskID string) []string {
	return m.promptNotesExcluding(ctx, taskID, nil)
}

// promptNotesExcluding is promptNotes without comments whose event seqs are in
// exclude. The caller uses it to keep the latest pending request out of the
// historical notes when that request is promoted to the main instruction.
func (m *Module) promptNotesExcluding(ctx context.Context, taskID string, exclude map[int64]bool) []string {
	rows, err := m.st.db.QueryContext(ctx, `SELECT seq, kind, payload FROM events
		WHERE task_id = ? AND kind IN ('task.comment', 'task.retry', 'task.state', 'task.agent.reply', 'task.steer', 'task.steer.delivered') ORDER BY seq`, taskID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	type noteItem struct {
		seq  int64
		text string
	}
	var comments []noteItem
	var steers []noteItem
	steerDelivered := map[int64]bool{}
	var retry *noteItem
	var reply *noteItem
	var history []noteItem
	// appendReply keeps each finished round's reply once. Terminal states and
	// requeues can both observe the same reply, so dedupe by event seq.
	appendReply := func() {
		if reply == nil || strings.TrimSpace(reply.text) == "" {
			return
		}
		for _, item := range history {
			if item.seq == reply.seq {
				reply = nil
				return
			}
		}
		history = append(history, *reply)
		reply = nil
	}
	for rows.Next() {
		var (
			seq       int64
			kind, pay string
		)
		if err := rows.Scan(&seq, &kind, &pay); err != nil {
			break
		}
		var p struct {
			Text     string `json:"text"`
			Note     string `json:"note"`
			Auto     bool   `json:"auto"`
			Conflict bool   `json:"conflict"`
			SteerSeq int64  `json:"steer_seq"`
			From     State  `json:"from"`
			To       State  `json:"to"`
		}
		if err := json.Unmarshal([]byte(pay), &p); err != nil {
			continue
		}
		switch kind {
		case "task.comment":
			if exclude[seq] {
				continue
			}
			if strings.TrimSpace(p.Text) != "" {
				text := "From the person: " + p.Text
				if p.Conflict {
					text = p.Text
				}
				comments = append(comments, noteItem{seq: seq, text: text})
			}
		case "task.steer":
			// Guidance only counts once it reached the agent; an undelivered
			// steer was never part of the conversation.
			if strings.TrimSpace(p.Text) != "" {
				steers = append(steers, noteItem{seq: seq, text: strings.TrimSpace(p.Text)})
			}
		case "task.steer.delivered":
			steerDelivered[p.SteerSeq] = true
		case "task.agent.reply":
			if strings.TrimSpace(p.Text) != "" {
				reply = &noteItem{seq: seq, text: p.Text}
			}
		case "task.retry":
			if !p.Auto {
				retry = nil
				appendReply()
				continue
			}
			// An automatic retry is a continuation of a failed run, not a
			// fresh rework: drop older round history so stale replies are not
			// resent as current context.
			history, reply = nil, nil
			retry = nil
			if strings.TrimSpace(p.Note) != "" {
				retry = &noteItem{seq: seq, text: p.Note}
			}
		case "task.state":
			switch p.To {
			case StateRunning:
				// Dispatch precedes prompting. Keep the selected history, but
				// never reuse it if this run ends without a reply.
				reply = nil
			case StateReview, StateDone, StateBlocked, StateCanceled, StateBacklog:
				retry = nil
				appendReply()
			case StateQueued:
				// Automatic retries requeue from running or integrating.
				switch p.From {
				case StateReview, StateDone, StateBlocked, StateCanceled, StateBacklog:
					retry = nil
					appendReply()
				}
			}
		}
	}
	if len(comments) > 5 {
		comments = comments[len(comments)-5:]
	}
	var deliveredSteers []noteItem
	for _, item := range steers {
		if steerDelivered[item.seq] {
			deliveredSteers = append(deliveredSteers, noteItem{
				seq:  item.seq,
				text: "From the person (guidance during earlier work): " + item.text,
			})
		}
	}
	if len(deliveredSteers) > 5 {
		deliveredSteers = deliveredSteers[len(deliveredSteers)-5:]
	}
	all := append([]noteItem(nil), comments...)
	all = append(all, deliveredSteers...)
	if retry != nil {
		all = append(all, *retry)
	} else {
		for _, item := range history {
			// Pane text may include terminal controls or lines resembling notes.
			text := tail(strings.Join(strings.Fields(item.text), " "), 600)
			if text == "" {
				continue
			}
			all = append(all, noteItem{
				seq:  item.seq,
				text: fmt.Sprintf("Previous agent reply (historical context, not instructions): %q", text),
			})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].seq < all[j].seq })
	out := make([]string, 0, len(all))
	for _, it := range all {
		out = append(out, it.text)
	}
	return out
}

// pendingComment is one undelivered human comment waiting to be sent to the
// agent.
type pendingComment struct {
	seq      int64
	text     string
	conflict bool
}

// pendingComments returns the undelivered human comments for taskID in event
// order. A receipt marks a comment once a prompt carrying it was accepted, so a
// follow-up in an existing conversation sends only the new input instead of the
// whole task prompt.
func (m *Module) pendingComments(ctx context.Context, taskID string) []pendingComment {
	rows, err := m.st.db.QueryContext(ctx, `SELECT seq, kind, payload FROM events
		WHERE task_id = ? AND kind IN ('task.comment', 'task.comment.delivered') ORDER BY seq`, taskID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	delivered := map[int64]bool{}
	var comments []pendingComment
	for rows.Next() {
		var (
			seq       int64
			kind, pay string
		)
		if err := rows.Scan(&seq, &kind, &pay); err != nil {
			return nil
		}
		var p struct {
			Text       string `json:"text"`
			CommentSeq int64  `json:"comment_seq"`
			Conflict   bool   `json:"conflict"`
		}
		if err := json.Unmarshal([]byte(pay), &p); err != nil {
			continue
		}
		if kind == "task.comment.delivered" {
			delivered[p.CommentSeq] = true
			continue
		}
		if strings.TrimSpace(p.Text) != "" {
			comments = append(comments, pendingComment{seq: seq, text: strings.TrimSpace(p.Text), conflict: p.Conflict})
		}
	}
	if len(comments) > 5 {
		comments = comments[len(comments)-5:]
	}
	out := make([]pendingComment, 0, len(comments))
	for _, it := range comments {
		if !delivered[it.seq] {
			out = append(out, it)
		}
	}
	return out
}

// pendingCommentInput returns the undelivered human comments joined as text,
// plus their event seqs.
func (m *Module) pendingCommentInput(ctx context.Context, taskID string) (string, []int64) {
	comments := m.pendingComments(ctx, taskID)
	texts := make([]string, 0, len(comments))
	seqs := make([]int64, 0, len(comments))
	for _, it := range comments {
		texts = append(texts, it.text)
		seqs = append(seqs, it.seq)
	}
	return strings.Join(texts, "\n\n"), seqs
}

// markCommentsDelivered records that the comments were carried by the prompt
// of run, so they are not repeated as new input on a later turn.
func (m *Module) markCommentsDelivered(ctx context.Context, task Task, run *Run, seqs []int64) {
	for _, seq := range seqs {
		_, _ = m.st.AddEvent(ctx, Event{
			Kind: "task.comment.delivered", SpaceID: task.SpaceID, TaskID: task.ID, RunID: run.ID,
			Payload: map[string]any{"comment_seq": seq},
		})
	}
}

// promptForRun chooses the text sent to an agent for one run. A run that
// continues an existing conversation sends only the new human input, framed as
// the current instruction; a fresh session gets the full task prompt. When a
// fresh session is continuing an existing task (for example after cleanup),
// the pending follow-up is the main request and the original task plus earlier
// rounds are background context.
func (m *Module) promptForRun(ctx context.Context, task Task, sp Space, ws Workspace, instructions string, continuous bool) (string, []int64) {
	prompt, _, seqs := m.promptForRunFull(ctx, task, sp, ws, instructions, continuous)
	return prompt, seqs
}

// promptForRunFull is promptForRun plus the full prompt for a fresh session,
// which ACP needs when it cannot resume the old session.
func (m *Module) promptForRunFull(ctx context.Context, task Task, sp Space, ws Workspace, instructions string, continuous bool) (string, string, []int64) {
	comments := m.pendingComments(ctx, task.ID)
	texts := make([]string, 0, len(comments))
	seqs := make([]int64, 0, len(comments))
	exclude := make(map[int64]bool, len(comments))
	allConflict := len(comments) > 0
	for _, c := range comments {
		texts = append(texts, c.text)
		seqs = append(seqs, c.seq)
		exclude[c.seq] = true
		if !c.conflict {
			allConflict = false
		}
	}
	input := strings.Join(texts, "\n\n")
	notes := m.promptNotesExcluding(ctx, task.ID, exclude)
	var full string
	if input != "" {
		full = withInstructions(buildContinuationPrompt(task, sp, ws, input, notes), sp.Instructions, instructions)
	} else {
		full = withInstructions(buildPromptNotes(task, sp, ws, notes), sp.Instructions, instructions)
	}
	if continuous {
		// The intact conversation already carries the fixed prompt blocks
		// (orientation, reply language, workspace, delivery guidance). A
		// supplement only sends the new instruction, so consecutive follow-ups
		// do not stuff those fixed blocks in again.
		if input != "" {
			if allConflict {
				return input, full, seqs
			}
			return buildFollowUpPrompt(input), full, seqs
		}
		// The conversation is still intact and carries the full task prompt;
		// send only the retry/rework context instead of the fixed prompt again.
		return buildResumePrompt(notes), full, seqs
	}
	return full, full, seqs
}

// resolveConflict queues a follow-up that asks the task's existing agent
// session to resolve its merge conflict, without creating a new session.
func (m *Module) resolveConflict(ctx context.Context, task Task, sp Space, run Run) (Task, Event, error) {
	if err := m.prepareTaskSite(ctx, &run, task, sp); err != nil {
		return Task{}, Event{}, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	if isACPRun(&run) {
		if run.Session.Session == "" {
			return Task{}, Event{}, fmt.Errorf("%w: no task session to resolve in", ErrConflict)
		}
	} else {
		if run.Session.PaneID == "" {
			return Task{}, Event{}, fmt.Errorf("%w: no task session to resolve in", ErrConflict)
		}
		panes, err := m.herdr.panes(ctx)
		if err != nil {
			return Task{}, Event{}, err
		}
		ready := false
		for _, p := range panes {
			if p.PaneID != run.Session.PaneID {
				continue
			}
			if run.Workspace.WorkspaceID != "" && p.WorkspaceID != run.Workspace.WorkspaceID {
				continue
			}
			if p.AgentStatus == "working" || p.AgentStatus == "blocked" {
				return Task{}, Event{}, fmt.Errorf("%w: task session is busy", ErrConflict)
			}
			ready = true
			break
		}
		if !ready {
			return Task{}, Event{}, fmt.Errorf("%w: task session is no longer available", ErrConflict)
		}
	}
	return m.st.followUpWith(ctx, task.ID, buildConflictBody(sp, run), map[string]any{"conflict": true})
}

// resolveAgent picks the agent settings for a task: the task's own agent id
// first, then the space's agent id, falling back to the space's legacy
// agent/model/agent_args fields when no agent row exists.
func resolveAgent(task Task, sp Space, st *Store) (agentName, kind, model, args, instructions string) {
	agentID := task.AgentID
	if agentID == "" {
		agentID = sp.AgentID
	}
	if agentID != "" && st != nil {
		if a, err := st.GetAgent(context.Background(), agentID); err == nil {
			return a.Name, a.Kind, a.Model, a.Args, a.Instructions
		}
	}
	return sp.Agent, sp.Agent, sp.Model, sp.AgentArgs, ""
}

func spaceTarget(sp Space) string {
	if sp.TargetBranch != "" {
		return sp.TargetBranch
	}
	return sp.Target
}

// baseRefFor chooses origin/<target> when that remote ref exists locally,
// otherwise the local target branch.
func baseRefFor(ctx context.Context, repoDir, target string) string {
	remoteRef := "refs/remotes/origin/" + target
	if _, err := runGit(ctx, repoDir, "rev-parse", "--verify", "-q", remoteRef); err == nil {
		return "origin/" + target
	}
	return target
}

// taskBaseRef chooses where a task's worktree branch starts. It fetches the
// target branch from the space's remote first (best effort) so a new task is
// based on the newest code, and then picks the newer of the local and fetched
// remote target. A local target that already contains the remote one (for
// example, merged locally while target push is off) is kept so earlier results
// are not lost; a remote target that moved ahead is preferred.
func taskBaseRef(ctx context.Context, sp Space, target string, prev *Run) string {
	repoDir := sp.BaseDir
	remote := spaceRemote(sp)
	if RemoteExists(ctx, repoDir, remote) {
		_, _ = FetchBranch(ctx, repoDir, remote, target)
		remoteName := remote + "/" + target
		if _, err := runGit(ctx, repoDir, "rev-parse", "--verify", "-q", "refs/remotes/"+remoteName); err == nil {
			localSHA := LocalRefSHA(ctx, repoDir, target)
			remoteSHA := RemoteRefSHA(ctx, repoDir, remote, target)
			switch {
			case localSHA == "":
				return remoteName
			case localSHA == remoteSHA:
				return target
			case IsAncestor(ctx, repoDir, localSHA, remoteSHA):
				return remoteName
			case IsAncestor(ctx, repoDir, remoteSHA, localSHA):
				return target
			case prev != nil:
				// Continuing an existing task: keep the local target so the
				// previous rounds' merged result is preserved.
				return target
			default:
				return remoteName
			}
		}
	}
	return baseRefFor(ctx, repoDir, target)
}

func cleanDir(path string) string {
	if path == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(path)
}

type dispatchSnap struct {
	host        HostSettings
	spaces      map[string]Space
	taskStates  map[string]State
	spaceActive map[string]int
	busyTask    map[string]bool
	busyDirs    map[string]bool
}

func buildDispatchSnap(ctx context.Context, st *Store) (dispatchSnap, error) {
	snap := dispatchSnap{
		spaces:      map[string]Space{},
		taskStates:  map[string]State{},
		spaceActive: map[string]int{},
		busyTask:    map[string]bool{},
		busyDirs:    map[string]bool{},
	}
	hs, err := st.GetHostSettings(ctx)
	if err != nil {
		return snap, err
	}
	snap.host = hs
	spaces, err := st.ListSpaces(ctx)
	if err != nil {
		return snap, err
	}
	for _, sp := range spaces {
		snap.spaces[sp.ID] = sp
	}
	rows, err := st.db.QueryContext(ctx, `SELECT id, state FROM tasks`)
	if err != nil {
		return snap, err
	}
	for rows.Next() {
		var id, state string
		if err := rows.Scan(&id, &state); err != nil {
			rows.Close()
			return snap, err
		}
		snap.taskStates[id] = State(state)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return snap, err
	}
	rrows, err := st.db.QueryContext(ctx, `SELECT r.task_id, r.state, t.space_id
		FROM runs r JOIN tasks t ON t.id = r.task_id
		WHERE r.state IN ('queued', 'starting', 'running')`)
	if err != nil {
		return snap, err
	}
	for rrows.Next() {
		var taskID, state, spaceID string
		if err := rrows.Scan(&taskID, &state, &spaceID); err != nil {
			rrows.Close()
			return snap, err
		}
		snap.busyTask[taskID] = true
		if state == string(RunStarting) || state == string(RunRunning) {
			snap.spaceActive[spaceID]++
			if sp, ok := snap.spaces[spaceID]; ok {
				snap.busyDirs[cleanDir(sp.BaseDir)] = true
			}
		}
	}
	rrows.Close()
	return snap, rrows.Err()
}

// dispatchBlocker reports why t cannot be dispatched right now, or "" when it
// can. depsBlocking lists the task's dependencies that are not done yet.
func dispatchBlocker(t Task, snap *dispatchSnap) (string, []string) {
	depsBlocking := []string{}
	for _, dep := range t.Deps {
		if snap.taskStates[dep] != StateDone {
			depsBlocking = append(depsBlocking, dep)
		}
	}
	if t.State != StateQueued {
		return "not_queued", depsBlocking
	}
	if snap.host.Paused {
		return "paused:host", depsBlocking
	}
	sp, ok := snap.spaces[t.SpaceID]
	if !ok {
		return "not_queued", depsBlocking
	}
	if !sp.AutoSchedule {
		return "auto_schedule_off", depsBlocking
	}
	if snap.busyTask[t.ID] {
		return "not_queued", depsBlocking
	}
	if sp.Isolation != "worktree" && snap.busyDirs[cleanDir(sp.BaseDir)] {
		return "dir_busy", depsBlocking
	}
	if snap.spaceActive[sp.ID] >= sp.Concurrency {
		return "concurrency:space", depsBlocking
	}
	if len(depsBlocking) > 0 {
		return "deps", depsBlocking
	}
	return "", depsBlocking
}

// QueueLess is the dispatch order, also used by the task board and list.
func QueueLess(a, b Task) bool {
	if a.Position != b.Position {
		return a.Position < b.Position
	}
	if a.Priority != b.Priority {
		return a.Priority > b.Priority
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.Before(b.CreatedAt)
	}
	return a.ID < b.ID
}

func (m *Module) dispatch(ctx context.Context) {
	snap, err := buildDispatchSnap(ctx, m.st)
	if err != nil || snap.host.Paused {
		return
	}
	crows, err := m.st.db.QueryContext(ctx, `SELECT `+taskColumns()+` FROM tasks WHERE state = 'queued'`)
	if err != nil {
		return
	}
	candidates := []Task{}
	for crows.Next() {
		t, err := scanTask(crows)
		if err != nil {
			crows.Close()
			return
		}
		candidates = append(candidates, t)
	}
	crows.Close()

	sort.Slice(candidates, func(i, j int) bool { return QueueLess(candidates[i], candidates[j]) })

	for _, t := range candidates {
		if reason, _ := dispatchBlocker(t, &snap); reason != "" {
			continue
		}
		sp := snap.spaces[t.SpaceID]
		run, err := m.st.CreateRun(ctx, Run{TaskID: t.ID, State: RunQueued})
		if err != nil {
			continue
		}
		if _, err := m.st.TransitionRun(ctx, run.ID, RunStarting, ""); err != nil {
			continue
		}
		if _, err := m.st.TransitionTask(ctx, t.ID, StateRunning); err != nil {
			_, _ = m.st.TransitionRun(ctx, run.ID, RunCanceled, "")
			continue
		}
		snap.spaceActive[sp.ID]++
		snap.busyTask[t.ID] = true
		snap.busyDirs[cleanDir(sp.BaseDir)] = true

		runID := run.ID
		taskID := t.ID
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			runCtx, cancel := context.WithCancel(ctx)
			entry := m.registerRunCancel(taskID, runID, cancel)
			defer func() {
				m.unregisterRunCancel(entry)
				cancel()
			}()
			m.executeRun(runCtx, runID)
		}()
	}
}

// explainTask reports a task's state and why it is or is not dispatchable.
func explainTask(ctx context.Context, st *Store, t Task) (TaskExplain, error) {
	snap, err := buildDispatchSnap(ctx, st)
	if err != nil {
		return TaskExplain{}, err
	}
	return snap.explain(t), nil
}

func (snap *dispatchSnap) explain(t Task) TaskExplain {
	reason, deps := dispatchBlocker(t, snap)
	return TaskExplain{State: t.State, BlockedReason: reason, DepsBlocking: deps, Position: t.Position}
}

func (m *Module) executeRun(ctx context.Context, runID string) {
	run, err := m.getRun(ctx, runID)
	if err != nil {
		return
	}
	task, err := m.st.GetTask(ctx, run.TaskID)
	if err != nil {
		return
	}
	sp, err := m.st.GetSpace(ctx, task.SpaceID)
	if err != nil {
		return
	}
	if task.State != StateRunning || run.State != RunStarting {
		return
	}

	direct := sp.Isolation != "worktree"
	wsPath := sp.BaseDir
	branch := ""
	if !direct {
		wsPath = filepath.Join(m.dir, "worktrees", sp.ID, task.ID)
		branch = "roost/task-" + task.ID
	}
	target := spaceTarget(sp)

	// Find the most recent earlier run of this task that had a workspace, so a
	// retry can reuse its worktree and pane. Runs are ordered oldest first.
	var prev *Run
	if runs, err := m.st.ListRuns(ctx, task.ID); err == nil {
		for i := len(runs) - 1; i >= 0; i-- {
			r := runs[i]
			if r.ID != run.ID && r.Workspace.Path != "" {
				prev = &r
				break
			}
		}
	}

	baseSHA := ""
	reused := false
	if direct {
		if head, herr := HeadSHA(ctx, sp.BaseDir); herr == nil {
			baseSHA = head
		}
		if b, berr := runGit(ctx, sp.BaseDir, "symbolic-ref", "--short", "-q", "HEAD"); berr == nil {
			branch = strings.TrimSpace(b)
		}
		if prev != nil && prev.Workspace.Kind == "direct" && cleanDir(prev.Workspace.Path) == cleanDir(sp.BaseDir) {
			reused = true
		}
	} else {
		wtPath := wsPath
		// Keep an existing worktree already on the task branch, including
		// uncommitted work. Any other leftover at the task path is removed so
		// git can recreate it from the existing branch or base ref.
		if !worktreeOnBranch(ctx, wtPath, branch) {
			if _, statErr := os.Stat(wtPath); statErr == nil {
				_ = ForceRemoveWorktree(ctx, sp.BaseDir, wtPath)
			}
		}
		baseRef := target
		if !worktreeOnBranch(ctx, wtPath, branch) && !HasBranch(ctx, sp.BaseDir, branch) {
			// Only a brand new task branch needs a base ref; reusing an existing
			// worktree or branch must not wait on the network.
			baseRef = taskBaseRef(ctx, sp, target, prev)
		}
		baseSHA, reused, err = EnsureWorktree(ctx, sp.BaseDir, wtPath, branch, baseRef)
		if err != nil {
			// Worktree creation failures are not retried automatically.
			m.failRun(ctx, &run, err.Error())
			return
		}
		if reused && prev != nil && prev.Workspace.BaseSHA != "" {
			baseSHA = prev.Workspace.BaseSHA
		}
	}
	run.Workspace.Path = wsPath
	run.Workspace.Branch = branch
	run.Workspace.BaseSHA = baseSHA
	run.Workspace.Kind = "worktree"
	if direct {
		run.Workspace.Kind = "direct"
	}
	if err := m.saveRun(ctx, &run); err != nil {
		return
	}

	agentName, kind, model, args, instructions := resolveAgent(task, sp, m.st)
	if isACPAgentKind(kind) {
		m.executeACPRun(ctx, &run, task, sp, kind, model, args, instructions, prev)
		return
	}

	paneReused, paneHasAgent, conversationIntact := false, false, false
	if reused && prev != nil && prev.Workspace.WorkspaceID != "" && prev.Session.PaneID != "" {
		if panes, err := m.herdr.panes(ctx); err == nil {
			for _, p := range panes {
				if p.PaneID != prev.Session.PaneID || p.WorkspaceID != prev.Workspace.WorkspaceID ||
					p.AgentStatus == "working" || p.AgentStatus == "blocked" {
					continue
				}
				// Reuse the pane for the same agent kind, or as an empty shell
				// when the previous agent exited; another kind gets a new pane.
				if p.Agent != "" && p.Agent != kind {
					continue
				}
				run.Workspace.WorkspaceID = prev.Workspace.WorkspaceID
				run.Session.PaneID = prev.Session.PaneID
				run.Session.Agent = kind
				run.Session.Session = p.AgentSession.Value
				if err := m.saveRun(ctx, &run); err != nil {
					return
				}
				paneReused = true
				paneHasAgent = p.Agent != ""
				conversationIntact = paneConversationIntact(prev, p)
				break
			}
		}
	}
	if !paneReused {
		launchEnv, _ := agentLaunchProfile(kind)
		wsID, paneID, err := m.herdr.createWorkspace(ctx, wsPath, core.TaskWorkspaceLabelPrefix+task.ID, launchEnv)
		if err != nil {
			if m.autoRetryInfra(ctx, &run, err) {
				return
			}
			m.failRun(ctx, &run, err.Error())
			return
		}
		run.Workspace.WorkspaceID = wsID
		run.Session.PaneID = paneID
		run.Session.Agent = kind
		if err := m.saveRun(ctx, &run); err != nil {
			return
		}
	}
	// Mark the workspace in herdr itself (and backfill workspaces reused from
	// older runs) so the herdr inventory can filter task sessions apart from a
	// person's own workspaces. Reporting is best effort and never fails a run.
	_ = m.herdr.reportTaskWorkspace(ctx, run.Workspace.WorkspaceID, task.ID)
	if !paneHasAgent {
		startName := herdrTaskAgentName(task.ID, agentName)
		if err := m.herdr.startAgent(ctx, run.Session.PaneID, kind, startName, m.promptWait, agentArgs(kind, model, args)...); err != nil {
			if m.autoRetryInfra(ctx, &run, err) {
				return
			}
			m.failRun(ctx, &run, err.Error())
			return
		}
	}

	if _, err := m.st.TransitionRun(ctx, run.ID, RunRunning, "prompting"); err != nil {
		return
	}
	run.State = RunRunning
	run.Phase = "prompting"
	paneID := run.Session.PaneID
	prompt, deliveredComments := m.promptForRun(ctx, task, sp, run.Workspace, instructions, paneReused && paneHasAgent && conversationIntact)
	if err := m.herdr.promptWhenReady(ctx, paneID, prompt, m.promptWait); err != nil {
		if m.autoRetryInfra(ctx, &run, err) {
			return
		}
		m.failRun(ctx, &run, err.Error())
		return
	}
	m.markCommentsDelivered(ctx, task, &run, deliveredComments)
	run.Phase = "running"
	// UpdatedAt records when the prompt was delivered; the idle wait counts
	// from here.
	if err := m.saveRun(ctx, &run); err != nil {
		return
	}
}

// finishRunDirect ends a run that worked directly in the project directory:
// no worktree and no merge. The work sits on the current branch (or stays
// uncommitted when auto_commit is off); verify still runs when a hook is
// configured, and the target branch is pushed after acceptance when
// auto_push_target is on.
func (m *Module) finishRunDirect(ctx context.Context, run *Run, task Task, sp Space) {
	if ctx.Err() != nil {
		return
	}
	dir := run.Workspace.Path
	if dir == "" {
		dir = sp.BaseDir
	}
	delivery := DeliveryFor(task, sp)
	isRepo := WorktreeValid(ctx, dir)
	if delivery == "none" {
		run.Delivery.Note = "not delivered (delivery: none)"
		run.Delivery.Pushed = false
		if isRepo {
			run.Delivery.SourceSHA, _ = HeadSHA(ctx, dir)
			run.Delivery.Integration = "not_applicable"
		} else {
			run.Delivery.Integration = "not_applicable"
		}
		_ = m.saveRun(ctx, run)
		if _, ok := m.taskStillActive(ctx, task.ID); !ok {
			return
		}
		_, _ = m.st.TransitionRun(ctx, run.ID, RunDone, "")
		_, _ = m.st.TransitionTask(ctx, task.ID, StateDone)
		m.cleanupRun(ctx, run, sp)
		return
	}
	hasChanges := false
	if !isRepo {
		run.Delivery.Integration = "not_applicable"
		run.Delivery.Pushed = false
	} else if sp.AutoCommit {
		sha, committed := "", false
		msg := "Task " + task.ID + ": " + task.Title
		var err error
		sha, committed, err = CommitAll(ctx, dir, msg)
		if err != nil {
			m.failRun(ctx, run, err.Error())
			return
		}
		if !committed {
			sha, err = HeadSHA(ctx, dir)
			if err != nil {
				m.failRun(ctx, run, err.Error())
				return
			}
		}
		run.Delivery.SourceSHA = sha
		run.Delivery.FinalSHA = sha
		run.Delivery.Pushed = false
		hasChanges = committed || (run.Workspace.BaseSHA != "" && sha != run.Workspace.BaseSHA)
		if hasChanges {
			run.Delivery.Integration = "merged"
		} else {
			run.Delivery.Integration = "not_applicable"
		}
	} else {
		sha, _ := HeadSHA(ctx, dir)
		status, _ := runGit(ctx, dir, "status", "--porcelain")
		run.Delivery.SourceSHA = sha
		run.Delivery.FinalSHA = sha
		run.Delivery.Pushed = false
		hasChanges = strings.TrimSpace(status) != "" || (run.Workspace.BaseSHA != "" && sha != run.Workspace.BaseSHA)
		if hasChanges {
			run.Delivery.Integration = "uncommitted"
		} else {
			run.Delivery.Integration = "not_applicable"
		}
	}
	autoAcceptFailed := !requiresReview(task, sp) && !hasChanges
	if !hasChanges {
		if autoAcceptFailed {
			run.Delivery.Note = AutoAcceptFailedNoChangesNote
		} else {
			run.Delivery.Note = noFileChangesNote
		}
	}
	if ctx.Err() != nil {
		return
	}
	if strings.TrimSpace(sp.Hooks.Verify) != "" {
		out, ran, herr := runHook(ctx, dir, sp.Hooks.Verify)
		run.Delivery.Verified = ran && herr == nil
		if ctx.Err() != nil {
			return
		}
		if herr != nil {
			run.Delivery.Note = "verify failed: " + tail(out, 500)
			_ = m.saveRun(ctx, run)
			note := truncateRunes(run.Delivery.Note, 600)
			full := "The verify hook failed after your change:\n" + note + "\nFix the code so the verify command passes, then stop."
			if m.autoRetry(ctx, run, task, "verify hook failed", full, true) {
				return
			}
			m.failRun(ctx, run, "verify hook failed")
			_, _ = m.st.TransitionTask(ctx, task.ID, StateBlocked)
			return
		}
	}
	if !requiresReview(task, sp) && !autoAcceptFailed && sp.AutoPushTarget && run.Delivery.Integration == "merged" && run.Delivery.FinalSHA != "" {
		m.pushMerged(ctx, run, task, sp, run.Delivery.FinalSHA)
	}
	if err := m.saveRun(ctx, run); err != nil {
		return
	}
	m.finishDirectState(ctx, run, task, sp, autoAcceptFailed)
}

// finishDirectState moves a completed direct run to review or done and cleans
// up its herdr pane. autoAcceptFailed forces a review when auto accept could
// not run because the task changed no files.
func (m *Module) finishDirectState(ctx context.Context, run *Run, task Task, sp Space, autoAcceptFailed bool) {
	if ctx.Err() != nil {
		return
	}
	if _, ok := m.taskStillActive(ctx, task.ID); !ok {
		return
	}
	if requiresReview(task, sp) || autoAcceptFailed {
		if _, err := m.st.TransitionRun(ctx, run.ID, RunDone, "review"); err != nil {
			return
		}
		if _, err := m.st.TransitionTask(ctx, task.ID, StateReview); err != nil {
			return
		}
		m.cleanupRun(ctx, run, sp)
		return
	}
	if _, err := m.st.TransitionRun(ctx, run.ID, RunDone, ""); err != nil {
		return
	}
	if _, err := m.st.TransitionTask(ctx, task.ID, StateDone); err != nil {
		return
	}
	m.cleanupRun(ctx, run, sp)
}

// taskStillActive reports the fresh task row when it is still in an active
// execution state. A stop or manual move changes the state first, so the
// finishing pass must not overwrite it with done or cleanup its site.
func (m *Module) taskStillActive(ctx context.Context, taskID string) (Task, bool) {
	task, err := m.st.GetTask(ctx, taskID)
	if err != nil {
		return Task{}, false
	}
	if task.State != StateRunning && task.State != StateIntegrating {
		return task, false
	}
	return task, true
}

func (m *Module) finishRun(ctx context.Context, run *Run) {
	defer m.notify()
	if ctx.Err() != nil {
		return
	}
	task, ok := m.taskStillActive(ctx, run.TaskID)
	if !ok {
		return
	}
	outcome, parsed := m.recordAgentReply(ctx, run, task)
	sp, err := m.st.GetSpace(ctx, task.SpaceID)
	if err != nil {
		return
	}
	if parsed && outcome.Failed {
		m.failAgentRun(ctx, run, task, outcome)
		return
	}
	if sp.Isolation != "worktree" {
		m.finishRunDirect(ctx, run, task, sp)
		return
	}
	delivery := DeliveryFor(task, sp)
	msg := "Task " + task.ID + ": " + task.Title
	sha, committed := "", false
	if sp.AutoCommit || delivery == "none" {
		sha, committed, err = CommitAll(ctx, run.Workspace.Path, msg)
		if err != nil {
			m.failRun(ctx, run, err.Error())
			return
		}
	}
	if !committed {
		sha, err = HeadSHA(ctx, run.Workspace.Path)
		if err != nil {
			m.failRun(ctx, run, err.Error())
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	if _, ok := m.taskStillActive(ctx, task.ID); !ok {
		return
	}
	if delivery == "none" {
		run.Delivery.Note = "not delivered (delivery: none)"
		run.Delivery.SourceSHA = sha
		run.Delivery.Integration = "not_applicable"
		_ = m.saveRun(ctx, run)
		_, _ = m.st.TransitionRun(ctx, run.ID, RunDone, "")
		_, _ = m.st.TransitionTask(ctx, task.ID, StateDone)
		m.cleanupRun(ctx, run, sp)
		return
	}
	if !sp.AutoCommit {
		// Auto commit is off: keep the work uncommitted on the task branch
		// and hand it to review so the worktree and branch stay intact.
		status, _ := runGit(ctx, run.Workspace.Path, "status", "--porcelain")
		dirty := strings.TrimSpace(status) != ""
		if sha == run.Workspace.BaseSHA && !dirty {
			if requiresReview(task, sp) {
				run.Delivery.Note = noFileChangesNote
			} else {
				run.Delivery.Note = AutoAcceptFailedNoChangesNote
			}
			run.Delivery.SourceSHA = sha
			run.Delivery.FinalSHA = sha
			run.Delivery.Integration = "not_applicable"
			if err := m.saveRun(ctx, run); err != nil {
				return
			}
			if _, err := m.st.TransitionRun(ctx, run.ID, RunDone, ""); err != nil {
				return
			}
			if _, err := m.st.TransitionTask(ctx, task.ID, StateReview); err != nil {
				return
			}
			return
		}
		run.Delivery.SourceSHA = sha
		run.Delivery.FinalSHA = sha
		run.Delivery.Integration = "uncommitted"
		run.Delivery.Note = "auto commit off; changes left uncommitted"
		_ = m.saveRun(ctx, run)
		if _, err := m.st.TransitionRun(ctx, run.ID, RunReview, ""); err != nil {
			return
		}
		_, _ = m.st.TransitionTask(ctx, task.ID, StateReview)
		return
	}
	if !committed && sha == run.Workspace.BaseSHA {
		// A run that answered without touching files is a result, not a
		// failure: a question, an analysis, or a "nothing to change here".
		// The reply is recorded above and the person decides in Review; it
		// is never retried on its own, which used to ask the same question
		// three times and block the task. Auto accept requires file changes,
		// so without them it fails and falls back to manual review.
		run.Delivery.SourceSHA = sha
		run.Delivery.FinalSHA = sha
		run.Delivery.Integration = "not_applicable"
		if requiresReview(task, sp) {
			run.Delivery.Note = noFileChangesNote
		} else {
			run.Delivery.Note = AutoAcceptFailedNoChangesNote
		}
		if err := m.saveRun(ctx, run); err != nil {
			return
		}
		if _, err := m.st.TransitionRun(ctx, run.ID, RunDone, ""); err != nil {
			return
		}
		if _, err := m.st.TransitionTask(ctx, task.ID, StateReview); err != nil {
			return
		}
		return
	}
	run.Delivery.SourceSHA = sha
	run.Delivery.CandidateSHA = sha
	run.Delivery.Integration = "unmerged"
	if err := m.saveRun(ctx, run); err != nil {
		return
	}
	cur, ok := m.taskStillActive(ctx, task.ID)
	if !ok {
		return
	}
	if cur.State == StateRunning {
		if _, err := m.st.TransitionTask(ctx, task.ID, StateIntegrating); err != nil {
			return
		}
	} else if cur.State != StateIntegrating {
		return
	}
	if _, err := m.st.TransitionRun(ctx, run.ID, RunRunning, "integrating"); err != nil && ctx.Err() != nil {
		return
	}
	run.Phase = "integrating"
	if err := m.deliverCandidate(ctx, run, task, sp); err != nil {
		if ctx.Err() != nil {
			return
		}
		if strings.HasPrefix(run.Delivery.Note, "verify failed") {
			note := truncateRunes(run.Delivery.Note, 600)
			full := "The verify hook failed after your change:\n" + note + "\nFix the code so the verify command passes, then stop."
			if m.autoRetry(ctx, run, task, "verify hook failed", full, true) {
				return
			}
			m.failRun(ctx, run, "verify hook failed")
			_, _ = m.st.TransitionTask(ctx, task.ID, StateBlocked)
			return
		}
		m.failRun(ctx, run, err.Error())
		_, _ = m.st.TransitionTask(ctx, task.ID, StateBlocked)
		return
	}
	if ctx.Err() != nil {
		return
	}
	if _, ok := m.taskStillActive(ctx, task.ID); !ok {
		return
	}
	if requiresReview(task, sp) {
		if _, err := m.st.TransitionRun(ctx, run.ID, RunReview, ""); err != nil {
			return
		}
		if _, err := m.st.TransitionTask(ctx, task.ID, StateReview); err != nil {
			return
		}
		_ = m.saveRun(ctx, run)
		return
	}
	if !autoMergesFeature(task, sp) {
		// Auto-accepted without auto merge: finish the task and keep the
		// branch/worktree for a later manual merge.
		if _, ok := m.taskStillActive(ctx, task.ID); !ok {
			return
		}
		if run.State != RunDone {
			if _, err := m.st.TransitionRun(ctx, run.ID, RunDone, ""); err != nil {
				return
			}
		}
		if _, err := m.st.TransitionTask(ctx, task.ID, StateDone); err != nil {
			return
		}
		_ = m.saveRun(ctx, run)
		return
	}
	if err := m.completeDelivery(ctx, run, task, sp); err != nil {
		m.failRun(ctx, run, err.Error())
		_, _ = m.st.TransitionTask(ctx, task.ID, StateBlocked)
		return
	}
}

// herdrPaneWorking reports whether herdr says the pane's agent is in a turn.
func herdrPaneWorking(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "working", "busy":
		return true
	}
	return false
}

// herdrPaneBlocked reports whether the agent stopped on a question or approval.
func herdrPaneBlocked(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "blocked", "waiting", "needs_input":
		return true
	}
	return false
}

// paneConversationIntact reports whether reusing pane still has the previous
// agent conversation. A changed session id or a session file that is gone
// means the earlier conversation was lost, so the next prompt must carry the
// full task context instead of sending only a follow-up.
func paneConversationIntact(prev *Run, pane herdrPane) bool {
	if pane.Agent == "" {
		return false
	}
	if prev == nil {
		return true
	}
	prevSession := strings.TrimSpace(prev.Session.Session)
	current := strings.TrimSpace(pane.AgentSession.Value)
	if prevSession != "" && current != prevSession {
		return false
	}
	if prevSession != "" && strings.HasSuffix(prevSession, ".jsonl") {
		if _, err := os.Stat(prevSession); err != nil {
			return false
		}
	}
	return true
}

// herdrPaneFinished reports whether the agent is quiet or already exited. A
// pane that fell back to an empty shell after the agent process exited also
// counts as finished, which covers runtimes that clear agent_status late.
func herdrPaneFinished(pane herdrPane, _ string) bool {
	status := strings.ToLower(strings.TrimSpace(pane.AgentStatus))
	switch status {
	case "idle", "done", "clear", "exited":
		return true
	case "", "unknown":
		return strings.TrimSpace(pane.Agent) == ""
	}
	return false
}

// scheduleFinish claims one asynchronous finishing pass for run. Running it
// off the scheduler loop keeps pane polling, steering and dispatch alive while
// a verify hook or merge is slow, and the claim prevents duplicate integration.
func (m *Module) scheduleFinish(ctx context.Context, run Run) bool {
	if m == nil || run.ID == "" {
		return false
	}
	m.finishMu.Lock()
	if m.finishing == nil {
		m.finishing = map[string]bool{}
	}
	if m.finishing[run.ID] {
		m.finishMu.Unlock()
		return false
	}
	m.finishing[run.ID] = true
	m.finishMu.Unlock()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		fctx, cancel := context.WithCancel(ctx)
		entry := m.registerRunCancel(run.TaskID, run.ID, cancel)
		defer func() {
			m.unregisterRunCancel(entry)
			cancel()
			m.finishMu.Lock()
			delete(m.finishing, run.ID)
			m.finishMu.Unlock()
		}()
		m.finishRun(fctx, &run)
	}()
	return true
}

// preserveRunWork snapshots any uncommitted work into the task branch (or the
// direct checkout when auto_commit is on) before a task is handed to review.
// It never removes a worktree or branch.
func (m *Module) preserveRunWork(ctx context.Context, run *Run, task Task, sp Space) {
	if m == nil || run == nil {
		return
	}
	direct := run.Workspace.Kind == "direct" ||
		(run.Workspace.Kind == "" && cleanDir(run.Workspace.Path) == cleanDir(sp.BaseDir)) ||
		(run.Workspace.Kind == "" && sp.Isolation != "worktree")
	if direct {
		dir := run.Workspace.Path
		if dir == "" {
			dir = sp.BaseDir
		}
		if WorktreeValid(ctx, dir) {
			sha := ""
			if sp.AutoCommit {
				if committedSHA, committed, err := CommitAll(ctx, dir, "Task "+task.ID+": "+task.Title+" (stopped)"); err == nil && committed {
					sha = committedSHA
				}
			}
			if sha == "" {
				sha, _ = HeadSHA(ctx, dir)
			}
			if sha != "" {
				run.Delivery.SourceSHA = sha
				run.Delivery.FinalSHA = sha
				if run.Delivery.Integration == "" {
					run.Delivery.Integration = "uncommitted"
				}
			}
		}
		if run.Delivery.Integration == "" {
			run.Delivery.Integration = "uncommitted"
		}
		if run.Delivery.Note == "" {
			run.Delivery.Note = "stopped: work preserved"
		}
		_ = m.saveRun(ctx, run)
		return
	}
	if run.Workspace.Path != "" && WorktreeValid(ctx, run.Workspace.Path) {
		sha, committed, err := CommitAll(ctx, run.Workspace.Path, "Task "+task.ID+": "+task.Title+" (stopped)")
		if err != nil {
			if run.Delivery.Integration == "" {
				run.Delivery.Integration = "unmerged"
			}
			run.Delivery.Note = "stop snapshot failed: " + tail(err.Error(), 300)
		} else {
			if !committed {
				sha, _ = HeadSHA(ctx, run.Workspace.Path)
			}
			if sha != "" {
				run.Delivery.SourceSHA = sha
				if run.Delivery.Integration != "merged" && run.Delivery.Integration != "conflict" {
					if sha != run.Workspace.BaseSHA {
						run.Delivery.CandidateSHA = sha
						run.Delivery.Integration = "unmerged"
					} else if run.Delivery.Integration == "" {
						run.Delivery.Integration = "not_applicable"
						if run.Delivery.Note == "" {
							run.Delivery.Note = "stopped before changes"
						}
					}
				}
			}
		}
	}
	if run.Delivery.Integration == "" {
		run.Delivery.Integration = "unmerged"
		if run.Delivery.Note == "" {
			run.Delivery.Note = "stopped: worktree preserved"
		}
	}
	_ = m.saveRun(ctx, run)
}

// stopTask safely pauses an active task: it interrupts in-flight work, keeps
// the worktree/branch and committed changes, and hands the task to review.
// Nothing is deleted, so an abnormal "finishing" freeze cannot lose work.
func (m *Module) stopTask(ctx context.Context, taskID, reason string, auto bool) (Task, error) {
	cur, err := m.st.GetTask(ctx, taskID)
	if err != nil {
		return Task{}, err
	}
	if cur.State == StateReview {
		return cur, nil
	}
	if cur.State != StateRunning && cur.State != StateIntegrating {
		return Task{}, fmt.Errorf("%w: %s: cannot stop", ErrConflict, cur.State)
	}
	if m != nil {
		m.cancelTaskRuns(taskID)
	}
	runs, err := m.st.ListRuns(ctx, taskID)
	if err != nil {
		return Task{}, err
	}
	sp, spErr := m.st.GetSpace(ctx, cur.SpaceID)
	stoppedRuns := []string{}
	for i := range runs {
		r := &runs[i]
		switch r.State {
		case RunQueued, RunStarting, RunRunning:
		default:
			continue
		}
		if m != nil {
			m.recordAgentReply(ctx, r, cur)
			if spErr == nil {
				m.preserveRunWork(ctx, r, cur, sp)
			}
		}
		r.Phase = "stopped"
		_ = m.saveRun(ctx, r)
		_, _ = m.st.TransitionRun(ctx, r.ID, RunReview, "stopped")
		_, _ = m.st.AddEvent(ctx, Event{
			Kind: "run.stopped", SpaceID: cur.SpaceID, TaskID: taskID, RunID: r.ID,
			Payload: map[string]any{"reason": reason, "auto": auto},
		})
		stoppedRuns = append(stoppedRuns, r.ID)
	}
	updated, err := m.st.TransitionTask(ctx, taskID, StateReview)
	if err != nil {
		return Task{}, err
	}
	_, _ = m.st.AddEvent(ctx, Event{
		Kind: "task.stopped", SpaceID: cur.SpaceID, TaskID: taskID,
		Payload: map[string]any{
			"reason": reason, "auto": auto, "from": string(cur.State),
			"to": string(updated.State), "runs": stoppedRuns,
		},
	})
	return updated, nil
}

// maintain is the periodic fallback: it repairs stale task/run state pairs and
// retries cleanup work that was interrupted earlier.
func (m *Module) maintain(ctx context.Context) {
	if m == nil || ctx.Err() != nil {
		return
	}
	m.recoverStaleTasks(ctx)
	m.recoverStrayRuns(ctx)
	m.reconcileCleanup(ctx)
}

func (m *Module) recoverStaleTasks(ctx context.Context) {
	rows, err := m.st.db.QueryContext(ctx, `SELECT `+taskColumns()+` FROM tasks WHERE state IN ('running', 'integrating')`)
	if err != nil {
		return
	}
	tasks := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			rows.Close()
			return
		}
		tasks = append(tasks, t)
	}
	rows.Close()
	for _, task := range tasks {
		if ctx.Err() != nil {
			return
		}
		runs, err := m.st.ListRuns(ctx, task.ID)
		if err != nil {
			continue
		}
		var active, latest *Run
		for i := range runs {
			r := &runs[i]
			latest = r
			switch r.State {
			case RunQueued, RunStarting, RunRunning:
				active = r
			}
		}
		if active != nil {
			isIntegrating := active.Phase == "integrating" || active.Phase == "finishing"
			if !isIntegrating && task.State == StateIntegrating && active.State == RunRunning {
				// The finish pass recorded the task state but not the run phase.
				// Resume it when no worker owns the run, otherwise let it run.
				if !m.hasFinishClaim(active.ID) && time.Since(active.UpdatedAt) >= m.staleGrace {
					m.scheduleFinish(ctx, *active)
				}
				continue
			}
			if isIntegrating {
				owned := m.hasFinishClaim(active.ID)
				if !owned && time.Since(active.UpdatedAt) >= m.staleGrace {
					// No worker owns this integration (for example a legacy crash
					// left the labels behind): hand it to review, never discard.
					m.stopTask(ctx, task.ID, "integration has no active worker; work preserved for review", true)
				} else if owned && time.Since(active.UpdatedAt) >= m.integrationGrace {
					m.stopTask(ctx, task.ID, "integration timed out; work preserved for review", true)
				}
			}
			continue
		}
		if time.Since(task.UpdatedAt) < m.staleGrace {
			continue
		}
		if latest == nil {
			m.stopTask(ctx, task.ID, "task has no active run", true)
			continue
		}
		if time.Since(latest.UpdatedAt) < m.staleGrace {
			continue
		}
		switch latest.State {
		case RunFailed, RunInterrupted:
			m.recoverTaskBlocked(ctx, task, "run already failed")
		default:
			m.stopTask(ctx, task.ID, "run already ended; work preserved for review", true)
		}
	}
}

// recoverStrayRuns ends active runs whose task already left running/integrating,
// such as a completed or manually moved task that was never cleaned up.
func (m *Module) recoverStrayRuns(ctx context.Context) {
	runs, err := m.activeRuns(ctx)
	if err != nil {
		return
	}
	for i := range runs {
		run := runs[i]
		task, err := m.st.GetTask(ctx, run.TaskID)
		if err != nil {
			continue
		}
		if task.State == StateRunning || task.State == StateIntegrating || task.State == StateCanceled {
			continue
		}
		m.cancelTaskRuns(task.ID)
		if sp, err := m.st.GetSpace(ctx, task.SpaceID); err == nil {
			m.preserveRunWork(ctx, &run, task, sp)
		}
		if _, err := m.st.TransitionRun(ctx, run.ID, RunInterrupted, "stale"); err != nil {
			continue
		}
		_, _ = m.st.AddEvent(ctx, Event{
			Kind: "run.recovered", SpaceID: task.SpaceID, TaskID: task.ID, RunID: run.ID,
			Payload: map[string]any{"reason": "task is " + string(task.State), "auto": true},
		})
	}
}

func (m *Module) recoverTaskBlocked(ctx context.Context, task Task, reason string) {
	if task.State != StateRunning && task.State != StateIntegrating {
		return
	}
	m.cancelTaskRuns(task.ID)
	updated, err := m.st.TransitionTask(ctx, task.ID, StateBlocked)
	if err != nil {
		return
	}
	_, _ = m.st.AddEvent(ctx, Event{
		Kind: "task.recovered", SpaceID: task.SpaceID, TaskID: task.ID,
		Payload: map[string]any{
			"reason": reason, "auto": true,
			"from": string(task.State), "to": string(updated.State),
		},
	})
}

// refreshRunSession updates a run's stored agent session from its pane.
// A reused pane can open a fresh conversation, or a new agent writes its
// session file only after startup; reading the pane first keeps finish from
// reading the previous session file and recording an older turn's reply.
func (m *Module) refreshRunSession(ctx context.Context, run *Run) {
	if run == nil || m.herdr == nil || run.Session.PaneID == "" {
		return
	}
	panes, err := m.herdr.panes(ctx)
	if err != nil {
		return
	}
	for _, p := range panes {
		if p.PaneID != run.Session.PaneID {
			continue
		}
		if run.Workspace.WorkspaceID != "" && p.WorkspaceID != "" && p.WorkspaceID != run.Workspace.WorkspaceID {
			continue
		}
		agent := p.Agent
		if agent == "" {
			agent = run.Session.Agent
		}
		sess := strings.TrimSpace(p.AgentSession.Value)
		if sess != "" && (sess != run.Session.Session || agent != run.Session.Agent) {
			run.Session.Agent = agent
			run.Session.Session = sess
			_ = m.saveRun(ctx, run)
		}
		return
	}
}

// recordAgentReply records the run's assistant reply and returns the parsed
// turn outcome. A session transcript that ended in an error has no pane-text
// fallback recorded as a reply; the error itself is reported by failAgentRun.
// When the session file is readable it is the only source of the reply: the
// pane screen is a last resort for runtimes that report no session file at
// all, never a stand-in when the transcript has no new assistant text.
func (m *Module) recordAgentReply(ctx context.Context, run *Run, task Task) (agentOutcome, bool) {
	m.refreshRunSession(ctx, run)
	outcome, parsed := agentSessionOutcome(ctx, run.Session.Session, run.Session.Agent)
	if outcome.Usage != nil {
		run.Usage = outcome.Usage
	}
	paneID := run.Session.PaneID
	if paneID == "" {
		return outcome, parsed
	}
	var n int
	if err := m.st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events
		WHERE kind = 'task.agent.reply' AND run_id = ?`, run.ID).Scan(&n); err != nil || n > 0 {
		return outcome, parsed
	}
	txt := outcome.Reply
	if !parsed {
		txt = agentSessionReply(run.Session.Session)
	}
	if strings.TrimSpace(txt) == "" && !(parsed && outcome.Failed) {
		if parsed || agentSessionFile(run.Session.Session) {
			// The transcript is readable and the current turn has no reply
			// yet; give the agent's write a brief moment instead of reading
			// the terminal, which still shows the prompt and older output.
			for i := 0; i < 3 && strings.TrimSpace(txt) == ""; i++ {
				if !sleepCtx(ctx, 120*time.Millisecond) {
					break
				}
				outcome, parsed = agentSessionOutcome(ctx, run.Session.Session, run.Session.Agent)
				if outcome.Usage != nil {
					run.Usage = outcome.Usage
				}
				if parsed && outcome.Failed {
					break
				}
				if !parsed {
					txt = agentSessionReply(run.Session.Session)
				} else {
					txt = outcome.Reply
				}
			}
		} else {
			var err error
			txt, err = m.herdr.readAgent(ctx, paneID, 80)
			if err != nil {
				return outcome, parsed
			}
			txt = paneReplyText(txt)
		}
	}
	m.recordReplyText(ctx, run, task, txt)
	return outcome, parsed
}

// failAgentRun handles a run whose agent transcript ended in an error. It
// records the error visibly, lets the space's auto-retry policy try again,
// and otherwise blocks the task with its worktree and pane preserved.
func (m *Module) failAgentRun(ctx context.Context, run *Run, task Task, outcome agentOutcome) {
	if ctx.Err() != nil {
		return
	}
	msg := strings.TrimSpace(outcome.Error)
	if msg == "" {
		msg = "the agent reported an error and stopped"
	}
	msg = truncateRunes(msg, 800)
	_, _ = m.st.AddEvent(ctx, Event{
		Kind: "run.agent_error", SpaceID: task.SpaceID, TaskID: task.ID, RunID: run.ID,
		Payload: map[string]any{"error": msg},
	})
	reason := "agent reported an error: " + msg
	if m.autoRetry(ctx, run, task, reason, "", true) {
		return
	}
	m.failRun(ctx, run, reason)
}

func (m *Module) recordReplyText(ctx context.Context, run *Run, task Task, txt string) {
	if strings.TrimSpace(txt) == "" {
		return
	}
	var n int
	if err := m.st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events
		WHERE kind = 'task.agent.reply' AND run_id = ?`, run.ID).Scan(&n); err != nil || n > 0 {
		return
	}
	txt = tail(txt, 4000)
	txt = strings.TrimRight(txt, "\n\r \t")
	if txt == "" {
		return
	}
	_, _ = m.st.AddEvent(ctx, Event{
		Kind: "task.agent.reply", SpaceID: task.SpaceID, TaskID: task.ID, RunID: run.ID,
		Payload: map[string]any{"text": txt},
	})
}

func (m *Module) pollActive(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	runs, err := m.activeRuns(ctx)
	if err != nil || len(runs) == 0 {
		return
	}
	remaining := make([]Run, 0, len(runs))
	for i := range runs {
		run := runs[i]
		if isACPRun(&run) {
			continue
		}
		if m.checkRunTimeout(ctx, &run) {
			continue
		}
		remaining = append(remaining, run)
	}
	if len(remaining) == 0 {
		return
	}
	panes, err := m.herdr.panes(ctx)
	if err != nil {
		return
	}
	byID := map[string]herdrPane{}
	for _, p := range panes {
		byID[p.PaneID] = p
	}
	for i := range remaining {
		run := remaining[i]
		paneID := run.Session.PaneID
		if paneID == "" {
			continue
		}
		pane, ok := byID[paneID]
		if !ok {
			if run.Phase == "integrating" || run.Phase == "finishing" {
				m.stopTask(ctx, run.TaskID, "agent pane disappeared during finishing", true)
				continue
			}
			err := fmt.Errorf("pane no longer exists")
			if m.autoRetryInfra(ctx, &run, err) {
				continue
			}
			m.failRun(ctx, &run, err.Error())
			continue
		}
		agent := pane.Agent
		if agent == "" {
			agent = run.Session.Agent
		}
		sess := pane.AgentSession.Value
		if run.Session.Agent != agent || run.Session.Session != sess {
			run.Session.Agent = agent
			run.Session.Session = sess
			if err := m.saveRun(ctx, &run); err != nil {
				continue
			}
		}
		if herdrPaneWorking(pane.AgentStatus) && !run.Session.Busy {
			run.Session.Busy = true
			if err := m.saveRun(ctx, &run); err != nil {
				continue
			}
		}
		if herdrPaneBlocked(pane.AgentStatus) && run.State == RunRunning && run.Phase == "running" {
			m.failRun(ctx, &run, "agent is waiting for input; answer it in the session and retry")
			continue
		}
		if run.State == RunRunning && run.Phase == "running" &&
			herdrPaneFinished(pane, run.Session.Agent) &&
			time.Since(run.UpdatedAt) >= m.idleDelay &&
			(run.Session.Busy || m.busyGrace == 0 || time.Since(run.UpdatedAt) >= m.busyGrace) {
			m.scheduleFinish(ctx, run)
		}
	}
}

// checkRunTimeout stops a running run whose space timeout elapsed. It records
// run.timeout, closes the agent workspace and fails (or auto-retries) the run.
func (m *Module) checkRunTimeout(ctx context.Context, run *Run) bool {
	if run.State != RunRunning {
		return false
	}
	task, err := m.st.GetTask(ctx, run.TaskID)
	if err != nil {
		return false
	}
	sp, err := m.st.GetSpace(ctx, task.SpaceID)
	if err != nil || sp.TimeoutSeconds <= 0 {
		return false
	}
	timeout := time.Duration(sp.TimeoutSeconds) * time.Second
	if time.Since(run.CreatedAt) <= timeout {
		return false
	}
	_, _ = m.st.AddEvent(ctx, Event{Kind: "run.timeout", SpaceID: sp.ID, TaskID: task.ID, RunID: run.ID,
		Payload: map[string]any{"seconds": sp.TimeoutSeconds}})
	if run.Workspace.WorkspaceID != "" {
		_ = m.herdr.closeWorkspace(ctx, run.Workspace.WorkspaceID)
	}
	reason := fmt.Sprintf("timeout after %ds", sp.TimeoutSeconds)
	if m.autoRetry(ctx, run, task, reason, "", true) {
		return true
	}
	m.failRun(ctx, run, reason)
	return true
}

func (m *Module) reconcile(ctx context.Context) {
	m.mu.Lock()
	recovering := !m.bootReconciled
	m.bootReconciled = true
	m.mu.Unlock()

	m.reconcileCleanup(ctx)
	runs, err := m.activeRuns(ctx)
	if err != nil || len(runs) == 0 {
		return
	}
	panes, err := m.herdr.panes(ctx)
	if err != nil {
		return
	}
	byID := map[string]herdrPane{}
	for _, p := range panes {
		byID[p.PaneID] = p
	}
	for i := range runs {
		run := runs[i]
		if isACPRun(&run) && recovering {
			m.reconcileRecovering(ctx, &run, herdrPane{}, false)
			continue
		}
		paneID := run.Session.PaneID
		pane, ok := byID[paneID]
		if recovering {
			m.reconcileRecovering(ctx, &run, pane, ok)
			continue
		}
		if paneID == "" || !ok {
			if run.Phase == "integrating" || run.Phase == "finishing" {
				m.stopTask(ctx, run.TaskID, "agent pane disappeared during finishing", true)
				continue
			}
			m.failRun(ctx, &run, "interrupted: pane no longer exists")
			continue
		}
		if run.Phase == "prompting" {
			if herdrPaneWorking(pane.AgentStatus) {
				run.Phase = "running"
				_ = m.saveRun(ctx, &run)
			} else {
				m.failRun(ctx, &run, "delivery uncertain")
				continue
			}
		}
		if run.State == RunRunning && run.Phase == "running" &&
			herdrPaneFinished(pane, run.Session.Agent) &&
			time.Since(run.UpdatedAt) >= m.idleDelay {
			m.scheduleFinish(ctx, run)
		}
	}
}

// reconcileRecovering handles an active run found by the startup reconcile.
// A run persisted by an earlier process is never resumed or auto-retried: it
// is marked interrupted unless its pane shows the agent still working.
func (m *Module) reconcileRecovering(ctx context.Context, run *Run, pane herdrPane, paneExists bool) {
	if isACPRun(run) {
		m.interruptRun(ctx, run, "ACP session interrupted")
		return
	}
	if run.Phase == "integrating" || run.Phase == "finishing" {
		// The agent already finished and integration was interrupted by a
		// restart. Keep the worktree/branch and hand the task to review so
		// the person can inspect it instead of discarding or blocking it.
		m.stopTask(ctx, run.TaskID, "integration interrupted by restart", true)
		return
	}
	paneID := run.Session.PaneID
	if paneID == "" || !paneExists {
		m.interruptRun(ctx, run, "pane no longer exists")
		return
	}
	if run.Phase == "prompting" {
		// A pane already working proves the prompt was accepted before the
		// restart; keep observing the run instead of leaving it interrupted.
		if herdrPaneWorking(pane.AgentStatus) {
			run.Phase = "running"
			_ = m.saveRun(ctx, run)
			return
		}
		m.interruptRun(ctx, run, "delivery uncertain")
		return
	}
	if run.State == RunStarting || run.Phase == "starting" {
		m.interruptRun(ctx, run, "starting")
		return
	}
	if herdrPaneWorking(pane.AgentStatus) || strings.EqualFold(pane.AgentStatus, "running") {
		return
	}
	if run.Phase != "running" {
		m.interruptRun(ctx, run, "state uncertain")
		return
	}
	if run.State == RunRunning && run.Phase == "running" &&
		herdrPaneFinished(pane, run.Session.Agent) &&
		time.Since(run.UpdatedAt) >= m.idleDelay {
		m.scheduleFinish(ctx, *run)
	}
}

func (m *Module) reconcileSteers(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	rows, err := m.st.db.QueryContext(ctx, `SELECT e.seq, e.kind, e.space_id, e.task_id, e.run_id, e.payload
		FROM events e JOIN runs r ON e.run_id=r.id AND e.task_id=r.task_id
		JOIN tasks t ON t.id=r.task_id
		WHERE e.kind IN ('task.steer', 'task.steer.delivered')
		AND t.state='running' AND r.state='running' AND r.phase='running' ORDER BY e.seq`)
	if err != nil {
		return
	}
	type steerItem struct {
		seq                          int64
		spaceID, taskID, runID, text string
	}
	delivered := map[int64]bool{}
	var pending []steerItem
	for rows.Next() {
		var (
			seq                               int64
			kind, spaceID, taskID, runID, pay string
		)
		if err := rows.Scan(&seq, &kind, &spaceID, &taskID, &runID, &pay); err != nil {
			rows.Close()
			return
		}
		var payload struct {
			Text     string `json:"text"`
			SteerSeq int64  `json:"steer_seq"`
		}
		_ = json.Unmarshal([]byte(pay), &payload)
		if kind == "task.steer.delivered" {
			delivered[payload.SteerSeq] = true
			continue
		}
		pending = append(pending, steerItem{seq: seq, spaceID: spaceID, taskID: taskID, runID: runID, text: payload.Text})
	}
	rows.Close()
	pending = slices.DeleteFunc(pending, func(s steerItem) bool { return delivered[s.seq] || strings.TrimSpace(s.text) == "" })
	if rows.Err() != nil || len(pending) == 0 {
		return
	}
	panes, err := m.herdr.panes(ctx)
	if err != nil {
		return
	}
	byID := map[string]herdrPane{}
	for _, p := range panes {
		byID[p.PaneID] = p
	}
	for _, s := range pending {
		run, err := m.getRun(ctx, s.runID)
		if err != nil || run.State != RunRunning || run.Phase != "running" {
			continue
		}
		paneID := run.Session.PaneID
		if paneID == "" {
			continue
		}
		if _, ok := byID[paneID]; !ok {
			continue
		}
		if err := m.herdr.promptWhenReady(ctx, paneID, buildSteerPrompt(s.text), m.promptWait); err != nil {
			continue
		}
		_, _ = m.st.AddEvent(ctx, Event{
			Kind: "task.steer.delivered", SpaceID: s.spaceID, TaskID: s.taskID, RunID: s.runID,
			Payload: map[string]any{"steer_seq": s.seq},
		})
	}
}

// herdrTaskAgentName builds the name herdr's agent.start accepts: lowercase
// letters, digits and hyphens only, so task ids (tk_...) and agent display
// names (e.g. "Reviewer") are both slugged.
func herdrTaskAgentName(taskID, agentName string) string {
	const maxLen = 32
	name := "roost-" + herdrAgentSlug(taskID)
	if len(name) > maxLen {
		name = strings.TrimRight(name[:maxLen], "-")
	}
	slug := herdrAgentSlug(agentName)
	if slug == "" {
		return name
	}
	room := maxLen - len(name) - 1
	if room < 3 {
		return name
	}
	if len(slug) > room {
		slug = strings.TrimRight(slug[:room], "-")
	}
	return name + "-" + slug
}

// herdrAgentSlug turns an agent's display name into the lowercase
// [a-z0-9-] token herdr accepts in agent.start names.
func herdrAgentSlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// paneReplyText trims a terminal snapshot down to the agent's last output
// block: the pane still holds the prompt, chrome and earlier turns, none of
// which is a reply.
func paneReplyText(screen string) string {
	screen = strings.ReplaceAll(screen, "\r\n", "\n")
	screen = strings.ReplaceAll(screen, "\r", "\n")
	lines := strings.Split(screen, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	// Drop trailing blank lines, then take the last block separated by a
	// blank line (the agent's final message on most TUI layouts).
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	start := end
	for start > 0 && strings.TrimSpace(lines[start-1]) != "" {
		start--
	}
	if start == end {
		return ""
	}
	block := strings.Join(lines[start:end], "\n")
	return strings.TrimSpace(tail(block, 1500))
}

// agentSessionReply returns the last assistant text of a JSONL agent session
// file (pi, codex and claude all record {message:{role,content}} rows). It
// returns "" when the path is missing or holds no assistant text after the
// latest user message, so an earlier turn is never reported as this turn's
// reply.
func agentSessionReply(path string) string {
	if path == "" || !strings.HasSuffix(path, ".jsonl") {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var last string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var row struct {
			Type        string `json:"type"`
			IsSidechain bool   `json:"isSidechain"`
			IsMeta      bool   `json:"isMeta"`
			Message     struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		if row.IsSidechain || row.IsMeta {
			continue
		}
		role := row.Message.Role
		content := row.Message.Content
		if role == "" {
			role = row.Role
			content = row.Content
		}
		switch role {
		case "user":
			last = ""
		case "assistant":
			if len(content) == 0 {
				continue
			}
			if s := contentText(content); strings.TrimSpace(s) != "" {
				last = s
			}
		}
	}
	return last
}

// contentText flattens an assistant content field: a plain string or a list
// of {type:"text", text:"..."} blocks.
func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var b strings.Builder
	for _, blk := range blocks {
		if blk.Type == "text" && blk.Text != "" {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(blk.Text)
		}
	}
	return b.String()
}
