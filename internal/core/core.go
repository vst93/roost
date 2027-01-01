// Package core holds roost's domain model: what a session is, what an event
// is, which capabilities a connection has, and how a status maps to a bucket
// in the sidebar.
//
// It depends on nothing: no UI toolkit, no network, no filesystem. That keeps
// the rules unit-testable without a window or a running agent, and lets the
// desktop app, the hub and the phone clients share them.
package core

import (
	"strings"
	"time"
)

// Status is what an agent is doing, as the sidebar needs it. The words come
// from the runtimes' own vocabulary (idle / working / blocked / unknown), with
// done meaning "finished and looked at" rather than "the task is complete":
// only the agent knows the latter, so roost never invents it.
type Status string

const (
	// StatusWorking is a turn in progress.
	StatusWorking Status = "working"
	// StatusBackground is a conversation whose turn has ended while work that
	// turn started is still running: a background process
	// (terminal(background=true)) or a subagent delegation. The runtime's
	// session snapshot reports the turn as idle the moment it writes its
	// reply, so only the runtime's own live-work roster can say this. It stays
	// in the running section, because something is still running.
	StatusBackground Status = "background"
	// StatusBlocked is the agent waiting on the person: an approval, a
	// clarification, a sudo password. This is the state the sidebar sorts
	// first.
	StatusBlocked Status = "blocked"
	// StatusDone is a finished turn the person has already seen.
	StatusDone Status = "done"
	// StatusIdle is connected and quiet.
	StatusIdle Status = "idle"
	// StatusUnknown is anything a runtime could not say. Never guessed.
	StatusUnknown Status = "unknown"
)

// Bucket is the sidebar section a session belongs to.
type Bucket int

const (
	// BucketNeedsYou is what is waiting on a person. Sorted first, always.
	BucketNeedsYou Bucket = iota
	// BucketWorking is a turn in progress.
	BucketWorking
	// BucketDone is everything else that is quiet.
	BucketDone
)

// Title is the section heading's message key.
func (b Bucket) Title() string {
	switch b {
	case BucketNeedsYou:
		return "bucket.needsYou"
	case BucketWorking:
		return "bucket.working"
	default:
		return "bucket.done"
	}
}

// BucketOf maps a status to the section it shows in. done, idle and unknown
// all sit in the quiet section: a session we cannot read the state of must not
// push itself in front of one that needs a person. Background work is running
// work: a conversation whose turn ended while its process or subagent still
// runs belongs beside a running turn, not with the finished ones.
func BucketOf(s Status) Bucket {
	switch s {
	case StatusBlocked:
		return BucketNeedsYou
	case StatusWorking, StatusBackground:
		return BucketWorking
	default:
		return BucketDone
	}
}

// SourceID names one configured connection. Two connections may serve the same
// session id; everything the person typed or read is kept per source, so the
// same id from two sources never shares a draft, a queue or a scroll position.
type SourceID string

// SourceKind is how a connection reaches its runtime.
type SourceKind string

const (
	// KindHermes is a `hermes serve` instance, local or remote: REST plus the
	// JSON-RPC WebSocket. The default, and the only kind that can do the whole
	// human-in-the-loop set.
	KindHermes SourceKind = "hermes"
	// KindHerdrTUI is an already-running herdr TUI, over its Unix socket.
	KindHerdrTUI SourceKind = "herdr-tui"
	// KindHerdrCore is an `hc serve` OpenRPC runtime.
	KindHerdrCore SourceKind = "herdr-core"
	// KindCodex is a read-only view of Codex rollouts.
	KindCodex SourceKind = "codex"
	// KindClaude is a read-only view of Claude Code transcripts.
	KindClaude SourceKind = "claude"
	KindPi     SourceKind = "pi"
	// KindDSH is a read-only view of DeepSeek Harness (dsh) session logs.
	KindDSH SourceKind = "dsh"
	// KindHistory is a host's saved conversations gathered across the agent
	// tools it has used. Remote hosts expose it as one read-only source per
	// connection so the History module can read one host at a time.
	KindHistory SourceKind = "history"
	KindACP     SourceKind = "acp"
)

// ReadOnly reports whether a kind can only be read. A read-only source never
// shows a composer, a Stop button or a New session entry: the UI is shaped by
// what the connection can actually do, not by what roost wishes it could.
func (k SourceKind) ReadOnly() bool {
	return k == KindCodex || k == KindClaude || k == KindPi || k == KindDSH || k == KindHistory
}

// Cap is a set of things a connection can do. The zero value can do nothing.
// The UI asks these before it draws an entry, so a missing capability removes
// the control instead of failing after a click.
type Cap uint32

