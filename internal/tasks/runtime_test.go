package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskRuntimeReportsRuntime(t *testing.T) {
	ctx := context.Background()
	_, sock := newFakeHerdrState(t)
	_, mod, _ := startScheduler(t, sock)

	rec := doJSON(t, mod.Handler(), http.MethodGet, "/task-runtime", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("runtime status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"version"`) {
		t.Fatalf("runtime body has no version field: %s", rec.Body.String())
	}
	var body struct {
		Runtime RuntimeStatus `json:"runtime"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	rt := body.Runtime
	if !rt.HerdrOK || rt.HerdrErr != "" {
		t.Fatalf("herdr = ok:%v err:%q, want ok with no error", rt.HerdrOK, rt.HerdrErr)
	}
	if rt.MaxConc != 2 || !rt.Enabled || rt.HostID == "" {
		t.Fatalf("runtime = %+v, want max_concurrency=2 enabled host_id set", rt)
	}
	if rt.Version == "" {
		t.Fatalf("runtime version is empty")
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/v1")
		mod.Handler().ServeHTTP(w, r2)
	}))
	defer ts.Close()
	got, err := NewClient(ts.URL, nil, "").TaskRuntime(ctx)
	if err != nil {
		t.Fatalf("client TaskRuntime: %v", err)
	}
	if got.HostID != rt.HostID || got.HerdrOK != rt.HerdrOK || got.MaxConc != rt.MaxConc {
		t.Fatalf("client runtime = %+v, want %+v", got, rt)
	}
}

func TestTaskRuntimeHerdrDown(t *testing.T) {
	_, mod, _ := startScheduler(t, filepath.Join(t.TempDir(), "missing.sock"))
	rec := doJSON(t, mod.Handler(), http.MethodGet, "/task-runtime", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("runtime status=%d body=%s, want 200", rec.Code, rec.Body.String())
	}
	var body struct {
		Runtime RuntimeStatus `json:"runtime"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Runtime.HerdrOK || body.Runtime.HerdrErr == "" {
		t.Fatalf("runtime = %+v, want herdr_ok=false with herdr_error", body.Runtime)
	}
}
