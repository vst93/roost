// Command roost is the roost client: a two-pane Asuka app that lists the agent's
// sessions, shows a transcript, and sends one user turn through the M1-H
// headless channel (M3-H2).
//
// Where the data comes from is the build's choice (M4-H2, source.go / config.go):
//
//   - the desktop build talks to the Hermes service on this machine directly —
//     every milestone before M4-H2 — unless ROOST_HUB is set, in which case it
//     speaks the hub's HTTP API instead;
//   - the web build always speaks the hub's HTTP API (docs/M4-H1.md), because a
//     browser cannot reach a loopback service (docs/M3-H1.md §3.1). It has a Hub
//     panel (top right) that stores the URL and token in localStorage.
//
// Left: the sessions. Right: the selected session's transcript and, under it,
// the composer (a multi-line field, Send, Cancel). Send runs in a goroutine and
// hands its result back with ui.Post — the main thread never blocks on the
// child process, and never touches the database.
//
// Thread discipline (docs/data.md, "Both wait, so do them in a goroutine"):
// every List/Transcript/Send call runs in a goroutine and hands its result back
// with ui.Post.
//
// The look is M3-H3's (docs/M3-H3.md): the tokens in app/theme.go, the two panes
// of docs/DESIGN.md §3, and the components of §4. Nothing in that restyle
// changes what this file does — the signals, the goroutines and the words the
// automation clicks are the same.
package main

import (
	"context"
	"errors"
	"log"
	"maps"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/asuka/app"
	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"

	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/proto"
	rui "github.com/vst93/roost/internal/ui"
)

// queryTimeout bounds one List or Transcript call, so a locked database shows an
// error instead of a spinner that never ends. A Send is bounded by the adapter's
// own turn timeout (hermes.DefaultTimeout, 5 minutes), and cancelled early by
// the Cancel button.
const queryTimeout = 20 * time.Second

// The UI's words. The M3-H2 spec fixes them, because the coordinator drives the
// window with text-based automation (xdotool): changing one breaks that. M4-H2
// adds the web build's hub panel, whose four words are fixed the same way.
// M3-H3 adds the words its restyle needed — a code block's label, Copy, the
// sidebar toggle and the two empty-state hints — and changes none of the above.
// M3-H4 keeps the words too but stops painting one: sendLabel is now the send
// circle's accessibility name (what a text-driven click still finds), and the
// circle draws sendIcon instead — see the glyphs below.
const (
	refreshLabel  = "Refresh"
	newLabel      = "New session"
	sendLabel     = "Send"
	cancelLabel   = "Cancel"
	placeholder   = "Message the agent…"
	sendingLabel  = "Sending…"
	cancelledText = "Cancelled."
	// sendOffText is the read-only fact, said where the composer is: this
	// channel's adapter has no turn to run (M94-S11). It is the sibling of
	// search.go's searchOffText — same kind of permanence, same inert control,
	// same reason line underneath.
	sendOffText = "This channel cannot send a turn."

	// The settings panel (M3-H6): the button that opens it, its two sections'
	// fields and actions, and its Done. The web build has the Hub section only.
	settingsLabel = "Settings"
	// M20-H11: the sidebar's agent section. "Agent" is the heading; the rows are
	// the hub's own names for them. defaultAgentLabel is what a row says when the
	// hub did not name its primary agent (a hub started without --agent beside
	// mounted ones, and the test fakes); it is not a name roost invented for an
	// agent, it is the absence of one said out loud.
	agentsLabel       = "Agent"
	defaultAgentLabel = "default"
	// The sections' visible headings.
	hermesLabel = "Hermes"
	hubLabel    = "Hub"
	// Their accessibility names. They are not the headings (which would be a
	// second thing showing the same word): they are how a test — and a screen
	// reader — names the group a field belongs to.
	hermesSectionName = "Hermes settings"
	hubSectionName    = "Hub settings"
	hermesURLLabel    = "Hermes URL"
	// Both sections call their token field Token, as the spec words it; the
	// section they are in is what tells the two apart. The Hermes one says
	// "Session token" because the picker above it already says "Token" — two
	// controls with the same word is a screen reader's problem as much as a
	// test's (M51-H23).
	hermesTokenLabel = "Session token"
	// M51-H23: the account + password alternative to the token. The picker is
	// what chooses between them, and the two field labels are its own words.
	hermesAuthLabel   = "Authentication"
	hermesUserLabel   = "Username"
	hermesPassLabel   = "Password"
	hubURLLabel       = "Hub URL"
	hubTokenLabel     = "Token"
	testLabel         = "Test connection"
	saveLabel         = "Save"
	testingLabel      = "Testing…"
	doneLabel         = "Done"
	openSettingsLabel = "Open settings"
	retryLabel        = "Retry"

	// M154-U1: the appearance section of the settings panel. The three segment
	// words are the themes' names, not their ids ("black"/"white"/"gray" are the
	// settings file's spelling); they are also what the probe finds by OCR.
	appearanceLabel       = "Appearance"
	appearanceSectionName = "Appearance settings"
	themeBlackSegment     = "Black"
	themeWhiteSegment     = "White"
	themeGraySegment      = "Gray"
	// The note under the picker says where the choice goes, and that depends on
	// the build: the desktop writes roost's settings file, the browser has only
	// its own storage. Saying "settings file" in a browser would be a lie about a
	// file that is not there.
	appearanceNote = "Black, white or gray: the whole window changes now, " +
		"and the choice is saved in roost's settings file."
	appearanceNoteWeb = "Black, white or gray: the whole window changes now, " +
		"and the choice is saved in this browser."

	// The authentication picker's two segments, in the order the panel shows
	// them: the deployment token first (it needs no password), the account
	// second (it is what a `dashboard.basic_auth` instance offers).
	authModeTokenSegment    = "Token"
	authModePasswordSegment = "Account + password"

	// M51-H23: the sentence under the credential fields. It replaces M50-H22's
	// "next release" note now that both mechanisms are here, and it says which
	// one to pick — the part a person cannot guess from two fields.
	hermesAuthNote = "Token: the value the instance was started with " +
		"(HERMES_DASHBOARD_SESSION_TOKEN=…); works locally and on a remote dashboard. " +
		"Account + password: the dashboard.basic_auth credentials; roost logs in for you and keeps " +
		"the session token it receives."

	// hermesAuthIncomplete is what Save and Test say when the account mode was
	// chosen and one field is empty. It is the panel's own sentence, not the
	// service's: nothing was sent, so nothing was refused.
	hermesAuthIncomplete = "Account + password needs both a username and a password."

	// The connect guidance (M3-H6 §3): what the main area says when nothing
	// answered. The command under it is the copyable one from settings.go, and
	// the two buttons are the two ways out. The last two are the second sentence
	// an unauthorized answer gets: the service is up, the token is not accepted —
	// a different mistake from "there is nothing there", and a different fix.
	connectHermesTitle        = "Connect to Hermes"
	connectHermesLine         = "roost reads Hermes through its server, never its database."
	connectHermesUnauthorized = "The service is up but rejected the token."
	connectHubTitle           = "Connect to a hub"
	connectHubLine            = "roost reads sessions through a hub, never the agent's database."
	// M148-F6: the fourth answer's title. It names the fact the 503 reports —
	// the agent's own service, not the hub and not the token — because the
	// command under it starts that service, not this one.
	repairTitle = "The agent's service is not running"

	connectHubUnauthorized = "The hub is up but rejected the token. If it was just rotated, paste the new one — that is ~/.config/roost/token on the machine running the hub."

	// M18-H9: the third way out of a rejected hub token, when this machine can
	// read the file `roostd serve` itself keeps it in (hubtoken.go). The button
	// says what it does; the caption names the file, so pressing it is informed
	// rather than a leap of faith.
	useHubTokenLabel   = "Use the hub's token"
	hubTokenCaptionPre = "read from "
	// hubTokenSameNote is the case the button must not offer: the file holds the
	// very token the hub refused, so the hub was started with another one.
	hubTokenSameNote = "That file holds the token the hub just refused, so the hub is running with a different one — $ROOST_TOKEN, --token or --token-file."

	hubNeededText = "Set a hub to continue"
	hubNeededHint = "Point roost at your hub, then Save."
	pickText      = "Pick a session"
	pickHint      = "Choose one on the left."
	// pickHintNarrow says where the list actually is when the window is too
	// narrow to hold both panes: behind the header's button (M78-B15).
	pickHintNarrow = "Tap Sessions to pick one."
	// The restyle's own words: the code block's Copy button is here; its heading
	// ("output · N chars") is rui.CodeHeading, because the count is a fact about
	// the event, not a caption. sidebarLabel is the sidebar's toggle in a narrow
	// window.
	copyLabel    = "Copy"
	sidebarLabel = "Sessions"
	// newTitle is the transcript header while a new session is being composed.
	// It is deliberately not "New session": that is the button's text, and a
	// window with the same text twice is ambiguous to a text-driven click.
	newTitle = "New session in ~"
	// M57-H29: the transcript header's switch for the untruncated read. It is an
	// action ("ask for more"), not a state, because whether there is more is the
	// adapter's fact: a hub too old for expand=1 answers the same trimmed read.
	fullOutputLabel = "Full output"
	// M2-D0's confirmation line: an external session (one roost did not create)
	// takes a second press, and this says why nothing went out the first time.
	externalConfirmText = "External session — press Send again to confirm."
)

