package tasks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Client is the HTTP client for the Tasks API. CLI and desktop UI share it.
type Client struct {
	baseURL string
	hc      *http.Client
	token   string
}

// NewClient builds a Tasks API client. hc nil uses http.DefaultClient; the
// base URL is the relay root (with or without a trailing slash).
func NewClient(baseURL string, hc *http.Client, token string) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), hc: hc, token: token}
}

// APIError is a non-2xx response from the Tasks API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("tasks: encode request: %w", err)
		}
		rdr = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return fmt.Errorf("tasks: build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("tasks: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &APIError{Status: resp.StatusCode, Code: fmt.Sprintf("http_%d", resp.StatusCode), Message: http.StatusText(resp.StatusCode)}
		var parsed apiErrorBody
		if json.Unmarshal(data, &parsed) == nil && parsed.Error.Code != "" {
			apiErr.Code = parsed.Error.Code
			apiErr.Message = parsed.Error.Message
		}
		return apiErr
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("tasks: decode response: %w", err)
		}
	}
	return nil
}

// Capabilities reads GET /v1/capabilities.
func (c *Client) Capabilities(ctx context.Context) (Capabilities, error) {
	var caps Capabilities
	if err := c.do(ctx, http.MethodGet, "/v1/capabilities", nil, &caps); err != nil {
		return Capabilities{}, err
	}
	return caps, nil
}

// ListSpaces reads GET /v1/task-spaces.
func (c *Client) ListSpaces(ctx context.Context) ([]Space, error) {
	var body struct {
		Spaces []Space `json:"spaces"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/task-spaces", nil, &body); err != nil {
		return nil, err
	}
	if body.Spaces == nil {
		body.Spaces = []Space{}
	}
	return body.Spaces, nil
}

// CreateSpace posts a new space to POST /v1/task-spaces.
func (c *Client) CreateSpace(ctx context.Context, sp Space) (Space, error) {
	var body struct {
		Space Space `json:"space"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/task-spaces", sp, &body); err != nil {
		return Space{}, err
	}
	return body.Space, nil
}

// GetSpace reads GET /v1/task-spaces/{id}.
func (c *Client) GetSpace(ctx context.Context, id string) (Space, error) {
	var body struct {
		Space Space `json:"space"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/task-spaces/"+url.PathEscape(id), nil, &body); err != nil {
		return Space{}, err
	}
	return body.Space, nil
}

// UpdateSpace patches a space with PATCH /v1/task-spaces/{id}.
func (c *Client) UpdateSpace(ctx context.Context, sp Space) (Space, error) {
	var body struct {
		Space Space `json:"space"`
	}
	if err := c.do(ctx, http.MethodPatch, "/v1/task-spaces/"+url.PathEscape(sp.ID), sp, &body); err != nil {
		return Space{}, err
	}
	return body.Space, nil
}

// AgentModels reads GET /v1/task-spaces/models?agent=.
func (c *Client) AgentModels(ctx context.Context, agent string) (AgentModelCatalog, error) {
	q := url.Values{}
	q.Set("agent", agent)
	var cat AgentModelCatalog
	if err := c.do(ctx, http.MethodGet, "/v1/task-spaces/models?"+q.Encode(), nil, &cat); err != nil {
		return AgentModelCatalog{}, err
	}
	if cat.Models == nil {
		cat.Models = []string{}
	}
	return cat, nil
}

// DeleteSpace deletes DELETE /v1/task-spaces/{id}.
func (c *Client) DeleteSpace(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/task-spaces/"+url.PathEscape(id), nil, nil)
}

// ListAgents reads GET /v1/task-agents.
func (c *Client) ListAgents(ctx context.Context) ([]Agent, error) {
	var body struct {
		Agents []Agent `json:"agents"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/task-agents", nil, &body); err != nil {
		return nil, err
	}
	if body.Agents == nil {
		body.Agents = []Agent{}
	}
	return body.Agents, nil
}

// CreateAgent posts a new agent to POST /v1/task-agents.
func (c *Client) CreateAgent(ctx context.Context, a Agent) (Agent, error) {
	var body struct {
		Agent Agent `json:"agent"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/task-agents", a, &body); err != nil {
		return Agent{}, err
	}
	return body.Agent, nil
}

// UpdateAgent patches an agent with PATCH /v1/task-agents/{id}.
func (c *Client) UpdateAgent(ctx context.Context, a Agent) (Agent, error) {
	var body struct {
		Agent Agent `json:"agent"`
	}
	if err := c.do(ctx, http.MethodPatch, "/v1/task-agents/"+url.PathEscape(a.ID), a, &body); err != nil {
		return Agent{}, err
	}
	return body.Agent, nil
}

// DeleteAgent deletes DELETE /v1/task-agents/{id}.
func (c *Client) DeleteAgent(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/task-agents/"+url.PathEscape(id), nil, nil)
}

// CreateTask posts a new task to POST /v1/tasks.
func (c *Client) CreateTask(ctx context.Context, t Task) (Task, error) {
	var body struct {
		Task Task `json:"task"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/tasks", t, &body); err != nil {
		return Task{}, err
	}
	return body.Task, nil
}

