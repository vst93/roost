package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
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
	hc := &http.Client{
		Timeout: 8 * time.Second,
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
	// view; queueRuns holds the latest run of each running task.
	explain   map[string]tasks.TaskExplain
	queueRuns map[string]tasks.Run
	// Inbox is read with every refresh so the view switch can show its open
	// count even while another view is open.
	inbox       []tasks.InboxItem
	inboxCounts tasks.InboxCounts
	inboxErr    string
	inboxBusy   bool
	// host is the scheduler status of the selected environment; nil when its
	// read failed.
	host        *tasks.Host
	hostErr     string
	hostBusy    bool
	hostConcSig *ui.Signal[string]
	// filter is the chosen state ("", all), "needs" (review or blocked), or a
	// state name; query is the title/id search.
	filter string
	// view is "" or "list" for the ticket list, "board" for the board,
	// "queue" for the queue view, "inbox" for the inbox view.
	view     string
	query    string
	querySig *ui.Signal[string]
	loading  bool
	err      string
	loaded   bool
	// rev guards the write-back of a read in flight: a response for an older
	// environment or space must not overwrite what the person chose since.
	rev int
	// pollArmed is true while one auto-refresh timer is pending, so active
	// work schedules only one timer instead of a new one per read.
	pollArmed bool

	// Detail view: task is the open task id, empty shows the list.
	task string
	// detailRev guards only detail reads, so a list refresh does not drop them.
	detailRev int
	detail    *tasks.Task
	runs      []tasks.Run
	events    []tasks.Event
	// lastReply keeps the newest agent reply per task id, read from the events
	// the detail view already loads; list and board cards show it.
	lastReply map[string]string
	detailErr string
	// detailTab is the open detail's tab: "" or "activity", "changes", or
	// "runs". changes holds the latest TaskChanges read for the open task,
	// and patch is the expanded file's diff named by patchPath.
	detailTab   string
	changes     *tasks.TaskChanges
	changesErr  string
	patch       string
	patchErr    string
	patchPath   string
	busy        bool
	actionErr   string
	sessionHint string

	// Follow-up input in the detail view: a note, a steer while a run is
	// active, or a rework that queues the agent again. followMode is the
	// chosen action ("" means the state's default).
	followUp     string
	followUpSig  *ui.Signal[string]
	followUpErr  string
	followUpBusy bool
	followMode   string

	// Manual move picker in the detail view.
	moveState string
	moveSig   *ui.Signal[string]

	// Create form: shown in place of the list when creating is true.
	creating       bool
	newTitle       string
	newBody        string
	newPriority    string
	newDeps        []string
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

	// Scroll positions kept across remakes and across closing the window, so
	// reopening lands where the person left off.
	cardsScroll  *ui.ScrollState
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
	Concurrency    string
	Setup          string
	Verify         string
	Cleanup        string
	AutoPush       bool
	AutoSchedule   bool
	AutoCommit     bool
	AutoMerge      bool
	AutoRetry      bool
	HumanReview    bool
	Isolation      string
	TimeoutSeconds string
	Delivery       string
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
	models         []string
	modelsFor      string
	modelsBusy     bool
	// branchTouched is true once the branch was chosen or typed by the user,
	// so inspecting a folder does not overwrite it.
	branchTouched bool
	// nameTouched is true once the name was typed by the user (or when
	// editing an existing space), so picking a folder stops auto-filling it.
	nameTouched     bool
	err             string
	busy            bool
	nameSig         *ui.Signal[string]
	dirSig          *ui.Signal[string]
	branchSig       *ui.Signal[string]
	agentSig        *ui.Signal[string]
	agentIDName     *ui.Signal[string]
	concSig         *ui.Signal[string]
	setupSig        *ui.Signal[string]
	verifySig       *ui.Signal[string]
	cleanupSig      *ui.Signal[string]
	isoSig          *ui.Signal[string]
	timeoutSig      *ui.Signal[string]
	autoScheduleSig *ui.Signal[bool]
	autoCommitSig   *ui.Signal[bool]
	autoMergeSig    *ui.Signal[bool]
	autoRetrySig    *ui.Signal[bool]
	humanReviewSig  *ui.Signal[bool]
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
	t.open = true
	a.confirm = confirmState{}
	a.requestPanel = nil
	a.renamePanel = nil
	a.shortcutPanel = nil
	a.queueDetail = nil
	if a.quickOpen != nil {
		a.quickOpen.Set(false)
	}
	if a.mobileDrawer != nil {
		a.mobileDrawer.Set(false)
	}
	if t.querySig == nil {
		t.querySig = ui.NewSignal(t.query)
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
	if t.env == "" || (!stillThere && len(usable) > 0) {
		if len(usable) > 0 {
			t.env = usable[0].Source
			t.space = ""
			t.spaces = nil
			t.list = nil
			t.explain = nil
			t.queueRuns = nil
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
	}
	// The archived state stays; only the data is reread so a reopened window
	// shows where it was with fresh numbers.
	a.refreshTasks()
	a.refresh()
	a.probeTasks()
}

func (a *App) openTaskCreate() {
	t := a.tasks
	if t == nil || t.task != "" || t.space == "" {
		return
	}
	t.creating = true
	t.newTitle = ""
	t.newBody = ""
	t.newPriority = ""
	t.newDeps = nil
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

// createTaskFromSession opens the Tasks window with the create form filled in
// from a conversation: its title and a body naming the session and its cwd,
// never the transcript itself. Nothing is submitted; the person presses Create.
func (a *App) createTaskFromSession(s core.Session) {
	a.openTasks()
	t := a.tasks
	if t == nil || !t.open {
		return
	}
	// Pick the space whose base directory holds the session's cwd, the longest
	// base winning so a nested project lands in the inner space.
	cwd := filepath.Clean(strings.TrimSpace(s.Cwd))
	if cwd != "" && cwd != "." && cwd != "/" {
		base := ""
		for _, sp := range t.spaces {
			b := filepath.Clean(sp.BaseDir)
			if b == "" || b == "." {
				continue
			}
			if cwd == b || strings.HasPrefix(cwd, b+"/") {
				if len(b) > len(base) {
					base = b
					t.space = sp.ID
				}
			}
		}
	}
	if t.space == "" {
		return
	}
	a.openTaskCreate()
	if !t.creating {
		return
	}
	title := strings.TrimSpace(a.sessionTitle(s))
	if r := []rune(title); len(r) > 120 {
		title = strings.TrimSpace(string(r[:120]))
	}
	body := fmt.Sprintf("From session %s\n", s.ID)
	if c := strings.TrimSpace(s.Cwd); c != "" {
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
	t.newPriority = ""
	t.newDeps = nil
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
	if title == "" && body == "" {
		t.createErr = S("tasks.create.need")
		a.refresh()
		return
	}
	prio := 0
	if v := strings.TrimSpace(t.newPriority); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.createErr = S("tasks.field.priorityBad")
			a.refresh()
			return
		}
		prio = n
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.createErr = S("tasks.noEnv")
		a.refresh()
		return
	}
	space := t.space
	autoStart := t.autoStart
	deps := append([]string(nil), t.newDeps...)
	delivery := t.newDelivery
	agentID := t.newAgentID
	t.createBusy = true
	t.createErr = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		_, err := cl.CreateTask(ctx, tasks.Task{
			SpaceID: space, AgentID: agentID, Title: title, Body: body, Priority: prio, Delivery: delivery, Deps: deps,
			Start: autoStart,
		})
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.createBusy = false
			if err != nil {
				cur.createErr = err.Error()
				a.bump()
				return
			}
			cur.creating = false
			cur.newTitle = ""
			cur.newBody = ""
			cur.newPriority = ""
			cur.newDeps = nil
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
	a.tasks.open = false
	a.tasks.rev++
	if a.screen.Peek() == ScreenTasks {
		a.screen.Set(ScreenChat)
	}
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
	case t.managing && t.sf == nil && t.delID == "":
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
	t.env = id
	t.space = ""
	t.spaces = nil
	t.list = nil
	t.explain = nil
	t.queueRuns = nil
	t.loaded = false
	t.host = nil
	t.hostErr = ""
	t.hostConcSig = nil
	t.task = ""
	t.detail = nil
	t.runs = nil
	t.events = nil
	t.delID = ""
	t.managing = false
	t.spaceEdit = ""
	t.sf = nil
	t.spaceErr = ""
	a.refreshTasks()
}

// selectTasksSpace picks a space and reads its tasks.
func (a *App) selectTasksSpace(id string) {
	t := a.tasks
	if t == nil || t.space == id {
		return
	}
	t.space = id
	t.list = nil
	if t.view == "inbox" {
		t.view = "board"
	}
	t.explain = nil
	t.queueRuns = nil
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
	for _, tk := range t.list {
		switch tk.State {
		case tasks.StateQueued, tasks.StateRunning, tasks.StateIntegrating, tasks.StateReview:
			return true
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
	if (t.env == "" || !currentUsable) && len(usable) > 0 {
		t.env = usable[0].Source
		t.space = ""
		t.spaces = nil
		t.list = nil
		t.explain = nil
		t.queueRuns = nil
		t.inbox = nil
		t.inboxCounts = tasks.InboxCounts{}
		t.inboxErr = ""
		t.inboxBusy = false
		t.loaded = false
		t.host = nil
		t.hostErr = ""
		t.hostConcSig = nil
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
	}
	t.rev++
	rev := t.rev
	t.loading = true
	t.err = ""
	env, ok := a.tasksEnvByID(t.env)
	if !ok || !a.taskCaps[t.env].OK {
		t.loading = false
		t.loaded = false
		t.spaces = nil
		t.list = nil
		a.refresh()
		return
	}
	space := t.space
	queueView := t.view == "queue"
	listView := t.view == "" || t.view == "list"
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
		spaces, err := cl.ListSpaces(ctx)
		agents, agentErr := cl.ListAgents(ctx)
		if agentErr != nil {
			agents = nil
		}
		inbox, inboxCounts, inboxErr := cl.ListInbox(ctx, false)
		var list []tasks.Task
		if err == nil && space != "" {
			list, _, err = cl.ListTasks(ctx, tasks.TaskFilter{SpaceID: space})
		}
		var explain map[string]tasks.TaskExplain
		var queueRuns map[string]tasks.Run
		if err == nil && space != "" {
			switch {
			case queueView:
				explain, queueRuns = fetchQueueDetails(ctx, cl, list)
			case listView:
				var running []tasks.Task
				for _, tk := range list {
					if tk.State == tasks.StateRunning {
						running = append(running, tk)
					}
				}
				if len(running) > 0 {
					_, queueRuns = fetchQueueDetails(ctx, cl, running)
				}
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
			if inboxErr != nil {
				cur.inboxErr = inboxErr.Error()
			} else {
				cur.inbox = inbox
				cur.inboxCounts = inboxCounts
				cur.inboxErr = ""
			}
			cur.host = hr.host
			if hr.err != nil {
				cur.hostErr = hr.err.Error()
			} else {
				cur.hostErr = ""
				if cur.hostConcSig != nil && hr.host != nil {
					cur.hostConcSig.Set(strconv.Itoa(hr.host.MaxConcurrency))
				}
			}
			if err != nil {
				cur.err = err.Error()
				cur.spaces = nil
				cur.agents = nil
				cur.list = nil
				cur.explain = nil
				cur.queueRuns = nil
			} else {
				cur.loaded = true
				cur.spaces = spaces
				cur.agents = agents
				cur.list = list
				if queueView {
					cur.explain = explain
					cur.queueRuns = queueRuns
				} else if listView {
					cur.explain = nil
					cur.queueRuns = queueRuns
				} else {
					cur.explain = nil
					cur.queueRuns = nil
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
			a.refreshTasks()
			if cur.task != "" && cur.detail != nil && !cur.taskEdit && !cur.creating && cur.sf == nil && cur.tf == nil {
				a.reloadTaskDetail(cur.task)
			}
		})
	})
}

// refreshTasksNow re-probes every connection and rereads the open panel.
func (a *App) refreshTasksNow() {
	a.probeTasks()
	a.refreshTasks()
	a.refresh()
}

// openTaskDetail shows one task and reads its runs and events.
func (a *App) openTaskDetail(id string) {
	t := a.tasks
	if t == nil {
		return
	}
	t.task = id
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
	t.patch = ""
	t.patchErr = ""
	t.patchPath = ""
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.detailErr = S("tasks.noEnv")
		a.refresh()
		return
	}
	t.detailRev++
	rev := t.detailRev
	a.refresh()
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
			events, _, err = cl.ListEvents(ctx, tasks.EventFilter{TaskID: id})
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.detailRev != rev || !cur.open || cur.task != id {
				return
			}
			if err != nil {
				cur.detailErr = err.Error()
				cur.detail = nil
				cur.runs = nil
				cur.events = nil
			} else {
				cur.detail = &task
				cur.runs = runs
				cur.events = tailEvents(events, 20)
				cur.recordLastReply(id, events)
			}
			a.bump()
		})
	}()
	a.loadTaskChanges()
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
	rev := t.detailRev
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
			if cur == nil || cur.detailRev != rev || !cur.open || cur.task != id {
				return
			}
			if err != nil {
				cur.changesErr = err.Error()
				cur.changes = nil
			} else {
				cur.changesErr = ""
				cur.changes = &changes
			}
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
	if t.detailTab == tab || (t.detailTab == "" && tab == "activity") {
		return
	}
	t.detailTab = tab
	if tab == "changes" {
		a.loadTaskChanges()
	}
	a.refresh()
}