// The send circle's glyphs: ↑ to send, ■ while a turn runs. It draws no word —
// sendLabel above is its accessibility name. Both are text characters, not
// emoji and not a symbol name (§4).
const (
	sendIcon = "↑"
	stopIcon = "■"
)

// row is one transcript line as the list holds it. Idx is the position in the
// loaded transcript: it is the list's recycling key and the fold state's key,
// so it is unique even if two events ever share a messages.id.
type row struct {
	Idx int
	Ev  proto.Event
}

// confirmState is an armed send into an external session: which session, and the
// exact text that was in the field when Send was pressed the first time.
//
// It is compared against the current selection and the current draft, so any
// input change or a switch of session disarms it without anyone having to
// remember to reset it (see state.armed).
type confirmState struct {
	SessionID string
	Text      string
}

// state is the app's signals. It is made once, in newApp, because a component
// runs once: everything after that is signals.
type state struct {
	// src is the Source in use. It is replaced at runtime by the web build's
	// hub panel (Save), so it is read under a lock: the loaders read it from
	// their goroutines while the main thread may swap it.
	src   Source
	srcMu sync.RWMutex

	// M4-H2 / M3-H6: the settings panel. It edits two endpoints — the Hermes
	// service the desktop reads directly, and the hub both builds can read — and
	// each section can test and save its own (main.go's saveHermes / saveHub).
	settingsOpen  *signal.Signal[bool]
	showHermes    bool
	connectHermes func(endpoint) (Source, error)
	connectHub    func(endpoint) (Source, error)
	saveSettings  func(appSettings) error
	newCwd        func() string
	hermesURL     *signal.Signal[string]
	hermesToken   *signal.Signal[string]
	// M51-H23: the authentication picker and its two extra fields. The picker's
	// index is the signal (0 = token, 1 = account + password); hermesAuth holds
	// the mode string so a settings file that says `auto` keeps saying it.
	hermesAuth  *signal.Signal[int]
	hermesUser  *signal.Signal[string]
	hermesPass  *signal.Signal[string]
	hubURL      *signal.Signal[string]
	hubToken    *signal.Signal[string]
	hermesProbe *signal.Signal[probeResult]
	hubProbe    *signal.Signal[probeResult]
	// M157-U4: what a successful Save says. Save used to close the sheet and
	// write nothing on screen, which is the same frame as a Save that did
	// nothing at all; these two lines are the confirmation (contract §2.6), and
	// they are cleared when the sheet is opened again — a "Saved." left over
	// from last time is a claim about the wrong endpoint.
	hermesSaved *signal.Signal[string]
	hubSaved    *signal.Signal[string]
	connected   *signal.Signal[bool] // there is a Source: a hub, or the direct read
	// M3-H6 §3: the channel's verdict (conn.go). ok / unauthorized /
	// unreachable decide the main area; while it is unavailable the tag says
	// (offline) or (token) (M16-H7) and the count is not shown.
	conn  *signal.Signal[connState]
	guide *signal.Signal[connectGuide]
	// repair is the fourth answer's fix (M148-F6): the hub answered 503 because
	// the agent behind it is not running, and it handed over the one command that
	// starts it. Until this existed that command was only prose inside the
	// sidebar's 4-line error label — a fix nobody could copy. It is empty in every
	// other state, including a 502 (whose cause is not a command).
	repair *signal.Signal[repairHint]
	// M18-H9: the hub's own token file, read only when the hub answered 401
	// (failLoad) and only on a build with a disk. tokenHint drives one button and
	// one sentence in the connect pane; it is empty everywhere else.
	tokenHint *signal.Signal[hubTokenHint]
	// settingsPath is where this build's settings live: the hub's token file is
	// its sibling (hubtoken.go). "" on the web.
	settingsPath string

	sessions *signal.Signal[[]proto.Session]
	loading  *signal.Signal[bool]
	listErr  *signal.Signal[string]

	selected  *signal.Signal[string]
	rows      *signal.Signal[[]row]
	trLoading *signal.Signal[bool]
	trErr     *signal.Signal[string]
	open      *signal.Signal[map[int]bool] // which tool rows are unfolded
	// M57-H29: the transcript header's "Full output" switch (source.go's
	// Expander). trExpand is the switch itself: on means the next read asks for
	// the untruncated bodies. canExpand is a fact about the source, set in
	// setSource — a channel whose adapter never truncates gets no switch.
	trExpand  *signal.Signal[bool]
	canExpand *signal.Signal[bool]

	// M3-H2: the composer and the turn it runs.
	draft    *signal.Signal[string] // the field's text; the widget owns it, we clear it
	sending  *signal.Signal[bool]   // a turn is in flight
	sendErr  *signal.Signal[string] // the turn's failure, shown above the field
	newDraft *signal.Signal[bool]   // composing a new session: no id yet

	// M3-H3: the sidebar in a narrow window (below 700 points it is the
	// reader's to open, so the transcript keeps the room). Presentation only.
	// It starts away: on a 393-point phone the column is 264 of those points,
	// and a first screen that is two thirds a list nobody asked for is not a
	// first screen (docs/M78-B15.md). Wide windows ignore it — sidebarShown
	// shows the column there either way.
	sidebarOpen *signal.Signal[bool]

	// M2-D0: the external-session confirmation (docs/M2-D0.md §3). A session
	// roost does not own — the user's own GUI, Feishu, a TUI — is written to only
	// on a second press; the first one arms the button and says why.
	confirm *signal.Signal[confirmState]

	// M2-D0: the header's channel tag (channel.go): "local · hermes",
	// "hub · host:port", "local · herdr" (D0 rule 8).
	channel *signal.Signal[string]

	// M20-H11: which agent of the hub this window reads. agents is what the hub
	// said it serves (GET /api/v1/agents); a hub with one adapter, or one too old
	// to answer, leaves it empty and the window shows no selector at all. agentName
	// is the chosen one: "" is the primary agent, whose data lives at the bare
	// /api/v1/* paths.
	agents    *signal.Signal[[]hubAgent]
	agentName *signal.Signal[string]
	// agentsSettled is "/api/v1/agents has answered for the source on screen" —
	// an answer or a failure, either way the question is over (M95-S12). Until it
	// is true the window holds the one read whose answer that endpoint already
	// is (`approvals`, approvals.go): a hub that will say "this adapter has none"
	// must not get one 501 per list load first. Main-thread only, like every
	// other field here that is not drawn.
	agentsSettled bool
	// liveWanted is a feed that was asked for before that answer arrived: the
	// window holds the connection instead of opening one it may have to close
	// (M97-S14). live.go reads it, applyAgentCaps opens the feed once the answer
	// is in hand. Main-thread only, like everything above it.
	liveWanted bool

	// M21-A1: what the agent is blocked on (approvals.go). pendingOff is the
	// adapter's own "I do not surface approvals" — said once, either as the hub's
	// `approvals:false` in /api/v1/agents (M95-S12) or as its 501 when the window
	// asked anyway: the panel stays away instead of saying so forever. answering
	// is the request id whose answer is
	// in flight — it greys that row's choices, and it is what makes a double
	// click one answer.
	pending    *signal.Signal[[]proto.Approval]
	pendingOff *signal.Signal[bool]
	answering  *signal.Signal[string]
	answerErr  *signal.Signal[string]
	// M24-A2: a clarify's typed text, one signal per (request, question). It is a
	// plain map touched only on the main thread (render and press handlers), the
	// same rule the transcript list follows; keepClarify prunes it so an answered
	// request never leaves text behind for the next one with its id.
	clarify map[string]*signal.Signal[string]
	// M55-H26: a multi-select question's picked labels, keyed the same way. Also
	// main-thread only and pruned by keepClarify; the answer is sent as the JSON
	// array the service parses, not as one label.
	clarifyPicks map[string]*signal.Signal[[]string]
	// M58-H30: a sudo/secret prompt's masked value, keyed by the request. Like the
	// clarify text it is main-thread only and pruned by keepClarify, so a secret
	// typed for one request never survives into the next one with the same id.
	replyValue map[string]*signal.Signal[string]

	// M25-I1: stopping a turn this window did not start (interrupt.go).
	// interruptCapable is a fact about the source (set in setSource, the same
	// way searchable is): a channel whose adapter has no turn to interrupt gets
	// no button. interruptOff is the adapter's own 501, which takes the button
	// away for good on that channel; interrupting greys it while the ask is in
	// flight.
	interruptCapable *signal.Signal[bool]
	interruptOff     *signal.Signal[bool]
	interrupting     *signal.Signal[bool]

	// M22-S1: the search field (search.go). searchable is whether this channel
	// can search at all — a fact about the source, set in setSource, not about a
	// query. searchOff is "this agent has no index": either the adapter's own 501
	// after a press, or the hub's `search:false` for the agent in use, read from
	// /api/v1/agents before any press (M91-S8). Either way the field stays where
	// it is, inert, with the reason under it.
	searchQuery *signal.Signal[string]
	searchRows  *signal.Signal[[]searchRow]
	searching   *signal.Signal[bool]
	searchErr   *signal.Signal[string]
	searchOff   *signal.Signal[bool]
	searchRan   *signal.Signal[bool] // a query is on screen: results, not sessions
	searchable  *signal.Signal[bool]

	// M94-S11: the composer over a channel whose adapter cannot send a turn.
	// claude is read-only by design (its Capabilities() has no send bit), and a
	// hub over it writes `send:false` in /api/v1/agents. sendOff is that answer
	// applied before any press — or, on the older press-time path, the adapter's
	// 501. The field stays where it is, inert, with the reason under it: the same
	// shape searchOff has, because it is the same kind of fact.
	sendOff *signal.Signal[bool]

	// M96-S13: pushOff is "this channel will never push": the hub asked the
	// adapter behind it and it has no event subscription (codex and claude have
	// none), so /events could only carry heartbeats. The first connect opens the
	// stream before that answer lands (an older hub may never give it), so the
	// answer's job is to close it and to keep any later start from reopening it:
	// a stream nothing can arrive on is not a subscription, it is a lie with a
	// socket behind it. The screen says so on the channel tag (channel.go's
	// pushTag); Refresh is then how the list moves.
	pushOff *signal.Signal[bool]

	// themeSel is the appearance picker's index into themeOrder (M154-U1). The
	// root view reads it, so the whole tree re-renders when it changes; the
	// effect beside it writes the choice to the settings file.
	themeSel *signal.Signal[int]

	// Main-thread-only state. The transcript is kept as events, not rows, so a
	// streamed frame can be merged into the bubble before it (MergeEvents); rows
	// are derived from it.
	evs []proto.Event
	// cur is the settings in use: what the last Save wrote, and what a Save of
	// the other section must not lose. curKind and curURL are the channel that
	// goes with it, for the tag and for the connect guidance.
	cur     appSettings
	curKind channelKind
	curURL  string
	// live is where the running turn's own events start in evs. The transcript
	// loaded before the turn is a different set of messages, so the turn's
	// streamed frames must never merge into its last bubble.
	live   int
	trList ui.Node // the transcript list, for ScrollToEnd
	cancel context.CancelFunc
	turn   int // the in-flight turn's generation: stale posts are dropped
	// listGen is the session-list generation: a load started before a hub was
	// saved must not overwrite the list the new hub loaded.
	listGen int
	// turnTarget is the session the running turn belongs to ("" for a new one),
	// so its frames land in that session's view and nowhere else.
	turnTarget string
	// searchGen is the search's generation: a Clear, another query or another
	// endpoint makes an in-flight answer stale (search.go).
	searchGen int

	// M3-H5: the hub's push feed (live.go). It runs only when the Source is a
	// hub; saving another hub replaces it, and the window's end stops it.
	liveMu     sync.Mutex
	liveCancel context.CancelFunc
	liveDone   chan struct{}
	liveFeed   *liveFeed
	// liveGen is the feed's generation, bumped whenever one stops: a frame the
	// old feed had already posted must not land in the new hub's list.
	liveGen int
}

