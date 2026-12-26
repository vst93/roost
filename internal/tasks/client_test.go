package tasks

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestClientSpaces(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const token = "tok"
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if len(r.URL.Path) < 4 || r.URL.Path[:3] != "/v1" {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = r.URL.Path[3:]
		NewHandler(st).ServeHTTP(w, r2)
	})
	ts := httptest.NewServer(api)
	defer ts.Close()

	ctx := context.Background()
	c := NewClient(ts.URL+"/", nil, token)

	caps, err := c.Capabilities(ctx)
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	if caps.Protocol != 1 || !caps.Tasks.Supported {
		t.Fatalf("capabilities = %+v", caps)
	}

	space := validSpace(t)
	created, err := c.CreateSpace(ctx, space)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID == "" || created.Revision != 1 {
		t.Fatalf("created = %+v", created)
	}

	got, err := c.GetSpace(ctx, created.ID)
	if err != nil || got.ID != created.ID || got.Name != "demo" {
		t.Fatalf("get = %+v, err = %v", got, err)
	}

	list, err := c.ListSpaces(ctx)
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("list = %+v, err = %v", list, err)
	}

	got.Concurrency = 3
	updated, err := c.UpdateSpace(ctx, got)
	if err != nil || updated.Concurrency != 3 || updated.Revision != 2 {
		t.Fatalf("update = %+v, err = %v", updated, err)
	}

	if err := c.DeleteSpace(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	_, err = c.GetSpace(ctx, "sp_missing")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound || apiErr.Code != "not_found" {
		t.Fatalf("missing get err = %#v", err)
	}
	if apiErr.Error() != "not_found: "+apiErr.Message {
		t.Fatalf("APIError.Error() = %q", apiErr.Error())
	}

	unauth := NewClient(ts.URL, nil, "wrong")
	if _, err := unauth.ListSpaces(ctx); !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnauthorized {
		t.Fatalf("unauthorized err = %#v", err)
	}
}