const (
	CapList Cap = 1 << iota
	CapRead
	CapWatch
	CapSend
	CapInterrupt
	CapApprove
	CapClarify
	CapSearch
	CapNew
	CapResume
	CapTerminal
	CapKeys
	CapExpand
	// CapAttachments means the connection can take files and images with a
	// prompt. CapCommands and CapModelSwitch mark a runtime with a machine
	// readable slash catalog and a live model switch.
	CapAttachments
	CapCommands
	CapModelSwitch
)

// Has reports whether every bit of want is present.
func (c Cap) Has(want Cap) bool { return c&want == want }

// Any reports whether any bit of want is present.
func (c Cap) Any(want Cap) bool { return c&want != 0 }

// Names lists the capabilities set, for diagnostics and the settings screen.
func (c Cap) Names() []string {
	all := []struct {
		bit  Cap
		name string
	}{
		{CapList, "list"}, {CapRead, "read"}, {CapWatch, "watch"},
		{CapSend, "send"}, {CapInterrupt, "interrupt"},
		{CapApprove, "approve"}, {CapClarify, "clarify"},
		{CapSearch, "search"}, {CapNew, "new"}, {CapResume, "resume"},
		{CapTerminal, "terminal"}, {CapKeys, "keys"}, {CapExpand, "expand"},
		{CapAttachments, "attachments"}, {CapCommands, "commands"}, {CapModelSwitch, "modelSwitch"},
	}
	out := make([]string, 0, len(all))
	for _, a := range all {
		if c&a.bit != 0 {
			out = append(out, a.name)
		}
	}
	return out
}

// Source is one configured connection, as the settings screen keeps it.
type Source struct {
	ID SourceID `json:"id"`
	// ConnectionID groups the per-kind sources of one connection. Empty means
	// a legacy single-type source whose connection ID is ID.
	ConnectionID string     `json:"connection,omitempty"`
	Kind         SourceKind `json:"kind"`
	// Name is what the person called it ("Laptop", "hermes local").
	Name string `json:"name"`
	// Addr is the base URL of a remote runtime, or the socket path of a local
	// one. Empty means the runtime's default location.
	Addr string `json:"addr,omitempty"`
	// Remote is true when Addr is not this machine. It decides which auth
	// channel is used and what the UI says about the connection.
	Remote bool `json:"remote,omitempty"`
	// ViaHub names a hub this source is reached through, empty for a direct
	// connection.
	ViaHub string `json:"viaHub,omitempty"`
	// Transport selects remote transport: "", "direct", "ssh", "relay-http", "relay-sock".
	Transport string `json:"transport,omitempty"`
	// RelayTarget names the target source on a Roost Relay server. Empty uses
	// the legacy single-target name of the source kind.
	RelayTarget string `json:"relayTarget,omitempty"`
	// SSHHost / SSHUser / SSHPort / SSHRemoteAddr configure an SSH tunnel for remote sources.
	SSHHost       string `json:"sshHost,omitempty"`
	SSHUser       string `json:"sshUser,omitempty"`
	SSHPort       int    `json:"sshPort,omitempty"`
	SSHRemoteAddr string `json:"sshRemoteAddr,omitempty"`
	// SSHAuth is how the SSH client authenticates: "agent" (the SSH agent
	// and the keys in ~/.ssh), "key" (SSHKeyPath, with an optional passphrase
	// in the keychain) or "password" (a password in the keychain). Empty
	// keeps the agent behaviour existing sources rely on.
	SSHAuth string `json:"sshAuth,omitempty"`
	// SSHKeyPath is the private key file for SSHAuth "key".
	SSHKeyPath string `json:"sshKeyPath,omitempty"`
	// SSHKeyStored marks a key that was imported into roost's own encrypted
	// storage instead of referenced by path, so a phone sandbox (whose file
	// picker only grants a temporary copy) keeps working across restarts.
	SSHKeyStored bool `json:"sshKeyStored,omitempty"`
	// SSHKeyName is the original file name of an imported key, shown to the
	// person; the key material itself never lives in settings.json.
	SSHKeyName string `json:"sshKeyName,omitempty"`
	// HermesAuth is how a Hermes source authenticates: "token" or "account".
	// Empty keeps the legacy rule (a stored token wins over user and pass).
	HermesAuth string `json:"hermesAuth,omitempty"`
}

