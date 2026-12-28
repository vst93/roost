package tasks

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

func taskActionHandler(st *Store, mod *Module, w http.ResponseWriter, r *http.Request, id, action string) {
	ctx := r.Context()
	switch action {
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
		active := false
		for _, run := range runs {
			if run.State == RunQueued || run.State == RunStarting || run.State == RunRunning {
				active = true
				break
			}
		}
		if !active {
			writeError(w, http.StatusConflict, "conflict", "no active run")
			return
		}
		ev, err := st.AddEvent(ctx, Event{
			Kind: "task.steer", SpaceID: task.SpaceID, TaskID: id,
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
			Position int `json:"position"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		task, err := st.ReorderTask(ctx, id, req.Position)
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
	case "approve":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		var req struct {
			CandidateSHA string `json:"candidate_sha"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		req.CandidateSHA = strings.TrimSpace(req.CandidateSHA)
		if req.CandidateSHA == "" {
			writeError(w, http.StatusBadRequest, "invalid", "candidate_sha: must not be empty")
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
		runs, err := st.ListRuns(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if len(runs) == 0 || runs[len(runs)-1].Delivery.CandidateSHA != req.CandidateSHA {
			writeError(w, http.StatusConflict, "conflict", "candidate changed")
			return
		}
		run := runs[len(runs)-1]
		if mod == nil {
			writeError(w, http.StatusNotImplemented, "unsupported", "delivery is not available")
			return
		}
		sp, err := st.GetSpace(ctx, task.SpaceID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if err := mod.completeDelivery(ctx, &run, task, sp); err != nil {
			writeError(w, http.StatusConflict, "conflict", err.Error())
			return
		}
		done, err := st.GetTask(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": done})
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
				if done, err := st.GetTask(ctx, id); err == nil {
					mod.cleanupCanceledTask(ctx, done)
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task})
	case "followup", "reject":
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
		if action == "reject" {
			text = "changes requested: " + text
		}
		task, err := st.GetTask(ctx, id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		from := task.State
		switch from {
		case StateBacklog, StateReview, StateBlocked:
			task, err = st.TransitionTask(ctx, id, StateQueued)
			if err != nil {
				writeStoreError(w, err)
				return
			}
		case StateDone, StateCanceled:
			task, err = st.ReopenTask(ctx, id)
			if err != nil {
				writeStoreError(w, err)
				return
			}
		case StateQueued, StateRunning, StateIntegrating:
			// Already queued or in flight: the comment reaches the next run.
		default:
			writeError(w, http.StatusConflict, "conflict", fmt.Sprintf("%s: cannot follow up", from))
			return
		}
		if from == StateBlocked {
			if _, err := st.AddEvent(ctx, Event{Kind: "task.retry", SpaceID: task.SpaceID, TaskID: id,
				Payload: map[string]any{"auto": false, "attempt": 0, "reason": "followup"}}); err != nil {
				writeStoreError(w, err)
				return
			}
		}
		ev, err := st.AddEvent(ctx, Event{
			Kind: "task.comment", SpaceID: task.SpaceID, TaskID: id,
			Payload: map[string]any{"text": text, "followup": true},
		})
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
			State string `json:"state"`
			Note  string `json:"note"`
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
		task, err := st.MoveTask(ctx, id, to, req.Note)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if to == StateQueued {
			if _, err := st.AddEvent(ctx, Event{Kind: "task.retry", SpaceID: task.SpaceID, TaskID: id,
				Payload: map[string]any{"auto": false, "attempt": 0, "reason": "manual move"}}); err != nil {
				writeStoreError(w, err)
				return
			}
		}
		if to == StateCanceled {
			cancelActiveRuns(ctx, st, id)
			if mod != nil {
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
			writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks, "next": next})
		case http.MethodPost:
			var req struct {
				SpaceID    string   `json:"space_id"`
				AgentID    string   `json:"agent_id"`
				Title      string   `json:"title"`
				Body       string   `json:"body"`
				Acceptance string   `json:"acceptance"`
				Priority   int      `json:"priority"`
				Delivery   string   `json:"delivery"`
				Deps       []string `json:"deps"`
				Start      bool     `json:"start"`
			}
			if err := decodeJSON(r, &req); err != nil {
				writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
				return
			}
			created, err := st.CreateTask(ctx, Task{
				SpaceID: req.SpaceID, AgentID: req.AgentID, Title: req.Title, Body: req.Body,
				Acceptance: req.Acceptance, Priority: req.Priority, Delivery: req.Delivery, Deps: req.Deps,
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
			runs, err := st.ListRuns(ctx, id)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if runs == nil {
				runs = []Run{}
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
