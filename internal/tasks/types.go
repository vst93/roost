// Package tasks is roost's task data layer: spaces, tasks, runs and events
// kept in SQLite next to the relay that serves them.
package tasks

import (
	"errors"
	"fmt"
	"time"

	"github.com/vst93/roost/internal/core"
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

// Agent is a configured agent: the CLI kind it runs, an optional model and
// extra arguments, and fixed instructions prepended to every prompt.
type Agent struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Kind         string    `json:"kind"` // pi | codex | claude
	Model        string    `json:"model,omitempty"`
	Args         string    `json:"args,omitempty"`
	Instructions string    `json:"instructions,omitempty"`
	Revision     int64     `json:"revision"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Space is a configured place tasks run: a repository checkout and the agent
// that works it. AutoCommit commits the task's changes, HumanReview waits in
// review for manual acceptance (off = auto accept), AutoMerge merges the
// accepted feature branch into the target branch, and AutoPushTarget pushes
// the target branch after a merge has completed.
type Space struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Executor  string `json:"executor"`
	Target    string `json:"target"`
	BaseDir   string `json:"base_dir"`
	Agent     string `json:"agent"`
	AgentID   string `json:"agent_id,omitempty"`
	Model     string `json:"model,omitempty"`
	AgentArgs string `json:"agent_args,omitempty"`
	// Instructions is the workspace-level prompt prepended to every task
	// prompt in this space, ahead of the bot's own instructions.
	Instructions string `json:"instructions,omitempty"`
	// ReplyLanguage is the optional language the bot should answer in, e.g.
	// "中文" or "English". Empty leaves the bot's own default.
	ReplyLanguage  string `json:"reply_language,omitempty"`
	TargetBranch   string `json:"target_branch"`
	Concurrency    int    `json:"concurrency"`
	Remote         string `json:"remote,omitempty"`
	AutoPushTarget bool   `json:"auto_push_target"`
	ManualAccept   bool   `json:"manual_accept"`
	Delivery       string `json:"delivery"`
	Isolation      string `json:"isolation"`
	AutoSchedule   bool   `json:"auto_schedule"`
	AutoCommit     bool   `json:"auto_commit"`
	AutoMerge      bool   `json:"auto_merge"`
	HumanReview    bool   `json:"human_review"`
	AutoRetry      bool   `json:"auto_retry"`
	MaxAutoRetries int    `json:"max_auto_retries"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	// Archived hides the space from the pickers; its tasks and history stay.
	Archived bool  `json:"archived"`
	Hooks    Hooks `json:"hooks"`
	// Running is the number of tasks in this space currently executing. It is
	// read-only: space reads fill it, writes ignore it, and zero is omitted.
	Running   int       `json:"running,omitempty"`
	Revision  int64     `json:"revision"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// jsonFields records which keys a decoded JSON body carried, so explicit
	// false values are not mistaken for "unset" while applying defaults.
	jsonFields map[string]bool
}

func (sp *Space) fieldSet(name string) bool {
	if sp == nil || sp.jsonFields == nil {
		return false
	}
	return sp.jsonFields[name]
}

// DeliveryFor resolves the delivery mode of a task: the task's own delivery
// when set, otherwise the legacy space delivery, otherwise the space flags:
// human_review → manual, anything else → auto. "none" is only explicit.
func DeliveryFor(t Task, sp Space) string {
	if t.Delivery != "" {
		return t.Delivery
	}
	if sp.Delivery != "" {
		return sp.Delivery
	}
	if sp.HumanReview {
		return "manual"
	}
	return "auto"
}

// requiresReview reports whether a finished run must stop in review for a
// person to accept it. A task-level delivery override wins over the space.
func requiresReview(t Task, sp Space) bool {
	if t.Delivery != "" {
		return t.Delivery == "manual"
	}
	return sp.HumanReview
}

// autoMergesFeature reports whether an accepted worktree run is merged into
// the target branch without a manual merge step.
func autoMergesFeature(t Task, sp Space) bool {
	if t.Delivery != "" {
		return t.Delivery == "auto"
	}
	return sp.AutoMerge
}

// noFileChangesNote and AutoAcceptFailedNoChangesNote are delivery notes for
// runs that changed no files. AutoAcceptFailedNoChangesNote marks a failed
// auto accept that fell back to waiting for manual review.
const (
	noFileChangesNote             = "no file changes"
	AutoAcceptFailedNoChangesNote = "auto accept failed: no file changes"
)

func validDelivery(v string) bool {
	return v == "auto" || v == "manual" || v == "none"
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

// TaskAttachment is a file uploaded for a task. ID is the upload id the
// client received from POST /v1/task-uploads; Path is where the task service
// stored the bytes for the agent to read.
type TaskAttachment struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	MIME string `json:"mime,omitempty"`
	Size int64  `json:"size,omitempty"`
	Path string `json:"path,omitempty"`
}

// Task is one unit of work inside a space.
type Task struct {
	ID          string           `json:"id"`
	SpaceID     string           `json:"space_id"`
	AgentID     string           `json:"agent_id,omitempty"`
	Title       string           `json:"title"`
	Body        string           `json:"body"`
	Acceptance  string           `json:"acceptance"`
	Priority    int              `json:"priority"`
	Number      int              `json:"number"`
	Position    int              `json:"position"`
	StageRank   int              `json:"stage_rank,omitempty"` // Visual order outside the execution queue.
	Delivery    string           `json:"delivery,omitempty"`
	State       State            `json:"state"`
	Deps        []string         `json:"deps"`
	Attachments []TaskAttachment `json:"attachments"`
	Start       bool             `json:"start,omitempty"`
	// HasChanges reports whether the latest run changed files relative to its
	// base. It is read-only: task reads fill it when git artifacts are
	// available, writes ignore it, and zero is omitted.
	HasChanges bool `json:"has_changes,omitempty"`
	// Usage is the task's cumulative token accounting across its distinct
	// agent sessions, filled by task detail reads. Its cost fields carry the
	// amount the agents reported or their own model catalogs configured.
	Usage *core.TokenUsage `json:"usage,omitempty"`
	// UsageCostUSD is kept for older clients: the same reported or estimated
	// cost Usage.CostUSD carries, when known. Read-only.
	UsageCostUSD *float64  `json:"usage_cost_usd,omitempty"`
	Revision     int64     `json:"revision"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// TokenUsage is a run's cumulative token accounting snapshot, split into the
// buckets providers bill. Input excludes cache reads and writes; Output
// includes Reasoning, so total() counts every token once. CostUSD is the
// amount the agent reported or its own model catalog configured, with
// CostKnown/CostComplete saying whether that figure covers the whole snapshot.
type TokenUsage struct {
	Input         int64   `json:"input,omitempty"`
	Output        int64   `json:"output,omitempty"`
	CacheRead     int64   `json:"cache_read,omitempty"`
	CacheWrite    int64   `json:"cache_write,omitempty"`
	Reasoning     int64   `json:"reasoning,omitempty"`
	CostUSD       float64 `json:"cost_usd,omitempty"`
	CostEstimated bool    `json:"cost_estimated,omitempty"`
	CostKnown     bool    `json:"cost_known,omitempty"`
	CostComplete  bool    `json:"cost_complete,omitempty"`
}

func (u TokenUsage) total() int64 {
	return u.Input + u.Output + u.CacheRead + u.CacheWrite
}

func (u TokenUsage) empty() bool {
	return u.total() <= 0 && u.Reasoning <= 0 && u.CostUSD <= 0 && !u.CostKnown
}

func (u TokenUsage) coreUsage() core.TokenUsage {
	known := u.CostKnown || u.CostUSD > 0
	complete := u.CostComplete
	if !u.CostKnown && u.CostUSD > 0 {
		complete = true
	}
	return core.TokenUsage{
		Input: u.Input, Output: u.Output,
		CacheRead: u.CacheRead, CacheWrite: u.CacheWrite,
		Reasoning: u.Reasoning,
		CostUSD:   u.CostUSD, CostEstimated: u.CostEstimated,
		CostKnown: known, CostComplete: known && complete,
	}
}

func (u *TokenUsage) add(v TokenUsage) {
	hadTokens := u.total() > 0 || u.Reasoning > 0
	hadKnown := u.CostKnown
	hadComplete := u.CostComplete
	vKnown := v.CostKnown || v.CostUSD > 0
	vComplete := v.CostComplete
	if !v.CostKnown && v.CostUSD > 0 {
		vComplete = true
	}
	hasTokens := v.total() > 0 || v.Reasoning > 0
	u.Input += v.Input
	u.Output += v.Output
	u.CacheRead += v.CacheRead
	u.CacheWrite += v.CacheWrite
	u.Reasoning += v.Reasoning
	u.CostUSD += v.CostUSD
	switch {
	case vKnown && !hadKnown:
		u.CostComplete = vComplete && !hadTokens
	case vKnown && hadKnown:
		u.CostComplete = hadComplete && vComplete
	case !vKnown && hadTokens && hasTokens:
		u.CostComplete = false
	}
	if vKnown {
		u.CostKnown = true
	}
	if v.CostEstimated {
		u.CostEstimated = true
	}
}

// fromCore converts a core usage reading into the persisted snapshot.
func (u TokenUsage) fromCore(c core.TokenUsage) TokenUsage {
	known := c.CostKnown || c.CostUSD > 0
	complete := c.CostComplete
	if !c.CostKnown && c.CostUSD > 0 {
		complete = true
	}
	return TokenUsage{
		Input: c.Input, Output: c.Output, CacheRead: c.CacheRead, CacheWrite: c.CacheWrite,
		Reasoning: c.Reasoning, CostUSD: c.CostUSD, CostEstimated: c.CostEstimated,
		CostKnown: known, CostComplete: known && complete,
	}
}

// RunState is where a dispatched run sits in its lifecycle.
type RunState string

const (
	RunQueued      RunState = "queued"
	RunStarting    RunState = "starting"
	RunRunning     RunState = "running"
	RunReview      RunState = "review"
	RunDone        RunState = "done"
	RunFailed      RunState = "failed"
	RunCanceled    RunState = "canceled"
	RunInterrupted RunState = "interrupted"
)

// SessionRef points at the agent session a run used.
type SessionRef struct {
	Source  string `json:"source"`
	PaneID  string `json:"pane_id"`
	Agent   string `json:"agent"`
	Session string `json:"session"`
	Busy    bool   `json:"busy,omitempty"`
}

// Workspace describes where a run worked: directly in the project directory
// (kind direct) or in an isolated git worktree (kind worktree).
type Workspace struct {
	Path        string `json:"path"`
	Branch      string `json:"branch"`
	BaseSHA     string `json:"base_sha"`
	WorkspaceID string `json:"workspace_id"`
	Kind        string `json:"kind,omitempty"`
}

// Delivery records what a run produced and whether it was integrated.
type Delivery struct {
	TargetBranch string `json:"target_branch,omitempty"`
	TargetSHA    string `json:"target_sha"`
	SourceSHA    string `json:"source_sha"`
	CandidateSHA string `json:"candidate_sha"`
	FinalSHA     string `json:"final_sha"`
	Integration  string `json:"integration,omitempty"`
	Verified     bool   `json:"verified"`
	BranchPushed bool   `json:"branch_pushed,omitempty"`
	Pushed       bool   `json:"pushed"`
	Note         string `json:"note"`
}

// Run is one dispatch of a task to an executor.
type Run struct {
	ID        string     `json:"id"`
	TaskID    string     `json:"task_id"`
	Seq       int        `json:"seq"`
	State     RunState   `json:"state"`
	Phase     string     `json:"phase"`
	Session   SessionRef `json:"session"`
	Workspace Workspace  `json:"workspace"`
	Delivery  Delivery   `json:"delivery"`
	// Usage is the cumulative token accounting of the agent session this run
	// used at its last observation; storedTaskTokenUsage combines runs so a
	// reused session is counted once.
	Usage     *TokenUsage `json:"usage,omitempty"`
	Error     string      `json:"error"`
	CreatedAt time.Time   `json:"created_at"`
	UpdatedAt time.Time   `json:"updated_at"`
}

// Event is one entry of the append-only task event log.
type Event struct {
	Seq     int64     `json:"seq"`
	TS      time.Time `json:"ts"`
	Kind    string    `json:"kind"`
	SpaceID string    `json:"space_id"`
	TaskID  string    `json:"task_id"`
	RunID   string    `json:"run_id"`
	Payload any       `json:"payload"`
}

// TaskExplain reports why a task is or is not dispatchable right now.
type TaskExplain struct {
	State         State    `json:"state"`
	BlockedReason string   `json:"blocked_reason"`
	DepsBlocking  []string `json:"deps_blocking"`
	Position      int      `json:"position"`
}

// TaskFilter narrows ListTasks.
type TaskFilter struct {
	SpaceID string
	State   string
	Cursor  string
	Limit   int
}

// EventFilter narrows ListEvents.
type EventFilter struct {
	After   int64
	TaskID  string
	SpaceID string
	Limit   int
}