// Session is one conversation, as a list row shows it.
type Session struct {
	ID     string   `json:"id"`
	Source SourceID `json:"source"`
	Title  string   `json:"title"`
	Status Status   `json:"status"`
	Cwd    string   `json:"cwd,omitempty"`
	// GitBranch is the checked-out branch of the repository the conversation runs
	// in, when the runtime reports one. It is the fact that tells two checkouts of
	// the same project apart, and the one that decides where a commit lands.
	GitBranch string `json:"gitBranch,omitempty"`
	Model     string `json:"model,omitempty"`
	Provider  string `json:"provider,omitempty"`
	// Agent is the runtime's own word for the agent ("claude", "codex", "pi").
	Agent string `json:"agent,omitempty"`
	// AgentSession is the runtime-validated session reference used to associate
	// a pane with its transcript and, where supported, resume it after restart.
	AgentSession *SessionRef `json:"agentSession,omitempty"`
	// ThinkingEffort is the reasoning depth in the window's own vocabulary
	// (off … max), normalised by ParseReasoning from whatever the runtime
	// called it. Empty means the runtime did not say.
	ThinkingEffort string `json:"thinkingEffort,omitempty"`
	// ThinkingRaw is the runtime's own spelling of the same reading, kept so
	// the detail panel can show what the agent actually reports.
	ThinkingRaw string `json:"thinkingRaw,omitempty"`
	// ContextUsage is the runtime’s latest reported context occupancy.
	ContextUsage *ContextUsage `json:"contextUsage,omitempty"`
	// TokenUsage is the runtime’s cumulative token accounting for the whole
	// session, when it reports one. Runtimes that only record per-response
	// usage leave this nil and the window sums the transcript instead.
	TokenUsage *TokenUsage `json:"tokenUsage,omitempty"`
	// Commands are the slash command names advertised by the runtime.
	Commands []string `json:"commands,omitempty"`
	// CommandDetails carries the descriptions and argument hints a runtime
	// advertises. Commands stays for older clients and for the simple name list.
	CommandDetails []Command `json:"commandDetails,omitempty"`
	// Runtime distinguishes the two herdr runtimes ("tui" / "core"), empty for
	// a family that has only one.
	Runtime string `json:"runtime,omitempty"`
	// herdr exposes pane identity separately from workspace and tab labels.
	Workspace      string `json:"workspace,omitempty"`
	WorkspaceLabel string `json:"workspaceLabel,omitempty"`
	// WorkspaceTokens are the display-only metadata values the runtime reports
	// for this session's workspace, keyed by name. roost's task scheduler marks
	// task workspaces with WorkspaceTokenTask, so the herdr inventory can tell
	// a task's agent apart from a person's own workspace.
	WorkspaceTokens map[string]string `json:"workspaceTokens,omitempty"`
	WorkspaceOrder  int               `json:"workspaceOrder,omitempty"`
	Tab             string            `json:"tab,omitempty"`
	TabLabel        string            `json:"tabLabel,omitempty"`
	// PaneLabel is the pane's own label: the name a person gave this split, when
	// they gave one. It is what herdr's `pane` sidebar token shows.
	PaneLabel string `json:"paneLabel,omitempty"`
	// TerminalTitle is the title the program in the pane set, and
	// TerminalTitleStripped is the same title with herdr's own decorations taken
	// off. Both are what herdr's terminal_title tokens show.
	TerminalTitle         string `json:"terminalTitle,omitempty"`
	TerminalTitleStripped string `json:"terminalTitleStripped,omitempty"`
	// Tokens are the metadata values the runtime reports for this pane, keyed by
	// name. They are what herdr's custom `$name` sidebar tokens resolve to.
	Tokens     map[string]string `json:"tokens,omitempty"`
	TabOrder   int               `json:"tabOrder,omitempty"`
	PaneOrder  int               `json:"paneOrder,omitempty"`
	TerminalID string            `json:"terminalId,omitempty"`
	// TerminalOnly marks a runtime pane without a structured conversation.
	TerminalOnly bool `json:"terminalOnly,omitempty"`
	// Updated is the last activity, for the relative time in the row.
	Updated time.Time `json:"updated"`
	// Messages is how many turns the transcript holds, when known.
	Messages int `json:"messages,omitempty"`
	// Pending is how many requests are waiting on a person in this session.
	Pending int `json:"pending,omitempty"`
	// Unread is true when something arrived that the person has not seen.
	Unread bool `json:"unread,omitempty"`
	// Writable is true when this session can take a reply on its source.
	Writable bool   `json:"writable,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
	ParentID string `json:"parentId,omitempty"`
	// UnsentPrompt returns the first message if the runtime created the session
	// but the prompt could not be written to the connection.
	UnsentPrompt string `json:"-"`
	// Origin is the runtime's own word for what started this session. Hermes
	// reports a `source` per session — "gui" for a conversation a person
	// started, "cron" for a scheduled job's run, and a few more for webhooks,
	// pushes, kanban, tools, one-shots, ACP and subagents. It is empty when the
	// runtime does not say, which is why callers must treat empty as unknown
	// rather than as "regular".
	Origin string `json:"origin,omitempty"`
	// Background is the work the runtime reports still running for this
	// conversation outside its turn: background processes and live subagents.
	// Nil means the runtime did not say (or said there is none); the sidebar
	// uses the count to say how much is running, never as a guess.
	Background *BackgroundWork `json:"background,omitempty"`
}

// Origin values Hermes reports for a session's `source`. They are listed here
// because the sidebar decides what counts as a conversation a person started
// from them; a value this build does not know is left alone rather than
// guessed at.
const (
	OriginGUI     = "gui"
	OriginCron    = "cron"
	OriginWebhook = "webhook"
	OriginPush    = "push"
	OriginKanban  = "kanban"
	OriginTool    = "tool"
	// OriginOneShot is a finite one-shot run. Hermes stores this label as
	// "oneshot"; "one-shot" was never a value it writes, so the spelling is
	// the runtime's own.
	OriginOneShot  = "oneshot"
	OriginACP      = "acp"
	OriginSubagent = "subagent"
)

// AutomatedOrigins are the labels Hermes stores for sessions no person began: a
// schedule, a webhook, a push, a kanban worker, a tool integration, a one-shot
// run, a subagent. A listing that wants the conversations someone is waiting on
// asks the service to leave these out, rather than fetching them and dropping
// them afterwards — which is what made a page of 100 automated runs look like a
// page of 3 conversations with a count of 100.
var AutomatedOrigins = []string{
	OriginCron, OriginWebhook, OriginPush, OriginKanban,
	OriginTool, OriginOneShot, OriginSubagent,
}

// StartedByPerson reports whether this session is a conversation a person
// began, as opposed to one a schedule or another system started.
//
// An unknown origin counts as a person's conversation: hiding a session because
// this build did not recognise the runtime's word for it would make sessions
// disappear from the sidebar with no way to explain it.
func (s Session) StartedByPerson() bool {
	switch s.Origin {
	case OriginCron, OriginWebhook, OriginPush, OriginKanban, OriginTool, OriginOneShot, OriginSubagent:
		return false
	}
	return true
}

// Task workspace markers. roost's task scheduler labels the herdr workspace it
// creates and reports WorkspaceTokenTask through herdr's own workspace metadata
// API, so filtering task sessions is based on the runtime's metadata rather
// than a local guess. The label prefix stays as the fallback for workspaces
// created before the metadata report existed or whose report was lost.
const (
	// WorkspaceTokenTask marks a herdr workspace created for a roost task; its
	// value is the task id.
	WorkspaceTokenTask = "roost_task"
	// TaskWorkspaceLabelPrefix is the prefix of a task workspace's label.
	TaskWorkspaceLabelPrefix = "roost task "
)

// IsTaskWorkspace reports whether this session lives in a herdr workspace
// created for a roost task rather than a workspace a person made.
func (s Session) IsTaskWorkspace() bool {
	if s.WorkspaceTokens[WorkspaceTokenTask] != "" {
		return true
	}
	return strings.HasPrefix(s.WorkspaceLabel, TaskWorkspaceLabelPrefix)
}

// SessionRef is a runtime-owned session reference. The runtime decides which
// kind and value are valid; roost only carries the validated projection.
type SessionRef struct {
	Source string `json:"source"`
	Agent  string `json:"agent"`
	Kind   string `json:"kind"`
	Value  string `json:"value"`
}

// Key identifies a session across sources.
func (s Session) Key() SessionKey { return SessionKey{Source: s.Source, ID: s.ID} }

// SessionKey is a session id together with the source it came from.
type SessionKey struct {
	Source SourceID
	ID     string
}

// Role is who wrote an event.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
	RoleSystem    Role = "system"
)

// EventKind is what an event is, which decides how the transcript draws it.
type EventKind string

const (
	// EventMessage is a chat message.
	EventMessage EventKind = "message"
	// EventTool is a tool call: one folded line, expanded on a click.
	EventTool EventKind = "tool"
	// EventThinking is the model's reasoning, folded by default.
	EventThinking EventKind = "thinking"
	// EventError is a failure the person must see, never folded away.
	EventError EventKind = "error"
	// EventNotice is a system line (a resume, a model switch).
	EventNotice EventKind = "notice"
	// EventScreen is a terminal screen capture, not a conversation: a pane the
	// runtime cannot read a session file for. It is its own kind so the window
	// never draws box-drawn status bars as prose in the middle of a chat.
	EventScreen EventKind = "screen"
)

// Event is one line of a transcript.
type Event struct {
	// ID is stable within a session, so the view can keep a row's identity
	// across reloads and keep its scroll position.
	ID   string    `json:"id"`
	Kind EventKind `json:"kind"`
	Role Role      `json:"role"`
	// Text is Markdown for messages, the body for tool results, and the
	// message for errors.
	Text string `json:"text"`
	// Title is the one-line summary of a tool call ("Read main.go").
	Title string `json:"title,omitempty"`
	// Tool is the tool's name, for the monospace label.
	Tool       string `json:"tool,omitempty"`
	ToolCallID string `json:"-"`
	Output     string `json:"output,omitempty"`
	ToolStatus string `json:"toolStatus,omitempty"`
	ChildID    string `json:"childId,omitempty"`
	Questions  []AskQ `json:"questions,omitempty"`
	// Truncated is true when Text was cut by the runtime and Expand can fetch
	// the rest.
	Truncated bool `json:"truncated,omitempty"`
	// Streaming is true while the text is still arriving.
	Streaming bool      `json:"streaming,omitempty"`
	At        time.Time `json:"at"`
	// Tokens is the usage of the turn this event ends, when known.
	Tokens *Tokens `json:"tokens,omitempty"`
	// Model is the model used for this response, when recorded.
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	// Reasoning is the thinking depth this response was produced with, when the
	// runtime recorded one. It is how a history file that only stores a level
	// per message still feeds the composer's metadata line.
	Reasoning Reasoning `json:"reasoning,omitempty"`
	// Speaker names who wrote the message when the runtime has more than one
	// voice in the same conversation — a group chat, where several agent
	// profiles answer in one log. Empty for the ordinary case of one agent.
	Speaker string `json:"speaker,omitempty"`
	// Attachments are the files and images sent with or shown on this event.
	Attachments []Attachment `json:"attachments,omitempty"`
}

// AttachmentKind is what an attachment is, as the composer and transcript draw it.
type AttachmentKind string

const (
	AttachmentImage AttachmentKind = "image"
	AttachmentFile  AttachmentKind = "file"
)

// Attachment is one file or image sent with a prompt. Path is a local file
// when one exists; URL is a data: or remote URL when a runtime stores the
// bytes that way; Data carries bytes that have not been written to disk yet
// and is never serialized into a transcript. ID is stable for a row's identity.
type Attachment struct {
	ID     string         `json:"id,omitempty"`
	Kind   AttachmentKind `json:"kind"`
	Name   string         `json:"name"`
	MIME   string         `json:"mime,omitempty"`
	Size   int64          `json:"size,omitempty"`
	Path   string         `json:"path,omitempty"`
	URL    string         `json:"url,omitempty"`
	Width  int            `json:"width,omitempty"`
	Height int            `json:"height,omitempty"`
	Data   []byte         `json:"-"`
}

// IsImage reports whether the attachment is shown as a picture.
func (a Attachment) IsImage() bool {
	return a.Kind == AttachmentImage || strings.HasPrefix(strings.ToLower(a.MIME), "image/")
}

// Key identifies an attachment across a row rebuild and for image decoding.
func (a Attachment) Key() string {
	if a.ID != "" {
		return a.ID
	}
	if a.Path != "" {
		return "path:" + a.Path
	}
	if a.URL != "" {
		return "url:" + a.URL
	}
	return a.Name + ":" + fmtInt(a.Size)
}

func fmtInt(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [24]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// Command is one slash command a runtime or agent advertises. Name has no
// leading slash. Aliases are other names a person may type for it.
type Command struct {
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	ArgumentHint string   `json:"argumentHint,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	Aliases      []string `json:"aliases,omitempty"`
	// Mode says what choosing the command does. Empty behaves as Compose.
	Mode string `json:"mode,omitempty"`
	// Origin says whose command this is: the window's (host) or the agent's.
	Origin string `json:"origin,omitempty"`
}

