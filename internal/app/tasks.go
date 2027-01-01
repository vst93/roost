package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

// tasksEnv is one place tasks can run: a Relay connection whose address is an
// http(s) base URL. Probing capabilities is a later step; this only reads what
// is already configured.
type tasksEnv struct {
	Source core.SourceID
	Name   string
	Base   string // "http://host:port", no trailing slash
	Token  string
	hc     *http.Client
}

// taskConnKey is the connection a source belongs to. A connection serving
// several runtime kinds (Hermes and herdr on one host) shares a ConnectionID
// and is one place Tasks can run; a legacy single-kind source is its own.
func taskConnKey(src core.Source) core.SourceID {
	if src.ConnectionID != "" {
		return core.SourceID(src.ConnectionID)
	}
	return src.ID
}

// taskConnMembers groups the enabled sources of each connection that can host
// Tasks (relay-http or SSH), in settings order. A disabled connection is left
// out, and a connection appears once however many kinds it serves.
func (a *App) taskConnMembers() [][]core.Source {
	if a.settings == nil {
		return nil
	}
	st := a.settings.Get()
	var order []core.SourceID
	groups := map[core.SourceID][]core.Source{}
	for _, src := range st.Sources {
		if !st.Enabled(src.ID) {
			continue
		}
		if src.Transport != "relay-http" && src.Transport != "ssh" {
			continue
		}
		key := taskConnKey(src)
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], src)
	}
	out := make([][]core.Source, 0, len(order))
	for _, key := range order {
		out = append(out, groups[key])
	}
	return out
}

// taskRelayEnv turns the relay-http member of a connection into an env when
// it carries an http base URL.
func (a *App) taskRelayEnv(members []core.Source) (tasksEnv, bool) {
	for _, src := range members {
		if src.Transport != "relay-http" {
			continue
		}
		addr := strings.TrimSpace(src.Addr)
		if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
			continue
		}
		name := src.Name
		if name == "" {
			name = addr
		}
		return tasksEnv{
			Source: src.ID,
			Name:   name,
			Base:   strings.TrimRight(addr, "/"),
			Token:  a.secret(secretOwner(src), "token"),
		}, true
	}
	return tasksEnv{}, false
}

// taskSSHSource picks the SSH member of a connection.
func taskSSHSource(members []core.Source) (core.Source, bool) {
	for _, src := range members {
		if src.Transport == "ssh" && src.SSHHost != "" {
			return src, true
		}
	}
	return core.Source{}, false
}

func (a *App) taskEnvs() []tasksEnv {
	if a.settings == nil {
		return nil
	}
	var out []tasksEnv
	if a.localTasks != nil {
		out = append(out, tasksEnv{
			Source: "local",
			Name:   S("tasks.localEnv"),
			Base:   a.localTasks.base,
			Token:  a.localTasks.token,
		})
	}
	for _, members := range a.taskConnMembers() {
		if env, ok := a.taskRelayEnv(members); ok {
			out = append(out, env)
			continue
		}
		if src, ok := taskSSHSource(members); ok {
			if env, found := a.sshTaskEnvs[src.ID]; found {
				out = append(out, env)
			}
		}
	}
	return out
}

// sshTaskSources lists the SSH connections that may host a remote roostd, one
// per connection.
func (a *App) sshTaskSources() []core.Source {
	if a.settings == nil {
		return nil
	}
	var out []core.Source
	for _, members := range a.taskConnMembers() {
		if src, ok := taskSSHSource(members); ok {
			out = append(out, src)
		}
	}
	return out
}

