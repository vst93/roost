package tasks

import (
	"context"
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
	if version != 2 {
		t.Fatalf("user_version = %d, want 2", version)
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
	if version != 2 {
		t.Fatalf("user_version after reopen = %d, want 1", version)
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