// ListTasks reads GET /v1/tasks and returns the page plus the next cursor.
func (c *Client) ListTasks(ctx context.Context, f TaskFilter) ([]Task, string, error) {
	page, err := c.ListTaskPage(ctx, f, false)
	return page.Tasks, page.Next, err
}

type TaskPage struct {
	Tasks   []Task                 `json:"tasks"`
	Next    string                 `json:"next"`
	Explain map[string]TaskExplain `json:"explain,omitempty"`
}

// ListTaskPage optionally includes queue explanations. Older relays omit them.
func (c *Client) ListTaskPage(ctx context.Context, f TaskFilter, explain bool) (TaskPage, error) {
	q := url.Values{}
	if explain {
		q.Set("explain", "1")
	}
	if f.SpaceID != "" {
		q.Set("space_id", f.SpaceID)
	}
	if f.State != "" {
		q.Set("state", f.State)
	}
	if f.Cursor != "" {
		q.Set("cursor", f.Cursor)
	}
	if f.Limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", f.Limit))
	}
	path := "/v1/tasks"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var body TaskPage
	if err := c.do(ctx, http.MethodGet, path, nil, &body); err != nil {
		return TaskPage{}, err
	}
	if body.Tasks == nil {
		body.Tasks = []Task{}
	}
	return body, nil
}

// GetTask reads GET /v1/tasks/{id} together with its runs.
func (c *Client) GetTask(ctx context.Context, id string) (Task, []Run, error) {
	var body struct {
		Task Task  `json:"task"`
		Runs []Run `json:"runs"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id), nil, &body); err != nil {
		return Task{}, nil, err
	}
	if body.Runs == nil {
		body.Runs = []Run{}
	}
	return body.Task, body.Runs, nil
}

// UpdateTask patches a task with PATCH /v1/tasks/{id}.
func (c *Client) UpdateTask(ctx context.Context, t Task) (Task, error) {
	var body struct {
		Task Task `json:"task"`
	}
	if err := c.do(ctx, http.MethodPatch, "/v1/tasks/"+url.PathEscape(t.ID), t, &body); err != nil {
		return Task{}, err
	}
	return body.Task, nil
}

// DeleteTask deletes DELETE /v1/tasks/{id}.
func (c *Client) DeleteTask(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/tasks/"+url.PathEscape(id), nil, nil)
}

// TaskAction posts an action to /v1/tasks/{id}/{action}. comment and steer
// return the created event; the other actions return the updated task.
// For approve, accept and merge, text is the reviewed candidate SHA.
func (c *Client) TaskAction(ctx context.Context, id, action, text string) (Task, *Event, error) {
	path := "/v1/tasks/" + url.PathEscape(id) + "/" + url.PathEscape(action)
	var payload any
	switch action {
	case "comment", "steer", "followup", "reject", "request_changes":
		payload = map[string]string{"text": text}
	case "move":
		payload = map[string]string{"state": text}
	case "approve", "accept", "merge":
		payload = map[string]string{"candidate_sha": text}
	default:
		payload = map[string]any{}
	}
	var body struct {
		Task  Task   `json:"task"`
		Event *Event `json:"event"`
	}
	if err := c.do(ctx, http.MethodPost, path, payload, &body); err != nil {
		return Task{}, nil, err
	}
	return body.Task, body.Event, nil
}

// PlaceTask moves or reorders a task relative to a sibling. Empty before
// means the end of the stage. Older servers only understand queue indices.
func (c *Client) PlaceTask(ctx context.Context, id string, from, to State, before string, position int) (Task, error) {
	action := "reorder"
	payload := map[string]any{"state": to, "before_id": before}
	if from == to && from == StateQueued {
		payload["position"] = position
	}
	if from != to {
		action = "move"
		payload["from"] = from
	}
	var body struct {
		Task Task `json:"task"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/"+action, payload, &body)
	return body.Task, err
}

// ReorderTask posts POST /v1/tasks/{id}/reorder with the target 0-based queue
// position.
func (c *Client) ReorderTask(ctx context.Context, id string, position int) (Task, error) {
	var body struct {
		Task Task `json:"task"`
	}
	payload := map[string]any{"position": position}
	if err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/reorder", payload, &body); err != nil {
		return Task{}, err
	}
	return body.Task, nil
}