// parseRoostdConfig reads a remote roostd.json: its listen address and bearer
// token. A token still holding a template placeholder is treated as absent so
// the caller falls back to the token file.
func parseRoostdConfig(data []byte) (addr, token string, err error) {
	var cfg struct {
		Listen string `json:"listen"`
		Token  string `json:"token"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "", "", err
	}
	token = strings.TrimSpace(cfg.Token)
	if strings.Contains(token, "{{") {
		token = ""
	}
	return sshRoostdAddr(cfg.Listen), token, nil
}

// sshRoostdAddr turns roostd's listen address into loopback when it listens on
// every interface, because the tunnel dials from the far side itself.
func sshRoostdAddr(listen string) string {
	listen = strings.TrimSpace(listen)
	if listen == "" {
		return "127.0.0.1:9443"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	switch host {
	case "", "0.0.0.0", "::":
		return net.JoinHostPort("127.0.0.1", port)
	}
	return listen
}

// discoverSSHTasks reads the remote roostd config over SSH and builds an
// environment whose HTTP client tunnels through that same connection.
func (a *App) discoverSSHTasks(src core.Source) (tasksEnv, error) {
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	cfg := a.sshConfig(src, "", "")
	data, err := relay.ReadSSHFile(ctx, cfg, "~/.config/roost/roostd.json")
	if err != nil {
		return tasksEnv{}, err
	}
	addr, token, err := parseRoostdConfig(data)
	if err != nil {
		return tasksEnv{}, err
	}
	if token == "" {
		raw, err := relay.ReadSSHFile(ctx, cfg, "~/.config/roost/token")
		if err != nil {
			return tasksEnv{}, err
		}
		token = strings.TrimSpace(string(raw))
		if token == "" {
			return tasksEnv{}, fmt.Errorf("remote roostd token is empty")
		}
	}
	dialCfg := a.sshConfig(src, addr, "")
	// Do not set http.Client.Timeout: each call supplies its own context
	// deadline, and a merge may legitimately outlive the short probe timeout.
	hc := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return relay.DialSSHStdio(ctx, dialCfg)
			},
		},
	}
	name := src.Name
	if name == "" {
		name = src.SSHHost
	}
	return tasksEnv{Source: src.ID, Name: name, Base: "http://" + addr, Token: token, hc: hc}, nil
}

// taskCap is one Relay connection's probe result. OK means its capabilities
// report tasks.supported and tasks.enabled.
type taskCap struct {
	Checked   bool
	OK        bool
	Supported bool
	Enabled   bool
	// ModuleOff is true when roostd answered 404 on /v1/capabilities, i.e. it
	// is running without the Tasks module.
	ModuleOff bool
	Hostname  string
	Err       string
}

// probeTasks asks every candidate Relay connection for its capabilities. A
// newer probe discards the answers of an older one.
func (a *App) probeTasks() {
	envs := a.taskEnvs()
	a.taskCapSeq++
	seq := a.taskCapSeq
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	probe := func(e tasksEnv) {
		ctx, cancel := context.WithTimeout(parent, 3*time.Second)
		defer cancel()
		cl := tasks.NewClient(e.Base, e.hc, e.Token)
		caps, err := cl.Capabilities(ctx)
		cap := taskCap{
			Checked:  true,
			OK:       err == nil && caps.Tasks.Supported && caps.Tasks.Enabled,
			Hostname: caps.Hostname,
		}
		if err == nil {
			cap.Supported = caps.Tasks.Supported
			cap.Enabled = caps.Tasks.Enabled
		} else {
			cap.Err = err.Error()
			var apiErr *tasks.APIError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
				cap.ModuleOff = true
			}
		}
		a.updateQuiet(func() {
			if a.taskCapSeq != seq {
				return
			}
			if a.taskCaps == nil {
				a.taskCaps = map[core.SourceID]taskCap{}
			}
			a.taskCaps[e.Source] = cap
			a.bump()
			if a.tasks != nil && a.tasks.open {
				cur := a.taskCaps[a.tasks.env]
				if e.Source == a.tasks.env || (cap.OK && (a.tasks.env == "" || !cur.OK)) {
					a.refreshTasks()
				}
			}
		})
	}
	for _, e := range envs {
		e := e
		go probe(e)
	}
	for _, src := range a.sshTaskSources() {
		src := src
		go func() {
			env, err := a.discoverSSHTasks(src)
			if err != nil {
				a.updateQuiet(func() {
					if a.taskCapSeq != seq {
						return
					}
					if a.taskCaps == nil {
						a.taskCaps = map[core.SourceID]taskCap{}
					}
					a.taskCaps[src.ID] = taskCap{Checked: true}
					a.bump()
				})
				return
			}
			a.updateQuiet(func() {
				if a.taskCapSeq != seq {
					return
				}
				if a.sshTaskEnvs == nil {
					a.sshTaskEnvs = map[core.SourceID]tasksEnv{}
				}
				a.sshTaskEnvs[src.ID] = env
			})
			probe(env)
		}()
	}
}

// usableTaskEnvs is the subset of candidate connections that serve Tasks.
func (a *App) usableTaskEnvs() []tasksEnv {
	var out []tasksEnv
	for _, e := range a.taskEnvs() {
		if a.taskCaps[e.Source].OK {
			out = append(out, e)
		}
	}
	return out
}

// tasksHasSnapshot reports whether the panel still holds an earlier good
// read for a configured environment. A temporary probe failure keeps that
// snapshot on screen instead of falling back to the service-missing state.
func (a *App) tasksHasSnapshot(t *tasksOverview) bool {
	if t == nil || t.env == "" {
		return false
	}
	if !t.loaded && len(t.spaces) == 0 && len(t.list) == 0 && len(t.inbox) == 0 && t.host == nil {
		return false
	}
	_, ok := a.tasksEnvByID(t.env)
	return ok
}

// tasksLoadRetry is the empty state after a failed first read: the error
// banner above names the failure and this offers a retry instead of a blank
// or misleading empty list.
func (a *App) tasksLoadRetry() {
	a.tasksEmptyState(S("tasks.error"), S("tasks.refresh"), func() { a.refreshTasksNow() })
}

// tasksAvailable says whether any connection can serve the Tasks panel.
func (a *App) tasksAvailable() bool {
	if a.settings != nil && a.settings.Get().TasksOff {
		return false
	}
	return len(a.usableTaskEnvs()) > 0
}

// tasksPollInterval is how often an open Tasks panel silently rereads its
// data while any task is still moving. Tests shorten it.
var tasksPollInterval = 3 * time.Second

// tasksOverview is the Tasks overlay's whole state. Its zero value is closed
// and safe to read.
type tasksOverview struct {
	open   bool
	env    core.SourceID
	space  string
	spaces []tasks.Space
	list   []tasks.Task
	// explain holds the dispatch explanation for queued tasks in the queue
	// view; queueRuns holds the latest run of each listed task for cards.
	explain      map[string]tasks.TaskExplain
	queueRuns    map[string]tasks.Run
	cardRunsSeen map[string]string
	// forceRuns rereads every listed task's latest run on the next refresh,
	// for an explicit refresh or an action whose delivery change does not bump
	// the task's revision (push, merge, reopen).
	forceRuns bool
	// Inbox is read with every refresh so the view switch can show its open
	// count even while another view is open.
	inbox       []tasks.InboxItem
	inboxCounts tasks.InboxCounts
	inboxErr    string
	inboxBusy   bool
	// Git hygiene view: unmerged branches and worktrees read from every task
	// space repository, plus per-branch merge outcomes for this visit.
	hygiene        *tasks.HygieneReport
	hygieneErr     string
	hygieneLoading bool
	hygieneResults map[string]tasks.HygieneMergeResult
	hygieneScroll  *ui.ScrollState
	// host is the scheduler status of the selected environment; nil when its
	// read failed.
	host     *tasks.Host
	hostErr  string
	hostBusy bool
	// filter is the chosen state ("", all), "needs" (review or blocked), or a
	// state name; query is the title/id search.
	filter string
	// sortKey and sortDir mirror the saved card ordering for the current
	// render, so card helpers do not reread settings for every row.
	sortKey string
	sortDir string
	// Bulk selection: bulkGroup is the state group ("state:<name>" or
	// "col:<id>") whose cards are being selected, and bulkSel holds the checked
	// task ids. Only one group is in selection mode at a time.
	bulkGroup string
	bulkSel   map[string]bool
	// view is "" or "list" for the ticket list, "board" for the board,
	// "queue" for the queue view, "inbox" for the inbox view.
	view      string
	spaceView string // Last list or board view before opening queue/inbox.
	query     string
	querySig  *ui.Signal[string]
	loading   bool
	err       string
	loaded    bool
	// rev guards the write-back of a read in flight: a response for an older
	// environment or space must not overwrite what the person chose since.
	rev int
	// pollArmed is true while one auto-refresh timer is pending, so active
	// work schedules only one timer instead of a new one per read.
	pollArmed bool

	// Detail view: task is the open task id, empty shows the list.
	task string
	// detailRev guards only detail reads, so a list refresh does not drop them.
	detailRev     int
	detailReading int // Revision in flight, or zero when idle.
	detail        *tasks.Task
	detailExplain tasks.TaskExplain
	runs          []tasks.Run
	events        []tasks.Event
	eventFilter   string
	earlierEvents int
	expandedRun   string
	expandedEvent int64
	// lastReply keeps the newest agent reply per task id, read from the events
	// the detail view already loads; list and board cards show it.
	lastReply map[string]string
	detailErr string
	// detailTab is the open detail's tab: "" or "activity", "changes", or
	// "runs". changes holds the latest TaskChanges read for the open task,
	// and patch is the expanded file's diff named by patchPath.
	detailTab     string
	usageExpanded bool
	diffMode      string
	changes       *tasks.TaskChanges
	changesErr    string
	changesRev    uint64
	changesBusy   bool
	patchRev      uint64
	patchBusy     bool
	patchVersion  uint64
	patch         string
	patchErr      string
	patchLoaded   bool
	patchPath     string
	busy          bool
	actionErr     string
	sessionHint   string
	sessionRev    uint64

	// Composer in the detail view: the message being typed. What sending it
	// does comes from the task's state (see followActionFor).
	followUp         string
	followUpSig      *ui.Signal[string]
	followUpErr      string
	followUpErrToast bool
	followUpBusy     bool

	// Manual move picker in the detail view.
	moveState string
	moveSig   *ui.Signal[string]

	// Create form: shown in place of the list when creating is true.
	creating       bool
	pendingSession *taskSessionDraft
	newTitle       string
	newBody        string
	newAttachments []core.Attachment
	newPriority    string
	autoStart      bool
	createErr      string
	createBusy     bool
	titleSig       *ui.Signal[string]
	bodySig        *ui.Signal[string]
	newPrioSig     *ui.Signal[string]
	newDelivery    string
	newDeliverySig *ui.Signal[string]
	newAgentID     string
	newAgentSig    *ui.Signal[string]

	// Space management: managing swaps the list for the spaces view, and
	// spaceEdit is the open form ("" none, "new" create, else space id).
	managing  bool
	spaceEdit string
	spaceErr  string
	delID     string
	sf        *spaceForm

	// Agents live beside spaces: the list from GET /v1/task-agents, the open
	// form ("" closed, "new" create, else agent id), and the model catalog
	// loaded for the form's current kind.
	agents         []tasks.Agent
	agentEdit      string
	af             *agentForm
	agentsBusy     bool
	agentModels    []string
	agentModelsFor string

	// Edit form: taskEdit swaps the detail body for tf's fields.
	taskEdit bool
	tf       *taskForm

	// Duplicate action: duplicate holds the copy dialog or an in-flight
	// copy; nil when idle.
	duplicate *taskDuplicateState

	// boardColsPanel is the open state of the board display popover.
	boardColsPanel *ui.Signal[bool]

	// Scroll positions kept across remakes and across closing the window, so
	// reopening lands where the person left off.
	cardsScroll  *ui.ScrollState
	boardScroll  *ui.ScrollState
	columnScroll map[tasks.State]*ui.ScrollState
	detailScroll *ui.ScrollState
	editScroll   *ui.ScrollState
	formScroll   *ui.ScrollState
	dirsScroll   *ui.ScrollState
}

// taskForm is the task edit form's state. Signals are created when the form
// opens and write back to the plain fields.
type taskForm struct {
	ID          string
	Revision    int64
	SpaceID     string
	Deps        []string
	Title       string
	Body        string
	Acceptance  string
	Priority    string
	Delivery    string
	AgentID     string
	Attachments []core.Attachment
	AgentSig    *ui.Signal[string]
	err         string
	busy        bool
	titleSig    *ui.Signal[string]
	bodySig     *ui.Signal[string]
	acceptSig   *ui.Signal[string]
	prioSig     *ui.Signal[string]
	deliverySig *ui.Signal[string]
}

// spaceForm is the space create/edit form's state. Signals are created when
// the form opens and write back to the plain fields.
type spaceForm struct {
	ID             string
	Revision       int64
	Name           string
	BaseDir        string
	Branch         string
	Agent          string
	AgentID        string
	Model          string
	Args           string
	Instructions   string
	ReplyLanguage  string
	Concurrency    string
	Setup          string
	Verify         string
	Cleanup        string
	AutoAccept     bool
	AutoPushTarget bool
	AutoSchedule   bool
	AutoCommit     bool
	AutoMerge      bool
	AutoRetry      bool
	MaxAutoRetries string
	Isolation      string
	TimeoutSeconds string
	Delivery       string
	advancedOpen   bool
	picking        bool
	listDir        string
	listing        *tasks.DirListing
	listBusy       bool
	listErr        string
	repo           *tasks.RepoInfo
	inspectBusy    bool
	inspectErr     string
	branches       []string
	modelSig       *ui.Signal[string]
	argsSig        *ui.Signal[string]
	instrSig       *ui.Signal[string]
	replyLangSig   *ui.Signal[string]
	deliverySig    *ui.Signal[string]
	advancedSig    *ui.Signal[bool]
	models         []string
	modelsFor      string
	modelsBusy     bool
	// branchTouched is true once the branch was chosen or typed by the user,
	// so inspecting a folder does not overwrite it.
	branchTouched bool
	// nameTouched is true once the name was typed by the user (or when
	// editing an existing space), so picking a folder stops auto-filling it.
	nameTouched       bool
	err               string
	busy              bool
	nameSig           *ui.Signal[string]
	dirSig            *ui.Signal[string]
	branchSig         *ui.Signal[string]
	agentSig          *ui.Signal[string]
	agentIDName       *ui.Signal[string]
	concSig           *ui.Signal[string]
	setupSig          *ui.Signal[string]
	verifySig         *ui.Signal[string]
	cleanupSig        *ui.Signal[string]
	isoSig            *ui.Signal[string]
	timeoutSig        *ui.Signal[string]
	maxRetriesSig     *ui.Signal[string]
	autoScheduleSig   *ui.Signal[bool]
	autoCommitSig     *ui.Signal[bool]
	autoAcceptSig     *ui.Signal[bool]
	autoMergeSig      *ui.Signal[bool]
	autoPushTargetSig *ui.Signal[bool]
	autoRetrySig      *ui.Signal[bool]
}

// agentForm is the agent create/edit form's state, mirroring spaceForm.
type agentForm struct {
	ID           string
	Name         string
	Kind         string
	Model        string
	Args         string
	Instructions string
	revision     int64
	busy         bool
	err          string
	nameSig      *ui.Signal[string]
	kindSig      *ui.Signal[string]
	modelSig     *ui.Signal[string]
	argsSig      *ui.Signal[string]
	instrSig     *ui.Signal[string]
}

func (a *App) openTasks() {
	if a.settings != nil && a.settings.Get().TasksOff {
		return
	}
	t := a.tasks
	if t == nil {
		t = &tasksOverview{}
		a.tasks = t
	}
	if !t.open && !a.phone() && a.viewCtx.Load() != nil {
		if a.tasksClosing {
			// Reopened while shrinking: the window comes straight back rather
			// than bouncing off the entry.
			a.tasksClosing = false
		} else {
			a.captureTasksTrigger()
			a.tasksOpenAnim = true
		}
	}
	t.open = true
	a.confirm = confirmState{}
	a.requestPanel = nil
	a.renamePanel = nil
	a.shortcutPanel = nil
	a.queueDetail = nil
	a.closeChatChangesPanel()
	if a.quickOpen != nil {
		a.quickOpen.Set(false)
	}
	if a.mobileDrawer != nil {
		a.mobileDrawer.Set(false)
	}
	if t.querySig == nil {
		t.querySig = ui.NewSignal(t.query)
	}
	if t.view == "" {
		t.view = "board"
	}
	if t.cardsScroll == nil {
		t.cardsScroll = ui.NewScrollState()
	}
	if t.detailScroll == nil {
		t.detailScroll = ui.NewScrollState()
	}
	if t.editScroll == nil {
		t.editScroll = ui.NewScrollState()
	}
	if t.formScroll == nil {
		t.formScroll = ui.NewScrollState()
	}
	if t.dirsScroll == nil {
		t.dirsScroll = ui.NewScrollState()
	}
	if a.phone() {
		a.screen.Set(ScreenTasks)
	}
	usable := a.usableTaskEnvs()
	stillThere := false
	for _, e := range usable {
		if e.Source == t.env {
			stillThere = true
			break
		}
	}
	// Keep a working snapshot on its own environment during a transient
	// probe failure instead of jumping to another connection and clearing it.
	if len(usable) > 0 && (t.env == "" || (!stillThere && !a.tasksHasSnapshot(t))) {
		t.env = usable[0].Source
		t.space = ""
		t.spaces = nil
		t.list = nil
		t.explain = nil
		t.queueRuns = nil
		t.cardRunsSeen = nil
		t.loaded = false
		t.task = ""
		t.detail = nil
		t.runs = nil
		t.events = nil
		t.detailErr = ""
		t.actionErr = ""
		t.sessionHint = ""
		t.managing = false
		t.spaceEdit = ""
		t.sf = nil
		t.spaceErr = ""
		t.delID = ""
		t.agentEdit = ""
		t.af = nil
	}
	// The archived state stays; only the data is reread so a reopened window
	// shows where it was with fresh numbers.
	a.refreshTasksAndDetail()
	a.refresh()
	a.probeTasks()
}

func (a *App) openTaskCreate() {
	t := a.tasks
	if t == nil || t.task != "" || t.space == "" {
		return
	}
	t.pendingSession = nil
	t.creating = true
	t.newTitle = ""
	t.newBody = ""
	t.newAttachments = nil
	t.newPriority = ""
	t.newDelivery = ""
	t.newAgentID = ""
	t.autoStart = true
	t.createErr = ""
	t.createBusy = false
	t.titleSig = ui.NewSignal("")
	t.bodySig = ui.NewSignal("")
	t.newPrioSig = ui.NewSignal("")
	t.newDeliverySig = ui.NewSignal(deliveryChoiceLabel(""))
	t.newAgentSig = ui.NewSignal(a.agentLabel(t, ""))
	a.refresh()
}

type taskSessionDraft struct {
	env            core.SourceID
	title, id, cwd string
}

// A directory match is meaningful only on the host that owns the session.
func (a *App) taskEnvForSession(source core.SourceID) core.SourceID {
	if a.settings == nil {
		return ""
	}
	st := a.settings.Get()
	if st.TasksOff || !st.Enabled(source) {
		return ""
	}
	var owner core.Source
	for _, src := range st.Sources {
		if src.ID == source {
			owner = src
			break
		}
	}
	if owner.ID == "" {
		return ""
	}
	for _, env := range a.usableTaskEnvs() {
		if env.Source == "local" {
			if isLocalSource(owner) {
				return env.Source
			}
			continue
		}
		for _, src := range st.Sources {
			if src.ID == env.Source && taskConnKey(src) == taskConnKey(owner) {
				return env.Source
			}
		}
	}
	return ""
}

// createTaskFromSession opens the Tasks window with the create form filled in
// from a conversation: its title and a body naming the session and its cwd,
// never the transcript itself. Nothing is submitted; the person presses Create.
func (a *App) createTaskFromSession(s core.Session) {
	env := a.taskEnvForSession(s.Source)
	if env == "" {
		return
	}
	a.openTasks()
	t := a.tasks
	if t == nil || !t.open || t.creating || t.taskEdit || t.sf != nil || t.af != nil || t.busy {
		return
	}
	if t.task != "" {
		a.closeTaskDetail()
	}
	a.selectTasksEnv(env)
	if t.env != env {
		return
	}
	t.managing = false
	t.pendingSession = &taskSessionDraft{env: env, title: a.sessionTitle(s), id: string(s.ID), cwd: s.Cwd}
	if t.loaded || len(t.spaces) != 0 {
		a.prefillTaskSession(t)
	}
}

func (a *App) prefillTaskSession(t *tasksOverview) {
	d := t.pendingSession
	t.pendingSession = nil
	if d == nil || d.env != t.env || t.creating || t.task != "" || t.managing || t.sf != nil || t.af != nil {
		return
	}
	// Pick the space whose base directory holds the session's cwd, the longest
	// base winning so a nested project lands in the inner space.
	space := ""
	cwd := filepath.Clean(strings.TrimSpace(d.cwd))
	if cwd != "" && cwd != "." && cwd != "/" {
		base := ""
		for _, sp := range t.spaces {
			if sp.Archived {
				continue
			}
			b := filepath.Clean(sp.BaseDir)
			if b == "" || b == "." {
				continue
			}
			if cwd == b || strings.HasPrefix(cwd, b+"/") {
				if len(b) > len(base) {
					base = b
					space = sp.ID
				}
			}
		}
	}
	if space == "" {
		t.actionErr = S("tasks.session.noSpace")
		a.toastErr(t.actionErr)
		a.refresh()
		return
	}
	t.actionErr = ""
	a.selectTasksSpace(space)
	a.openTaskCreate()
	if !t.creating {
		return
	}
	title := strings.TrimSpace(d.title)
	if r := []rune(title); len(r) > 120 {
		title = strings.TrimSpace(string(r[:120]))
	}
	body := fmt.Sprintf("From session %s\n", d.id)
	if c := strings.TrimSpace(d.cwd); c != "" {
		body += fmt.Sprintf("cwd: %s\n", c)
	}
	t.newTitle = title
	t.newBody = body
	if t.titleSig != nil {
		t.titleSig.Set(title)
	}
	if t.bodySig != nil {
		t.bodySig.Set(body)
	}
	a.refresh()
}

func (a *App) closeTaskCreate() {
	t := a.tasks
	if t == nil || t.createBusy {
		return
	}
	t.creating = false
	t.newTitle = ""
	t.newBody = ""
	t.newAttachments = nil
	t.newPriority = ""
	t.newDelivery = ""
	t.newAgentID = ""
	t.createErr = ""
	t.titleSig = nil
	t.bodySig = nil
	t.newPrioSig = nil
	t.newDeliverySig = nil
	t.newAgentSig = nil
	a.refresh()
}

// createTask posts the new task in the background and reloads the list on
// success, keeping the form with the error on failure.
func (a *App) createTask() {
	t := a.tasks
	if t == nil || t.createBusy {
		return
	}
	title := strings.TrimSpace(t.newTitle)
	body := strings.TrimSpace(t.newBody)
	atts := copyAttachments(t.newAttachments)
	if title == "" && body == "" && len(atts) == 0 {
		t.createErr = S("tasks.create.need")
		a.toastErr(t.createErr)
		a.refresh()
		return
	}
	if title == "" && body == "" && len(atts) > 0 {
		title = attachmentDisplayName(atts[0])
	}
	prio := 0
	if v := strings.TrimSpace(t.newPriority); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.createErr = S("tasks.field.priorityBad")
			a.toastErr(t.createErr)
			a.refresh()
			return
		}
		prio = n
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.createErr = S("tasks.noEnv")
		a.toastErr(t.createErr)
		a.refresh()
		return
	}
	space := t.space
	autoStart := t.autoStart
	delivery := t.newDelivery
	agentID := t.newAgentID
	t.createBusy = true
	t.createErr = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	timeout := 15 * time.Second
	if len(atts) > 0 {
		timeout = 2 * time.Minute
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		refs, err := uploadTaskAttachments(ctx, cl, atts)
		if err == nil {
			_, err = cl.CreateTask(ctx, tasks.Task{
				SpaceID: space, AgentID: agentID, Title: title, Body: body, Priority: prio, Delivery: delivery,
				Attachments: refs, Start: autoStart,
			})
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.createBusy = false
			if err != nil {
				cur.createErr = err.Error()
				a.toastErr(cur.createErr)
				a.bump()
				return
			}
			cur.creating = false
			cur.newTitle = ""
			cur.newBody = ""
			cur.newAttachments = nil
			cur.newPriority = ""
			cur.newDelivery = ""
			cur.newAgentID = ""
			cur.createErr = ""
			cur.titleSig = nil
			cur.bodySig = nil
			cur.newPrioSig = nil
			cur.newDeliverySig = nil
			cur.newAgentSig = nil
			a.refreshTasks()
		})
	}()
}

func (a *App) closeTasks() {
	if a.tasks == nil {
		return
	}
	wasOpen := a.tasks.open
	a.tasks.open = false
	a.tasksOpenAnim = false
	// The desktop window shrinks back into the sidebar entry before it is
	// removed. Reduce Motion removes it at once instead.
	if wasOpen && !a.phone() && !a.tasksClosing {
		if c := a.viewCtx.Load(); c != nil && !ui.Untrack(c.Preferences).ReduceMotion {
			a.tasksClosing = true
		}
	}
	a.tasks.sessionRev++
	a.tasks.pendingSession = nil
	a.tasks.duplicate = nil
	a.taskBulkReset(a.tasks)
	a.tasks.rev++
	if a.screen.Peek() == ScreenTasks {
		a.screen.Set(ScreenChat)
	}
	a.refreshTasksRunning()
	a.refresh()
}

// backTasks walks back up the tasks stack: space form, task detail, create
// form, space manager, and finally the chat page.
func (a *App) backTasks() {
	t := a.tasks
	if t == nil {
		return
	}
	switch {
	case t.view == "hygiene" && t.task == "" && !t.creating:
		t.view = t.spaceView
		if t.view == "" || t.view == "hygiene" {
			t.view = "board"
		}
		a.refresh()
	case t.duplicate != nil && t.duplicate.open && !t.duplicate.busy:
		a.closeTaskDuplicate()
	case t.af != nil && !t.af.busy:
		a.closeAgentForm()
	case t.sf != nil && !t.sf.busy:
		a.closeSpaceForm()
	case t.spaceEdit != "":
		a.closeSpaceForm()
	case t.task != "" && !t.creating:
		a.closeTaskDetail()
	case t.creating:
		a.closeTaskCreate()
	case t.managing && t.sf == nil:
		if t.delID != "" {
			t.delID = ""
			a.refresh()
			return
		}
		t.managing = false
		t.spaceErr = ""
		a.refresh()
	default:
		a.closeTasks()
	}
}

// selectTasksEnv switches environments and drops the space and list that
// belonged to the previous one.
func (a *App) selectTasksEnv(id core.SourceID) {
	t := a.tasks
	if t == nil {
		return
	}
	if t.env == id {
		return
	}
	t.pendingSession = nil
	a.taskBulkReset(t)
	t.env = id
	t.space = ""
	t.spaces = nil
	t.list = nil
	t.explain = nil
	t.queueRuns = nil
	t.cardRunsSeen = nil
	t.loaded = false
	t.host = nil
	t.hostErr = ""
	t.task = ""
	t.detail = nil
	t.runs = nil
	t.events = nil
	t.delID = ""
	t.managing = false
	t.spaceEdit = ""
	t.sf = nil
	t.spaceErr = ""
	t.err = ""
	a.refreshTasks()
}

func (a *App) selectTasksView(view string) {
	t := a.tasks
	if t == nil || view == t.view {
		return
	}
	if t.view != "queue" && t.view != "inbox" && t.view != "hygiene" {
		t.spaceView = t.view
	}
	t.pendingSession = nil
	a.taskBulkReset(t)
	t.view = view
	a.refreshTasks()
}

// selectTasksSpace picks a space and reads its tasks.
func (a *App) selectTasksSpace(id string) {
	t := a.tasks
	if t == nil {
		return
	}
	if t.view == "inbox" || t.view == "queue" || t.view == "hygiene" {
		t.view = t.spaceView
		if t.view == "" {
			t.view = "board"
		}
		if t.space == id {
			a.refreshTasks()
			return
		}
	} else if t.space == id {
		return
	}
	t.pendingSession = nil
	a.taskBulkReset(t)
	t.space = id
	t.list = nil
	t.explain = nil
	t.queueRuns = nil
	t.cardRunsSeen = nil
	t.filter = ""
	t.query = ""
	t.querySig = nil
	t.loaded = false
	t.task = ""
	t.detail = nil
	t.runs = nil
	t.events = nil
	t.delID = ""
	t.spaceEdit = ""
	t.sf = nil
	t.spaceErr = ""
	t.managing = false
	t.err = ""
	a.refreshTasks()
}

func (a *App) tasksEnvByID(id core.SourceID) (tasksEnv, bool) {
	for _, e := range a.taskEnvs() {
		if e.Source == id {
			return e, true
		}
	}
	return tasksEnv{}, false
}

// hasActiveWork reports whether any listed task is still queued or in flight,
// which is when the panel keeps rereading itself.
func (t *tasksOverview) hasActiveWork() bool {
	for _, sp := range t.spaces {
		if sp.Running > 0 {
			return true
		}
	}
	for _, tk := range t.list {
		switch tk.State {
		case tasks.StateQueued, tasks.StateRunning, tasks.StateIntegrating, tasks.StateReview:
			return true
		}
		// A merge whose push has not settled yet can change delivery without
		// bumping the task revision, so keep polling for a short while after it.
		if tk.State == tasks.StateDone {
			if run, ok := t.queueRuns[tk.ID]; ok && run.Delivery.Integration == "merged" && !run.Delivery.Pushed &&
				!run.UpdatedAt.IsZero() && time.Since(run.UpdatedAt) < 2*time.Minute {
				return true
			}
		}
	}
	return false
}

// refreshTasks starts a background read of spaces and, when one is chosen, its
// tasks. The UI thread never does HTTP for this.
func (a *App) refreshTasks() {
	t := a.tasks
	if t == nil || !t.open {
		return
	}
	usable := a.usableTaskEnvs()
	currentUsable := false
	for _, e := range usable {
		if e.Source == t.env {
			currentUsable = true
			break
		}
	}
	currentExists := false
	if t.env != "" {
		_, currentExists = a.tasksEnvByID(t.env)
	}
	if len(usable) > 0 && (t.env == "" || (!currentUsable && (!currentExists || !a.tasksHasSnapshot(t)))) {
		a.taskBulkReset(t)
		t.env = usable[0].Source
		t.space = ""
		t.spaces = nil
		t.list = nil
		t.explain = nil
		t.queueRuns = nil
		t.cardRunsSeen = nil
		t.inbox = nil
		t.inboxCounts = tasks.InboxCounts{}
		t.inboxErr = ""
		t.inboxBusy = false
		t.loaded = false
		t.host = nil
		t.hostErr = ""
		t.task = ""
		t.detail = nil
		t.runs = nil
		t.events = nil
		t.detailErr = ""
		t.actionErr = ""
		t.sessionHint = ""
		t.managing = false
		t.spaceEdit = ""
		t.sf = nil
		t.spaceErr = ""
		t.delID = ""
		t.err = ""
	}
	t.rev++
	rev := t.rev
	t.loading = true
	env, ok := a.tasksEnvByID(t.env)
	if !ok || !a.taskCaps[t.env].OK {
		t.loading = false
		if !ok {
			t.loaded = false
			t.spaces = nil
			t.list = nil
			t.explain = nil
			t.queueRuns = nil
			t.cardRunsSeen = nil
			t.err = ""
			a.refresh()
			return
		}
		// The service was reachable earlier. Keep its last answer on screen
		// while the connection is down instead of blanking the page.
		if t.loaded || len(t.spaces) > 0 || len(t.list) > 0 || len(t.inbox) > 0 || t.host != nil {
			if cp := a.taskCaps[t.env]; cp.Err != "" {
				t.err = cp.Err
			} else if t.err == "" {
				t.err = S("tasks.noService")
			}
			a.refresh()
			return
		}
		t.loaded = false
		t.spaces = nil
		t.list = nil
		t.explain = nil
		t.queueRuns = nil
		t.cardRunsSeen = nil
		if cp := a.taskCaps[t.env]; cp.Err != "" {
			t.err = cp.Err
		}
		a.refresh()
		return
	}
	space := t.space
	view := effectiveTasksView(t.view)
	queueView := view == "queue"
	listView := view == "list"
	boardView := view == "board"
	hygieneView := view == "hygiene"
	t.hygieneLoading = hygieneView
	prevRuns := t.queueRuns
	prevSeen := t.cardRunsSeen
	if t.forceRuns {
		t.forceRuns = false
		prevSeen = nil
	}
	skipCardRefresh := t.task != ""
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		type hostResult struct {
			host *tasks.Host
			err  error
		}
		hostCh := make(chan hostResult, 1)
		go func() {
			h, herr := cl.HostStatus(ctx)
			if herr != nil {
				hostCh <- hostResult{err: herr}
				return
			}
			hostCh <- hostResult{host: &h}
		}()
		spaces, spacesErr := cl.ListSpaces(ctx)
		agents, agentErr := cl.ListAgents(ctx)
		inbox, inboxCounts, inboxErr := cl.ListInbox(ctx, false)
		var list []tasks.Task
		var explain map[string]tasks.TaskExplain
		var listErr error
		if queueView {
			explain = make(map[string]tasks.TaskExplain)
		}
		var hygiene *tasks.HygieneReport
		var hygieneErr error
		if hygieneView {
			report, herr := cl.HygieneReport(ctx)
			if herr != nil {
				hygieneErr = herr
			} else {
				hygiene = &report
			}
		}
		if spacesErr == nil && space != "" && !hygieneView {
			filter := tasks.TaskFilter{SpaceID: space, Limit: 200}
			for {
				page, pageErr := cl.ListTaskPage(ctx, filter, queueView)
				if pageErr != nil {
					listErr = pageErr
					break
				}
				list = append(list, page.Tasks...)
				if queueView {
					for id, ex := range page.Explain {
						explain[id] = ex
					}
				}
				if page.Next == "" || page.Next == filter.Cursor || len(page.Tasks) == 0 {
					break
				}
				filter.Cursor = page.Next
			}
		}
		var queueRuns map[string]tasks.Run
		var cardRunsSeen map[string]string
		if spacesErr == nil && listErr == nil && space != "" && !hygieneView {
			switch {
			case queueView:
				queueRuns = fetchQueueDetails(ctx, cl, list, explain)
			case listView || boardView:
				queueRuns, cardRunsSeen = fetchCardRuns(ctx, cl, list, prevRuns, prevSeen, skipCardRefresh)
			}
		}
		hr := <-hostCh
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.rev != rev || !cur.open {
				return
			}
			cur.loading = false
			cur.agentsBusy = false
			cur.hygieneLoading = false
			if hygieneView {
				if hygieneErr != nil {
					cur.hygieneErr = hygieneErr.Error()
				} else {
					cur.hygiene = hygiene
					cur.hygieneErr = ""
				}
			}
			if inboxErr != nil {
				cur.inboxErr = inboxErr.Error()
			} else {
				cur.inbox = inbox
				cur.inboxCounts = inboxCounts
				cur.inboxErr = ""
			}
			if hr.err != nil {
				cur.hostErr = hr.err.Error()
			} else {
				cur.host = hr.host
				cur.hostErr = ""
			}
			var spaceOrder, agentOrder []string
			if a.settings != nil {
				st := a.settings.Get()
				spaceOrder, agentOrder = st.TasksSpaceOrder, st.TasksAgentOrder
			}
			autoSpace := ""
			if spacesErr == nil {
				cur.spaces = orderSpaces(spaces, spaceOrder)
				// Opening Tasks with no space chosen lands on the first
				// available space, so the list shows tickets instead of an
				// empty page and the selector never starts unset.
				if cur.space == "" && !cur.managing && cur.task == "" && cur.spaceEdit == "" && cur.pendingSession == nil {
					for _, sp := range cur.spaces {
						if sp.Archived {
							continue
						}
						cur.space = sp.ID
						autoSpace = sp.ID
						break
					}
				}
			}
			if agentErr == nil {
				if len(agentOrder) > 0 && len(agents) > 0 {
					rank := make(map[string]int, len(agentOrder))
					for i, id := range agentOrder {
						rank[id] = i
					}
					sortByRank(agents, func(ag tasks.Agent) string { return ag.ID }, rank)
				}
				cur.agents = agents
			}
			if autoSpace != "" {
				// This read only answered the space list; fetch the chosen
				// space's tasks next instead of painting an empty list.
				cur.err = ""
				cur.loaded = false
				cur.list = nil
				cur.explain = nil
				cur.queueRuns = nil
				cur.cardRunsSeen = nil
				a.refreshTasks()
				a.bump()
				return
			}
			if spacesErr != nil || listErr != nil {
				// Keep the last good answer on screen while a read is
				// failing: a bad connection must not flicker the list empty.
				if spacesErr != nil {
					cur.err = spacesErr.Error()
				} else {
					cur.err = listErr.Error()
				}
			} else {
				cur.err = ""
				cur.loaded = true
				cur.list = list
				cur.taskBulkPrune()
				if queueView {
					cur.explain = explain
					cur.queueRuns = queueRuns
				} else if listView || boardView {
					cur.explain = nil
					cur.queueRuns = queueRuns
					cur.cardRunsSeen = cardRunsSeen
				} else {
					cur.explain = nil
					cur.queueRuns = nil
					cur.cardRunsSeen = nil
				}
				if cur.pendingSession != nil {
					a.prefillTaskSession(cur)
				}
			}
			if cur.hasActiveWork() {
				a.armTasksPoll()
			}
			a.bump()
		})
	}()
}

// armTasksPoll schedules one silent reread of the panel. While a task is
// active, each read arms the next one; once everything settles it stops.
func (a *App) armTasksPoll() {
	t := a.tasks
	if t == nil || t.pollArmed {
		return
	}
	t.pollArmed = true
	time.AfterFunc(tasksPollInterval, func() {
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.pollArmed = false
			if !cur.open || (a.phone() && a.screen.Peek() != ScreenTasks) {
				return
			}
			if a.taskDragActive || cur.busy {
				a.armTasksPoll()
				return
			}
			// A slow detail read can outlive the poll interval.
			if cur.detailReading != 0 && cur.detailReading == cur.detailRev {
				a.refreshTasks()
			} else {
				a.refreshTasksAndDetail()
			}
		})
	})
}

// A reopened panel may no longer have any active work to trigger another poll.
func (a *App) refreshTasksAndDetail() {
	a.refreshTasks()
	t := a.tasks
	if t != nil && t.open && t.task != "" && !t.busy && !t.taskEdit && !t.creating && t.sf == nil && t.tf == nil {
		a.reloadTaskDetail(t.task)
	}
}

// refreshTasksNow re-probes every connection and rereads the open panel.
func (a *App) refreshTasksNow() {
	a.probeTasks()
	if t := a.tasks; t != nil {
		t.forceRuns = true
	}
	a.refreshTasksAndDetail()
	a.refresh()
}

// openTaskDetail shows one task and reads its runs and events.
func (a *App) openTaskDetail(id string) {
	t := a.tasks
	if t == nil {
		return
	}
	t.pendingSession = nil
	a.taskBulkReset(t)
	t.duplicate = nil
	t.task = id
	t.sessionRev++
	t.followUp = ""
	t.followUpSig = nil
	t.followUpErr = ""
	t.followUpErrToast = false
	t.followUpBusy = false
	t.detailScroll = ui.NewScrollState()
	t.detail = nil
	t.runs = nil
	t.events = nil
	t.detailErr = ""
	t.actionErr = ""
	t.sessionHint = ""
	t.moveState = ""
	t.moveSig = nil
	t.detailTab = "activity"
	t.usageExpanded = false
	t.detailExplain = tasks.TaskExplain{}
	t.eventFilter = ""
	t.earlierEvents = 0
	t.expandedRun = ""
	t.expandedEvent = 0
	t.changes = nil
	t.changesErr = ""
	t.changesBusy = false
	t.resetPatch()
	a.reloadTaskDetail(id)
	a.refresh()
}

// loadTaskChanges reads the open task's changed files and commits into the
// detail state; failures stay silent in changesErr.
func (a *App) loadTaskChanges() {
	t := a.tasks
	if t == nil || t.task == "" {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		return
	}
	id := t.task
	t.changesRev++
	t.changesBusy = true
	rev := t.changesRev
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		changes, err := cl.TaskChanges(ctx, id)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur != t || cur.changesRev != rev || cur.task != id {
				return
			}
			cur.changesBusy = false
			if !cur.open {
				return
			}
			if err != nil {
				// Keep the last file list on screen; the error shows above it.
				cur.changesErr = err.Error()
			} else {
				cur.changesErr = ""
				cur.changes = &changes
				hasChanges := changes.Git && len(changes.Files) > 0
				if cur.detail != nil && cur.detail.ID == id {
					cur.detail.HasChanges = hasChanges
				}
				for i := range cur.list {
					if cur.list[i].ID == id {
						cur.list[i].HasChanges = hasChanges
						break
					}
				}
				if cur.patchPath != "" {
					found := slices.ContainsFunc(changes.Files, func(f tasks.ChangeFile) bool { return f.Path == cur.patchPath })
					if !found {
						cur.resetPatch()
					} else if cur.detailTab == "changes" && !cur.patchBusy {
						a.loadTaskPatch()
					}
				}
			}
			cur.normalizeDetailTab()
			a.bump()
		})
	}()
}

// selectDetailTab switches the open detail's lower pane and loads its data on
// first entry into Changes.
func (a *App) selectDetailTab(tab string) {
	t := a.tasks
	if t == nil {
		return
	}
	if tab == "changes" && taskChangesTabDisabled(t) {
		return
	}
	if t.detailTab == tab || (t.detailTab == "" && tab == "activity") {
		return
	}
	t.detailTab = tab
	if tab == "changes" {
		a.loadTaskChanges()
	}
	a.refresh()
}

// normalizeDetailTab leaves the Changes tab when it has nothing to show.
func (t *tasksOverview) normalizeDetailTab() {
	if t.detailTab == "changes" && taskChangesTabDisabled(t) {
		t.detailTab = "activity"
		t.resetPatch()
	}
}

func (t *tasksOverview) resetPatch() {
	t.patchRev++
	t.patchPath, t.patch, t.patchErr = "", "", ""
	t.patchLoaded, t.patchBusy = false, false
}

func (a *App) toggleTaskPatch(path string) {
	t := a.tasks
	if t == nil || t.task == "" {
		return
	}
	opening := t.patchPath != path
	t.resetPatch()
	if opening {
		t.patchPath = path
		a.loadTaskPatch()
	}
	a.refresh()
}

// Keep the last diff visible while refreshing an expanded file.
func (a *App) loadTaskPatch() {
	t := a.tasks
	path := t.patchPath
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		return
	}
	id := t.task
	t.patchBusy = true
	t.patchRev++
	rev := t.patchRev
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		patch, err := cl.TaskPatch(ctx, id, path)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur != t || cur.patchRev != rev || cur.task != id || cur.patchPath != path {
				return
			}
			cur.patchBusy = false
			if !cur.open {
				return
			}
			if err != nil {
				// Keep the last diff visible while the refresh is failing.
				cur.patchErr = err.Error()
			} else {
				cur.patchErr = ""
				cur.patchLoaded = true
				if cur.patch != patch {
					cur.patchVersion++
				}
				cur.patch = patch
			}
			a.bump()
		})
	}()
}

// reloadTaskDetail rereads the open task without clearing what is on screen:
// the old detail stays visible until the new answer arrives.
func (a *App) reloadTaskDetail(id string) {
	t := a.tasks
	if t == nil {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		if t.detail == nil {
			t.detailErr = S("tasks.noEnv")
		}
		return
	}
	t.detailRev++
	rev := t.detailRev
	t.detailReading = rev
	var after int64
	if len(t.events) > 0 {
		after = t.events[len(t.events)-1].Seq
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		task, runs, err := cl.GetTask(ctx, id)
		var events []tasks.Event
		if err == nil {
			events, err = taskEventsAfter(ctx, cl, id, after)
		}
		ex := taskDetailExplain(ctx, cl, task)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur != t || cur.detailRev != rev || cur.task != id {
				return
			}
			cur.detailReading = 0
			if !cur.open {
				return
			}
			if err != nil {
				// Keep the last detail on screen; only report the failure.
				cur.detailErr = err.Error()
				a.bump()
				return
			}
			cur.detailErr = ""
			cur.sessionHint = ""
			cur.detail = &task
			cur.detailExplain = ex
			cur.runs = runs
			if cur.queueRuns != nil {
				if latest, ok := latestTaskRunOf(runs); ok {
					cur.queueRuns[id] = latest
				} else {
					delete(cur.queueRuns, id)
				}
			}
			for i := range cur.list {
				if cur.list[i].ID == id {
					cur.list[i].State = task.State
					cur.list[i].Title = task.Title
					cur.list[i].HasChanges = task.HasChanges
					cur.list[i].Revision = task.Revision
					break
				}
			}
			cur.events = append(cur.events, events...)
			cur.recordLastReply(id, events)
			a.syncTaskDuplicateInputs(cur)
			cur.normalizeDetailTab()
			a.bump()
		})
	}()
	// A slow Git read can outlive the poll interval.
	if !t.changesBusy {
		a.loadTaskChanges()
	}
}

// A detail opened from the board is not covered by the queue's bounded prefetch.
func taskDetailExplain(ctx context.Context, cl *tasks.Client, task tasks.Task) tasks.TaskExplain {
	if task.State != tasks.StateQueued {
		return tasks.TaskExplain{}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ex, err := cl.ExplainTask(ctx, task.ID)
	if err != nil {
		return tasks.TaskExplain{}
	}
	return ex
}

// Events are append-only, oldest first. Poll only beyond the last loaded page.
func taskEventsAfter(ctx context.Context, cl *tasks.Client, id string, after int64) ([]tasks.Event, error) {
	const limit = 200
	var events []tasks.Event
	for {
		page, last, err := cl.ListEvents(ctx, tasks.EventFilter{TaskID: id, After: after, Limit: limit})
		if err != nil {
			return nil, err
		}
		events = append(events, page...)
		if len(page) < limit || last <= after {
			return events, nil
		}
		after = last
	}
}

// recordLastReply keeps the newest agent reply of one task, taken from the
// events the detail view already read.
func (t *tasksOverview) recordLastReply(id string, events []tasks.Event) {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind != "task.agent.reply" {
			continue
		}
		text := taskEventReplyText(events[i])
		if text == "" {
			continue
		}
		if t.lastReply == nil {
			t.lastReply = map[string]string{}
		}
		t.lastReply[id] = clipRunes(text, 1200)
		return
	}
}

// taskEventReplyText returns the entire reply retained by the server.
func taskEventReplyText(ev tasks.Event) string {
	text := ""
	switch v := ev.Payload.(type) {
	case map[string]any:
		text, _ = v["text"].(string)
	case string:
		text = v
	case []byte:
		text = string(v)
	case json.RawMessage:
		text = string(v)
	}
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "{") {
		var body struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(text), &body) == nil && body.Text != "" {
			text = body.Text
		}
	}
	return strings.TrimSpace(text)
}

// taskReplySummary folds a reply onto one line, clipped to 80 characters for
// the list and board cards.
func taskReplySummary(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > 80 {
		return string(runes[:80]) + "…"
	}
	return text
}

// openTaskEdit shows the detail view's edit form filled from the open task.
func (a *App) openTaskEdit() {
	t := a.tasks
	if t == nil || t.detail == nil {
		return
	}
	d := t.detail
	prio := ""
	if d.Priority != 0 {
		prio = strconv.Itoa(d.Priority)
	}
	tf := &taskForm{
		ID: d.ID, Revision: d.Revision, SpaceID: d.SpaceID, Deps: d.Deps,
		Title: d.Title, Body: d.Body, Acceptance: d.Acceptance, Priority: prio, Delivery: d.Delivery,
		AgentID: d.AgentID, Attachments: taskFormAttachmentsFrom(d.Attachments),
	}
	tf.titleSig = ui.NewSignal(tf.Title)
	tf.bodySig = ui.NewSignal(tf.Body)
	tf.acceptSig = ui.NewSignal(tf.Acceptance)
	tf.prioSig = ui.NewSignal(tf.Priority)
	tf.deliverySig = ui.NewSignal(deliveryChoiceLabel(tf.Delivery))
	tf.AgentSig = ui.NewSignal(a.agentLabel(t, tf.AgentID))
	t.tf = tf
	t.taskEdit = true
	a.refresh()
}

// closeTaskEdit leaves the edit form without saving.
func (a *App) closeTaskEdit() {
	t := a.tasks
	if t == nil {
		return
	}
	t.taskEdit = false
	t.tf = nil
	a.refresh()
}

// saveTaskEdit patches the open task in the background, then reloads the
// detail and list; failures keep the form with the server's message.
func (a *App) saveTaskEdit() {
	t := a.tasks
	if t == nil || t.tf == nil || t.tf.busy {
		return
	}
	tf := t.tf
	title := strings.TrimSpace(tf.Title)
	if title == "" {
		tf.err = S("tasks.edit.needTitle")
		a.toastErr(tf.err)
		a.refresh()
		return
	}
	prio := 0
	if v := strings.TrimSpace(tf.Priority); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			tf.err = S("tasks.edit.badPriority")
			a.toastErr(tf.err)
			a.refresh()
			return
		}
		prio = n
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		tf.err = S("tasks.noEnv")
		a.toastErr(tf.err)
		a.refresh()
		return
	}
	id := tf.ID
	atts := copyAttachments(tf.Attachments)
	patch := tasks.Task{
		ID: id, Revision: tf.Revision, SpaceID: tf.SpaceID, AgentID: tf.AgentID, Deps: tf.Deps,
		Title: title, Body: tf.Body, Acceptance: tf.Acceptance, Priority: prio, Delivery: tf.Delivery,
		Attachments: []tasks.TaskAttachment{},
	}
	tf.busy = true
	tf.err = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	timeout := 10 * time.Second
	for _, att := range atts {
		if att.ID == "" {
			timeout = 2 * time.Minute
			break
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		refs, uerr := uploadTaskAttachments(ctx, cl, atts)
		var err error
		if uerr != nil {
			err = uerr
		} else {
			patch.Attachments = refs
			_, err = cl.UpdateTask(ctx, patch)
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.tf != tf {
				return
			}
			if err != nil {
				tf.err = err.Error()
				a.toastErr(tf.err)
				tf.busy = false
				a.bump()
				return
			}
			cur.taskEdit = false
			cur.tf = nil
			a.openTaskDetail(id)
			a.refreshTasks()
		})
	}()
}

// closeTaskDetail returns from the detail view to the list.
func (a *App) closeTaskDetail() {
	t := a.tasks
	if t == nil {
		return
	}
	t.detailRev++
	t.duplicate = nil
	t.task = ""
	t.detail = nil
	t.runs = nil
	t.events = nil
	t.detailErr = ""
	t.actionErr = ""
	t.sessionHint = ""
	t.moveState = ""
	t.moveSig = nil
	t.detailTab = "activity"
	t.changes = nil
	t.changesErr = ""
	t.changesRev++
	t.resetPatch()
	a.refresh()
}

// taskAction asks once before running an action that stops work or changes a
// branch/remote in a way that is hard to undo.
func (a *App) taskAction(action string) {
	t := a.tasks
	if t == nil || t.busy || t.detail == nil {
		return
	}
	title, body, confirm, ok := taskActionConfirmation(action)
	if !ok {
		a.runTaskAction(action)
		return
	}
	tk := *t.detail
	a.confirm = confirmState{
		open:   true,
		title:  title,
		body:   taskNumberLabel(tk) + " · " + tk.Title + "\n" + body,
		action: confirm,
		onYes:  func() { a.runTaskAction(action) },
	}
	a.refresh()
}

// runTaskAction runs one state action on the open task and reloads it on success.
func (a *App) runTaskAction(action string) {
	t := a.tasks
	if t == nil || t.busy || t.detail == nil {
		return
	}
	id := t.detail.ID
	// Bind the action to the displayed run, not a newer one fetched on click.
	var candidate string
	if (action == "approve" || action == "merge") && len(t.runs) > 0 {
		d := t.runs[len(t.runs)-1].Delivery
		candidate = d.CandidateSHA
		if candidate == "" {
			candidate = d.SourceSHA
		}
	}
	var to tasks.State
	switch action {
	case "start", "retry", "reopen":
		to = tasks.StateQueued
	case "approve", "merge":
		to = tasks.StateDone
	case "stop":
		to = tasks.StateReview
	case "cancel":
		if t.detail.State == tasks.StateIntegrating {
			to = tasks.StateReview
		} else {
			to = tasks.StateCanceled
		}
	}
	var rollback func()
	if to != "" {
		rollback = a.optimisticTaskState(t, id, to)
	}
	t.detailRev++
	a.queueTaskCallWithRollback(taskActionCallTimeout(action), func(ctx context.Context, cl *tasks.Client) error {
		_, _, err := cl.TaskAction(ctx, id, action, candidate)
		return err
	}, func() {
		if t.open && t.task == id {
			a.reloadTaskDetail(id)
		}
	}, rollback)
}

// taskActionConfirmation names the dialog copy for an action that stops work
// or changes a branch/remote in a way that is hard to undo. Plain state moves
// do not need one.
func taskActionConfirmation(action string) (title, body, confirm string, ok bool) {
	switch action {
	case "stop":
		return S("tasks.confirm.stopTitle"), S("tasks.confirm.stopBody"), S("tasks.confirm.stopAction"), true
	case "cancel":
		return S("tasks.confirm.cancelTitle"), S("tasks.confirm.cancelBody"), S("tasks.confirm.cancelAction"), true
	case "merge":
		return S("tasks.confirm.mergeTitle"), S("tasks.confirm.mergeBody"), S("tasks.confirm.mergeAction"), true
	case "push":
		return S("tasks.confirm.pushTitle"), S("tasks.confirm.pushBody"), S("tasks.confirm.pushAction"), true
	}
	return "", "", "", false
}

// confirmTaskCancel asks once before moving a task to canceled, since its
// queued or running work will be stopped.
func (a *App) confirmTaskCancel(tk tasks.Task, onYes func()) {
	a.confirm = confirmState{
		open:   true,
		title:  S("tasks.confirm.cancelTitle"),
		body:   taskNumberLabel(tk) + " · " + tk.Title + "\n" + S("tasks.confirm.cancelBody"),
		action: S("tasks.confirm.cancelAction"),
		onYes:  onYes,
	}
	a.refresh()
}

func (a *App) runTaskMove(id, state string) {
	t := a.tasks
	if t == nil || t.busy || t.detail == nil || t.detail.ID != id || !taskMoveAllowed(t.detail.State, tasks.State(state)) {
		return
	}
	if state == string(tasks.StateDone) {
		a.taskAction("approve")
		return
	}
	prev, title := t.detail.State, taskNumberLabel(*t.detail)
	rollback := a.optimisticTaskState(t, id, tasks.State(state))
	t.detailRev++
	a.queueTaskCallWithRollback(taskCallTimeout, func(ctx context.Context, cl *tasks.Client) error {
		_, _, err := cl.TaskAction(ctx, id, "move", state)
		return err
	}, func() {
		if taskMoveAllowed(tasks.State(state), prev) && prev != tasks.StateDone {
			a.armTaskUndo(id, title, prev, tasks.State(state))
		}
		if t.open && t.task == id {
			a.reloadTaskDetail(id)
		}
	}, rollback)
}

// sendTaskFollowUp posts the detail view's bottom input with the chosen mode:
// a plain comment, a steer while running, a request_changes on review, or a
// followup that queues the agent again for a settled task.
func (a *App) sendTaskFollowUp() {
	t := a.tasks
	if t == nil || t.followUpBusy || t.detail == nil {
		return
	}
	submitted := t.followUp
	text := strings.TrimSpace(submitted)
	if text == "" {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.followUpErr = S("tasks.noEnv")
		t.followUpErrToast = true
		a.toastErr(t.followUpErr)
		a.refresh()
		return
	}
	id := t.detail.ID
	state := t.detail.State
	draft := t.followUpSig
	action := followActionFor(state)
	var rollback func()
	// A comment that starts another attempt moves the task back to the queue;
	// let the ring and state pill follow at once instead of waiting for the
	// server and a reread to land.
	switch state {
	case tasks.StateQueued, tasks.StateRunning, tasks.StateIntegrating:
	default:
		rollback = a.optimisticTaskState(t, id, tasks.StateQueued)
	}
	t.followUpBusy = true
	t.followUpErr = ""
	t.followUpErrToast = false
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		_, _, err := cl.TaskAction(ctx, id, action, text)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur != t {
				return
			}
			if cur.task != id || cur.followUpSig != draft {
				if err == nil {
					a.refreshTasks()
				} else {
					if rollback != nil {
						rollback()
					}
					a.toastErr(err.Error())
				}
				return
			}
			cur.followUpBusy = false
			if err != nil {
				if rollback != nil {
					rollback()
				}
				cur.followUpErr = err.Error()
				cur.followUpErrToast = true
				a.toastErr(cur.followUpErr)
				a.bump()
				return
			}
			cur.followUpErr = ""
			cur.followUpErrToast = false
			// The composer remains editable while the request is in flight.
			if cur.followUp == submitted {
				cur.followUp = ""
				if draft != nil {
					draft.Set("")
				}
			}
			a.bump()
			cur.forceRuns = true
			a.refreshTasks()
			if cur.open && cur.task == id {
				a.reloadTaskDetail(id)
			}
		})
	}()
}

// taskActionLabel names the one state action the detail view offers.
func (a *App) taskActionLabel(st tasks.State) string {
	switch st {
	case tasks.StateBacklog:
		return S("tasks.action.start")
	case tasks.StateQueued, tasks.StateRunning, tasks.StateIntegrating:
		return S("tasks.action.cancel")
	case tasks.StateReview:
		return S("tasks.action.approve")
	case tasks.StateBlocked:
		return S("tasks.action.retry")
	case tasks.StateDone, tasks.StateCanceled:
		return S("tasks.action.reopen")
	}
	return ""
}

func (a *App) taskStateColor(st tasks.State) s.Color {
	switch st {
	case tasks.StateDone:
		return a.pal.Done
	case tasks.StateRunning, tasks.StateIntegrating:
		return a.pal.Accent
	case tasks.StateReview:
		return a.pal.Working
	case tasks.StateBlocked:
		return a.pal.Danger
	default:
		return a.pal.Text3
	}
}

// taskStateLabel is the localized name of a task state, for pills and rows.
func (a *App) taskStateLabel(st tasks.State) string {
	return S("tasks.state." + string(st))
}

// taskStateOrder lists the states in lifecycle order for the filter chips.
var taskStateOrder = []tasks.State{
	tasks.StateBacklog, tasks.StateQueued, tasks.StateRunning, tasks.StateReview,
	tasks.StateIntegrating, tasks.StateDone, tasks.StateBlocked, tasks.StateCanceled,
}

// filteredTasks returns the tasks matching the chosen state and title query.
// t.list stays complete so the chip counts keep their totals.
func (a *App) filteredTasks(t *tasksOverview) []tasks.Task {
	q := strings.ToLower(strings.TrimSpace(t.query))
	out := make([]tasks.Task, 0, len(t.list))
	for _, tk := range t.list {
		switch {
		case t.filter == "needs":
			if !needsYou(tk) {
				continue
			}
		case t.filter != "" && string(tk.State) != t.filter:
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(tk.Title), q) && !strings.Contains(strings.ToLower(tk.ID), q) {
			continue
		}
		out = append(out, tk)
	}
	t.sortKey, t.sortDir = a.taskSort()
	sortTaskCardsBy(out, t.sortKey, t.sortDir)
	return out
}

// Task card ordering choices. The empty key keeps the existing stage/queue
// order; the others sort by one explicit dimension and a direction.
const (
	taskSortDefault  = ""
	taskSortID       = "id"
	taskSortCreated  = "created"
	taskSortUpdated  = "updated"
	taskSortPriority = "priority"
)

var taskSortOptions = []string{taskSortDefault, taskSortID, taskSortCreated, taskSortUpdated, taskSortPriority}

func validTaskSortKey(key string) bool {
	for _, opt := range taskSortOptions {
		if key == opt {
			return true
		}
	}
	return false
}

func normalizeTaskSortDir(dir string) string {
	if dir == "asc" {
		return "asc"
	}
	return "desc"
}

// taskSort reads the saved ordering from settings. An empty key is the default
// stage/queue order; an invalid saved key falls back to it.
func (a *App) taskSort() (key, dir string) {
	dir = "desc"
	if a.settings == nil {
		return "", dir
	}
	st := a.settings.Get()
	if validTaskSortKey(st.TasksSort) {
		key = st.TasksSort
	}
	return key, normalizeTaskSortDir(st.TasksSortDir)
}

// setTaskSort saves the chosen ordering and repaints the task view.
func (a *App) setTaskSort(key, dir string) {
	if a.settings == nil {
		return
	}
	if !validTaskSortKey(key) {
		key = taskSortDefault
	}
	dir = normalizeTaskSortDir(dir)
	if err := a.settings.Update(func(st *store.Settings) {
		st.TasksSort = key
		st.TasksSortDir = dir
	}); err != nil {
		a.toastErr(err.Error())
		return
	}
	if a.tasks != nil {
		a.tasks.sortKey, a.tasks.sortDir = key, dir
		a.taskBulkReset(a.tasks)
	}
	a.refresh()
}

func sortTaskCards(out []tasks.Task) {
	// Grouping happens in the view. Keep queue order identical to dispatch;
	// a visual rank in any other stage never changes execution order.
	sort.SliceStable(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if (x.State == tasks.StateQueued) != (y.State == tasks.StateQueued) {
			return x.State == tasks.StateQueued
		}
		if x.State == tasks.StateQueued {
			return tasks.QueueLess(x, y)
		}
		return x.StageRank < y.StageRank
	})
}

// sortTaskCardsBy orders cards by an explicit dimension. The sort is stable,
// so equal values keep the server's order; unknown timestamps always sit last
// whichever direction is chosen.
func sortTaskCardsBy(out []tasks.Task, key, dir string) {
	if key == "" || !validTaskSortKey(key) {
		sortTaskCards(out)
		return
	}
	desc := normalizeTaskSortDir(dir) == "desc"
	sort.SliceStable(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if key == taskSortCreated || key == taskSortUpdated {
			tx, ty := x.CreatedAt, y.CreatedAt
			if key == taskSortUpdated {
				tx, ty = x.UpdatedAt, y.UpdatedAt
			}
			if tx.IsZero() != ty.IsZero() {
				return !tx.IsZero()
			}
		}
		c := compareTaskCards(x, y, key)
		if c == 0 {
			return false
		}
		if desc {
			return c > 0
		}
		return c < 0
	})
}

func compareTaskCards(x, y tasks.Task, key string) int {
	switch key {
	case taskSortID:
		if c := cmp.Compare(x.Number, y.Number); c != 0 {
			return c
		}
		return strings.Compare(x.ID, y.ID)
	case taskSortCreated:
		return compareTaskTime(x.CreatedAt, y.CreatedAt)
	case taskSortUpdated:
		return compareTaskTime(x.UpdatedAt, y.UpdatedAt)
	case taskSortPriority:
		if c := cmp.Compare(x.Priority, y.Priority); c != 0 {
			return c
		}
		return strings.Compare(x.ID, y.ID)
	}
	return 0
}

func compareTaskTime(x, y time.Time) int {
	switch {
	case x.Before(y):
		return -1
	case x.After(y):
		return 1
	default:
		return 0
	}
}

// needsYou reports whether a task is waiting on a person: blocked or in review.
func needsYou(tk tasks.Task) bool {
	return tk.State == tasks.StateBlocked || tk.State == tasks.StateReview
}

// taskAgentChoices are the agent kinds offered as suggestions in the space form.
var taskAgentChoices = []string{"claude", "codex", "pi", "dsh", "acp", "hermes"}

// agentKinds are the kinds a configured agent may run.
var agentKinds = []string{"pi", "codex", "claude", "dsh", "acp", "hermes"}

// tfAgentID is the agent assigned in the open task edit form.
func (t *tasksOverview) tfAgentID() string {
	if t.tf == nil {
		return ""
	}
	return t.tf.AgentID
}

// taskAgentByID finds one listed agent.
func (a *App) taskAgentByID(t *tasksOverview, id string) (tasks.Agent, bool) {
	if t == nil || id == "" {
		return tasks.Agent{}, false
	}
	for _, ag := range t.agents {
		if ag.ID == id {
			return ag, true
		}
	}
	return tasks.Agent{}, false
}

// agentOptionIDs are the assignable agents as ids, "" first for space default.
func (a *App) agentOptionIDs(t *tasksOverview) []string {
	ids := []string{""}
	if t != nil {
		for _, ag := range t.agents {
			if ag.ID != "" {
				ids = append(ids, ag.ID)
			}
		}
	}
	return ids
}

// agentLabel is the display name for an assigned agent id.
func (a *App) agentLabel(t *tasksOverview, id string) string {
	if id == "" {
		return S("tasks.agent.none")
	}
	if ag, ok := a.taskAgentByID(t, id); ok {
		if ag.Name != "" {
			return ag.Name
		}
		return ag.ID
	}
	return id
}

// agentOptionLabels are the combobox labels matching agentOptionIDs.
func (a *App) agentOptionLabels(t *tasksOverview) []string {
	ids := a.agentOptionIDs(t)
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = a.agentLabel(t, id)
	}
	return out
}

// agentIDByLabel maps a combobox's shown label back to the agent id.
func (a *App) agentIDByLabel(t *tasksOverview, shown string) (string, bool) {
	for _, id := range a.agentOptionIDs(t) {
		if a.agentLabel(t, id) == shown {
			return id, true
		}
	}
	return "", false
}

// tasksToolbarHeight is the shared height of the desktop task toolbar's pill
// controls: filter chips, the sort trigger and the board-display trigger.
const tasksToolbarHeight float32 = 32

// tasksToolbarPill is one pill-shaped control of the desktop task toolbar.
// Filter chips and the sort/display triggers share one shape, fill and type so
// the row reads as a set of peer buttons instead of a chip row beside a text
// field.
func (a *App) tasksToolbarPill(accessible, text, iconName string, active bool) ui.Element {
	ink, bg, hover, press := a.pal.Text2, a.pal.tasksCardFill(), a.pal.tasksCardHoverFill(), a.pal.tasksCardPressFill()
	if active {
		ink, bg, hover, press = a.pal.AccentText, a.pal.AccentTint, a.pal.AccentTint, a.pal.AccentTint
	}
	b := ui.ButtonBase().Style(
		s.Height(tasksToolbarHeight), s.MinHeight(tasksToolbarHeight),
		s.Padding(0, Space12), s.Gap(Space4), s.Radius(RadiusPill),
		s.Background(bg), s.Hover(s.Background(hover)), s.Pressed(s.Background(press)),
		ui.Animate(colourTransition()),
	).Label(accessible)
	b.FocusRing(true)
	b.Children(func() {
		if iconName != "" {
			ui.Icon(icon(iconName)).Style(s.Width(12), s.Height(12), s.TextColor(ink), s.NoShrink(true))
		}
		ui.Text(text).Style(s.FontSize(FontLabel), s.FontWeight(s.Medium), s.TextColor(ink), s.SingleLine(true), s.NoShrink(true))
	})
	return b
}

// tasksChip is a pill that reads as one choice among a row of them.
func (a *App) tasksChip(label string, active bool, onClick func()) {
	b := a.tasksToolbarPill(label, label, "", active)
	b.OnClick(onClick)
}

// tasksPageView is the Tasks screen: a full page on both desktop and phone,
// with a header bar over the content the signature keys.
func (a *App) tasksPageView() {
	// Phones show Tasks as their own full screen. Desktops draw it as a large
	// floating window over whatever page is underneath, so opening and closing
	// it leaves that page exactly as it was.
	if !a.phone() {
		a.tasksWindowView()
		return
	}
	outer := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill))
	outer.Style(s.Background(a.pal.conversationCanvas()))
	outer.Children(func() {
		a.tasksPageContent()
	})
}

// tasksZoomDuration and tasksZoomEase time the desktop window's zoom from
// the sidebar entry into its floating frame and back. The curve starts fast
// and settles slowly, as a phone's app-open transition does, and opening and
// closing share it so both directions feel like one motion.
const tasksZoomDuration = 300 * time.Millisecond

var tasksZoomEase = ui.CubicBezier(.2, .8, .3, 1)

// captureTasksTrigger records where the sidebar Tasks entry last showed, so
// the window can grow out of that box and, when closed, shrink back into it.
func (a *App) captureTasksTrigger() {
	if a.tasksTrigger.Valid() {
		if r := a.tasksTrigger.Bounds(); r.W > 0 && r.H > 0 {
			a.tasksTriggerRect = r
			return
		}
	}
	if a.tasksTriggerRect.W <= 0 || a.tasksTriggerRect.H <= 0 {
		a.tasksTriggerRect = ui.Rect{W: 96, H: a.actionSize()}
	}
}

// tasksTriggerBounds is the entry's box in a window h DIPs tall. The entry is
// pinned to the bottom-left corner, so a resize while the window is open
// still lands the zoom on the right spot.
func (a *App) tasksTriggerBounds(h float32) ui.Rect {
	r := a.tasksTriggerRect
	if r.W <= 0 {
		r.W = 96
	}
	if r.H <= 0 {
		r.H = a.actionSize()
	}
	r.X = Space12
	r.Y = h - (paneInset + Space4 + a.actionSize() + Space8) - r.H
	return r
}

// tasksZoomPose is the pose that puts a window at its resting box (x0, y0,
// pw, ph) into the entry's box, scaled from the top-left corner so it grows
// to the right and up out of the sidebar.
func tasksZoomPose(from ui.Rect, x0, y0, pw, ph float32) s.Transform {
	sx, sy := float32(1), float32(1)
	if pw > 0 {
		sx = max(from.W/pw, 0.001)
	}
	if ph > 0 {
		sy = max(from.H/ph, 0.001)
	}
	return s.Transform{
		X: from.X - x0, Y: from.Y - y0,
		ScaleX: sx, ScaleY: sy,
		OriginX: s.Frac(0), OriginY: s.Frac(0),
	}
}

// tasksWindowProportions is the desktop Tasks floating window's resting size:
// nine tenths of the app window in each direction, capped on very large
// displays so the board and its glass shell stay a readable pane instead of
// stretching across a 4K monitor.
const (
	tasksWindowWidthRatio  float32 = 0.9
	tasksWindowHeightRatio float32 = 0.9
	tasksWindowMaxWidth    float32 = 1760
	tasksWindowMaxHeight   float32 = 1100
)

// tasksWindowWidth is the floating Tasks window width for an app window w.
func tasksWindowWidth(w float32) float32 {
	if w <= 0 {
		return 0
	}
	return min(w*tasksWindowWidthRatio, tasksWindowMaxWidth)
}

// tasksWindowSize is the floating Tasks window's width and height for an app
// window w by h, centred by the caller.
func tasksWindowSize(w, h float32) (pw, ph float32) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	return tasksWindowWidth(w), min(h*tasksWindowHeightRatio, tasksWindowMaxHeight)
}

// tasksWindowView draws the desktop floating window at tasksWindowSize.
// Recompute the panel and scrim together on resize.
//
// The zoom between the sidebar entry and the resting window scales a light
// schematic of the Tasks page rather than the page itself: the real content is
// built only once the zoom settles, so no frame lays out or scales the whole
// board, list and drawer. Closing mounts the same schematic on its own
// non-modal layer so the sidebar entry is already back and clickable while the
// window shrinks away.
func (a *App) tasksWindowView() {
	type windowKey struct {
		mode string
		size ui.Size
	}
	ui.DynamicOn(func() windowKey {
		a.rev.Get()
		if a.tasks == nil || a.phone() {
			return windowKey{}
		}
		switch {
		case a.tasks.open:
			return windowKey{mode: "open", size: ui.Current().Size().Get()}
		case a.tasksClosing:
			return windowKey{mode: "closing", size: ui.Current().Size().Get()}
		}
		return windowKey{}
	}, func(key windowKey) {
		w, h := key.size.Width, key.size.Height
		if key.mode == "" || w <= 0 || h <= 0 {
			return
		}
		pw, ph := tasksWindowSize(w, h)
		x0, y0 := (w-pw)/2, (h-ph)/2
		from := a.tasksTriggerBounds(h)
		animateOpen := a.tasksOpenAnim
		a.tasksOpenAnim = false
		reduce := ui.Untrack(ui.Current().Preferences).ReduceMotion
		zoom := ui.Animation{Duration: tasksZoomDuration, Ease: tasksZoomEase}
		closing := key.mode == "closing"
		start := float32(1)
		if animateOpen && !closing {
			start = 0
		}
		progress := ui.NewAnimated(start, zoom)
		if animateOpen && !closing {
			progress.Set(1)
		} else if closing {
			progress.Set(0)
		}
		if closing {
			ui.Watch(func() bool { return progress.Settled() }, func(settled, _ bool) {
				if settled && progress.Target() == 0 {
					a.tasksClosing = false
					a.bump()
				}
			})
		}
		scrimColor := s.RGBA(0, 0, 0, .32)
		if a.pal.isLight() {
			scrimColor = s.RGBA(255, 255, 255, .22)
		}
		zoomWin := func(children func()) ui.Element {
			win := ui.Column().Style(
				s.Position(s.Absolute), s.Left(x0), s.Top(y0), s.Width(pw), s.Height(ph),
				// The pose is around the window's own top-left corner, so it
				// grows rightward and upward out of the entry.
				s.Origin(0, 0),
			)
			if !reduce {
				win = win.Style(ui.LivePose(func() s.Transform {
					return tasksZoomTransform(progress.Get(), from, x0, y0, pw, ph)
				}))
			}
			win.Children(children)
			return win
		}
		// The window shell is the glass; behind it a plain scrim only dims the
		// page so the board keeps its contrast. Skipping a second full-window
		// blur here keeps the backdrop cheap: the glass material does the frost.
		scrim := func() ui.Element {
			box := ui.Box().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.Background(scrimColor),
			).IgnoreInput(true)
			return box.Style(ui.LiveOpacity(func() float32 { return progress.Get() }))
		}
		// While the window zooms, its corner radius is divided by the pose's
		// scale so the rounded corner keeps its on-screen size instead of
		// shrinking with the window, which left the first and last frames
		// looking square. The zooming skeleton is inset from the edges and
		// the glass material already rounds its own shell, so the moving panel
		// skips Overflow(Clip): a rounded clip under a scale pose makes the GPU
		// renderer rasterize a full-window mask every frame.
		panelBase := []s.Attr{
			s.Width(s.Fill), s.Height(s.Fill), s.Gap(0),
		}
		zoomRadius := func() float32 {
			return tasksZoomRadius(progress.Get(), from, x0, y0, pw, ph)
		}
		zoomPanelStyle := func() []s.Attr {
			return append(append([]s.Attr{}, panelBase...), s.Radius(zoomRadius))
		}
		settledPanelStyle := func() []s.Attr {
			return append(append([]s.Attr{}, panelBase...), s.Radius(RadiusPanel), s.Overflow(s.Clip))
		}
		if closing {
			ui.Overlay(func() {
				scrim()
				win := zoomWin(func() {
					panel := ui.Column().Style(zoomPanelStyle()...).Material(a.pal.tasksWindowGlass()).Role(ui.RoleDialog).Label(S("tasks.title"))
					panel.Style(s.Shadow(s.BoxShadow{}))
					panel.Children(func() {
						a.tasksZoomSkeleton()
					})
				})
				win.IgnoreInput(true)
			})
			return
		}
		ui.Overlay(func() {
			scrim()
			// The window's frame holds the panel and the detail drawer, so the
			// whole floating window zooms out of the sidebar entry and back.
			win := zoomWin(func() {
				ui.DynamicOn(func() bool {
					return progress.Settled()
				}, func(settled bool) {
					style := zoomPanelStyle()
					if settled {
						style = settledPanelStyle()
					}
					panel := ui.Column().Style(style...).Material(a.pal.tasksWindowGlass()).Role(ui.RoleDialog).Label(S("tasks.title"))
					panel.Style(s.Shadow(s.BoxShadow{}))
					panel.Children(func() {
						if !settled {
							a.tasksZoomSkeleton()
							return
						}
						a.tasksPageContent()
					})
					if !settled {
						return
					}
					ui.DynamicOn(func() string {
						a.rev.Get()
						t := a.tasks
						if t == nil || t.task == "" {
							return ""
						}
						// Key the drawer shell by the open task, not the whole
						// tasks signature: a poll must not remake the detail and
						// drop the follow-up composer's text client mid-composition.
						return t.task
					}, func(key string) {
						if key == "" {
							return
						}
						t := a.tasks
						if t == nil {
							return
						}
						// The drawer covers the whole floating window, header included,
						// so no strip of the board stays visible above it. The area
						// behind the drawer closes it, the way a popover dismisses:
						// the rest of the window is covered by a scrim, and the drawer
						// floats over that.
						ui.Box().Style(
							s.Position(s.Absolute), s.Left(0), s.Width(pw),
							s.Top(0), s.Height(ph),
							s.ZIndex(19),
						).OnClick(func() { a.closeTaskDetail() })
						a.tasksDrawerSig = ui.NewSignal(a.tasksDrawerWidth())
						handleW := float32(6)
						if pw < tasksDrawerMin+tasksDrawerListMin {
							handleW = 0
						}
						ui.Row().Style(
							s.Position(s.Absolute),
							s.Left(func() float32 { return pw - a.tasksDrawerWidthNow() - handleW }),
							s.Top(0), s.Height(ph),
							s.Width(func() float32 { return a.tasksDrawerWidthNow() + handleW }),
							s.ZIndex(20), s.Align(s.Stretch),
						).Children(func() {
							if handleW > 0 {
								a.tasksDrawerHandle()
							}
							ui.Column().Style(
								s.Grow(1), s.MinWidth(0), s.Padding(Space16, 0, Space16, Space16), s.Gap(Space12),
								s.Radius(RadiusPanel), s.Shadow(s.BoxShadow{}),
								s.MinHeight(0), s.Height(s.Fill),
							).Material(a.pal.tasksDrawerGlass()).Selectable().Children(func() {
								// Selectable makes the panel take its own blank
								// clicks and share one text selection, so only a
								// click outside it reaches the dismiss layer below.
								a.tasksDetailPanel(t)
							})
						})
					})
				})
			})
			win.Modal()
			// The scrim around the window closes it: a click that lands
			// outside the panel is a click on the page behind it.
			a.tasksWindowDismissStrips(w, h, pw, ph)
			// The drag ghost floats over everything in the window, the detail
			// drawer included: it is the thing the pointer is holding.
			ui.Box().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.ZIndex(25),
			).Ref(&a.taskGhost).IgnoreInput(true).DrawOver(func(p *ui.Painter, r ui.Rect) {
				a.paintTaskDragGhost(p)
			})
		})
	})
}

// tasksZoomTransform places the window partway between the sidebar entry and
// its resting box: progress 0 puts it in the entry, 1 leaves it untouched.
func tasksZoomTransform(progress float32, from ui.Rect, x0, y0, pw, ph float32) s.Transform {
	progress = min(max(progress, 0), 1)
	start := tasksZoomPose(from, x0, y0, pw, ph)
	return s.Transform{
		X:       start.X * (1 - progress),
		Y:       start.Y * (1 - progress),
		ScaleX:  start.ScaleX + (1-start.ScaleX)*progress,
		ScaleY:  start.ScaleY + (1-start.ScaleY)*progress,
		OriginX: s.Frac(0), OriginY: s.Frac(0),
	}
}

// tasksZoomRadius is the window panel's corner radius during the zoom, in the
// window's unscaled DIPs. The pose scales the panel, so a fixed RadiusPanel
// would scale down with it: at the entry end of the motion (ScaleX/ScaleY
// around 0.05) the corner drew under a pixel tall and the window read as a
// sharp rectangle. This divides a target on-screen radius, easing from the
// entry's pill radius to RadiusPanel, by the pose's smaller scale, and keeps
// it within half the window's short side.
func tasksZoomRadius(progress float32, from ui.Rect, x0, y0, pw, ph float32) float32 {
	progress = min(max(progress, 0), 1)
	entry := from.H / 2
	if entry <= 0 {
		entry = RadiusPanel
	}
	want := entry + (RadiusPanel-entry)*progress
	pose := tasksZoomTransform(progress, from, x0, y0, pw, ph)
	scale := min(pose.ScaleX, pose.ScaleY)
	if scale <= 0 {
		return RadiusPanel
	}
	r := want / scale
	if half := min(pw, ph) / 2; half > 0 {
		r = min(r, half)
	}
	return max(r, 0)
}

// tasksZoomSkeleton is the light stand-in shown while the window zooms: the
// header, the sidebar and a board of blocks, cheap enough to scale every frame
// where the real page would stutter.
func (a *App) tasksZoomSkeleton() {
	fill := a.pal.Elevated
	soft := a.pal.Elevated.Alpha(.62)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(0)).Children(func() {
		ui.Row().Style(
			s.Padding(Space12, Space16, Space16, Space16), s.Gap(Space12),
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch),
		).Children(func() {
			ui.Column().Style(
				s.Width(190), s.NoShrink(true), s.Padding(Space12), s.Gap(Space8),
				s.Radius(RadiusCard), s.Background(a.pal.tasksSidebarWell().tint),
				s.Shadow(a.pal.tasksSidebarWellShadows()),
			).Children(func() {
				for _, pct := range []float32{72, 48, 58, 44, 66, 50} {
					ui.Box().Style(s.Width(s.Percent(pct)), s.Height(12), s.Radius(6), s.Background(soft))
				}
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Padding(Space12), s.Gap(Space12)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(Space8), s.Align(s.Center)).Children(func() {
					ui.Text(S("tasks.title")).Style(
						s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(a.pal.Text),
						s.NoShrink(true), s.SingleLine(true),
					)
					ui.Box().Style(s.Grow(1))
					ui.Box().Style(s.Width(76), s.Height(26), s.Radius(RadiusPill), s.Background(fill))
					ui.Box().Style(s.Width(24), s.Height(24), s.Radius(12), s.Background(soft))
					ui.Box().Style(s.Width(24), s.Height(24), s.Radius(12), s.Background(soft))
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(Space8), s.Align(s.Center)).Children(func() {
					for _, w := range []float32{56, 66, 52, 60} {
						ui.Box().Style(s.Width(w), s.Height(20), s.Radius(RadiusPill), s.Background(soft))
					}
				})
				ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(Space12), s.Align(s.Stretch)).Children(func() {
					for col := range 3 {
						ui.Column().Style(
							s.Grow(1), s.MinWidth(0), s.Gap(Space8), s.Padding(Space8),
							s.Radius(RadiusCard), s.Background(a.pal.tasksLaneFill()),
						).Children(func() {
							ui.Box().Style(s.Width(s.Percent(46)), s.Height(12), s.Radius(6), s.Background(fill))
							cards := 2
							if col == 1 {
								cards = 3
							}
							for range cards {
								ui.Column().Style(
									s.Width(s.Fill), s.Padding(Space8), s.Gap(Space4),
									s.Radius(RadiusControl), s.Background(fill),
								).Children(func() {
									ui.Box().Style(s.Width(s.Percent(74)), s.Height(9), s.Radius(4), s.Background(soft))
									ui.Box().Style(s.Width(s.Percent(52)), s.Height(9), s.Radius(4), s.Background(soft))
								})
							}
						})
					}
				})
			})
		})
	})
}

// tasksFormDialog floats a form over the Tasks window on desktop instead of
// swapping the page for it: the list and the matched ticket stay in sight,
// and the form is a card of a comfortable size rather than a full page.
// Its key carries only which form is open (and which task, for an edit):
// field values, selections and busy/error notices are bound or dynamic inside
// the card, so typing or choosing an option never rebuilds it around the
// cursor and drops the platform text client / input method composition.
func (a *App) tasksFormDialog() {
	ui.DynamicOn(func() string {
		a.rev.Get()
		t := a.tasks
		if a.phone() || t == nil || !t.open {
			return ""
		}
		switch {
		case t.creating:
			return "c"
		case t.taskEdit && t.detail != nil:
			return "t|" + t.detail.ID
		case t.agentEdit != "" && t.af != nil:
			return agentFormDialogKey(t.af, t.agentModelsFor, len(t.agentModels))
		case t.spaceEdit != "" && t.sf != nil:
			return spaceFormDialogKey(t.sf)
		}
		return ""
	}, func(key string) {
		if key == "" {
			return
		}
		w, h := windowSize()
		if w <= 0 || h <= 0 {
			return
		}
		t := a.tasks
		kind := key[:1]
		title := S("tasks.new")
		width := float32(560)
		height := min(float32(560), h*0.80)
		switch kind {
		case "t":
			title = S("tasks.edit")
		case "s":
			width = 620
			height = min(float32(760), h*0.86)
			if t.spaceEdit == "new" {
				title = S("tasks.spaces.new")
			} else {
				title = S("tasks.spaces.edit")
			}
		case "a":
			width = 580
			height = min(float32(680), h*0.84)
			if t.agentEdit == "new" {
				title = S("tasks.agents.new")
			} else {
				title = S("tasks.edit")
			}
		}
		ui.Overlay(func() {
			// The board behind is already glass: a plain scrim keeps the form
			// readable without a second full-window blur.
			back := a.overlayBackBlur(true, false)
			back.Children(func() {
				panel := ui.Column().Style(
					s.Width(min(width, w-64)), s.Height(height),
					s.Radius(RadiusPanel), s.Padding(Space16), s.Gap(Space12),
					s.Overflow(s.Clip),
				).Role(ui.RoleDialog).Label(title)
				a.floatingSurface(panel, a.pal.tasksDialogGlass())
				panel.Children(func() {
					ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0))
						closeBtn := bareIconSquare("close", S("tasks.close"), a.actionSize())
						closeBtn.OnClick(func() { a.closeTasksForm() })
					})
					ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
						switch kind {
						case "c":
							a.taskCreateForm(t)
						case "t":
							a.taskEditForm(t)
						case "s":
							a.tasksSpaceForm(t)
						case "a":
							a.tasksAgentForm(t)
						}
					})
				})
			})
		})
	})
}

// spaceFormDialogKey names the open space form. Non-typing parts that change
// asynchronously (folder browser, repository inspection, branches, model
// catalog, assigned agent) live in small DynamicOn regions inside the form, so
// they update without remaking the whole card and dropping focused inputs /
// the input method's composition.
func spaceFormDialogKey(sf *spaceForm) string {
	if sf == nil {
		return ""
	}
	return "s|" + sf.ID
}

// agentFormDialogKey names the open agent form. Its fields and selections are
// signals, so the card stays mounted while values and catalogs change.
func agentFormDialogKey(af *agentForm, modelsFor string, models int) string {
	if af == nil {
		return ""
	}
	return "a|" + af.ID
}

// closeTasksForm dismisses whichever form is floating over the window.
func (a *App) closeTasksForm() {
	t := a.tasks
	if t == nil {
		return
	}
	switch {
	case t.creating:
		a.closeTaskCreate()
	case t.taskEdit:
		a.closeTaskEdit()
	case t.agentEdit != "":
		a.closeAgentForm()
	case t.spaceEdit != "":
		a.closeSpaceForm()
	}
}

// tasksPageContent is the page body. Its shell is keyed by the screen or form
// it shows, not by polling data or typed field values: each screen updates its
// own dynamic regions, so a refresh (or a keyboard resize) never remakes the
// page under a focused input or drops its text client / IME composition.
func (a *App) tasksPageContent() {
	ui.DynamicOn(func() string {
		a.rev.Get()
		t := a.tasks
		if t == nil {
			return ""
		}
		if a.phone() {
			switch {
			case t.spaceEdit != "":
				return "phone-space|" + t.spaceEdit
			case t.agentEdit != "":
				return "phone-agent|" + t.agentEdit
			case t.creating:
				return "phone-create|" + string(t.env) + "|" + t.space
			case t.task != "" && t.taskEdit:
				return "phone-edit|" + t.task
			case t.task != "":
				return "phone-detail|" + t.task
			case t.managing:
				return "phone-manage|" + string(t.env)
			default:
				return "phone-home|" + string(t.env) + "|" + t.space
			}
		}
		return "desktop"
	}, func(key string) {
		if key == "" {
			return
		}
		a.tasksPageBody()
	})
}

// tasksPageBody pads the page content and leaves room for the phone dock.
func (a *App) tasksPageBody() {
	padX, top, bottom := float32(Space16), float32(Space12), float32(Space16)
	if a.phone() {
		// Phone task pages own their insets: the section frames below are the
		// only gutters, so the list, board and detail get the full width and
		// height instead of paying the desktop page padding twice.
		ui.Column().Style(
			s.Gap(0), s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		).Children(func() {
			a.tasksBody()
		})
		return
	}
	ui.Column().Style(
		s.Padding(top, padX, bottom, padX), s.Gap(Space12), s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	).Children(func() {
		a.tasksBody()
	})
}

func (a *App) tasksSignature() string {
	t := a.tasks
	if t == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s|%t/%t|%s|%s|%t|%s|%s|%s|%t/%t/%s|%t|%s|%s|", t.env, t.space, t.loading && !t.loaded, t.loaded, t.err, t.task, t.busy, t.actionErr, t.sessionHint, t.detailErr, t.creating, t.createBusy, t.createErr, t.taskEdit, t.filter, effectiveTasksView(t.view))
	fmt.Fprintf(&b, "fu:%t:%s|", t.followUpBusy, t.followUpErr)
	fmt.Fprintf(&b, "dh:%d|", a.taskDragHintSeq)
	fmt.Fprintf(&b, "u:%d|", a.taskUndoSeq)
	bulkIDs := make([]string, 0, len(t.bulkSel))
	for id, on := range t.bulkSel {
		if on {
			bulkIDs = append(bulkIDs, id)
		}
	}
	sort.Strings(bulkIDs)
	fmt.Fprintf(&b, "bulk:%s:%s|", t.bulkGroup, strings.Join(bulkIDs, ","))
	if a.settings != nil {
		st := a.settings.Get()
		fmt.Fprintf(&b, "side:%t:%t:%s:%s|", st.TasksSpacesCollapsed, st.TasksAgentsCollapsed,
			strings.Join(st.TasksSpaceOrder, ","), strings.Join(st.TasksAgentOrder, ","))
		fmt.Fprintf(&b, "bcols:%s|", strings.Join(st.TasksBoardColumns, ","))
		fmt.Fprintf(&b, "tsort:%s:%s|", st.TasksSort, st.TasksSortDir)
	}
	if t.host != nil {
		fmt.Fprintf(&b, "h:%t:%d:%d:%d|", t.host.Paused, t.host.Active, t.host.Queued, t.host.Review)
	}
	fmt.Fprintf(&b, "hb:%t:%s|", t.hostBusy, t.hostErr)
	fmt.Fprintf(&b, "hy:%t:%s:%d|", t.hygieneLoading, t.hygieneErr, len(t.hygieneResults))
	if t.tf != nil {
		fmt.Fprintf(&b, "tf:%t:%s|", t.tf.busy, t.tf.err)
	}
	fmt.Fprintf(&b, "ag:%t:%s|", t.agentsBusy, t.agentEdit)
	if t.af != nil {
		fmt.Fprintf(&b, "af:%s:%t:%s|", t.af.ID, t.af.busy, t.af.err)
	}
	fmt.Fprintf(&b, "m:%t:%s:%s:%s|", t.managing, t.spaceEdit, t.delID, t.spaceErr)
	if t.sf != nil {
		fmt.Fprintf(&b, "f:%t:%s:%t:%s:%t:%s:%t:%s:%d|",
			t.sf.busy, t.sf.err, t.sf.picking, t.sf.listDir, t.sf.listBusy, t.sf.listErr,
			t.sf.inspectBusy, t.sf.inspectErr, len(t.sf.branches))
		if t.sf.repo != nil {
			fmt.Fprintf(&b, "repo:%t:%s;", t.sf.repo.IsRepo, t.sf.repo.Branch)
		}
		if t.sf.listing != nil {
			for _, e := range t.sf.listing.Entries {
				fmt.Fprintf(&b, "l:%s:%t;", e.Name, e.IsRepo)
			}
		}
	}
	fmt.Fprintf(&b, "dt:%s:%s:%s:%s:%d:%s|", t.detailTab, t.diffMode, t.changesErr, t.patchPath, t.patchVersion, t.patchErr)
	fmt.Fprintf(&b, "history:%s:%d:%s:%d:%t|", t.eventFilter, t.earlierEvents, t.expandedRun, t.expandedEvent, t.patchLoaded)
	if t.changes != nil {
		c := t.changes
		fmt.Fprintf(&b, "ch:%t:%s:%s:%t:%s:%d:%d|", c.Git, c.Branch, c.Integration, c.Truncated, c.Note, len(c.Files), len(c.Commits))
		for _, f := range c.Files {
			fmt.Fprintf(&b, "cf:%s:%s:%d:%d;", f.Path, f.Status, f.Additions, f.Deletions)
		}
		for _, cm := range c.Commits {
			fmt.Fprintf(&b, "cc:%s:%s;", cm.SHA, cm.Subject)
		}
	}
	if t.detail != nil {
		fmt.Fprintf(&b, "why:%s:%s|", t.detailExplain.BlockedReason, strings.Join(t.detailExplain.DepsBlocking, ","))
		fmt.Fprintf(&b, "d:%s:%s:%d;", t.detail.ID, t.detail.State, t.detail.Revision)
		fmt.Fprintf(&b, "tu:%t:", !t.usageExpanded)
		if u := t.detail.Usage; u != nil {
			fmt.Fprintf(&b, "%d/%d/%d/%d/%d", u.Input, u.Output, u.CacheRead, u.CacheWrite, u.Reasoning)
		}
		if c := t.detail.UsageCostUSD; c != nil {
			fmt.Fprintf(&b, ":%.6f", *c)
		}
		b.WriteByte('|')
	}
	for _, r := range t.runs {
		fmt.Fprintf(&b, "r:%s:%s:%s:%s:%t:%t:%s:%s;", r.ID, r.State, r.Delivery.CandidateSHA, r.Delivery.Integration, r.Delivery.BranchPushed, r.Delivery.Pushed, r.Workspace.WorkspaceID, r.Delivery.Note)
	}
	if n := len(t.events); n > 0 {
		fmt.Fprintf(&b, "v:%d:%d;", n, t.events[n-1].Seq)
	}
	for _, e := range a.usableTaskEnvs() {
		fmt.Fprintf(&b, "e:%s:%s;", e.Source, e.Name)
	}
	for _, e := range a.taskEnvs() {
		c := a.taskCaps[e.Source]
		fmt.Fprintf(&b, "c:%s:%t:%t:%s;", e.Source, c.Checked, c.OK, c.Hostname)
	}
	for _, sp := range t.spaces {
		fmt.Fprintf(&b, "s:%s:%s:%d;", sp.ID, sp.Name, sp.Running)
	}
	for _, ag := range t.agents {
		fmt.Fprintf(&b, "ag:%s:%s:%s;", ag.ID, ag.Name, ag.Kind)
	}
	fmt.Fprintf(&b, "ib:%d:%t:%d:%s|", t.inboxCounts.Open, t.inboxBusy, len(t.inbox), t.inboxErr)
	byKind := make([]string, 0, len(t.inboxCounts.ByKind))
	for k := range t.inboxCounts.ByKind {
		byKind = append(byKind, k)
	}
	sort.Strings(byKind)
	for _, k := range byKind {
		fmt.Fprintf(&b, "ibk:%s:%d;", k, t.inboxCounts.ByKind[k])
	}
	for _, it := range t.inbox {
		fmt.Fprintf(&b, "i:%s:%s:%t;", it.ID, it.Kind, it.Read)
	}
	for _, tk := range t.list {
		ex, known := t.explain[tk.ID]
		if known {
			b.WriteString("ex:")
		}
		fmt.Fprintf(&b, "t:%s:%s:%s:%d:%d:%d:%d:%t:%s:%s;", tk.ID, tk.State, tk.Title, tk.Number, tk.Position, tk.StageRank, tk.Priority, tk.HasChanges, t.lastReply[tk.ID], ex.BlockedReason)
		if run, ok := t.queueRuns[tk.ID]; ok {
			fmt.Fprintf(&b, "run:%s:%s:%s:%t:%s:%s;", run.State, run.Delivery.Integration, run.Delivery.CandidateSHA, run.Delivery.Pushed, run.Delivery.SourceSHA, run.Workspace.BaseSHA)
		}
		if len(ex.DepsBlocking) > 0 {
			fmt.Fprintf(&b, "dep:%s;", strings.Join(ex.DepsBlocking, ","))
		}
	}
	return b.String()
}

// tasksListKey is the key for a region that renders the task list/cards: it
// includes the filter query on top of tasksSignature. The search input itself
// is mounted outside that region, so typing updates the list without remaking
// the field or losing its input method state.
func (a *App) tasksListKey(t *tasksOverview) string {
	if t == nil {
		return ""
	}
	return a.tasksSignature() + "|q:" + t.query
}

// tasksFilterChipsKey covers the state chips in the desktop filter row.
func (a *App) tasksFilterChipsKey(t *tasksOverview) string {
	counts := map[tasks.State]int{}
	for _, tk := range t.list {
		counts[tk.State]++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%s", len(t.list), t.filter)
	for _, st := range taskStateOrder {
		fmt.Fprintf(&b, "|%s:%d", st, counts[st])
	}
	return b.String()
}

// tasksFilterChips renders the state chips of the desktop filter row.
func (a *App) tasksFilterChips(t *tasksOverview) {
	counts := map[tasks.State]int{}
	for _, tk := range t.list {
		counts[tk.State]++
	}
	a.tasksChip(S("tasks.all")+" "+strconv.Itoa(len(t.list)), t.filter == "", func() {
		t.filter = ""
		a.taskBulkReset(t)
		a.refresh()
	})
	if n := counts[tasks.StateBlocked] + counts[tasks.StateReview]; n > 0 {
		a.tasksChip(S("tasks.filter.needs")+" "+strconv.Itoa(n), t.filter == "needs", func() {
			if t.filter == "needs" {
				t.filter = ""
			} else {
				t.filter = "needs"
			}
			a.taskBulkReset(t)
			a.refresh()
		})
	}
	for _, st := range taskStateOrder {
		if counts[st] == 0 {
			continue
		}
		st := st
		a.tasksChip(a.taskStateLabel(st)+" "+strconv.Itoa(counts[st]), t.filter == string(st), func() {
			if t.filter == string(st) {
				t.filter = ""
			} else {
				t.filter = string(st)
			}
			a.taskBulkReset(t)
			a.refresh()
		})
	}
}

// tasksPhoneStats returns the compact scheduler summary shown in the phone
// space switcher: running and queued counts plus the paused state. It falls
// back to the task list when the host panel has not answered yet.
func tasksPhoneStats(t *tasksOverview) (active, queued int, paused, ok bool) {
	if t == nil || t.space == "" || (t.host == nil && t.hostErr != "") {
		return 0, 0, false, false
	}
	if h := t.host; h != nil {
		active, queued, paused = h.Active, h.Queued, h.Paused
	} else {
		for _, tk := range t.list {
			switch tk.State {
			case tasks.StateRunning:
				active++
			case tasks.StateQueued:
				queued++
			}
		}
	}
	return active, queued, paused, true
}

// toggleHostPause resumes the scheduler at once, but asks once before pausing
// it: queued tasks stop dispatching until someone resumes them.
func (a *App) toggleHostPause() {
	t := a.tasks
	if t == nil || t.hostBusy {
		return
	}
	if t.host != nil && t.host.Paused {
		a.updateHost(map[string]any{"paused": false})
		return
	}
	a.confirm = confirmState{
		open:   true,
		title:  S("tasks.host.pauseConfirmTitle"),
		body:   S("tasks.host.pauseConfirmBody"),
		action: S("tasks.host.pauseConfirmAction"),
		onYes:  func() { a.updateHost(map[string]any{"paused": true}) },
	}
	a.refresh()
}

// updateHost patches the host scheduler settings and rereads the panel on
// success.
func (a *App) updateHost(patch map[string]any) {
	t := a.tasks
	if t == nil || t.hostBusy {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		a.toastErr(S("tasks.noEnv"))
		a.refresh()
		return
	}
	t.hostBusy = true
	t.hostErr = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		host, err := cl.UpdateHost(ctx, patch)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.hostBusy = false
			if err != nil {
				a.toastErr(err.Error())
				a.bump()
				return
			}
			h := host
			cur.host = &h
			cur.hostErr = ""
			a.refreshTasksNow()
		})
	}()
}

func (a *App) tasksBody() {
	t := a.tasks
	if t == nil {
		return
	}
	if a.phone() {
		a.tasksPhone(t)
		return
	}
	if t.view == "" {
		t.view = "board"
	}
	if t.err != "" {
		a.noticeBar(S("tasks.error")+": "+t.err, a.pal.Danger, func() {
			a.noticeAction(S("tasks.refresh"), func() { a.refreshTasksNow() })
		})
	}
	a.tasksDesktop(t)
}

// tasksStatePill names a state in its colour, on a tint of it.
func (a *App) tasksStatePill(st tasks.State) ui.Element {
	col := a.taskStateColor(st)
	return ui.Text(a.taskStateLabel(st)).Style(
		s.FontSize(10), s.TextColor(col), s.Padding(Space4, Space8),
		s.Radius(RadiusPill), s.Background(col.Alpha(.14)), s.NoShrink(true),
	)
}

// The state menu follows the same moves as dropping a card.
func (a *App) taskStatePillMenu(t *tasksOverview, d tasks.Task) ui.Element {
	label := S("tasks.state.menu")
	var pill ui.Element
	if a.phone() {
		// Keep the pill's compact look but give it the same thumb-high hit
		// area as the Back and Actions keys beside it in the detail header.
		pill = ui.ButtonBase().Style(
			s.MinHeight(a.actionSize()), s.Padding(0), s.Radius(RadiusPill),
			s.Align(s.Center), s.Justify(s.Center),
		).Label(label).Children(func() {
			a.tasksStatePill(d.State)
		})
	} else {
		pill = a.tasksStatePill(d.State).Label(label)
	}
	return a.menuButton(pill, func(m *appMenu) {
		for _, v := range moveStates {
			if !taskMoveAllowed(d.State, tasks.State(v)) {
				continue
			}
			if v == string(tasks.StateDone) {
				m.Item(S("tasks.action.accept")).OnClick(func() { a.taskAction("approve") })
				continue
			}
			m.Item(moveStateLabel(v)).OnClick(func() {
				if tasks.State(v) == tasks.StateCanceled {
					a.confirmTaskCancel(d, func() { a.runTaskMove(d.ID, v) })
					return
				}
				a.runTaskMove(d.ID, v)
			})
		}
		m.Separator()
		m.Item(S("tasks.card.delete")).Danger().OnClick(func() { a.confirmDeleteTask(d) })
	})
}

// tasksFilterRow is the state chips plus the title search field shared by the
// desktop right column and the narrow list. The chips update in their own
// dynamic region (counts/filter change), while the search field stays mounted
// across polling and query typing so it keeps its text client and composition.
func (a *App) tasksFilterRow(t *tasksOverview) {
	if t.querySig == nil {
		t.querySig = ui.NewSignal(t.query)
	}
	sig := t.querySig
	ui.Watch(func() string { return sig.Get() }, func(v, prev string) {
		if v == prev || t.query == v {
			return
		}
		t.query = v
		a.taskBulkReset(t)
		a.refresh()
	})
	boardColumns := effectiveTasksView(t.view) == "board"
	// Filters live on their own line, with search/ordering/display/create on
	// the next: at the desktop window width the whole toolbar did not fit in
	// one line, and letting it wrap left New task stranded alone below the
	// chips. Two deliberate rows keep every control's place stable across
	// views and window sizes.
	ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
			ui.DynamicOn(func() string {
				a.rev.Get()
				tt := a.tasks
				if tt == nil {
					return ""
				}
				return a.tasksFilterChipsKey(tt)
			}, func(string) {
				tt := a.tasks
				if tt == nil {
					return
				}
				a.tasksFilterChips(tt)
			})
			// The sort trigger sits with the filter chips as a peer pill
			// button, not as a separate text-shaped control beside search.
			ui.DynamicOn(func() string {
				a.rev.Get()
				k, d := a.taskSort()
				return k + "|" + d
			}, func(string) {
				tt := a.tasks
				if tt == nil {
					return
				}
				a.tasksSortButton(tt)
			})
		})
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
			searchRow := ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Padding(0, Space12))
			search := a.panelSearch(searchRow, sig, S("tasks.search"), S("tasks.search"))
			w, _ := windowSize()
			if a.phone() || w < 640 {
				searchRow.Style(s.Width(s.Fill), s.MinWidth(0))
				search.Element = search.Element.Style(s.Width(s.Fill), s.MinWidth(0))
			} else {
				// It grows to fill whatever is left after the buttons, so a
				// narrow window wraps it onto its own line at full width
				// instead of leaving a hole beside a fixed-width box.
				searchRow.Style(s.Grow(1), s.MinWidth(160), s.MaxWidth(340))
				search.Element = search.Element.Style(s.Grow(1), s.MinWidth(0), s.Height(tasksToolbarHeight), s.MinHeight(tasksToolbarHeight), s.FontSize(FontBodySm))
			}
			if boardColumns {
				a.tasksBoardColumnsButton(t)
			}
			// The create button sits at the end of the toolbar: the toolbar is
			// there in every view of a space, so the button keeps its place
			// while the view switch changes, and queue and inbox do not move
			// the layout around a button they cannot use.
			if !a.phone() && t.space != "" && t.view != "queue" && t.view != "inbox" {
				newBtn := a.primaryButton(S("tasks.new")).Style(
					s.Height(tasksToolbarHeight), s.MinHeight(tasksToolbarHeight), s.FontSize(12), s.Padding(0, Space12),
				)
				newBtn.OnClick(func() { a.openTaskCreate() })
			}
		})
	})
}

// taskSortLabel names one ordering choice for the sort menu and button.
func taskSortLabel(key string) string {
	if key == "" {
		return S("tasks.sort.default")
	}
	return S("tasks.sort." + key)
}

func taskSortDisplay(key string) string {
	if key == "" {
		return S("tasks.sort")
	}
	return taskSortLabel(key)
}

func taskSortDirectionLabel(dir string) string {
	if normalizeTaskSortDir(dir) == "asc" {
		return S("tasks.sort.asc")
	}
	return S("tasks.sort.desc")
}

// taskSortMenu lists the ordering dimensions and direction, with a check on
// the current choice. Ties keep the server order and timestamps are shown on
// cards while a time ordering is active.
func (a *App) taskSortMenu(t *tasksOverview) func(*appMenu) {
	return func(m *appMenu) {
		key, dir := a.taskSort()
		for _, opt := range taskSortOptions {
			opt := opt
			m.Item(taskSortLabel(opt)).Checked(key == opt).OnClick(func() {
				a.setTaskSort(opt, dir)
			})
		}
		m.Separator()
		m.Item(S("tasks.sort.asc")).Checked(dir == "asc").OnClick(func() { a.setTaskSort(key, "asc") })
		m.Item(S("tasks.sort.desc")).Checked(dir == "desc").OnClick(func() { a.setTaskSort(key, "desc") })
	}
}

// tasksSortButton is the desktop toolbar's sort menu trigger. It uses the same
// pill button as the filter chips beside it, showing the active dimension and
// direction instead of looking like a separate text field.
func (a *App) tasksSortButton(t *tasksOverview) {
	key, dir := a.taskSort()
	display := taskSortDisplay(key)
	label := S("tasks.sort.menu")
	tip := label + " · " + display + " · " + taskSortDirectionLabel(dir)
	glyph := ""
	if key != "" {
		glyph = "arrow-down"
		if normalizeTaskSortDir(dir) == "asc" {
			glyph = "arrow-up"
		}
	}
	btn := withTip(a.tasksToolbarPill(label, display, glyph, key != ""), tip)
	a.menuButton(btn, a.taskSortMenu(t))
}

// tasksPhoneSortButton is the worded sort key beside the phone search field:
// it matches the filter button's pill form, shows a direction arrow and tints
// both when an ordering is active.
func (a *App) tasksPhoneSortButton(t *tasksOverview) {
	key, dir := a.taskSort()
	glyph := "arrow-down"
	if key != "" && normalizeTaskSortDir(dir) == "asc" {
		glyph = "arrow-up"
	}
	label := S("tasks.sort.menu")
	tip := label + " · " + taskSortDisplay(key) + " · " + taskSortDirectionLabel(dir)
	btn := withTip(a.tasksPhonePillButton(glyph, label, S("tasks.sort"), phoneTasksControlH, 11, key != ""), tip)
	a.menuButton(btn, a.taskSortMenu(t))
}

// effectiveTasksView resolves the unset view: the board is the default for a
// space, while an explicit list/board/queue/inbox keeps its own choice.
func effectiveTasksView(view string) string {
	if view == "" {
		return "board"
	}
	return view
}

// The space switch only changes presentation. The sidebar owns the inbox
// and queue, which both need a fresh request when opened.
func (a *App) tasksViewSwitch(t *tasksOverview) {
	selected := 0
	if t.view == "list" {
		selected = 1
	}
	a.glassSegmented(ui.NewSignal(selected), func(i int) {
		a.selectTasksView([]string{"board", "list"}[i])
	}, nil, S("tasks.view.board"), S("tasks.view.list")).Style(s.Width(154), s.NoShrink(true))
}

// inboxKindIcon is the drawing shown at the left of an inbox row.
func inboxKindIcon(kind string) string {
	switch kind {
	case "review":
		return "tasks"
	case "failed":
		return "alert"
	case "conflict":
		return "branch"
	case "done":
		return "check"
	}
	return "info"
}

// inboxReasonShort clips a run's failure or conflict note to a readable length.
func inboxReasonShort(reason string) string {
	r := []rune(strings.TrimSpace(reason))
	if len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return string(r)
}

// inboxOpenCounts recounts the open items locally after an ack.
func inboxOpenCounts(items []tasks.InboxItem) tasks.InboxCounts {
	c := tasks.InboxCounts{ByKind: map[string]int{}}
	for _, it := range items {
		if it.Read || it.Kind == "done" {
			continue
		}
		c.Open++
		c.ByKind[it.Kind]++
	}
	return c
}

// tasksInbox is the inbox view: unread review/failed/conflict entries that
// need attention, then recent read or completed entries.
func (a *App) tasksInbox(t *tasksOverview) {
	if t.inboxErr != "" {
		a.noticeBar(t.inboxErr, a.pal.Danger, func() {
			a.noticeAction(S("tasks.inbox.refresh"), func() { a.refreshTasks() })
		})
		if len(t.inbox) == 0 {
			return
		}
	}
	var attention, recent []tasks.InboxItem
	for _, it := range t.inbox {
		if !it.Read && (it.Kind == "review" || it.Kind == "failed" || it.Kind == "conflict") {
			attention = append(attention, it)
		}
	}
	for _, it := range t.inbox {
		if it.Read || it.Kind == "done" {
			recent = append(recent, it)
		}
	}
	if len(recent) > 20 {
		recent = recent[:20]
	}
	if len(attention) == 0 && len(recent) == 0 {
		if t.loading && !t.loaded {
			ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		} else {
			ui.Text(S("tasks.inbox.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		}
		return
	}
	ui.ScrollView().Key("tasks-inbox").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		listStyle := []s.Attr{s.Gap(Space8), s.Width(s.Fill)}
		if a.phone() {
			listStyle = append(listStyle, s.Padding(0, 0, Space12, 0))
		}
		ui.Column().Style(listStyle...).Children(func() {
			// The ack-all button shares the heading line: on its own row it
			// sat under the view switch and read as a floating stray button.
			ackAll := func() {
				size := float32(22)
				if a.phone() {
					size = a.actionSize()
				}
				ack := a.glassIconSquare("check", S("tasks.inbox.ackAll"), size).Disabled(t.inboxBusy)
				ack.OnClick(func() {
					if t.inboxBusy {
						return
					}
					a.ackAllInbox()
				})
			}
			if t.inboxCounts.Open > 0 || len(t.inbox) > 0 {
				a.queueSectionHeaderWith(S("tasks.inbox.attention"), strconv.Itoa(len(attention)), ackAll)
			} else {
				a.queueSectionHeader(S("tasks.inbox.attention"), strconv.Itoa(len(attention)))
			}
			if len(attention) == 0 {
				ui.Text(S("tasks.inbox.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			} else {
				for _, it := range attention {
					a.inboxRow(t, it, false)
				}
			}
			if len(recent) > 0 {
				a.queueSectionHeader(S("tasks.inbox.recent"), strconv.Itoa(len(recent)))
				for _, it := range recent {
					a.inboxRow(t, it, true)
				}
			}
		})
	})
}

// inboxRow is one inbox card: its glyph, number and title, kind/space/reason
// line, an ack button while it needs attention, and a click into the detail.
func (a *App) inboxRow(t *tasksOverview, item tasks.InboxItem, muted bool) {
	col := a.pal.Text2
	switch item.Kind {
	case "review":
		col = a.pal.AccentText
	case "failed":
		col = a.pal.Danger
	case "conflict":
		col = a.pal.Working
	case "done":
		col = a.pal.Text3
	}
	titleInk := a.pal.Text
	if muted {
		titleInk = a.pal.Text2
	}
	card := ui.Box().Key("inbox-"+item.ID).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard),
		s.Background(a.pal.tasksCardFill()), s.Gap(Space4),
		s.Hover(s.Background(a.pal.tasksCardHoverFill())),
		s.Pressed(s.Background(a.pal.tasksCardPressFill())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Icon(icon(inboxKindIcon(item.Kind))).Style(s.Width(Space16), s.Height(Space16), s.TextColor(col), s.NoShrink(true))
			ui.Column().Style(s.Gap(Space4), s.Grow(1), s.MinWidth(0)).Children(func() {
				title := fmt.Sprintf("#%d %s", item.Number, item.Title)
				ui.Text(title).Style(
					s.FontSize(13), s.TextColor(titleInk), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"),
				)
				meta := []string{S("tasks.inbox.kind." + item.Kind)}
				if sp, ok := a.taskSpaceByID(t, item.SpaceID); ok && sp.Name != "" {
					meta = append(meta, sp.Name)
				}
				if reason := inboxReasonShort(item.Reason); reason != "" {
					meta = append(meta, reason)
				}
				ui.Text(strings.Join(meta, " · ")).Style(
					s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"),
				)
			})
			if !muted && !item.Read {
				size := float32(22)
				if a.phone() {
					size = a.actionSize()
				}
				ack := a.glassIconSquare("check", S("tasks.inbox.ack"), size).Disabled(t.inboxBusy)
				ack.OnClick(func() { a.ackInbox(item.ID) })
			}
		})
	})
	card.OnClick(func() { a.openTaskDetail(item.TaskID) })
}

// ackInbox marks one inbox item read and updates the local list and counts.
func (a *App) ackInbox(id string) {
	t := a.tasks
	if t == nil || t.inboxBusy {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		a.toastErr(S("tasks.noEnv"))
		a.refresh()
		return
	}
	t.inboxBusy = true
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		_, err := cl.AckInbox(ctx, id)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.inboxBusy = false
			if err != nil {
				a.toastErr(err.Error())
				a.bump()
				return
			}
			for i := range cur.inbox {
				if cur.inbox[i].ID == id {
					cur.inbox[i].Read = true
				}
			}
			cur.inboxCounts = inboxOpenCounts(cur.inbox)
			cur.inboxErr = ""
			a.bump()
		})
	}()
}

// ackAllInbox marks every inbox item read and refreshes the local copy.
func (a *App) ackAllInbox() {
	t := a.tasks
	if t == nil || t.inboxBusy {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		a.toastErr(S("tasks.noEnv"))
		a.refresh()
		return
	}
	t.inboxBusy = true
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		_, err := cl.AckAllInbox(ctx)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.inboxBusy = false
			if err != nil {
				a.toastErr(err.Error())
				a.bump()
				return
			}
			for i := range cur.inbox {
				cur.inbox[i].Read = true
			}
			cur.inboxCounts = tasks.InboxCounts{ByKind: map[string]int{}}
			cur.inboxErr = ""
			a.bump()
		})
	}()
}

// tasksQueue is the queue view: running tasks, queued tasks in position order
// with reorder/run-now controls, and the queued tasks the scheduler is holding
// back with a reason.
func (a *App) tasksQueue(t *tasksOverview) {
	if t.space == "" {
		if t.loading && !t.loaded {
			ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		} else {
			ui.Text(S("tasks.selectSpace")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		}
		return
	}
	var running, queued []tasks.Task
	for _, tk := range t.list {
		switch tk.State {
		case tasks.StateRunning:
			running = append(running, tk)
		case tasks.StateQueued:
			queued = append(queued, tk)
		}
	}
	sort.SliceStable(queued, func(i, j int) bool { return tasks.QueueLess(queued[i], queued[j]) })
	// A blocked task is listed once, under Blocked, with the reason that
	// holds it back: showing it under Queued as well read as two copies.
	var blocked []tasks.Task
	ready := make([]tasks.Task, 0, len(queued))
	positions := make(map[string]int, len(queued))
	for i, tk := range queued {
		positions[tk.ID] = i
		// Host and capacity limits delay dispatch, not queue edits. The
		// scheduler still reports dependencies while a host is paused.
		if ex := t.explain[tk.ID]; len(ex.DepsBlocking) > 0 || ex.BlockedReason == "deps" || ex.BlockedReason == "not_queued" {
			blocked = append(blocked, tk)
			continue
		}
		ready = append(ready, tk)
	}
	if t.loading && !t.loaded && len(t.list) == 0 {
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	}
	if len(running) == 0 && len(queued) == 0 && t.err != "" && !t.loaded {
		a.tasksLoadRetry()
		return
	}
	if len(running) == 0 && len(queued) == 0 {
		a.tasksEmptyState(S("tasks.empty"), S("tasks.new"), func() { a.openTaskCreate() })
		return
	}
	// The queue view is scoped to one space, so show how many of its tasks
	// are running against that space's concurrency limit.
	active, limit := len(running), len(running)
	if sp, ok := a.taskSpaceByID(t, t.space); ok && sp.Concurrency > 0 {
		limit = sp.Concurrency
	}
	ui.ScrollView().Key("tasks-queue").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		listStyle := []s.Attr{s.Gap(Space8), s.Width(s.Fill)}
		if a.phone() {
			listStyle = append(listStyle, s.Padding(0, 0, Space12, 0))
		}
		ui.Column().Style(listStyle...).Children(func() {
			a.queueSectionHeader(S("tasks.queue.running"), fmt.Sprintf("%d/%d", active, limit))
			if len(running) == 0 {
				a.queueEmptyNote()
			} else {
				for _, tk := range running {
					a.queueRunningRow(t, tk)
				}
			}
			a.queueSectionHeader(S("tasks.queue.queued"), strconv.Itoa(len(ready)))
			if len(ready) == 0 {
				a.queueEmptyNote()
			} else {
				// Move past a visible neighbour, even when hidden blocked rows
				// occupy the slots in between. An empty anchor means the end.
				for i, tk := range ready {
					var up, down *string
					if i > 0 {
						up = &ready[i-1].ID
					}
					if i+1 < len(ready) {
						before := ""
						if next := positions[ready[i+1].ID] + 1; next < len(queued) {
							before = queued[next].ID
						}
						down = &before
					}
					a.queueQueuedRow(t, tk, positions[tk.ID]+1, up, down)
				}
			}
			a.queueSectionHeader(S("tasks.queue.blocked"), strconv.Itoa(len(blocked)))
			if len(blocked) == 0 {
				a.queueEmptyNote()
			} else {
				for _, tk := range blocked {
					a.queueBlockedRow(t, tk, positions[tk.ID]+1)
				}
			}
		})
	})
}

func (a *App) queueSectionHeader(title, count string) {
	a.queueSectionHeaderWith(title, count, nil)
}

// queueSectionHeaderWith is the section line with an optional trailing
// control, used by the inbox for its mark-all-read button.
func (a *App) queueSectionHeaderWith(title, count string, trailing func()) {
	padTop := float32(Space8)
	if a.phone() {
		padTop = Space4
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill), s.Padding(padTop, 0, 0, 0)).Children(func() {
		ui.Text(title).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(a.pal.Text2), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		if count != "" {
			ui.Text(count).Style(
				s.FontSize(10), s.TextColor(a.pal.Text3), s.NoShrink(true),
				s.Padding(0, Space4), s.Radius(RadiusPill), s.Background(a.pal.tasksCardFill()),
			)
		}
		if trailing != nil {
			trailing()
		}
	})
}

func (a *App) queueEmptyNote() {
	ui.Text(S("tasks.queue.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3), s.Padding(0, Space4))
}

func (a *App) queueAgentName(t *tasksOverview, tk tasks.Task) string {
	if tk.AgentID != "" {
		return a.agentLabel(t, tk.AgentID)
	}
	for _, sp := range t.spaces {
		if sp.ID == tk.SpaceID {
			if sp.AgentID != "" {
				return a.agentLabel(t, sp.AgentID)
			}
			if sp.Agent != "" {
				return sp.Agent
			}
		}
	}
	return ""
}

func taskRunElapsed(start, now time.Time) string {
	if start.IsZero() {
		return ""
	}
	d := now.Sub(start)
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Minute)
	mins := int(d / time.Minute)
	if mins >= 60 {
		return fmt.Sprintf("%dh%dm", mins/60, mins%60)
	}
	return fmt.Sprintf("%dm", mins)
}

func (a *App) queueRunningRow(t *tasksOverview, tk tasks.Task) {
	run, hasRun := t.queueRuns[tk.ID]
	if !hasRun {
		start := tk.UpdatedAt
		if start.IsZero() {
			start = tk.CreatedAt
		}
		run = tasks.Run{TaskID: tk.ID, Seq: 1, State: tasks.RunRunning, CreatedAt: start}
	}
	card := ui.Box().Key("queue-run-"+tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard),
		s.Background(a.pal.tasksCardFill()), s.Gap(Space4),
		s.Hover(s.Background(a.pal.tasksCardHoverFill())),
		s.Pressed(s.Background(a.pal.tasksCardPressFill())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				a.taskProgressRing(t, tk, 16)
				if tk.Number > 0 {
					ui.Text(fmt.Sprintf("#%d", tk.Number)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
				}
				ui.Text(tk.Title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				if tk.HasChanges {
					a.taskFilesMark()
				}
				ui.Text(fmt.Sprintf(S("tasks.runNumber"), run.Seq)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
			})
			var meta []string
			if agent := a.queueAgentName(t, tk); agent != "" {
				meta = append(meta, agent)
			}
			if elapsed := taskRunElapsed(run.CreatedAt, time.Now()); elapsed != "" {
				meta = append(meta, elapsed)
			}
			if len(meta) > 0 {
				ui.Text(strings.Join(meta, " · ")).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
	})
	card.OnClick(func() { a.openTaskCard(tk.ID) })
}

func (a *App) queueQueuedRow(t *tasksOverview, tk tasks.Task, number int, up, down *string) {
	card := ui.Box().Key("queue-"+tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard),
		s.Background(a.pal.tasksCardFill()), s.Gap(Space4),
		s.Hover(s.Background(a.pal.tasksCardHoverFill())),
		s.Pressed(s.Background(a.pal.tasksCardPressFill())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				a.taskProgressRing(t, tk, 16)
				if tk.Number > 0 {
					ui.Text(fmt.Sprintf("#%d", tk.Number)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
				}
				ui.Text(tk.Title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				if tk.HasChanges {
					a.taskFilesMark()
				}
			})
			ex, known := t.explain[tk.ID]
			reason := t.taskQueueReasonText(ex)
			if !known {
				reason = S("tasks.queue.reason.unknown")
			}
			if reason != "" {
				ui.Text(reason).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
			}
			ui.Row().Style(s.Gap(Space4), s.Wrap(true), s.Align(s.Center)).Children(func() {
				ui.Text(fmt.Sprintf(S("tasks.queue.number"), number)).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
				// Queue actions are reorder and run controls: icons on desktop,
				// and the same icon with its word on a phone where a bare glyph
				// between row metadata would be a guess.
				action := func(iconName, label string, disabled bool) ui.Element {
					if a.phone() {
						return a.glassWordedButton(iconName, S(label), 12).Disabled(disabled)
					}
					return a.glassIconSquare(iconName, S(label), 22).Disabled(disabled)
				}
				moveUp := action("arrow-up", "tasks.queue.moveUp", t.busy || up == nil)
				moveUp.OnClick(func() {
					if up != nil && !t.busy {
						a.moveTaskAt(tk.ID, tasks.StateQueued, tasks.StateQueued, false, up)
					}
				})
				moveDown := action("arrow-down", "tasks.queue.moveDown", t.busy || down == nil)
				moveDown.OnClick(func() {
					if down != nil && !t.busy {
						a.moveTaskAt(tk.ID, tasks.StateQueued, tasks.StateQueued, false, down)
					}
				})
				runNow := action("play", "tasks.queue.runNow", t.busy)
				runNow.OnClick(func() {
					if t.busy {
						return
					}
					a.queueRunNow(tk.ID)
				})
			})
		})
	})
	card.OnClick(func() { a.openTaskCard(tk.ID) })
}

func (t *tasksOverview) depLabel(id string) string {
	for _, tk := range t.list {
		if tk.ID == id {
			return strings.TrimSpace(taskNumberLabel(tk) + " " + tk.Title)
		}
	}
	return shortTaskID(id)
}

func (t *tasksOverview) taskQueueReasonText(ex tasks.TaskExplain) string {
	reason := ex.BlockedReason
	if reason == "" {
		return ""
	}
	norm := strings.ReplaceAll(reason, ":", ".")
	if norm == "auto_schedule_off" {
		norm = "auto_schedule.off"
	}
	text := S("tasks.queue.reason." + norm)
	if reason == "deps" && len(ex.DepsBlocking) > 0 {
		ids := make([]string, len(ex.DepsBlocking))
		for i, id := range ex.DepsBlocking {
			ids[i] = t.depLabel(id)
		}
		text += " (" + strings.Join(ids, ", ") + ")"
	}
	return text
}

func (a *App) queueBlockedRow(t *tasksOverview, tk tasks.Task, number int) {
	ex := t.explain[tk.ID]
	if len(ex.DepsBlocking) > 0 {
		ex.BlockedReason = "deps"
	}
	card := ui.Box().Key("queue-blocked-"+tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard),
		s.Background(a.pal.tasksCardFill()), s.Gap(Space4),
		s.Hover(s.Background(a.pal.tasksCardHoverFill())),
		s.Pressed(s.Background(a.pal.tasksCardPressFill())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				a.taskProgressRing(t, tk, 16)
				if tk.Number > 0 {
					ui.Text(fmt.Sprintf("#%d", tk.Number)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
				}
				ui.Text(tk.Title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				if tk.HasChanges {
					a.taskFilesMark()
				}
			})
			if text := t.taskQueueReasonText(ex); text != "" {
				text = fmt.Sprintf(S("tasks.queue.number"), number) + " · " + text
				ui.Text(text).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
			}
		})
	})
	card.OnClick(func() { a.openTaskCard(tk.ID) })
}

var (
	taskCallTimeout = 10 * time.Second
	// One minute beyond the server-side delivery operation timeout so a
	// client deadline never wins the race against a completing merge.
	taskDeliveryCallTimeout = 21 * time.Minute
)

// taskActionCallTimeout gives delivery actions (merge, accept/approve with
// auto-merge, push, conflict follow-up) time for git fetch/push and a verify
// hook instead of the short timeout used by ordinary state actions.
func taskActionCallTimeout(action string) time.Duration {
	switch action {
	case "approve", "accept", "merge", "push", "resolve_conflict":
		return taskDeliveryCallTimeout
	default:
		return taskCallTimeout
	}
}

func (a *App) queueTaskCall(call func(context.Context, *tasks.Client) error, ok func()) {
	a.queueTaskCallWithTimeout(taskCallTimeout, call, ok)
}

func (a *App) queueTaskCallWithTimeout(timeout time.Duration, call func(context.Context, *tasks.Client) error, ok func()) {
	a.queueTaskCallWithRollback(timeout, call, ok, nil)
}

// queueTaskCallWithRollback is queueTaskCallWithTimeout with an undo for a
// local optimistic change when the server rejects the action.
func (a *App) queueTaskCallWithRollback(timeout time.Duration, call func(context.Context, *tasks.Client) error, ok func(), rollback func()) {
	t := a.tasks
	if t == nil || t.busy {
		return
	}
	env, okEnv := a.tasksEnvByID(t.env)
	if !okEnv {
		t.actionErr = S("tasks.noEnv")
		a.toastErr(t.actionErr)
		a.refresh()
		return
	}
	t.busy = true
	t.actionErr = ""
	t.sessionHint = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		err := call(ctx, cl)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur != t {
				return
			}
			cur.busy = false
			if err != nil {
				if rollback != nil {
					rollback()
				}
				cur.actionErr = err.Error()
				a.toastErr(cur.actionErr)
				a.bump()
				return
			}
			cur.actionErr = ""
			if ok != nil {
				ok()
			}
			cur.forceRuns = true
			a.refreshTasks()
		})
	}()
}

func (a *App) queueReorder(id string, position int) {
	a.queueTaskCall(func(ctx context.Context, cl *tasks.Client) error {
		_, err := cl.ReorderTask(ctx, id, position)
		return err
	}, nil)
}

func (a *App) queueRunNow(id string) {
	a.queueTaskCall(func(ctx context.Context, cl *tasks.Client) error {
		_, err := cl.RunTaskNow(ctx, id)
		return err
	}, nil)
}

// A nil explain map requests running details only. Bound per-task fallback
// reads for older servers that omit explanations on the task page.
func fetchQueueDetails(ctx context.Context, cl *tasks.Client, list []tasks.Task, explain map[string]tasks.TaskExplain) map[string]tasks.Run {
	var queuedAll, queued, running []tasks.Task
	for _, tk := range list {
		switch tk.State {
		case tasks.StateQueued:
			queuedAll = append(queuedAll, tk)
			if _, known := explain[tk.ID]; explain != nil && !known {
				queued = append(queued, tk)
			}
		case tasks.StateRunning:
			running = append(running, tk)
		}
	}
	sort.SliceStable(queuedAll, func(i, j int) bool { return tasks.QueueLess(queuedAll[i], queuedAll[j]) })
	if len(queuedAll) > 20 {
		queuedAll = queuedAll[:20]
	}
	if len(queued) > 20 {
		queued = queued[:20]
	}
	if len(running) > 20 {
		running = running[:20]
	}
	runs := make(map[string]tasks.Run, len(running)+len(queuedAll))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, tk := range queued {
		tk := tk
		wg.Add(1)
		go func() {
			defer wg.Done()
			ex, err := cl.ExplainTask(ctx, tk.ID)
			if err != nil {
				return
			}
			mu.Lock()
			explain[tk.ID] = ex
			mu.Unlock()
		}()
	}
	for _, tk := range append(append([]tasks.Task(nil), running...), queuedAll...) {
		tk := tk
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, rs, err := cl.GetTask(ctx, tk.ID)
			if err != nil {
				return
			}
			latest, has := latestTaskRunOf(rs)
			if !has {
				return
			}
			mu.Lock()
			runs[tk.ID] = latest
			mu.Unlock()
		}()
	}
	wg.Wait()
	return runs
}

// fetchCardRuns reads the newest run of each listed task so cards can show
// the branch and workspace id the task is working in. A task whose revision
// and state did not change since the last read reuses its cached run, so
// polling does not fan out detail reads every tick.
func fetchCardRuns(ctx context.Context, cl *tasks.Client, list []tasks.Task, prev map[string]tasks.Run, prevSeen map[string]string, skipActive bool) (map[string]tasks.Run, map[string]string) {
	seen := make(map[string]string, len(prevSeen)+len(list))
	for id, key := range prevSeen {
		seen[id] = key
	}
	runs := make(map[string]tasks.Run, len(list))
	targets := make([]tasks.Task, 0, len(list))
	for _, tk := range list {
		if tk.ID == "" {
			continue
		}
		key := strconv.FormatInt(tk.Revision, 10) + "|" + string(tk.State)
		if prevSeen != nil && prevSeen[tk.ID] == key {
			run, hasRun := prev[tk.ID]
			active := tk.State == tasks.StateQueued || tk.State == tasks.StateRunning || tk.State == tasks.StateIntegrating
			located := hasRun && (run.Workspace.Branch != "" || run.Workspace.WorkspaceID != "")
			// A push flips the delivery without bumping the task revision, so
			// keep rereading a recently merged run until its push settles.
			pendingPush := hasRun && run.Delivery.Integration == "merged" && !run.Delivery.Pushed &&
				!run.UpdatedAt.IsZero() && time.Since(run.UpdatedAt) < 2*time.Minute
			if skipActive || (!pendingPush && (!active || located)) {
				if hasRun {
					runs[tk.ID] = run
				}
				continue
			}
		}
		if run, ok := prev[tk.ID]; ok {
			runs[tk.ID] = run
		}
		targets = append(targets, tk)
	}
	keys := make(map[string]string, len(targets))
	for _, tk := range targets {
		keys[tk.ID] = strconv.FormatInt(tk.Revision, 10) + "|" + string(tk.State)
	}
	if len(targets) > 80 {
		targets = targets[:80]
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, tk := range targets {
		tk := tk
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			_, rs, err := cl.GetTask(ctx, tk.ID)
			if err != nil {
				return
			}
			latest, has := latestTaskRunOf(rs)
			mu.Lock()
			seen[tk.ID] = keys[tk.ID]
			if has {
				runs[tk.ID] = latest
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return runs, seen
}

// taskFilesMark is the compact file-output mark on task rows and cards: a
// small file icon with an accessible name and tooltip. The cards are already
// dense, so the mark adds one glyph beside the metadata instead of another
// word or pill.
func (a *App) taskFilesMark() ui.Element {
	label := S("tasks.card.files")
	return withTip(ui.Icon(icon("file")).Style(
		s.Width(11), s.Height(11), s.TextColor(a.pal.AccentText), s.NoShrink(true),
	).Label(label), label)
}

// taskCardRef is the card footer's identity line: the task's number and its
// own short id, whose random part is what a person can note down and match
// against a branch or worktree, without printing either full path.
func taskCardRef(tk tasks.Task) string {
	id := strings.TrimSpace(tk.ID)
	if tk.Number > 0 {
		if id != "" {
			return fmt.Sprintf("#%d · %s", tk.Number, id)
		}
		return fmt.Sprintf("#%d", tk.Number)
	}
	if id != "" {
		return id
	}
	return taskNumberLabel(tk)
}

// taskCardTimeMark is the compact timestamp shown on cards when the list is
// sorted by created or updated time: the matching time only, with the full
// timestamp kept in the tooltip so cards do not grow another line.
func taskCardTimeMark(tk tasks.Task, sortKey string) (short, tooltip string) {
	var when time.Time
	var label string
	switch sortKey {
	case taskSortCreated:
		when, label = tk.CreatedAt, S("tasks.card.created")
	case taskSortUpdated:
		when, label = tk.UpdatedAt, S("tasks.card.updated")
	default:
		return "", ""
	}
	if when.IsZero() {
		return "", ""
	}
	local := when.Local()
	shortDate := local.Format("01-02 15:04")
	if local.Year() != time.Now().Year() {
		shortDate = local.Format("2006-01-02 15:04")
	}
	return label + " " + shortDate, label + " " + local.Format("2006-01-02 15:04:05")
}

func taskCardRefForSort(tk tasks.Task, sortKey string) (ref, tooltip string) {
	ref = taskCardRef(tk)
	short, tip := taskCardTimeMark(tk, sortKey)
	if short == "" {
		return ref, ""
	}
	return ref + " · " + short, tip
}

// taskDetailTimes formats both recorded stamps for the detail view.
func taskDetailTimes(tk tasks.Task) string {
	var parts []string
	if !tk.CreatedAt.IsZero() {
		parts = append(parts, S("tasks.card.created")+" "+tk.CreatedAt.Local().Format("2006-01-02 15:04"))
	}
	if !tk.UpdatedAt.IsZero() {
		parts = append(parts, S("tasks.card.updated")+" "+tk.UpdatedAt.Local().Format("2006-01-02 15:04"))
	}
	return strings.Join(parts, " · ")
}

// taskCardMore is the small "⋯" control on a board or list card: it opens the
// card's move menu without taking width from the title.
func (a *App) taskCardMore(t *tasksOverview, tk tasks.Task) ui.Element {
	label := S("tasks.card.more")
	more := withTip(a.button("").Style(s.MinHeight(0), s.Padding(Space4, Space8), s.NoShrink(true)).Label(label), label)
	more = more.Children(func() {
		ui.Icon(icon("more")).Style(s.Width(14), s.Height(14), s.TextColor(a.pal.Text2))
	})
	return a.menuButton(more, a.taskCardMenu(t, tk))
}

// taskCardMenu fills the card's "⋯" menu: open the ticket, the state moves its
// current state allows, queue ordering for queued cards and cancel.
func (a *App) taskCardMenu(t *tasksOverview, tk tasks.Task) func(*appMenu) {
	return func(m *appMenu) {
		m.Item(S("tasks.card.open")).OnClick(func() { a.openTaskDetail(tk.ID) })
		a.taskMoveMenu(m, t, tk)
	}
}

// taskMoveMenu adds the state moves, queue ordering, cancel and delete that a
// card's "⋯" menu and the detail header share.
func (a *App) taskMoveMenu(m *appMenu, t *tasksOverview, tk tasks.Task) {
	a.taskMoveMenuWithCopy(m, t, tk, false)
}

// taskDetailMoreMenu is the detail header's "⋯" menu: the shared state moves
// plus copying the task with its original description or selected user input.
func (a *App) taskDetailMoreMenu(m *appMenu, t *tasksOverview, tk tasks.Task) {
	a.taskMoveMenuWithCopy(m, t, tk, true)
}

func (a *App) taskMoveMenuWithCopy(m *appMenu, t *tasksOverview, tk tasks.Task, withCopy bool) {
	switch tk.State {
	case tasks.StateBacklog:
		m.Item(S("tasks.card.move.queued")).OnClick(func() { a.moveTaskAction(tk.ID, string(tasks.StateQueued)) })
	case tasks.StateQueued:
		m.Item(S("tasks.card.move.backlog")).OnClick(func() { a.moveTaskAction(tk.ID, string(tasks.StateBacklog)) })
		if queued := a.queuedSiblings(t, tk.SpaceID); len(queued) > 1 {
			idx := -1
			for i, q := range queued {
				if q.ID == tk.ID {
					idx = i
					break
				}
			}
			if idx >= 0 {
				m.Separator()
				up := m.Item(S("tasks.card.move.up")).OnClick(func() { a.moveCardQueued(tk, -1) })
				if idx == 0 {
					up.Disabled(true)
				}
				down := m.Item(S("tasks.card.move.down")).OnClick(func() { a.moveCardQueued(tk, 1) })
				if idx == len(queued)-1 {
					down.Disabled(true)
				}
			}
		}
	case tasks.StateReview:
		m.Item(S("tasks.card.move.todo")).OnClick(func() { a.moveTaskAction(tk.ID, string(tasks.StateQueued)) })
		m.Item(S("tasks.action.accept")).OnClick(func() { a.acceptTaskAction(tk.ID) })
		m.Item(S("tasks.card.move.backlog")).OnClick(func() { a.moveTaskAction(tk.ID, string(tasks.StateBacklog)) })
	case tasks.StateBlocked:
		m.Item(S("tasks.card.move.queued")).OnClick(func() { a.moveTaskAction(tk.ID, string(tasks.StateQueued)) })
		m.Item(S("tasks.card.move.backlog")).OnClick(func() { a.moveTaskAction(tk.ID, string(tasks.StateBacklog)) })
	case tasks.StateRunning, tasks.StateIntegrating:
		m.Separator()
		m.Item(S("tasks.card.runningHint")).Disabled(true)
	case tasks.StateCanceled:
		m.Item(S("tasks.card.move.backlog")).OnClick(func() { a.moveTaskAction(tk.ID, string(tasks.StateBacklog)) })
	case tasks.StateDone:
		m.Item(S("tasks.card.move.review")).OnClick(func() { a.moveTaskAction(tk.ID, string(tasks.StateReview)) })
	}
	if taskMoveAllowed(tk.State, tasks.StateCanceled) {
		m.Separator()
		m.Item(S("tasks.card.cancel")).Danger().OnClick(func() {
			a.confirmTaskCancel(tk, func() { a.moveTaskAction(tk.ID, string(tasks.StateCanceled)) })
		})
	}
	if withCopy {
		m.Separator()
		a.taskDuplicateMenuItems(m, t, tk)
	}
	m.Separator()
	m.Item(S("tasks.card.delete")).Danger().OnClick(func() { a.confirmDeleteTask(tk) })
}

// taskDuplicateMenuItems adds the two copy actions to a task menu: one keeps
// the original description, the other merges the chosen user inputs.
func (a *App) taskDuplicateMenuItems(m *appMenu, t *tasksOverview, tk tasks.Task) {
	busy := t.busy || t.taskDuplicateBusy()
	m.Item(S("tasks.duplicate.original")).Disabled(busy).OnClick(func() {
		if t.busy || t.taskDuplicateBusy() {
			return
		}
		a.duplicateTaskOriginal(tk)
	})
	m.Item(S("tasks.duplicate.merged")).Disabled(busy).OnClick(func() {
		if t.busy || t.taskDuplicateBusy() {
			return
		}
		a.openTaskDuplicateMerge(tk)
	})
}

// confirmDeleteTask asks once before deleting a task, since the task's active
// runs, worktree, branch and history go with it.
func (a *App) confirmDeleteTask(tk tasks.Task) {
	a.confirm = confirmState{
		open:   true,
		title:  S("tasks.card.delete"),
		body:   taskNumberLabel(tk) + " · " + tk.Title + "\n" + S("tasks.card.deleteConfirm"),
		action: S("tasks.card.delete"),
		onYes:  func() { a.deleteTaskAction(tk.ID) },
	}
	a.refresh()
}

// deleteTaskAction deletes a task in the background and rereads the list. The
// open detail closes when it showed the deleted task.
func (a *App) deleteTaskAction(id string) {
	t := a.tasks
	if t == nil || id == "" {
		return
	}
	a.queueTaskCall(func(ctx context.Context, cl *tasks.Client) error {
		return cl.DeleteTask(ctx, id)
	}, func() {
		cur := a.tasks
		if cur != nil && cur.task == id {
			a.closeTaskDetail()
		}
		if cur != nil && cur.list != nil {
			kept := make([]tasks.Task, 0, len(cur.list))
			for _, tk := range cur.list {
				if tk.ID != id {
					kept = append(kept, tk)
				}
			}
			cur.list = kept
		}
		if a.taskUndo != nil && a.taskUndo.ID == id {
			a.taskUndo = nil
			a.taskUndoSeq++
		}
		a.toast(S("tasks.card.deleted"))
	})
}

// moveTaskAction posts a manual state move for a card and reloads the list; a
// failure lands in the tasks page's error bar.
func (a *App) moveTaskAction(id, state string) {
	t := a.tasks
	if t == nil || t.busy {
		return
	}
	if _, ok := a.tasksEnvByID(t.env); !ok {
		t.actionErr = S("tasks.noEnv")
		a.toastErr(t.actionErr)
		a.refresh()
		return
	}
	rollback := a.optimisticTaskState(t, id, tasks.State(state))
	a.queueTaskCallWithRollback(taskCallTimeout, func(ctx context.Context, cl *tasks.Client) error {
		_, _, err := cl.TaskAction(ctx, id, "move", state)
		return err
	}, func() {
		a.toast(a.taskStateLabel(tasks.State(state)))
		if t.open && t.task == id {
			a.reloadTaskDetail(id)
		}
	}, rollback)
}

// optimisticTaskState moves a listed and/or open task to state at once so its
// ring and pill follow a drag or menu choice before the server answers. The
// returned function restores both if the request fails.
func (a *App) optimisticTaskState(t *tasksOverview, id string, to tasks.State) func() {
	if t == nil || id == "" {
		return func() {}
	}
	idx := -1
	var prev tasks.Task
	for i := range t.list {
		if t.list[i].ID == id {
			idx = i
			prev = t.list[i]
			break
		}
	}
	var prevDetail tasks.Task
	hadDetail := t.detail != nil && t.detail.ID == id
	if hadDetail {
		prevDetail = *t.detail
	}
	if idx >= 0 && t.list[idx].State != to {
		t.list[idx].State = to
	}
	if hadDetail && t.detail.State != to {
		d := *t.detail
		d.State = to
		t.detail = &d
	}
	a.refresh()
	return func() {
		if idx >= 0 && idx < len(t.list) && t.list[idx].ID == id {
			t.list[idx] = prev
		}
		if hadDetail && t.detail != nil && t.detail.ID == id && t.detail.State == to {
			d := prevDetail
			t.detail = &d
		}
		a.refresh()
	}
}

// acceptTaskAction accepts a review task from a card menu and reloads the list.
func (a *App) acceptTaskAction(id string) {
	a.queueTaskCallWithTimeout(taskDeliveryCallTimeout, func(ctx context.Context, cl *tasks.Client) error {
		_, err := cl.AcceptTask(ctx, id)
		return err
	}, func() { a.toast(S("tasks.action.accept")) })
}

// queuedSiblings returns the same-space queued tasks in queue order.
func (a *App) queuedSiblings(t *tasksOverview, spaceID string) []tasks.Task {
	if t == nil {
		return nil
	}
	var queued []tasks.Task
	for _, q := range t.list {
		if q.State == tasks.StateQueued && (spaceID == "" || q.SpaceID == spaceID) {
			queued = append(queued, q)
		}
	}
	sort.SliceStable(queued, func(i, j int) bool { return tasks.QueueLess(queued[i], queued[j]) })
	return queued
}

// moveCardQueued moves a queued task one slot up (delta -1) or down (+1) in
// its space's queue by posting the target 0-based position.
func (a *App) moveCardQueued(tk tasks.Task, delta int) {
	queued := a.queuedSiblings(a.tasks, tk.SpaceID)
	idx := -1
	for i, q := range queued {
		if q.ID == tk.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	pos := idx + delta
	if pos < 0 || pos >= len(queued) {
		return
	}
	a.queueReorder(tk.ID, pos)
}

// taskCard is one ticket row in the list: progress ring, state pill, title,
// id and priority.
func (a *App) taskCard(t *tasksOverview, tk tasks.Task) {
	bulkKey := taskBulkStateKey(tk.State)
	selecting := a.taskBulkActive(t, bulkKey)
	checked := selecting && t.bulkSel != nil && t.bulkSel[tk.ID]
	fill := a.pal.tasksCardFill()
	if checked {
		fill = a.pal.Selected
	}
	card := ui.Box().Key(tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space12, Space12), s.Radius(RadiusCard),
		s.Background(fill), s.Gap(Space4),
		s.Hover(s.Background(a.pal.tasksCardHoverFill())),
		s.Pressed(s.Background(a.pal.tasksCardPressFill())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				if selecting {
					a.taskBulkCardCheck(t, tk, bulkKey)
				} else {
					a.taskProgressRing(t, tk, 18)
				}
				a.tasksStatePill(tk.State)
				ui.Text(tk.Title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				if tk.HasChanges {
					a.taskFilesMark()
				}
				ref, refTip := taskCardRefForSort(tk, t.sortKey)
				refEl := ui.Text(ref).Style(s.FontSize(10), s.TextColor(a.pal.Text3), s.Grow(1), s.MinWidth(0), s.MaxLines(2))
				if refTip != "" {
					refEl = withTip(refEl, refTip)
				}
			})
			if tk.Priority > 0 {
				ui.Text(fmt.Sprintf("P%d", tk.Priority)).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			}
			if reply := a.tasks.lastReply[tk.ID]; reply != "" {
				ui.Text("· "+taskReplySummary(reply)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
	})
	card.OnClick(func() {
		if selecting {
			a.taskBulkToggle(t, tk.ID)
			return
		}
		a.openTaskCard(tk.ID)
	})
}

// taskListElapsed is how long a running task has been running, read from the
// latest run when it is known and from the task's own timestamps otherwise.
func (a *App) taskListElapsed(t *tasksOverview, tk tasks.Task) string {
	if tk.State != tasks.StateRunning {
		return ""
	}
	if t != nil {
		if run, ok := t.queueRuns[tk.ID]; ok {
			return taskRunElapsed(run.CreatedAt, time.Now())
		}
	}
	start := tk.UpdatedAt
	if start.IsZero() {
		start = tk.CreatedAt
	}
	return taskRunElapsed(start, time.Now())
}

// taskListCard is the phone/narrow list row: the desktop card's shape plus the
// ticket number ahead of the title, a queued task's position and a running
// task's elapsed time. The metadata stays on one line at a fixed side.
func (a *App) taskListCard(t *tasksOverview, tk tasks.Task, queueNumber int) {
	title := tk.Title
	if tk.Number > 0 {
		title = fmt.Sprintf("#%d %s", tk.Number, tk.Title)
	}
	bulkKey := taskBulkStateKey(tk.State)
	selecting := a.taskBulkActive(t, bulkKey)
	checked := selecting && t.bulkSel != nil && t.bulkSel[tk.ID]
	fill := a.pal.tasksCardFill()
	if checked {
		fill = a.pal.Selected
	}
	var meta []string
	if queueNumber > 0 {
		meta = append(meta, fmt.Sprintf(S("tasks.queue.number"), queueNumber))
	}
	if tk.State == tasks.StateRunning {
		if agent := a.queueAgentName(t, tk); agent != "" {
			meta = append(meta, agent)
		}
	}
	if elapsed := a.taskListElapsed(t, tk); elapsed != "" {
		meta = append(meta, elapsed)
	}
	if len(meta) == 0 && tk.Number == 0 {
		meta = append(meta, shortTaskID(tk.ID))
	}
	card := ui.Box().Key(tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space12, Space12), s.Radius(RadiusCard),
		s.Background(fill), s.Gap(Space4),
		s.Hover(s.Background(a.pal.tasksCardHoverFill())),
		s.Pressed(s.Background(a.pal.tasksCardPressFill())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				if selecting {
					a.taskBulkCardCheck(t, tk, bulkKey)
				} else {
					a.taskProgressRing(t, tk, 18)
				}
				a.tasksStatePill(tk.State)
				ui.Text(title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				if tk.HasChanges {
					a.taskFilesMark()
				}
				if len(meta) > 0 {
					ui.Text(strings.Join(meta, " · ")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				}
				if !selecting {
					a.taskCardMore(t, tk)
				}
			})
			if tk.Priority > 0 {
				ui.Text(fmt.Sprintf("P%d", tk.Priority)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			}
			if reply := a.tasks.lastReply[tk.ID]; reply != "" {
				ui.Text("· "+taskReplySummary(reply)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			}
			ref, refTip := taskCardRefForSort(tk, t.sortKey)
			refEl := ui.Text(ref).Style(s.FontSize(10), s.TextColor(a.pal.Text3), s.MaxLines(2))
			if refTip != "" {
				refEl = withTip(refEl, refTip)
			}
		})
	})
	card.OnClick(func() {
		if selecting {
			a.taskBulkToggle(t, tk.ID)
			return
		}
		a.openTaskCard(tk.ID)
	})
	a.taskCards[tk.ID] = card
	if !selecting {
		card.OnPointer(a.taskDragPointer(t, tk))
	}
	card.DrawOver(func(p *ui.Painter, r ui.Rect) {
		a.paintTaskCardOver(p, r, tk)
	})
}

// tasksGroupHeader is one state heading in the grouped narrow list: a bold
// stage name with its count pill and the group's batch-selection controls.
func (a *App) tasksGroupHeader(t *tasksOverview, st tasks.State, items []tasks.Task) {
	pad := []s.Attr{s.Padding(Space8, Space4, 0, Space4)}
	if a.phone() {
		pad = []s.Attr{s.Padding(Space4, Space4, 0, Space4)}
	}
	a.tasksBulkGroup(t, taskBulkStateKey(st), a.taskStateLabel(st), items, false, pad)
}

// tasksEmptyState centers a message and optional action in the list's room.
func (a *App) tasksEmptyState(message, actionLabel string, action func()) {
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(Space8)).Children(func() {
		ui.Icon(icon("tasks")).Style(s.Width(24), s.Height(24), s.TextColor(a.pal.Text3))
		ui.Text(message).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		if action != nil {
			a.primaryButton(actionLabel).OnClick(action)
		}
	})
}

func taskSpaceMeta(sp tasks.Space) string {
	var parts []string
	if sp.Archived {
		parts = append(parts, S("tasks.spaces.archived"))
	}
	for _, v := range []string{sp.TargetBranch, sp.Agent, sp.Model} {
		if v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " · ")
}

// tasksSpaceRunningBadge marks a space with live work as plain accent text:
// "%d running". No pill, dot or wash — the accent colour alone carries the
// live state, and the words say what the number means. Spaces without running
// tasks show nothing, keeping the list quiet when idle.
func (a *App) tasksSpaceRunningBadge(running int) ui.Element {
	label := fmt.Sprintf(S("tasks.spaces.running"), running)
	return withTip(ui.Text(label).Style(
		s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(a.pal.Accent),
		s.MaxLines(1), s.SingleLine(true), s.NoShrink(true),
	).Label(label), label)
}

// tasksSpaceCard is one space in the desktop left column; while managing it
// also offers edit and delete.
func (a *App) tasksSpaceCard(t *tasksOverview, sp tasks.Space) ui.Element {
	selected := sp.ID == t.space && t.view != "inbox" && t.view != "queue" && t.view != "hygiene"
	card := ui.Box().Key(sp.ID).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard), s.Gap(Space4),
	)
	if selected {
		card = card.Style(s.Background(a.pal.Selected))
	} else {
		card = card.Style(s.Hover(s.Background(a.pal.hoverWash())))
	}
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			name := sp.Name
			if name == "" {
				name = sp.ID
			}
			nameStyle := []s.Attr{s.FontSize(13), s.TextColor(a.pal.Text), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…")}
			if selected {
				nameStyle = append(nameStyle, s.FontWeight(s.Bold))
			}
			ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text(name).Style(append(nameStyle, s.Grow(1), s.MinWidth(0))...)
				if sp.Running > 0 {
					a.tasksSpaceRunningBadge(sp.Running)
				}
				more := a.glassIconSquare("more", S("tasks.spaces.menu"), a.actionSize())
				a.menuButton(more, a.spaceMenu(t, sp))
			})
			if meta := taskSpaceMeta(sp); meta != "" {
				ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			}
			if t.delID == sp.ID && !t.managing {
				ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.Wrap(true), s.Padding(Space4, 0, 0, 0)).Children(func() {
					ui.Text(S("tasks.spaces.confirmDelete")).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.Grow(1), s.MinWidth(0), s.MaxLines(2))
					del := a.glassIconSquare("check", S("tasks.spaces.delete"), a.tapSize(24)).Style(s.TextColor(a.pal.Danger))
					del.OnClick(func() { a.deleteSpace(sp.ID) })
					cancel := a.glassIconSquare("close", S("tasks.spaces.cancel"), a.tapSize(24))
					cancel.OnClick(func() {
						t.delID = ""
						a.refresh()
					})
				})
			}
			if t.managing {
				ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.Wrap(true), s.Padding(Space4, 0, 0, 0)).Children(func() {
					edit := a.glassIconSquare("pencil", S("tasks.spaces.edit"), a.tapSize(24))
					edit.OnClick(func() {
						a.openSpaceForm(sp.ID)
					})
					glyph := "trash"
					label := S("tasks.spaces.delete")
					confirm := t.delID == sp.ID
					if confirm {
						glyph = "check"
						label = S("tasks.spaces.confirm")
					}
					del := a.glassIconSquare(glyph, label, a.tapSize(24))
					if confirm {
						del = del.Style(s.TextColor(a.pal.Danger))
					}
					del.OnClick(func() {
						if t.delID != sp.ID {
							t.delID = sp.ID
							a.refresh()
							return
						}
						a.deleteSpace(sp.ID)
					})
				})
			}
		})
	})
	card.OnClick(func() {
		if time.Since(a.taskSideDragEndAt) < 300*time.Millisecond {
			return
		}
		a.selectTasksSpace(sp.ID)
	})
	card = a.contextMenu(card, a.spaceMenu(t, sp))
	return card
}

// spaceMenu is the actions offered for a space: edit, archive and delete.
func (a *App) spaceMenu(t *tasksOverview, sp tasks.Space) func(*appMenu) {
	return func(m *appMenu) {
		m.Item(S("tasks.spaces.edit")).OnClick(func() { a.openSpaceForm(sp.ID) })
		if sp.Archived {
			m.Item(S("tasks.spaces.unarchive")).OnClick(func() { a.setSpaceArchived(sp, false) })
		} else {
			m.Item(S("tasks.spaces.archive")).OnClick(func() { a.setSpaceArchived(sp, true) })
		}
		sp := sp
		m.Item(S("tasks.spaces.delete")).Danger().OnClick(func() {
			t.delID = sp.ID
			t.spaceErr = ""
			a.refresh()
		})
	}
}

// setSpaceArchived hides or restores a space without touching its tasks.
func (a *App) setSpaceArchived(sp tasks.Space, archived bool) {
	t := a.tasks
	if t == nil || sp.ID == "" {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.spaceErr = S("tasks.noEnv")
		a.toastErr(t.spaceErr)
		a.refresh()
		return
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	sp.Archived = archived
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		_, err := cl.UpdateSpace(ctx, sp)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			if err != nil {
				cur.spaceErr = err.Error()
				a.toastErr(cur.spaceErr)
				a.bump()
				return
			}
			cur.spaceErr = ""
			cur.delID = ""
			if archived && cur.space == sp.ID {
				cur.space = ""
				cur.task = ""
				cur.list = nil
				cur.loaded = false
			}
			a.refreshTasks()
		})
	}()
}

// tasksDesktop is the desktop layout: a sidebar with environments, views and
// spaces on the left, the chosen view in the middle, and the open ticket on
// the right when there is one. The sidebar follows data refreshes in its own
// region; the main column keeps its filter/search row mounted while the
// results below update dynamically.
func (a *App) tasksDesktop(t *tasksOverview) {
	ui.Row().Style(s.Gap(Space12), s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.DynamicOn(func() string {
			a.rev.Get()
			return a.tasksSignature()
		}, func(string) {
			tt := a.tasks
			if tt == nil {
				return
			}
			a.tasksSidebar(tt)
		})
		a.tasksMain(t)
	})
}

// tasksSidebar is the desktop left column: the environment picker, the Inbox
// and Queue views, the spaces list and the scheduler status pinned below.
func (a *App) tasksSidebar(t *tasksOverview) {
	w, _ := windowSize()
	ui.Column().Style(
		s.Width(min(224, max(168, w*.235))), s.NoShrink(true), s.Padding(Space12), s.Gap(Space8),
		s.Radius(RadiusCard), s.MinHeight(0), s.Height(s.Fill),
		s.Shadow(a.pal.tasksSidebarWellShadows()),
	).Material(a.pal.tasksSidebarWell()).Children(func() {
		a.taskSideRects = map[string]ui.Element{}
		ui.ScrollView().Key("tasks-side").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
					if envs := a.usableTaskEnvs(); len(envs) > 0 {
						a.tasksSideServers(t, envs)
					}
					a.tasksSideViews(t)
				})
				a.tasksSidebarSpaces(t)
				a.tasksSidebarAgents(t)
			})
		})
		a.tasksHostBlock(t)
	})
}

// tasksSideGroup is a raised block inside the recessed sidebar well. It sets
// grouped rows apart from the flat spaces and bots lists below.
func (a *App) tasksSideGroup(children func()) {
	ui.Column().Style(
		s.Width(s.Fill), s.Gap(Space4), s.Padding(Space4),
		s.Radius(RadiusCard), s.Background(a.pal.tasksSideGroupFill()),
		s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
	).Children(children)
}

// tasksSideServers draws the server list under its own caption, grouped apart
// from the task views.
func (a *App) tasksSideServers(t *tasksOverview, envs []tasksEnv) {
	ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
		a.label(S("tasks.servers.title"), a.pal.Text3).Style(s.Padding(0, Space4))
		a.tasksSideGroup(func() {
			if len(envs) == 1 {
				e := envs[0]
				label := e.Name
				if host := a.taskCaps[e.Source].Hostname; host != "" {
					label += " · " + host
				}
				ui.Row().Style(
					s.MinHeight(a.actionSize()), s.Align(s.Center), s.Justify(s.Start),
					s.Width(s.Fill), s.Padding(Space4, Space8), s.Radius(RadiusControl),
				).Children(func() {
					ui.Text(label).Style(s.FontSize(FontBodySm), s.TextColor(a.pal.Text2), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				})
				return
			}
			for _, e := range envs {
				e := e
				a.tasksSideItem(e.Name, e.Source == t.env, func() {
					a.selectTasksEnv(e.Source)
				})
			}
		})
	})
}

// tasksSideViews puts Inbox and Queue together as their own block with icons,
// so they are not mistaken for more server rows.
func (a *App) tasksSideViews(t *tasksOverview) {
	a.tasksSideGroup(func() {
		a.tasksSideViewItem("inbox", S("tasks.view.inbox"), t.inboxCounts.Open, t.view == "inbox", func() {
			a.selectTasksView("inbox")
		})
		a.tasksSideViewItem("queue", S("tasks.view.queue"), 0, t.view == "queue", func() {
			a.selectTasksView("queue")
		})
		a.tasksSideViewItem("branch", S("tasks.view.hygiene"), hygieneBranchCount(t), t.view == "hygiene", func() {
			a.selectTasksView("hygiene")
		})
	})
}

// tasksSideItem is a keyboard-accessible environment choice.
func (a *App) tasksSideItem(label string, active bool, onClick func()) {
	a.tasksSideRow("", label, "", active, onClick)
}

// tasksSideViewItem is an Inbox or Queue choice with its icon and count badge.
func (a *App) tasksSideViewItem(iconName, label string, count int, active bool, onClick func()) {
	badge := ""
	if count > 0 {
		badge = attentionBadgeText(count)
	}
	a.tasksSideRow(iconName, label, badge, active, onClick)
}

// tasksSideRow is a keyboard-accessible sidebar choice, optionally with a
// leading icon and a trailing count badge.
func (a *App) tasksSideRow(iconName, label, badge string, active bool, onClick func()) {
	fullLabel := label
	if badge != "" {
		fullLabel += " " + badge
	}
	color := a.pal.Text
	iconColor := a.pal.Text3
	row := ui.ButtonBase().Label(fullLabel).FocusRing(true).Style(
		s.MinHeight(a.actionSize()), s.Gap(Space8), s.Align(s.Center), s.Justify(s.Start),
		s.Width(s.Fill), s.Padding(Space4, Space8), s.Radius(RadiusControl),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	)
	if active {
		color = a.pal.AccentText
		iconColor = a.pal.AccentText
		row = row.Style(s.Background(a.pal.Selected))
	}
	row.Children(func() {
		if iconName != "" {
			ui.Icon(icon(iconName)).Style(s.Width(14), s.Height(14), s.TextColor(iconColor), s.NoShrink(true))
		}
		ui.Text(label).Style(s.FontSize(FontBodySm), s.Grow(1), s.MinWidth(0), s.TextColor(color), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		if badge != "" {
			ui.Text(badge).Style(
				s.FontSize(10), s.FontWeight(s.Bold), s.FixedLineHeight(14),
				s.TextColor(a.pal.OnAccent), s.Background(a.pal.AccentFill),
				s.Padding(0, Space4), s.Radius(RadiusPill), s.NoShrink(true),
			)
		}
	})
	row.OnClick(onClick)
}

// tasksHostBlock is the scheduler status pinned under the sidebar: how many
// tasks are running, whether the scheduler is paused, and its pause switch.
func (a *App) tasksHostBlock(t *tasksOverview) {
	if t.host == nil {
		if t.hostErr != "" {
			a.noticeBar(t.hostErr, a.pal.Danger, nil)
		}
		return
	}
	h := t.host
	ui.Column().Style(
		s.Gap(Space4), s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard),
		s.Background(a.pal.tasksCardFill()),
	).Children(func() {
		running := S("tasks.host.running") + " " + strconv.Itoa(h.Active)
		if h.Queued > 0 {
			running += " · " + S("tasks.stats.queued") + " " + strconv.Itoa(h.Queued)
		}
		ui.Text(running).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.MaxLines(1))
		if h.Paused {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(a.pal.Working), s.NoShrink(true))
				ui.Text(S("tasks.host.paused")).Style(s.FontSize(11), s.TextColor(a.pal.Working), s.Grow(1), s.MaxLines(1))
			})
		}
		glyph := "pause"
		label := S("tasks.host.pause")
		if h.Paused {
			glyph = "play"
			label = S("tasks.host.resume")
		}
		btn := a.glassWordedButton(glyph, label, 12).Disabled(func() bool { a.rev.Get(); return t.hostBusy })
		btn.OnClick(func() {
			if t.hostBusy {
				return
			}
			a.toggleHostPause()
		})
	})
}

// tasksMain is the desktop centre column: the space or view heading, the view
// switch and the chosen view's content. Header and body are dynamic regions so
// polling updates them without remounting the search field inside the body.
func (a *App) tasksMain(t *tasksOverview) {
	ui.Column().Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Padding(Space4), s.Gap(Space8), s.Height(s.Fill),
	).Children(func() {
		a.taskDropGroups = make(map[tasks.State]ui.Element)
		a.taskCards = make(map[string]ui.Element)
		a.taskDropPreview = ui.NewSignal(taskDropPreview{})
		ui.OnCleanup(a.stopTaskScroll)
		a.taskViewport = ui.Element{}
		a.taskDragActive = false
		a.taskDragID = ""
		ui.DynamicOn(func() string {
			a.rev.Get()
			tt := a.tasks
			if tt == nil {
				return ""
			}
			return a.tasksMainHeaderKey(tt)
		}, func(string) {
			tt := a.tasks
			if tt == nil {
				return
			}
			a.tasksMainHeader(tt)
		})
		ui.DynamicOn(func() string {
			a.rev.Get()
			tt := a.tasks
			if tt == nil {
				return ""
			}
			return effectiveTasksView(tt.view)
		}, func(view string) {
			tt := a.tasks
			if tt == nil {
				return
			}
			switch view {
			case "inbox":
				ui.DynamicOn(func() string { a.rev.Get(); return a.tasksListKey(tt) }, func(string) {
					a.tasksInbox(tt)
				})
			case "queue":
				ui.DynamicOn(func() string { a.rev.Get(); return a.tasksListKey(tt) }, func(string) {
					a.tasksQueue(tt)
				})
			case "hygiene":
				ui.DynamicOn(func() string {
					a.rev.Get()
					return a.tasksHygieneKey(a.tasks)
				}, func(string) {
					t := a.tasks
					if t == nil {
						return
					}
					a.tasksHygiene(t)
				})
			default:
				a.tasksMainBody(tt)
			}
		})
	})
}

// tasksMainSpaceName names the current main heading (view/space), used both
// for drawing it and for keying the header region.
func (a *App) tasksMainSpaceName(t *tasksOverview) string {
	name := ""
	if t.view == "inbox" {
		name = S("tasks.view.inbox")
	} else if t.view == "hygiene" {
		name = S("tasks.view.hygiene")
	} else {
		for _, sp := range t.spaces {
			if sp.ID == t.space {
				name = sp.Name
				if name == "" {
					name = sp.ID
				}
				break
			}
		}
		if name == "" {
			name = t.space
		}
		if name == "" {
			name = S("tasks.spaces.title")
		}
	}
	if t.view == "queue" {
		name = S("tasks.view.queue") + " · " + name
	}
	return name
}

func (a *App) tasksMainHeaderKey(t *tasksOverview) string {
	return t.view + "|" + t.space + "|" + a.tasksMainSpaceName(t)
}

// tasksMainHeader names the current view and its space, when scoped.
func (a *App) tasksMainHeader(t *tasksOverview) {
	name := a.tasksMainSpaceName(t)
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(Space4), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(S("tasks.title")).Style(
				s.FontSize(12), s.TextColor(a.pal.Text3), s.NoShrink(true),
			)
			ui.Text("·").Style(s.FontSize(12), s.TextColor(a.pal.Text3), s.NoShrink(true))
			ui.Text(name).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		})
		if t.view != "inbox" && t.view != "queue" && t.view != "hygiene" {
			a.tasksViewSwitch(t)
		}
		btnSize := a.actionSize()
		a.glassIconSquare("refresh", S("tasks.refresh"), btnSize).OnClick(func() {
			a.refreshTasksNow()
		})
		closeBtn := a.glassIconSquare("close", S("tasks.close"), btnSize)
		closeBtn.OnClick(func() { a.closeTasks() })
	})
}

// tasksMainBranch tells which structural branch the desktop main body shows.
// Only its branch changes remake the branch shell; list contents flow through
// the nested results region.
func (a *App) tasksMainBranch(t *tasksOverview) string {
	if len(a.taskEnvs()) == 0 {
		return "noenv"
	}
	envs := a.usableTaskEnvs()
	if len(envs) == 0 && !a.tasksHasSnapshot(t) {
		checking := false
		for _, e := range a.taskEnvs() {
			if !a.taskCaps[e.Source].Checked {
				checking = true
				break
			}
		}
		if checking {
			return "checking"
		}
		return "noservice"
	}
	if t.space == "" {
		switch {
		case t.loading && !t.loaded:
			return "spaceloading"
		case len(t.spaces) == 0 && t.err != "" && !t.loaded:
			return "spaceerror"
		case len(t.spaces) == 0:
			return "spaceempty"
		default:
			return "spaceselect"
		}
	}
	if len(t.list) == 0 && t.err != "" && !t.loaded && !t.loading {
		return "listerror"
	}
	if len(t.list) == 0 && !t.loading {
		return "listempty"
	}
	return "content|" + string(t.env) + "|" + t.space + "|" + effectiveTasksView(t.view)
}

// tasksMainBody is the centre column's ticket area for a space.
func (a *App) tasksMainBody(t *tasksOverview) {
	ui.DynamicOn(func() string {
		a.rev.Get()
		tt := a.tasks
		if tt == nil {
			return ""
		}
		return a.tasksMainBranch(tt)
	}, func(branch string) {
		tt := a.tasks
		if tt == nil {
			return
		}
		switch branch {
		case "noenv":
			ui.Text(S("tasks.noEnv")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
			return
		case "checking":
			ui.Text(S("tasks.checking")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			return
		case "noservice":
			ui.Text(S("tasks.noService")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
			return
		case "spaceloading":
			ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			return
		case "spaceerror":
			a.tasksLoadRetry()
			return
		case "spaceempty":
			a.tasksEmptyState(S("tasks.spaces.empty"), S("tasks.spaces.new"), func() {
				tt.managing = true
				a.openSpaceForm("new")
			})
			return
		case "spaceselect":
			ui.Text(S("tasks.selectSpace")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			return
		case "listerror":
			a.tasksLoadRetry()
			return
		case "listempty":
			a.tasksEmptyState(S("tasks.empty"), S("tasks.new"), func() { a.openTaskCreate() })
			return
		}
		a.tasksFilterRow(tt)
		ui.DynamicOn(func() string {
			a.rev.Get()
			t := a.tasks
			if t == nil {
				return ""
			}
			return a.tasksListKey(t)
		}, func(string) {
			t := a.tasks
			if t == nil {
				return
			}
			a.tasksMainListResults(t)
		})
	})
}

// tasksMainListResults draws the filtered list or board for the main body.
func (a *App) tasksMainListResults(t *tasksOverview) {
	groups := make(map[tasks.State]ui.Element)
	a.taskDropGroups = groups
	a.taskCards = make(map[string]ui.Element)
	a.taskViewport = ui.Element{}
	visible := a.filteredTasks(t)
	switch {
	case t.loading && !t.loaded:
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
	case len(visible) == 0 && len(t.list) > 0:
		ui.Column().Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space24, 0)).Children(func() {
			ui.Text(S("tasks.noMatch")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			a.button(S("tasks.filter.clear")).OnClick(func() {
				t.filter = ""
				t.query = ""
				if t.querySig != nil {
					t.querySig.Set("")
				}
				a.taskBulkReset(t)
				a.refresh()
			})
		})
	default:
		if effectiveTasksView(t.view) == "board" {
			a.tasksBoard(t, visible)
		} else {
			if t.cardsScroll == nil {
				t.cardsScroll = ui.NewScrollState()
			}
			queueNumbers := map[string]int{}
			for i, tk := range a.queuedSiblings(t, "") {
				queueNumbers[tk.ID] = i + 1
			}
			ui.ScrollView().Ref(&a.taskViewport).Key("tasks-cards").TrackScroll(t.cardsScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
					if t.sortKey != "" {
						// An explicit ordering is global, so a flat list keeps it
						// instead of hiding it behind lifecycle group headings.
						for _, tk := range visible {
							a.taskListCard(t, tk, queueNumbers[tk.ID])
						}
						return
					}
					// Empty targets must not push the source out from under the pointer.
					var empty []func()
					for _, st := range taskStateOrder {
						var group []tasks.Task
						for _, tk := range visible {
							if tk.State == st {
								group = append(group, tk)
							}
						}
						render := func() {
							grp := ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(Space4), s.Radius(RadiusCard))
							groups[st] = grp
							grp.DrawOver(func(p *ui.Painter, r ui.Rect) { a.paintTaskDropWash(p, r, st) })
							grp.Children(func() {
								a.tasksGroupHeader(t, st, group)
								for _, tk := range group {
									a.taskDropSlot(st, tk.ID)
									a.taskListCard(t, tk, queueNumbers[tk.ID])
								}
								a.taskDropSlot(st, "")
							})
						}
						if len(group) > 0 {
							render()
						} else {
							empty = append(empty, func() {
								ui.Show(func() bool { return taskMoveAllowed(a.taskDropPreview.Get().from, st) }, func() {
									ui.OnCleanup(func() { delete(groups, st) })
									render()
								})
							})
						}
					}
					for _, show := range empty {
						show()
					}
				})
			})
		}
	}
}

// tasksDetailPanel is the desktop right column: the open ticket with its state
// menu, actions, tabs and follow-up box, scrolled independently of the list.
func (a *App) tasksDetailPanel(t *tasksOverview) {
	// The panel stays mounted across task data refreshes; its content and the
	// follow-up composer are separate dynamic regions so a poll updates the
	// detail without remaking the editor under a voice-input composition.
	ui.DynamicOn(func() string {
		a.rev.Get()
		return a.tasksSignature()
	}, func(string) {
		a.tasksDetailPanelContent(t)
	})
	ui.Column().Style(s.Padding(0, Space16, 0, 0)).Children(func() {
		a.taskDetailFollowUpView(t)
	})
}

func (a *App) tasksDetailPanelContent(t *tasksOverview) {
	d := t.detail
	ui.Column().Style(s.Width(s.Fill), s.Gap(Space12), s.Padding(0, Space16, 0, 0)).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			closeBtn := a.glassIconSquare("close", S("tasks.detail.close"), a.actionSize())
			closeBtn.OnClick(func() { a.closeTaskDetail() })
			if d != nil {
				ui.Text(taskNumberLabel(*d)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
				a.taskStatePillMenu(t, *d)
				ui.Box().Style(s.Grow(1))
				if (d.State == tasks.StateBacklog || d.State == tasks.StateBlocked) && !t.taskEdit {
					a.glassIconSquare("pencil", S("tasks.edit"), a.actionSize()).OnClick(func() { a.openTaskEdit() })
				}
				more := a.glassIconSquare("more", S("tasks.card.more"), a.actionSize())
				a.menuButton(more, func(m *appMenu) { a.taskDetailMoreMenu(m, t, *d) })
			}
		})
		if t.detailErr != "" {
			if d == nil {
				a.noticeBar(t.detailErr, a.pal.Danger, func() {
					a.noticeAction(S("tasks.refresh"), func() { a.reloadTaskDetail(t.task) })
				})
			} else {
				a.noticeBar(t.detailErr, a.pal.Danger, nil)
			}
		}
		if d == nil {
			if t.detailErr == "" {
				ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			}
			return
		}
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			a.taskProgressRing(t, *d, 22)
			ui.Text(d.Title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0))
		})
		if times := taskDetailTimes(*d); times != "" {
			ui.Text(times).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
		}
		a.taskDetailActions(t)
	})
	if d == nil {
		return
	}
	ui.ScrollView().Key("tasks-detail").TrackScroll(a.tasks.detailScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space8), s.Padding(0, Space16, 0, 0)).Children(func() {
			a.taskBlockingDeps(t)
			a.taskDetailDelivery(t)
			a.taskDetailUsage(t)
			a.taskDetailTabs(t)
			switch t.detailTab {
			case "changes":
				a.taskDetailChanges(t)
			case "runs":
				a.taskDetailRuns(t)
			default:
				a.taskDetailEvents(t)
			}
			a.taskDetailConflict(t)
		})
	})
}

// tasksWideColumns is the desktop layout: spaces on the left, the chosen
// space's tickets with their filters on the right.
func (a *App) tasksWideColumns(t *tasksOverview) {
	ui.Row().Style(s.Gap(Space16), s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Width(260), s.NoShrink(true), s.Gap(Space8), s.MinHeight(0), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
				ui.Text(S("tasks.spaces.title")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Grow(1))
				a.button(S("tasks.spaces.new")).OnClick(func() {
					a.openSpaceForm("new")
				})
				manage := a.button(S("tasks.spaces.manage"))
				if t.managing {
					manage = manage.Style(s.TextColor(a.pal.AccentText))
				}
				manage.OnClick(func() {
					t.managing = !t.managing
					t.spaceEdit = ""
					t.spaceErr = ""
					t.delID = ""
					t.sf = nil
					a.refresh()
				})
			})
			ui.ScrollView().Key("tasks-spaces").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
					if len(t.spaces) == 0 {
						if !t.loading {
							ui.Text(S("tasks.spaces.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
						}
						return
					}
					for _, sp := range t.spaces {
						a.tasksSpaceCard(t, sp)
					}
				})
			})
			a.tasksAgentsSection(t)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Gap(Space12), s.Height(s.Fill)).Children(func() {
			name := ""
			for _, sp := range t.spaces {
				if sp.ID == t.space {
					name = sp.Name
					if name == "" {
						name = sp.ID
					}
					break
				}
			}
			if name == "" {
				name = t.space
			}
			if name == "" {
				name = S("tasks.spaces.title")
			}
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text(name).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				if t.space != "" {
					a.primaryButton(S("tasks.new")).OnClick(func() {
						a.openTaskCreate()
					})
				}
			})
			switch {
			case t.space == "":
				if t.loading && !t.loaded {
					ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
				} else if len(t.spaces) == 0 {
					a.tasksEmptyState(S("tasks.spaces.empty"), S("tasks.spaces.new"), func() {
						t.managing = true
						a.openSpaceForm("new")
					})
				} else {
					ui.Text(S("tasks.selectSpace")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
				}
			case len(t.list) == 0 && !t.loading:
				a.tasksEmptyState(S("tasks.empty"), S("tasks.new"), func() { a.openTaskCreate() })
			default:
				a.tasksFilterRow(t)
				visible := a.filteredTasks(t)
				switch {
				case t.loading && !t.loaded:
					ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
				case len(visible) == 0 && len(t.list) > 0:
					ui.Column().Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space24, 0)).Children(func() {
						ui.Text(S("tasks.noMatch")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
						a.button(S("tasks.filter.clear")).OnClick(func() {
							t.filter = ""
							t.query = ""
							if t.querySig != nil {
								t.querySig.Set("")
							}
							a.taskBulkReset(t)
							a.refresh()
						})
					})
				default:
					if effectiveTasksView(t.view) == "board" {
						a.tasksBoard(t, visible)
					} else {
						ui.ScrollView().Key("tasks-cards").TrackScroll(a.tasks.cardsScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
							ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
								for _, tk := range visible {
									a.taskCard(t, tk)
								}
							})
						})
					}
				}
			}
		})
	})
}

// taskBoardColumn is one board lane. Its id is the stage it targets, which is
// also what the saved display selection stores.
type taskBoardColumn struct {
	id     string
	label  string
	states []tasks.State
	target tasks.State
}

// taskBoardColumns are the six board columns in order, each with the states
// that land in it.
var taskBoardColumns = []taskBoardColumn{
	{id: "backlog", label: "tasks.board.backlog", states: []tasks.State{tasks.StateBacklog}, target: tasks.StateBacklog},
	{id: "queued", label: "tasks.board.queued", states: []tasks.State{tasks.StateQueued}, target: tasks.StateQueued},
	{id: "running", label: "tasks.board.running", states: []tasks.State{tasks.StateRunning, tasks.StateIntegrating}, target: tasks.StateRunning},
	{id: "review", label: "tasks.board.review", states: []tasks.State{tasks.StateReview, tasks.StateBlocked}, target: tasks.StateReview},
	{id: "done", label: "tasks.board.done", states: []tasks.State{tasks.StateDone}, target: tasks.StateDone},
	{id: "canceled", label: "tasks.board.canceled", states: []tasks.State{tasks.StateCanceled}, target: tasks.StateCanceled},
}

// taskBoardSelection resolves the saved display choice: an empty list is the
// default of showing every column, and unknown ids are ignored. If nothing
// valid remains, every column is shown again so the board is never empty.
func taskBoardSelection(st store.Settings) map[string]bool {
	selected := make(map[string]bool, len(taskBoardColumns))
	known := make(map[string]bool, len(taskBoardColumns))
	for _, col := range taskBoardColumns {
		known[col.id] = true
	}
	if len(st.TasksBoardColumns) == 0 {
		for _, col := range taskBoardColumns {
			selected[col.id] = true
		}
		return selected
	}
	for _, id := range st.TasksBoardColumns {
		if known[id] {
			selected[id] = true
		}
	}
	if len(selected) == 0 {
		for _, col := range taskBoardColumns {
			selected[col.id] = true
		}
	}
	return selected
}

// taskBoardSelectedIDs turns a selection into the canonical stored order.
func taskBoardSelectedIDs(selected map[string]bool) []string {
	if len(selected) >= len(taskBoardColumns) {
		return nil // every column: the default, stored without a list.
	}
	var ids []string
	for _, col := range taskBoardColumns {
		if selected[col.id] {
			ids = append(ids, col.id)
		}
	}
	return ids
}

func (a *App) taskBoardVisibleColumns() []taskBoardColumn {
	if a.settings == nil {
		return taskBoardColumns
	}
	selected := taskBoardSelection(a.settings.Get())
	cols := make([]taskBoardColumn, 0, len(selected))
	for _, col := range taskBoardColumns {
		if selected[col.id] {
			cols = append(cols, col)
		}
	}
	if len(cols) == 0 {
		return taskBoardColumns
	}
	return cols
}

func (a *App) setTaskBoardColumnVisible(id string, visible bool) {
	if a.settings == nil {
		return
	}
	selected := taskBoardSelection(a.settings.Get())
	if visible {
		selected[id] = true
	} else {
		if !selected[id] || len(selected) <= 1 {
			a.refresh()
			return
		}
		delete(selected, id)
	}
	if err := a.settings.Update(func(st *store.Settings) {
		st.TasksBoardColumns = taskBoardSelectedIDs(selected)
	}); err != nil {
		a.toastErr(err.Error())
		return
	}
	a.taskBulkReset(a.tasks)
	a.refresh()
}

func (a *App) resetTaskBoardColumns() {
	if a.settings == nil {
		return
	}
	if err := a.settings.Update(func(st *store.Settings) {
		st.TasksBoardColumns = nil
	}); err != nil {
		a.toastErr(err.Error())
		return
	}
	a.taskBulkReset(a.tasks)
	a.refresh()
}

// tasksBoardColumnsButton is the board display popover trigger and panel: one
// check box per column, and a reset to show them all again.
func (a *App) tasksBoardColumnsButton(t *tasksOverview) {
	if t.boardColsPanel == nil {
		t.boardColsPanel = ui.NewSignal(false)
	}
	open := t.boardColsPanel
	var trigger ui.Element
	if a.phone() {
		trigger = a.tasksPhonePillButton("sliders", S("tasks.board.columns"), S("tasks.board.columnsShort"), phoneTasksControlH, 11, false)
	} else {
		trigger = a.tasksToolbarPill(S("tasks.board.columns"), S("tasks.board.columns"), "sliders", false)
	}
	trigger = trigger.HasPopup(ui.PopupDialog).Expanded(open)
	trigger.OnClick(func() { open.Set(!open.Peek()) })
	a.popover(trigger, open, func(panel ui.Element) {
		w, _ := windowSize()
		width := min(float32(280), max(w-2*Space16, 220))
		a.popoverSurface(panel.Style(s.Width(width), s.Padding(Space12), s.Gap(Space8)))
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space8)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text(S("tasks.board.columns")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				bareIconSquare("close", S("action.dismiss"), a.actionSize()).OnClick(func() { open.Set(false) })
			})
			ui.Text(S("tasks.board.columnsHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.LineHeight(1.4))
			selected := map[string]bool{}
			if a.settings != nil {
				selected = taskBoardSelection(a.settings.Get())
			} else {
				for _, col := range taskBoardColumns {
					selected[col.id] = true
				}
			}
			ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
				for _, col := range taskBoardColumns {
					col := col
					sig := ui.NewSignal(selected[col.id])
					cb := ui.Checkbox(sig, S(col.label)).Key("board-col-"+col.id).Style(s.FontSize(12), s.MinHeight(a.actionSize()))
					if len(selected) <= 1 && selected[col.id] {
						cb = cb.Disabled(true)
					}
					ui.Watch(func() bool { return sig.Get() }, func(v, prev bool) {
						if v == prev {
							return
						}
						a.setTaskBoardColumnVisible(col.id, v)
					})
				}
			})
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Spacer()
				a.button(S("tasks.board.columnsAll")).Style(s.FontSize(12), s.MinHeight(a.actionSize())).Disabled(len(selected) == len(taskBoardColumns)).OnClick(func() {
					a.resetTaskBoardColumns()
				})
			})
		})
	})
}

// taskBoardGap is the space between adjacent board lanes. It stays a touch
// tighter than the page gutters so more of the window goes to the cards.
const taskBoardGap = Space8

// taskBoardWidth is the room the lanes share inside the board viewport.
func taskBoardWidth(winW float32, phone bool) float32 {
	if winW <= 0 {
		winW = 1240
	}
	if phone {
		return max(winW-4*Space16, 0)
	}
	sidebarW := min(float32(224), max(float32(168), winW*.235))
	// The window's body padding, the sidebar, the gap between the columns
	// and the main column's own padding leave the room the lanes share.
	return max(tasksWindowWidth(winW)-2*Space16-sidebarW-Space12-2*Space4, 0)
}

// taskBoardColumnBounds sizes a column from the configured column count and
// the window's width ratio, then keeps it in a readable range. Fewer columns
// may grow wider and fill the board; more columns shrink toward the minimum,
// after which the board scrolls sideways.
func taskBoardColumnBounds(winW float32, phone bool, count int) (minW, maxW float32) {
	if count < 1 {
		count = 1
	}
	boardW := taskBoardWidth(winW, phone)
	share := (boardW - taskBoardGap*float32(count-1)) / float32(count)
	minW = clampF32(share*0.85, 112, 220)
	maxW = clampF32(share*1.25, 260, 720)
	if maxW < minW {
		maxW = minW
	}
	return minW, maxW
}

func clampF32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Each lane scrolls vertically. On touch screens empty drop targets and
// drag handlers give way to ordinary swipe navigation.
func (a *App) tasksBoard(t *tasksOverview, visible []tasks.Task) {
	if a.phone() {
		a.tasksPhoneBoard(t, visible)
		return
	}
	phone := a.phone()
	if t.boardScroll == nil {
		t.boardScroll = ui.NewScrollState()
		t.columnScroll = make(map[tasks.State]*ui.ScrollState)
	}
	// Leave a strip under the lanes for the horizontal bar, so it rides below
	// their bottom edge instead of over it.
	board := ui.ScrollView().Ref(&a.taskViewport).TrackScroll(t.boardScroll).Key("tasks-board").Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.ScrollX), s.Padding(0, 0, Space8, 0),
	)
	if !phone {
		// Keep the horizontal bar visible while the lanes overflow so a small
		// window shows there is more board to the side.
		board = board.ScrollbarAxes(true, false).KeepScrollbars(true)
	}
	columns := a.taskBoardVisibleColumns()
	winW, _ := windowSize()
	boardW := taskBoardWidth(winW, phone)
	minW, maxW := taskBoardColumnBounds(winW, phone, len(columns))
	// A horizontal scroll row measures its children unconstrained, so give
	// the row its width outright: the viewport when the lanes fit, or the
	// sum of their minimums when they must scroll.
	rowW := max(boardW, minW*float32(len(columns))+taskBoardGap*float32(len(columns)-1))
	board.Children(func() {
		ui.Row().Style(s.Gap(taskBoardGap), s.Height(s.Fill), s.Align(s.Stretch), s.Width(rowW)).Children(func() {
			for _, col := range columns {
				col := col
				var items []tasks.Task
				for _, tk := range visible {
					for _, st := range col.states {
						if tk.State == st {
							items = append(items, tk)
							break
						}
					}
				}
				if phone && len(items) == 0 {
					continue
				}
				colEl := ui.Column().Key(col.id).Style(
					s.Grow(1), s.MinWidth(minW), s.MaxWidth(maxW), s.Gap(Space8), s.Height(s.Fill),
					s.Padding(Space8), s.Radius(RadiusCard), s.Background(a.pal.tasksLaneFill()),
				)
				if !phone {
					a.taskDropGroups[col.target] = colEl
					colEl.DrawOver(func(p *ui.Painter, r ui.Rect) {
						a.paintTaskDropWash(p, r, col.target)
					})
				}
				colEl.Children(func() {
					a.tasksBulkGroup(t, taskBulkColumnKey(col.id), S(col.label), items, true, nil)
					if t.columnScroll[col.target] == nil {
						t.columnScroll[col.target] = ui.NewScrollState()
					}
					ui.ScrollView().TrackScroll(t.columnScroll[col.target]).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
						ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
							if phone {
								for _, tk := range items {
									a.tasksPhoneCard(t, tk)
								}
								ui.Box().Style(s.Height(PhoneDockRoom))
								return
							}
							if len(items) == 0 {
								ui.Show(func() bool {
									d := a.taskDropPreview.Get()
									return d.target != col.target || !taskMoveAllowed(d.from, col.target)
								}, func() { ui.Text("—").Style(s.FontSize(12), s.TextColor(a.pal.Text3)) })
							}
							for _, tk := range items {
								a.taskDropSlot(col.target, tk.ID)
								a.taskBoardCard(t, tk)
							}
							a.taskDropSlot(col.target, "")
						})
					})
				})
			}
		})
	})
}

// taskBoardCard is one compact ticket card on the board.
func (a *App) taskBoardCard(t *tasksOverview, tk tasks.Task) {
	bulkKey := taskBulkColumnKey(taskBoardColumnIDForState(tk.State))
	selecting := a.taskBulkActive(t, bulkKey)
	checked := selecting && t.bulkSel != nil && t.bulkSel[tk.ID]
	fill := a.pal.tasksCardFill()
	if checked {
		fill = a.pal.Selected
	}
	card := ui.Box().Key(tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space12), s.Radius(RadiusCard),
		s.Background(fill), s.Gap(Space4),
		s.Hover(s.Background(a.pal.tasksCardHoverFill())),
		s.Pressed(s.Background(a.pal.tasksCardPressFill())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
				if selecting {
					a.taskBulkCardCheck(t, tk, bulkKey)
				} else {
					a.taskProgressRing(t, tk, 18)
				}
				ui.Text(tk.Title).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(2))
			})
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ref, refTip := taskCardRefForSort(tk, t.sortKey)
				refEl := ui.Text(ref).Style(s.FontSize(10), s.TextColor(a.pal.Text3), s.Grow(1), s.MinWidth(0), s.MaxLines(2))
				if refTip != "" {
					refEl = withTip(refEl, refTip)
				}
				if tk.HasChanges {
					a.taskFilesMark()
				}
				if tk.Priority > 0 {
					ui.Text(fmt.Sprintf("P%d", tk.Priority)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
				}
				if !selecting {
					a.taskCardMore(t, tk)
				}
			})
			if reply := a.tasks.lastReply[tk.ID]; reply != "" {
				ui.Text("· "+taskReplySummary(reply)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
	})
	card.OnClick(func() {
		if selecting {
			a.taskBulkToggle(t, tk.ID)
			return
		}
		a.openTaskCard(tk.ID)
	})
	a.taskCards[tk.ID] = card
	if !selecting {
		card.OnPointer(a.taskDragPointer(t, tk))
	}
	card.DrawOver(func(p *ui.Painter, r ui.Rect) {
		a.paintTaskCardOver(p, r, tk)
	})
}

func (a *App) taskCreateForm(t *tasksOverview) {
	if t.titleSig == nil {
		t.titleSig = ui.NewSignal(t.newTitle)
	}
	if t.bodySig == nil {
		t.bodySig = ui.NewSignal(t.newBody)
	}
	if t.newPrioSig == nil {
		t.newPrioSig = ui.NewSignal(t.newPriority)
	}
	if t.newDeliverySig == nil {
		t.newDeliverySig = ui.NewSignal(deliveryChoiceLabel(t.newDelivery))
	}
	titleSig, bodySig, prioSig, deliverySig := t.titleSig, t.bodySig, t.newPrioSig, t.newDeliverySig
	ui.Watch(func() string { return titleSig.Get() }, func(v, _ string) {
		t.newTitle = v
	})
	ui.Watch(func() string { return bodySig.Get() }, func(v, _ string) {
		t.newBody = v
	})
	ui.Watch(func() string { return prioSig.Get() }, func(v, _ string) {
		t.newPriority = v
	})
	ui.Watch(func() string { return deliverySig.Get() }, func(v, _ string) {
		if d, ok := chooseByLabel(taskDeliveryChoices, deliveryChoiceLabel, v); ok {
			t.newDelivery = d
		}
	})
	if t.formScroll == nil {
		t.formScroll = ui.NewScrollState()
	}
	ui.Column().Style(s.Gap(Space12), s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.ScrollView().Key("tasks-create-form").TrackScroll(t.formScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(Space8), s.Padding(0, Space8, Space8, 0), s.Width(s.Fill)).Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.End), s.Width(s.Fill)).Children(func() {
					ui.Text(S("tasks.field.body")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text2), s.Grow(1), s.MinWidth(0))
					a.taskAttachButton(&t.newAttachments, a.actionSize())
				})
				body := a.formTextArea(a.textArea(bodySig))
				body.Placeholder(S("tasks.field.bodyPlaceholder"))
				body.Label(S("tasks.field.body"))
				// A normal form field keeps its own height: it grows with its
				// text up to the limit, never with the page or keyboard.
				body.Lines(4, 8)
				body.Element = body.Element.Style(s.Width(s.Fill))
				body.OnPaste(func(text string) bool {
					return a.pasteTaskAttachments(&t.newAttachments, text)
				})
				if !a.phone() {
					// On phones the keyboard opens from a tap only; an autofocus
					// would pop it before the person picks a field.
					body.AutoFocus()
				}
				a.taskAttachmentStrip(&t.newAttachments)
				// Title and priority are optional and rarely set: one quiet row
				// of placeholder fields under the description keeps them one tap
				// away without two labelled rows of their own.
				prioW := float32(96)
				if !a.phone() {
					prioW = 120
				}
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					title := a.taskQuietInput(titleSig)
					title.Placeholder(S("tasks.field.titleOptional"))
					title.Label(S("tasks.field.titleOptional"))
					title.Element = title.Element.Style(s.Grow(1), s.MinWidth(0))
					prio := a.taskQuietInput(prioSig)
					prio.Placeholder(S("tasks.field.priority"))
					prio.Label(S("tasks.field.priority"))
					prio.Element = withTip(prio.Element.Style(s.Width(prioW), s.NoShrink(true)), S("tasks.field.priorityHint"))
				})
				delField := a.taskSelectField("tasks.field.delivery", deliverySig, func() []string { return labelsOf(taskDeliveryChoices, deliveryChoiceLabel) })
				delField.Children(func() {
					a.spaceHint(S("tasks.field.deliveryHint"))
				})
				if t.newAgentSig == nil {
					t.newAgentSig = ui.NewSignal(a.agentLabel(t, t.newAgentID))
				}
				agentSig := t.newAgentSig
				ui.Watch(func() string { return agentSig.Get() }, func(v, _ string) {
					if id, ok := a.agentIDByLabel(t, v); ok {
						t.newAgentID = id
					}
				})
				a.taskSelectField("tasks.field.agent", agentSig, func() []string { a.rev.Get(); return a.agentOptionLabels(t) })
				auto := ui.NewSignal(t.autoStart)
				ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
					ui.Checkbox(auto, S("tasks.create.autoStart")).Style(s.FontSize(12), s.MinHeight(a.actionSize()))
					a.spaceHint(S("tasks.create.autoStartHint"))
				})
				ui.Watch(func() bool { return auto.Get() }, func(v, _ bool) { t.autoStart = v })
			})
		})
		actions := []s.Attr{s.Gap(Space8), s.Align(s.Center)}
		if a.phone() {
			actions = append(actions, s.Width(s.Fill))
		} else {
			actions = append(actions, s.Wrap(true))
		}
		ui.Row().Style(actions...).Children(func() {
			create := a.primaryButton(S("tasks.create")).Disabled(func() bool {
				a.rev.Get()
				if t.createBusy {
					return true
				}
				title := t.newTitle
				if t.titleSig != nil {
					title = t.titleSig.Get()
				}
				bodyText := t.newBody
				if t.bodySig != nil {
					bodyText = t.bodySig.Get()
				}
				return strings.TrimSpace(title) == "" && strings.TrimSpace(bodyText) == "" && len(t.newAttachments) == 0
			})
			if a.phone() {
				create = create.Style(s.Grow(1), s.MinWidth(0))
			}
			create.OnClick(func() {
				a.createTask()
			})
			cancel := a.button(S("tasks.cancel")).Disabled(func() bool { a.rev.Get(); return t.createBusy })
			if a.phone() {
				cancel = cancel.Style(s.Grow(1), s.MinWidth(0))
			}
			cancel.OnClick(func() {
				a.closeTaskCreate()
			})
		})
	})
}

// taskDepsField renders the dependency picker for the edit form: one check box
// per open task, with sel updated as they are toggled. New tasks don't offer
// dependencies; follow-ups belong under the existing task instead.
func (a *App) taskDepsField(list []tasks.Task, sel *[]string, selfID string) {
	ui.Text(S("tasks.field.deps")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
	ui.Text(S("tasks.field.depsHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	var cand []tasks.Task
	for _, tk := range list {
		if tk.ID == selfID || tk.State == tasks.StateCanceled || tk.State == tasks.StateDone {
			continue
		}
		cand = append(cand, tk)
	}
	if len(cand) == 0 {
		ui.Text(S("tasks.field.depsNone")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
		return
	}
	ui.Row().Style(s.Gap(Space8), s.Wrap(true), s.Width(s.Fill)).Children(func() {
		for _, tk := range cand {
			tk := tk
			on := false
			for _, id := range *sel {
				if id == tk.ID {
					on = true
					break
				}
			}
			sig := ui.NewSignal(on)
			ui.Checkbox(sig, tk.Title+" · "+taskNumberLabel(tk)).Style(s.FontSize(12))
			ui.Watch(func() bool { return sig.Get() }, func(v, _ bool) {
				cur := *sel
				idx := -1
				for i, id := range cur {
					if id == tk.ID {
						idx = i
						break
					}
				}
				if v && idx < 0 {
					*sel = append(cur, tk.ID)
				} else if !v && idx >= 0 {
					*sel = append(cur[:idx:idx], cur[idx+1:]...)
				}
			})
		}
	})
}

// taskActionName is the API action the detail view offers for a state.
func taskActionName(st tasks.State) string {
	switch st {
	case tasks.StateBacklog:
		return "start"
	case tasks.StateQueued, tasks.StateRunning, tasks.StateIntegrating:
		return "cancel"
	case tasks.StateReview:
		return "approve"
	case tasks.StateBlocked:
		return "retry"
	case tasks.StateDone, tasks.StateCanceled:
		return "reopen"
	}
	return ""
}

// taskEventsPayload clips an event payload to one short line.
func taskEventsPayload(ev tasks.Event) string {
	var raw string
	switch v := ev.Payload.(type) {
	case nil:
		return ""
	case string:
		raw = v
	case []byte:
		raw = string(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		raw = string(b)
	}
	runes := []rune(raw)
	if len(runes) > 120 {
		return string(runes[:120]) + "…"
	}
	return raw
}

// taskDetailBody renders one task: header, fields, runs, events and actions.
func (a *App) taskDetailBody(t *tasksOverview) {
	if t.detailErr != "" {
		a.noticeBar(t.detailErr, a.pal.Danger, nil)
	}
	d := t.detail
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
		back := a.button(S("tasks.back"))
		back.OnClick(func() { a.closeTaskDetail() })
		if d != nil && (d.State == tasks.StateBacklog || d.State == tasks.StateBlocked) && !t.taskEdit {
			bareIconSquare("pencil", S("tasks.edit"), a.actionSize()).OnClick(func() { a.openTaskEdit() })
		}
	})
	if d == nil {
		if t.detailErr != "" {
			a.button(S("tasks.refresh")).OnClick(func() { a.reloadTaskDetail(t.task) })
		} else {
			ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		}
		return
	}
	if t.taskEdit && a.phone() {
		a.taskEditForm(t)
		return
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Start)).Children(func() {
		ui.Text(d.Title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0))
		a.tasksStatePill(d.State)
	})
	if d.State == tasks.StateQueued || d.State == tasks.StateRunning {
		ui.Text(S("tasks.detail.agentWorking")).Style(s.FontSize(12), s.TextColor(a.pal.AccentText))
	}
	meta := taskNumberLabel(*d)
	if d.Priority != 0 {
		meta += fmt.Sprintf(" · p%d", d.Priority)
	}
	if times := taskDetailTimes(*d); times != "" {
		meta += " · " + times
	}
	ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
	if len(d.Deps) > 0 {
		labels := make([]string, 0, len(d.Deps))
		for _, id := range d.Deps {
			label := shortTaskID(id)
			for _, tk := range t.list {
				if tk.ID == id {
					label = taskNumberLabel(tk)
					break
				}
			}
			labels = append(labels, label)
		}
		ui.Text(S("tasks.detail.deps")+" "+strings.Join(labels, " · ")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
	}
	if d.Body != "" {
		ui.Column().Style(s.Gap(Space4)).Children(func() {
			ui.Text(S("tasks.body")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			ui.Text(d.Body).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.MaxLines(4))
		})
	}
	if d.Acceptance != "" {
		ui.Text(d.Acceptance).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(3))
	}
	a.taskDetailAttachments(d.Attachments)
	ui.ScrollView().Key("tasks-detail").TrackScroll(a.tasks.detailScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space8)).Children(func() {
			a.taskDetailDelivery(t)
			a.taskDetailUsage(t)
			a.taskDetailTabs(t)
			switch t.detailTab {
			case "changes":
				a.taskDetailChanges(t)
			case "runs":
				a.taskDetailRuns(t)
			default:
				a.taskDetailEvents(t)
			}
		})
	})
	a.taskDetailConflict(t)
	a.taskDetailActions(t)
	a.taskDetailFollowUp(t)
}

// taskEditForm renders the task edit form: title, body, acceptance, priority,
// save and cancel.
func (a *App) taskEditForm(t *tasksOverview) {
	tf := t.tf
	if tf == nil {
		return
	}
	if tf.titleSig == nil {
		tf.titleSig = ui.NewSignal(tf.Title)
	}
	if tf.bodySig == nil {
		tf.bodySig = ui.NewSignal(tf.Body)
	}
	if tf.acceptSig == nil {
		tf.acceptSig = ui.NewSignal(tf.Acceptance)
	}
	if tf.prioSig == nil {
		tf.prioSig = ui.NewSignal(tf.Priority)
	}
	if tf.deliverySig == nil {
		tf.deliverySig = ui.NewSignal(deliveryChoiceLabel(tf.Delivery))
	}
	titleSig, bodySig, acceptSig, prioSig, deliverySig := tf.titleSig, tf.bodySig, tf.acceptSig, tf.prioSig, tf.deliverySig
	ui.Watch(func() string { return titleSig.Get() }, func(v, _ string) { tf.Title = v })
	ui.Watch(func() string { return bodySig.Get() }, func(v, _ string) { tf.Body = v })
	ui.Watch(func() string { return acceptSig.Get() }, func(v, _ string) { tf.Acceptance = v })
	ui.Watch(func() string { return prioSig.Get() }, func(v, _ string) { tf.Priority = v })
	ui.Watch(func() string { return deliverySig.Get() }, func(v, _ string) {
		if d, ok := chooseByLabel(taskDeliveryChoices, deliveryChoiceLabel, v); ok {
			tf.Delivery = d
		}
	})
	ui.Column().Style(s.Gap(Space8), s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.ScrollView().Key("tasks-edit-form").TrackScroll(a.tasks.editScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(Space12), s.Padding(0, Space8, Space8, 0), s.Width(s.Fill)).Children(func() {
				// Title and priority share one row on a wide desktop so the
				// two short fields read as a header rather than a stack.
				titleColumn := func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
						ui.Text(S("tasks.field.title")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text2))
						title := a.formInput(titleSig)
						title.Label(S("tasks.field.title"))
						title.Element = title.Element.Style(s.Width(s.Fill))
					})
				}
				prioColumn := func() {
					width := s.Width(s.Fill)
					if a.wideLayout && !a.phone() {
						width = s.Width(120)
					}
					ui.Column().Style(width, s.Gap(Space4)).Children(func() {
						ui.Text(S("tasks.field.priority")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text2))
						prio := a.formInput(prioSig)
						prio.Label(S("tasks.field.priority"))
						prio.Element = prio.Element.Style(s.Width(s.Fill))
					})
				}
				if a.wideLayout && !a.phone() {
					ui.Row().Style(s.Gap(Space12), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
						titleColumn()
						prioColumn()
					})
				} else {
					ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
						titleColumn()
						prioColumn()
					})
				}
				ui.Row().Style(s.Gap(Space8), s.Align(s.End), s.Width(s.Fill)).Children(func() {
					ui.Text(S("tasks.field.body")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text2), s.Grow(1), s.MinWidth(0))
					a.taskAttachButton(&tf.Attachments, a.actionSize())
				})
				body := a.formTextArea(a.textArea(bodySig))
				body.Label(S("tasks.field.body"))
				body.Lines(3, 8)
				body.Element = body.Element.Style(s.Width(s.Fill))
				body.OnPaste(func(text string) bool {
					return a.pasteTaskAttachments(&tf.Attachments, text)
				})
				a.taskAttachmentStrip(&tf.Attachments)
				ui.Text(S("tasks.field.acceptance")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(a.pal.Text2))
				accept := a.formTextArea(a.textArea(acceptSig))
				accept.Label(S("tasks.field.acceptance"))
				accept.Lines(2, 6)
				accept.Element = accept.Element.Style(s.Width(s.Fill))
				delField := a.taskSelectField("tasks.field.delivery", deliverySig, func() []string { return labelsOf(taskDeliveryChoices, deliveryChoiceLabel) })
				delField.Children(func() {
					a.spaceHint(S("tasks.field.deliveryHint"))
				})
				if tf.AgentSig == nil {
					tf.AgentSig = ui.NewSignal(a.agentLabel(t, tf.AgentID))
				}
				agentSig := tf.AgentSig
				ui.Watch(func() string { return agentSig.Get() }, func(v, _ string) {
					if id, ok := a.agentIDByLabel(t, v); ok {
						tf.AgentID = id
					}
				})
				a.taskSelectField("tasks.field.agent", agentSig, func() []string { a.rev.Get(); return a.agentOptionLabels(t) })
				ui.DynamicOn(func() string {
					a.rev.Get()
					var kb strings.Builder
					for _, tk := range t.list {
						if tk.ID != tf.ID && tk.State != tasks.StateCanceled && tk.State != tasks.StateDone {
							fmt.Fprintf(&kb, "%s:%s:%s;", tk.ID, tk.State, tk.Title)
						}
					}
					return kb.String()
				}, func(string) {
					a.taskDepsField(t.list, &tf.Deps, tf.ID)
				})
			})
		})
		actions := []s.Attr{s.Gap(Space8), s.Align(s.Center)}
		if a.phone() {
			actions = append(actions, s.Width(s.Fill))
		} else {
			actions = append(actions, s.Wrap(true))
		}
		ui.Row().Style(actions...).Children(func() {
			save := a.primaryButton(S("tasks.save")).Disabled(func() bool { a.rev.Get(); return tf.busy })
			if a.phone() {
				save = save.Style(s.Grow(1), s.MinWidth(0))
			}
			save.OnClick(func() { a.saveTaskEdit() })
			cancel := a.button(S("tasks.cancel")).Disabled(func() bool { a.rev.Get(); return tf.busy })
			if a.phone() {
				cancel = cancel.Style(s.Grow(1), s.MinWidth(0))
			}
			cancel.OnClick(func() { a.closeTaskEdit() })
		})
	})
}

// taskDetailDelivery is the delivery strip under the next-step card: one row
// of small chips for what the last run produced and where it went, then the
// workspace / session / note lines that only appear when there is something
// to say. A run that failed before producing anything shows no empty "—" rows.
func (a *App) taskDetailDelivery(t *tasksOverview) {
	if len(t.runs) == 0 {
		return
	}
	r := t.runs[len(t.runs)-1]
	type chip struct {
		icon, text string
		ink        s.Color
	}
	var chips []chip
	stateText := string(r.State)
	if r.Phase != "" && r.State != tasks.RunDone {
		stateText += " · " + r.Phase
	}
	if stateText != "" {
		iconName, ink := a.taskRunTone(r.State)
		chips = append(chips, chip{iconName, stateText, ink})
	}
	if sha := shortSHA(r.Delivery.CandidateSHA); sha != "" {
		chips = append(chips, chip{"branch", sha, a.pal.Text2})
	}
	if r.Delivery.Integration != "" && r.Delivery.Integration != "not_applicable" {
		iconName, ink := a.taskIntegrationTone(r.Delivery.Integration)
		chips = append(chips, chip{iconName, S("tasks.integration." + r.Delivery.Integration), ink})
	}
	if r.Delivery.BranchPushed {
		chips = append(chips, chip{"arrow-up", S("tasks.delivery.branchPushed"), a.pal.Done})
	}
	if r.Delivery.Pushed {
		chips = append(chips, chip{"arrow-up", S("tasks.delivery.pushed"), a.pal.Done})
	}
	switch {
	case r.Delivery.Verified:
		chips = append(chips, chip{"check", S("tasks.delivery.verified"), a.pal.Done})
	case strings.Contains(r.Delivery.Note, "not verified"):
		chips = append(chips, chip{"alert", S("tasks.delivery.unverified"), a.pal.Text3})
	}
	if len(chips) > 0 {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
			ui.Text(S("tasks.delivery")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
			for _, c := range chips {
				a.taskDeliveryChip(c.icon, c.text, c.ink)
			}
		})
	}
	var meta []string
	if ws := r.Workspace.Branch; ws != "" {
		line := S("tasks.delivery.workspace") + ": " + ws
		if sha := shortSHA(r.Workspace.BaseSHA); sha != "" {
			line += " · " + sha
		}
		meta = append(meta, line)
	}
	if r.Session.PaneID != "" {
		sess := r.Session.Agent
		if sess != "" {
			sess += " · "
		}
		sess += r.Session.PaneID
		meta = append(meta, S("tasks.delivery.session")+": "+sess)
	}
	if len(meta) > 0 {
		ui.Text(strings.Join(meta, "  ·  ")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
	}
	if note := strings.TrimSpace(r.Delivery.Note); note != "" && note != "not verified: no verify hook" {
		ui.Text(note).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(3))
	}
}

func (a *App) taskSpaceByID(t *tasksOverview, id string) (tasks.Space, bool) {
	for _, sp := range t.spaces {
		if sp.ID == id {
			return sp, true
		}
	}
	return tasks.Space{}, false
}

func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func dashSHA(sha string) string {
	if sha = shortSHA(sha); sha != "" {
		return sha
	}
	return "—"
}

// taskDetailTabs is the Activity / Changes / Runs choice above the detail body.
func (a *App) taskDetailTabs(t *tasksOverview) {
	tabs := []string{"activity", "changes", "runs"}
	selected := 0
	for i, tab := range tabs {
		if tab == t.detailTab {
			selected = i
		}
	}
	disabled := func(i int) bool {
		return tabs[i] == "changes" && taskChangesTabDisabled(t)
	}
	a.glassSegmentedDisabled(disabled, ui.NewSignal(selected), func(i int) { a.selectDetailTab(tabs[i]) }, nil,
		S("tasks.tab.activity"), S("tasks.tab.changes"), S("tasks.tab.runs")).Style(s.Width(s.Fill))
}

// taskDetailChanges shows the open task's branch, integration state, commits
// and changed files, with an expanded file's diff under the list.
func (a *App) taskDetailChanges(t *tasksOverview) {
	c := t.changes
	if t.changesErr != "" {
		a.noticeBar(S("tasks.error")+": "+t.changesErr, a.pal.Danger, nil)
		if c == nil {
			return
		}
	}
	if c == nil {
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	}
	if !c.Git {
		note := c.Note
		if note == "" {
			note = S("tasks.changes.noGit")
		}
		ui.Text(note).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(3))
		return
	}
	if c.Branch != "" || (c.Integration != "" && c.Integration != "not_applicable") {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
			if c.Branch != "" {
				a.taskInfoChip("branch", c.Branch, a.pal.AccentText)
			}
			if c.Integration != "" && c.Integration != "not_applicable" {
				iconName, ink := a.taskIntegrationTone(c.Integration)
				a.taskInfoChip(iconName, S("tasks.integration."+c.Integration), ink)
			}
		})
	}
	if len(c.Commits) > 0 {
		commits := c.Commits
		if len(commits) > 20 {
			commits = commits[:20]
		}
		a.taskSectionLabel("history", S("tasks.changes.commits"), len(c.Commits))
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space4)).Children(func() {
			for _, cm := range commits {
				ui.Row().Style(s.Width(s.Fill), s.Gap(Space8), s.Align(s.Center)).Children(func() {
					ui.Text(shortSHA(cm.SHA)).Style(
						s.Font(MonoCode), s.FontSize(11), s.TextColor(a.pal.AccentText),
						s.Padding(0, Space4), s.Radius(4), s.Background(a.pal.AccentText.Alpha(.10)), s.NoShrink(true),
					)
					ui.Text(cm.Subject).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				})
			}
		})
	}
	if len(c.Files) == 0 {
		key := "tasks.changes.noChanges"
		if len(c.Commits) != 0 || len(t.runs) != 0 && a.taskHasCandidate(t) {
			key = "tasks.changes.noFiles"
		}
		ui.Text(S(key)).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		return
	}
	a.taskSectionLabel("file", S("tasks.changes.files"), len(c.Files))
	for _, f := range c.Files {
		f := f
		expanded := t.patchPath == f.Path
		bg := a.pal.Elevated
		if expanded {
			bg = a.pal.Selected
		}
		row := ui.Box().Key("task-change-"+f.Path).Style(
			s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusControl),
			s.Background(bg), s.MinHeight(a.actionSize()),
			s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
		)
		row.Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				chevron := "chevron-right"
				if expanded {
					chevron = "chevron-down"
				}
				ui.Icon(icon(chevron)).Style(s.Width(Space12), s.Height(Space12), s.TextColor(a.pal.Text2), s.NoShrink(true))
				a.taskFileBadge(f.Status)
				ui.Text(f.Path).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				ui.Text(fmt.Sprintf("+%d", f.Additions)).Style(s.Font(MonoCode), s.FontSize(11), s.TextColor(a.pal.Done), s.NoShrink(true))
				ui.Text(fmt.Sprintf("−%d", f.Deletions)).Style(s.Font(MonoCode), s.FontSize(11), s.TextColor(a.pal.Danger), s.NoShrink(true))
			})
		})
		row.OnClick(func() { a.toggleTaskPatch(f.Path) })
		if !expanded {
			continue
		}
		if t.patchErr != "" {
			a.noticeBar(S("tasks.error")+": "+t.patchErr, a.pal.Danger, nil)
		}
		if t.patchErr != "" && !t.patchLoaded {
			continue
		} else if !t.patchLoaded {
			ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		} else if t.patch == "" {
			ui.Text(S("tasks.changes.noPatch")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		} else {
			a.taskDiffView(t, f.Path, t.patch)
		}
	}
	if c.Truncated {
		ui.Text(S("tasks.changes.truncated")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	}
}

func (a *App) taskDetailRuns(t *tasksOverview) {
	if len(t.runs) == 0 {
		ui.Text(S("tasks.events.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	}
	for i := len(t.runs) - 1; i >= 0; i-- {
		run := t.runs[i]
		expanded := run.ID != "" && t.expandedRun == run.ID
		iconName, ink := a.taskRunTone(run.State)
		ui.Column().Style(
			s.Width(s.Fill), s.Gap(Space8), s.Padding(Space12), s.Radius(RadiusCard),
			s.BorderWidth(1), s.BorderColor(ink.Alpha(.20)), s.Background(a.pal.tasksCardFill()),
		).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				a.taskIconBadge(iconName, ink, 22, "")
				ui.Text(fmt.Sprintf(S("tasks.runNumber"), run.Seq)).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.NoShrink(true))
				label := a.taskRunStateLabel(string(run.State))
				if run.Phase != "" && run.State != tasks.RunDone {
					label += " · " + a.taskRunPhaseLabel(run.Phase)
				}
				ui.Text(label).Style(s.FontSize(12), s.TextColor(ink), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				if ts := latestTime(run.CreatedAt, run.UpdatedAt); !ts.IsZero() {
					ui.Text(taskEventTime(ts)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
				}
			})
			var meta []string
			if run.Workspace.Branch != "" {
				meta = append(meta, run.Workspace.Branch)
			}
			if sha := shortSHA(run.Delivery.CandidateSHA); sha != "" {
				meta = append(meta, sha)
			}
			if run.Session.Agent != "" {
				meta = append(meta, run.Session.Agent)
			}
			if run.Delivery.Integration != "" && run.Delivery.Integration != "not_applicable" {
				meta = append(meta, S("tasks.integration."+run.Delivery.Integration))
			}
			if run.Delivery.BranchPushed {
				meta = append(meta, S("tasks.delivery.branchPushed"))
			}
			if run.Delivery.Pushed {
				meta = append(meta, S("tasks.delivery.pushed"))
			}
			if len(meta) > 0 {
				ui.Text(strings.Join(meta, "  ·  ")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
			}
			if e := strings.TrimSpace(run.Error); e != "" {
				ui.Text(e).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.When(!expanded, s.MaxLines(4)))
			}
			if note := strings.TrimSpace(run.Delivery.Note); note != "" && note != "not verified: no verify hook" {
				ui.Text(note).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.When(!expanded, s.MaxLines(3)))
			}
			ui.Row().Style(s.Gap(Space8), s.Wrap(true), s.Width(s.Fill)).Children(func() {
				key := "tasks.run.log"
				if expanded {
					key = "queue.collapse"
				}
				wordedIconButton("terminal", S(key), 12).Style(s.MinHeight(a.actionSize())).OnClick(func() {
					t.expandedRun = run.ID
					if expanded {
						t.expandedRun = ""
					}
					a.refresh()
				})
				// The changes endpoint describes only the current workspace.
				if i == len(t.runs)-1 {
					fb := wordedIconButton("file", S("tasks.run.files"), 12).Style(s.MinHeight(a.actionSize())).OnClick(func() { a.selectDetailTab("changes") })
					if taskChangesTabDisabled(t) {
						fb = fb.Disabled(true)
					}
				}
			})
			if expanded {
				found := false
				for _, ev := range t.events {
					if ev.RunID == run.ID && ev.Kind != "task.steer.delivered" && ev.Kind != "task.comment.delivered" {
						found = true
						a.taskTimelineRow(t, ev, true)
					}
				}
				if !found {
					ui.Text(S("tasks.events.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
				}
			}
		})
	}
}

// taskRunPhaseLabel names a run's phase as a step a person reads: the prompt
// going out, the agent working, the result being brought in.
func (a *App) taskRunPhaseLabel(phase string) string {
	switch phase {
	case "prompting":
		return S("tasks.phase.prompting")
	case "running":
		return S("tasks.phase.running")
	}
	return phase
}

func latestTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// latestTaskRun returns the newest run of the open task, when there is one.
func latestTaskRun(t *tasksOverview) (tasks.Run, bool) {
	if t == nil || len(t.runs) == 0 {
		return tasks.Run{}, false
	}
	return t.runs[len(t.runs)-1], true
}

// Workspace IDs are scoped to a host. A remote task connection may expose
// several runtime sources, only one of which supplied the Tasks endpoint.
func (a *App) taskSessionSources() map[core.SourceID]bool {
	if a.tasks == nil || a.settings == nil {
		return nil
	}
	env := a.tasks.env
	ids := make(map[core.SourceID]bool)
	if env == "local" {
		st := a.settings.Get()
		socket := filepath.Clean(a.localHerdrSocket())
		for _, src := range st.Sources {
			if src.Kind != core.KindHerdrTUI || !isLocalSource(src) || !st.Enabled(src.ID) {
				continue
			}
			addr := src.Addr
			if addr == "" {
				addr = herdrtui.Discover()
			}
			if filepath.Clean(addr) == socket {
				ids[src.ID] = true
			}
		}
		return ids
	}
	for _, members := range a.taskConnMembers() {
		if slices.ContainsFunc(members, func(src core.Source) bool { return src.ID == env }) {
			for _, src := range members {
				ids[src.ID] = true
			}
			break
		}
	}
	return ids
}

// taskWorkspaceSession finds the roost session bound to a herdr workspace.
func (a *App) taskWorkspaceSession(ws string) (core.Session, bool) {
	if ws == "" || a.client == nil {
		return core.Session{}, false
	}
	sources := a.taskSessionSources()
	for _, sess := range a.client.Sessions() {
		if sess.Workspace == ws && sources[sess.Source] {
			return sess, true
		}
	}
	return core.Session{}, false
}

// taskHistoryHostID is the History host a task's connection belongs to: the
// local device for a local task, otherwise the connection that hosts its
// environment.
func (a *App) taskHistoryHostID(t *tasksOverview) string {
	if t == nil || t.env == "local" || t.env == "" {
		return historyHostLocal
	}
	for _, members := range a.taskConnMembers() {
		for _, src := range members {
			if src.ID == t.env {
				return remoteHistoryHostID(taskConnKey(members[0]))
			}
		}
	}
	return historyHostLocal
}

// openHistoryForTask lands the person on the History host their task ran on,
// and opens the run's saved conversation when it is already in the list.
func (a *App) openHistoryForTask(t *tasksOverview, sessionID string) {
	host := a.taskHistoryHostID(t)
	a.setInventory(inventoryHistory)
	if host != "" && host != a.activeHistoryHostID() {
		a.selectHistoryHost(host)
	}
	if sessionID != "" {
		for _, item := range a.sidebarItems() {
			if item.header || item.row.Session.ID == "" {
				continue
			}
			id := item.row.Session.ID
			if id == sessionID || strings.HasSuffix(id, "/"+sessionID) || strings.HasSuffix(id, ":"+sessionID) || strings.Contains(id, sessionID) {
				a.closeTasks()
				a.open(item.row.Session.Key())
				return
			}
		}
	}
	a.closeTasks()
}

// openTaskSession opens the roost session of the latest run's herdr
// workspace. When the local snapshot does not have it, the connected sources
// are refreshed once and the lookup is tried again.
func (a *App) openTaskSession(t *tasksOverview) {
	last, ok := latestTaskRun(t)
	if !ok || last.Workspace.WorkspaceID == "" {
		return
	}
	ws := last.Workspace.WorkspaceID
	t.sessionHint = ""
	t.sessionRev++
	id, rev := t.task, t.sessionRev
	if sess, ok := a.taskWorkspaceSession(ws); ok {
		a.openSessionFromTask(sess.Key())
		return
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	sources := a.taskSessionSources()
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		if a.client != nil {
			for _, conn := range a.client.Conns() {
				if conn.State == client.StateConnected && sources[conn.Source.ID] {
					_ = a.client.Refresh(ctx, conn.Source.ID)
				}
			}
		}
		a.updateQuiet(func() {
			cur := a.tasks
			// A background detail refresh is not a new navigation request.
			run, ok := latestTaskRun(cur)
			if cur != t || !cur.open || cur.task != id || cur.sessionRev != rev || !ok || run.ID != last.ID || run.Workspace.WorkspaceID != ws {
				return
			}
			if sess, ok := a.taskWorkspaceSession(ws); ok {
				cur.sessionHint = ""
				a.openSessionFromTask(sess.Key())
				return
			}
			cur.sessionHint = S("tasks.openSession.missing")
			a.toast(cur.sessionHint)
			// The conversation is gone from the live list. Take the person to
			// the history host it ran on, where closed conversations stay
			// readable.
			a.openHistoryForTask(cur, last.Session.Session)
		})
	}()
}

// taskCloseConversation closes the live conversation bound to the latest run.
// It then leaves the live list and stays reachable from the history view, so
// Open session falls back there.
func (a *App) taskCloseConversation(t *tasksOverview) {
	last, ok := latestTaskRun(t)
	if !ok || last.Workspace.WorkspaceID == "" {
		return
	}
	sess, ok := a.taskWorkspaceSession(last.Workspace.WorkspaceID)
	if !ok {
		t.sessionHint = S("tasks.openSession.missing")
		a.toast(t.sessionHint)
		a.refresh()
		return
	}
	t.sessionHint = S("tasks.session.closedHint")
	a.toast(t.sessionHint)
	a.requestCloseSession(sess)
	a.refresh()
}

// openSessionFromTask leaves the tasks view and opens the session.
func (a *App) openSessionFromTask(k core.SessionKey) {
	a.closeTasks()
	a.open(k)
	if a.phone() {
		a.screen.Set(ScreenChat)
	}
}

// taskDetailConflict shows the merge-conflict block above the detail actions,
// or a muted hint when the branch is not merged yet.
func (a *App) taskDetailConflict(t *tasksOverview) {
	last, ok := latestTaskRun(t)
	if !ok {
		return
	}
	switch last.Delivery.Integration {
	case "conflict":
		ui.Column().Style(
			s.Width(s.Fill), s.Gap(Space4), s.Padding(Space8, Space12), s.Radius(RadiusCard),
			s.Background(a.pal.Working.Alpha(.14)),
		).Children(func() {
			ui.Text(S("tasks.conflict.title")).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(a.pal.Working))
			if note := strings.TrimSpace(clipRunes(last.Delivery.Note, 160)); note != "" {
				ui.Text(note).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
			}
			ui.Text(S("tasks.conflict.hint")).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(3))
			inFlight := t.detail != nil && (t.detail.State == tasks.StateQueued ||
				t.detail.State == tasks.StateRunning || t.detail.State == tasks.StateIntegrating)
			hasSession := last.Workspace.WorkspaceID != "" || last.Session.Session != ""
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				if last.Workspace.WorkspaceID != "" {
					ob := a.glassWordedButton("chat", S("tasks.action.openSession"), 12).Disabled(t.busy)
					ob.OnClick(func() {
						if t.busy {
							return
						}
						a.openTaskSession(t)
					})
				}
				if hasSession {
					resolve := a.glassWordedButton("check", S("tasks.conflict.resolve"), 12).Disabled(t.busy || inFlight)
					resolve.OnClick(func() {
						if t.busy || inFlight {
							return
						}
						a.taskAction("resolve_conflict")
					})
				}
				rb := a.glassWordedButton("refresh", S("tasks.conflict.retry"), 12).Disabled(t.busy || inFlight)
				rb.OnClick(func() {
					if t.busy {
						return
					}
					a.taskAction("merge")
				})
			})
		})
	case "unmerged":
		ui.Text(S("tasks.integrationHint.unmerged")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
	}
}

// taskDeliveryChoices are the task delivery modes; the empty value inherits the
// space default.
var taskDeliveryChoices = []string{"", "auto", "manual", "none"}

// spaceDeliveryChoices are the space-level delivery modes.
var spaceDeliveryChoices = []string{"auto", "manual", "none"}

// isolationLabel maps one isolation value to its localized label.
func isolationLabel(v string) string {
	if v == "worktree" {
		return S("tasks.isolation.worktree")
	}
	return S("tasks.isolation.direct")
}

// deliveryChoiceLabel is the localized label shown for one delivery value.
func deliveryChoiceLabel(v string) string {
	if v == "" {
		return S("tasks.delivery.inherit")
	}
	return S("tasks.delivery." + v)
}

// labelsOf maps values to the labels a combobox displays.
func labelsOf(values []string, label func(string) string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = label(v)
	}
	return out
}

// chooseByLabel maps a combobox's displayed label back to its value.
func chooseByLabel(values []string, label func(string) string, shown string) (string, bool) {
	for _, v := range values {
		if label(v) == shown {
			return v, true
		}
	}
	return "", false
}

// moveStates are the targets the detail view's manual move offers.
var moveStates = []string{"backlog", "queued", "review", "done", "canceled"}

func moveStateLabel(v string) string { return S("tasks.state." + v) }

// openSpaceForm shows the space create/edit form; id "new" is a blank space.
func (a *App) openSpaceForm(id string) {
	t := a.tasks
	if t == nil {
		return
	}
	sf := &spaceForm{ID: id}
	sf.Isolation = "direct"
	sf.AutoSchedule = true
	sf.AutoCommit = true
	sf.AutoAccept = false
	sf.AutoMerge = false
	sf.AutoPushTarget = false
	sf.AutoRetry = false
	sf.MaxAutoRetries = "2"
	sf.Delivery = "manual"
	sf.TimeoutSeconds = "0"
	sf.picking = false
	sf.listDir = ""
	sf.listing = nil
	sf.listBusy = false
	sf.listErr = ""
	sf.repo = nil
	sf.inspectBusy = false
	sf.inspectErr = ""
	sf.branches = nil
	sf.branchTouched = id != "new"
	sf.nameTouched = id != "new"
	sf.Model = ""
	sf.Args = ""
	sf.AgentID = ""
	sf.models = nil
	sf.modelsFor = ""
	if id != "new" {
		for _, sp := range t.spaces {
			if sp.ID != id {
				continue
			}
			sf.ID = sp.ID
			sf.Revision = sp.Revision
			sf.Name = sp.Name
			sf.BaseDir = sp.BaseDir
			sf.Branch = sp.TargetBranch
			sf.Agent = sp.Agent
			sf.AgentID = sp.AgentID
			sf.Model = sp.Model
			sf.Args = sp.AgentArgs
			if sp.Concurrency > 0 {
				sf.Concurrency = strconv.Itoa(sp.Concurrency)
			}
			sf.Setup = sp.Hooks.Setup
			sf.Verify = sp.Hooks.Verify
			sf.Cleanup = sp.Hooks.Cleanup
			sf.Instructions = sp.Instructions
			sf.ReplyLanguage = sp.ReplyLanguage
			sf.Delivery = sp.Delivery
			sf.AutoAccept = !sp.HumanReview
			sf.AutoPushTarget = sp.AutoPushTarget
			sf.AutoSchedule = sp.AutoSchedule
			sf.AutoCommit = sp.AutoCommit
			sf.AutoMerge = sp.AutoMerge
			sf.AutoRetry = sp.AutoRetry
			if sp.MaxAutoRetries > 0 {
				sf.MaxAutoRetries = strconv.Itoa(sp.MaxAutoRetries)
			}
			sf.Isolation = sp.Isolation
			sf.advancedOpen = sp.Hooks.Setup != "" || sp.Hooks.Verify != "" || sp.Hooks.Cleanup != "" ||
				!sp.AutoSchedule || sp.AutoRetry || sp.TimeoutSeconds > 0 || sp.MaxAutoRetries != 2
			if sf.Isolation == "" {
				sf.Isolation = "direct"
			}
			if sp.TimeoutSeconds > 0 {
				sf.TimeoutSeconds = strconv.Itoa(sp.TimeoutSeconds)
			}
			break
		}
	} else {
		sf.Branch = "main"
		sf.Concurrency = "2"
	}
	sf.nameSig = ui.NewSignal(sf.Name)
	sf.dirSig = ui.NewSignal(sf.BaseDir)
	sf.branchSig = ui.NewSignal(sf.Branch)
	sf.agentSig = ui.NewSignal(sf.Agent)
	sf.agentIDName = ui.NewSignal(a.agentLabel(t, sf.AgentID))
	sf.concSig = ui.NewSignal(sf.Concurrency)
	sf.setupSig = ui.NewSignal(sf.Setup)
	sf.verifySig = ui.NewSignal(sf.Verify)
	sf.cleanupSig = ui.NewSignal(sf.Cleanup)
	sf.isoSig = ui.NewSignal(isolationLabel(sf.Isolation))
	sf.timeoutSig = ui.NewSignal(sf.TimeoutSeconds)
	sf.maxRetriesSig = ui.NewSignal(sf.MaxAutoRetries)
	sf.instrSig = ui.NewSignal(sf.Instructions)
	sf.replyLangSig = ui.NewSignal(sf.ReplyLanguage)
	sf.deliverySig = ui.NewSignal(deliveryChoiceLabel(sf.Delivery))
	sf.advancedSig = ui.NewSignal(sf.advancedOpen)
	sf.autoScheduleSig = ui.NewSignal(sf.AutoSchedule)
	sf.autoCommitSig = ui.NewSignal(sf.AutoCommit)
	sf.autoAcceptSig = ui.NewSignal(sf.AutoAccept)
	sf.autoMergeSig = ui.NewSignal(sf.AutoMerge)
	sf.autoPushTargetSig = ui.NewSignal(sf.AutoPushTarget)
	sf.autoRetrySig = ui.NewSignal(sf.AutoRetry)
	t.sf = sf
	t.spaceEdit = id
	t.delID = ""
	t.spaceErr = ""
	if id != "new" && strings.TrimSpace(sf.BaseDir) != "" {
		a.inspectSpaceDir()
	}
	a.loadTaskModels(sf)
	a.refresh()
}

// loadTaskModels fetches the agent's local model catalog for the form in the
// background so the model field can offer suggestions.
func (a *App) loadTaskModels(sf *spaceForm) {
	kind := strings.TrimSpace(sf.Agent)
	if kind == "" || sf.modelsFor == kind {
		return
	}
	t := a.tasks
	if t == nil {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		return
	}
	sf.modelsBusy = true
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cat, err := tasks.NewClient(env.Base, env.hc, env.Token).AgentModels(ctx, kind)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.sf != sf {
				return
			}
			sf.modelsBusy = false
			if err == nil {
				sf.models = append([]string(nil), cat.Models...)
				sf.modelsFor = kind
			}
			a.bump()
		})
	}()
}

// openDirPicker opens the folder browser under the directory field, starting
// from the form's current path.
func (a *App) openDirPicker() {
	t := a.tasks
	if t == nil || t.sf == nil {
		return
	}
	sf := t.sf
	sf.picking = true
	if sf.listDir == "" {
		sf.listDir = strings.TrimSpace(sf.BaseDir)
	}
	a.loadSpaceDirs(sf.listDir)
	a.refresh()
}

// loadSpaceDirs lists the subdirectories of dir for the folder browser.
func (a *App) loadSpaceDirs(dir string) {
	t := a.tasks
	if t == nil || t.sf == nil {
		return
	}
	sf := t.sf
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		sf.listBusy = false
		sf.listErr = S("tasks.noEnv")
		a.toastErr(sf.listErr)
		a.refresh()
		return
	}
	sf.listBusy = true
	sf.listErr = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		ls, err := cl.BrowseDirs(ctx, dir)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.sf != sf {
				return
			}
			sf.listBusy = false
			if err != nil {
				sf.listErr = err.Error()
				a.toastErr(sf.listErr)
				a.bump()
				return
			}
			sf.listDir = ls.Dir
			sf.listing = &ls
			a.bump()
		})
	}()
}

// autoSpaceName fills the space name from the folder name while the user has
// not typed a name of their own.
func (a *App) autoSpaceName(sf *spaceForm, dir string) {
	if sf.nameTouched {
		return
	}
	b := filepath.Base(filepath.Clean(strings.TrimSpace(dir)))
	if b == "." || b == "/" || b == "" {
		return
	}
	sf.Name = b
	if sf.nameSig != nil {
		sf.nameSig.Set(b)
	}
}

// pickSpaceDir uses path as the form's repository directory and reads its
// branches.
func (a *App) pickSpaceDir(path string) {
	t := a.tasks
	if t == nil || t.sf == nil {
		return
	}
	sf := t.sf
	sf.BaseDir = path
	a.autoSpaceName(sf, path)
	if sf.dirSig != nil {
		sf.dirSig.Set(path)
	}
	sf.picking = false
	sf.listErr = ""
	sf.repo = nil
	sf.branches = nil
	sf.branchTouched = false
	a.inspectSpaceDir()
	a.refresh()
}

// inspectSpaceDir reads the git state and branches of the form's directory.
func (a *App) inspectSpaceDir() {
	t := a.tasks
	if t == nil || t.sf == nil {
		return
	}
	sf := t.sf
	dir := strings.TrimSpace(sf.BaseDir)
	if dir == "" {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		sf.inspectBusy = false
		sf.inspectErr = S("tasks.noEnv")
		a.toastErr(sf.inspectErr)
		a.refresh()
		return
	}
	sf.inspectBusy = true
	sf.inspectErr = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		info, err := cl.InspectRepo(ctx, dir, "")
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.sf != sf {
				return
			}
			sf.inspectBusy = false
			if err != nil {
				sf.inspectErr = err.Error()
				a.toastErr(sf.inspectErr)
				sf.repo = nil
				a.bump()
				return
			}
			sf.repo = &info
			sf.inspectErr = ""
			if !info.IsRepo && sf.Isolation != "direct" {
				sf.Isolation = "direct"
				if sf.isoSig != nil {
					sf.isoSig.Set(S("tasks.isolation.direct"))
				}
			}
			if info.IsRepo {
				sf.branches = info.Branches
				if sf.branches == nil {
					sf.branches = []string{}
				}
				if !sf.branchTouched {
					b := info.Branch
					if b == "" {
						b = "main"
					}
					sf.Branch = b
					if sf.branchSig != nil {
						sf.branchSig.Set(b)
					}
				}
			}
			a.bump()
		})
	}()
}

// initSpaceDir initializes a git repository in the form's directory, then
// reads its state again.
func (a *App) initSpaceDir() {
	t := a.tasks
	if t == nil || t.sf == nil {
		return
	}
	sf := t.sf
	dir := strings.TrimSpace(sf.BaseDir)
	if dir == "" {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		sf.inspectBusy = false
		sf.inspectErr = S("tasks.noEnv")
		a.toastErr(sf.inspectErr)
		a.refresh()
		return
	}
	branch := strings.TrimSpace(sf.Branch)
	if branch == "" {
		branch = "main"
	}
	sf.inspectBusy = true
	sf.inspectErr = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		_, err := cl.InitRepo(ctx, dir, branch, "", "", true)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.sf != sf {
				return
			}
			sf.inspectBusy = false
			if err != nil {
				sf.inspectErr = err.Error()
				a.bump()
				return
			}
			a.inspectSpaceDir()
		})
	}()
}

// closeSpaceForm leaves the form without saving.
func (a *App) closeSpaceForm() {
	t := a.tasks
	if t == nil || (t.sf != nil && t.sf.busy) {
		return
	}
	t.spaceEdit = ""
	t.sf = nil
	t.delID = ""
	a.refresh()
}

// spaceRemoteFor keeps a configured remote, or picks origin (then the first
// remote) from the inspected repository so auto push has a target.
func spaceRemoteFor(repo *tasks.RepoInfo, current string) string {
	if r := strings.TrimSpace(current); r != "" {
		return r
	}
	if repo == nil {
		return ""
	}
	for _, r := range repo.Remotes {
		if r == "origin" {
			return r
		}
	}
	if len(repo.Remotes) > 0 {
		return repo.Remotes[0]
	}
	return ""
}

// saveSpace creates or updates the space in the open form and reloads the
// list on success, keeping the form with the server's message on failure.
func (a *App) saveSpace() {
	t := a.tasks
	if t == nil || t.sf == nil || t.sf.busy {
		return
	}
	sf := t.sf
	name := strings.TrimSpace(sf.Name)
	dir := strings.TrimSpace(sf.BaseDir)
	branch := strings.TrimSpace(sf.Branch)
	agent := strings.TrimSpace(sf.Agent)
	if name == "" || dir == "" || branch == "" || agent == "" {
		sf.err = S("tasks.spaces.need")
		a.toastErr(sf.err)
		a.refresh()
		return
	}
	conc := 0
	if v := strings.TrimSpace(sf.Concurrency); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			sf.err = err.Error()
			a.toastErr(sf.err)
			a.refresh()
			return
		}
		conc = n
	}
	timeout := 0
	if v := strings.TrimSpace(sf.TimeoutSeconds); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 604800 {
			sf.err = S("tasks.space.timeout") + ": " + "0..604800"
			a.toastErr(sf.err)
			a.refresh()
			return
		}
		timeout = n
	}
	maxRetries := 2
	if v := strings.TrimSpace(sf.MaxAutoRetries); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 10 {
			sf.err = S("tasks.space.retryCount") + ": " + "1..10"
			a.toastErr(sf.err)
			a.refresh()
			return
		}
		maxRetries = n
	}
	isolation := strings.TrimSpace(sf.Isolation)
	if isolation == "" || (isolation != "direct" && isolation != "worktree") {
		isolation = "direct"
	}
	if sf.repo != nil && !sf.repo.IsRepo {
		isolation = "direct"
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		sf.err = S("tasks.noEnv")
		a.toastErr(sf.err)
		a.refresh()
		return
	}
	edit := t.spaceEdit
	var sp tasks.Space
	if edit != "new" {
		found := false
		for _, ex := range t.spaces {
			if ex.ID == edit {
				sp = ex
				found = true
				break
			}
		}
		if !found {
			sf.err = S("tasks.noEnv")
			a.toastErr(sf.err)
			a.refresh()
			return
		}
	}
	delivery := strings.TrimSpace(sf.Delivery)
	autoMerge := sf.AutoMerge
	humanReview := !sf.AutoAccept
	switch {
	case delivery == "none" && !autoMerge:
		// Keep research/question spaces as no-delivery.
		humanReview = false
	case humanReview:
		delivery = "manual"
	default:
		// Legacy readers understand auto as "no review"; the explicit
		// auto_merge and human_review switches remain authoritative.
		delivery = "auto"
	}
	fields := map[string]any{
		"name":             name,
		"base_dir":         dir,
		"target_branch":    branch,
		"agent":            agent,
		"agent_id":         sf.AgentID,
		"model":            sf.Model,
		"agent_args":       sf.Args,
		"instructions":     strings.TrimSpace(sf.Instructions),
		"reply_language":   strings.TrimSpace(sf.ReplyLanguage),
		"concurrency":      conc,
		"isolation":        isolation,
		"delivery":         delivery,
		"auto_schedule":    sf.AutoSchedule,
		"auto_commit":      sf.AutoCommit,
		"auto_merge":       autoMerge,
		"auto_push_target": sf.AutoPushTarget,
		"auto_retry":       sf.AutoRetry,
		"max_auto_retries": maxRetries,
		"human_review":     humanReview,
		"timeout_seconds":  timeout,
		"hooks": tasks.Hooks{
			Setup:   strings.TrimSpace(sf.Setup),
			Verify:  strings.TrimSpace(sf.Verify),
			Cleanup: strings.TrimSpace(sf.Cleanup),
		},
	}
	remote := ""
	if edit != "new" {
		remote = sp.Remote
	}
	if remote = spaceRemoteFor(sf.repo, remote); remote != "" {
		fields["remote"] = remote
	}
	if edit != "new" {
		fields["revision"] = sp.Revision
		if sp.Executor != "" {
			fields["executor"] = sp.Executor
		}
		if sp.Target != "" {
			fields["target"] = sp.Target
		}
	}
	sf.busy = true
	sf.err = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		var saved tasks.Space
		var err error
		if edit == "new" {
			saved, err = cl.CreateSpaceFields(ctx, fields)
		} else {
			saved, err = cl.UpdateSpaceFields(ctx, sp.ID, fields)
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.sf != sf {
				return
			}
			sf.busy = false
			if err != nil {
				sf.err = err.Error()
				a.toastErr(sf.err)
				a.bump()
				return
			}
			cur.managing = false
			cur.spaceEdit = ""
			cur.sf = nil
			cur.delID = ""
			cur.spaceErr = ""
			cur.space = saved.ID
			a.refreshTasks()
		})
	}()
}

// deleteSpace removes a space in the background and reloads the list on
// success, keeping the server's message on failure.
func (a *App) deleteSpace(id string) {
	t := a.tasks
	if t == nil || id == "" {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.spaceErr = S("tasks.noEnv")
		a.toastErr(t.spaceErr)
		a.refresh()
		return
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		err := cl.DeleteSpace(ctx, id)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			if err != nil {
				cur.spaceErr = err.Error()
				a.toastErr(cur.spaceErr)
				a.bump()
				return
			}
			if cur.space == id {
				cur.space = ""
				cur.list = nil
				cur.loaded = false
			}
			cur.delID = ""
			cur.spaceErr = ""
			a.refreshTasks()
		})
	}()
}

// tasksAgentsSection is the Agents block at the bottom of the space manager:
// a heading with the count, the new-agent action, and the agent rows.
func (a *App) tasksAgentsSection(t *tasksOverview) {
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.Text(S("tasks.agents.title")+" · "+strconv.Itoa(len(t.agents))).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Grow(1))
		if a.phone() {
			add := a.tasksPhonePillButton("plus", S("tasks.agents.new"), S("tasks.agents.new"), a.actionSize(), 12, false)
			add.OnClick(func() { a.openAgentForm(nil) })
			return
		}
		bareIconSquare("plus", S("tasks.agents.new"), a.actionSize()).OnClick(func() {
			a.openAgentForm(nil)
		})
	})
	if len(t.agents) == 0 {
		ui.Text(S("tasks.agents.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(3))
		return
	}
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		for _, ag := range t.agents {
			ag := ag
			row := ui.Row().Key(ag.ID).Style(
				s.Gap(Space8), s.Align(s.Center), s.Padding(Space8, Space8), s.Radius(RadiusCard),
				s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
			)
			row.Children(func() {
				ui.Text(ag.Name+" · "+ag.Kind).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			})
			row.OnClick(func() { a.openAgentForm(&ag) })
		}
	})
}

// openAgentForm shows the agent create/edit form; nil creates a blank agent.
func (a *App) openAgentForm(ag *tasks.Agent) {
	t := a.tasks
	if t == nil {
		return
	}
	af := &agentForm{Kind: "pi"}
	if ag != nil {
		af.ID = ag.ID
		af.Name = ag.Name
		af.Kind = ag.Kind
		af.Model = ag.Model
		af.Args = ag.Args
		af.Instructions = ag.Instructions
		af.revision = ag.Revision
	}
	af.nameSig = ui.NewSignal(af.Name)
	af.kindSig = ui.NewSignal(af.Kind)
	af.modelSig = ui.NewSignal(af.Model)
	af.argsSig = ui.NewSignal(af.Args)
	af.instrSig = ui.NewSignal(af.Instructions)
	t.af = af
	if ag != nil {
		t.agentEdit = ag.ID
	} else {
		t.agentEdit = "new"
	}
	t.agentModels = nil
	t.agentModelsFor = ""
	a.loadAgentModels(af)
	a.refresh()
}

// closeAgentForm leaves the agent form without saving.
func (a *App) closeAgentForm() {
	t := a.tasks
	if t == nil || (t.af != nil && t.af.busy) {
		return
	}
	t.agentEdit = ""
	t.af = nil
	t.agentModels = nil
	t.agentModelsFor = ""
	a.refresh()
}

// loadAgentModels fetches the model catalog for the form's current kind.
func (a *App) loadAgentModels(af *agentForm) {
	kind := strings.TrimSpace(af.Kind)
	if kind == "" || a.tasks.agentModelsFor == kind {
		return
	}
	t := a.tasks
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		return
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cat, err := tasks.NewClient(env.Base, env.hc, env.Token).AgentModels(ctx, kind)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.af != af {
				return
			}
			if err == nil {
				cur.agentModels = append([]string(nil), cat.Models...)
				cur.agentModelsFor = kind
				a.bump()
			}
		})
	}()
}

// saveAgentForm creates or updates the agent in the open form, then reloads
// agents and the open panel so space and task pickers update.
func (a *App) saveAgentForm() {
	t := a.tasks
	if t == nil || t.af == nil || t.af.busy {
		return
	}
	af := t.af
	name := strings.TrimSpace(af.Name)
	if name == "" {
		af.err = S("tasks.agent.name") + " *"
		a.toastErr(af.err)
		a.refresh()
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		af.err = S("tasks.noEnv")
		a.toastErr(af.err)
		a.refresh()
		return
	}
	edit := t.agentEdit
	payload := tasks.Agent{
		ID: af.ID, Name: name, Kind: strings.TrimSpace(af.Kind), Model: strings.TrimSpace(af.Model),
		Args: strings.TrimSpace(af.Args), Instructions: af.Instructions, Revision: af.revision,
	}
	if payload.Kind == "" {
		payload.Kind = "pi"
	}
	af.busy = true
	af.err = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		var saved tasks.Agent
		var err error
		if edit == "new" {
			saved, err = cl.CreateAgent(ctx, payload)
		} else {
			saved, err = cl.UpdateAgent(ctx, payload)
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.af != af {
				return
			}
			af.busy = false
			if err != nil {
				af.err = err.Error()
				a.toastErr(af.err)
				a.bump()
				return
			}
			cur.agentEdit = ""
			cur.af = nil
			cur.agentModels = nil
			cur.agentModelsFor = ""
			cur.agentsBusy = true
			a.refresh()
			go func() {
				ctx2, cancel2 := context.WithTimeout(parent, 10*time.Second)
				defer cancel2()
				agents, lerr := cl.ListAgents(ctx2)
				a.updateQuiet(func() {
					c := a.tasks
					if c == nil {
						return
					}
					c.agentsBusy = false
					if lerr == nil {
						c.agents = agents
					}
					_ = saved
					a.refresh()
				})
			}()
		})
	}()
}

// deleteAgent asks once and then removes the agent in the open form.
func (a *App) deleteAgent(id string) {
	t := a.tasks
	if t == nil || id == "" || t.agentsBusy {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		if t.af != nil {
			t.af.err = S("tasks.noEnv")
		}
		a.toastErr(S("tasks.noEnv"))
		a.refresh()
		return
	}
	t.agentsBusy = true
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		err := cl.DeleteAgent(ctx, id)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.agentsBusy = false
			if err != nil {
				if cur.af != nil {
					cur.af.err = err.Error()
				}
				a.toastErr(err.Error())
				a.bump()
				return
			}
			if cur.agentEdit == id {
				cur.agentEdit = ""
				cur.af = nil
			}
			cur.agentModels = nil
			cur.agentModelsFor = ""
			a.refresh()
			go func() {
				ctx2, cancel2 := context.WithTimeout(parent, 10*time.Second)
				defer cancel2()
				agents, lerr := cl.ListAgents(ctx2)
				a.updateQuiet(func() {
					c := a.tasks
					if c == nil {
						return
					}
					if lerr == nil {
						c.agents = agents
					}
					a.refresh()
				})
			}()
		})
	}()
}

// tasksAgentForm renders the agent create/edit form: name, kind, model, args,
// instructions, with save, delete (when editing) and cancel.
func (a *App) tasksAgentForm(t *tasksOverview) {
	af := t.af
	if af == nil {
		return
	}
	if af.nameSig == nil {
		af.nameSig = ui.NewSignal(af.Name)
	}
	if af.kindSig == nil {
		af.kindSig = ui.NewSignal(af.Kind)
	}
	if af.modelSig == nil {
		af.modelSig = ui.NewSignal(af.Model)
	}
	if af.argsSig == nil {
		af.argsSig = ui.NewSignal(af.Args)
	}
	if af.instrSig == nil {
		af.instrSig = ui.NewSignal(af.Instructions)
	}
	nameSig, kindSig, modelSig, argsSig, instrSig := af.nameSig, af.kindSig, af.modelSig, af.argsSig, af.instrSig
	ui.Watch(func() string { return nameSig.Get() }, func(v, _ string) { af.Name = v })
	ui.Watch(func() string { return kindSig.Get() }, func(v, _ string) {
		if v != af.Kind {
			af.Kind = v
			t.agentModels = nil
			t.agentModelsFor = ""
			a.loadAgentModels(af)
		}
	})
	ui.Watch(func() string { return modelSig.Get() }, func(v, _ string) { af.Model = v })
	ui.Watch(func() string { return argsSig.Get() }, func(v, _ string) { af.Args = v })
	ui.Watch(func() string { return instrSig.Get() }, func(v, _ string) { af.Instructions = v })
	ui.Column().Style(s.Gap(Space12), s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		if a.phone() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text(S("tasks.agents.new")).Style(
					s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
				)
			})
		}
		ui.ScrollView().Key("tasks-agent-form").TrackScroll(a.tasks.formScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(Space12), s.Padding(0, Space8, Space8, 0), s.Width(s.Fill)).Children(func() {
				name := a.formInput(nameSig)
				name.Placeholder(S("tasks.agent.name"))
				a.spaceField("tasks.agent.name", name)
				a.taskSelectField("tasks.agent.kind", kindSig, func() []string { return agentKinds })
				model := a.taskSuggestions(modelSig, func() []string { a.rev.Get(); return t.agentModels })
				model.Label(S("tasks.agent.model")).Placeholder(S("tasks.space.modelDefault"))
				model.Element = model.Element.Style(s.Width(s.Fill))
				a.spaceField("tasks.agent.model", model)
				args := a.formInput(argsSig)
				args.Placeholder(S("tasks.space.argsHint"))
				a.spaceField("tasks.agent.args", args)
				instr := a.formTextArea(a.textArea(instrSig))
				instr.Placeholder(S("tasks.agent.instructionsHint"))
				instr.Label(S("tasks.agent.instructions"))
				instr.Lines(4, 8)
				areaField := a.spaceAreaField("tasks.agent.instructions", instr)
				areaField.Children(func() {
					a.spaceHint(S("tasks.agent.instructionsHint"))
				})
			})
		})
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			save := a.primaryButton(S("tasks.agent.save")).Disabled(func() bool { a.rev.Get(); return af.busy })
			save.OnClick(func() { a.saveAgentForm() })
			if t.agentEdit != "new" && af.ID != "" {
				del := a.button(S("tasks.agent.delete")).Disabled(func() bool { a.rev.Get(); return af.busy })
				del.OnClick(func() {
					a.confirm = confirmState{
						open:   true,
						title:  S("tasks.agent.delete"),
						body:   S("tasks.agent.deleteConfirm"),
						action: S("tasks.agent.delete"),
						onYes:  func() { a.deleteAgent(af.ID) },
					}
					a.refresh()
				})
			}
			a.button(S("tasks.cancel")).Disabled(func() bool { a.rev.Get(); return af.busy }).OnClick(func() {
				a.closeAgentForm()
			})
		})
	})
}

// spaceSection names one block of the space form: a bold heading with a rule
// that visually separates it from the block above.
func (a *App) spaceSection(titleKey string) ui.Element {
	row := ui.Row().Style(
		s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill), s.Padding(Space4, 0, 0, 0),
	)
	row.Children(func() {
		ui.Text(S(titleKey)).Style(
			s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.NoShrink(true),
		)
		ui.Box().Style(s.Height(1), s.Grow(1), s.MinWidth(0), s.Background(a.pal.Stroke))
	})
	return row
}

// spaceCard groups one settings section in a quiet panel so a long form
// reads as a few clear blocks rather than one continuous column.
func (a *App) spaceCard(titleKey string, body func()) ui.Element {
	card := ui.Column().Style(
		s.Width(s.Fill), s.Gap(Space12), s.Padding(Space12),
		s.Radius(RadiusCard), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
		s.Background(a.pal.tasksCardFill()),
	)
	card.Children(func() {
		a.spaceSection(titleKey)
		body()
	})
	return card
}

// spaceHint is the muted one-line explanation under a field.
func (a *App) spaceHint(text string) ui.Element {
	return ui.Text(text).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxWidth(s.Fill))
}

// spaceField lays out one labelled space form field: a visible label above
// the input, with any hint added below by the caller.
func (a *App) spaceField(labelKey string, in *ui.TextInputElement) ui.Element {
	col := ui.Column().Style(s.Gap(Space4), s.Width(s.Fill))
	col.Children(func() {
		a.taskFieldLabel(labelKey)
		in.Label(S(labelKey))
		in.Element = in.Element.Style(s.Width(s.Fill))
		in.Element.ReparentTo(col)
	})
	return col
}

// spaceAreaField is spaceField for a multi-line hook command field.
func (a *App) spaceAreaField(labelKey string, area *ui.TextAreaElement) ui.Element {
	col := ui.Column().Style(s.Gap(Space4), s.Width(s.Fill))
	col.Children(func() {
		a.taskFieldLabel(labelKey)
		area.Label(S(labelKey))
		area.Element = area.Element.Style(s.Width(s.Fill))
		area.Element.ReparentTo(col)
	})
	return col
}

// tasksSpacePicker renders the folder browser under the directory field.
func (a *App) tasksSpacePicker(sf *spaceForm) {
	box := ui.Box().Style(
		s.Width(s.Fill), s.Padding(Space8), s.Radius(RadiusCard),
		s.BorderWidth(1), s.BorderColor(a.pal.Stroke), s.Background(a.pal.tasksCardFill()),
	)
	box.Children(func() {
		ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
				ui.Text(S("tasks.space.pickTitle")).Style(s.FontSize(12), s.TextColor(a.pal.Text))
				ui.Text(sf.listDir).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			})
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				parent := ""
				if sf.listing != nil {
					parent = sf.listing.Parent
				}
				if parent != "" {
					upLabel := S("tasks.space.pickUp")
					if a.phone() {
						up := a.tasksPhonePillButton("arrow-up", upLabel, upLabel, a.actionSize(), 12, false)
						up.OnClick(func() { a.loadSpaceDirs(parent) })
					} else {
						bareIconSquare("arrow-up", upLabel, a.actionSize()).OnClick(func() {
							a.loadSpaceDirs(parent)
						})
					}
				}
				a.button(S("tasks.space.pickHere")).OnClick(func() {
					a.pickSpaceDir(sf.listDir)
				})
				a.button(S("tasks.cancel")).OnClick(func() {
					sf.picking = false
					a.refresh()
				})
			})
			if sf.listBusy {
				ui.Text(S("tasks.loading")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
			}
			if sf.listing != nil && !sf.listBusy {
				if len(sf.listing.Entries) == 0 {
					ui.Text(S("tasks.space.pickEmpty")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
				}
				ui.ScrollView().Key("tasks-dir-list").TrackScroll(a.tasks.dirsScroll).Style(s.MaxHeight(240), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						for _, e := range sf.listing.Entries {
							e := e
							row := ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space4, Space8), s.Radius(RadiusCard), s.Hover(s.Background(a.pal.hoverWash()))).Children(func() {
								ui.Text(e.Name).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
								if e.IsRepo {
									ui.Text("git").Style(
										s.FontSize(10), s.TextColor(a.pal.Text3),
										s.Padding(Space4, Space8), s.Radius(RadiusPill), s.Background(a.pal.tasksCardFill()),
									)
								}
							})
							path := filepath.Join(sf.listDir, e.Name)
							row.OnClick(func() {
								a.loadSpaceDirs(path)
							})
						}
					})
				})
			}
		})
	})
}

// spacePickerKey covers the folder browser state shown under the directory
// field, so opening/navigating it updates without remounting the whole form.
func spacePickerKey(sf *spaceForm) string {
	if sf == nil || !sf.picking {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%t|%s|%t|%s", sf.picking, sf.listDir, sf.listBusy, sf.listErr)
	if sf.listing != nil {
		fmt.Fprintf(&b, "|%s|%s", sf.listing.Dir, sf.listing.Parent)
		for _, e := range sf.listing.Entries {
			fmt.Fprintf(&b, ";%s:%t", e.Name, e.IsRepo)
		}
	}
	return b.String()
}

// spaceRepoExtraKey covers the asynchronous repository inspection results and
// branch list shown beside the directory field.
func spaceRepoExtraKey(sf *spaceForm) string {
	if sf == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%t|%s|%t|%t", sf.inspectBusy, sf.inspectErr, sf.branchTouched, sf.Isolation != "direct")
	if sf.repo != nil {
		fmt.Fprintf(&b, "|repo:%t:%s:%d", sf.repo.IsRepo, sf.repo.Branch, len(sf.repo.Remotes))
	}
	fmt.Fprintf(&b, "|br:%s", strings.Join(sf.branches, ","))
	fmt.Fprintf(&b, "|mdl:%s:%d:%t", sf.modelsFor, len(sf.models), sf.modelsBusy)
	fmt.Fprintf(&b, "|ag:%s", sf.AgentID)
	return b.String()
}

// spaceBotExtrasKey covers the assigned-agent summary and custom kind/model
// fields visibility in the Bot card.
func (a *App) spaceBotExtrasKey(t *tasksOverview, sf *spaceForm) string {
	if sf == nil {
		return ""
	}
	assigned, ok := a.taskAgentByID(t, sf.AgentID)
	return fmt.Sprintf("%t|%s|%s|%s|%s", ok, assigned.Kind, assigned.Model, assigned.Args, sf.AgentID)
}

// spaceExtraCountKey covers the collapsed advanced-section summary count.
func spaceExtraCountKey(sf *spaceForm) string {
	if sf == nil {
		return ""
	}
	return fmt.Sprintf("%d|%t|%t|%s|%s|%s", spaceAdvancedCount(sf), sf.AutoSchedule, sf.AutoRetry, sf.TimeoutSeconds, sf.Setup, sf.Verify+sf.Cleanup)
}

// tasksSpaceForm renders the create/edit form: repository, bot, workspace
// instructions, execution/delivery, and a collapsed advanced section for the
// operator settings (hooks, retries, scheduling and timeout). Every field is a
// signal and asynchronous parts (folder browser, repository inspection,
// branches, model catalog, assigned agent) update through small DynamicOn
// regions, so the form stays mounted while typing, polling and resizing.
func (a *App) tasksSpaceForm(t *tasksOverview) {
	sf := t.sf
	if sf == nil {
		return
	}
	noGit := func() bool { return sf.repo != nil && !sf.repo.IsRepo }
	if sf.nameSig == nil {
		sf.nameSig = ui.NewSignal(sf.Name)
	}
	if sf.dirSig == nil {
		sf.dirSig = ui.NewSignal(sf.BaseDir)
	}
	if sf.branchSig == nil {
		sf.branchSig = ui.NewSignal(sf.Branch)
	}
	if sf.agentSig == nil {
		sf.agentSig = ui.NewSignal(sf.Agent)
	}
	if sf.modelSig == nil {
		sf.modelSig = ui.NewSignal(sf.Model)
	}
	if sf.argsSig == nil {
		sf.argsSig = ui.NewSignal(sf.Args)
	}
	if sf.instrSig == nil {
		sf.instrSig = ui.NewSignal(sf.Instructions)
	}
	if sf.replyLangSig == nil {
		sf.replyLangSig = ui.NewSignal(sf.ReplyLanguage)
	}
	if sf.concSig == nil {
		sf.concSig = ui.NewSignal(sf.Concurrency)
	}
	if sf.setupSig == nil {
		sf.setupSig = ui.NewSignal(sf.Setup)
	}
	if sf.verifySig == nil {
		sf.verifySig = ui.NewSignal(sf.Verify)
	}
	if sf.cleanupSig == nil {
		sf.cleanupSig = ui.NewSignal(sf.Cleanup)
	}
	if sf.isoSig == nil {
		sf.isoSig = ui.NewSignal(isolationLabel(sf.Isolation))
	}
	if sf.timeoutSig == nil {
		sf.timeoutSig = ui.NewSignal(sf.TimeoutSeconds)
	}
	if sf.maxRetriesSig == nil {
		sf.maxRetriesSig = ui.NewSignal(sf.MaxAutoRetries)
	}
	if sf.deliverySig == nil {
		sf.deliverySig = ui.NewSignal(deliveryChoiceLabel(sf.Delivery))
	}
	if sf.advancedSig == nil {
		sf.advancedSig = ui.NewSignal(sf.advancedOpen)
	}
	if sf.autoScheduleSig == nil {
		sf.autoScheduleSig = ui.NewSignal(sf.AutoSchedule)
	}
	if sf.autoCommitSig == nil {
		sf.autoCommitSig = ui.NewSignal(sf.AutoCommit)
	}
	if sf.autoAcceptSig == nil {
		sf.autoAcceptSig = ui.NewSignal(sf.AutoAccept)
	}
	if sf.autoMergeSig == nil {
		sf.autoMergeSig = ui.NewSignal(sf.AutoMerge)
	}
	if sf.autoPushTargetSig == nil {
		sf.autoPushTargetSig = ui.NewSignal(sf.AutoPushTarget)
	}
	if sf.autoRetrySig == nil {
		sf.autoRetrySig = ui.NewSignal(sf.AutoRetry)
	}
	nameSig, dirSig, branchSig := sf.nameSig, sf.dirSig, sf.branchSig
	agentSig, concSig := sf.agentSig, sf.concSig
	modelSig, argsSig, instrSig, replyLangSig := sf.modelSig, sf.argsSig, sf.instrSig, sf.replyLangSig
	setupSig, verifySig, cleanupSig := sf.setupSig, sf.verifySig, sf.cleanupSig
	isoSig, timeoutSig := sf.isoSig, sf.timeoutSig
	maxRetriesSig := sf.maxRetriesSig
	deliverySig, advancedSig := sf.deliverySig, sf.advancedSig
	autoScheduleSig, autoCommitSig, autoAcceptSig := sf.autoScheduleSig, sf.autoCommitSig, sf.autoAcceptSig
	autoMergeSig, autoPushTargetSig, autoRetrySig := sf.autoMergeSig, sf.autoPushTargetSig, sf.autoRetrySig
	ui.Watch(func() string { return nameSig.Get() }, func(v, _ string) {
		if v != sf.Name {
			sf.Name = v
			sf.nameTouched = true
		}
	})
	ui.Watch(func() string { return dirSig.Get() }, func(v, _ string) {
		sf.BaseDir = v
		a.autoSpaceName(sf, v)
	})
	ui.Watch(func() string { return branchSig.Get() }, func(v, _ string) {
		if v != sf.Branch {
			sf.Branch = v
			sf.branchTouched = true
		}
	})
	ui.Watch(func() string { return agentSig.Get() }, func(v, _ string) {
		if v != sf.Agent {
			sf.Agent = v
			sf.modelsFor = ""
			sf.models = nil
			a.loadTaskModels(sf)
		}
	})
	ui.Watch(func() string { return modelSig.Get() }, func(v, _ string) { sf.Model = v })
	ui.Watch(func() string { return argsSig.Get() }, func(v, _ string) { sf.Args = v })
	ui.Watch(func() string { return instrSig.Get() }, func(v, _ string) { sf.Instructions = v })
	ui.Watch(func() string { return replyLangSig.Get() }, func(v, _ string) { sf.ReplyLanguage = v })
	ui.Watch(func() string { return concSig.Get() }, func(v, _ string) { sf.Concurrency = v })
	ui.Watch(func() string { return setupSig.Get() }, func(v, _ string) { sf.Setup = v })
	ui.Watch(func() string { return verifySig.Get() }, func(v, _ string) { sf.Verify = v })
	ui.Watch(func() string { return cleanupSig.Get() }, func(v, _ string) { sf.Cleanup = v })
	ui.Watch(func() string { return isoSig.Get() }, func(v, _ string) {
		if v == S("tasks.isolation.worktree") {
			if noGit() {
				sf.Isolation = "direct"
				isoSig.Set(S("tasks.isolation.direct"))
				return
			}
			sf.Isolation = "worktree"
			return
		}
		sf.Isolation = "direct"
	})
	ui.Watch(func() string { return timeoutSig.Get() }, func(v, _ string) { sf.TimeoutSeconds = v })
	ui.Watch(func() string { return maxRetriesSig.Get() }, func(v, _ string) { sf.MaxAutoRetries = v })
	ui.Watch(func() string { return deliverySig.Get() }, func(v, _ string) {
		if d, ok := chooseByLabel(spaceDeliveryChoices, deliveryChoiceLabel, v); ok {
			sf.Delivery = d
		}
	})
	ui.Watch(func() bool { return autoScheduleSig.Get() }, func(v, _ bool) { sf.AutoSchedule = v })
	ui.Watch(func() bool { return autoCommitSig.Get() }, func(v, _ bool) { sf.AutoCommit = v })
	ui.Watch(func() bool { return autoAcceptSig.Get() }, func(v, _ bool) { sf.AutoAccept = v })
	ui.Watch(func() bool { return autoMergeSig.Get() }, func(v, _ bool) { sf.AutoMerge = v })
	ui.Watch(func() bool { return autoPushTargetSig.Get() }, func(v, _ bool) { sf.AutoPushTarget = v })
	ui.Watch(func() bool { return autoRetrySig.Get() }, func(v, _ bool) { sf.AutoRetry = v })
	ui.Watch(func() bool { return advancedSig.Get() }, func(v, _ bool) { sf.advancedOpen = v })
	ui.Column().Style(s.Gap(Space12), s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.ScrollView().Key("tasks-space-form").TrackScroll(a.tasks.formScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(Space12), s.Padding(0, Space8, Space8, 0), s.Width(s.Fill)).Children(func() {
				twoCol := func(left, right func()) {
					if a.wideLayout && !a.phone() {
						ui.Row().Style(s.Gap(Space12), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
							left()
							right()
						})
						return
					}
					ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
						left()
						right()
					})
				}

				// Repository: directory, then name and target branch side by side.
				a.spaceCard("tasks.section.repo", func() {
					dir := a.formInput(dirSig)
					dirField := a.spaceField("tasks.space.dir", dir)
					dirRow := ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill))
					dir.Element = dir.Element.Style(s.Grow(1), s.MinWidth(0))
					dir.Element.ReparentTo(dirRow)
					dirRow.Children(func() {
						if a.phone() {
							pick := a.tasksPhonePillButton("folder", S("tasks.space.pick"), S("tasks.space.pick"), TouchTarget, 12, false)
							pick.OnClick(func() { a.openDirPicker() })
							return
						}
						a.glassIconSquare("folder", S("tasks.space.pick"), TouchTarget).OnClick(func() {
							a.openDirPicker()
						})
					})
					dirRow.ReparentTo(dirField)
					dirField.Children(func() {
						a.spaceHint(S("tasks.space.dirHint"))
						ui.DynamicOn(func() string {
							a.rev.Get()
							return spaceRepoExtraKey(sf)
						}, func(string) {
							ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
								inspectLabel := S("tasks.space.inspect")
								if sf.inspectBusy {
									inspectLabel = S("tasks.loading")
								}
								inspect := a.button(inspectLabel).Disabled(func() bool { a.rev.Get(); return sf.inspectBusy })
								inspect.OnClick(func() {
									a.inspectSpaceDir()
								})
								if sf.repo != nil && sf.repo.IsRepo {
									a.spaceHint(S("tasks.space.repoOk") + " · " + sf.repo.Branch)
								}
								if sf.repo != nil && !sf.repo.IsRepo {
									a.spaceHint(S("tasks.space.notRepo"))
									initBtn := a.button(S("tasks.space.init")).Disabled(func() bool { a.rev.Get(); return sf.inspectBusy })
									initBtn.OnClick(func() {
										a.initSpaceDir()
									})
								}
							})
						})
					})
					ui.DynamicOn(func() string {
						a.rev.Get()
						return spacePickerKey(sf)
					}, func(key string) {
						if key == "" {
							return
						}
						a.tasksSpacePicker(sf)
					})
					nameColumn := func() {
						name := a.formInput(nameSig)
						name.Placeholder(S("tasks.space.name"))
						nameField := a.spaceField("tasks.space.name", name)
						nameField.Children(func() {
							a.spaceHint(S("tasks.space.nameHint"))
						})
					}
					branchColumn := func() {
						branch := a.taskSuggestions(branchSig, func() []string { a.rev.Get(); return sf.branches })
						branch.Label(S("tasks.space.branch")).Placeholder(S("tasks.space.branch"))
						branch.Element = branch.Element.Style(s.Width(s.Fill))
						branchField := a.spaceField("tasks.space.branch", branch)
						branchField.Children(func() {
							a.spaceHint(S("tasks.space.branchHint"))
							if len(sf.branches) > 0 {
								a.spaceHint(fmt.Sprintf(S("tasks.space.branchCount"), len(sf.branches)))
							}
						})
					}
					twoCol(nameColumn, branchColumn)
				})

				// Bot: pick a saved configuration or tune one for this space.
				a.spaceCard("tasks.section.bot", func() {
					agentPickSig := sf.agentIDName
					if agentPickSig == nil {
						agentPickSig = ui.NewSignal(a.agentLabel(t, sf.AgentID))
						sf.agentIDName = agentPickSig
					}
					ui.Watch(func() string { return agentPickSig.Get() }, func(v, _ string) {
						if id, ok := a.agentIDByLabel(t, v); ok {
							if id != sf.AgentID {
								sf.AgentID = id
								if ag, ok := a.taskAgentByID(t, id); ok {
									if ag.Kind != "" {
										sf.Agent = ag.Kind
										if sf.agentSig != nil {
											sf.agentSig.Set(ag.Kind)
										}
										sf.modelsFor = ""
										sf.models = nil
										a.loadTaskModels(sf)
									}
									if ag.Model != "" {
										sf.Model = ag.Model
										if sf.modelSig != nil {
											sf.modelSig.Set(ag.Model)
										}
									}
								}
								a.refresh()
							}
						}
					})
					ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
						pickField := a.taskSelectField("tasks.space.botPicker", agentPickSig, func() []string { a.rev.Get(); return a.agentOptionLabels(t) })
						pickField.Children(func() {
							a.spaceHint(S("tasks.space.agentCustomHint"))
						})
					})
					ui.DynamicOn(func() string {
						a.rev.Get()
						return a.spaceBotExtrasKey(t, sf)
					}, func(string) {
						assigned, hasAssigned := a.taskAgentByID(t, sf.AgentID)
						if hasAssigned {
							summary := assigned.Kind
							if assigned.Model != "" {
								summary += " · " + assigned.Model
							}
							if assigned.Args != "" {
								summary += " · " + assigned.Args
							}
							if summary != "" {
								a.spaceHint(summary)
							}
						} else {
							agentColumn := func() {
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
									agent := a.taskSuggestions(agentSig, func() []string { return taskAgentChoices })
									agent.Label(S("tasks.space.agentKind")).Placeholder(S("tasks.space.agentKind"))
									agent.Element = agent.Element.Style(s.Width(s.Fill))
									agentField := a.spaceField("tasks.space.agentKind", agent)
									agentField.Children(func() {
										a.spaceHint(S("tasks.space.agentHint"))
									})
								})
							}
							modelColumn := func() {
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
									model := a.taskSuggestions(modelSig, func() []string { a.rev.Get(); return sf.models })
									model.Label(S("tasks.space.model")).Placeholder(S("tasks.space.modelDefault"))
									model.Element = model.Element.Style(s.Width(s.Fill))
									modelField := a.spaceField("tasks.space.model", model)
									modelField.Children(func() {
										ui.DynamicOn(func() string {
											a.rev.Get()
											return fmt.Sprintf("%t|%s|%d", sf.modelsBusy, sf.modelsFor, len(sf.models))
										}, func(string) {
											hint := S("tasks.space.modelHint")
											if sf.modelsBusy {
												hint += " " + S("tasks.loading")
											}
											a.spaceHint(hint)
										})
									})
								})
							}
							twoCol(agentColumn, modelColumn)
						}
					})
					ui.DynamicOn(func() string {
						a.rev.Get()
						_, hasAssigned := a.taskAgentByID(t, sf.AgentID)
						if hasAssigned {
							return ""
						}
						return sf.AgentID
					}, func(string) {
						_, hasAssigned := a.taskAgentByID(t, sf.AgentID)
						if hasAssigned {
							return
						}
						args := a.formInput(argsSig)
						args.Placeholder(S("tasks.space.argsPlaceholder"))
						argsField := a.spaceField("tasks.space.args", args)
						argsField.Children(func() {
							a.spaceHint(S("tasks.space.argsHint"))
						})
					})
					// Reply language: optional; when set the task prompt pins the
					// bot's answers to that language.
					ui.Column().Style(s.Width(s.Fill), s.MaxWidth(360)).Children(func() {
						lang := a.formInput(replyLangSig)
						lang.Placeholder(S("tasks.space.replyLanguagePlaceholder"))
						langField := a.spaceField("tasks.space.replyLanguage", lang)
						langField.Children(func() {
							a.spaceHint(S("tasks.space.replyLanguageHint"))
						})
					})
				})

				// Workspace instructions: shared context for every task here,
				// sent as plain prompt text so it works with every bot tool.
				a.spaceCard("tasks.section.instructions", func() {
					instr := a.formTextArea(a.textArea(instrSig))
					instr.Placeholder(S("tasks.space.instructionsHint"))
					instr.Label(S("tasks.space.instructions"))
					instr.Lines(3, 8)
					instr.Element = instr.Element.Style(s.Width(s.Fill))
					a.spaceHint(S("tasks.space.instructionsHint"))
				})

				// Execution & delivery: where a task runs, how many at once,
				// and what happens to the result when the bot finishes.
				a.spaceCard("tasks.section.run", func() {
					isolationColumn := func() {
						ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
							isoField := a.taskSelectField("tasks.space.isolation", isoSig, func() []string { a.rev.Get(); return a.spaceIsolationOptions() })
							isoField.Children(func() {
								a.spaceHint(S("tasks.space.isolationHint"))
								ui.DynamicOn(func() string {
									a.rev.Get()
									return fmt.Sprintf("%t|%t", sf.repo != nil, sf.repo != nil && !sf.repo.IsRepo)
								}, func(string) {
									if noGit() {
										a.spaceHint(S("tasks.space.isolationNeedsGit"))
									}
								})
							})
						})
					}
					concurrencyColumn := func() {
						ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
							conc := a.formInput(concSig)
							concField := a.spaceField("tasks.space.concurrency", conc)
							concField.Children(func() {
								a.spaceHint(S("tasks.space.concHint"))
							})
						})
					}
					twoCol(isolationColumn, concurrencyColumn)
					// Branch flow, split into four independent switches: commit the
					// task branch, accept verified runs automatically, merge the
					// accepted branch into the target branch, then push the target
					// branch after the merge completes.
					autoCommitColumn := func() {
						ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
							ui.Checkbox(autoCommitSig, S("tasks.space.autoCommit")).Style(s.FontSize(12))
							a.spaceHint(S("tasks.space.autoCommitHint"))
						})
					}
					autoAcceptColumn := func() {
						ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
							ui.Checkbox(autoAcceptSig, S("tasks.space.autoAccept")).Style(s.FontSize(12))
							a.spaceHint(S("tasks.space.autoAcceptHint"))
						})
					}
					twoCol(autoCommitColumn, autoAcceptColumn)
					autoMergeColumn := func() {
						ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
							ui.Checkbox(autoMergeSig, S("tasks.space.autoMerge")).Style(s.FontSize(12))
							a.spaceHint(S("tasks.space.autoMergeHint"))
						})
					}
					autoPushTargetColumn := func() {
						ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
							ui.Checkbox(autoPushTargetSig, S("tasks.space.autoPushTarget")).Style(s.FontSize(12))
							a.spaceHint(S("tasks.space.autoPushTargetHint"))
						})
					}
					twoCol(autoMergeColumn, autoPushTargetColumn)
					ui.DynamicOn(func() string {
						a.rev.Get()
						noRemote := sf.repo != nil && sf.repo.IsRepo && len(sf.repo.Remotes) == 0
						return fmt.Sprintf("%t", noRemote)
					}, func(string) {
						if sf.repo != nil && sf.repo.IsRepo && len(sf.repo.Remotes) == 0 {
							a.spaceHint(S("tasks.space.autoPushNoRemote"))
						}
					})
				})

				// Advanced: operator settings, folded away by default so the
				// ordinary flow only shows the settings that matter.
				ui.DynamicOn(func() bool { return advancedSig.Get() }, func(open bool) {
					row := ui.ButtonBase().Style(
						s.Width(s.Fill), s.Padding(Space8, Space8), s.Gap(Space8), s.Align(s.Center),
						s.Radius(RadiusControl), s.Hover(s.Background(a.pal.hoverWash())),
						ui.Animate(colourTransition()),
					).Label(S("tasks.space.advanced"))
					row.FocusRing(true)
					row.OnClick(func() {
						sf.advancedOpen = !open
						advancedSig.Set(!open)
					})
					row.Children(func() {
						a.disclosureChevron(open, 10)
						ui.Text(S("tasks.space.advanced")).Style(
							s.FontSize(FontBodySm), s.FontWeight(s.Bold), s.TextColor(a.pal.Text),
							s.Grow(1), s.MinWidth(0),
						)
						if !open {
							ui.DynamicOn(func() string {
								a.rev.Get()
								return spaceExtraCountKey(sf)
							}, func(string) {
								if n := spaceAdvancedCount(sf); n > 0 {
									ui.Text(fmt.Sprintf(S("tasks.space.advancedCount"), n)).Style(
										s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true),
									)
								}
							})
						}
					})
					if !open {
						a.spaceHint(S("tasks.space.advancedHint"))
						return
					}
					ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
						timeoutColumn := func() {
							ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
								timeout := a.formInput(timeoutSig)
								timeout.Placeholder(S("tasks.space.timeoutOff"))
								timeoutField := a.spaceField("tasks.space.timeout", timeout)
								timeoutField.Children(func() {
									a.spaceHint(S("tasks.space.timeoutHint"))
								})
							})
						}
						scheduleColumn := func() {
							ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
								ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
									ui.Checkbox(autoScheduleSig, S("tasks.space.autoSchedule")).Style(s.FontSize(12))
									a.spaceHint(S("tasks.space.autoScheduleHint"))
								})
								ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
									ui.Checkbox(autoRetrySig, S("tasks.space.autoRetry")).Style(s.FontSize(12))
									a.spaceHint(S("tasks.space.autoRetryHint"))
								})
								ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
									retries := a.formInput(maxRetriesSig)
									retries.Placeholder("2")
									retriesField := a.spaceField("tasks.space.retryCount", retries)
									retriesField.Children(func() {
										a.spaceHint(S("tasks.space.retryCountHint"))
									})
								})
							})
						}
						twoCol(timeoutColumn, scheduleColumn)
						// Hooks: the shell commands around a run. Kept in the
						// advanced section; most spaces never need them.
						a.spaceSection("tasks.section.hooks")
						a.spaceHint(S("tasks.space.hooksHint"))
						setup := a.formTextArea(a.textArea(setupSig))
						setup.Lines(2, 4)
						a.spaceAreaField("tasks.space.setup", setup)
						verify := a.formTextArea(a.textArea(verifySig))
						verify.Lines(2, 4)
						a.spaceAreaField("tasks.space.verify", verify)
						cleanup := a.formTextArea(a.textArea(cleanupSig))
						cleanup.Lines(2, 4)
						a.spaceAreaField("tasks.space.cleanup", cleanup)
					})
				})
			})
		})
		actions := []s.Attr{s.Gap(Space8), s.Align(s.Center)}
		if a.phone() {
			actions = append(actions, s.Width(s.Fill))
		} else {
			actions = append(actions, s.Wrap(true))
		}
		ui.Row().Style(actions...).Children(func() {
			save := a.primaryButton(S("tasks.spaces.save")).Disabled(func() bool { a.rev.Get(); return sf.busy })
			if a.phone() {
				save = save.Style(s.Grow(1), s.MinWidth(0))
			}
			save.OnClick(func() {
				a.saveSpace()
			})
			cancel := a.button(S("tasks.cancel")).Disabled(func() bool { a.rev.Get(); return sf.busy })
			if a.phone() {
				cancel = cancel.Style(s.Grow(1), s.MinWidth(0))
			}
			cancel.OnClick(func() {
				a.closeSpaceForm()
			})
		})
	})
}

// spaceIsolationOptions lists the isolation choices; the folder browser and
// repository inspection may turn the worktree option off.
func (a *App) spaceIsolationOptions() []string {
	sf := a.tasks.sf
	if sf != nil && sf.repo != nil && !sf.repo.IsRepo {
		return []string{S("tasks.isolation.direct")}
	}
	return []string{S("tasks.isolation.direct"), S("tasks.isolation.worktree")}
}

// spaceAdvancedCount reports how many advanced settings differ from the
// defaults, for the collapsed section's summary.
func spaceAdvancedCount(sf *spaceForm) int {
	n := 0
	if strings.TrimSpace(sf.Setup) != "" {
		n++
	}
	if strings.TrimSpace(sf.Verify) != "" {
		n++
	}
	if strings.TrimSpace(sf.Cleanup) != "" {
		n++
	}
	if v := strings.TrimSpace(sf.TimeoutSeconds); v != "" && v != "0" {
		n++
	}
	if !sf.AutoSchedule {
		n++
	}
	if sf.AutoRetry {
		n++
	}
	if v := strings.TrimSpace(sf.MaxAutoRetries); v != "" && v != "2" {
		n++
	}
	return n
}

// taskNumberLabel is the short label on list and board cards: the task's
// number, or the tail of its id for rows created before numbers existed.
func taskNumberLabel(tk tasks.Task) string {
	if tk.Number > 0 {
		return fmt.Sprintf("#%d", tk.Number)
	}
	return shortTaskID(tk.ID)
}

// shortTaskID keeps the tail of a task id, which is the part a person can tell
// apart at a glance.
func shortTaskID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[len(id)-8:]
}

// sidebarTasks floats the Tasks entry above the settings gear in the same
// liquid glass, for the same reason: the sidebar list runs under it. The entry
// is hidden while the desktop window is open, so the window appears to grow
// out of it and shrink back into it as it closes.
func (a *App) sidebarTasks() {
	a.watchTasksRunning()
	type key struct{ active, hidden bool }
	ui.DynamicOn(func() key {
		a.rev.Get()
		hidden := a.tasks != nil && a.tasks.open && !a.phone()
		return key{active: a.screen.Peek() == ScreenTasks, hidden: hidden}
	}, func(k key) {
		if k.hidden {
			a.tasksTrigger = ui.Element{}
			return
		}
		surface := ui.Box().Style(s.Height(a.actionSize()), s.Radius(RadiusPill)).Material(a.pal.glassSurface(.62, .58))
		surface = a.pal.Elevation(surface)
		surface.Draw(func(p *ui.Painter, r ui.Rect) { a.paintTasksEntryGlow(p, r) })
		ui.Effect(func() {
			if a.tasksRunning != nil {
				a.tasksRunning.Get()
			}
			if a.tasksReview != nil {
				a.tasksReview.Get()
			}
			a.rev.Get()
			if surface.Valid() {
				surface.Repaint()
			}
		})
		var trigger ui.Element
		surface.Children(func() {
			attrs := []s.Attr{
				s.Height(a.actionSize()),
				s.Padding(0, Space12),
				s.Radius(RadiusPill),
				s.Hover(s.Background(a.pal.hoverWash())),
				s.Pressed(s.Background(a.pal.pressWash())),
				ui.Animate(colourTransition()),
			}
			if k.active {
				attrs = append(attrs, s.Background(a.pal.Elevated))
			}
			trigger = withTip(ui.ButtonBase().Style(attrs...).Label(S("tasks.title")), S("tasks.title"))
			trigger.FocusRing(true)
			trigger.Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					ui.Icon(icon("tasks")).Style(s.Width(Space16), s.Height(Space16))
					ui.Text(S("tasks.title")).Style(s.FontSize(FontLabel), s.SingleLine(true))
				})
				ui.Dynamic(func() {
					a.rev.Get()
					if a.tasksReview != nil {
						a.tasksReview.Get()
					}
					a.tasksEntryReviewBadge(s.Position(s.Absolute), s.Top(0), s.Right(0))
				})
			})
			trigger.OnClick(func() {
				a.openTasks()
			})
		})
		a.tasksTrigger = trigger
	})
}