// liveWindow is the state whose feed a quit must stop (main's OnQuit handler).
// One window, one state: this is how "closing the window closes the connection"
// is said without threading the state through the app package.
var liveWindow atomic.Pointer[state]

// connectGuide is the main area's words when the channel is unavailable
// (M3-H6 §3): what to connect to, why roost cannot just read the agent's files,
// the one command that starts the service, and — when the service answered and
// refused the token — the sentence that says so. It is a value, not four
// signals: they always change together.
type connectGuide struct {
	Title string
	Line  string
	// Note is the second sentence: only an unauthorized answer has one, because
	// only then is the address right and the credentials wrong.
	Note    string
	Command string
}

// repairHint is the fix for a channel that answered "the thing behind me is not
// running" (M148-F6): the hub's own sentence, and the command that starts what
// it could not reach.
//
// It is separate from connectGuide because it is not a connect problem: the
// address and the token are both fine, the hub is up and talking. The old
// behaviour — a 4-line gray sentence in the sidebar's error label — made the one
// actionable part of that answer unselectable and uncopyable.
type repairHint struct {
	// Text is the hub's own words for what is wrong.
	Text string
	// Hint is the same fix in prose ("start it with: … (then check: …)"), for a
	// hub too old to send the bare command. It is shown only when Command is
	// empty, so the reader never gets the same sentence twice.
	Hint string
	// Command is the bare line that starts the missing service. "" when the hub
	// gave prose only, and then no block is drawn.
	Command string
}

// guideFor is the guidance for a channel in a state: the Hermes service on this
// machine, or a hub. Anything else gets the Hermes one — a window with no source
// at all says "Set a hub to continue" instead of this.
//
// M148-F6: the command under the sentence is the fix for *this* state, not one
// command for every failure. A hub that answered 401 is up and talking, so
// "roostd serve --agent hermes" was advice that could only waste the reader's
// time; what fixes it is reading the token the hub actually wrote, so that is
// the command shown. tokenPath is that file (hubtoken.go), "" on a build with no
// disk — and then there is no command, because there is nothing to read.
func guideFor(kind channelKind, url string, st connState, tokenPath string) connectGuide {
	if kind == channelHub {
		g := connectGuide{Title: connectHubTitle, Line: connectHubLine, Command: hubStartCommand}
		if st == connUnauthorized {
			g.Note = connectHubUnauthorized
			g.Command = hubTokenCommand(tokenPath)
		}
		return g
	}
	g := connectGuide{Title: connectHermesTitle, Line: connectHermesLine, Command: hermesStartCommand(url)}
	if st == connUnauthorized {
		g.Note = connectHermesUnauthorized
		// The service is up and refused the token: starting it again is not the
		// fix, and the fix that is (paste the right token) lives in the panel the
		// button beside this note opens.
		g.Command = ""
	}
	return g
}

// themeSegments is the appearance picker's row, in themeOrder's order: index i
// here is themeAt(i).
var themeSegments = []string{themeBlackSegment, themeWhiteSegment, themeGraySegment}

// App is the root component: this build's Source (desktop: the local service, or the hub
// when ROOST_HUB is set; web: the hub, with its settings panel).
func App() ui.Node { return newApp(defaultConfig()) }

// AppWith is App over any Source; tests pass a fake. It has no hub panel: a
// fixed Source has nothing to configure.
func AppWith(src Source) ui.Node { return newApp(appConfig{src: src}) }

// newApp builds the app over a config (config.go): one state, and its root.
func newApp(cfg appConfig) ui.Node { return newState(cfg).root() }

