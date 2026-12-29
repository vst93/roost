package tasks

import (
	"context"
	"errors"
	"io"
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

	task, err := c.CreateTask(ctx, Task{SpaceID: created.ID, Title: "client task"})
	if err != nil || task.ID == "" || task.State != StateBacklog {
		t.Fatalf("create task = %+v, err = %v", task, err)
	}
	tasks, next, err := c.ListTasks(ctx, TaskFilter{SpaceID: created.ID, Limit: 10})
	if err != nil || len(tasks) != 1 || tasks[0].ID != task.ID || next != "" {
		t.Fatalf("list tasks = %+v next=%q err=%v", tasks, next, err)
	}
	task.Title = "client task renamed"
	updatedTask, err := c.UpdateTask(ctx, task)
	if err != nil || updatedTask.Revision != 2 || updatedTask.Title != "client task renamed" {
		t.Fatalf("update task = %+v, err = %v", updatedTask, err)
	}
	gotTask, _, err := c.TaskAction(ctx, task.ID, "start", "")
	if err != nil || gotTask.State != StateQueued {
		t.Fatalf("start task = %+v, err = %v", gotTask, err)
	}
	_, commentEv, err := c.TaskAction(ctx, task.ID, "comment", "hi")
	if err != nil || commentEv == nil || commentEv.Kind != "task.comment" {
		t.Fatalf("comment event = %+v, err = %v", commentEv, err)
	}
	_, runs, err := c.GetTask(ctx, task.ID)
	if err != nil || len(runs) != 0 {
		t.Fatalf("get task runs = %d, err = %v", len(runs), err)
	}
	events, last, err := c.ListEvents(ctx, EventFilter{TaskID: task.ID})
	if err != nil || len(events) < 2 || last != events[len(events)-1].Seq {
		t.Fatalf("events = %d last=%d err=%v", len(events), last, err)
	}

	if _, _, err := c.TaskAction(ctx, task.ID, "cancel", ""); err != nil {
		t.Fatalf("cancel task: %v", err)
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

func TestClientLatestCandidateAction(t *testing.T) {
	const runs = `{"runs":[{"delivery":{"candidate_sha":"old"}},{"delivery":{"candidate_sha":"latest"}}]}`
	for _, tc := range []struct {
		name, action, detail, want string
		call                       func(*Client, context.Context, string) (Task, error)
	}{
		{"accept", "accept", runs, "latest", (*Client).AcceptTask},
		{"merge", "merge", runs, "latest", (*Client).MergeTask},
		{"no changes", "accept", `{"runs":[{"delivery":{"candidate_sha":"old"}},{}]}`, "", (*Client).AcceptTask},
		{"no runs", "accept", `{"runs":[]}`, "", (*Client).AcceptTask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/tasks/t1":
					io.WriteString(w, tc.detail)
				case "GET /v1/tasks/missing":
					http.NotFound(w, r)
				case "POST /v1/tasks/t1/" + tc.action:
					if b, _ := io.ReadAll(r.Body); string(b) != `{"candidate_sha":"`+tc.want+`"}` {
						t.Errorf("%s body = %s, want candidate_sha %q", tc.action, b, tc.want)
					}
					io.WriteString(w, `{"task":{"id":"t1"}}`)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			c := NewClient(srv.URL, nil, "")
			if got, err := tc.call(c, t.Context(), "t1"); err != nil || got.ID != "t1" {
				t.Fatalf("%s = %+v, err = %v", tc.action, got, err)
			}
			if _, err := tc.call(c, t.Context(), "missing"); err == nil {
				t.Fatal("expected GetTask error")
			}
		})
	}
}