// Command modes separate what choosing a row does. They are the window's
// normalized interaction model: a person reads the mode badge on the row and
// knows whether the command fills the composer, opens a window picker, or
// hands the terminal to the agent.
const (
	// CommandModeCompose inserts "/name " into the composer for the person to
	// finish or send. It is the default for an agent command.
	CommandModeCompose = "compose"
	// CommandModePicker opens a window-owned panel: the model and reasoning
	// picker.
	CommandModePicker = "picker"
	// CommandModeTerminal sends the command to the agent's own TUI and shows
	// the terminal, because the screen it opens cannot be drawn in chat.
	CommandModeTerminal = "terminal"
	// CommandModeRun executes the command through the runtime's own command
	// entry point and stays in the window. Hermes runs its catalog this way.
	CommandModeRun = "run"
)

// Command origins group the slash menu: window-owned commands first, then the
// agent's own catalog, then skills when a runtime reports them as a command.
const (
	CommandOriginHost  = "host"
	CommandOriginAgent = "agent"
	CommandOriginSkill = "skill"
)

// ModelOption is one model a runtime offers for a session. ID is the switch
// token passed to SetModel; Name and Provider are its display labels.
// ModelID and ProviderID are the runtime's own identifiers the session reports
// for the route after switching, when they differ from ID or Provider.
type ModelOption struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Provider    string `json:"provider,omitempty"`
	Description string `json:"description,omitempty"`
	Current     bool   `json:"current,omitempty"`
	ModelID     string `json:"modelId,omitempty"`
	ProviderID  string `json:"providerId,omitempty"`
}