// newState is a window's state: its signals, the first list load, and — in hub
// mode — the push feed. It is made once, because a component runs once; a test
// makes one itself to read the state it mounts.
func newState(cfg appConfig) *state {
	s := &state{
		sessions:     signal.NewFunc([]proto.Session(nil), nil),
		loading:      signal.New(false),
		listErr:      signal.New(""),
		selected:     signal.New(""),
		rows:         signal.NewFunc([]row(nil), nil),
		trLoading:    signal.New(false),
		trErr:        signal.New(""),
		open:         signal.NewFunc(map[int]bool{}, nil),
		trExpand:     signal.New(false),
		canExpand:    signal.New(false),
		draft:        signal.New(""),
		sending:      signal.New(false),
		sendErr:      signal.New(""),
		newDraft:     signal.New(false),
		sidebarOpen:  signal.New(false),
		settingsOpen: signal.New(false),
		hermesURL:    signal.New(""),
		hermesToken:  signal.New(""),
		hermesAuth:   signal.New(0),
		hermesUser:   signal.New(""),
		hermesPass:   signal.New(""),
		hubURL:       signal.New(""),
		hubToken:     signal.New(""),
		themeSel:     signal.New(themeIndex(themeBlack)),
		hermesProbe:  signal.New(probeResult{}),
		hubProbe:     signal.New(probeResult{}),
		hermesSaved:  signal.New(""),
		hubSaved:     signal.New(""),
		connected:    signal.New(false),
		conn:         signal.New(connOK),
		guide:        signal.New(connectGuide{}),
		tokenHint:    signal.New(hubTokenHint{}),
		repair:       signal.New(repairHint{}),
		confirm:      signal.New(confirmState{}),
		channel:      signal.New(""),
		agents:       signal.NewFunc([]hubAgent(nil), sameAgents),
		agentName:    signal.New(""),
		pending:      signal.NewFunc([]proto.Approval(nil), sameApprovals),
		pendingOff:   signal.New(false),
		answering:    signal.New(""),
		answerErr:    signal.New(""),
		clarify:      map[string]*signal.Signal[string]{},
		clarifyPicks: map[string]*signal.Signal[[]string]{},
		replyValue:   map[string]*signal.Signal[string]{},
		searchQuery:  signal.New(""),
		searchRows:   signal.NewFunc([]searchRow(nil), sameSearchRows),
		searching:    signal.New(false),
		searchErr:    signal.New(""),
		searchOff:    signal.New(false),
		searchRan:    signal.New(false),
		searchable:   signal.New(false),

		sendOff: signal.New(false),
		pushOff: signal.New(false),

		interruptCapable: signal.New(false),
		interruptOff:     signal.New(false),
		interrupting:     signal.New(false),
	}
	s.applyConfig(cfg)
	// M154-U1: the theme picker's value is the saved preference; a change is
	// written back to the same file the endpoints live in. The render that reads
	// themeSel derives the palette (view), so this effect only persists the
	// choice — it never runs on the first render, because applyConfig already
	// normalized cur.UI.Theme to the same id.
	signal.Effect(func() {
		id := themeAt(s.themeSel.Get())
		if s.cur.UI.Theme == string(id) {
			return
		}
		s.cur.UI.Theme = string(id)
		if s.saveSettings == nil {
			// A test's fixed Source: nothing to save the appearance to.
			return
		}
		if err := s.saveSettings(s.cur); err != nil {
			log.Printf("roost: the theme was not saved: %v", err)
		}
	})
	liveWindow.Store(s)
	// M3-H5: the feed belongs to the window's life. Asuka disposes the root when
	// the window goes (uitest does the same at the end of a test), and this is
	// what closes the connection with it.
	signal.OnCleanup(s.stopLive)
	s.loadSessions()
	return s
}

// root is the window's node: the view, rebuilt when the theme changes (M154-U1).
//
// The palette is a package variable every view reads while it builds, so a
// switch has to rebuild the tree — that is what ui.Dynamic does when the signal
// it read changes. One rebuild is a few hundred components: far under the
// contract's 100ms, and it is what makes the change land in the same frame as
// the click instead of at the next start. (What a rebuild does reset: the
// transcript's scroll position, and keyboard focus in the settings sheet. Both
// are acceptable for an appearance change; the drafts are signals and survive.)
func (s *state) root() ui.Node {
	// mobile.go reads the window through this (the phone's touch targets, its
	// safe area, its backdrop). It is set here, beside the theme, because both
	// are facts about the window the whole tree is built in.
	env = ui.UseEnvironment()
	// The one dependency is the theme. The view below is built inside
	// signal.Untrack so that the hundreds of other signals a build reads (the
	// list, the draft, the selection) do not become dependencies of this
	// rebuild: subscribing them would remount the whole tree — and drop a
	// half-typed message and its focus — every time any of them changed. The
	// components subscribe to what they show themselves, as before.
	themeSignal := signal.NewMemo(func() Palette {
		return paletteFor(themeAt(s.themeSel.Get()))
	})
	return ui.Dynamic(func() ui.Node {
		theme = themeSignal.Get()
		return signal.Untrack(s.view)
	})
}

// view is the component tree over a state.
func (s *state) view() ui.Node {
	// The window's own size decides the two responsive rules (§3): the
	// transcript stops centring below 900, and the sidebar can be toggled away
	// below 700.
	env := ui.UseEnvironment()
	sidebar := s.sidebarShown(env)
	// mobile.go: on a phone the column and the transcript are two screens, not
	// two columns of 393 points — a 264-point list leaves a 129-point reading
	// column, and the list's own row of buttons wraps its labels into slivers
	// (measured: "Refresh" at 28×152). The list takes the width while it is
	// open, and its own header carries the same toggle the transcript's does, so
	// the press that opens it is also the press that closes it (M78-B15's rule,
	// drawn as a layout).
	listOnly := signal.Func(func() bool {
		open := sidebar.Get()
		narrow := isPhone(env.Get())
		return narrow && open
	})
	transcriptShown := signal.Func(func() bool { return !listOnly.Get() })
	return ui.SafeArea(ui.Style{Grow: 1},
		ui.Column(envStyle(func(e ui.Environment) ui.Style {
			// mobile.go: the phone's backdrop is the panel step, not the near-black
			// background step (the contract's "不许纯黑底"), and its bottom padding
			// is the clearance the main action area keeps from the system bar.
			return ui.Style{Grow: 1, Background: windowBackground(e)}
		}),
			ui.Row(ui.Style{Grow: 1},
				ui.Show(sidebar, func() ui.Node { return sessionsPane(s, env) }),
				ui.Show(signal.Func(func() bool {
					open := sidebar.Get()
					narrow := isPhone(env.Get())
					return open && !narrow
				}), func() ui.Node { return edge() }),
				ui.Show(transcriptShown, func() ui.Node { return transcriptPane(s, env) }),
			),
			// The settings sheet takes no space where it is declared: it is the
			// window's, not a pane's (M3-H6 §1).
			settingsSheet(s),
		),
	)
}

// applyConfig installs a config's Source and settings. It runs on the main
// thread, before the first load.
func (s *state) applyConfig(cfg appConfig) {
	s.setSource(cfg.src)
	s.cur = cfg.settings
	s.cur.normalize()
	// The theme the window opens with: the saved one, applied before the first
	// component builds so the first frame is already the right palette.
	theme = paletteFor(themeIDFor(s.cur.UI.Theme))
	if s.themeSel != nil {
		s.themeSel.Set(themeIndex(themeIDFor(s.cur.UI.Theme)))
	}
	s.cur.UI.Theme = string(themeIDFor(s.cur.UI.Theme))
	s.showHermes = cfg.showHermes
	s.connectHermes = cfg.connectHermes
	s.connectHub = cfg.connectHub
	s.saveSettings = cfg.saveSettings
	s.newCwd = cfg.newCwd
	s.settingsPath = cfg.settingsPath
	s.hermesURL.Set(s.cur.Hermes.URL)
	s.hermesToken.Set(s.cur.Hermes.Token)
	s.hermesAuth.Set(authModeIndex(s.cur.Hermes.Auth))
	s.hermesUser.Set(s.cur.Hermes.Username)
	s.hermesPass.Set(s.cur.Hermes.Password)
	s.hubURL.Set(s.cur.Hub.URL)
	s.hubToken.Set(s.cur.Hub.Token)
	s.connected.Set(cfg.src != nil)
	s.curKind = cfg.channel
	if s.curKind == channelNone {
		s.curKind = sourceChannel(cfg.src)
	}
	s.curURL = cfg.endpoint
	s.channel.Set(channelTag(cfg.src, cfg.channel, cfg.endpoint))
	// M3-H5: hub mode listens to the hub's events from the first load on; the
	// direct read starts nothing (live.go).
	s.startLive()
	// M20-H11: and asks which adapters the hub serves. Nothing waits for the
	// answer: a hub that does not answer it still lists its primary's sessions.
	s.loadAgents()
}

// source is the Source in use, nil when the web build has no hub yet.
func (s *state) source() Source {
	s.srcMu.RLock()
	defer s.srcMu.RUnlock()
	return s.src
}

