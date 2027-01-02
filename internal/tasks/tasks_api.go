package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// decodeOptionalJSON decodes an optional request body: an empty body is valid.
func decodeOptionalJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(data)) == "" {
		return nil
	}
	return json.Unmarshal(data, v)
}

// effectiveAutoMerge reports whether a worktree task should merge on accept.
// Normalization keeps legacy delivery="auto" rows in step with auto_merge.
func effectiveAutoMerge(sp Space) bool {
	return sp.AutoMerge
}

// taskRunIntegrating reports whether the task's latest active run is already in
// the finishing/integration stage.
func taskRunIntegrating(ctx context.Context, st *Store, id string) bool {
	runs, err := st.ListRuns(ctx, id)
	if err != nil || len(runs) == 0 {
		return false
	}
	r := runs[len(runs)-1]
	if r.State != RunRunning && r.State != RunStarting {
		return false
	}
	return r.Phase == "integrating" || r.Phase == "finishing"
}

func taskActionHandler(st *Store, mod *Module, w http.ResponseWriter, r *http.Request, id, action string) {
	ctx := r.Context()
	var reqCandidate string
	if action == "accept" || action == "approve" || action == "merge" {
		var req struct {
			CandidateSHA string `json:"candidate_sha"`
		}
		if err := decodeOptionalJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		reqCandidate = req.CandidateSHA
	}
	// Serialize delivery decisions before loading the current run. A second
	// request must see the first one's persisted merge or push result.
	if mod != nil {
		switch action {
		case "accept", "approve", "merge", "push", "resolve_conflict", "stop", "pause":
			mu := mod.integLock("task:" + id)
			mu.Lock()
			defer mu.Unlock()
		}
	}
	switch action {
	case "delete":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		deleteTaskHandler(st, mod, w, r, id)
	case "comment", "steer":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		var req struct {
			Text string `json:"text"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		text := strings.TrimSpace(req.Text)
		if text == "" {
			writeError(w, http.StatusBadRequest, "invalid", "text: must not be empty")
			return
		}
		task, err := st.GetTask(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if action == "comment" {
			ev, err := st.AddEvent(ctx, Event{
				Kind: "task.comment", SpaceID: task.SpaceID, TaskID: id,
				Payload: map[string]any{"text": text},
			})
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"event": ev})
			return
		}
		runs, err := st.ListRuns(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if task.State != StateRunning || len(runs) == 0 {
			writeError(w, http.StatusConflict, "conflict", "no active run")
			return
		}
		run := runs[len(runs)-1]
		if (run.State != RunStarting && run.State != RunRunning) || run.Phase == "integrating" {
			writeError(w, http.StatusConflict, "conflict", "no active run")
			return
		}
		ev, err := st.AddEvent(ctx, Event{
			Kind: "task.steer", SpaceID: task.SpaceID, TaskID: id, RunID: run.ID,
			Payload: map[string]any{"text": text, "delivered": false},
		})
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"event": ev})
	case "reorder":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		var req struct {
			Position int     `json:"position"`
			State    State   `json:"state"`
			Before   *string `json:"before_id"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		if req.Before == nil || req.State == "" {
			req.State = StateQueued
		}
		task, err := st.reorderTask(ctx, id, req.State, req.Position, req.Before)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task})
	case "run_now":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		task, err := st.RunTaskNow(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task})
	case "explain":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		task, err := st.GetTask(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		explain, err := explainTask(ctx, st, task)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"explain": explain})
	case "accept", "approve":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		task, err := st.GetTask(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if task.State != StateReview {
			writeError(w, http.StatusConflict, "conflict", fmt.Sprintf("%s: review → done", task.State))
			return
		}
		sp, err := st.GetSpace(ctx, task.SpaceID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		runs, err := st.ListRuns(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		var last *Run
		if len(runs) > 0 {
			last = &runs[len(runs)-1]
		}
		shouldMerge := sp.Isolation == "worktree" && effectiveAutoMerge(sp) &&
			last != nil && last.Workspace.Kind != "direct" &&
			last.Delivery.Integration != "merged" &&
			last.Delivery.Integration != "not_applicable" &&
			(last.Delivery.SourceSHA != "" || last.Delivery.CandidateSHA != "" || last.Workspace.Branch != "")
		if shouldMerge {
			if recorded := deliveryCandidateSHA(last.Delivery); recorded != "" && reqCandidate != recorded {
				writeError(w, http.StatusConflict, "conflict", "candidate changed; refresh before approving")
				return
			}
			if mod == nil {
				writeError(w, http.StatusNotImplemented, "unsupported", "delivery is not available")
				return
			}
			opCtx, cancel := detachedDeliveryContext(ctx)
			err := mod.completeDelivery(opCtx, last, task, sp)
			if err != nil {
				cancel()
				writeError(w, http.StatusConflict, "conflict", err.Error())
				return
			}
			done, err := st.GetTask(opCtx, id)
			cancel()
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"task": done})
			return
		}
		if last != nil && last.State != RunDone {
			if _, err := st.TransitionRun(ctx, last.ID, RunDone, ""); err != nil {
				writeStoreError(w, err)
				return
			}
		}
		done, err := st.TransitionTask(ctx, id, StateDone)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		runID := ""
		if last != nil {
			runID = last.ID
		}
		if _, err := st.AddEvent(ctx, Event{
			Kind: "task.accepted", SpaceID: task.SpaceID, TaskID: id, RunID: runID,
			Payload: map[string]any{},
		}); err != nil {
			writeStoreError(w, err)
			return
		}
		// Direct runs commit on the current branch instead of merging a
		// worktree branch, so push the target only after this acceptance.
		if mod != nil && last != nil && sp.Isolation != "worktree" && last.Workspace.Kind != "worktree" &&
			sp.AutoPushTarget && last.Delivery.Integration == "merged" && !last.Delivery.Pushed && last.Delivery.FinalSHA != "" {
			opCtx, cancel := detachedDeliveryContext(ctx)
			mod.pushMerged(opCtx, last, task, sp, last.Delivery.FinalSHA)
			err := mod.saveRun(opCtx, last)
			cancel()
			if err != nil {
				writeStoreError(w, err)
				return
			}
		}
		// Non-merge acceptance cleans only a run that has nothing left to
		// merge (no changes, already merged, or delivery none); an unmerged
		// candidate keeps its worktree and branch for the manual merge.
		if mod != nil && last != nil &&
			(last.Delivery.Integration == "merged" || last.Delivery.Integration == "not_applicable") {
			opCtx, cancel := detachedDeliveryContext(ctx)
			mod.cleanupRunRetry(opCtx, last, sp, true)
			if fresh, err := st.GetTask(opCtx, id); err == nil {
				done = fresh
			}
			cancel()
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": done})
	case "merge":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		task, err := st.GetTask(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if task.State != StateDone && task.State != StateReview {
			writeError(w, http.StatusConflict, "conflict", fmt.Sprintf("%s: cannot merge", task.State))
			return
		}
		if mod == nil {
			writeError(w, http.StatusNotImplemented, "unsupported", "delivery is not available")
			return
		}
		sp, err := st.GetSpace(ctx, task.SpaceID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if sp.Isolation != "worktree" {
			writeError(w, http.StatusConflict, "conflict", "direct: nothing to merge")
			return
		}
		runs, err := st.ListRuns(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if len(runs) == 0 {
			writeError(w, http.StatusConflict, "conflict", "no task branch to merge")
			return
		}
		run := runs[len(runs)-1]
		if run.Workspace.Kind == "direct" {
			writeError(w, http.StatusConflict, "conflict", "direct: nothing to merge")
			return
		}
		if run.Delivery.Integration == "merged" {
			// A previous attempt may have merged and timed out before marking
			// the run/task done or finishing cleanup. Complete it idempotently.
			opCtx, cancel := detachedDeliveryContext(ctx)
			err := mod.completeDelivery(opCtx, &run, task, sp)
			if err != nil {
				cancel()
				writeError(w, http.StatusConflict, "conflict", err.Error())
				return
			}
			fresh, err := st.GetTask(opCtx, id)
			cancel()
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"task": fresh})
			return
		}
		if recorded := deliveryCandidateSHA(run.Delivery); recorded != "" && reqCandidate != recorded {
			writeError(w, http.StatusConflict, "conflict", "candidate changed; refresh before merging")
			return
		}
		// completeDelivery prepares the saved branch/commit/worktree when the
		// worktree was cleaned earlier, then merges into the target.
		opCtx, cancel := detachedDeliveryContext(ctx)
		err = mod.completeDelivery(opCtx, &run, task, sp)
		if err != nil {
			cancel()
			writeError(w, http.StatusConflict, "conflict", err.Error())
			return
		}
		fresh, err := st.GetTask(opCtx, id)
		cancel()
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": fresh})
	case "resolve_conflict":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		task, err := st.GetTask(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		switch task.State {
		case StateQueued, StateRunning, StateIntegrating:
			writeError(w, http.StatusConflict, "conflict", fmt.Sprintf("%s: task is already running", task.State))
			return
		}
		if mod == nil {
			writeError(w, http.StatusNotImplemented, "unsupported", "delivery is not available")
			return
		}
		sp, err := st.GetSpace(ctx, task.SpaceID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		runs, err := st.ListRuns(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if len(runs) == 0 {
			writeError(w, http.StatusConflict, "conflict", "no merge conflict to resolve")
			return
		}
		run := runs[len(runs)-1]
		if run.Delivery.Integration != "conflict" {
			writeError(w, http.StatusConflict, "conflict", "no merge conflict to resolve")
			return
		}
		updated, ev, err := mod.resolveConflict(ctx, task, sp, run)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": updated, "event": ev})
	case "push":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		task, err := st.GetTask(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		sp, err := st.GetSpace(ctx, task.SpaceID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if strings.TrimSpace(sp.Remote) == "" {
			writeError(w, http.StatusBadRequest, "invalid", "remote: not configured")
			return
		}
		if mod == nil {
			writeError(w, http.StatusNotImplemented, "unsupported", "delivery is not available")
			return
		}
		runs, err := st.ListRuns(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if (task.State != StateDone && task.State != StateReview) || len(runs) == 0 {
			writeError(w, http.StatusConflict, "conflict", "no merged run to push")
			return
		}
		last := &runs[len(runs)-1]
		target := spaceTarget(sp)
		sha := last.Delivery.FinalSHA
		if last.Delivery.Integration != "merged" || sha == "" || (last.Delivery.TargetBranch != "" && last.Delivery.TargetBranch != target) {
			writeError(w, http.StatusConflict, "conflict", "no merged run for this target")
			return
		}
		if last.Delivery.Pushed {
			writeJSON(w, http.StatusOK, map[string]any{"task": task})
			return
		}
		if !IsAncestor(ctx, sp.BaseDir, sha, "refs/heads/"+target) {
			writeError(w, http.StatusConflict, "conflict", "target no longer contains the merged commit")
			return
		}
		opCtx, cancel := detachedDeliveryContext(ctx)
		if _, err := pushTaskCommit(opCtx, sp.BaseDir, sp.Remote, target, sha); err != nil {
			cancel()
			writeError(w, http.StatusBadGateway, "push_failed", err.Error())
			return
		}
		last.Delivery.Pushed = true
		if strings.HasPrefix(last.Delivery.Note, "push failed:") {
			last.Delivery.Note = ""
		}
		if err := mod.saveRun(opCtx, last); err != nil {
			cancel()
			writeStoreError(w, err)
			return
		}
		ev, err := st.AddEvent(opCtx, Event{
			Kind: "task.pushed", SpaceID: task.SpaceID, TaskID: id, RunID: last.ID,
			Payload: map[string]any{"remote": sp.Remote, "sha": sha},
		})
		cancel()
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task, "event": ev})
	case "stop", "pause":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		cur, err := st.GetTask(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if cur.State == StateReview {
			writeJSON(w, http.StatusOK, map[string]any{"task": cur})
			return
		}
		if cur.State != StateRunning && cur.State != StateIntegrating {
			writeError(w, http.StatusConflict, "conflict", fmt.Sprintf("%s: cannot stop", cur.State))
			return
		}
		var task Task
		if mod != nil {
			task, err = mod.stopTask(ctx, id, "stopped by user", false)
		} else {
			if runs, lerr := st.ListRuns(ctx, id); lerr == nil {
				for _, run := range runs {
					switch run.State {
					case RunQueued, RunStarting, RunRunning:
						_, _ = st.TransitionRun(ctx, run.ID, RunReview, "stopped")
					}
				}
			}
			task, err = st.TransitionTask(ctx, id, StateReview)
		}
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task})
	case "start", "cancel", "retry", "reopen":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		cur, err := st.GetTask(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		var to State
		switch action {
		case "start":
			switch cur.State {
			case StateBacklog:
				to = StateQueued
			case StateQueued, StateRunning, StateIntegrating, StateReview:
				writeJSON(w, http.StatusOK, map[string]any{"task": cur})
				return
			default:
				writeError(w, http.StatusConflict, "conflict", fmt.Sprintf("%s: backlog → queued", cur.State))
				return
			}
		case "cancel":
			if isTerminal(cur.State) {
				writeError(w, http.StatusConflict, "conflict", fmt.Sprintf("%s: cannot cancel", cur.State))
				return
			}
			// An integrating task already has the agent's work in hand. Cancel
			// must not discard its branch/worktree; park it in review instead.
			if cur.State == StateIntegrating || taskRunIntegrating(ctx, st, id) {
				var task Task
				if mod != nil {
					task, err = mod.stopTask(ctx, id, "integration interrupted", false)
				} else {
					task, err = st.TransitionTask(ctx, id, StateReview)
				}
				if err != nil {
					writeStoreError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"task": task})
				return
			}
			to = StateCanceled
		case "retry":
			if cur.State != StateBlocked {
				writeError(w, http.StatusConflict, "conflict", fmt.Sprintf("%s: blocked → queued", cur.State))
				return
			}
			to = StateQueued
		case "reopen":
			task, err := st.ReopenTask(ctx, id)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"task": task})
			return
		}
		task, err := st.TransitionTask(ctx, id, to)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if action == "retry" {
			if _, err := st.AddEvent(ctx, Event{Kind: "task.retry", SpaceID: task.SpaceID, TaskID: id, Payload: map[string]any{"auto": false, "attempt": 0, "reason": "manual"}}); err != nil {
				writeStoreError(w, err)
				return
			}
		}
		if action == "cancel" {
			cancelActiveRuns(ctx, st, id)
			if mod != nil {
				mod.cancelTaskRuns(id)
				if done, err := st.GetTask(ctx, id); err == nil {
					mod.cleanupCanceledTask(ctx, done)
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task})
	case "followup", "reject", "request_changes":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		var req struct {
			Text string `json:"text"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		text := strings.TrimSpace(req.Text)
		if text == "" {
			writeError(w, http.StatusBadRequest, "invalid", "text: must not be empty")
			return
		}
		if len([]rune(text)) > 4000 {
			writeError(w, http.StatusBadRequest, "invalid", "text: must be at most 4000 characters")
			return
		}
		if action == "reject" || action == "request_changes" {
			text = "changes requested: " + text
		}
		task, ev, err := st.followUp(ctx, id, text)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task, "event": ev})
	case "move":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		var req struct {
			State  string  `json:"state"`
			Note   string  `json:"note"`
			From   State   `json:"from"`
			Before *string `json:"before_id"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		to := State(strings.TrimSpace(req.State))
		if !validMoveState(to) {
			writeError(w, http.StatusBadRequest, "invalid", "state: must be backlog, queued, review, done or canceled")
			return
		}
		if len([]rune(req.Note)) > 500 {
			writeError(w, http.StatusBadRequest, "invalid", "note: must be at most 500 characters")
			return
		}
		task, err := st.moveTask(ctx, id, to, req.Note, req.From, req.Before)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if to == StateCanceled {
			cancelActiveRuns(ctx, st, id)
			if mod != nil {
				mod.cancelTaskRuns(id)
				if done, err := st.GetTask(ctx, id); err == nil {
					mod.cleanupCanceledTask(ctx, done)
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task})
	default:
		writeError(w, http.StatusNotFound, "not_found", "unknown task action")
	}
}

// deleteTaskHandler removes a task and its related information. Active runs
// are cancelled first; the module then tears down worktrees, branches and
// herdr workspaces according to the recorded runs before the rows go away.
func deleteTaskHandler(st *Store, mod *Module, w http.ResponseWriter, r *http.Request, id string) {
	ctx := r.Context()
	if mod != nil {
		mu := mod.integLock("task:" + id)
		mu.Lock()
		defer mu.Unlock()
	}
	task, err := st.GetTask(ctx, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if mod != nil {
		mod.cancelTaskRuns(id)
	}
	cancelActiveRuns(ctx, st, id)
	if err := cleanupDeletedTaskFiles(ctx, st, mod, task); err != nil {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	if err := st.DeleteTask(ctx, id); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func registerTaskRoutes(mux *http.ServeMux, st *Store, mod *Module) {
	mux.HandleFunc("/tasks", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query()
			limit, _ := strconv.Atoi(q.Get("limit"))
			tasks, next, err := st.ListTasks(ctx, TaskFilter{
				SpaceID: q.Get("space_id"),
				State:   q.Get("state"),
				Cursor:  q.Get("cursor"),
				Limit:   limit,
			})
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if tasks == nil {
				tasks = []Task{}
			}
			if mod != nil {
				mod.annotateTaskChanges(ctx, st, tasks)
			}
			page := TaskPage{Tasks: tasks, Next: next}
			if q.Get("explain") == "1" {
				var snap dispatchSnap
				for _, task := range tasks {
					if task.State != StateQueued {
						continue
					}
					if page.Explain == nil {
						snap, err = buildDispatchSnap(ctx, st)
						if err != nil {
							writeStoreError(w, err)
							return
						}
						page.Explain = make(map[string]TaskExplain)
					}
					page.Explain[task.ID] = snap.explain(task)
				}
			}
			writeJSON(w, http.StatusOK, page)
		case http.MethodPost:
			var req struct {
				SpaceID     string           `json:"space_id"`
				AgentID     string           `json:"agent_id"`
				Title       string           `json:"title"`
				Body        string           `json:"body"`
				Acceptance  string           `json:"acceptance"`
				Priority    int              `json:"priority"`
				Delivery    string           `json:"delivery"`
				Deps        []string         `json:"deps"`
				Attachments []TaskAttachment `json:"attachments"`
				Start       bool             `json:"start"`
			}
			if err := decodeJSON(r, &req); err != nil {
				writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
				return
			}
			created, err := st.CreateTask(ctx, Task{
				SpaceID: req.SpaceID, AgentID: req.AgentID, Title: req.Title, Body: req.Body,
				Acceptance: req.Acceptance, Priority: req.Priority, Delivery: req.Delivery, Deps: req.Deps,
				Attachments: req.Attachments,
			})
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if req.Start {
				if queued, terr := st.TransitionTask(ctx, created.ID, StateQueued); terr == nil {
					created = queued
				}
			}
			writeJSON(w, http.StatusCreated, map[string]any{"task": created})
		default:
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
		}
	})
	mux.HandleFunc("/tasks/", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/tasks"), "/")
		if rest == "" {
			writeError(w, http.StatusNotFound, "not_found", "unknown path")
			return
		}
		parts := strings.Split(rest, "/")
		id := parts[0]
		if len(parts) == 2 {
			taskActionHandler(st, mod, w, r, id, parts[1])
			return
		}
		if len(parts) > 2 {
			writeError(w, http.StatusNotFound, "not_found", "unknown path")
			return
		}
		switch r.Method {
		case http.MethodGet:
			task, err := st.GetTask(ctx, id)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if mod != nil {
				if sp, serr := st.GetSpace(ctx, task.SpaceID); serr == nil {
					task.HasChanges = mod.taskHasFileChanges(ctx, task, sp)
				}
			}
			runs, err := st.ListRuns(ctx, id)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if runs == nil {
				runs = []Run{}
			}
			task.Usage = taskTokenUsage(ctx, runs)
			stored := storedTaskTokenUsage(runs)
			if stored != nil {
				if task.Usage == nil {
					u := stored.coreUsage()
					task.Usage = &u
				} else if task.Usage.CostUSD <= 0 && stored.CostUSD > 0 {
					task.Usage.CostUSD = stored.CostUSD
					task.Usage.CostEstimated = stored.CostEstimated
					task.Usage.CostKnown = true
					task.Usage.CostComplete = stored.CostComplete
				}
			}
			if task.Usage != nil {
				if task.Usage.CostUSD > 0 || task.Usage.CostKnown {
					cost := task.Usage.CostUSD
					task.UsageCostUSD = &cost
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"task": task, "runs": runs})
		case http.MethodPatch:
			var t Task
			if err := decodeJSON(r, &t); err != nil {
				writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
				return
			}
			if t.Revision == 0 {
				writeError(w, http.StatusBadRequest, "invalid", "revision: must be >= 1")
				return
			}
			t.ID = id
			updated, err := st.UpdateTask(ctx, t)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"task": updated})
		case http.MethodDelete:
			deleteTaskHandler(st, mod, w, r, id)
		default:
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
		}
	})
	mux.HandleFunc("/task-events", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		q := r.URL.Query()
		after, _ := strconv.ParseInt(q.Get("after"), 10, 64)
		limit, _ := strconv.Atoi(q.Get("limit"))
		events, last, err := st.ListEvents(r.Context(), EventFilter{
			After: after, TaskID: q.Get("task_id"), SpaceID: q.Get("space_id"), Limit: limit,
		})
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if events == nil {
			events = []Event{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"events": events, "last": last})
	})
}