// toggleTaskPatch expands a changed file's diff, or collapses it when the
// same file is clicked again.
func (a *App) toggleTaskPatch(path string) {
	t := a.tasks
	if t == nil || t.task == "" {
		return
	}
	if t.patchPath == path {
		t.patchPath = ""
		t.patch = ""
		t.patchErr = ""
		a.refresh()
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		return
	}
	id := t.task
	t.patchPath = path
	t.patch = ""
	t.patchErr = ""
	a.refresh()
	rev := t.detailRev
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
			if cur == nil || cur.detailRev != rev || !cur.open || cur.task != id || cur.patchPath != path {
				return
			}
			if err != nil {
				cur.patchErr = err.Error()
				cur.patch = ""
			} else {
				cur.patchErr = ""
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
		return
	}
	t.detailRev++
	rev := t.detailRev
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
			events, _, err = cl.ListEvents(ctx, tasks.EventFilter{TaskID: id})
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.detailRev != rev || !cur.open || cur.task != id {
				return
			}
			if err != nil {
				return
			}
			cur.detailErr = ""
			cur.sessionHint = ""
			cur.detail = &task
			cur.runs = runs
			cur.events = tailEvents(events, 20)
			cur.recordLastReply(id, events)
			a.bump()
		})
	}()
	a.loadTaskChanges()
}

// tailEvents keeps the newest n events in seq order.
func tailEvents(events []tasks.Event, n int) []tasks.Event {
	if len(events) <= n {
		return events
	}
	return events[len(events)-n:]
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
		t.lastReply[id] = text
		return
	}
}

// taskEventReplyText is the agent's answer carried by a task.agent.reply
// event, clipped to 1200 characters.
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
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) > 1200 {
		return string(runes[:1200]) + "…"
	}
	return text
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
		AgentID: d.AgentID,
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
		a.refresh()
		return
	}
	prio := 0
	if v := strings.TrimSpace(tf.Priority); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			tf.err = S("tasks.edit.badPriority")
			a.refresh()
			return
		}
		prio = n
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		tf.err = S("tasks.noEnv")
		a.refresh()
		return
	}
	id := tf.ID
	patch := tasks.Task{
		ID: id, Revision: tf.Revision, SpaceID: tf.SpaceID, AgentID: tf.AgentID, Deps: tf.Deps,
		Title: title, Body: tf.Body, Acceptance: tf.Acceptance, Priority: prio, Delivery: tf.Delivery,
	}
	tf.busy = true
	tf.err = ""
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		_, err := cl.UpdateTask(ctx, patch)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.tf != tf {
				return
			}
			if err != nil {
				tf.err = err.Error()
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
	t.patch = ""
	t.patchErr = ""
	t.patchPath = ""
	a.refresh()
}

// taskAction runs one state action on the open task and reloads it on success.
func (a *App) taskAction(action string) {
	t := a.tasks
	if t == nil || t.busy || t.detail == nil {
		return
	}
	id := t.detail.ID
	if action == "approve" {
		sha := ""
		if len(t.runs) > 0 {
			sha = t.runs[len(t.runs)-1].Delivery.CandidateSHA
		}
		if sha == "" {
			t.actionErr = S("tasks.action.noCandidate")
			a.refresh()
			return
		}
		a.runTaskAction(id, action, sha)
		return
	}
	a.runTaskAction(id, action, "")
}

// runTaskAction posts the action in the background; approve carries candidate.
func (a *App) runTaskAction(id, action, candidate string) {
	t := a.tasks
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.actionErr = S("tasks.noEnv")
		a.refresh()
		return
	}
	t.busy = true
	t.actionErr = ""
	t.sessionHint = ""
	t.detailRev++
	rev := t.detailRev
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		var err error
		if action == "approve" {
			_, err = cl.ApproveTask(ctx, id, candidate)
		} else {
			_, _, err = cl.TaskAction(ctx, id, action, "")
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.detailRev != rev || cur.task != id {
				return
			}
			cur.busy = false
			if err != nil {
				cur.actionErr = err.Error()
				a.bump()
				return
			}
			a.refreshTasks()
			a.reloadTaskDetail(id)
		})
	}()
}

// runTaskMove moves the open task to state through the manual move action,
// then reloads the list and the detail.
func (a *App) runTaskMove(id, state string) {
	t := a.tasks
	if t == nil || t.busy || state == "" {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.actionErr = S("tasks.noEnv")
		a.refresh()
		return
	}
	t.busy = true
	t.actionErr = ""
	t.sessionHint = ""
	t.detailRev++
	rev := t.detailRev
	a.refresh()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		_, _, err := cl.TaskAction(ctx, id, "move", state)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || cur.detailRev != rev || cur.task != id {
				return
			}
			cur.busy = false
			if err != nil {
				cur.actionErr = err.Error()
				a.bump()
				return
			}
			a.refreshTasks()
			a.openTaskDetail(id)
		})
	}()
}

// followModes lists the follow-up actions a state's input offers, default
// first: a running agent takes a steer or a plain note; review takes a send
// back or a note; a queued or integrating task takes only a note; anything
// settled takes a rework that re-queues it or a note.
func followModes(st tasks.State) []string {
	switch st {
	case tasks.StateRunning:
		return []string{"steer", "comment"}
	case tasks.StateReview:
		return []string{"rework", "comment"}
	case tasks.StateQueued, tasks.StateIntegrating:
		return []string{"comment"}
	}
	return []string{"rework", "comment"}
}

// followModeFor resolves a chosen mode against the state's choices, falling
// back to the state's default when the choice is empty or not offered.
func followModeFor(st tasks.State, want string) string {
	modes := followModes(st)
	for _, m := range modes {
		if m == want {
			return m
		}
	}
	return modes[0]
}

// sendTaskFollowUp posts the detail view's bottom input with the chosen mode:
// a plain comment, a steer while running, a request_changes on review, or a
// followup that queues the agent again for a settled task.
func (a *App) sendTaskFollowUp() {
	t := a.tasks
	if t == nil || t.followUpBusy || t.detail == nil {
		return
	}
	text := strings.TrimSpace(t.followUp)
	if text == "" {
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		t.followUpErr = S("tasks.noEnv")
		a.refresh()
		return
	}
	id := t.detail.ID
	state := t.detail.State
	action := "followup"
	switch followModeFor(state, t.followMode) {
	case "comment":
		action = "comment"
	case "steer":
		action = "steer"
	case "rework":
		if state == tasks.StateReview {
			action = "request_changes"
		}
	}
	t.followUpBusy = true
	t.followUpErr = ""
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
			if cur == nil {
				return
			}
			cur.followUpBusy = false
			if err != nil {
				cur.followUpErr = err.Error()
				a.bump()
				return
			}
			cur.followUp = ""
			cur.followMode = ""
			cur.followUpErr = ""
			if cur.followUpSig != nil {
				cur.followUpSig.Set("")
			}
			a.bump()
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
	return out
}

// needsYou reports whether a task is waiting on a person: blocked or in review.
func needsYou(tk tasks.Task) bool {
	return tk.State == tasks.StateBlocked || tk.State == tasks.StateReview
}

// taskAgentChoices are the agent kinds offered as suggestions in the space form.
var taskAgentChoices = []string{"claude", "codex", "pi", "dsh", "hermes"}

// agentKinds are the kinds a configured agent may run.
var agentKinds = []string{"pi", "codex", "claude"}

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

// tasksChip is a pill that reads as one choice among a row of them.
func (a *App) tasksChip(label string, active bool, onClick func()) {
	ink, bg := a.pal.Text2, a.pal.Elevated
	if active {
		ink, bg = a.pal.AccentText, a.pal.AccentTint
	}
	b := ui.ButtonBase().Style(
		s.Padding(Space4, Space12), s.Radius(RadiusPill), s.Background(bg),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	).Label(label)
	b.FocusRing(true)
	b.Children(func() {
		ui.Text(label).Style(s.FontSize(FontLabel), s.TextColor(ink), s.SingleLine(true))
	})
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

// tasksWindowView draws the desktop floating window: nine tenths of the
// window in each direction, centred over the page behind it. It is keyed on
// whether the panel is open so the layer and everything in it survive ordinary
// frames; only the body below rebuilds, and only when its own state moves.
func (a *App) tasksWindowView() {
	ui.DynamicOn(func() bool {
		a.rev.Get()
		return a.tasks != nil && a.tasks.open && !a.phone()
	}, func(open bool) {
		if !open {
			return
		}
		w, h := windowSize()
		if w <= 0 || h <= 0 {
			return
		}
		pw, ph := w*0.9, h*0.9
		ui.Overlay(func() {
			// The window covers almost the whole app, so the backdrop has no
			// room to show a blur through: a plain scrim is cheaper and looks
			// the same.
			back := a.overlayBackBlur(true, false)
			back.Children(func() {
				panel := ui.Column().Style(
					s.Width(pw), s.Height(ph),
					s.Background(a.pal.Panel), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
					s.Radius(RadiusPanel), s.Gap(0),
					s.Overflow(s.Clip),
				).Role(ui.RoleDialog).Label(S("tasks.title"))
				panel.Style(s.Shadow(s.BoxShadow{}))
				panel.Children(func() {
					a.tasksPageHeader()
					a.tasksPageContent()
				})
				ui.DynamicOn(func() string {
					a.rev.Get()
					t := a.tasks
					if t == nil || t.task == "" {
						return ""
					}
					return fmt.Sprintf("%.0f|%.0f|%.0f|%.0f|%.0f|%d|%s", w, h, pw, ph, a.tasksHeaderH, int(a.tasksDrawerWidth()), a.tasksSignature())
				}, func(key string) {
					if key == "" {
						return
					}
					t := a.tasks
					if t == nil {
						return
					}
					dw := a.tasksDrawerWidth()
					left := (w-pw)/2 + pw - dw
					top := (h-ph)/2 + a.tasksHeaderH
					height := ph - a.tasksHeaderH
					ui.Row().Style(
						s.Position(s.Absolute), s.Left(left-6), s.Top(top), s.Height(height),
						s.Width(dw+6), s.ZIndex(20), s.Align(s.Stretch),
					).Children(func() {
						a.tasksDrawerHandle()
						ui.Column().Style(
							s.Grow(1), s.MinWidth(0), s.Padding(Space16), s.Gap(Space12),
							s.Background(a.pal.Panel), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
							s.Radius(RadiusPanel), s.Shadow(s.BoxShadow{}),
							s.MinHeight(0), s.Height(s.Fill),
						).Children(func() {
							a.tasksDetailPanel(t)
						})
					})
				})
			})
		})
	})
}

// tasksFormDialog floats a form over the Tasks window on desktop instead of
// swapping the page for it: the list and the matched ticket stay in sight,
// and the form is a card of a comfortable size rather than a full page.
// Its key carries the kind and the notice state only, so typing in a field
// never rebuilds the card around the cursor.
func (a *App) tasksFormDialog() {
	ui.DynamicOn(func() string {
		a.rev.Get()
		t := a.tasks
		if a.phone() || t == nil || !t.open {
			return ""
		}
		switch {
		case t.creating:
			return "c|" + strconv.FormatBool(t.createBusy) + "|" + t.createErr + "|dl:" + t.newDelivery
		case t.taskEdit && t.detail != nil:
			busy, err, delivery := "", "", ""
			if t.tf != nil {
				busy = strconv.FormatBool(t.tf.busy)
				err = t.tf.err
				delivery = t.tf.Delivery
			}
			return "t|" + busy + "|" + err + "|" + t.detail.ID + "|dl:" + delivery + "|ag:" + t.tfAgentID()
		case t.agentEdit != "" && t.af != nil:
			return agentFormDialogKey(t.af, t.agentModelsFor, len(t.agentModels))
		case t.spaceEdit != "" && t.sf != nil:
			return spaceFormDialogKey(t.sf) + t.spaceEdit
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
			// Same opaque window under it, so no blur to pay for.
			back := a.overlayBackBlur(true, false)
			back.Children(func() {
				panel := ui.Column().Style(
					s.Width(min(width, w-64)), s.Height(height),
					s.Background(a.pal.Panel), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
					s.Radius(RadiusPanel), s.Padding(Space16), s.Gap(Space12),
					s.Overflow(s.Clip), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, .22)}),
				).Role(ui.RoleDialog).Label(title)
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

// spaceFormDialogKey covers everything in the space form that changes
// without typing: the folder browser, the repository inspection and the
// branch list. Text fields are left out on purpose, so the card stays put
// while someone fills it in.
func spaceFormDialogKey(sf *spaceForm) string {
	var b strings.Builder
	fmt.Fprintf(&b, "s|%t|%s|%t|%s|%t|%s|%t|%s|%t",
		sf.busy, sf.err, sf.picking, sf.listDir, sf.listBusy, sf.listErr, sf.inspectBusy, sf.inspectErr, sf.branchTouched)
	if sf.repo != nil {
		fmt.Fprintf(&b, "|repo:%t:%s", sf.repo.IsRepo, sf.repo.Branch)
	}
	if sf.listing != nil {
		fmt.Fprintf(&b, "|ls:%s:%s", sf.listing.Dir, sf.listing.Parent)
		for _, e := range sf.listing.Entries {
			fmt.Fprintf(&b, ";%s:%t", e.Name, e.IsRepo)
		}
	}
	fmt.Fprintf(&b, "|br:%s", strings.Join(sf.branches, ","))
	fmt.Fprintf(&b, "|m:%s:%d:%t", sf.modelsFor, len(sf.models), sf.modelsBusy)
	fmt.Fprintf(&b, "|iso:%s", sf.Isolation)
	fmt.Fprintf(&b, "|flags:%t%t%t%t%t%t",
		sf.AutoSchedule, sf.AutoCommit, sf.AutoMerge, sf.AutoPush, sf.AutoRetry, sf.HumanReview)
	fmt.Fprintf(&b, "|ag:%s", sf.AgentID)
	return b.String()
}

// agentFormDialogKey covers the agent form's non-typing state so typing keeps
// the card stable. Text fields are left out on purpose.
func agentFormDialogKey(af *agentForm, modelsFor string, models int) string {
	if af == nil {
		return ""
	}
	return fmt.Sprintf("a|%s|%t|%s|%s|%s|%d", af.ID, af.busy, af.err, af.Kind, modelsFor, models)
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

// tasksPageContent is the page body, keyed so a state change remakes it.
func (a *App) tasksPageContent() {
	ui.DynamicOn(func() string {
		a.rev.Get()
		return a.tasksSignature()
	}, func(string) {
		a.tasksPageBody()
	})
}

// tasksPageHeader is the page's top bar: back arrow, title and refresh.
func (a *App) tasksPageHeader() {
	padX := float32(Space24)
	if a.phone() {
		padX = Space16
	}
	head := ui.Column().Style(s.Width(s.Fill), s.Gap(0))
	head.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if r.H > 0 && r.H != a.tasksHeaderH {
			a.tasksHeaderH = r.H
			a.refresh()
		}
	})
	head.Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Padding(Space16, padX, Space12, padX), s.Gap(Space12), s.Align(s.Center),
		).Children(func() {
			if a.phone() {
				back := bareIconSquare("chevron-left", S("tasks.back"), a.actionSize())
				back.OnClick(func() { a.backTasks() })
			}
			ui.Text(S("tasks.title")).Style(
				s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text),
				s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
			)
			a.button(S("tasks.refresh")).OnClick(func() {
				a.refreshTasksNow()
			})
			if !a.phone() {
				closeBtn := bareIconSquare("close", S("tasks.close"), a.actionSize())
				closeBtn.OnClick(func() { a.closeTasks() })
			}
		})
		if !a.phone() {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(a.pal.Stroke))
		}
	})
}