// setSource swaps the Source. The main thread only; a loader that read the old
// one keeps using it (its result is dropped by listGen).
func (s *state) setSource(src Source) {
	s.srcMu.Lock()
	s.src = src
	s.srcMu.Unlock()
	// M95-S12: a source is a hub the window has not asked anything yet. The
	// approval bit below stays optimistic until its own answer lands, and the
	// pending read waits for that answer rather than guessing.
	s.agentsSettled = false
	// M22-S1: whether the field exists is decided here, once per source, because
	// a control that cannot work should not be offered (search.go).
	if s.searchable != nil {
		_, canSearch := src.(Searcher)
		s.searchable.Set(canSearch)
		s.searchOff.Set(false)
	}
	// M94-S11: a channel switch does not carry the old agent's "cannot send"
	// over: the answer belongs to the agent, and /api/v1/agents is asked again
	// (applyAgentCaps).
	if s.sendOff != nil {
		s.sendOff.Set(false)
	}
	// M96-S13: and neither does "this channel never pushes" — it is a fact about
	// the agent behind the hub, and the new source's /api/v1/agents answers it
	// again. The feed itself is (re)started by the caller (applyConfig,
	// switchTo), which runs after this.
	if s.pushOff != nil {
		s.pushOff.Set(false)
	}
	// M25-I1: same rule for Stop — a channel that cannot interrupt gets no
	// button, and the answer a previous channel gave about it does not carry over.
	if s.interruptCapable != nil {
		_, canInterrupt := src.(Interrupter)
		s.interruptCapable.Set(canInterrupt)
		s.interruptOff.Set(false)
	}
	// M57-H29: and for "Full output" — only a channel with a second, untruncated
	// read (the hub's expand=1) gets the switch, and it starts off (the read a
	// person sees by default is the trimmed one).
	if s.canExpand != nil {
		_, canExpand := src.(Expander)
		s.canExpand.Set(canExpand)
		s.trExpand.Set(false)
	}
}

func main() {
	// A window that quits closes its hub connection before the process goes,
	// rather than leaving the hub to notice the socket: the feed is the window's,
	// and the window is ending.
	app.OnQuit(func(*app.QuitEvent) {
		if s := liveWindow.Load(); s != nil {
			s.stopLive()
		}
	})
	app.RunWindow(ui.WindowOptions{
		Title:    ui.Val("roost"),
		Width:    1100,
		Height:   800,
		MinWidth: 640, MinHeight: 420,
	}, App)
}

// loadSessions refreshes the list. Manual only: no timers (M3-H1 kept; a turn
// that creates a session refreshes it too, see send).
func (s *state) loadSessions() {
	if s.loading.Peek() {
		return
	}
	src := s.source()
	if src == nil {
		// No hub yet (the web build's first run). That is a state, not an error:
		// the main area says "Set a hub to continue" and the settings panel is
		// how out of it.
		s.sessions.Set(nil)
		s.listErr.Set("")
		s.conn.Set(connOK)
		return
	}
	gen := s.listGen
	s.loading.Set(true)
	s.listErr.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		sessions, err := src.Sessions(ctx)
		if err == nil {
			// The M3-H1 acceptance log: how many sessions the app saw.
			log.Printf("roost: loaded %d sessions", len(sessions))
		}
		ui.Post(func() {
			if gen != s.listGen {
				return // a hub was saved while this read ran: its list wins
			}
			s.loading.Set(false)
			if err != nil {
				s.failLoad(err)
				return
			}
			s.conn.Set(connOK)
			s.listErr.Set("")
			s.repair.Set(repairHint{})
			s.tokenHint.Set(hubTokenHint{})
			s.sessions.Set(sessions)
			// A blocked turn is part of what the list read reports (M21-A1):
			// nothing is asked of the agent, so this costs one request, not a
			// timer.
			s.loadApprovals()
		})
	}()
}

// failLoad decides what a failed list read means, and it is the one decision
// M3-H6 §3 is about (conn.go holds the verdict itself):
//
//   - nothing answered at the endpoint (a refused connection, a timeout, a DNS
//     failure): the main area shows the connect guidance — the title, the one
//     line, the copyable command, Open settings and Retry — and the list is
//     emptied. An empty list with "0 sessions" over it would read as "you have
//     no sessions", which is a lie: roost does not know, and says so;
//   - the service answered and refused the token (401/403): the same guidance,
//     plus the sentence that says the address is right and the token is not;
//   - anything else (a 500, a malformed answer) keeps its own sentence in the
//     list's error line, because the guidance would be wrong: the service is
//     there, and it answered.
func (s *state) failLoad(err error) {
	st := connStateOfErr(err)
	s.conn.Set(st)
	s.listErr.Set("")
	if !st.unavailable() {
		s.listErr.Set(err.Error())
		s.repair.Set(repairHintOf(err))
		return
	}
	s.repair.Set(repairHint{})
	s.guide.Set(guideFor(s.curKind, s.curURL, st, hubTokenPath(s.settingsPath)))
	s.tokenHint.Set(s.hubTokenHintNow(st))
	s.sessions.Set(nil)
	s.selected.Set("")
	s.newDraft.Set(false)
	s.open.Set(map[int]bool{})
	s.trExpand.Set(false)
	s.trErr.Set("")
	s.evs = nil
	s.live = 0
	s.setRows()
}

// hubTokenHintNow answers "can the guidance save this reader a trip?" for the
// state a load just landed in.
//
// Only one state earns a hint: the hub channel, and only when the hub answered
// 401/403. A direct Hermes endpoint has no token file to read (its token is the
// environment's, PRINCIPLES rule 1 keeps roost out of it), "nothing answered"
// has nothing to do with credentials, and a hub that said 500 is a different
// sentence. Asking in any of those cases would be reading a file for a guess.
func (s *state) hubTokenHintNow(st connState) hubTokenHint {
	if s.curKind != channelHub || st != connUnauthorized || s.settingsPath == "" || s.cur.Hub.URL == "" {
		return hubTokenHint{}
	}
	cand, ok := hubTokenFromFile(s.settingsPath)
	return hubTokenHintFor(s.cur.Hub.Token, cand, ok)
}

// adoptHubToken is the guidance's third way out (M18-H9): take the token the hub
// itself wrote, and reconnect with it.
//
// The token goes into the panel's field first, so what is on screen is what is
// about to be used — a Save that silently used something other than the field
// would make the panel a liar. From there it is the ordinary Save (main.go's
// saveHub): the same validation, the same settings write (roost's own file, D0
// rule 1), the same reconnect, the same probe line if it still fails.
//
// Nothing happens unless the hint says the file's token is adoptable: not found,
// or already refused (hint.Same → adopt again would loop), or the window has
// moved on to another endpoint.
func (s *state) adoptHubToken() {
	h := s.tokenHint.Peek()
	if !h.adoptable() {
		return
	}
	s.hubToken.Set(h.Token)
	s.saveHub()
}

// selectSession switches to a session: clear what was on screen, then load its
// transcript.
// pickSession selects a session and, in a window too narrow to hold both panes,
// puts the list away: picking one is what the list was for, and the transcript
// it opens is what the reader pressed for (M78-B15). It is a layout change
// only — the same read, the same selection, the same send target.
func (s *state) pickSession(id string, env signal.Accessor[ui.Environment]) {
	s.selectSession(id)
	if env.Get().Width < phoneWindow {
		s.sidebarOpen.Set(false)
	}
}

func (s *state) selectSession(id string) {
	if id == "" {
		return
	}
	s.selected.Set(id)
	s.newDraft.Set(false)
	s.open.Set(map[int]bool{})
	s.trExpand.Set(false)
	s.trErr.Set("")
	s.clearConfirm() // an armed send belongs to the session it was armed on
	s.evs = nil
	s.live = 0
	s.setRows()
	s.fetchTranscript(id)
}

// fetchTranscript loads one session's transcript in a goroutine and replaces the
// rows when it lands, then scrolls to the end. It keeps the rows already on
// screen until then (a send's live bubbles stay visible while the authoritative
// read is on its way).
func (s *state) fetchTranscript(id string) {
	src := s.source()
	if src == nil {
		return
	}
	s.trLoading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		// M57-H29: the switch decides which read. Only a channel that implements
		// Expander can be asked for the untruncated bodies, and only over one is
		// the switch drawn — the fallback covers a switch that was on when the
		// channel changed under it.
		read := src.Transcript
		if s.trExpand.Peek() {
			if ex, ok := src.(Expander); ok {
				read = ex.TranscriptExpanded
			}
		}
		events, err := read(ctx, id)
		ui.Post(func() {
			// A second click may have landed while this one read; keep the newer
			// selection's data and drop this result.
			if s.selected.Peek() != id {
				return
			}
			s.trLoading.Set(false)
			if err != nil {
				s.trErr.Set(err.Error())
				return
			}
			s.trErr.Set("")
			s.setEvents(events)
			s.scrollToEnd()
		})
	}()
}

// setEvents replaces the transcript: session_meta boundaries dropped, runs of
// streamed prose merged into one bubble.
func (s *state) setEvents(events []proto.Event) {
	kept := make([]proto.Event, 0, len(events))
	for _, ev := range events {
		if !rui.Visible(ev) { // session_meta is a boundary marker
			continue
		}
		kept = append(kept, ev)
	}
	s.evs = rui.MergeEvents(kept)
	s.live = len(s.evs)
	s.setRows()
}