// EffortOption is one reasoning depth a runtime offers for a session. ID is
// what the runtime accepts when switching; Level is the normalised depth the
// window compares across agents.
type EffortOption struct {
	ID      string `json:"id"`
	Level   string `json:"level,omitempty"`
	Name    string `json:"name,omitempty"`
	Current bool   `json:"current,omitempty"`
}

// ContextUsage counts tokens in the model's context window at a reported instant.
// Used is -1 when the runtime reported the window but not its occupancy; a
// window alone is still worth showing before the first turn or on a gateway
// that never reports tokens.
type ContextUsage struct {
	Used int64 `json:"used"`
	Size int64 `json:"size"`
}

// TokenUsage is a session's cumulative token accounting, split into the buckets
// providers bill. Input excludes cache reads and writes; Output includes
// Reasoning (the thinking portion of the output), so Total counts every token
// once: Input + Output + CacheRead + CacheWrite. CostUSD carries the amount an
// agent or provider reported; CostEstimated marks amounts derived from the
// agent's configured model price rather than reported directly.
type TokenUsage struct {
	Input         int64   `json:"input,omitempty"`
	Output        int64   `json:"output,omitempty"`
	CacheRead     int64   `json:"cacheRead,omitempty"`
	CacheWrite    int64   `json:"cacheWrite,omitempty"`
	Reasoning     int64   `json:"reasoning,omitempty"`
	CostUSD       float64 `json:"costUsd,omitempty"`
	CostEstimated bool    `json:"costEstimated,omitempty"`
	// CostKnown reports that at least one response or agent run reported a
	// price (or a price was configured by the agent tool for its model).
	// CostComplete reports that every counted response had a price; false
	// beside CostKnown means the total is partial.
	CostKnown    bool `json:"costKnown,omitempty"`
	CostComplete bool `json:"costComplete,omitempty"`
}

