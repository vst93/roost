package tasks

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func validSpace(t *testing.T) Space {
	t.Helper()
	return Space{
		Name:         "demo",
		BaseDir:      t.TempDir(),
		Agent:        "claude",
		TargetBranch: "main",
		Concurrency:  2,
		Hooks:        Hooks{Verify: "go test ./..."},
	}
}

func TestSpaceCRUD(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sp, err := store.CreateSpace(ctx, validSpace(t))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if sp.ID == "" || sp.Revision != 1 || sp.CreatedAt.IsZero() || sp.UpdatedAt.IsZero() {
		t.Fatalf("unexpected created space: %+v", sp)
	}
	if sp.Executor != "herdr-tui" {
		t.Fatalf("executor = %q, want herdr-tui", sp.Executor)
	}

	got, err := store.GetSpace(ctx, sp.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != "demo" || got.Hooks.Verify != "go test ./..." || !got.CreatedAt.Equal(sp.CreatedAt) {
		t.Fatalf("get mismatch: %+v", got)
	}

	list, err := store.ListSpaces(ctx)
	if err != nil || len(list) != 1 || list[0].ID != sp.ID {
		t.Fatalf("list = %+v, err = %v", list, err)
	}

	upd := sp
	upd.Name = "renamed"
	upd.AutoPush = true
	upd.Revision = 1
	updated, err := store.UpdateSpace(ctx, upd)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Revision != 2 || updated.Name != "renamed" || !updated.AutoPush {
		t.Fatalf("unexpected updated space: %+v", updated)
	}

	stale := sp
	stale.Name = "stale"
	stale.Revision = 1
	if _, err := store.UpdateSpace(ctx, stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update err = %v, want ErrConflict", err)
	}

	// Unfinished tasks block deletion.
	if _, err := store.db.ExecContext(ctx, `INSERT INTO tasks(id, space_id, title, created_at, updated_at)
		VALUES('t1', ?, 'open', '2025-01-01T00:00:00Z', '2025-01-01T00:00:00Z')`, sp.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteSpace(ctx, sp.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete with unfinished task err = %v, want ErrConflict", err)
	}
	if _, err := store.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = 't1'`); err != nil {
		t.Fatal(err)
	}

	if err := store.DeleteSpace(ctx, sp.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := store.GetSpace(ctx, sp.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete err = %v, want ErrNotFound", err)
	}
	if err := store.DeleteSpace(ctx, sp.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing err = %v, want ErrNotFound", err)
	}
}

func TestSpaceValidation(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	missingDir := filepath.Join(t.TempDir(), "nope")
	cases := []struct {
		name        string
		mutate      func(*Space)
		wantErr     bool
		field       string
		concurrency int
	}{
		{name: "empty name", mutate: func(s *Space) { s.Name = "   " }, wantErr: true, field: "name"},
		{name: "relative base dir", mutate: func(s *Space) { s.BaseDir = "relative/path" }, wantErr: true, field: "base_dir"},
		{name: "missing base dir", mutate: func(s *Space) { s.BaseDir = missingDir }, wantErr: true, field: "base_dir"},
		{name: "empty branch", mutate: func(s *Space) { s.TargetBranch = "" }, wantErr: true, field: "target_branch"},
		{name: "dash branch", mutate: func(s *Space) { s.TargetBranch = "-x" }, wantErr: true, field: "target_branch"},
		{name: "bad executor", mutate: func(s *Space) { s.Executor = "other" }, wantErr: true, field: "executor"},
		{name: "empty agent", mutate: func(s *Space) { s.Agent = " " }, wantErr: true, field: "agent"},
		{name: "concurrency 0 defaults 2", mutate: func(s *Space) { s.Concurrency = 0 }, concurrency: 2},
		{name: "concurrency 33", mutate: func(s *Space) { s.Concurrency = 33 }, wantErr: true, field: "concurrency"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sp := validSpace(t)
			tc.mutate(&sp)
			got, err := store.CreateSpace(ctx, sp)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got space %+v", got)
				}
				var ve ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("err = %v, want ValidationError", err)
				}
				if ve.Field != tc.field {
					t.Fatalf("field = %q, want %q", ve.Field, tc.field)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Concurrency != tc.concurrency {
				t.Fatalf("concurrency = %d, want %d", got.Concurrency, tc.concurrency)
			}
		})
	}
}

func TestServerIDStable(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tasks.db")
	s1, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id1, err := s1.ServerID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s1.Close()
	if len(id1) != 32 {
		t.Fatalf("server id length = %d, want 32", len(id1))
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	id2, err := s2.ServerID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Fatalf("server id changed: %q != %q", id1, id2)
	}
}

func TestOpenMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "tasks.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := store.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 4 {
		t.Fatalf("user_version = %d, want 4", version)
	}
	for _, table := range []string{"meta", "task_spaces", "tasks", "runs", "events"} {
		var name string
		err := store.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			t.Fatalf("table %s missing: %v", table, err)
		}
	}
	store.Close()
	store2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store2.Close()
	if err := store2.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 4 {
		t.Fatalf("user_version after reopen = %d, want 4", version)
	}
}

func TestSpaceModelAndArgs(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sp := validSpace(t)
	sp.Model = " group/dsv41 "
	sp.AgentArgs = " --verbose --x 1 "
	created, err := store.CreateSpace(ctx, sp)
	if err != nil {
		t.Fatal(err)
	}
	if created.Model != "group/dsv41" || created.AgentArgs != "--verbose --x 1" {
		t.Fatalf("created = %+v", created)
	}
	got, err := store.GetSpace(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "group/dsv41" || got.AgentArgs != "--verbose --x 1" {
		t.Fatalf("got = %+v", got)
	}
	for _, bad := range []string{"a b", "-x"} {
		sp := validSpace(t)
		sp.Model = bad
		if _, err := store.CreateSpace(ctx, sp); err == nil {
			t.Fatalf("model %q accepted", bad)
		} else {
			var ve ValidationError
			if !errors.As(err, &ve) || ve.Field != "model" {
				t.Fatalf("model %q err = %v", bad, err)
			}
		}
	}
	sp = validSpace(t)
	sp.AgentArgs = strings.Repeat("a", 501)
	if _, err := store.CreateSpace(ctx, sp); err == nil {
		t.Fatal("long agent_args accepted")
	} else {
		var ve ValidationError
		if !errors.As(err, &ve) || ve.Field != "agent_args" {
			t.Fatalf("long agent_args err = %v", err)
		}
	}
}

func TestSpaceAndTaskDeliveryRoundTrip(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sp := validSpace(t)
	sp.Delivery = "manual"
	created, err := store.CreateSpace(ctx, sp)
	if err != nil {
		t.Fatal(err)
	}
	if created.Delivery != "manual" || !created.ManualAccept {
		t.Fatalf("created = %+v, want delivery=manual manual_accept=true", created)
	}
	got, err := store.GetSpace(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Delivery != "manual" {
		t.Fatalf("got delivery = %q, want manual", got.Delivery)
	}

	tk, err := store.CreateTask(ctx, Task{SpaceID: created.ID, Title: "round trip", Delivery: "none"})
	if err != nil {
		t.Fatal(err)
	}
	if tk.Delivery != "none" {
		t.Fatalf("task delivery = %q, want none", tk.Delivery)
	}
	gotTask, err := store.GetTask(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTask.Delivery != "none" {
		t.Fatalf("got task delivery = %q, want none", gotTask.Delivery)
	}
	gotTask.Delivery = "auto"
	updatedTask, err := store.UpdateTask(ctx, gotTask)
	if err != nil {
		t.Fatal(err)
	}
	if updatedTask.Delivery != "auto" {
		t.Fatalf("updated task delivery = %q, want auto", updatedTask.Delivery)
	}

	bad := validSpace(t)
	bad.Delivery = "bogus"
	if _, err := store.CreateSpace(ctx, bad); err == nil {
		t.Fatal("invalid space delivery accepted")
	} else {
		var ve ValidationError
		if !errors.As(err, &ve) || ve.Field != "delivery" {
			t.Fatalf("space delivery err = %v, want ValidationError delivery", err)
		}
	}
	if _, err := store.CreateTask(ctx, Task{SpaceID: created.ID, Title: "bad", Delivery: "bogus"}); err == nil {
		t.Fatal("invalid task delivery accepted")
	} else {
		var ve ValidationError
		if !errors.As(err, &ve) || ve.Field != "delivery" {
			t.Fatalf("task delivery err = %v, want ValidationError delivery", err)
		}
	}

	// A v2 database with manual_accept=1 migrates to delivery=manual.
	oldPath := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", oldPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(schema); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`ALTER TABLE task_spaces ADD COLUMN model TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE task_spaces ADD COLUMN agent_args TEXT NOT NULL DEFAULT ''`,
		`PRAGMA user_version = 2`,
		`INSERT INTO task_spaces(id, name, base_dir, agent, target_branch, manual_accept, created_at, updated_at)
			VALUES('sp_old', 'old', '/tmp', 'codex', 'main', 1, '2025-01-01T00:00:00Z', '2025-01-01T00:00:00Z')`,
	} {
		if _, err := raw.Exec(stmt); err != nil {
			raw.Close()
			t.Fatalf("seed v2: %v", err)
		}
	}
	raw.Close()
	migrated, err := Open(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	oldSpace, err := migrated.GetSpace(ctx, "sp_old")
	if err != nil {
		t.Fatal(err)
	}
	if oldSpace.Delivery != "manual" {
		t.Fatalf("migrated delivery = %q, want manual", oldSpace.Delivery)
	}
}

func TestAgentsCRUD(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	created, err := store.CreateAgent(ctx, Agent{
		Name: "  terse-pi  ", Kind: "pi", Model: " group/dsv41 ",
		Args: " --verbose ", Instructions: "Be terse.",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if created.ID == "" || created.Revision != 1 || created.Name != "terse-pi" ||
		created.Model != "group/dsv41" || created.Args != "--verbose" || created.CreatedAt.IsZero() {
		t.Fatalf("created agent = %+v", created)
	}
	got, err := store.GetAgent(ctx, created.ID)
	if err != nil || got.Name != "terse-pi" || got.Instructions != "Be terse." {
		t.Fatalf("get agent = %+v err=%v", got, err)
	}
	list, err := store.ListAgents(ctx)
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("list agents = %+v err=%v", list, err)
	}

	upd := created
	upd.Instructions = "Be even terser."
	updated, err := store.UpdateAgent(ctx, upd)
	if err != nil {
		t.Fatalf("update agent: %v", err)
	}
	if updated.Revision != 2 || updated.Instructions != "Be even terser." {
		t.Fatalf("updated agent = %+v", updated)
	}
	stale := created
	stale.Name = "stale"
	if _, err := store.UpdateAgent(ctx, stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update err = %v, want ErrConflict", err)
	}

	for _, tc := range []struct {
		name string
		a    Agent
	}{
		{"bad kind", Agent{Name: "x", Kind: "gpt"}},
		{"empty name", Agent{Name: " ", Kind: "pi"}},
		{"bad model", Agent{Name: "x", Kind: "pi", Model: "a b"}},
		{"dash model", Agent{Name: "x", Kind: "pi", Model: "-m"}},
		{"long args", Agent{Name: "x", Kind: "pi", Args: strings.Repeat("a", 501)}},
		{"long instructions", Agent{Name: "x", Kind: "pi", Instructions: strings.Repeat("a", 4001)}},
	} {
		_, err := store.CreateAgent(ctx, tc.a)
		var ve ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("%s: err = %v, want ValidationError", tc.name, err)
		}
	}

	if err := store.DeleteAgent(ctx, created.ID); err != nil {
		t.Fatalf("delete agent: %v", err)
	}
	if _, err := store.GetAgent(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete err = %v, want ErrNotFound", err)
	}
	if err := store.DeleteAgent(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing err = %v, want ErrNotFound", err)
	}
}

func TestAgentRefsClearedOnDelete(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ag, err := store.CreateAgent(ctx, Agent{Name: "helper", Kind: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	sp := validSpace(t)
	sp.AgentID = ag.ID
	created, err := store.CreateSpace(ctx, sp)
	if err != nil {
		t.Fatal(err)
	}
	tk, err := store.CreateTask(ctx, Task{SpaceID: created.ID, AgentID: ag.ID, Title: "with agent"})
	if err != nil {
		t.Fatal(err)
	}
	if tk.AgentID != ag.ID {
		t.Fatalf("task agent id = %q, want %q", tk.AgentID, ag.ID)
	}
	if err := store.DeleteAgent(ctx, ag.ID); err != nil {
		t.Fatalf("delete agent: %v", err)
	}
	gotSpace, err := store.GetSpace(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotSpace.AgentID != "" {
		t.Fatalf("space agent_id after delete = %q, want empty", gotSpace.AgentID)
	}
	gotTask, err := store.GetTask(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTask.AgentID != "" {
		t.Fatalf("task agent_id after delete = %q, want empty", gotTask.AgentID)
	}

	// Validation: unknown agent refs are rejected on create and update.
	bad := validSpace(t)
	bad.AgentID = "ag_missing"
	if _, err := store.CreateSpace(ctx, bad); err == nil {
		t.Fatal("space with unknown agent accepted")
	} else {
		var ve ValidationError
		if !errors.As(err, &ve) || ve.Field != "agent_id" {
			t.Fatalf("space agent err = %v, want ValidationError agent_id", err)
		}
	}
	if _, err := store.CreateTask(ctx, Task{SpaceID: created.ID, AgentID: "ag_missing", Title: "bad"}); err == nil {
		t.Fatal("task with unknown agent accepted")
	} else {
		var ve ValidationError
		if !errors.As(err, &ve) || ve.Field != "agent_id" {
			t.Fatalf("task agent err = %v, want ValidationError agent_id", err)
		}
	}
}