// appendLive adds one event of the running turn. It merges it into the turn's
// own run only: the bubble before that run belongs to the transcript that was
// loaded before the turn, and two assistant messages are two bubbles even when
// nothing shows between them.
func (s *state) appendLive(ev proto.Event) {
	if s.live > len(s.evs) {
		s.live = len(s.evs)
	}
	tail := rui.AppendEvent(s.evs[s.live:], ev)
	s.evs = append(s.evs[:s.live:s.live], tail...)
	s.setRows()
}

// setRows derives the list's rows from the events, keyed by position.
func (s *state) setRows() {
	rows := make([]row, 0, len(s.evs))
	for _, ev := range s.evs {
		rows = append(rows, row{Idx: len(rows), Ev: ev})
	}
	s.rows.Set(rows)
}

// scrollToEnd pins the transcript to its last row. The list is anchored at its
// bottom, so this is only needed for the case it does not cover: the reader had
// scrolled up when a turn's answer arrived.
func (s *state) scrollToEnd() {
	ui.ScrollToEnd(s.trList, true)
}

// canCompose reports whether there is somewhere to send: a selected session, or
// a new one about to be created.
//
// It reads with Get, not Peek: the composer's views call it through signal.Func,
// and only a Get subscribes them to the two signals (a Peek inside an accessor
// tracks nothing, so the composer would never re-enable).
func (s *state) canCompose() bool {
	// All three are read before they are combined: `connected && picked` would
	// leave picked unwatched on a run where the channel is down, and then a
	// selection made later would not re-enable the composer (app/reads_test.go).
	connected := s.connected.Get()
	picked := s.selected.Get() != ""
	drafting := s.newDraft.Get()
	return connected && (picked || drafting)
}

// send starts one turn: the field's text to the selected session, or to a new
// session in $HOME when New session was pressed.
//
// Nothing here blocks. The field keeps its text until the turn succeeds, so a
// failure never costs the user what they typed.
//
// An external session (rui.External: the user's own GUI, Feishu, a TUI) takes two
// presses: the first arms the button and explains, the second sends. roost did
// not create those sessions and must not write into one on a stray click
// (docs/PRINCIPLES.md rule 8).
func (s *state) send() {
	if s.sending.Peek() {
		return
	}
	src := s.source()
	if src == nil {
		return
	}
	text := strings.TrimSpace(s.draft.Peek())
	if text == "" || !s.canCompose() || s.sendOff.Peek() {
		return
	}
	if sess, ok := s.selectedSession(); ok && rui.External(sess) && !s.armedText(text) {
		// First press: arm, do not send.
		s.confirm.Set(confirmState{SessionID: sess.ID, Text: text})
		return
	}
	s.clearConfirm()
	req := SendRequest{SessionID: s.selected.Peek(), Text: text}
	if s.newDraft.Peek() {
		req = SendRequest{New: true, Cwd: s.newSessionCwd(), Text: text}
	}

	s.turn++
	turn := s.turn
	s.turnTarget = req.SessionID
	s.sending.Set(true)
	s.sendErr.Set("")

	// The question shows at once: a turn's frames carry the answer only, and the
	// re-read that follows the turn would otherwise make the wait look empty.
	s.live = len(s.evs)
	s.appendLive(proto.Event{
		Type: proto.EventUserMessage, Role: "user", Text: text, Timestamp: time.Now(),
	})
	s.scrollToEnd()

	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	req.OnEvent = func(ev proto.SendEvent) error {
		// This runs on the sending goroutine: hand the work to the main thread.
		ui.Post(func() {
			// A request the agent is blocked on arrives *while the turn runs*
			// (M144-F3): the adapter surfaces it as a `status` frame carrying
			// its request id, and the service waits on it — two minutes, then
			// it declines. Nothing else asks during a turn (the panel is read
			// after a list load and after a turn), so without this line the
			// person could not approve the command the agent is asking about;
			// they would watch a blocked turn and then a refusal. It is not
			// gated on the selection: the request belongs to the source, not to
			// the row on screen.
			if ev.RequestID != "" {
				s.loadApprovals()
			}
			// A cancelled turn, or one the reader has navigated away from: its
			// frames must not land in another session's transcript.
			if s.turn != turn || s.selected.Peek() != s.turnTarget {
				return
			}
			e, ok := rui.FromSendEvent(ev)
			if !ok {
				return
			}
			s.appendLive(e)
			s.scrollToEnd()
		})
		return nil
	}

	go func() {
		res, err := src.Send(ctx, req)
		ui.Post(func() {
			cancel()
			if s.turn != turn {
				return // cancelled: the Cancel button already said so
			}
			s.sending.Set(false)
			s.cancel = nil
			// The turn is where a request appears and where it goes away: a hub that
			// held a blocked approval for this turn answers "not pending" now.
			s.loadApprovals()
			if err != nil {
				// The adapter's own refusal (the hub's 501, M94-S11): a permanent
				// fact about this channel, not a failed turn to retry. The field
				// goes inert with the reason under it — the shape searchOff has.
				if errors.Is(err, errUnsupported) {
					s.sendOff.Set(true)
					s.sendErr.Set("")
					return
				}
				// Keep the text and the live bubbles: the user retries with the
				// same turn, not by retyping it.
				s.sendErr.Set(err.Error())
				return
			}
			s.draft.Set("")
			s.sendErr.Set("")
			// The terminal frame's text is the authoritative whole reply; it
			// corrects what the incremental frames assembled.
			s.evs = rui.CorrectLastText(s.evs, res.Text)
			s.setRows()

			id := res.SessionID
			if req.New {
				s.newDraft.Set(false)
			}
			// A resumed turn changes the row's count and activity too. Re-read
			// after every successful turn, even without a feed notification.
			s.loadSessions()
			// Follow the turn only if the reader is still on it: a click made
			// while the turn ran wins over the turn's own selection.
			if id != "" && s.selected.Peek() == s.turnTarget {
				s.selected.Set(id)
				s.fetchTranscript(id) // re-read: the source is the truth
			}
		})
	}()
}

// cancelSend aborts the in-flight turn: it cancels the context, which kills the
// child process group (internal/agent/hermes/chat.go), and drops the turn's
// queued updates so a late frame cannot land in a newer turn's transcript.
func (s *state) cancelSend() {
	if !s.sending.Peek() {
		return
	}
	s.turn++ // every post of the cancelled turn is now stale
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.sending.Set(false)
	s.clearConfirm()
	s.sendErr.Set(cancelledText)
}

// newSession starts a draft on a writable channel: no session selected yet, and
// the first Send creates the session in $HOME (a Hermes session exists only once
// a turn has run, so there is nothing to select before that).
func (s *state) newSession() {
	if s.sending.Peek() || s.sendOff.Peek() {
		return
	}
	s.selected.Set("")
	s.newDraft.Set(true)
	s.open.Set(map[int]bool{})
	s.trExpand.Set(false)
	s.trErr.Set("")
	s.sendErr.Set("")
	s.draft.Set("")
	s.clearConfirm()
	s.evs = nil
	s.live = 0
	s.setRows()
}

// armed reports whether the composer is waiting for a second press: an external
// session is selected and the field still holds exactly the text the first press
// was armed with. Typing, clearing the field or switching session disarms it by
// itself; Esc does it explicitly (clearConfirm).
//
// It reads three signals, so call it inside signal.Func in a view (the send
// circle's color and the notice line both do).
func (s *state) armed() bool {
	c := s.confirm.Get()
	if c.SessionID == "" {
		return false
	}
	sess, ok := s.selectedSession()
	return ok && sess.ID == c.SessionID && rui.External(sess) && c.Text == strings.TrimSpace(s.draft.Get())
}

// armedText is armed for the text send is about to send, without subscribing
// (send runs on the main thread, outside any render).
func (s *state) armedText(text string) bool {
	c := s.confirm.Peek()
	if c.SessionID == "" || c.SessionID != s.selected.Peek() {
		return false
	}
	return c.Text == text
}

// clearConfirm disarms the external-send confirmation: Esc, a session switch, a
// new draft, a hub switch and a finished send all call it.
func (s *state) clearConfirm() {
	if s.confirm.Peek().SessionID != "" {
		s.confirm.Set(confirmState{})
	}
}

// toggle folds or unfolds one tool line.
func (s *state) toggle(idx int) {
	m := maps.Clone(s.open.Peek())
	if m == nil {
		m = make(map[int]bool, 1)
	}
	m[idx] = !m[idx]
	s.open.Set(m)
}

