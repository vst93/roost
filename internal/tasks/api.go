package tasks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
)

// Capabilities describes what this server offers to a tasks client.
type Capabilities struct {
	ServerID string `json:"server_id"`
	Hostname string `json:"hostname,omitempty"`
	Protocol int    `json:"protocol"`
	Tasks    struct {
		Supported bool     `json:"supported"`
		Enabled   bool     `json:"enabled"`
		Executors []string `json:"executors"`
	} `json:"tasks"`
}

type apiErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	var body apiErrorBody
	body.Error.Code = code
	body.Error.Message = message
	writeJSON(w, status, body)
}

func writeStoreError(w http.ResponseWriter, err error) {
	var ve ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "invalid", err.Error())
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

// decodeSpaceJSON decodes a Space body and remembers which keys it named,
// so explicit false values survive defaulting during normalization.
func decodeSpaceJSON(r *http.Request, sp *Space) error {
	if r.Body == nil {
		return errors.New("empty body")
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	type alias Space
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*sp = Space(a)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err == nil {
		sp.jsonFields = make(map[string]bool, len(fields))
		for k := range fields {
			sp.jsonFields[k] = true
		}
	}
	return nil
}

func decodeJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return errors.New("empty body")
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return err
	}
	return nil
}

// NewHandler returns the Tasks HTTP API handler. Routes carry no /v1 prefix;
// the relay adds it together with bearer authentication.
func NewHandler(st *Store) http.Handler {
	return newHandler(st, nil)
}

