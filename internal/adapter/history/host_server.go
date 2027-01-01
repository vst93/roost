package history

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// HostHandlerConfig describes which local histories a relay host exposes.
// Kinds is called per request so enabling or disabling a tool in settings
// takes effect without rebuilding the relay server.
type HostHandlerConfig struct {
	Kinds func() []Kind
	// Roots overrides an agent's default store directory. It exists for tests
	// and for a host that keeps history in a non-standard place.
	Roots map[Kind]string
	// RootFor is the dynamic counterpart of Roots for a host whose configured
	// local history folders can change while the relay runs.
	RootFor func(Kind) string
}

type hostHandler struct {
	cfg      HostHandlerConfig
	mu       sync.Mutex
	adapters map[string]*Adapter
}

// NewHostHandler serves a host's saved history over the relay's authenticated
// /v1/history endpoints. A remote client lists and reads one host's archive
// without mounting its filesystem or assuming a shell on it.
func NewHostHandler(cfg HostHandlerConfig) http.Handler {
	return &hostHandler{cfg: cfg, adapters: map[string]*Adapter{}}
}

func (h *hostHandler) kinds() []Kind {
	if h.cfg.Kinds != nil {
		return h.cfg.Kinds()
	}
	agents := Agents()
	out := make([]Kind, 0, len(agents))
	for _, a := range agents {
		out = append(out, a.Kind)
	}
	return out
}

func (h *hostHandler) root(kind Kind) string {
	if h.cfg.Roots != nil {
		if root := h.cfg.Roots[kind]; root != "" {
			return root
		}
	}
	if h.cfg.RootFor != nil {
		return h.cfg.RootFor(kind)
	}
	return ""
}

func (h *hostHandler) adapter(kind Kind) *Adapter {
	root := h.root(kind)
	key := strconv.Itoa(int(kind)) + "|" + root
	h.mu.Lock()
	defer h.mu.Unlock()
	if a := h.adapters[key]; a != nil {
		return a
	}
	a := New(Config{Kind: kind, Root: root, SourceID: core.SourceID("history-host-" + AgentLabel(kind))})
	h.adapters[key] = a
	return a
}

func (h *hostHandler) pathAllowed(kind Kind, path string) bool {
	path = filepath.Clean(path)
	d := driverFor(kind)
	if d == nil || d.file == nil || !d.file(path) {
		return false
	}
	roots := d.roots()
	if root := h.root(kind); root != "" {
		roots = []string{root}
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		root = filepath.Clean(root)
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (h *hostHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/v1/history/") {
	case "list":
		h.list(w, r)
	case "transcript":
		h.transcript(w, r)
	case "saved":
		h.saved(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h *hostHandler) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		all []core.Session
	)
	// Read the kinds concurrently: one slow store must not add its latency to
	// every other kind, or a remote client's list times out with nothing.
	for _, kind := range h.kinds() {
		wg.Add(1)
		go func(kind Kind) {
			defer wg.Done()
			sessions, err := h.adapter(kind).List(ctx)
			if err != nil {
				return
			}
			for i := range sessions {
				sessions[i].ReadOnly = true
			}
			mu.Lock()
			all = append(all, sessions...)
			mu.Unlock()
		}(kind)
	}
	wg.Wait()
	if ctx.Err() != nil {
		http.Error(w, "request canceled", http.StatusRequestTimeout)
		return
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Updated.After(all[j].Updated) })
	total := len(all)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"sessions": all, "total": total})
}

func (h *hostHandler) transcript(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind, ok := AgentKind(q.Get("agent"))
	id := q.Get("id")
	if !ok || id == "" || !filepath.IsAbs(id) {
		http.Error(w, "missing agent or absolute session id", http.StatusBadRequest)
		return
	}
	if !h.pathAllowed(kind, id) {
		http.Error(w, "session is outside this host's history", http.StatusForbidden)
		return
	}
	ad := h.adapter(kind)
	ctx := r.Context()
	var page adapter.TranscriptPage
	var err error
	if q.Get("all") == "1" {
		events, e := ad.Transcript(ctx, id, 0)
		err = e
		page = adapter.TranscriptPage{Events: events}
	} else {
		before := q.Get("before")
		limit := 0
		if raw := q.Get("limit"); raw != "" {
			limit, _ = strconv.Atoi(raw)
		}
		page, err = ad.TranscriptPage(ctx, id, before, limit)
	}
	if err != nil {
		writeHistoryError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(page)
}

func (h *hostHandler) saved(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind, ok := AgentKind(q.Get("agent"))
	id := q.Get("id")
	if !ok || id == "" || !filepath.IsAbs(id) {
		http.Error(w, "missing agent or absolute session id", http.StatusBadRequest)
		return
	}
	if !h.pathAllowed(kind, id) {
		http.Error(w, "session is outside this host's history", http.StatusForbidden)
		return
	}
	saved, err := h.adapter(kind).SavedSession(r.Context(), id)
	if err != nil {
		writeHistoryError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(saved)
}

func writeHistoryError(w http.ResponseWriter, err error) {
	var noSession *adapter.NoSession
	if errors.As(err, &noSession) || errors.Is(err, os.ErrNotExist) {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	msg := err.Error()
	if len(msg) > 512 {
		msg = msg[:512]
	}
	http.Error(w, msg, http.StatusBadGateway)
}