// tasksPageBody pads the page content and leaves room for the phone dock.
func (a *App) tasksPageBody() {
	padX, top, bottom := float32(Space24), float32(Space16), float32(Space16)
	if a.phone() {
		// The tasks page is its own screen: the phone list's bottom dock is not
		// under it, so reserving the dock's room left a blank band below the
		// save row and squeezed the form's scroll into the middle.
		padX, top, bottom = Space16, Space16, Space24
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
	fmt.Fprintf(&b, "%s|%s|%t/%t|%s|%s|%t|%s|%s|%s|%t/%t/%s|%t|%s|%s|%s|", t.env, t.space, t.loading, t.loaded, t.err, t.task, t.busy, t.actionErr, t.sessionHint, t.detailErr, t.creating, t.createBusy, t.createErr, t.taskEdit, t.filter, t.view, t.query)
	fmt.Fprintf(&b, "fu:%t:%s|", t.followUpBusy, t.followUpErr)
	fmt.Fprintf(&b, "dh:%d|", a.taskDragHintSeq)
	if t.host != nil {
		fmt.Fprintf(&b, "h:%t:%d:%d:%d|", t.host.Paused, t.host.Active, t.host.Queued, t.host.MaxConcurrency)
	}
	fmt.Fprintf(&b, "hb:%t:%s|", t.hostBusy, t.hostErr)
	if t.tf != nil {
		fmt.Fprintf(&b, "tf:%t:%s:%s|", t.tf.busy, t.tf.err, t.tf.AgentID)
	}
	fmt.Fprintf(&b, "ag:%t:%s|", t.agentsBusy, t.agentEdit)
	if t.af != nil {
		fmt.Fprintf(&b, "af:%s:%s:%s:%t:%s|", t.af.ID, t.af.Name, t.af.Kind, t.af.busy, t.af.err)
	}
	fmt.Fprintf(&b, "m:%t:%s:%s:%s|", t.managing, t.spaceEdit, t.delID, t.spaceErr)
	if t.sf != nil {
		fmt.Fprintf(&b, "f:%t:%s:%s:%s:%s:%s:%t:%s:%t:%s:%t:%s:%d|",
			t.sf.busy, t.sf.err, t.sf.BaseDir, t.sf.Branch, t.sf.Agent, t.sf.AgentID,
			t.sf.picking, t.sf.listDir, t.sf.listBusy, t.sf.listErr,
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
	fmt.Fprintf(&b, "dt:%s:%s:%s:%d:%s|", t.detailTab, t.changesErr, t.patchPath, len(t.patch), t.patchErr)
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
		fmt.Fprintf(&b, "d:%s:%s:%d;", t.detail.ID, t.detail.State, t.detail.Revision)
	}
	for _, r := range t.runs {
		fmt.Fprintf(&b, "r:%s:%s:%s:%s:%t:%s:%s;", r.ID, r.State, r.Delivery.CandidateSHA, r.Delivery.Integration, r.Delivery.Pushed, r.Workspace.WorkspaceID, r.Delivery.Note)
	}
	for _, ev := range t.events {
		fmt.Fprintf(&b, "v:%d:%s;", ev.Seq, ev.Kind)
	}
	for _, e := range a.usableTaskEnvs() {
		fmt.Fprintf(&b, "e:%s:%s;", e.Source, e.Name)
	}
	for _, e := range a.taskEnvs() {
		c := a.taskCaps[e.Source]
		fmt.Fprintf(&b, "c:%s:%t:%t:%s;", e.Source, c.Checked, c.OK, c.Hostname)
	}
	for _, sp := range t.spaces {
		fmt.Fprintf(&b, "s:%s:%s;", sp.ID, sp.Name)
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
		ex := t.explain[tk.ID]
		fmt.Fprintf(&b, "t:%s:%s:%s:%d:%d:%s:%s;", tk.ID, tk.State, tk.Title, tk.Number, tk.Position, t.lastReply[tk.ID], ex.BlockedReason)
		if len(ex.DepsBlocking) > 0 {
			fmt.Fprintf(&b, "dep:%s;", strings.Join(ex.DepsBlocking, ","))
		}
	}
	return b.String()
}

// taskHostConcurrencyChoices are the max concurrency values the host bar offers,
// with the current value included when it is outside the usual list.
func taskHostConcurrencyChoices(cur int) []string {
	out := []string{"2", "4", "8"}
	s := strconv.Itoa(cur)
	for _, v := range out {
		if v == s {
			return out
		}
	}
	return append(out, s)
}

// tasksHostBar shows the scheduler status of the active environment: how many
// runs are active against the limit, whether it is paused, the concurrency
// picker and the pause/resume switch.
func (a *App) tasksHostBar(t *tasksOverview) {
	if t == nil {
		return
	}
	if t.host == nil {
		if t.hostErr != "" {
			ui.Text(t.hostErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(2))
		}
		return
	}
	h := t.host
	cur := strconv.Itoa(h.MaxConcurrency)
	if t.hostConcSig == nil {
		t.hostConcSig = ui.NewSignal(cur)
	}
	concSig := t.hostConcSig
	ui.Watch(func() string { return concSig.Get() }, func(v, _ string) {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n <= 0 || t.host == nil || n == t.host.MaxConcurrency {
			return
		}
		a.updateHost(map[string]any{"max_concurrency": n})
	})
	status := S("tasks.host.active")
	statusColor := a.pal.Text2
	if h.Paused {
		status = S("tasks.host.paused")
		statusColor = a.pal.Working
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.Text(S("tasks.host.running")+" "+fmt.Sprintf("%d/%d", h.Active, h.MaxConcurrency)).Style(s.FontSize(12), s.TextColor(a.pal.Text))
		ui.Text(status).Style(s.FontSize(12), s.TextColor(statusColor))
		conc := ui.Combobox(concSig, func() []string { return taskHostConcurrencyChoices(h.MaxConcurrency) })
		conc.Label(S("tasks.host.concurrency"))
		conc.Element = conc.Element.Style(s.Width(90))
		label := S("tasks.host.pause")
		if h.Paused {
			label = S("tasks.host.resume")
		}
		btn := a.button(label).Disabled(t.hostBusy)
		btn.OnClick(func() {
			if t.hostBusy {
				return
			}
			a.updateHost(map[string]any{"paused": !h.Paused})
		})
	})
}

// tasksMobileStats is the phone home's scheduler summary: the running and
// queued counts on two cards, then the scheduler state and its pause switch.
func (a *App) tasksMobileStats(t *tasksOverview) {
	if t == nil || !a.phone() || t.space == "" {
		return
	}
	if t.host == nil && t.hostErr != "" {
		return
	}
	h := t.host
	paused := h != nil && h.Paused
	active, queued := 0, 0
	if h != nil {
		active, queued = h.Active, h.Queued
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
	statCell := func(n int, label string) {
		ui.Column().Style(
			s.Grow(1), s.MinWidth(0), s.Padding(Space8, Space12),
			s.Radius(RadiusCard), s.Background(a.pal.Elevated), s.Gap(Space4),
		).Children(func() {
			ui.Text(strconv.Itoa(n)).Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(a.pal.Text))
			ui.Text(label).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
		})
	}
	ui.Row().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
		statCell(active, S("tasks.stats.running"))
		statCell(queued, S("tasks.stats.queued"))
	})
	status := S("tasks.host.active")
	statusColor := a.pal.Text2
	if paused {
		status = S("tasks.host.paused")
		statusColor = a.pal.Working
	}
	label := S("tasks.host.pause")
	if paused {
		label = S("tasks.host.resume")
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(statusColor), s.NoShrink(true))
		ui.Text(status).Style(s.FontSize(12), s.TextColor(statusColor), s.Grow(1), s.MinWidth(0))
		btn := a.button(label).Disabled(t.hostBusy)
		btn.OnClick(func() {
			if t.hostBusy {
				return
			}
			a.updateHost(map[string]any{"paused": !paused})
		})
	})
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
		t.hostErr = S("tasks.noEnv")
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
				cur.hostErr = err.Error()
				if cur.host != nil && cur.hostConcSig != nil {
					cur.hostConcSig.Set(strconv.Itoa(cur.host.MaxConcurrency))
				}
				a.bump()
				return
			}
			h := host
			cur.host = &h
			cur.hostErr = ""
			if cur.hostConcSig != nil {
				cur.hostConcSig.Set(strconv.Itoa(h.MaxConcurrency))
			}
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
	if t.err != "" {
		ui.Text(S("tasks.error")+": "+t.err).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(2))
	}
	if t.actionErr != "" && t.task == "" && t.view != "queue" {
		ui.Text(t.actionErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(2))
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

// taskStatePillMenu makes the state pill itself the move menu: every state but
// the one the task is in, each calling the move endpoint.
func (a *App) taskStatePillMenu(t *tasksOverview, d tasks.Task) ui.Element {
	pill := a.tasksStatePill(d.State).Label(S("tasks.state.menu"))
	return a.menuButton(pill, func(m *appMenu) {
		for _, v := range moveStates {
			if v == string(d.State) {
				continue
			}
			v := v
			m.Item(moveStateLabel(v)).OnClick(func() {
				a.runTaskMove(d.ID, v)
			})
		}
	})
}

// tasksFilterRow is the state chips plus the title search field shared by the
// desktop right column and the narrow list.
func (a *App) tasksFilterRow(t *tasksOverview) {
	counts := map[tasks.State]int{}
	for _, tk := range t.list {
		counts[tk.State]++
	}
	if t.querySig == nil {
		t.querySig = ui.NewSignal(t.query)
	}
	sig := t.querySig
	ui.Watch(func() string { return sig.Get() }, func(v, prev string) {
		if v == prev || t.query == v {
			return
		}
		t.query = v
		a.refresh()
	})
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
		a.tasksChip(S("tasks.all")+" "+strconv.Itoa(len(t.list)), t.filter == "", func() {
			t.filter = ""
			a.refresh()
		})
		if n := counts[tasks.StateBlocked] + counts[tasks.StateReview]; n > 0 {
			a.tasksChip(S("tasks.filter.needs")+" "+strconv.Itoa(n), t.filter == "needs", func() {
				if t.filter == "needs" {
					t.filter = ""
				} else {
					t.filter = "needs"
				}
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
				a.refresh()
			})
		}
		search := a.formInput(sig)
		search.Placeholder(S("tasks.search"))
		search.Label(S("tasks.search"))
		if a.phone() {
			search.Element = search.Element.Style(s.Width(s.Fill))
		} else {
			// It grows to fill whatever is left after the chips, so a narrow
			// window wraps it onto its own line at full width instead of
			// leaving a hole beside a 220-wide box.
			search.Element = search.Element.Style(s.Grow(1), s.MinWidth(180), s.MaxWidth(220), s.Height(34))
		}
	})
}