// RunTaskNow posts POST /v1/tasks/{id}/run_now: put the task at the front of
// its space's queue (and enqueue it when it is backlog).
func (c *Client) RunTaskNow(ctx context.Context, id string) (Task, error) {
	var body struct {
		Task Task `json:"task"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/run_now", map[string]any{}, &body); err != nil {
		return Task{}, err
	}
	return body.Task, nil
}

// ExplainTask reads GET /v1/tasks/{id}/explain.
func (c *Client) ExplainTask(ctx context.Context, id string) (TaskExplain, error) {
	var body struct {
		Explain TaskExplain `json:"explain"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id)+"/explain", nil, &body); err != nil {
		return TaskExplain{}, err
	}
	if body.Explain.DepsBlocking == nil {
		body.Explain.DepsBlocking = []string{}
	}
	return body.Explain, nil
}

// ListEvents reads GET /v1/task-events.
func (c *Client) ListEvents(ctx context.Context, f EventFilter) ([]Event, int64, error) {
	q := url.Values{}
	if f.After > 0 {
		q.Set("after", fmt.Sprintf("%d", f.After))
	}
	if f.TaskID != "" {
		q.Set("task_id", f.TaskID)
	}
	if f.SpaceID != "" {
		q.Set("space_id", f.SpaceID)
	}
	if f.Limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", f.Limit))
	}
	path := "/v1/task-events"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var body struct {
		Events []Event `json:"events"`
		Last   int64   `json:"last"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &body); err != nil {
		return nil, 0, err
	}
	if body.Events == nil {
		body.Events = []Event{}
	}
	return body.Events, body.Last, nil
}

// ApproveTask approves a task in review, binding the approval to the exact
// candidate commit the user saw: POST /v1/tasks/{id}/approve.
func (c *Client) ApproveTask(ctx context.Context, id, candidateSHA string) (Task, error) {
	t, _, err := c.TaskAction(ctx, id, "approve", candidateSHA)
	return t, err
}

// Callers without a detail view bind the action to the latest run, even
// when that run has no changes and an older one had a candidate.
func (c *Client) latestCandidateAction(ctx context.Context, id, action string) (Task, error) {
	_, runs, err := c.GetTask(ctx, id)
	if err != nil {
		return Task{}, err
	}
	var candidate string
	if len(runs) > 0 {
		d := runs[len(runs)-1].Delivery
		candidate = d.CandidateSHA
		if candidate == "" {
			candidate = d.SourceSHA
		}
	}
	t, _, err := c.TaskAction(ctx, id, action, candidate)
	return t, err
}

// AcceptTask accepts a task in review (HumanReview acceptance): POST
// /v1/tasks/{id}/accept. It merges only when the space's auto-merge policy is on.
func (c *Client) AcceptTask(ctx context.Context, id string) (Task, error) {
	return c.latestCandidateAction(ctx, id, "accept")
}

// MergeTask merges a worktree task's branch into the space target branch:
// POST /v1/tasks/{id}/merge.
func (c *Client) MergeTask(ctx context.Context, id string) (Task, error) {
	return c.latestCandidateAction(ctx, id, "merge")
}

// PushTask pushes the space target branch to its configured remote:
// POST /v1/tasks/{id}/push.
func (c *Client) PushTask(ctx context.Context, id string) (Task, error) {
	t, _, err := c.TaskAction(ctx, id, "push", "")
	return t, err
}

// RequestChanges sends a task back for rework with the given note:
// POST /v1/tasks/{id}/request_changes.
func (c *Client) RequestChanges(ctx context.Context, id, text string) (Task, error) {
	t, _, err := c.TaskAction(ctx, id, "request_changes", text)
	return t, err
}

// HostPatch is the PATCH /v1/task-host body; nil fields are left unchanged.
type HostPatch struct {
	Paused *bool `json:"paused,omitempty"`
}

// Host names the host status object returned by GET/PATCH /v1/task-host.
type Host = HostStatus

// SpaceHost is the host status shape: identity, scheduler settings and the
// current running/queued/review counts. It is the same shape as HostStatus.
type SpaceHost = HostStatus

// HostStatus reads GET /v1/task-host.
func (c *Client) HostStatus(ctx context.Context) (Host, error) {
	var body struct {
		Host Host `json:"host"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/task-host", nil, &body); err != nil {
		return Host{}, err
	}
	return body.Host, nil
}