func newHandler(st *Store, mod *Module) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/capabilities", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		id, err := st.ServerID(r.Context())
		if err != nil {
			writeStoreError(w, err)
			return
		}
		var caps Capabilities
		caps.ServerID = id
		if h, err := os.Hostname(); err == nil {
			caps.Hostname = h
		}
		caps.Protocol = 1
		caps.Tasks.Supported = true
		caps.Tasks.Enabled = true
		caps.Tasks.Executors = []string{"herdr-tui"}
		writeJSON(w, http.StatusOK, caps)
	})
	mux.HandleFunc("/task-spaces", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			spaces, err := st.ListSpaces(r.Context())
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if spaces == nil {
				spaces = []Space{}
			}
			writeJSON(w, http.StatusOK, map[string]any{"spaces": spaces})
		case http.MethodPost:
			var sp Space
			if err := decodeSpaceJSON(r, &sp); err != nil {
				writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
				return
			}
			sp.ID = ""
			sp.Revision = 0
			sp.CreatedAt = time.Time{}
			sp.UpdatedAt = time.Time{}
			key := r.Header.Get("Idempotency-Key")
			if key != "" {
				if existingID, ok, err := st.GetMeta(r.Context(), "idem:space:"+key); err != nil {
					writeStoreError(w, err)
					return
				} else if ok {
					if existing, err := st.GetSpace(r.Context(), existingID); err == nil {
						writeJSON(w, http.StatusOK, map[string]any{"space": existing})
						return
					}
				}
			}
			created, err := st.CreateSpace(r.Context(), sp)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if key != "" {
				if err := st.SetMeta(r.Context(), "idem:space:"+key, created.ID); err != nil {
					writeStoreError(w, err)
					return
				}
			}
			writeJSON(w, http.StatusCreated, map[string]any{"space": created})
		default:
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
		}
	})
	mux.HandleFunc("/task-spaces/models", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		writeJSON(w, http.StatusOK, AgentModels(r.URL.Query().Get("agent")))
	})
	mux.HandleFunc("/task-spaces/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		switch r.Method {
		case http.MethodGet:
			sp, err := st.GetSpace(r.Context(), id)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"space": sp})
		case http.MethodPatch:
			var sp Space
			if err := decodeSpaceJSON(r, &sp); err != nil {
				writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
				return
			}
			if sp.Revision == 0 {
				writeError(w, http.StatusBadRequest, "invalid", "revision: must be >= 1")
				return
			}
			sp.ID = id
			updated, err := st.UpdateSpace(r.Context(), sp)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"space": updated})
		case http.MethodDelete:
			if err := st.DeleteSpace(r.Context(), id); err != nil {
				writeStoreError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
		}
	})
	mux.HandleFunc("/task-agents", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			agents, err := st.ListAgents(r.Context())
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if agents == nil {
				agents = []Agent{}
			}
			writeJSON(w, http.StatusOK, map[string]any{"agents": agents})
		case http.MethodPost:
			var a Agent
			if err := decodeJSON(r, &a); err != nil {
				writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
				return
			}
			a.ID = ""
			a.Revision = 0
			a.CreatedAt = time.Time{}
			a.UpdatedAt = time.Time{}
			created, err := st.CreateAgent(r.Context(), a)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{"agent": created})
		default:
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
		}
	})
	mux.HandleFunc("/task-agents/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		switch r.Method {
		case http.MethodGet:
			a, err := st.GetAgent(r.Context(), id)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"agent": a})
		case http.MethodPatch:
			var a Agent
			if err := decodeJSON(r, &a); err != nil {
				writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
				return
			}
			if a.Revision == 0 {
				writeError(w, http.StatusBadRequest, "invalid", "revision: must be >= 1")
				return
			}
			a.ID = id
			updated, err := st.UpdateAgent(r.Context(), a)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"agent": updated})
		case http.MethodDelete:
			if err := st.DeleteAgent(r.Context(), id); err != nil {
				writeStoreError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
		}
	})
	mux.HandleFunc("/task-runtime", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"runtime": mod.runtimeStatus(r.Context())})
	})
	mux.HandleFunc("/task-host", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		switch r.Method {
		case http.MethodGet:
			status, err := st.HostStatus(ctx)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"host": status})
		case http.MethodPatch:
			var req struct {
				Paused *bool `json:"paused"`
			}
			if err := decodeJSON(r, &req); err != nil {
				writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
				return
			}
			hs, err := st.GetHostSettings(ctx)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if req.Paused != nil {
				hs.Paused = *req.Paused
			}
			if err := st.SetHostSettings(ctx, hs); err != nil {
				writeStoreError(w, err)
				return
			}
			status, err := st.HostStatus(ctx)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"host": status})
		default:
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
		}
	})
	mux.HandleFunc("/task-uploads", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		q := r.URL.Query()
		body := http.MaxBytesReader(w, r.Body, TaskUploadMaxBytes+1)
		data, err := io.ReadAll(body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) || len(data) > TaskUploadMaxBytes {
				writeError(w, http.StatusRequestEntityTooLarge, "invalid", fmt.Sprintf("file must be at most %d MB", TaskUploadMaxBytes>>20))
				return
			}
			writeError(w, http.StatusBadRequest, "invalid", "cannot read upload: "+err.Error())
			return
		}
		if len(data) > TaskUploadMaxBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "invalid", fmt.Sprintf("file must be at most %d MB", TaskUploadMaxBytes>>20))
			return
		}
		upload, err := st.CreateTaskUpload(r.Context(), q.Get("name"), data, q.Get("task_id"))
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"upload": upload})
	})
	mux.HandleFunc("/task-uploads/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		switch r.Method {
		case http.MethodGet:
			att, data, err := st.GetTaskUpload(r.Context(), id)
			if err != nil {
				writeStoreError(w, err)
				return
			}
			if att.MIME != "" {
				w.Header().Set("Content-Type", att.MIME)
			} else {
				w.Header().Set("Content-Type", "application/octet-stream")
			}
			w.Header().Set("Content-Disposition", "attachment; filename="+strconv.Quote(att.Name))
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			if err := st.DeleteTaskUpload(r.Context(), id); err != nil {
				writeStoreError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
		}
	})
	mux.HandleFunc("/inbox", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		onlyOpen := r.URL.Query().Get("only_open") == "1" || r.URL.Query().Get("only_open") == "true"
		items, counts, err := st.ListInbox(r.Context(), onlyOpen)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "counts": counts})
	})
	mux.HandleFunc("/inbox/ack", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		if req.ID == "" {
			writeError(w, http.StatusBadRequest, "invalid", "id: must not be empty")
			return
		}
		item, err := st.AckInbox(r.Context(), req.ID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"item": item})
	})
	mux.HandleFunc("/inbox/ack-all", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		acked, err := st.AckAllInbox(r.Context())
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"acked": acked})
	})
	mux.HandleFunc("/task-hygiene", func(w http.ResponseWriter, r *http.Request) {
		hygieneHandler(st, mod, w, r)
	})
	mux.HandleFunc("/task-hygiene/", func(w http.ResponseWriter, r *http.Request) {
		hygieneHandler(st, mod, w, r)
	})
	registerTaskRoutes(mux, st, mod)
	mux.HandleFunc("/tasks/{id}/changes", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		if mod == nil {
			writeError(w, http.StatusNotImplemented, "unsupported", "artifacts are not available")
			return
		}
		ctx := r.Context()
		task, err := st.GetTask(ctx, r.PathValue("id"))
		if err != nil {
			writeStoreError(w, err)
			return
		}
		sp, err := st.GetSpace(ctx, task.SpaceID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		changes, err := mod.taskChanges(ctx, task, sp)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"changes": changes})
	})
	mux.HandleFunc("/tasks/{id}/patch", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		if mod == nil {
			writeError(w, http.StatusNotImplemented, "unsupported", "artifacts are not available")
			return
		}
		path := r.URL.Query().Get("path")
		if path == "" {
			writeError(w, http.StatusBadRequest, "invalid", "path: must not be empty")
			return
		}
		patch, err := mod.taskPatch(r.Context(), r.PathValue("id"), path)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"patch": patch})
	})
	mux.HandleFunc("/git/inspect", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		q := r.URL.Query()
		info, err := InspectRepo(r.Context(), q.Get("dir"), q.Get("branch"))
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, info)
	})
	mux.HandleFunc("/git/init", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		var req struct {
			Dir    string `json:"dir"`
			Branch string `json:"branch"`
			Name   string `json:"name"`
			Email  string `json:"email"`
			Commit bool   `json:"commit"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid", "invalid JSON: "+err.Error())
			return
		}
		res, err := InitRepo(r.Context(), req.Dir, req.Branch, req.Name, req.Email, req.Commit)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("/git/browse", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid", "method not allowed")
			return
		}
		listing, err := ListDirs(r.Context(), r.URL.Query().Get("dir"))
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, listing)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "unknown path")
	})
	return notifyWrites(mux, mod)
}

// notifyWrites wakes the scheduler after a mutating API call so task actions
// and configuration edits take effect without waiting for the poll tick.
func notifyWrites(next http.Handler, mod *Module) http.Handler {
	if mod == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			mod.notify()
		}
	})
}