// tasksViewSwitch is the List/Board/Queue/Inbox choice shown in the task views.
// It is one segmented control rather than four loose chips: the filter chips
// sit right below, and two rows of identical pills read as the same kind of
// choice twice.
func (a *App) tasksViewSwitch(t *tasksOverview) {
	inboxLabel := S("tasks.view.inbox")
	if t.inboxCounts.Open > 0 {
		inboxLabel += " " + strconv.Itoa(t.inboxCounts.Open)
	}
	seg := func(label string, active bool, onClick func()) {
		ink := a.pal.Text2
		attrs := []s.Attr{
			s.Padding(Space4, Space12), s.Height(26), s.Radius(RadiusPill),
			s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
		}
		if active {
			ink = a.pal.OnAccent
			attrs = append(attrs, s.Background(a.pal.AccentFill), s.Hover(s.Background(a.pal.AccentHover)))
		}
		b := ui.ButtonBase().Style(attrs...).Label(label)
		b.FocusRing(true)
		b.Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.TextColor(ink), s.SingleLine(true))
		})
		b.OnClick(onClick)
	}
	ui.Row().Style(
		s.Gap(0), s.Padding(Space4), s.Radius(RadiusPill), s.Align(s.Center),
		s.Background(a.pal.Bg), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
	).Children(func() {
		seg(S("tasks.view.list"), t.view != "board" && t.view != "queue" && t.view != "inbox", func() {
			t.view = "list"
			a.refresh()
		})
		seg(S("tasks.view.board"), t.view == "board", func() {
			t.view = "board"
			a.refresh()
		})
		seg(S("tasks.view.queue"), t.view == "queue", func() {
			if t.view == "queue" {
				return
			}
			t.view = "queue"
			a.refreshTasks()
		})
		seg(inboxLabel, t.view == "inbox", func() {
			if t.view == "inbox" {
				return
			}
			t.view = "inbox"
			a.refreshTasks()
		})
	})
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
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Text(t.inboxErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3), s.Grow(1), s.MinWidth(0))
			retry := a.button(S("tasks.inbox.refresh"))
			retry.OnClick(func() { a.refreshTasks() })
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
		ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
			// The ack-all button shares the heading line: on its own row it
			// sat under the view switch and read as a floating stray button.
			ackAll := func() {
				ack := a.button(S("tasks.inbox.ackAll")).Disabled(t.inboxBusy).Style(s.FontSize(11), s.MinHeight(0), s.Padding(Space4, Space8))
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
		s.Background(a.pal.Elevated), s.Gap(Space4),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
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
				ack := a.button(S("tasks.inbox.ack")).Disabled(t.inboxBusy).Style(s.FontSize(11), s.MinHeight(0), s.Padding(Space4, Space8))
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
		t.inboxErr = S("tasks.noEnv")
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
				cur.inboxErr = err.Error()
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
		t.inboxErr = S("tasks.noEnv")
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
				cur.inboxErr = err.Error()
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
	if t.actionErr != "" {
		ui.Text(t.actionErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
	}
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
	sort.SliceStable(queued, func(i, j int) bool {
		if queued[i].Position != queued[j].Position {
			return queued[i].Position < queued[j].Position
		}
		if queued[i].Priority != queued[j].Priority {
			return queued[i].Priority > queued[j].Priority
		}
		if !queued[i].CreatedAt.Equal(queued[j].CreatedAt) {
			return queued[i].CreatedAt.Before(queued[j].CreatedAt)
		}
		return queued[i].ID < queued[j].ID
	})
	// A blocked task is listed once, under Blocked, with the reason that
	// holds it back: showing it under Queued as well read as two copies.
	var blocked []tasks.Task
	ready := make([]tasks.Task, 0, len(queued))
	for _, tk := range queued {
		if ex, ok := t.explain[tk.ID]; ok && ex.BlockedReason != "" {
			blocked = append(blocked, tk)
			continue
		}
		ready = append(ready, tk)
	}
	queued = ready
	if t.loading && !t.loaded && len(t.list) == 0 {
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	}
	if len(running) == 0 && len(queued) == 0 && len(blocked) == 0 {
		a.tasksEmptyState(S("tasks.empty"), S("tasks.new"), func() { a.openTaskCreate() })
		return
	}
	active, limit := len(running), 0
	if t.host != nil {
		active = t.host.Active
		limit = t.host.MaxConcurrency
	}
	if limit == 0 {
		if sp, ok := a.taskSpaceByID(t, t.space); ok {
			limit = sp.Concurrency
		}
	}
	if limit == 0 {
		limit = len(running)
	}
	ui.ScrollView().Key("tasks-queue").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
			a.queueSectionHeader(S("tasks.queue.running"), fmt.Sprintf("%d/%d", active, limit))
			if len(running) == 0 {
				a.queueEmptyNote()
			} else {
				for _, tk := range running {
					a.queueRunningRow(t, tk)
				}
			}
			a.queueSectionHeader(S("tasks.queue.queued"), strconv.Itoa(len(queued)))
			if len(queued) == 0 {
				a.queueEmptyNote()
			} else {
				for i, tk := range queued {
					a.queueQueuedRow(t, tk, i, len(queued))
				}
			}
			a.queueSectionHeader(S("tasks.queue.blocked"), strconv.Itoa(len(blocked)))
			if len(blocked) == 0 {
				a.queueEmptyNote()
			} else {
				for _, tk := range blocked {
					a.queueBlockedRow(t, tk)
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
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill), s.Padding(Space8, 0, 0, 0)).Children(func() {
		ui.Text(title).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(a.pal.Text2), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		if count != "" {
			ui.Text(count).Style(
				s.FontSize(10), s.TextColor(a.pal.Text3), s.NoShrink(true),
				s.Padding(0, Space4), s.Radius(RadiusPill), s.Background(a.pal.Elevated),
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
		s.Background(a.pal.Elevated), s.Gap(Space4),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text(tk.Title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				ui.Text(fmt.Sprintf("Run #%d", run.Seq)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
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
	card.OnClick(func() { a.openTaskDetail(tk.ID) })
}

func (a *App) queueQueuedRow(t *tasksOverview, tk tasks.Task, idx, total int) {
	card := ui.Box().Key("queue-"+tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard),
		s.Background(a.pal.Elevated), s.Gap(Space4),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				if tk.Number > 0 {
					ui.Text(fmt.Sprintf("#%d", tk.Number)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
				}
				ui.Text(tk.Title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			})
			ui.Row().Style(s.Gap(Space4), s.Wrap(true), s.Align(s.Center)).Children(func() {
				up := a.button(S("tasks.queue.moveUp")).Disabled(t.busy).Style(s.FontSize(11), s.MinHeight(0), s.Padding(Space4, Space8))
				up.OnClick(func() {
					if t.busy {
						return
					}
					pos := tk.Position - 1
					if pos < 0 {
						pos = 0
					}
					a.queueReorder(tk.ID, pos)
				})
				down := a.button(S("tasks.queue.moveDown")).Disabled(t.busy).Style(s.FontSize(11), s.MinHeight(0), s.Padding(Space4, Space8))
				down.OnClick(func() {
					if t.busy {
						return
					}
					pos := tk.Position + 1
					if pos >= total {
						pos = total - 1
					}
					a.queueReorder(tk.ID, pos)
				})
				runNow := a.button(S("tasks.queue.runNow")).Disabled(t.busy).Style(s.FontSize(11), s.MinHeight(0), s.Padding(Space4, Space8))
				runNow.OnClick(func() {
					if t.busy {
						return
					}
					a.queueRunNow(tk.ID)
				})
			})
		})
	})
	card.OnClick(func() { a.openTaskDetail(tk.ID) })
}

func taskQueueReasonText(ex tasks.TaskExplain) string {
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
			ids[i] = shortTaskID(id)
		}
		text += " (" + strings.Join(ids, ", ") + ")"
	}
	return text
}

func (a *App) queueBlockedRow(t *tasksOverview, tk tasks.Task) {
	ex := t.explain[tk.ID]
	card := ui.Box().Key("queue-blocked-"+tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard),
		s.Background(a.pal.Elevated), s.Gap(Space4),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				if tk.Number > 0 {
					ui.Text(fmt.Sprintf("#%d", tk.Number)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
				}
				ui.Text(tk.Title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			})
			if text := taskQueueReasonText(ex); text != "" {
				ui.Text(text).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
			}
		})
	})
	card.OnClick(func() { a.openTaskDetail(tk.ID) })
}

func (a *App) queueTaskCall(call func(context.Context, *tasks.Client) error, ok func()) {
	t := a.tasks
	if t == nil || t.busy {
		return
	}
	env, okEnv := a.tasksEnvByID(t.env)
	if !okEnv {
		t.actionErr = S("tasks.noEnv")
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
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		cl := tasks.NewClient(env.Base, env.hc, env.Token)
		err := call(ctx, cl)
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil {
				return
			}
			cur.busy = false
			if err != nil {
				cur.actionErr = err.Error()
				a.bump()
				return
			}
			cur.actionErr = ""
			if ok != nil {
				ok()
			}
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

// fetchQueueDetails reads explain for queued tasks (bounded to 20) and the
// latest run for running tasks so the queue view can show why a task waits
// and how long it has been running.
func fetchQueueDetails(ctx context.Context, cl *tasks.Client, list []tasks.Task) (map[string]tasks.TaskExplain, map[string]tasks.Run) {
	var queued, running []tasks.Task
	for _, tk := range list {
		switch tk.State {
		case tasks.StateQueued:
			queued = append(queued, tk)
		case tasks.StateRunning:
			running = append(running, tk)
		}
	}
	sort.SliceStable(queued, func(i, j int) bool { return queued[i].Position < queued[j].Position })
	if len(queued) > 20 {
		queued = queued[:20]
	}
	if len(running) > 20 {
		running = running[:20]
	}
	explain := make(map[string]tasks.TaskExplain, len(queued))
	runs := make(map[string]tasks.Run, len(running))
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
	for _, tk := range running {
		tk := tk
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, rs, err := cl.GetTask(ctx, tk.ID)
			if err != nil || len(rs) == 0 {
				return
			}
			latest := rs[len(rs)-1]
			for _, r := range rs {
				if r.State == tasks.RunRunning || r.State == tasks.RunStarting {
					latest = r
				}
			}
			mu.Lock()
			runs[tk.ID] = latest
			mu.Unlock()
		}()
	}
	wg.Wait()
	return explain, runs
}

// taskCardMore is the small "⋯" control on a board or list card: it opens the
// card's move menu without taking width from the title.
func (a *App) taskCardMore(t *tasksOverview, tk tasks.Task) ui.Element {
	label := S("tasks.card.more")
	more := a.button("").Style(s.MinHeight(0), s.Padding(Space4, Space8), s.NoShrink(true)).Label(label).Tooltip(label)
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
		case tasks.StateRunning, tasks.StateBlocked, tasks.StateIntegrating:
			m.Separator()
			m.Item(S("tasks.card.runningHint")).Disabled(true)
		case tasks.StateCanceled:
			m.Item(S("tasks.card.move.review")).OnClick(func() { a.moveTaskAction(tk.ID, string(tasks.StateReview)) })
		}
		if tk.State != tasks.StateDone && tk.State != tasks.StateCanceled {
			m.Separator()
			m.Item(S("tasks.card.cancel")).Danger().OnClick(func() { a.moveTaskAction(tk.ID, string(tasks.StateCanceled)) })
		}
	}
}

// moveTaskAction posts a manual state move for a card and reloads the list; a
// failure lands in the tasks page's error bar.
func (a *App) moveTaskAction(id, state string) {
	a.queueTaskCall(func(ctx context.Context, cl *tasks.Client) error {
		_, _, err := cl.TaskAction(ctx, id, "move", state)
		return err
	}, func() {
		a.toast(a.taskStateLabel(tasks.State(state)))
	})
}