// toggleExpand turns the transcript's "Full output" switch over and re-reads the
// selected session, so the folds already on screen open onto the whole body
// instead of a prefix that ends in "…" (M57-H29). It re-reads instead of
// patching the rows because expand is a property of the read, not of the view:
// the trimmed text the adapter sent is all the window has, and it cannot put
// back what was never sent.
//
// A new draft has no session to re-read yet, so the switch only flips and the
// first load of the new session carries it.
func (s *state) toggleExpand() {
	v := !s.trExpand.Peek()
	s.trExpand.Set(v)
	if id := s.selected.Peek(); id != "" {
		s.fetchTranscript(id)
	}
}

// homeDir is where New session creates its session: the user's home, as the
// spec says, with "." as the honest fallback when the environment has none.
func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	return "."
}

// newSessionCwd is where a new session is created: the user's home on the
// desktop, and nothing on the web, where the hub's own adapter picks (a browser
// has no home directory to speak of).
func (s *state) newSessionCwd() string {
	if s.newCwd != nil {
		return s.newCwd()
	}
	return homeDir()
}

// openSettings opens the settings sheet, and clears the two Test results: a
// result belongs to the moment it was asked, not to the next time the panel is
// opened.
func (s *state) openSettings() {
	s.hermesProbe.Set(probeResult{})
	s.hubProbe.Set(probeResult{})
	s.hermesSaved.Set("")
	s.hubSaved.Set("")
	s.settingsOpen.Set(true)
}

// closeSettings closes it (Done, or Escape on a desktop).
func (s *state) closeSettings() {
	s.settingsOpen.Set(false)
}

// sidebarShown reports whether the session column is on screen: always in a
// window wide enough for both panes, and in a narrow one unless the reader put
// it away (the header's toggle).
func (s *state) sidebarShown(env signal.Accessor[ui.Environment]) signal.Accessor[bool] {
	return signal.Func(func() bool {
		width := env.Get().Width
		open := s.sidebarOpen.Get()
		return width >= phoneWindow || open
	})
}

// toggleSidebar shows or hides the session column. It is a layout switch, not a
// change to what the app shows or sends.
func (s *state) toggleSidebar() {
	s.sidebarOpen.Set(!s.sidebarOpen.Peek())
}

// hermesSectionEndpoints is the endpoint the panel's fields currently describe.
// One place builds it, so Save, Test connection and the picker cannot disagree
// about which value is the credential (M51-H23).
func (s *state) hermesSectionEndpoints() endpoint {
	return endpoint{
		URL:      normalizeEndpointURL(s.hermesURL.Peek()),
		Token:    strings.TrimSpace(s.hermesToken.Peek()),
		Auth:     authModeAt(s.hermesAuth.Peek()),
		Username: strings.TrimSpace(s.hermesUser.Peek()),
		Password: s.hermesPass.Peek(),
	}
}

// saveHermes applies the Hermes section: remember the endpoint, write the
// settings file, and reconnect to it — no restart (M3-H6 §2).
//
// A save that cannot reach the service still succeeds here: the address is
// stored, the list load finds nothing there, and the main area shows the connect
// guidance with the command that starts it. Losing what the user typed would be
// worse than a wrong address, and the panel is where they fix it.
//
// The credential is checked before it is stored (M51-H23): a chosen mode with no
// credential is a typo the panel can catch, not a 401 the list has to explain.
func (s *state) saveHermes() {
	if !s.showHermes {
		return
	}
	raw := strings.TrimSpace(s.hermesURL.Peek())
	norm, err := hermesapi.NormalizeURL(raw)
	if err != nil {
		s.hermesProbe.Set(probeResult{Text: err.Error()})
		return
	}
	cfg := s.hermesSectionEndpoints()
	cfg.URL = norm
	if cfg.Auth == authModePassword && (cfg.Username == "" || cfg.Password == "") {
		s.hermesProbe.Set(probeResult{Text: hermesAuthIncomplete})
		return
	}
	s.hermesURL.Set(norm)
	s.cur.Hermes = cfg
	s.persist()

	src, err := newHermesSource(cfg)
	if err != nil {
		s.hermesProbe.Set(probeResult{Text: err.Error()})
		return
	}
	if s.connectHermes != nil {
		built, err := s.connectHermes(cfg)
		if err != nil {
			s.hermesProbe.Set(probeResult{Text: err.Error()})
			return
		}
		src = built
	}
	s.hermesProbe.Set(probeResult{})
	s.switchTo(src, channelDirectHermes, cfg.URL)
	// The reader is standing in the form they just submitted, so the sheet stays
	// open and says what happened: the window is already reading the new
	// endpoint behind it, and Done closes it (M157-U4).
	s.hermesSaved.Set(savedHermesText)
	s.settingsOpen.Set(true)
}

// saveHub applies the Hub section: remember it, write it, and switch to the hub
// it names (the M4-H2 behaviour, moved here from the old Hub button).
func (s *state) saveHub() {
	cfg := endpoint{
		URL:   normalizeHubURL(s.hubURL.Peek()),
		Token: strings.TrimSpace(s.hubToken.Peek()),
	}
	if !cfg.configured() {
		s.hubProbe.Set(probeResult{Text: errHubIncomplete.Error()})
		return
	}
	var src Source
	if s.connectHub != nil {
		built, err := s.connectHub(cfg)
		if err != nil {
			s.hubProbe.Set(probeResult{Text: err.Error()})
			return
		}
		src = built
	}
	s.hubURL.Set(cfg.URL)
	s.cur.Hub = cfg
	s.persist()
	s.hubProbe.Set(probeResult{})
	s.switchTo(src, channelHub, cfg.URL)
	s.hubSaved.Set(savedHubText)
	s.settingsOpen.Set(true)
}

// switchTo replaces the Source, and everything that belonged to the old one: a
// saved endpoint is used at once, and the old hub's feed, selection and
// transcript go with the old endpoint.
func (s *state) switchTo(src Source, kind channelKind, url string) {
	s.setSource(src)
	s.curKind = kind
	s.curURL = url
	s.connected.Set(src != nil)
	s.channel.Set(channelLabel(kind, url))
	s.conn.Set(connOK)
	// A hint belonged to the old endpoint's refusal; the new one has its own
	// answer to give (failLoad asks again if it is another 401).
	s.tokenHint.Set(hubTokenHint{})
	// The old endpoint's feed goes with the old endpoint: one connection at a
	// time, and it is always the one the window is showing.
	s.startLive()

	// Drop what belonged to the previous endpoint, and make any in-flight load's
	// result stale.
	s.listGen++
	s.loading.Set(false)
	// The list on screen was read from the endpoint being left: under the new
	// agent's name it is another agent's sessions, and if the new read fails it
	// would stay there forever (M86-B18 — a hub keeps an agent it could not open
	// mounted on purpose, so this is a reachable state, not a corner).
	s.sessions.Set(nil)
	s.listErr.Set("")
	s.repair.Set(repairHint{})
	s.selected.Set("")
	s.newDraft.Set(false)
	s.open.Set(map[int]bool{})
	s.trExpand.Set(false)
	s.trErr.Set("")
	s.sendErr.Set("")
	// Text typed for the old channel must not be one press away from the new
	// one: a message written for codex is not a message for herdr (M20-H11).
	s.draft.Set("")
	s.clearConfirm()
	s.evs = nil
	s.live = 0
	s.setRows()
	// The old endpoint's blocked requests go with it: they are answered by the
	// hub that holds them, and that hub is no longer the one on screen.
	s.pending.Set(nil)
	s.pendingOff.Set(false)
	s.answering.Set("")
	s.answerErr.Set("")
	// A query was asked of the old endpoint's index; its hits are not the new
	// endpoint's answers (M22-S1).
	s.clearSearch()
	s.settingsOpen.Set(false)
	s.agentName.Set(httpSourceAgent(src))
	s.loadSessions()
	s.loadAgents()
}

// httpSourceAgent is the agent a source reads: the named one, or "" for the
// primary — and "" for every source that is not a hub, because the direct ones
// have exactly one backend and no names to choose between.
func httpSourceAgent(src Source) string {
	if hub, ok := src.(*httpSource); ok && hub != nil {
		return hub.agent
	}
	return ""
}