// UpdateHost patches PATCH /v1/task-host and returns the updated host status.
// The patch is any JSON-marshalable object, e.g. map[string]any{"paused": true}
// or a HostPatch.
func (c *Client) UpdateHost(ctx context.Context, patch any) (Host, error) {
	var body struct {
		Host Host `json:"host"`
	}
	if err := c.do(ctx, http.MethodPatch, "/v1/task-host", patch, &body); err != nil {
		return Host{}, err
	}
	return body.Host, nil
}

// CreateSpaceFields posts an explicit space JSON object to POST /v1/task-spaces.
func (c *Client) CreateSpaceFields(ctx context.Context, fields map[string]any) (Space, error) {
	var body struct {
		Space Space `json:"space"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/task-spaces", fields, &body); err != nil {
		return Space{}, err
	}
	return body.Space, nil
}

// UpdateSpaceFields patches an explicit space JSON object at
// PATCH /v1/task-spaces/{id}.
func (c *Client) UpdateSpaceFields(ctx context.Context, id string, fields map[string]any) (Space, error) {
	var body struct {
		Space Space `json:"space"`
	}
	if err := c.do(ctx, http.MethodPatch, "/v1/task-spaces/"+url.PathEscape(id), fields, &body); err != nil {
		return Space{}, err
	}
	return body.Space, nil
}

// BrowseDirs reads GET /v1/git/browse?dir=.
func (c *Client) BrowseDirs(ctx context.Context, dir string) (DirListing, error) {
	q := url.Values{}
	q.Set("dir", dir)
	var listing DirListing
	if err := c.do(ctx, http.MethodGet, "/v1/git/browse?"+q.Encode(), nil, &listing); err != nil {
		return DirListing{}, err
	}
	if listing.Entries == nil {
		listing.Entries = []DirEntry{}
	}
	return listing, nil
}

// InspectRepo reads GET /v1/git/inspect?dir=&branch=.
func (c *Client) InspectRepo(ctx context.Context, dir, branch string) (RepoInfo, error) {
	q := url.Values{}
	q.Set("dir", dir)
	q.Set("branch", branch)
	var info RepoInfo
	if err := c.do(ctx, http.MethodGet, "/v1/git/inspect?"+q.Encode(), nil, &info); err != nil {
		return RepoInfo{}, err
	}
	return info, nil
}

// InitRepo posts POST /v1/git/init.
func (c *Client) InitRepo(ctx context.Context, dir, branch, name, email string, commit bool) (InitResult, error) {
	payload := map[string]any{
		"dir":    dir,
		"branch": branch,
		"name":   name,
		"email":  email,
		"commit": commit,
	}
	var res InitResult
	if err := c.do(ctx, http.MethodPost, "/v1/git/init", payload, &res); err != nil {
		return InitResult{}, err
	}
	return res, nil
}

// HygieneReport reads GET /v1/task-hygiene: unmerged branches and worktrees
// for every task space of this environment.
func (c *Client) HygieneReport(ctx context.Context) (HygieneReport, error) {
	var report HygieneReport
	if err := c.do(ctx, http.MethodGet, "/v1/task-hygiene", nil, &report); err != nil {
		return HygieneReport{}, err
	}
	if report.Spaces == nil {
		report.Spaces = []HygieneSpace{}
	}
	for i := range report.Spaces {
		if report.Spaces[i].Branches == nil {
			report.Spaces[i].Branches = []HygieneBranch{}
		}
		if report.Spaces[i].Worktrees == nil {
			report.Spaces[i].Worktrees = []HygieneWorktree{}
		}
	}
	return report, nil
}

// MergeHygieneBranch posts POST /v1/task-hygiene/merge for one branch.
func (c *Client) MergeHygieneBranch(ctx context.Context, spaceID, branch string) (HygieneMergeResult, error) {
	var body struct {
		Result HygieneMergeResult `json:"result"`
	}
	payload := map[string]string{"space_id": spaceID, "branch": branch}
	if err := c.do(ctx, http.MethodPost, "/v1/task-hygiene/merge", payload, &body); err != nil {
		return HygieneMergeResult{}, err
	}
	return body.Result, nil
}

// ResolveHygieneConflict posts POST /v1/task-hygiene/resolve_conflict: asks
// the linked task's bot (or a new task preserving the branch in the same
// space) to resolve the conflict.
func (c *Client) ResolveHygieneConflict(ctx context.Context, spaceID, branch, taskID, note string) (Task, error) {
	var body struct {
		Task Task `json:"task"`
	}
	payload := map[string]string{"space_id": spaceID, "branch": branch, "task_id": taskID, "note": note}
	if err := c.do(ctx, http.MethodPost, "/v1/task-hygiene/resolve_conflict", payload, &body); err != nil {
		return Task{}, err
	}
	return body.Task, nil
}