// acceptTaskAction accepts a review task from a card menu and reloads the list.
func (a *App) acceptTaskAction(id string) {
	a.queueTaskCall(func(ctx context.Context, cl *tasks.Client) error {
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
	sort.SliceStable(queued, func(i, j int) bool {
		if queued[i].Position != queued[j].Position {
			return queued[i].Position < queued[j].Position
		}
		if queued[i].Priority != queued[j].Priority {
			return queued[i].Priority > queued[j].Priority
		}
		if !queued[i].CreatedAt.Equal(queued[j].CreatedAt) {
			return queued[i].CreatedAt.Before(queued[j].CreatedAt)
		}
		return queued[i].ID < queued[j].ID
	})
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
	a.queueTaskCall(func(ctx context.Context, cl *tasks.Client) error {
		_, err := cl.ReorderTask(ctx, tk.ID, pos)
		return err
	}, nil)
}

// taskCard is one ticket row in the list: state pill, title, id and priority.
func (a *App) taskCard(tk tasks.Task) {
	card := ui.Box().Key(tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space12, Space12), s.Radius(RadiusCard),
		s.Background(a.pal.Elevated), s.Gap(Space4),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				a.tasksStatePill(tk.State)
				ui.Text(tk.Title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				ui.Text(taskNumberLabel(tk)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
			})
			if tk.Priority > 0 {
				ui.Text(fmt.Sprintf("P%d", tk.Priority)).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			}
			if reply := a.tasks.lastReply[tk.ID]; reply != "" {
				ui.Text("· "+taskReplySummary(reply)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
	})
	card.OnClick(func() { a.openTaskDetail(tk.ID) })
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
func (a *App) taskListCard(t *tasksOverview, tk tasks.Task) {
	title := tk.Title
	if tk.Number > 0 {
		title = fmt.Sprintf("#%d %s", tk.Number, tk.Title)
	}
	var meta []string
	if tk.State == tasks.StateQueued && tk.Position > 0 {
		meta = append(meta, fmt.Sprintf("Queue #%d", tk.Position))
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
		s.Background(a.pal.Elevated), s.Gap(Space4),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				a.tasksStatePill(tk.State)
				ui.Text(title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				if len(meta) > 0 {
					ui.Text(strings.Join(meta, " · ")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				}
				a.taskCardMore(t, tk)
			})
			if tk.Priority > 0 {
				ui.Text(fmt.Sprintf("P%d", tk.Priority)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			}
			if reply := a.tasks.lastReply[tk.ID]; reply != "" {
				ui.Text("· "+taskReplySummary(reply)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
	})
	card.OnClick(func() { a.openTaskDetail(tk.ID) })
	card.OnPointer(a.taskDragPointer(t, tk))
	card.DrawOver(func(p *ui.Painter, r ui.Rect) {
		a.noteTaskCardRect(tk.ID, r)
		if a.taskDragID == tk.ID {
			a.taskDragH = r.H
			if a.taskDragActive {
				p.Fill(r, a.pal.Panel.Alpha(.55), RadiusCard)
				p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, a.pal.AccentText.Alpha(.55), RadiusCard, 1.5)
			}
		}
	})
}

// tasksGroupHeader is one state heading in the grouped narrow list.
func (a *App) tasksGroupHeader(st tasks.State, count int) {
	row := ui.Row().Style(
		s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill),
		s.Padding(Space4, Space4), s.Radius(RadiusCard),
	)
	row.Children(func() {
		ui.Text(strings.ToUpper(a.taskStateLabel(st))+" · "+strconv.Itoa(count)).Style(
			s.FontSize(11), s.TextColor(a.pal.Text3),
			s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"),
		)
	})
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

// tasksSpaceCard is one space in the desktop left column; while managing it
// also offers edit and delete.
func (a *App) tasksSpaceCard(t *tasksOverview, sp tasks.Space) {
	selected := sp.ID == t.space
	card := ui.Box().Key(sp.ID).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard), s.Gap(Space4),
		s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
	)
	if selected {
		card = card.Style(s.Background(a.pal.Elevated), s.BorderColor(a.pal.Accent))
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
				more := bareIconSquare("more", S("tasks.spaces.menu"), a.actionSize())
				a.menuButton(more, a.spaceMenu(t, sp))
			})
			meta := sp.TargetBranch + " · " + sp.Agent
			if sp.Model != "" {
				meta += " · " + sp.Model
			}
			if sp.Archived {
				meta = S("tasks.spaces.archived") + " · " + meta
			}
			ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			if t.delID == sp.ID && !t.managing {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Padding(Space4, 0, 0, 0)).Children(func() {
					ui.Text(S("tasks.spaces.confirmDelete")).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.Grow(1), s.MinWidth(0), s.MaxLines(2))
					del := a.button(S("tasks.spaces.delete"))
					del = del.Style(s.TextColor(a.pal.Danger), s.FontWeight(s.Bold))
					del.OnClick(func() { a.deleteSpace(sp.ID) })
					cancel := a.button(S("tasks.spaces.cancel"))
					cancel.OnClick(func() {
						t.delID = ""
						a.refresh()
					})
				})
			}
			if t.managing {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Padding(Space4, 0, 0, 0)).Children(func() {
					a.button(S("tasks.spaces.edit")).OnClick(func() {
						a.openSpaceForm(sp.ID)
					})
					label := S("tasks.spaces.delete")
					confirm := t.delID == sp.ID
					if confirm {
						label = S("tasks.spaces.confirm")
					}
					del := a.button(label)
					if confirm {
						del = del.Style(s.TextColor(a.pal.Danger), s.FontWeight(s.Bold))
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
	card.OnClick(func() { a.selectTasksSpace(sp.ID) })
	card = card.ContextMenu(func(um *ui.Menu) {
		m := &appMenu{}
		a.spaceMenu(t, sp)(m)
		m.addTo(um)
	})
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
// the right when there is one.
func (a *App) tasksDesktop(t *tasksOverview) {
	ui.Row().Style(s.Gap(0), s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		a.tasksSidebar(t)
		a.tasksMain(t)
	})
}

// tasksSidebar is the desktop left column: the environment picker, the Inbox
// and Queue views, the spaces list and the scheduler status pinned below.
func (a *App) tasksSidebar(t *tasksOverview) {
	ui.Column().Style(
		s.Width(220), s.NoShrink(true), s.Padding(Space12), s.Gap(Space8),
		s.Background(a.pal.Panel), s.BorderWidth(1), s.BorderColor(a.pal.Stroke),
		s.Radius(RadiusCard), s.MinHeight(0), s.Height(s.Fill),
	).Children(func() {
		ui.ScrollView().Key("tasks-side").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
				envs := a.usableTaskEnvs()
				switch {
				case len(envs) > 1:
					ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
						for _, e := range envs {
							e := e
							a.tasksSideItem(e.Name, e.Source == t.env, func() {
								a.selectTasksEnv(e.Source)
							})
						}
					})
				case len(envs) == 1:
					e := envs[0]
					label := e.Name
					if host := a.taskCaps[e.Source].Hostname; host != "" {
						label += " · " + host
					}
					ui.Text(label).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				}
				ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
					ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						name := S("tasks.view.inbox")
						nameColor := a.pal.Text
						if t.view == "inbox" {
							nameColor = a.pal.AccentText
						}
						ui.Text(name).Style(s.FontSize(12), s.TextColor(nameColor), s.Grow(1))
						if t.inboxCounts.Open > 0 {
							ui.Text(strconv.Itoa(t.inboxCounts.Open)).Style(
								s.FontSize(10), s.TextColor(a.pal.Text), s.Padding(0, Space4),
								s.Radius(RadiusPill), s.Background(a.pal.Accent), s.NoShrink(true),
							)
						}
					}).OnClick(func() {
						t.view = "inbox"
						a.refresh()
					})
					ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						nameColor := a.pal.Text
						if t.view == "queue" {
							nameColor = a.pal.AccentText
						}
						ui.Text(S("tasks.view.queue")).Style(s.FontSize(12), s.TextColor(nameColor), s.Grow(1))
						if t.host != nil && t.host.Queued > 0 {
							ui.Text(strconv.Itoa(t.host.Queued)).Style(s.FontSize(10), s.TextColor(a.pal.Text3), s.NoShrink(true))
						}
					}).OnClick(func() {
						t.view = "queue"
						a.refresh()
					})
				})
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Text(S("tasks.spaces.title")).Style(s.FontSize(12), s.TextColor(a.pal.Text3), s.Grow(1))
					add := bareIconSquare("plus", S("tasks.spaces.new"), a.actionSize())
					add.OnClick(func() { a.openSpaceForm("new") })
				})
				if t.spaceErr != "" {
					ui.Text(t.spaceErr).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.MaxLines(3))
				}
				if len(t.spaces) == 0 {
					if !t.loading {
						ui.Text(S("tasks.spaces.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
					}
				} else {
					for _, sp := range t.spaces {
						if sp.Archived && !t.managing {
							continue
						}
						sp := sp
						a.tasksSpaceCard(t, sp)
					}
				}
				a.tasksAgentsSection(t)
			})
		})
		a.tasksHostBlock(t)
	})
}

// tasksSideItem is a clickable sidebar line for choosing an environment.
func (a *App) tasksSideItem(label string, active bool, onClick func()) {
	color := a.pal.Text
	row := ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill), s.Padding(Space4, Space8), s.Radius(RadiusCard))
	if active {
		color = a.pal.AccentText
		row = row.Style(s.Background(a.pal.Elevated))
	}
	row.Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.TextColor(color), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
	})
	row.OnClick(onClick)
}

// tasksHostBlock is the scheduler status pinned under the sidebar: how many
// tasks are running, whether the scheduler is paused, and its pause switch.
func (a *App) tasksHostBlock(t *tasksOverview) {
	if t.host == nil {
		if t.hostErr != "" {
			ui.Text(t.hostErr).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.MaxLines(3))
		}
		return
	}
	h := t.host
	status := S("tasks.host.active")
	statusColor := a.pal.Text2
	if h.Paused {
		status = S("tasks.host.paused")
		statusColor = a.pal.Working
	}
	ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
		ui.Text(S("tasks.host.running")+" "+fmt.Sprintf("%d/%d", h.Active, h.MaxConcurrency)).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.MaxLines(1))
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(statusColor), s.NoShrink(true))
			ui.Text(status).Style(s.FontSize(11), s.TextColor(statusColor), s.Grow(1), s.MaxLines(1))
		})
		label := S("tasks.host.pause")
		if h.Paused {
			label = S("tasks.host.resume")
		}
		btn := a.button(label).Disabled(t.hostBusy)
		btn.OnClick(func() {
			if t.hostBusy {
				return
			}
			a.updateHost(map[string]any{"paused": !h.Paused})
		})
	})
}

// tasksMain is the desktop centre column: the space or view heading, the New
// task button and the chosen view's content.
func (a *App) tasksMain(t *tasksOverview) {
	ui.Column().Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Padding(Space16), s.Gap(Space12), s.Height(s.Fill),
	).Children(func() {
		a.taskDropRect = nil
		a.taskCardRect = nil
		a.tasksMainHeader(t)
		if a.taskDragHint != "" {
			ui.Text(a.taskDragHint).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(1))
		}
		switch t.view {
		case "inbox":
			a.tasksInbox(t)
		case "queue":
			a.tasksQueue(t)
		default:
			a.tasksMainBody(t)
		}
	})
}

// tasksMainHeader is the centre column's heading row: the space or view name,
// the List/Board switch and the New task button.
func (a *App) tasksMainHeader(t *tasksOverview) {
	name := ""
	if t.view == "inbox" {
		name = S("tasks.view.inbox")
	} else if t.view == "queue" {
		name = S("tasks.view.queue")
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
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Text(name).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		a.tasksViewSwitch(t)
		if t.view != "inbox" && t.view != "queue" && t.space != "" {
			newBtn := a.primaryButton(S("tasks.new"))
			newBtn.OnClick(func() { a.openTaskCreate() })
		}
	})
}

// tasksMainBody is the centre column's ticket area for a space.
func (a *App) tasksMainBody(t *tasksOverview) {
	envs := a.usableTaskEnvs()
	switch {
	case len(a.taskEnvs()) == 0:
		ui.Text(S("tasks.noEnv")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		return
	case len(envs) == 0:
		checking := false
		for _, e := range a.taskEnvs() {
			if !a.taskCaps[e.Source].Checked {
				checking = true
				break
			}
		}
		if checking {
			ui.Text(S("tasks.checking")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		} else {
			ui.Text(S("tasks.noService")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		}
		return
	}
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
					a.refresh()
				})
			})
		default:
			if t.view == "board" {
				a.tasksBoard(t, visible)
			} else {
				grouped := t.filter == "" || t.filter == "needs"
				ui.ScrollView().Key("tasks-cards").TrackScroll(a.tasks.cardsScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
						if !grouped {
							for _, tk := range visible {
								a.taskListCard(t, tk)
							}
							return
						}
						for _, st := range taskStateOrder {
							var group []tasks.Task
							for _, tk := range visible {
								if tk.State == st {
									group = append(group, tk)
								}
							}
							if len(group) == 0 {
								continue
							}
							grp := ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(Space4), s.Radius(RadiusCard))
							grp.DrawOver(func(p *ui.Painter, r ui.Rect) {
								a.noteTaskDropSlot(st, r)
								if bg, ok := a.taskDropBackground(st); ok {
									p.Fill(r, bg, RadiusCard)
								}
							})
							grp.Children(func() {
								a.tasksGroupHeader(st, len(group))
								for _, tk := range group {
									a.taskListCard(t, tk)
								}
							})
						}
					})
				})
			}
		}
	}
}

// tasksDetailPanel is the desktop right column: the open ticket with its state
// menu, actions, tabs and follow-up box, scrolled independently of the list.
func (a *App) tasksDetailPanel(t *tasksOverview) {
	d := t.detail
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		closeBtn := bareIconSquare("close", S("tasks.detail.close"), a.actionSize())
		closeBtn.OnClick(func() { a.closeTaskDetail() })
		if d != nil {
			ui.Text(taskNumberLabel(*d)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
			a.taskStatePillMenu(t, *d)
			ui.Box().Style(s.Grow(1))
			if (d.State == tasks.StateBacklog || d.State == tasks.StateBlocked) && !t.taskEdit {
				a.button(S("tasks.edit")).OnClick(func() { a.openTaskEdit() })
			}
		}
	})
	if t.detailErr != "" {
		ui.Text(t.detailErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
	}
	if d == nil {
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	}
	ui.Text(d.Title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.MinWidth(0))
	a.taskDetailActions(t)
	ui.ScrollView().Key("tasks-detail").TrackScroll(a.tasks.detailScroll).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space8)).Children(func() {
			a.taskDetailDelivery(t)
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
	a.taskDetailFollowUp(t)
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
			if t.spaceErr != "" {
				ui.Text(t.spaceErr).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.MaxLines(3))
			}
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
							a.refresh()
						})
					})
				default:
					if t.view == "board" {
						a.tasksBoard(t, visible)
					} else {
						ui.ScrollView().Key("tasks-cards").TrackScroll(a.tasks.cardsScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
							ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
								for _, tk := range visible {
									a.taskCard(tk)
								}
							})
						})
					}
				}
			}
		})
	})
}

// taskBoardColumns are the five board columns in order, each with the states
// that land in it. Canceled tasks are left out of the board.
var taskBoardColumns = []struct {
	label  string
	states []tasks.State
	target tasks.State
}{
	{"tasks.board.backlog", []tasks.State{tasks.StateBacklog}, tasks.StateBacklog},
	{"tasks.board.queued", []tasks.State{tasks.StateQueued}, tasks.StateQueued},
	{"tasks.board.running", []tasks.State{tasks.StateRunning, tasks.StateIntegrating}, tasks.StateRunning},
	{"tasks.board.review", []tasks.State{tasks.StateReview, tasks.StateBlocked}, tasks.StateReview},
	{"tasks.board.done", []tasks.State{tasks.StateDone}, tasks.StateDone},
}

// tasksBoard draws the desktop board: five fixed columns in a horizontal
// scroll, each with its own vertical scroll of compact cards.
func (a *App) tasksBoard(t *tasksOverview, visible []tasks.Task) {
	ui.ScrollView().Key("tasks-board").Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.ScrollX),
	).Children(func() {
		ui.Row().Style(s.Gap(Space12), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			for _, col := range taskBoardColumns {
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
				colEl := ui.Column().Style(
					s.Width(236), s.NoShrink(true), s.Gap(Space8), s.Height(s.Fill),
					s.Padding(Space8), s.Radius(RadiusCard), s.Background(a.pal.Bg.Alpha(.35)),
				)
				colEl.DrawOver(func(p *ui.Painter, r ui.Rect) {
					a.noteTaskDropSlot(col.target, r)
					if _, ok := a.taskDropBackground(col.target); !ok {
						return
					}
					ink := a.pal.AccentText
					if !taskMoveAllowed(a.taskDragFrom, col.target) {
						ink = a.pal.Danger
						p.Fill(r, ink.Alpha(.05), RadiusCard)
						p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, ink.Alpha(.6), RadiusCard, 1.5)
						return
					}
					p.Fill(r, ink.Alpha(.04), RadiusCard)
					ids := make([]string, 0, len(items))
					for _, it := range items {
						ids = append(ids, it.ID)
					}
					a.taskDropPlaceholder(p, r, ids, 30, ink)
				})
				colEl.Children(func() {
					ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill), s.Padding(0, Space4)).Children(func() {
						ui.Text(S(col.label)).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(a.pal.Text2), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
						ui.Text(strconv.Itoa(len(items))).Style(
							s.FontSize(10), s.TextColor(a.pal.Text3), s.NoShrink(true),
							s.Padding(0, Space4), s.Radius(RadiusPill), s.Background(a.pal.Elevated),
						)
					})
					ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
						ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
							if len(items) == 0 {
								ui.Text("—").Style(s.FontSize(12), s.TextColor(a.pal.Text3))
								return
							}
							for _, tk := range items {
								a.taskBoardCard(t, tk)
							}
						})
					})
				})
			}
		})
	})
}

