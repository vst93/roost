package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const defaultGlobalConcurrency = 4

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

	mu     sync.Mutex
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// integMu guards integLocks, which serializes integration work per repo.
	integMu    sync.Mutex
	integLocks map[string]*sync.Mutex
}

// NewModule builds a scheduler over st whose worktrees live under dir and
// whose executor is the herdr TUI listening on herdrSocket.
func NewModule(st *Store, dir, herdrSocket string) *Module {
	return &Module{
		st:         st,
		dir:        dir,
		herdr:      newHerdrClient(herdrSocket),
		tick:       2 * time.Second,
		idleDelay:  10 * time.Second,
		promptWait: 120 * time.Second,
		busyGrace:  45 * time.Second,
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
	if m.cancel != nil {
		m.mu.Unlock()
		return
	}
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
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.reconcileSteers(ctx)
			m.pollActive(ctx)
			m.dispatch(ctx)
		}
	}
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
	if _, err := m.st.db.ExecContext(ctx, `UPDATE runs SET phase=?, session=?, workspace=?, delivery=?, error=?, updated_at=?
		WHERE id=?`, r.Phase, string(session), string(ws), string(delivery), r.Error,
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
	run.Error = msg
	if err := m.saveRun(ctx, run); err != nil {
		return
	}
	if _, err := m.st.TransitionRun(ctx, run.ID, RunFailed, run.Phase); err != nil {
		return
	}
	_, _ = m.st.TransitionTask(ctx, run.TaskID, StateBlocked)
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

func (m *Module) dispatch(ctx context.Context) {
	spaces, err := m.st.ListSpaces(ctx)
	if err != nil {
		return
	}
	spaceByID := map[string]Space{}
	for _, sp := range spaces {
		spaceByID[sp.ID] = sp
	}

	taskStates := map[string]State{}
	rows, err := m.st.db.QueryContext(ctx, `SELECT id, state FROM tasks`)
	if err != nil {
		return
	}
	for rows.Next() {
		var id, state string
		if err := rows.Scan(&id, &state); err != nil {
			rows.Close()
			return
		}
		taskStates[id] = State(state)
	}
	rows.Close()

	globalActive := 0
	spaceActive := map[string]int{}
	busyTask := map[string]bool{}
	rrows, err := m.st.db.QueryContext(ctx, `SELECT r.task_id, r.state, t.space_id
		FROM runs r JOIN tasks t ON t.id = r.task_id
		WHERE r.state IN ('queued', 'starting', 'running')`)
	if err != nil {
		return
	}
	for rrows.Next() {
		var taskID, state, spaceID string
		if err := rrows.Scan(&taskID, &state, &spaceID); err != nil {
			rrows.Close()
			return
		}
		busyTask[taskID] = true
		if state == string(RunStarting) || state == string(RunRunning) {
			globalActive++
			spaceActive[spaceID]++
		}
	}
	rrows.Close()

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

	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.ID < b.ID
	})

	for _, t := range candidates {
		if globalActive >= defaultGlobalConcurrency {
			break
		}
		if busyTask[t.ID] {
			continue
		}
		sp, ok := spaceByID[t.SpaceID]
		if !ok {
			continue
		}
		if spaceActive[sp.ID] >= sp.Concurrency {
			continue
		}
		depsOK := true
		for _, dep := range t.Deps {
			if taskStates[dep] != StateDone {
				depsOK = false
				break
			}
		}
		if !depsOK {
			continue
		}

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
		globalActive++
		spaceActive[sp.ID]++
		busyTask[t.ID] = true

		runID := run.ID
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.executeRun(ctx, runID)
		}()
	}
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

	wtPath := filepath.Join(m.dir, "worktrees", sp.ID, task.ID)
	branch := "roost/task-" + task.ID
	target := spaceTarget(sp)

	// Find the most recent earlier run of this task that had a workspace, so a
	// retry can reuse its worktree and pane.
	var prev *Run
	if runs, err := m.st.ListRuns(ctx, task.ID); err == nil {
		for i := range runs {
			r := runs[i]
			if r.ID != run.ID && r.Workspace.Path != "" {
				prev = &r
			}
		}
	}

	baseSHA := ""
	reused := false
	if prev != nil && prev.Workspace.Path == wtPath && WorktreeValid(ctx, wtPath) {
		baseSHA = prev.Workspace.BaseSHA
		if baseSHA == "" {
			baseSHA, _ = HeadSHA(ctx, wtPath)
		}
		reused = true
	} else {
		if _, err := os.Stat(wtPath); err == nil {
			_ = ForceRemoveWorktree(ctx, sp.BaseDir, wtPath)
		}
		if HasBranch(ctx, sp.BaseDir, branch) {
			if sha, err := AddWorktreeForBranch(ctx, sp.BaseDir, wtPath, branch); err == nil {
				baseSHA = sha
				if prev != nil && prev.Workspace.BaseSHA != "" {
					baseSHA = prev.Workspace.BaseSHA
				}
				reused = true
			} else {
				_ = ForceRemoveWorktree(ctx, sp.BaseDir, wtPath)
				_ = DeleteBranch(ctx, sp.BaseDir, branch)
			}
		}
	}
	if !reused {
		baseRef := baseRefFor(ctx, sp.BaseDir, target)
		baseSHA, err = CreateWorktree(ctx, sp.BaseDir, wtPath, branch, baseRef)
		if err != nil {
			m.failRun(ctx, &run, err.Error())
			return
		}
	} else if baseSHA == "" {
		baseSHA, _ = HeadSHA(ctx, wtPath)
	}
	run.Workspace.Path = wtPath
	run.Workspace.Branch = branch
	run.Workspace.BaseSHA = baseSHA
	if err := m.saveRun(ctx, &run); err != nil {
		return
	}

	paneReused := false
	if reused && prev != nil && prev.Workspace.WorkspaceID != "" && prev.Session.PaneID != "" {
		if panes, err := m.herdr.panes(ctx); err == nil {
			for _, p := range panes {
				if p.PaneID == prev.Session.PaneID && p.WorkspaceID == prev.Workspace.WorkspaceID &&
					p.AgentStatus != "working" {
					run.Workspace.WorkspaceID = prev.Workspace.WorkspaceID
					run.Session.PaneID = prev.Session.PaneID
					run.Session.Agent = sp.Agent
					run.Session.Session = p.AgentSession.Value
					if err := m.saveRun(ctx, &run); err != nil {
						return
					}
					paneReused = true
					break
				}
			}
		}
	}
	if !paneReused {
		wsID, paneID, err := m.herdr.createWorkspace(ctx, wtPath, "roost task "+task.ID)
		if err != nil {
			m.failRun(ctx, &run, err.Error())
			return
		}
		run.Workspace.WorkspaceID = wsID
		run.Session.PaneID = paneID
		if err := m.saveRun(ctx, &run); err != nil {
			return
		}

		run.Session.Agent = sp.Agent
		if err := m.saveRun(ctx, &run); err != nil {
			return
		}
		if err := m.herdr.startAgent(ctx, paneID, sp.Agent, "roost-task-"+task.ID, spaceAgentArgs(sp)...); err != nil {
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
	if err := m.herdr.promptWhenReady(ctx, paneID, buildPrompt(task, sp, run.Workspace), m.promptWait); err != nil {
		m.failRun(ctx, &run, err.Error())
		return
	}
	run.Phase = "running"
	// UpdatedAt records when the prompt was delivered; the idle wait counts
	// from here.
	if err := m.saveRun(ctx, &run); err != nil {
		return
	}
}

func (m *Module) finishRun(ctx context.Context, run *Run) {
	task, err := m.st.GetTask(ctx, run.TaskID)
	if err != nil {
		return
	}
	msg := "Task " + task.ID + ": " + task.Title
	sha, committed, err := CommitAll(ctx, run.Workspace.Path, msg)
	if err != nil {
		m.failRun(ctx, run, err.Error())
		return
	}
	if !committed {
		sha, err = HeadSHA(ctx, run.Workspace.Path)
		if err != nil {
			m.failRun(ctx, run, err.Error())
			return
		}
	}
	if !committed && sha == run.Workspace.BaseSHA {
		m.failRun(ctx, run, "agent finished without making any changes")
		_, _ = m.st.TransitionTask(ctx, task.ID, StateBlocked)
		return
	}
	run.Delivery.SourceSHA = sha
	if err := m.saveRun(ctx, run); err != nil {
		return
	}
	sp, err := m.st.GetSpace(ctx, task.SpaceID)
	if err != nil {
		return
	}
	if _, err := m.st.TransitionTask(ctx, task.ID, StateIntegrating); err != nil {
		return
	}
	if _, err := m.st.TransitionRun(ctx, run.ID, RunRunning, "integrating"); err != nil {
		return
	}
	if err := m.deliverCandidate(ctx, run, task, sp); err != nil {
		m.failRun(ctx, run, err.Error())
		_, _ = m.st.TransitionTask(ctx, task.ID, StateBlocked)
		return
	}
	if sp.ManualAccept {
		if _, err := m.st.TransitionRun(ctx, run.ID, RunReview, ""); err != nil {
			return
		}
		if _, err := m.st.TransitionTask(ctx, task.ID, StateReview); err != nil {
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

func (m *Module) pollActive(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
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
		paneID := run.Session.PaneID
		if paneID == "" {
			continue
		}
		pane, ok := byID[paneID]
		if !ok {
			m.failRun(ctx, &run, "pane no longer exists")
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
		if pane.AgentStatus == "working" && !run.Session.Busy {
			run.Session.Busy = true
			if err := m.saveRun(ctx, &run); err != nil {
				continue
			}
		}
		if run.State == RunRunning && run.Phase == "running" &&
			(pane.AgentStatus == "idle" || pane.AgentStatus == "done") &&
			time.Since(run.UpdatedAt) >= m.idleDelay &&
			(run.Session.Busy || m.busyGrace == 0 || time.Since(run.UpdatedAt) >= m.busyGrace) {
			m.finishRun(ctx, &run)
		}
	}
}

func (m *Module) reconcile(ctx context.Context) {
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
		paneID := run.Session.PaneID
		pane, ok := byID[paneID]
		if paneID == "" || !ok {
			m.failRun(ctx, &run, "interrupted: pane no longer exists")
			continue
		}
		if run.Phase == "prompting" {
			m.failRun(ctx, &run, "delivery uncertain")
			continue
		}
		if run.State == RunRunning && run.Phase == "running" &&
			(pane.AgentStatus == "idle" || pane.AgentStatus == "done") &&
			time.Since(run.UpdatedAt) >= m.idleDelay {
			m.finishRun(ctx, &run)
		}
	}
}

func (m *Module) reconcileSteers(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	rows, err := m.st.db.QueryContext(ctx, `SELECT seq, kind, space_id, task_id, run_id, payload
		FROM events WHERE kind IN ('task.steer', 'task.steer.delivered') ORDER BY seq`)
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
			Text     string  `json:"text"`
			SteerSeq float64 `json:"steer_seq"`
		}
		_ = json.Unmarshal([]byte(pay), &payload)
		if kind == "task.steer.delivered" {
			delivered[int64(payload.SteerSeq)] = true
			continue
		}
		pending = append(pending, steerItem{seq: seq, spaceID: spaceID, taskID: taskID, runID: runID, text: payload.Text})
	}
	rows.Close()
	if len(pending) == 0 {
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
		if delivered[s.seq] || s.runID == "" {
			continue
		}
		run, err := m.getRun(ctx, s.runID)
		if err != nil || run.State != RunRunning {
			continue
		}
		paneID := run.Session.PaneID
		if paneID == "" {
			continue
		}
		if _, ok := byID[paneID]; !ok {
			continue
		}
		if err := m.herdr.promptWhenReady(ctx, paneID, s.text, m.promptWait); err != nil {
			continue
		}
		_, _ = m.st.AddEvent(ctx, Event{
			Kind: "task.steer.delivered", SpaceID: s.spaceID, TaskID: s.taskID, RunID: s.runID,
			Payload: map[string]any{"steer_seq": s.seq},
		})
	}
}
