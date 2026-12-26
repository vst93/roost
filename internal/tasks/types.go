// Package tasks is roost's task data layer: spaces, tasks, runs and events
// kept in SQLite next to the relay that serves them.
package tasks

import (
	"errors"
	"fmt"
	"time"
)

// State is where a task sits in its lifecycle.
type State string

const (
	StateBacklog     State = "backlog"
	StateQueued      State = "queued"
	StateRunning     State = "running"
	StateReview      State = "review"
	StateIntegrating State = "integrating"
	StateDone        State = "done"
	StateBlocked     State = "blocked"
	StateCanceled    State = "canceled"
)

// Hooks are the commands a task space runs around a task.
type Hooks struct {
	Setup   string `json:"setup,omitempty"`
	Verify  string `json:"verify,omitempty"`
	Cleanup string `json:"cleanup,omitempty"`
}

// Space is a configured place tasks run: a repository checkout and the agent
// that works it.
type Space struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Executor     string    `json:"executor"`
	Target       string    `json:"target"`
	BaseDir      string    `json:"base_dir"`
	Agent        string    `json:"agent"`
	TargetBranch string    `json:"target_branch"`
	Concurrency  int       `json:"concurrency"`
	Remote       string    `json:"remote,omitempty"`
	AutoPush     bool      `json:"auto_push"`
	ManualAccept bool      `json:"manual_accept"`
	Hooks        Hooks     `json:"hooks"`
	Revision     int64     `json:"revision"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("tasks: not found")

// ErrConflict is returned on a stale revision or an unsafe delete.
var ErrConflict = errors.New("tasks: revision conflict")

// ValidationError names a field that failed validation and why.
type ValidationError struct {
	Field   string
	Problem string
}

func (e ValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Problem)
}