// taskBoardCard is one compact ticket card on the board.
func (a *App) taskBoardCard(t *tasksOverview, tk tasks.Task) {
	card := ui.Box().Key(tk.ID).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard),
		s.Background(a.pal.Elevated), s.Gap(Space4),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	)
	card.Children(func() {
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Text(tk.Title).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.MaxLines(2))
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text(taskNumberLabel(tk)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Grow(1), s.MinWidth(0))
				if tk.Priority > 0 {
					ui.Text(fmt.Sprintf("P%d", tk.Priority)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
				}
				a.taskCardMore(t, tk)
			})
			if reply := a.tasks.lastReply[tk.ID]; reply != "" {
				ui.Text("· "+taskReplySummary(reply)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
	})
	card.OnClick(func() { a.openTaskDetail(tk.ID) })
	card.OnPointer(a.taskDragPointer(t, tk))
	card.DrawOver(func(p *ui.Painter, r ui.Rect) {
		a.noteTaskCardRect(tk.ID, r)
		if a.taskDragID == tk.ID {
			a.taskDragH = r.H
			if a.taskDragActive {
				p.Fill(r, a.pal.Panel.Alpha(.55), RadiusCard)
				p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, a.pal.AccentText.Alpha(.55), RadiusCard, 1.5)
			}
		}
	})
}

// tasksNarrowList is the phone/narrow layout: the action row, then either the
// spaces list, a space prompt, or the filtered ticket cards.
func (a *App) tasksNarrowList(t *tasksOverview) {
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.Box().Style(s.Grow(1))
		if t.space != "" {
			a.button(S("tasks.new")).OnClick(func() {
				a.openTaskCreate()
			})
		}
		a.button(S("tasks.spaces.manage")).OnClick(func() {
			t.managing = !t.managing
			t.spaceEdit = ""
			t.spaceErr = ""
			t.delID = ""
			t.sf = nil
			a.refresh()
		})
	})
	switch {
	case t.space == "":
		if t.loaded && len(t.spaces) == 0 {
			ui.Column().Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space24, 0)).Children(func() {
				ui.Text(S("tasks.spaces.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
				a.button(S("tasks.spaces.new")).OnClick(func() {
					t.managing = true
					a.openSpaceForm("new")
				})
			})
		} else if len(t.spaces) > 0 {
			ui.Text(S("tasks.selectSpace")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		}
	case len(t.list) == 0 && !t.loading:
		a.tasksEmptyState(S("tasks.empty"), S("tasks.new"), func() { a.openTaskCreate() })
	default:
		a.tasksMobileStats(t)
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
					a.refresh()
				})
			})
		default:
			grouped := t.filter == "" || t.filter == "needs"
			ui.ScrollView().Key("tasks-cards").TrackScroll(a.tasks.cardsScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
					if !grouped {
						for _, tk := range visible {
							a.taskListCard(t, tk)
						}
						return
					}
					for _, st := range taskStateOrder {
						var group []tasks.Task
						for _, tk := range visible {
							if tk.State == st {
								group = append(group, tk)
							}
						}
						if len(group) == 0 {
							continue
						}
						grp := ui.Column().Style(s.Gap(Space8), s.Width(s.Fill), s.Padding(Space4), s.Radius(RadiusCard))
						ids := make([]string, 0, len(group))
						for _, it := range group {
							ids = append(ids, it.ID)
						}
						grp.DrawOver(func(p *ui.Painter, r ui.Rect) {
							a.noteTaskDropSlot(st, r)
							if _, ok := a.taskDropBackground(st); !ok {
								return
							}
							ink := a.pal.AccentText
							if !taskMoveAllowed(a.taskDragFrom, st) {
								ink = a.pal.Danger
								p.Fill(r, ink.Alpha(.05), RadiusCard)
								p.StrokeDashed(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, ink.Alpha(.6), RadiusCard, 1.5)
								return
							}
							p.Fill(r, ink.Alpha(.04), RadiusCard)
							a.taskDropPlaceholder(p, r, ids, 28, ink)
						})
						grp.Children(func() {
							a.tasksGroupHeader(st, len(group))
							for _, tk := range group {
								a.taskListCard(t, tk)
							}
						})
					}
				})
			})
		}
	}
}

// taskCreateForm is the new-task form shown in place of the list: a title, an
// optional body, and create/cancel.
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
	ui.Column().Style(s.Gap(Space8), s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		titleColumn := func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
				ui.Text(S("tasks.field.title")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
				in := a.formInput(titleSig)
				in.Placeholder(S("tasks.field.titleOptional"))
				in.Label(S("tasks.field.titleOptional"))
				in.Element = in.Element.Style(s.Width(s.Fill))
				in.AutoFocus()
			})
		}
		prioColumn := func() {
			ui.Column().Style(s.Width(210), s.Gap(Space4)).Children(func() {
				ui.Text(S("tasks.field.priority")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
				prio := a.formInput(prioSig)
				prio.Placeholder(S("tasks.field.priorityHint"))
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
		ui.Text(S("tasks.field.body")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
		body := a.formTextArea(a.textArea(bodySig))
		body.Placeholder(S("tasks.field.bodyPlaceholder"))
		body.Label(S("tasks.field.body"))
		body.Lines(4, 10)
		body.Element = body.Element.Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
		del := ui.Combobox(deliverySig, func() []string { return labelsOf(taskDeliveryChoices, deliveryChoiceLabel) })
		delField := a.spaceField("tasks.field.delivery", del)
		delField.Children(func() {
			a.spaceHint(S("tasks.field.deliveryHint"))
		})
		a.taskDepsField(t.list, &t.newDeps, "")
		if t.newAgentSig == nil {
			t.newAgentSig = ui.NewSignal(a.agentLabel(t, t.newAgentID))
		}
		agentSig := t.newAgentSig
		ui.Watch(func() string { return agentSig.Get() }, func(v, _ string) {
			if id, ok := a.agentIDByLabel(t, v); ok {
				t.newAgentID = id
			}
		})
		agentPick := ui.Combobox(agentSig, func() []string { return a.agentOptionLabels(t) })
		agentPick.Label(S("tasks.field.agent")).Placeholder(S("tasks.agent.none"))
		agentPick.Element = agentPick.Element.Style(s.Width(s.Fill))
		a.spaceField("tasks.field.agent", agentPick)
		auto := ui.NewSignal(t.autoStart)
		ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
			ui.Checkbox(auto, S("tasks.create.autoStart")).Style(s.FontSize(12))
			a.spaceHint(S("tasks.create.autoStartHint"))
		})
		ui.Watch(func() bool { return auto.Get() }, func(v, _ bool) { t.autoStart = v })
		if t.createErr != "" {
			ui.Text(t.createErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
		}
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			create := a.primaryButton(S("tasks.create")).Disabled(func() bool {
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
				return strings.TrimSpace(title) == "" && strings.TrimSpace(bodyText) == ""
			})
			create.OnClick(func() {
				a.createTask()
			})
			a.button(S("tasks.cancel")).Disabled(t.createBusy).OnClick(func() {
				a.closeTaskCreate()
			})
		})
	})
}

// taskDepsField renders the dependency picker shared by the create and edit
// forms: one check box per open task, with sel updated as they are toggled.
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
		ui.Text(t.detailErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
	}
	d := t.detail
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
		back := a.button(S("tasks.back"))
		back.OnClick(func() { a.closeTaskDetail() })
		if d != nil && (d.State == tasks.StateBacklog || d.State == tasks.StateBlocked) && !t.taskEdit {
			a.button(S("tasks.edit")).OnClick(func() { a.openTaskEdit() })
		}
	})
	if d == nil {
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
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
	ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	if len(d.Deps) > 0 {
		ui.Text("deps: "+strings.Join(d.Deps, ", ")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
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
	ui.ScrollView().Key("tasks-detail").TrackScroll(a.tasks.detailScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space8)).Children(func() {
			a.taskDetailDelivery(t)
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
			ui.Column().Style(s.Gap(Space8), s.Width(s.Fill)).Children(func() {
				// Title and priority share one row on a wide desktop so the
				// two short fields read as a header rather than a stack.
				titleColumn := func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
						ui.Text(S("tasks.field.title")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
						title := a.formInput(titleSig)
						title.Label(S("tasks.field.title"))
						title.Element = title.Element.Style(s.Width(s.Fill))
					})
				}
				prioColumn := func() {
					ui.Column().Style(s.Width(120), s.Gap(Space4)).Children(func() {
						ui.Text(S("tasks.field.priority")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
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
				ui.Text(S("tasks.field.body")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
				body := a.formTextArea(a.textArea(bodySig))
				body.Label(S("tasks.field.body"))
				body.Lines(3, 8)
				body.Element = body.Element.Style(s.Width(s.Fill))
				ui.Text(S("tasks.field.acceptance")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
				accept := a.formTextArea(a.textArea(acceptSig))
				accept.Label(S("tasks.field.acceptance"))
				accept.Lines(2, 6)
				accept.Element = accept.Element.Style(s.Width(s.Fill))
				del := ui.Combobox(deliverySig, func() []string { return labelsOf(taskDeliveryChoices, deliveryChoiceLabel) })
				delField := a.spaceField("tasks.field.delivery", del)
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
				agentPick := ui.Combobox(agentSig, func() []string { return a.agentOptionLabels(t) })
				agentPick.Label(S("tasks.field.agent")).Placeholder(S("tasks.agent.none"))
				agentPick.Element = agentPick.Element.Style(s.Width(s.Fill))
				a.spaceField("tasks.field.agent", agentPick)
				a.taskDepsField(t.list, &tf.Deps, tf.ID)
			})
		})
		if tf.err != "" {
			ui.Text(tf.err).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
		}
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			save := a.primaryButton(S("tasks.save")).Disabled(tf.busy)
			save.OnClick(func() { a.saveTaskEdit() })
			a.button(S("tasks.cancel")).Disabled(tf.busy).OnClick(func() { a.closeTaskEdit() })
		})
	})
}

// taskDetailDelivery shows the last run's delivery evidence: workspace,
// candidate and final commits, verification, push and session.
func (a *App) taskDetailDelivery(t *tasksOverview) {
	if len(t.runs) == 0 {
		return
	}
	r := t.runs[len(t.runs)-1]
	ui.Text(S("tasks.delivery")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	stateLine := string(r.State)
	if r.Phase != "" {
		stateLine += " / " + r.Phase
	}
	ui.Text(stateLine).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.MaxLines(2))
	ws := r.Workspace.Branch
	if sha := shortSHA(r.Workspace.BaseSHA); sha != "" {
		if ws != "" {
			ws += " · "
		}
		ws += sha
	}
	if ws != "" {
		ui.Text(S("tasks.delivery.workspace")+": "+ws).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(2))
	}
	ui.Text(S("tasks.delivery.candidate")+": "+dashSHA(r.Delivery.CandidateSHA)).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	ui.Text(S("tasks.delivery.final")+": "+dashSHA(r.Delivery.FinalSHA)).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	verify := S("tasks.delivery.verifyFailed")
	switch {
	case r.Delivery.Verified:
		verify = S("tasks.delivery.verified")
	case strings.Contains(r.Delivery.Note, "not verified"):
		verify = S("tasks.delivery.unverified")
	}
	ui.Text(verify).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	if r.Delivery.Integration != "" {
		line := S("tasks.integration." + r.Delivery.Integration)
		if r.Delivery.Pushed {
			line += " · " + S("tasks.delivery.pushed")
		}
		ui.Text(line).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	} else if r.Delivery.Pushed {
		ui.Text(S("tasks.delivery.pushed")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	} else if sp, ok := a.taskSpaceByID(t, t.detail.SpaceID); ok && !sp.AutoPush {
		ui.Text(S("tasks.delivery.notPushed")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	}
	if note := strings.TrimSpace(r.Delivery.Note); note != "" && note != "not verified: no verify hook" {
		ui.Text(note).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(3))
	}
	sess := r.Session.Agent
	if r.Session.PaneID != "" {
		if sess != "" {
			sess += " · "
		}
		sess += r.Session.PaneID
	}
	if sess != "" {
		ui.Text(S("tasks.delivery.session")+": "+sess).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(2))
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

// taskDetailFollowUp is the bottom input: chips pick only the actions the
// task's state supports (note only, steer, or send back), and the input and
// button label follow the chosen mode.
func (a *App) taskDetailFollowUp(t *tasksOverview) {
	if t.followUpSig == nil {
		t.followUpSig = ui.NewSignal(t.followUp)
	}
	sig := t.followUpSig
	ui.Watch(func() string { return sig.Get() }, func(v, _ string) { t.followUp = v })
	state := tasks.State("")
	if t.detail != nil {
		state = t.detail.State
	}
	mode := followModeFor(state, t.followMode)
	label := S("tasks.follow.comment")
	placeholder := S("tasks.follow.commentPlaceholder")
	switch mode {
	case "steer":
		label = S("tasks.follow.steer")
		placeholder = S("tasks.follow.steerPlaceholder")
	case "rework":
		label = S("tasks.follow.rework")
		placeholder = S("tasks.follow.placeholder")
		if state == tasks.StateReview {
			placeholder = S("tasks.follow.reviewPlaceholder")
		}
	}
	if t.followUpBusy {
		label = S("tasks.follow.sending")
	}
	ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
			for _, m := range followModes(state) {
				m := m
				a.tasksChip(S("tasks.follow.mode."+m), m == mode, func() {
					t.followMode = m
					a.refresh()
				})
			}
		})
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			in := a.formInput(sig)
			in.Placeholder(placeholder)
			in.Label(label)
			in.Element = in.Element.Style(s.Grow(1), s.MinWidth(0))
			b := a.primaryButton(label).Disabled(t.followUpBusy)
			b.OnClick(func() {
				if t.followUpBusy {
					return
				}
				a.sendTaskFollowUp()
			})
		})
		if t.followUpErr != "" {
			ui.Text(t.followUpErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
		}
	})
}

// taskDetailTabs is the Activity / Changes / Runs choice above the detail body.
func (a *App) taskDetailTabs(t *tasksOverview) {
	tab := t.detailTab
	if tab == "" {
		tab = "activity"
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
		a.tasksChip(S("tasks.tab.activity"), tab == "activity", func() { a.selectDetailTab("activity") })
		a.tasksChip(S("tasks.tab.changes"), tab == "changes", func() { a.selectDetailTab("changes") })
		a.tasksChip(S("tasks.tab.runs"), tab == "runs", func() { a.selectDetailTab("runs") })
	})
}