// Total is every token moved through the model, each counted once.
func (u TokenUsage) Total() int64 {
	return u.Input + u.Output + u.CacheRead + u.CacheWrite
}

// Empty reports whether the runtime reported no token movement at all.
func (u TokenUsage) Empty() bool { return u.Total() <= 0 }

// HasUsage reports whether any usage fact, tokens or cost, is present.
func (u TokenUsage) HasUsage() bool { return !u.Empty() || u.CostKnown || u.CostUSD > 0 }

// SessionUsage is optional live model, reasoning depth and context information
// from the runtime. Every field is "what the runtime last said", so a reader
// that has a fresher report wins field by field rather than as a whole.
type SessionUsage struct {
	Model    string        `json:"model,omitempty"`
	Provider string        `json:"provider,omitempty"`
	Context  *ContextUsage `json:"context,omitempty"`
	// TokenUsage is the runtime’s cumulative session counters, when reported
	// beside the context window.
	TokenUsage *TokenUsage `json:"tokenUsage,omitempty"`
	// Reasoning is the thinking depth, normalised; Raw keeps the runtime's word.
	Reasoning   Reasoning `json:"reasoning,omitempty"`
	Agent       string    `json:"agent,omitempty"`
	Cwd         string    `json:"cwd,omitempty"`
	ServiceTier string    `json:"serviceTier,omitempty"`
}

// Tokens is a turn's token accounting, shown as small metadata. In and Out are
// the totals the turn row shows; the bucket fields preserve the provider's
// breakdown for summing a session's consumption (In includes cache reads and
// writes when known, Out includes reasoning). CostUSD is the amount the agent
// or provider reported for this turn, when it did.
type Tokens struct {
	In            int     `json:"in,omitempty"`
	Out           int     `json:"out,omitempty"`
	CacheRead     int     `json:"cacheRead,omitempty"`
	CacheWrite    int     `json:"cacheWrite,omitempty"`
	Reasoning     int     `json:"reasoning,omitempty"`
	CostUSD       float64 `json:"costUsd,omitempty"`
	CostEstimated bool    `json:"costEstimated,omitempty"`
}