// loadAgents asks the hub which adapters it serves (M20-H11).
//
// It is deliberately not part of the connect verdict: the answer describes the
// hub, and a hub that lists sessions but not agents (one built before M19-H10)
// is a working hub with one agent, not a broken channel. So a failure here is a
// log line and no selector, never the connect guidance.
func (s *state) loadAgents() {
	src, ok := s.source().(*httpSource)
	if !ok || src == nil {
		s.agents.Set(nil)
		s.agentsSettled = true // nothing to ask: the direct read has one adapter
		return
	}
	gen := s.listGen
	go func() {
		list, err := src.Agents(context.Background())
		ui.Post(func() {
			// Another endpoint answered first: its list is the one on screen, and
			// this one's names belong to a hub the window has left.
			if s.listGen != gen || s.source() != src {
				return
			}
			// Answered, or failed: either way the question is over for this hub
			// (M95-S12). A hub too old to have /api/v1/agents leaves the bits
			// unknown, so the controls stay optimistic exactly as before.
			s.agentsSettled = true
			if err != nil {
				log.Printf("roost: the hub did not list its agents: %v", err)
				s.agents.Set(nil)
				s.applyAgentCaps()
				return
			}
			s.agents.Set(list)
			// M91-S8: the same answer says what the agent can *do*. Reading it here
			// (and not only after a 501) is what keeps the window from offering a
			// control the hub has already said cannot work.
			s.applyAgentCaps()
		})
	}()
}

// selectAgent reads another of the hub's adapters: the same address and token,
// a different set of sessions. Nothing is saved — the hub's agent list is a
// startup flag on the hub, and remembering a choice here would only let the
// window start on an agent the hub no longer serves.
//
// The switch goes through switchTo, so the old agent's feed, selection,
// transcript and in-flight turn results go with the old agent.
func (s *state) selectAgent(name string) {
	src, ok := s.source().(*httpSource)
	if !ok || src == nil {
		return
	}
	next := src.forAgent(name)
	if next.agent == src.agent {
		return
	}
	log.Printf("roost: hub agent %q", next.agent)
	s.switchTo(next, s.curKind, s.curURL)
}

// expandsToolText reports whether the channel in use says its reads cut long
// tool bodies (M60-B9). Only then does "Full output" mean anything: over a
// Hermes channel the plain read is already whole, and the switch could do
// nothing but re-read the same text.
//
// Unknown answers keep the old behaviour. A direct channel decides by its own
// read (only the hub has the second one), and a hub that never answered
// /api/v1/agents — the endpoint is not part of the connect verdict, so an old
// hub 404s it — must not lose a control it may well honour.
func (s *state) expandsToolText() bool {
	can, known := s.agentBit(func(a hubAgent) *bool { return a.Expand })
	if !known {
		return true // the hub answered, but not this question
	}
	return can
}

// agentBit is what the hub said about one capability of the agent this window
// reads (M91-S8), and whether it said anything at all.
//
// false is an answer — the adapter behind the hub was asked and cannot. known
// false is silence: a direct channel with no hub to ask, a hub that never
// answered /api/v1/agents (the endpoint is not part of the connect verdict), or
// a bit a hub built before the question omits. Silence is never a "no" — the
// control the window always offered stays, because hiding one on an unknown
// answer invents a fact (M60-B9's rule for expand, M90-S7's for the wire).
func (s *state) agentBit(pick func(hubAgent) *bool) (can, known bool) {
	src, ok := s.source().(*httpSource)
	if !ok || src == nil {
		return false, false
	}
	list := s.agents.Get()
	if len(list) == 0 {
		return false, false
	}
	for _, a := range list {
		if (src.agent != "" && src.agent == a.Name) || (src.agent == "" && a.Primary) {
			if v := pick(a); v != nil {
				return *v, true
			}
			return false, false
		}
	}
	return false, false
}

// applyAgentCaps lands the hub's per-agent answer on the controls whose
// existence depends on it: the search field (drawn over a hub because the hub
// itself implements Searcher, whatever the agent behind it does), Stop (same
// shape), the composer (M94-S11: same shape again — the hub answers “can
// this adapter run a turn”, which is not the same question as “does the hub
// have a Send method”; every adapter has one, and claude's refuses), the
// pending-approvals panel (M95-S12), and the push feed (M96-S13: whether a
// socket to /events can ever carry anything).
//
// Until M91-S8 both learned by press: type a query, get 501, the field goes
// inert; press Stop, get 501, the button goes away. The hub already said
// `search:false` / `interrupt:false` in /api/v1/agents — a client that ignores
// that and asks anyway is asking a question it has the answer to.
//
// Only an answer is applied. A direct channel, an old hub with no /agents, or a
// bit the hub omitted leaves the optimistic state setSource wrote alone.
func (s *state) applyAgentCaps() {
	if s.searchOff != nil {
		if can, known := s.agentBit(func(a hubAgent) *bool { return a.Search }); known {
			s.searchOff.Set(!can)
		}
	}
	if s.interruptCapable != nil {
		if can, known := s.agentBit(func(a hubAgent) *bool { return a.Interrupt }); known {
			s.interruptCapable.Set(can)
		}
	}
	if s.sendOff != nil {
		if can, known := s.agentBit(func(a hubAgent) *bool { return a.Send }); known {
			s.sendOff.Set(!can)
		}
	}
	// M96-S13: the push feed is the fifth control of this shape, except that its
	// "press" is a socket that never speaks. `watch:false` means the adapter
	// behind the hub has no event subscription, so the hub's /events carries
	// heartbeats and nothing else — the window would sit on it looking alive
	// while every status on screen froze. So the answer is applied by not
	// listening: a stream already open is closed, and live.go opens no new one
	// while this is set.
	if s.pushOff != nil {
		if can, known := s.agentBit(func(a hubAgent) *bool { return a.Watch }); known {
			s.pushOff.Set(!can)
			if !can {
				log.Printf("roost: no live events: the hub says this agent has no push feed")
				s.stopLive()
			}
		}
	}
	// M95-S12: the pending-approvals panel is the fourth control of this shape,
	// but its "press" is a poll (approvals.go asks after every list load and every
	// turn, and on a request frame). So the answer is applied twice: as the
	// panel's off switch, and as the reason not to ask at all. `approvals:true`
	// asks once here — the first ask was held back until this answer arrived.
	if s.pendingOff != nil {
		if can, known := s.agentBit(func(a hubAgent) *bool { return a.Approvals }); known {
			s.pendingOff.Set(!can)
			if can {
				s.loadApprovals()
			} else {
				s.pending.Set(nil)
			}
		}
	}
	// M97-S14: the feed that was held back opens now, once, with the answer in
	// hand. It is the third read this endpoint gates: like the pending panel it
	// must not be asked before, and unlike it the answer decides whether the
	// request is made at all — a `watch:false` agent leaves /events unopened
	// instead of opening a stream to close it. A hub that never answered (an
	// endpoint older than M19-H10) leaves pushOff alone, and the feed opens
	// optimistically, exactly as it did before this round.
	if s.liveWanted && s.agentsSettled && (s.pushOff == nil || !s.pushOff.Peek()) {
		s.liveWanted = false
		s.startLive()
	}
}

// agentCurrent reports whether a hub agent is the one this window reads: the
// named one, or the primary while no name has been chosen (a hub that names its
// primary calls it "codex", and the chosen name is "" until someone picks).
func (s *state) agentCurrent(a hubAgent) bool {
	if name := s.agentName.Get(); name != "" {
		return name == a.Name
	}
	return a.Primary
}

// persist writes the settings in use. A failure is a log line, not a modal: the
// endpoint works for this run, only the memory of it is lost.
func (s *state) persist() {
	if s.saveSettings == nil {
		return
	}
	if err := s.saveSettings(s.cur); err != nil {
		log.Printf("roost: could not save the settings: %v", err)
	}
}

// testHermes is the Hermes section's Test connection: two requests in a
// goroutine, the result handed back with ui.Post (the main thread never blocks
// on the network).
func (s *state) testHermes() {
	cfg := s.hermesSectionEndpoints()
	if cfg.Auth == authModePassword && (cfg.Username == "" || cfg.Password == "") {
		s.hermesProbe.Set(probeResult{Text: hermesAuthIncomplete})
		return
	}
	s.hermesProbe.Set(probeResult{Testing: true, Text: testingLabel})
	go func() {
		res := testHermes(context.Background(), cfg)
		ui.Post(func() { s.hermesProbe.Set(res) })
	}()
}

// testHub is the Hub section's, the same way.
func (s *state) testHub() {
	cfg := endpoint{
		URL:   normalizeHubURL(s.hubURL.Peek()),
		Token: strings.TrimSpace(s.hubToken.Peek()),
	}
	s.hubProbe.Set(probeResult{Testing: true, Text: testingLabel})
	go func() {
		res := testHubWith(context.Background(), cfg, hubTokenPath(s.settingsPath))
		ui.Post(func() { s.hubProbe.Set(res) })
	}()
}

// retry is the connect guidance's Retry: read the list again. The guidance stays
// on screen while the read is on its way (the sidebar says "Loading…"), and is
// replaced by the list — or by the guidance's next sentence — when the answer
// lands. Nothing here assumes the endpoint came back.
func (s *state) retry() {
	s.loadSessions()
}