// taskDetailChanges shows the open task's branch, integration state, commits
// and changed files, with an expanded file's patch under the list.
func (a *App) taskDetailChanges(t *tasksOverview) {
	if t.changesErr != "" {
		ui.Text(S("tasks.error")+": "+t.changesErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
		return
	}
	c := t.changes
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
	var status []string
	if c.Branch != "" {
		status = append(status, c.Branch)
	}
	if c.Integration != "" {
		status = append(status, S("tasks.integration."+c.Integration))
	}
	if len(status) > 0 {
		ui.Text(strings.Join(status, " · ")).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(2))
	}
	if len(c.Commits) > 0 {
		ui.Text(S("tasks.changes.commits")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
		commits := c.Commits
		if len(commits) > 20 {
			commits = commits[:20]
		}
		for _, cm := range commits {
			ui.Text(shortSHA(cm.SHA)+" "+cm.Subject).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
		}
	}
	if len(c.Files) == 0 {
		ui.Text(S("tasks.changes.noChanges")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	}
	ui.Text(S("tasks.changes.files")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	for _, f := range c.Files {
		f := f
		row := ui.Box().Key("task-change-"+f.Path).Style(
			s.Width(s.Fill), s.Padding(Space4, Space8), s.Radius(RadiusCard),
			s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
		)
		row.Children(func() {
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text(f.Status).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(a.pal.AccentText), s.NoShrink(true))
				ui.Text(f.Path).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
				ui.Text(fmt.Sprintf("+%d −%d", f.Additions, f.Deletions)).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
			})
		})
		row.OnClick(func() { a.toggleTaskPatch(f.Path) })
		if t.patchPath == f.Path {
			if t.patchErr != "" {
				ui.Text(S("tasks.error")+": "+t.patchErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
			} else if t.patch == "" {
				ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
			} else {
				ui.ScrollView().Key("task-patch").Style(s.MaxHeight(400), s.Width(s.Fill)).Children(func() {
					ui.Text(t.patch).Style(s.Font(MonoCode), s.FontSize(11), s.TextColor(a.pal.Text)).Selectable()
				})
			}
		}
	}
	if c.Truncated {
		ui.Text(S("tasks.changes.truncated")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	}
}

func (a *App) taskDetailRuns(t *tasksOverview) {
	ui.Text(S("tasks.runs")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	if len(t.runs) == 0 {
		return
	}
	runs := t.runs
	if len(runs) > 3 {
		runs = runs[len(runs)-3:]
	}
	for _, r := range runs {
		line := fmt.Sprintf("%s / %s", r.State, r.Phase)
		if r.Workspace.Branch != "" {
			line += " · " + r.Workspace.Branch
		}
		sha := r.Delivery.CandidateSHA
		if len(sha) > 8 {
			sha = sha[:8]
		}
		if sha != "" || r.Delivery.Verified || r.Delivery.Pushed {
			line += fmt.Sprintf(" · %s verified=%t pushed=%t", sha, r.Delivery.Verified, r.Delivery.Pushed)
		}
		ui.Column().Style(s.Gap(Space4)).Children(func() {
			ui.Text(line).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.MaxLines(2))
			if r.Delivery.Note != "" {
				ui.Text(r.Delivery.Note).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.MaxLines(2))
			}
		})
	}
}

func (a *App) taskDetailEvents(t *tasksOverview) {
	ui.Text(S("tasks.events")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	for _, ev := range t.events {
		if ev.Kind == "task.agent.reply" {
			text := taskEventReplyText(ev)
			if text == "" {
				continue
			}
			ui.Column().Style(s.Gap(Space4), s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusCard), s.Background(a.pal.Elevated)).Children(func() {
				ui.Text(S("tasks.event.agentReply")).Style(s.FontSize(11), s.TextColor(a.pal.AccentText))
				ui.Text(text).Style(s.FontSize(12), s.TextColor(a.pal.Text))
			})
			continue
		}
		line := fmt.Sprintf("#%d %s %s", ev.Seq, ev.Kind, taskEventsPayload(ev))
		ui.Text(strings.TrimSpace(line)).Style(s.FontSize(10), s.TextColor(a.pal.Text3), s.MaxLines(1), s.Ellipsis("…"))
	}
}

func (a *App) taskDetailActions(t *tasksOverview) {
	d := t.detail
	if d == nil {
		return
	}
	label := a.taskActionLabel(d.State)
	action := taskActionName(d.State)
	if label == "" || action == "" {
		return
	}
	// Review's accept is the step that follows it; the row offers Accept
	// rather than both Approve and Accept, which read as the same button.
	if d.State == tasks.StateReview {
		label, action = S("tasks.action.accept"), "accept"
	}
	type extraAction struct{ key, action string }
	var extras []extraAction
	switch d.State {
	case tasks.StateReview:
		extras = []extraAction{
			{"tasks.action.merge", "merge"},
			{"tasks.action.push", "push"},
		}
	case tasks.StateDone:
		if len(t.runs) > 0 {
			last := t.runs[len(t.runs)-1]
			if last.Delivery.Integration == "unmerged" {
				extras = append(extras, extraAction{"tasks.action.merge", "merge"})
			}
			if last.Delivery.Integration == "merged" && !last.Delivery.Pushed {
				extras = append(extras, extraAction{"tasks.action.push", "push"})
			}
		}
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		if t.busy {
			label = S("tasks.action.busy")
		}
		b := a.primaryButton(label).Disabled(t.busy)
		b.OnClick(func() {
			if t.busy {
				return
			}
			a.taskAction(action)
		})
		for _, ex := range extras {
			ex := ex
			eb := a.button(S(ex.key)).Disabled(t.busy)
			eb.OnClick(func() {
				if t.busy {
					return
				}
				a.taskAction(ex.action)
			})
		}
		if len(t.runs) > 0 {
			last := t.runs[len(t.runs)-1]
			if last.Workspace.WorkspaceID != "" {
				ob := a.button(S("tasks.action.openSession")).Disabled(t.busy)
				ob.OnClick(func() {
					if t.busy {
						return
					}
					a.openTaskSession(t)
				})
			}
			if last.State != tasks.RunRunning && last.State != tasks.RunStarting && last.State != tasks.RunQueued && last.Workspace.WorkspaceID != "" {
				if _, ok := a.taskWorkspaceSession(last.Workspace.WorkspaceID); ok {
					cb := a.button(S("tasks.action.closeSession")).Disabled(t.busy)
					cb.OnClick(func() {
						if t.busy {
							return
						}
						a.taskCloseConversation(t)
					})
				}
			}
			if last.State == tasks.RunRunning || last.State == tasks.RunStarting || last.State == tasks.RunQueued {
				sb := a.button(S("tasks.action.stop")).Disabled(t.busy)
				sb = sb.Style(s.TextColor(a.pal.Danger), s.FontWeight(s.Bold))
				sb.OnClick(func() {
					if t.busy {
						return
					}
					a.taskAction("cancel")
				})
			}
		}
	})
	if t.actionErr != "" {
		ui.Text(t.actionErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
	}
	if t.sessionHint != "" {
		ui.Text(t.sessionHint).Style(s.FontSize(12), s.TextColor(a.pal.Text3), s.MaxLines(3))
	}
}

// latestTaskRun returns the newest run of the open task, when there is one.
func latestTaskRun(t *tasksOverview) (tasks.Run, bool) {
	if t == nil || len(t.runs) == 0 {
		return tasks.Run{}, false
	}
	return t.runs[len(t.runs)-1], true
}

// taskWorkspaceSession finds the roost session bound to a herdr workspace.
func (a *App) taskWorkspaceSession(ws string) (core.Session, bool) {
	if ws == "" || a.client == nil {
		return core.Session{}, false
	}
	for _, sess := range a.client.Sessions() {
		if sess.Workspace == ws {
			return sess, true
		}
	}
	return core.Session{}, false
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
	id, rev := t.task, t.detailRev
	if sess, ok := a.taskWorkspaceSession(ws); ok {
		a.openSessionFromTask(sess.Key())
		return
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		if a.client != nil {
			for _, conn := range a.client.Conns() {
				if conn.State == client.StateConnected {
					_ = a.client.Refresh(ctx, conn.Source.ID)
				}
			}
		}
		a.updateQuiet(func() {
			cur := a.tasks
			if cur == nil || !cur.open || cur.task != id || cur.detailRev != rev {
				return
			}
			if sess, ok := a.taskWorkspaceSession(ws); ok {
				cur.sessionHint = ""
				a.openSessionFromTask(sess.Key())
				return
			}
			cur.sessionHint = S("tasks.openSession.missing")
			a.bump()
			// The conversation is gone from the live list. Take the person to
			// the history inventory, where closed conversations stay readable.
			a.update(func() {
				a.setInventory(inventoryHistory)
				a.closeTasks()
			})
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
		a.refresh()
		return
	}
	t.sessionHint = S("tasks.session.closedHint")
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
			s.BorderWidth(1), s.BorderColor(a.pal.Working.Alpha(.30)),
		).Children(func() {
			ui.Text(S("tasks.conflict.title")).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(a.pal.Working))
			if note := strings.TrimSpace(clipRunes(last.Delivery.Note, 160)); note != "" {
				ui.Text(note).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(2))
			}
			ui.Text(S("tasks.conflict.hint")).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(3))
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				if last.Workspace.WorkspaceID != "" {
					ob := a.button(S("tasks.action.openSession")).Disabled(t.busy)
					ob.OnClick(func() {
						if t.busy {
							return
						}
						a.openTaskSession(t)
					})
				}
				rb := a.button(S("tasks.conflict.retry")).Disabled(t.busy)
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
	sf.AutoMerge = false
	sf.AutoPush = false
	sf.AutoRetry = false
	sf.HumanReview = true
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
			sf.AutoPush = sp.AutoPush
			sf.AutoSchedule = sp.AutoSchedule
			sf.AutoCommit = sp.AutoCommit
			sf.AutoMerge = sp.AutoMerge
			sf.AutoRetry = sp.AutoRetry
			sf.HumanReview = sp.HumanReview
			sf.Isolation = sp.Isolation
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
	sf.autoScheduleSig = ui.NewSignal(sf.AutoSchedule)
	sf.autoCommitSig = ui.NewSignal(sf.AutoCommit)
	sf.autoMergeSig = ui.NewSignal(sf.AutoMerge)
	sf.autoRetrySig = ui.NewSignal(sf.AutoRetry)
	sf.humanReviewSig = ui.NewSignal(sf.HumanReview)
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
		a.refresh()
		return
	}
	conc := 0
	if v := strings.TrimSpace(sf.Concurrency); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			sf.err = err.Error()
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
			a.refresh()
			return
		}
		timeout = n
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
			a.refresh()
			return
		}
	}
	fields := map[string]any{
		"name":            name,
		"base_dir":        dir,
		"target_branch":   branch,
		"agent":           agent,
		"agent_id":        sf.AgentID,
		"model":           sf.Model,
		"agent_args":      sf.Args,
		"concurrency":     conc,
		"isolation":       isolation,
		"auto_schedule":   sf.AutoSchedule,
		"auto_commit":     sf.AutoCommit,
		"auto_merge":      sf.AutoMerge,
		"auto_push":       sf.AutoPush,
		"auto_retry":      sf.AutoRetry,
		"human_review":    sf.HumanReview,
		"timeout_seconds": timeout,
		"hooks": tasks.Hooks{
			Setup:   strings.TrimSpace(sf.Setup),
			Verify:  strings.TrimSpace(sf.Verify),
			Cleanup: strings.TrimSpace(sf.Cleanup),
		},
	}
	if edit != "new" {
		fields["revision"] = sp.Revision
		if sp.Remote != "" {
			fields["remote"] = sp.Remote
		}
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

// tasksSpacesBody shows the space manager: the space list with edit and
// delete, or the open form.
func (a *App) tasksSpacesBody(t *tasksOverview) {
	if t.spaceEdit != "" {
		a.tasksSpaceForm(t)
		return
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		a.button(S("tasks.spaces.new")).OnClick(func() {
			a.openSpaceForm("new")
		})
	})
	if t.spaceErr != "" {
		ui.Text(t.spaceErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
	}
	if len(t.spaces) == 0 && !t.loading {
		ui.Text(S("tasks.spaces.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	} else {
		ui.ScrollView().Key("tasks-spaces").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Dividers(s.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
				for _, sp := range t.spaces {
					sp := sp
					ui.Row().Key(sp.ID).Style(s.Gap(Space8), s.Align(s.Center), s.Padding(Space8, Space8)).Children(func() {
						ui.Column().Style(s.Gap(Space4), s.Grow(1), s.MinWidth(0)).Children(func() {
							name := sp.Name
							if name == "" {
								name = sp.ID
							}
							ui.Text(name).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
							ui.Text(sp.BaseDir).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
							meta := sp.TargetBranch + " · " + sp.Agent
							if sp.Model != "" {
								meta += " · " + sp.Model
							}
							ui.Text(meta).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1), s.SingleLine(true))
						})
						a.button(S("tasks.spaces.edit")).OnClick(func() {
							a.openSpaceForm(sp.ID)
						})
						label := S("tasks.spaces.delete")
						if t.delID == sp.ID {
							label = S("tasks.spaces.confirm")
						}
						a.button(label).OnClick(func() {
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
	}
	a.tasksAgentsSection(t)
}

// tasksAgentsSection is the Agents block at the bottom of the space manager:
// a heading with the count, the new-agent action, and the agent rows.
func (a *App) tasksAgentsSection(t *tasksOverview) {
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.Text(S("tasks.agents.title")+" · "+strconv.Itoa(len(t.agents))).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Grow(1))
		a.button(S("tasks.agents.new")).OnClick(func() {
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
		a.refresh()
		return
	}
	env, ok := a.tasksEnvByID(t.env)
	if !ok {
		af.err = S("tasks.noEnv")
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
			ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
				name := a.formInput(nameSig)
				name.Placeholder(S("tasks.agent.name"))
				a.spaceField("tasks.agent.name", name)
				kind := ui.Combobox(kindSig, func() []string { return agentKinds })
				kind.Label(S("tasks.agent.kind")).Placeholder(S("tasks.agent.kind"))
				kind.Element = kind.Element.Style(s.Width(s.Fill))
				a.spaceField("tasks.agent.kind", kind)
				model := ui.Combobox(modelSig, func() []string { return t.agentModels })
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
		if af.err != "" {
			ui.Text(af.err).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
		}
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			save := a.primaryButton(S("tasks.agent.save")).Disabled(af.busy)
			save.OnClick(func() { a.saveAgentForm() })
			if t.agentEdit != "new" && af.ID != "" {
				del := a.button(S("tasks.agent.delete")).Disabled(af.busy)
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
			a.button(S("tasks.cancel")).Disabled(af.busy).OnClick(func() {
				a.closeAgentForm()
			})
		})
	})
}

// spaceSection names one block of the space form: the settings section
// caption above the fields that belong to it.
func (a *App) spaceSection(titleKey string) ui.Element {
	return ui.Text(S(titleKey)).Style(
		s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(a.pal.Text2),
		s.Padding(Space8, 0, Space4, 0),
	)
}

// spaceHint is the muted one-line explanation under a field.
func (a *App) spaceHint(text string) ui.Element {
	return ui.Text(text).Style(s.FontSize(10), s.TextColor(a.pal.Text3))
}

// spaceField lays out one labelled space form field: a visible label above
// the input, with any hint added below by the caller.
func (a *App) spaceField(labelKey string, in *ui.TextInputElement) ui.Element {
	col := ui.Column().Style(s.Gap(Space4), s.Width(s.Fill))
	col.Children(func() {
		ui.Text(S(labelKey)).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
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
		ui.Text(S(labelKey)).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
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
		s.BorderWidth(1), s.BorderColor(a.pal.Stroke), s.Background(a.pal.Elevated),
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
					a.button(S("tasks.space.pickUp")).OnClick(func() {
						a.loadSpaceDirs(parent)
					})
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
			if sf.listErr != "" {
				ui.Text(S("tasks.space.pickFail")+": "+sf.listErr).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.MaxLines(3))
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
										s.Padding(Space4, Space8), s.Radius(RadiusPill), s.Background(a.pal.Elevated),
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

// tasksSpaceForm renders the create/edit form: sections for repository,
// execution, hooks and git/review, with save and cancel pinned below.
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
	if sf.autoScheduleSig == nil {
		sf.autoScheduleSig = ui.NewSignal(sf.AutoSchedule)
	}
	if sf.autoCommitSig == nil {
		sf.autoCommitSig = ui.NewSignal(sf.AutoCommit)
	}
	if sf.autoMergeSig == nil {
		sf.autoMergeSig = ui.NewSignal(sf.AutoMerge)
	}
	if sf.autoRetrySig == nil {
		sf.autoRetrySig = ui.NewSignal(sf.AutoRetry)
	}
	if sf.humanReviewSig == nil {
		sf.humanReviewSig = ui.NewSignal(sf.HumanReview)
	}
	nameSig, dirSig, branchSig := sf.nameSig, sf.dirSig, sf.branchSig
	agentSig, concSig := sf.agentSig, sf.concSig
	modelSig, argsSig := sf.modelSig, sf.argsSig
	setupSig, verifySig, cleanupSig := sf.setupSig, sf.verifySig, sf.cleanupSig
	isoSig, timeoutSig := sf.isoSig, sf.timeoutSig
	autoScheduleSig, autoCommitSig := sf.autoScheduleSig, sf.autoCommitSig
	autoMergeSig, autoRetrySig, humanReviewSig := sf.autoMergeSig, sf.autoRetrySig, sf.humanReviewSig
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
	ui.Watch(func() bool { return autoScheduleSig.Get() }, func(v, _ bool) { sf.AutoSchedule = v })
	ui.Watch(func() bool { return autoCommitSig.Get() }, func(v, _ bool) { sf.AutoCommit = v })
	ui.Watch(func() bool { return autoMergeSig.Get() }, func(v, _ bool) { sf.AutoMerge = v })
	ui.Watch(func() bool { return autoRetrySig.Get() }, func(v, _ bool) { sf.AutoRetry = v })
	ui.Watch(func() bool { return humanReviewSig.Get() }, func(v, _ bool) { sf.HumanReview = v })
	titleKey := "tasks.space.edit"
	if t.spaceEdit == "new" {
		titleKey = "tasks.space.new"
	}
	ui.Column().Style(s.Gap(Space12), s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		if a.phone() {
			// The desktop card's own header names the form and carries the
			// close button, so a second title row here would only repeat it.
			ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text(S(titleKey)).Style(
					s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text),
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
				)
				a.button(S("tasks.cancel")).OnClick(func() {
					a.closeSpaceForm()
				})
			})
		}
		ui.ScrollView().Key("tasks-space-form").TrackScroll(a.tasks.formScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
				// Repository: directory first, then name, branch inspection.
				a.spaceSection("tasks.section.repo")
				dir := a.formInput(dirSig)
				dirField := a.spaceField("tasks.space.dir", dir)
				dirRow := ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill))
				dir.Element = dir.Element.Style(s.Grow(1), s.MinWidth(0))
				dir.Element.ReparentTo(dirRow)
				dirRow.Children(func() {
					a.button(S("tasks.space.pick")).OnClick(func() {
						a.openDirPicker()
					})
				})
				dirRow.ReparentTo(dirField)
				dirField.Children(func() {
					a.spaceHint(S("tasks.space.dirHint"))
				})
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
					inspectLabel := S("tasks.space.inspect")
					if sf.inspectBusy {
						inspectLabel = S("tasks.loading")
					}
					inspect := a.button(inspectLabel).Disabled(sf.inspectBusy)
					inspect.OnClick(func() {
						a.inspectSpaceDir()
					})
					if sf.repo != nil && sf.repo.IsRepo {
						a.spaceHint(S("tasks.space.repoOk") + " · " + sf.repo.Branch)
					}
					if sf.repo != nil && !sf.repo.IsRepo {
						a.spaceHint(S("tasks.space.notRepo"))
						initBtn := a.button(S("tasks.space.init")).Disabled(sf.inspectBusy)
						initBtn.OnClick(func() {
							a.initSpaceDir()
						})
					}
					if sf.inspectErr != "" {
						ui.Text(sf.inspectErr).Style(s.FontSize(11), s.TextColor(a.pal.Danger), s.MaxLines(3))
					}
				})
				if sf.picking {
					a.tasksSpacePicker(sf)
				}
				name := a.formInput(nameSig)
				name.Placeholder(S("tasks.space.name"))
				nameField := a.spaceField("tasks.space.name", name)
				nameField.Children(func() {
					a.spaceHint(S("tasks.space.nameHint"))
				})
				// Agent assignment: "" keeps the space's own kind/model below;
				// picking a configured agent fills and locks the kind/model.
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
					pick := ui.Combobox(agentPickSig, func() []string { return a.agentOptionLabels(t) })
					pick.Label(S("tasks.space.agent")).Placeholder(S("tasks.agent.custom"))
					pick.Element = pick.Element.Style(s.Width(s.Fill))
					pickField := a.spaceField("tasks.space.agent", pick)
					pickField.Children(func() {
						a.spaceHint(S("tasks.space.agentCustomHint"))
					})
				})
				// Branch and agent share one row when there is room for two
				// columns, and stack on a narrow window or a phone.
				branchColumn := func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
						branch := ui.Combobox(branchSig, func() []string { return sf.branches })
						branch.Label(S("tasks.space.branch")).Placeholder(S("tasks.space.branch"))
						branch.Element = branch.Element.Style(s.Width(s.Fill))
						branchField := a.spaceField("tasks.space.branch", branch)
						branchField.Children(func() {
							a.spaceHint(S("tasks.space.branchHint"))
							if len(sf.branches) > 0 {
								a.spaceHint(fmt.Sprintf(S("tasks.space.branchCount"), len(sf.branches)))
							}
						})
					})
				}
				assigned, hasAssigned := a.taskAgentByID(t, sf.AgentID)
				agentColumn := func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
						if hasAssigned && assigned.Kind != "" {
							ui.Text(S("tasks.space.agent")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
							ui.Text(assigned.Kind).Style(s.FontSize(13), s.TextColor(a.pal.Text3))
							return
						}
						agent := ui.Combobox(agentSig, taskAgentChoices)
						agent.Label(S("tasks.space.agentKind")).Placeholder(S("tasks.space.agentKind"))
						agent.Element = agent.Element.Style(s.Width(s.Fill))
						agentField := a.spaceField("tasks.space.agentKind", agent)
						agentField.Children(func() {
							a.spaceHint(S("tasks.space.agentHint"))
						})
					})
				}
				if a.wideLayout && !a.phone() {
					ui.Row().Style(s.Gap(Space12), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
						branchColumn()
						agentColumn()
					})
				} else {
					ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
						branchColumn()
						agentColumn()
					})
				}
				modelColumn := func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
						if hasAssigned && assigned.Model != "" {
							ui.Text(S("tasks.space.model")).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
							ui.Text(assigned.Model).Style(s.FontSize(13), s.TextColor(a.pal.Text3))
							return
						}
						model := ui.Combobox(modelSig, func() []string { return sf.models })
						model.Label(S("tasks.space.model")).Placeholder(S("tasks.space.modelDefault"))
						model.Element = model.Element.Style(s.Width(s.Fill))
						modelField := a.spaceField("tasks.space.model", model)
						modelField.Children(func() {
							hint := S("tasks.space.modelHint")
							if sf.modelsBusy {
								hint += " " + S("tasks.loading")
							}
							a.spaceHint(hint)
						})
					})
				}
				argsColumn := func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(Space4)).Children(func() {
						args := a.formInput(argsSig)
						args.Placeholder(S("tasks.space.argsHint"))
						argsField := a.spaceField("tasks.space.args", args)
						argsField.Children(func() {
							a.spaceHint(S("tasks.space.argsHint"))
						})
					})
				}
				if a.wideLayout && !a.phone() {
					ui.Row().Style(s.Gap(Space12), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
						modelColumn()
						argsColumn()
					})
				} else {
					ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
						modelColumn()
						argsColumn()
					})
				}
				// Execution: isolation, concurrency, timeout and the run switches.
				a.spaceSection("tasks.section.run")
				ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
					iso := ui.Combobox(isoSig, func() []string {
						if noGit() {
							return []string{S("tasks.isolation.direct")}
						}
						return []string{S("tasks.isolation.direct"), S("tasks.isolation.worktree")}
					})
					iso.Label(S("tasks.space.isolation")).Placeholder(S("tasks.space.isolation"))
					iso.Element = iso.Element.Style(s.Width(s.Fill))
					isoField := a.spaceField("tasks.space.isolation", iso)
					isoField.Children(func() {
						a.spaceHint(S("tasks.space.isolationHint"))
						if noGit() {
							a.spaceHint(S("tasks.space.isolationNeedsGit"))
						}
					})
				})
				concWrap := ui.Column().Style(s.Width(160))
				if a.phone() {
					concWrap = concWrap.Style(s.Width(s.Fill))
				}
				concWrap.Children(func() {
					conc := a.formInput(concSig)
					concField := a.spaceField("tasks.space.concurrency", conc)
					concField.Children(func() {
						a.spaceHint(S("tasks.space.concHint"))
					})
				})
				timeoutWrap := ui.Column().Style(s.Width(160))
				if a.phone() {
					timeoutWrap = timeoutWrap.Style(s.Width(s.Fill))
				}
				timeoutWrap.Children(func() {
					timeout := a.formInput(timeoutSig)
					timeout.Placeholder(S("tasks.space.timeoutOff"))
					a.spaceField("tasks.space.timeout", timeout)
				})
				ui.Row().Style(s.Gap(Space16), s.Wrap(true), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Checkbox(autoScheduleSig, S("tasks.space.autoSchedule")).Style(s.FontSize(12))
					ui.Checkbox(autoCommitSig, S("tasks.space.autoCommit")).Style(s.FontSize(12))
					ui.Checkbox(autoRetrySig, S("tasks.space.autoRetry")).Style(s.FontSize(12))
				})
				// Hooks: the shell commands around a run, as multi-line
				// editors so a longer command line is readable.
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
				// Git / Review: what happens to a finished run's branch and
				// whether a person accepts the result.
				a.spaceSection("tasks.section.git")
				ui.Row().Style(s.Gap(Space16), s.Wrap(true), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Checkbox(humanReviewSig, S("tasks.space.humanReview")).Style(s.FontSize(12))
					ui.Checkbox(autoMergeSig, S("tasks.space.autoMerge")).Style(s.FontSize(12))
				})
			})
		})
		if sf.err != "" {
			ui.Text(sf.err).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
		}
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			save := a.primaryButton(S("tasks.spaces.save")).Disabled(sf.busy)
			save.OnClick(func() {
				a.saveSpace()
			})
			a.button(S("tasks.cancel")).Disabled(sf.busy).OnClick(func() {
				a.closeSpaceForm()
			})
		})
	})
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
// liquid glass, for the same reason: the sidebar list runs under it.
func (a *App) sidebarTasks() {
	ui.DynamicOn(func() bool {
		a.rev.Get()
		return a.screen.Peek() == ScreenTasks
	}, func(active bool) {
		surface := ui.Box().Style(s.Height(a.actionSize()), s.Radius(RadiusPill)).Material(a.pal.glassSurface(.62, .58))
		surface = a.pal.Elevation(surface)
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
			if active {
				attrs = append(attrs, s.Background(a.pal.Elevated))
			}
			trigger = ui.ButtonBase().Style(attrs...).Label(S("tasks.title")).Tooltip(S("tasks.title"))
			trigger.FocusRing(true)
			trigger.Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					ui.Icon(icon("tasks")).Style(s.Width(Space16), s.Height(Space16))
					ui.Text(S("tasks.title")).Style(s.FontSize(FontLabel), s.SingleLine(true))
				})
			})
			trigger.OnClick(func() {
				a.openTasks()
			})
		})
	})
}