// Usage converts a turn's accounting into cumulative buckets without counting
// cache tokens twice.
func (t Tokens) Usage() TokenUsage {
	cacheRead, cacheWrite := int64(t.CacheRead), int64(t.CacheWrite)
	input := int64(t.In) - cacheRead - cacheWrite
	if input < 0 {
		input = 0
	}
	output := int64(t.Out)
	reasoning := int64(t.Reasoning)
	if reasoning > output {
		reasoning = output
	}
	u := TokenUsage{
		Input: input, Output: output, CacheRead: cacheRead, CacheWrite: cacheWrite, Reasoning: reasoning,
		CostUSD: t.CostUSD, CostEstimated: t.CostEstimated,
	}
	if t.CostUSD > 0 {
		u.CostKnown, u.CostComplete = true, true
	}
	return u
}

// AggregateTokenUsage sums the turn accounting carried by a transcript. Events
// that share an id are one response split across blocks, so they count once.
func AggregateTokenUsage(events []Event, preview *Event) (TokenUsage, bool) {
	var total TokenUsage
	seen := map[string]bool{}
	counted, priced := 0, 0
	estimated := false
	add := func(e Event) {
		if e.Streaming || e.Tokens == nil || (e.Tokens.In == 0 && e.Tokens.Out == 0 && e.Tokens.CostUSD <= 0) {
			return
		}
		if e.ID != "" {
			if seen[e.ID] {
				return
			}
			seen[e.ID] = true
		}
		u := e.Tokens.Usage()
		total.Input += u.Input
		total.Output += u.Output
		total.CacheRead += u.CacheRead
		total.CacheWrite += u.CacheWrite
		total.Reasoning += u.Reasoning
		total.CostUSD += u.CostUSD
		counted++
		if u.CostKnown {
			priced++
			if u.CostEstimated {
				estimated = true
			}
		}
	}
	for _, e := range events {
		add(e)
	}
	if preview != nil {
		add(*preview)
	}
	if counted > 0 && priced > 0 {
		total.CostKnown = true
		total.CostEstimated = estimated
		total.CostComplete = priced == counted
	}
	return total, total.HasUsage()
}

// AskKind is what a pending request wants from the person.
type AskKind string

const (
	// AskApproval is a yes/no or a choice among the runtime's options.
	AskApproval AskKind = "approval"
	// AskClarify is one or more free-text questions.
	AskClarify AskKind = "clarify"
	// AskSecret is a single string the runtime needs (a sudo password).
	AskSecret AskKind = "secret"
)

// Ask is a request the agent is blocked on.
type Ask struct {
	ID      string   `json:"id"`
	Source  SourceID `json:"source"`
	Session string   `json:"session"`
	Kind    AskKind  `json:"kind"`
	Title   string   `json:"title"`
	Body    string   `json:"body,omitempty"`
	// Question is a clarify's question, when the runtime models the whole
	// request as one prompt rather than a list of questions.
	Question   string   `json:"question,omitempty"`
	Options    []AskOpt `json:"options,omitempty"`
	Questions  []AskQ   `json:"questions,omitempty"`
	Review     bool     `json:"review,omitempty"`
	CanDismiss bool     `json:"canDismiss,omitempty"`
	// Secret marks an answer that must not be echoed back into the log.
	Secret bool      `json:"secret,omitempty"`
	At     time.Time `json:"at"`
}

// AskOpt is one choice of an approval.
type AskOpt struct {
	// Value is what the runtime expects back ("once", "session", "deny").
	Value string `json:"value"`
	// Label is what the person reads.
	Label string `json:"label"`
	// Danger marks a choice that grants more than this one time.
	Danger bool `json:"danger,omitempty"`
}

// AskQ is one question of a clarification.
type AskQ struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	// Options makes it a choice rather than a free-form answer.
	Options []string `json:"options,omitempty"`
	// Multi is true when several options may be chosen at once.
	Multi        bool     `json:"multi,omitempty"`
	OptionLabels []string `json:"optionLabels,omitempty"`
	Hint         string   `json:"hint,omitempty"`
	ValueType    string   `json:"valueType,omitempty"`
	Optional     bool     `json:"optional,omitempty"`
	Default      string   `json:"default,omitempty"`
	MinItems     *int     `json:"minItems,omitempty"`
	MaxItems     *int     `json:"maxItems,omitempty"`
	MinLength    *int     `json:"minLength,omitempty"`
	MaxLength    *int     `json:"maxLength,omitempty"`
	Minimum      *float64 `json:"minimum,omitempty"`
	Maximum      *float64 `json:"maximum,omitempty"`
	Format       string   `json:"format,omitempty"`
}

// Key identifies an ask across sources.
func (a Ask) Key() AskKey { return AskKey{Source: a.Source, ID: a.ID} }

// AskKey is an ask id together with its source.
type AskKey struct {
	Source SourceID
	ID     string
}

// Notice is a change a source pushed: a session's status moved, an event
// arrived, a request appeared or went away.
type Notice struct {
	Source  SourceID `json:"source"`
	Session string   `json:"session,omitempty"`
	// Status is the new status, empty when unchanged.
	Status Status `json:"status,omitempty"`
	// Event is a new transcript event, when the notice carries one.
	Event       *Event   `json:"event,omitempty"`
	SessionInfo *Session `json:"sessionInfo,omitempty"`
	// AgentSession updates only the pane's current session reference, so a
	// /new or /clear reported behind a status change is visible before the next
	// full list. A pointer to the zero value clears it.
	AgentSession      *SessionRef   `json:"agentSession,omitempty"`
	Usage             *SessionUsage `json:"usage,omitempty"`
	TranscriptChanged bool          `json:"transcriptChanged,omitempty"`
	// Ask is a new pending request, when the notice carries one.
	Ask *Ask `json:"ask,omitempty"`
	// AskDone is the id of a request that was answered or withdrawn.
	AskDone string `json:"askDone,omitempty"`
	// Removed is true when the session is gone from the source.
	Removed bool `json:"removed,omitempty"`
	// Message is a runtime status message, such as an OSC 7501 blocking reason.
	// It is kept separate from transcript events so status text is not displayed
	// as if the agent had sent a chat message.
	Message string `json:"message,omitempty"`
	// Err is a transport failure the person must see, verbatim.
	Err string `json:"err,omitempty"`
	// Unchanged is true on a source-level notice from an automatic re-list
	// that found exactly the same sessions. The window does not need to reload
	// the open transcript for a poll that confirmed nothing changed.
	Unchanged bool `json:"unchanged,omitempty"`
	// RoomsChanged is true when the runtime says a group chat changed. The
	// notice carries no payload on purpose: what changed is a room's state and
	// log, and both are re-read rather than patched, so a missed or reordered
	// event cannot leave the sidebar describing a room that no longer exists.
	RoomsChanged bool `json:"roomsChanged,omitempty"`
	// Background is the runtime's own count of work still running for a
	// conversation whose turn has ended (background processes and live
	// subagents), when the runtime can report it. Non-nil means the count is
	// authoritative, including zero: the roster answered and nothing is left.
	Background *BackgroundWork `json:"background,omitempty"`
}

// BackgroundWork is what a conversation still has running after its turn
// ended, as the runtime's live-work roster counts it. Hermes reports this per
// stored session id through `subagent.roster`; a runtime without that read
// leaves it nil everywhere, so nothing is guessed.
type BackgroundWork struct {
	// Processes is running agent-owned background processes (a terminal call
	// with background=true).
	Processes int `json:"processes,omitempty"`
	// Subagents is live delegated children.
	Subagents int `json:"subagents,omitempty"`
}

// Running reports whether work is in progress for the session, whether the
// turn itself (working) or something the turn left running (background). The
// composer, the queue and the sidebar mark all mean this by "busy".
func (s Status) Running() bool { return s == StatusWorking || s == StatusBackground }

// Empty reports that nothing is running outside the turn.
func (w BackgroundWork) Empty() bool { return w.Processes <= 0 && w.Subagents <= 0 }

// WithBackground folds the live work a conversation still has after its turn
// into its status word. A waiting approval and a running turn both outrank
// background work: each is louder, and neither is in the quiet section anyway.
// A quiet turn with work still alive reads as background, not as stopped.
func (s Status) WithBackground(w BackgroundWork) Status {
	if w.Empty() {
		return s
	}
	switch s {
	case StatusBlocked, StatusWorking:
		return s
	}
	return StatusBackground
}

// Count is how many background items are running in total.
func (w BackgroundWork) Count() int { return w.Processes + w.Subagents }

// SendRequest is what the composer asks a source to do.
type SendRequest struct {
	Session string
	Text    string
	// Attachments are files and images to send with the prompt. Adapters that
	// cannot carry them either refuse with Unsupported or degrade to file
	// references in the text, depending on their runtime.
	Attachments []Attachment
}

// SearchHit is one match in a transcript.
type SearchHit struct {
	Session string `json:"session"`
	Event   string `json:"event"`
	// Snippet is the surrounding text with the match inside it.
	Snippet string `json:"snippet"`
}

// TrimTitle shortens a title for a list row without cutting a word in half
// where a space is close by.
func TrimTitle(s string, max int) string {
	s = strings.TrimSpace(strings.Join(strings.Fields(s), " "))
	if max <= 0 || len([]rune(s)) <= max {
		return s
	}
	r := []rune(s)
	cut := r[:max]
	for i := len(cut) - 1; i > max/2; i-- {
		if cut[i] == ' ' {
			return string(cut[:i]) + "…"
		}
	}
	return string(cut) + "…"
}
