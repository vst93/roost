package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/acp"
	"github.com/vst93/roost/internal/adapter/herdrcore"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/mirror"
	"github.com/vst93/roost/internal/relay"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
	"github.com/vst93/roost/internal/view"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type App struct {
	win         *mygo.Window
	viewCtx     atomic.Pointer[ui.Context]
	ctx         context.Context
	pendingMu   sync.Mutex
	pending     []func()
	secretMu    sync.Mutex
	secretCache map[string]string
	// secretStoreOnce picks the credential store once: the system keychain in
	// release builds, a dev-only file beside settings.json in development so a
	// rebuilt debug app is not asked for the login keychain password on every
	// launch. secretStoreImpl is that chosen store.
	secretStoreOnce sync.Once
	secretStoreImpl sourceKeychain
	// vaultSecrets lets tests stand in for the system credential store that
	// wraps imported SSH keys; nil means the window's secretStore.
	vaultSecrets sourceKeychain
	// secrets overrides the window's credential store (tests only); nil picks
	// the keychain or the dev file in secretStore.
	secrets      sourceKeychain
	lastPasteSig string
	lastPasteAt  time.Time
	// resumeMu coalesces the burst of power/network wakeups a phone or laptop
	// delivers when it comes back online.
	resumeMu   sync.Mutex
	lastResume time.Time
	// App is the window's whole state. It lives for the run; the view is a function
	// of it, rebuilt on every frame.
	// pending holds the callbacks update queued while there was no window to
	// hand them to; drainPending runs them on the frame's goroutine.
	// compact settings navigation; never persisted
	// Screen is which page shows: the chat, or the settings.
	// Selected is the session being read.
	// transcript is only the authoritative history snapshot. Live output is a
	// separate, temporary excerpt and never changes these events.
	// transcriptCache keeps the last snapshot of sessions read in this window,
	// so returning to one shows its conversation immediately and the read then
	// confirms it. Switching back and forth is the common motion, and paying a
	// round trip every time made a remote source feel slow when nothing had
	// changed.
	// sent holds the messages this window just sent and has not yet seen come back
	// from the runtime, by session. It is drawn at once, so a person sees their own
	// words the moment they press the key rather than when the agent starts
	// answering; each entry is dropped when that session's read returns it, or when
	// the send fails.
	//
	// It is a map rather than one field because a send is a session's, not the
	// window's. As one field, a message sent in one conversation was drawn at the
	// foot of every conversation opened before the read returned it — and if that
	// read never came, the line stayed in all of them.
	// queued holds messages a person sent while a turn was running, by session. They
	// are this window's, not the runtime's: the runtime has no queue, and a message
	// written into a pane's input buffer mid-turn is a message nobody may ever read.
	// holdTurn, when set, overrides turnBusy: a test whose fixture always reports a
	// running turn can end it for one case.
	// composer is the text being typed.
	// platform overrides runtime.GOOS for the layout's phone decisions, so a
	// test can exercise the phone layout. Empty on a real run.
	// swipe is the phone's edge drag back to the session list.
	// sidebarWidth and listSplit are the layout's remembered sizes.
	// reorder is the drag in flight on the herdr list, if any.
	// closingSession is true while a pane's close is in flight, so a second press
	// does not send a second close.
	// splittingPane is true while a split is in flight, so a second press does not ask
	// for a second cut of a pane that is about to change.
	// collapsedRooms is the room section's own disclosure. It is not part of
	// the sidebar's filter state: a room has nothing to filter.
	// roomSeq is the log position the open room was read at, so a change
	// event re-reads only when the log actually grew.
	// list keeps the transcript's place, by event id, and sidebarList the
	// sidebar's. They belong to the app rather than the elements, whose local
	// state mygo dev writes down as JSON and reads back on a restart: a
	// ListState does not survive that, so the list came back inconsistent.
	// agent replies also recognize command diagnostics
	// folded records which tool lines are open, by event id. contentMode is
	// the optional toolbar override: -1 closes every disclosure, 1 opens every
	// disclosure, and 0 preserves the normal per-row state.
	// search state
	// settings form
	// toasts are the transient messages at the bottom.
	// askDrafts holds the text typed into clarify and secret cards.
	// askHolders are the strings the text fields edit, copied back into
	// askDrafts after each frame.
	// confirm holds a pending destructive confirmation.
	// scrollPinned remembers whether the transcript was following its end.
	// notified is the set of requests already announced, so a notification
	// shows once rather than on every frame.
	// noticeQueue coalesces bursts of streamed protocol events into one UI
	// update. The transport still receives every delta; only frame invalidation
	// is capped to the display cadence.
	// term occupies the detail pane while open.
	// sidebarSearch is the session-list search state.
	// findWasOpen remembers that the find bar was on screen last frame, so the
	// frame after it closes can give the focus back to the body. It belongs to
	// this window: a second App in the same process must not inherit it.
	// bodyFocus asks the transcript to take the keyboard, which is how the body
	// gets the focus back in a session that has no editor (read-only history).
	// bodyFocused says the transcript holds the keyboard, so it stays focusable
	// while it does and drops out of the focus order when it lets go.
	// tray is the menu bar icon, nil where the desktop has none.
	// A session can have one unanswered submit request at a time.
	// interrupting is the set of sessions with a stop request in flight. The
	// stop button is drawn from the runtime's working status, which does not
	// change until the interrupt lands, so without this a second click asks the
	// runtime to stop again — and on a real runtime that round trip is seconds,
	// not the milliseconds the fake takes.
	// Screen is which page the window shows.
	// err marks a failure, which draws in the danger color and stays longer.
	// settingsForm is the settings screen's working copy: edits apply on Save, and
	// a failed save keeps the form so nothing typed is lost.
	// fields
	// 0=direct, 1=ssh, 2=relay-http
	// testing and testMsg are the Test button's state.
	// err is the last save failure.
	// New builds the window's state from the settings on disk.
	// Start connects enabled sources and detects installed local history tools.
	// build makes the adapter for a source.
	// Close releases the connections and the terminal.
	// selectFirst opens a default session only while no selection has been made.
	// showSessionList cannot hide the only unsaved copy in a short-window editor.
	// open switches to a session and reads its transcript.
	// A room is opened on its own path: it is not in the session list, so
	// there is no session to select an inventory from and no transcript page
	// to walk — its log is read whole.
	// Never replace an unsaved in-memory draft with another session's draft.
	// Opening is not returning. A conversation this window has not shown yet
	// starts at its newest message, which is what a person means by "open the
	// conversation"; one it has shown before resumes where they left it, so a
	// long read is not thrown away by a glance at another conversation. The
	// trail is asked before k is recorded on it, which would otherwise make
	// every open a return.
	// Opening a session is reading it.
	// Show what this window already knows about the session while the read is
	// in flight, instead of an empty pane. The read still decides what is
	// authoritative; this only removes the blank wait in between.
	// openRoom switches to a group chat and reads its log.
	//
	// It shares everything the session path sets up that a room can have — the
	// selection, the reading position, the transcript pane — and skips what it
	// cannot: there is no draft, no composer, no terminal and no session row.
	// No composer is drawn for a room, so the transcript must not reserve the
	// space one would have taken.
	// load starts a cancellable snapshot read on the UI thread. Background
	// refreshes keep the existing transcript and its ListState in place.
	// Any read already in flight belongs to the session that was open a moment
	// ago. It is cancelled here rather than left to finish: switching quickly
	// used to leave one 30s request per session visited, all of them competing
	// for the same connection.
	// A refresh is a newer snapshot of the tail, not permission to
	// discard pages the person already loaded above it. Merge by stable
	// event ID so streamed text updates replace their old row while the
	// earlier history remains available for the next upward scroll.
	// The read has the message now, so the local copy goes: keeping it
	// would show the person's line twice, once as theirs and once as the
	// runtime's.
	// Only a successful read STARTED after the preview stopped may
	// retire it. A read in flight cannot dismiss newer output.
	// A read is the moment this window learns whether the turn that held a
	// queued message has ended. The release is asked for here, and every
	// session with a queue is asked about, not only this one: a message
	// queued in a conversation the person has since left still deserves to
	// go out when its turn ends.
	// loadOlderTranscript prepends older events before historyCursor without
	// disturbing the visible reading anchor (ListState.Key keeps rows in place).
	// Do not start a tail reload while an older page is being fetched. The
	// older request owns the cursor and the list anchor; canceling it here
	// used to leave transcriptOlder stuck true and made all later pages stop.
	// mergeTranscriptSnapshot keeps the already loaded prefix and replaces the
	// overlapping/newer suffix with the latest snapshot. Event IDs are the stable
	// identity supplied by the adapter; text and streaming flags may change.
	//
	// When the snapshot says nothing new — the usual case for a refresh that lands
	// between two messages — the existing slice is returned unchanged. Rebuilding
	// it every refresh meant a long conversation reallocated its whole event list
	// on a timer, which is the kind of work that shows up as a stutter rather than
	// as a bug.
	// sameTranscriptTail reports whether latest already appears, in order and
	// identically, at the end of existing. It compares what the renderer reads:
	// identity, text, and the flags that decide how a row is drawn.
	// Ignore notices queued by a connection replaced in Settings.
	// Subscribe callbacks run on transport goroutines; all view state changes
	// belong to the window thread, including selection and scroll restoration.
	// enqueueNotice keeps the protocol path lossless while coalescing UI work.
	// A 16ms window is one display frame at 60Hz: fast streams update together,
	// while slow streams still appear as soon as their next frame is available.
	// Tests without a real window retain the immediate handoff semantics.
	// A room's state changed. The client has already re-read it; what is left
	// is to redraw, and to re-read the open room's log if it grew. Nothing is
	// rebuilt: the list keeps its keys, so focus and scroll stay where they
	// were.
	// The completed frame belongs to the stream already counted.
	// Keep cached history, never a preview from a broken connection.
	// The status notice also carries TranscriptChanged; the single
	// scheduled refresh below is enough and avoids a cancel/restart pair.
	// Stream protocols can emit many deltas per frame. Schedule one
	// bounded snapshot read instead of cancelling and restarting a read
	// for every delta.
	// update is the single handoff for asynchronous loading and connection notices.
	//
	// With a window, the toolkit marshals the callback onto the UI thread. Without
	// one — the tester the whole view suite runs in — there is no UI thread, and
	// running the callback on the worker goroutine meant the view was mutated from
	// two goroutines at once. `go test -race` found 135 of those, nearly all of them
	// the same shape: a test reading App state while a load or a send wrote it.
	//
	// So in that mode the callback is queued, and View drains the queue: every
	// mutation happens on the goroutine that builds the frame, exactly as it does
	// behind a window.
	// drainPending runs the callbacks queued without a window, in order. It is the
	// stand-in for the toolkit's UI-thread handoff, and it is called from View so a
	// frame always reflects everything that arrived before it.
	// A callback may itself call refresh, which drains again: the inner call
	// finds nothing queued, so the guard is only here to make that explicit.
	// localSentID names the row this window draws for a message it just sent, before
	// the runtime reports it back. It never reaches a store or a runtime.
	// transcriptHasUserText reports whether the read returned the message this
	// window sent. The runtime may rewrite whitespace, so the comparison is on the
	// words rather than the bytes.
	// mergeEventLocked folds a live delta into the tail the transcript draws.
	// Historical IDs and text are never consulted. Complete frames replace the
	// tail, while consecutive message/reasoning deltas extend it within a single
	// stream.
	// The tail is drawn as the reply it will become, so the bound has to be the
	// length of a reply rather than the length of an excerpt: at 1200 runes a
	// long answer was visibly cut in the middle of the conversation until the
	// next history refresh replaced it. It still has a bound, because a runtime
	// that never stops streaming must not grow this without one; a reply past
	// this size is truncated in the tail and whole in the snapshot.
	// liveTailLimit bounds the streamed tail. It is a reply's length, not a
	// preview's: 24k runes is far past any real answer and still a bounded buffer.
	// localOf is what the sidebar shows about a session's local state.
	// applyLook rebuilds the theme from the settings.
	// applyMarkdown sets the Markdown theme and its renderers together.
	//
	// They are set in one place because a frame built with the theme and without the
	// renderer silently falls back to MyGo's default code block — which is how a
	// 25-point copy button survived a fix that had already been made in codeBlock.
	// Tests build an App by hand, so this is a method rather than a line in
	// applyLook that they might miss.
	// S is the window's shortcut to the message table.
	// setSettings saves and re-applies the look.
	// liveToasts drops the ones that have shown long enough.
	// session returns the open session, and whether there is one.
	// capsOf is what the open session's connection can do.
	//
	// A room is read-only here whatever its connection allows: replying is
	// groups.send, a write method with its own permissions, and this window does
	// not send into a room. Reporting the connection's own capability would draw a
	// composer and a set of actions that cannot act.
	// send submits the current draft once through the selected runtime.
	// A message sent while a turn is running waits above the composer until the turn
	// ends. The runtime has no queue: herdr's pane takes the bytes into its input
	// buffer, where the agent may never look, and ACP refuses. Sending anyway would
	// be this window deciding what the runtime meant.
	// Show the words now. The runtime reports the message back on the next read,
	// and that can be a second later or more; a composer that only empties on the
	// read looks like a key that did nothing. The event is marked local so the
	// transcript can draw it as the person's own line, and it is dropped when the
	// read returns the same text.
	// stopTurn interrupts the running turn, once.
	//
	// A stop is not a queue entry: it has no "already sent, result unknown" marker,
	// and the runtime's answer only tells us it accepted the request. What it must
	// not do is ask twice, because the second Ctrl+C lands in whatever the pane is
	// doing by then. So the session is marked for the duration of the call, the
	// button is drawn from that mark as well as from the status, and the mark is
	// cleared on the result — success or failure — so a failed stop can be retried
	// but a pending one cannot be doubled.
	// stopInFlight reports whether this session already has a stop request running,
	// so the view can say "stopping" instead of offering the action again.
	// sortedSessions is the merged list in the order the sidebar shows.
	// asksOf is the open session's pending requests.
	// anyAsk reports whether anything anywhere is waiting, for the window title.
	// sortStable is a helper the settings list uses.
	// askField is the pointer a text field edits: the drafts live in a map, whose
	// entries cannot be addressed, so the field writes through a small holder that
	// puts the value back where the view reads it.
	// syncAskDrafts copies the edited holders back into the drafts map.
	// SetWindow gives the app its window. It is separate from New because the
	// window's content is the app's view, which needs the app first.
	// refresh asks the window for a frame. It is safe before the window exists and
	// after it closed, which is what lets the view run in a test with no window.
	// saveReading remembers where the person is in the open transcript, and
	// whether they were following its end.
	//
	// It is what makes leaving a session and coming back land where they were
	// reading, rather than at the bottom of a long conversation they had scrolled
	// up from. The row is remembered by its event id, so events arriving above it
	// do not move it.
	// following is the answer, not "following and the list says it is at its
	// end". The list's answer is a measurement of the last layout, and a wheel
	// that has just landed has not been laid out yet: asking both stored "at the
	// bottom" as "at this row", and coming back pinned that row to the top of the
	// viewport — a jump of most of a screen for a person who had scrolled to the
	// end and expected to stay there. following is kept in step with the real
	// position by syncTranscriptFollowState, which is the whole reason it exists.
	// No row to return to: the end is the position, and it is the end of
	// whatever the conversation says when it is opened again.
	// restoreReading puts the transcript back where it was left.
	// FollowEnd resumes naturally if the person later scrolls to the end.
	// saveDraft keeps what is typed for the open session, per source.
	// persistDraft keeps the editor authoritative on a failed save. Callers that
	// replace its target must stop rather than discard the only copy of the text.
	// restoreDraft brings back what was typed for the session being opened, which
	// is what makes closing the window mid-reply harmless.
	// releaseQueues sends whatever has been waiting for a turn that has ended.
	//
	// It runs after a read rather than on a timer: the read is what says a turn ended, and
	// a timer would either be too slow to feel like sending or too fast to be one read.
	// transcriptSnapshot is what this window last read for one session: the events
	// and the cursor that would fetch the page above them. It is a reading cache,
	// not a second source of truth — the next read replaces it.
	// transcriptCacheLimit bounds how many sessions keep a reading snapshot.
	// The reading cache shares the current snapshot. Changes to the transcript
	// replace its event slice so the cached snapshot can be reused on return.
	// Drop the first entry we find. Any eviction policy would do: the point
	// is only that the map has a ceiling.
	// rowFor is the sidebar row for one session, using the same grouping and
	// labelling the sidebar itself draws. Tests locate a row by its accessible
	// label, so they ask for the row rather than rebuilding the label by hand —
	// which is how the label gained a status suffix without a gate noticing.
	// initSignals makes every view state signal the app has not made yet. The
	// window's view runs once, so what it shows lives in signals; handlers write
	// them, and only the properties that read them update.
	drainingPending bool
	stop            context.CancelFunc
	theme           *ui.Theme
	rev             *ui.Signal[uint64]
	sidebarRows     map[core.SessionKey]ui.Element
	// sidebarGroupHeaders locates each herdr group heading, so a group drag
	// can measure the groups it moves among.
	sidebarGroupHeaders map[workspaceKey]ui.Element
	// sidebarIndicator is the selection fill's own motion. It lives here for
	// the same reason: a choice of row rebuilds the page, and the fill has to
	// know where it was to slide from there.
	sidebarIndicator selectionIndicator
	// turnTop is the row at the top of the transcript, as the last frame
	// showed it: the turn picker's count follows where the reading is.
	turnTop *ui.Signal[int]
	// filterTrigger is where the filter button last painted: the panel it
	// opens is as tall as the room under it.
	filterTrigger       ui.Rect
	pendingScroll       int
	proseWidthMemo      *ui.Memo[float32]
	readingTarget       int
	readingTries        int
	pendingScrollID     string
	hasPendingScrollID  bool
	hasPendingScroll    bool
	transcriptFeed      *ui.Memo[[]transcriptItem]
	sidebarFeed         *ui.Memo[[]sidebarItem]
	pal                 Palette
	settings            *store.File
	local               *store.Local
	requestReveal       *core.Ask
	requestPanel        *requestPanel
	renamePanel         *renamePanel
	shortcutPanel       *shortcutHelp
	herdrGuide          *herdrGuideState
	shortcutsGen        int
	localRecovery       bool
	localRecoveryNotice string
	client              *client.Client
	relaySrv            *relay.Server
	relayErr            error
	localTasks          *localTasks
	tasksLocalErr       string
	taskRuntime         *taskRuntimeState
	relayToken          string
	// relayTargetsCache remembers discovered relay target IDs per relay
	// address, token and kind for a minute, so building a connection does not
	// ask the relay on every frame.
	relayTargetsCache sync.Map
	discovery         discoveryState
	historyInstalled  map[core.SourceKind]bool
	historyResume     *ui.Signal[historyResumeState]
	settingsSection   settingsSection
	settingsSources   bool
	settingsRoot      bool
	formGen           int
	settingsPage      settingsPage
	screen            *ui.Signal[Screen]
	selected          *ui.Signal[core.SessionKey]
	hasSel            *ui.Signal[bool]
	transcript        *ui.Signal[[]core.Event]
	turnSource        *ui.Signal[[]core.Event]
	turns             *ui.Signal[[]conversationTurn]
	transcriptCache   map[core.SessionKey]transcriptSnapshot
	termSnapshots     map[terminalIdentity]termSnapshot
	// cache is the on-disk copy of the last session lists, transcripts and
	// terminal screens. It is optional: before this run wrote anything, or in
	// a window built by a test, a nil cache simply keeps everything in memory.
	cache                   *store.Cache
	cacheSaveMu             sync.Mutex
	cacheSaveTimer          *time.Timer
	localSaveMu             sync.Mutex
	localSaveTimer          *time.Timer
	transcriptMore          *ui.Signal[bool]
	transcriptOlder         *ui.Signal[bool]
	transcriptHistoryFull   *ui.Signal[bool]
	historyMoreBusy         bool
	historyCursor           *ui.Signal[string]
	loading                 *ui.Signal[bool]
	loadingQuiet            bool
	loadErr                 *ui.Signal[error]
	loadCancel              context.CancelFunc
	loadSeq                 uint64
	preview                 *ui.Signal[*core.Event]
	previewVersion          uint64
	previewDone             *ui.Signal[bool]
	sent                    map[core.SessionKey]*core.Event
	sentMeta                map[core.SessionKey]sentMeta
	queued                  map[core.SessionKey][]queuedMessage
	queueSeq                uint64
	queueGates              map[core.SessionKey]queueTurnGate
	queuePaused             map[core.SessionKey]bool
	queuePumpScheduled      bool
	queueBacklogExpanded    bool
	holdTurn                func() bool
	restoreOnLoad           bool
	autoSelect              bool
	composer                *ui.Signal[string]
	attachments             map[core.SessionKey][]core.Attachment
	sentAttachments         map[core.SessionKey][]sentAttachmentRecord
	attachmentPreview       *core.Attachment
	attachmentPreviewSource core.SourceID
	attachmentImages        map[string]attachmentImageEntry
	attachmentImageOrder    []string
	attachmentRemote        map[string]*remoteAttachmentState
	commandIndex            int
	commandSuppressed       string
	commandCache            map[core.SessionKey][]core.Command
	commandFetch            map[core.SessionKey]bool
	modelCache              map[core.SessionKey]modelOptionCache
	effortCache             map[core.SessionKey]effortOptionCache
	routeOpen               *ui.Signal[bool]
	routeStage              *ui.Signal[routePickerStage]
	creatingTerminal        bool
	creatingSession         bool
	runningCommands         map[core.SessionKey]bool
	composerFocus           *ui.Signal[bool]
	composerOverlayHeight   *ui.Signal[float32]
	platform                string
	swipe                   swipeState
	mobileDrawer            *ui.Signal[bool]
	mobileDeckStage         *ui.Signal[bool]
	mobileDisplayOpen       *ui.Signal[bool]
	stagePreviewCache       map[terminalIdentity]stagePreviewEntry
	stageTickMu             sync.Mutex
	stageTickArmed          bool
	keepMobileDrawer        bool
	terminalKeysCollapsed   *ui.Signal[bool]
	drawerCloseSeq          uint64
	draftSaveTimer          *time.Timer
	narrowPageSet           bool
	narrowPageConv          bool
	sidebarWidth            float32
	sidebarWidthSig         *ui.Signal[float32]
	sidebarResizing         bool
	sidebarResizeStartX     float32
	sidebarResizeStartW     float32
	sidebarResizeActive     *ui.Signal[bool]
	// task drawer resize: the width of the desktop task detail pane and the
	// gesture that changes it.
	tasksDrawerW        float32
	tasksDrawerSig      *ui.Signal[float32]
	tasksDrawerDragging bool
	tasksDrawerStartX   float32
	tasksDrawerStartW   float32
	// tasksTrigger is the sidebar entry the desktop window zooms out of, and
	// tasksTriggerRect the box it last showed in, so the window can shrink
	// back to it even after the entry itself is hidden.
	tasksTrigger     ui.Element
	tasksTriggerRect ui.Rect
	tasksOpenAnim    bool
	// tasksClosing keeps the desktop window's shrink back into the entry on
	// screen until the animation settles.
	tasksClosing bool
	// tasksRunning is how many task runs the usable hosts report active,
	// polled while the entry sits closed so its glass can breathe.
	tasksRunning *ui.Signal[int]
	// tasksReview is how many tasks the usable hosts report waiting for
	// acceptance, polled with tasksRunning for the entry's red count badge.
	tasksReview *ui.Signal[int]
	// task drag: which ticket is being dragged from which stage, the stage
	// under the pointer and the drop targets seen in the last paint.
	taskDragID      string
	taskDragFrom    tasks.State
	taskDragStartX  float32
	taskDragStartY  float32
	taskDragActive  bool
	taskDragTarget  tasks.State
	taskDropPreview *ui.Signal[taskDropPreview]
	taskDragH       float32
	taskDragEndAt   time.Time
	taskDragX       float32
	taskDragY       float32
	taskDragGrabX   float32
	taskDragGrabY   float32
	taskDragW       float32
	// taskMovedFlash is the card that just landed, lit for a moment so the
	// eye finds it in its new stage.
	taskMovedFlash taskMovedFlash
	// taskUndo is the move the toast offers to take back.
	taskUndo                   *taskUndoState
	taskUndoSeq                int
	taskDropGroups             map[tasks.State]ui.Element
	taskCards                  map[string]ui.Element
	taskGhost                  ui.Element
	taskViewport               ui.Element
	taskScrollCancel           func()
	taskDragHint               string
	taskDragHintSeq            int
	taskSideRects              map[string]ui.Element
	taskSideDrag               taskSideDragState
	taskSideDragSig            *ui.Signal[uint64]
	taskSideDragY              *ui.Signal[float32]
	taskSideDragEndAt          time.Time
	sidebarResizeSnap          bool
	wideLayout                 bool
	sidebarNav                 sidebarState
	reorder                    reorderState
	reorderSig                 *ui.Signal[uint64]
	reorderDrag                *ui.Signal[float32]
	groupReorder               groupReorderState
	groupReorderSig            *ui.Signal[uint64]
	groupReorderY              *ui.Signal[float32]
	lensHandoff                map[string]lensHandoff
	closingSession             bool
	splittingPane              bool
	inventory                  *ui.Signal[inventoryKind]
	inventoryFilters           [inventoryCount]sidebarState
	collapsedWorkspaces        map[workspaceKey]bool
	collapsedRooms             bool
	roomSeq                    int64
	navigation                 conversationTrail
	list                       *ui.ListElement[transcriptItem, string]
	sidebarList                *ui.ListElement[sidebarItem, string]
	sidebarScrollAnchor        string
	turnAtTop                  int
	turnJump                   turnJumpState
	turnGlide                  turnGlide
	transcriptScroll           *ui.ScrollState
	md                         markdown.Options
	replyMarkdown              markdown.Options
	userMarkdown               markdown.Options
	timelineTheme              *markdown.Theme
	timelineReplyMarkdown      markdown.Options
	timelineUserMarkdown       markdown.Options
	timelinePhoneReplyMarkdown markdown.Options
	timelinePhoneUserMarkdown  markdown.Options
	folded                     map[string]bool
	quickOpen                  *ui.Signal[bool]
	quickHoverSuppressed       bool
	contentMode                int
	searching                  *ui.Signal[bool]
	query                      *ui.Signal[string]
	findMatches                []int
	findIndex                  int
	findID                     string
	locateID                   string
	locateEl                   ui.Element
	findTarget                 *resultFind
	findNotice                 string
	findOptions                findOptions
	findPulseUntil             time.Time
	findMarkdownCache          map[string]findMarkdownCacheEntry
	form                       settingsForm
	sourceRetrying             map[core.SourceID]bool
	latencyTesting             map[core.SourceID]bool
	latencyResult              map[core.SourceID]sourceLatencyTest
	connErrMu                  sync.Mutex
	connDownSince              map[core.SourceID]time.Time
	connStates                 map[core.SourceID]client.State
	connReconnectRefresh       map[core.SourceID]bool
	resumeAt                   time.Time
	resumeHealthy              map[core.SourceID]bool
	toasts                     []toast
	toastSeq                   uint64
	askDrafts                  map[string]string
	askHolders                 map[string]*ui.Signal[string]
	answerForms                map[core.AskKey]*answerForm
	answers                    map[core.AskKey]*answerState
	queueExpanded              bool
	queueDetail                *queueDetailState
	queues                     *queueOverview
	tasks                      *tasksOverview
	// chatChanges is the conversation page's Git changed-files button and
	// right-side panel. It is bound to the open session and its working tree.
	chatChanges                chatChangesState
	taskCaps                   map[core.SourceID]taskCap
	taskCapSeq                 int
	sshTaskEnvs                map[core.SourceID]tasksEnv
	confirm                    confirmState
	updates                    updateState
	updateHooks                updateHooks
	updateRoute                mirror.Route
	following                  *ui.Signal[bool]
	notified                   map[core.AskKey]bool
	noticeMu                   sync.Mutex
	noticeQueue                []core.Notice
	noticeFlushScheduled       bool
	transcriptRefreshScheduled bool
	transcriptRefreshPending   bool
	unreadLive                 map[core.SessionKey]bool
	terminalInputs             map[terminalIdentity]*terminalInputDraft
	term                       *termPane
	terms                      map[core.SessionKey]*termPane
	termLayout                 adapter.Layout
	splitDrag                  splitDragState
	splitAreas                 map[string]ui.Element
	splitSeq                   uint64
	warmTerms                  map[core.SessionKey]*warmTerm
	termOpen                   *ui.Signal[bool]
	refreshing                 *ui.Signal[bool]
	sidebarSearch              sidebarSearchState
	sidebarSearchFieldEl       *ui.TextInputElement
	focusSidebarSearchPending  bool
	findWasOpen                bool
	bodyFocus                  *ui.Signal[bool]
	bodyFocused                *ui.Signal[bool]
	tray                       *mygo.Tray
	trayTitle, trayTip         string
	draining                   map[core.SessionKey]bool
	interrupting               map[core.SessionKey]bool
	// lastDispatch is when a prompt was last sent or queued per session. It
	// arms the shared action button's short switch guard so the second click
	// of a double click on Send cannot fall through to Stop.
	lastDispatch map[core.SessionKey]time.Time
	mu           sync.Mutex
}
type Screen int

const (
	ScreenChat Screen = iota
	ScreenSettings
	ScreenTasks
)

type toast struct {
	text        string
	at          time.Time
	err         bool
	id          uint64
	uiID        string
	actionLabel string
	action      func()
	onClose     func()
}
type confirmState struct {
	action        string
	open          bool
	title         string
	body          string
	onYes         func()
	closeShortcut bool
}
type kindFieldDraft struct {
	sshRemoteAddr *ui.Signal[string]
	relayTarget   *ui.Signal[string]
}

type settingsForm struct {
	editing       *core.Source
	base          formValues
	name          *ui.Signal[string]
	kind          *ui.Signal[int]
	kinds         *ui.Signal[[]core.SourceKind]
	kindNotice    *ui.Signal[string]
	drafts        map[core.SourceKind]*kindFieldDraft
	connectionID  core.SourceID
	siblings      []core.Source
	addr          *ui.Signal[string]
	transport     *ui.Signal[int]
	sshHost       *ui.Signal[string]
	sshUser       *ui.Signal[string]
	sshPort       *ui.Signal[string]
	sshRemoteAddr *ui.Signal[string]
	sshAuth       *ui.Signal[int]
	sshKeyPath    *ui.Signal[string]
	sshKeyLabel   *ui.Signal[string]
	sshKeyPass    *ui.Signal[string]
	sshPassword   *ui.Signal[string]
	relayTarget   *ui.Signal[string]
	token         *ui.Signal[string]
	hermesToken   *ui.Signal[string]
	hermesAuth    *ui.Signal[int]
	user          *ui.Signal[string]
	pass          *ui.Signal[string]
	testing       bool
	testCancel    context.CancelFunc
	testSeq       uint64
	testMsg       string
	testErr       bool
	err           error
	// sshKeyData is a private key chosen through the picker on a phone, held
	// in memory until Save imports it into the encrypted vault. It never goes
	// into settings.json.
	sshKeyData []byte
}

type formValues struct {
	name, addr                 string
	kind, transport            int
	kinds, kindFields          string
	sshHost, sshUser, sshPort  string
	sshRemoteAddr, relayTarget string
	sshAuth                    int
	sshKeyPath                 string
	sshKeyLabel                string
	sshKeySize                 int
	sshKeyPass, sshPassword    string
	token, user, pass          string
	hermesToken                string
	hermesAuth                 int
}

func New(win *mygo.Window, settings *store.File, local *store.Local) *App {
	ctx, cancel := context.WithCancel(context.Background())
	width := SidebarWidth
	if settings != nil {
		if w := settings.Get().SidebarWidth; w > 0 {
			width = min(SidebarMaxWidth, max(SidebarMinWidth, w))
		}
	}
	dir := ""
	if local != nil && local.Path() != "" {
		dir = filepath.Dir(local.Path())
	} else if settings != nil && settings.Path() != "" {
		dir = filepath.Dir(settings.Path())
	}
	var cache *store.Cache
	if dir != "" {
		cache = store.OpenCache(dir)
	}
	a := &App{win: win, ctx: ctx, stop: cancel, settings: settings, local: local, client: client.New(), cache: cache, folded: map[string]bool{}, unreadLive: map[core.SessionKey]bool{}, askDrafts: map[string]string{}, query: ui.NewSignal(""), composer: ui.NewSignal(""), sidebarWidth: width}
	a.initSignals()
	a.restoreSidebarPreferences()
	a.restorePendingQueues()
	if win != nil {
		a.applyLook()
	}
	a.subscribeClient()
	return a
}
func (a *App) Start() {
	// A phone opens on the session list: the first row is one tap away and
	// jumping into a conversation the person did not pick hides the list they
	// came for. Desktops still open the first conversation beside the list.
	a.autoSelect = !a.phone()
	a.ensureVisibleInventory()
	s := a.settings.Get()
	sources := visibleEnabledSources(s, nil)
	seeded := a.seedCachedSources(sources)
	for _, src := range sources {
		a.addSource(a.client, src)
	}
	a.syncHistoryHosts()
	if seeded && a.autoSelect && !a.hasSel.Get() && len(a.client.Sessions()) > 0 {
		// The cached list is already on screen: open the same first row a
		// fresh list would have picked, showing its cached conversation while
		// the connection is still being made.
		a.selectFirst()
	}
	if a.settings == nil || !a.settings.Get().TasksOff {
		a.startLocalTasks()
	}
	a.syncRelay()
	a.probeTasks()
	a.discoverLocal()
	a.maybeOpenHerdrGuide()
	a.configureUpdates()
	a.startUpdateLoop()
}
func (a *App) syncRelay() {
	if a.relaySrv != nil {
		_ = a.relaySrv.Close()
		a.relaySrv = nil
	}
	a.relayErr = nil
	if a.phone() {
		// The built-in relay shares local sources; a phone has none, and
		// binding a loopback port there only wastes a listener.
		return
	}
	s := a.settings.Get()
	if !s.RelayEnabled {
		return
	}
	listen := strings.TrimSpace(s.RelayListen)
	if listen == "" {
		listen = "127.0.0.1:9443"
	}
	tok := a.secret("roost-relay", "token")
	if tok != "" {
		a.relayToken = tok
	} else if a.relayToken != "" {
		tok = a.relayToken
	} else {
		tok = relay.GenerateToken()
		a.relayToken = tok
		_ = a.secretStore().Set("roost-relay/token", []byte(tok))
		a.rememberSecret("roost-relay", "token", tok)
	}
	srv := relay.NewServer(relay.Config{ListenAddr: listen, Token: tok, Targets: a.relayTargets(s), Tasks: a.tasksRelayHandler(), History: history.NewHostHandler(history.HostHandlerConfig{Kinds: a.relayHistoryKinds, RootFor: a.relayHistoryRoot})})
	if err := srv.Start(a.ctx); err != nil {
		a.relayErr = fmt.Errorf(S("settings.relayError"), err.Error())
		return
	}
	a.relaySrv = srv
}

// relayTargets lists the local, enabled sources the built-in relay shares.
// Every source is its own target; a grouped connection defaults to the kind
// name, while legacy single sources keep their source ID. A single legacy
// alias per herdr kind keeps older remote clients working.
func (a *App) relayTargets(s store.Settings) []relay.Target {
	var out []relay.Target
	seen := map[string]bool{}
	legacy := map[string]bool{}
	counts := map[core.SourceID]int{}
	for _, src := range s.Sources {
		counts[secretOwner(src)]++
	}
	add := func(t relay.Target) {
		if t.ID == "" || t.Addr == "" || seen[t.ID] {
			return
		}
		seen[t.ID] = true
		out = append(out, t)
	}
	defaultID := func(src core.Source, kind string) string {
		if counts[secretOwner(src)] > 1 || src.ConnectionID != "" {
			return kind
		}
		return string(src.ID)
	}
	for _, src := range s.Sources {
		if !s.Enabled(src.ID) || sourceSection(s, src) != settingsLocal || !inventoryVisibleIn(s, inventoryOf(src.Kind)) {
			continue
		}
		switch src.Kind {
		case core.KindHermes:
			addr := src.Addr
			if addr == "" {
				addr = "http://127.0.0.1:9119"
			}
			// The relay proxies on behalf of remote clients, so it carries the
			// source's own Hermes credential instead of forwarding the relay token.
			add(relay.Target{ID: relayTargetID(src, defaultID(src, "hermes")), Kind: "hermes", Addr: addr, Token: a.hermesToken(src)})
		case core.KindHerdrTUI:
			addr := src.Addr
			if addr == "" {
				addr = herdrtui.Discover()
			}
			t := relay.Target{ID: relayTargetID(src, defaultID(src, "herdr-tui")), Kind: "herdr-tui", Addr: addr}
			add(t)
			if !legacy[t.Kind] {
				legacy[t.Kind] = true
				alias := t
				alias.ID = t.Kind
				add(alias)
			}
		case core.KindHerdrCore:
			addr := src.Addr
			if addr == "" {
				addr = herdrcore.Discover()
			}
			t := relay.Target{ID: relayTargetID(src, defaultID(src, "herdr-core")), Kind: "herdr-core", Addr: addr}
			add(t)
			if !legacy[t.Kind] {
				legacy[t.Kind] = true
				alias := t
				alias.ID = t.Kind
				add(alias)
			}
		}
	}
	return out
}

// updateRelayTargets refreshes a running relay when the shared sources change,
// without rebinding the listener.
func (a *App) updateRelayTargets() {
	if a.relaySrv != nil {
		a.relaySrv.SetTargets(a.relayTargets(a.settings.Get()))
	}
}
func (a *App) build(src core.Source) (adapter.Adapter, error) {
	switch src.Kind {
	case core.KindHermes:
		user, pass := a.hermesAccount(src)
		token, user, pass := hermesAuthValues(src, a.hermesToken(src), user, pass)
		cfg := hermes.Config{BaseURL: src.Addr, SourceID: src.ID, Token: token, User: user, Pass: pass}
		if src.Transport == "relay-http" && src.Addr != "" {
			cfg.BaseURL = a.relayBaseURL(src)
			cfg.RelayBase = strings.TrimRight(strings.TrimSpace(src.Addr), "/")
		} else if src.Transport == "ssh" && src.SSHHost != "" {
			// Hermes listens on loopback TCP; its default is known without
			// asking the host.
			remoteAddr, remoteKind, _, _ := sshTunnelTargets(src)
			sshCfg := a.sshConfig(src, remoteAddr, remoteKind)
			cfg.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
				return relay.DialSSHStdio(ctx, sshCfg)
			}
			cfg.FetchFile = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchSSHFile(ctx, sshCfg, path, offset, prefixHash, dst)
			}
			if cfg.BaseURL == "" {
				cfg.BaseURL = "http://127.0.0.1:9119"
			}
		} else if cfg.BaseURL == "" {
			cfg.BaseURL = "http://127.0.0.1:9119"
		}
		return hermes.New(cfg), nil
	case core.KindHerdrTUI:
		cfg := herdrtui.Config{Socket: src.Addr, SourceID: src.ID, Local: src.Transport == ""}
		if src.Transport == "ssh" && src.SSHHost != "" {
			// An empty path asks the remote host for its default socket,
			// the way herdr's own discovery does.
			remoteAddr, remoteKind, terminalAddr, terminalKind := sshTunnelTargets(src)
			sshCfg := a.sshConfig(src, remoteAddr, remoteKind)
			rpcSSH := sshCfg
			rpcSSH.Prewarm = true
			cfg.Dial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialSSHStdio(ctx, rpcSSH)
			}
			cfg.FetchFile = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchSSHFile(ctx, sshCfg, path, offset, prefixHash, dst)
			}
			cfg.FetchFileMeta = func(ctx context.Context, path string, offset int64, prefixHash string, knownMod int64, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchSSHFileKnown(ctx, sshCfg, path, offset, prefixHash, knownMod, dst)
			}
			cfg.FetchFileTail = func(ctx context.Context, path string, maxBytes int64, dst io.Writer) (int64, int64, error) {
				return relay.FetchSSHFileTail(ctx, sshCfg, path, maxBytes, dst)
			}
			cfg.Branch = func(ctx context.Context, dir string) (string, bool, error) {
				return relay.FetchSSHBranch(ctx, sshCfg, dir)
			}
			cfg.ResolveSession = func(ctx context.Context, agent, id, cwd string) (string, bool, error) {
				return relay.ResolveSSHSessionFile(ctx, sshCfg, agent, id, cwd)
			}
			cfg.Upload = func(ctx context.Context, name string, data []byte) (string, error) {
				return relay.UploadSSHFile(ctx, sshCfg, name, data)
			}
			if terminalAddr != "" || terminalKind != "" {
				terminalSSH := a.sshConfig(src, terminalAddr, terminalKind)
				cfg.TerminalDial = func(ctx context.Context) (net.Conn, error) {
					return relay.DialSSHStdio(ctx, terminalSSH)
				}
			}
		} else if src.Transport == "relay-http" && src.Addr != "" {
			token := a.secret(secretOwner(src), "token")
			targetID := a.relayTargetFor(src, "herdr-tui")
			cfg.Dial = relay.DialRPCStreamMux(src.Addr, token, targetID)
			cfg.TerminalDial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialBinaryStream(ctx, src.Addr, token, targetID, "")
			}
			cfg.FetchFile = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchRelayFile(ctx, src.Addr, token, targetID, path, offset, prefixHash, dst)
			}
			cfg.FetchFileMeta = func(ctx context.Context, path string, offset int64, prefixHash string, knownMod int64, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchRelayFileKnown(ctx, src.Addr, token, targetID, path, offset, prefixHash, knownMod, dst)
			}
			cfg.FetchFileTail = func(ctx context.Context, path string, maxBytes int64, dst io.Writer) (int64, int64, error) {
				return relay.FetchRelayFileTail(ctx, src.Addr, token, targetID, path, maxBytes, dst)
			}
			cfg.Upload = func(ctx context.Context, name string, data []byte) (string, error) {
				return relay.UploadRelayFile(ctx, src.Addr, token, targetID, name, data)
			}
		}
		return herdrtui.New(cfg), nil
	case core.KindHerdrCore:
		cfg := herdrcore.Config{Socket: src.Addr, SourceID: src.ID}
		if src.Transport == "ssh" && src.SSHHost != "" {
			remoteAddr, remoteKind, _, _ := sshTunnelTargets(src)
			sshCfg := a.sshConfig(src, remoteAddr, remoteKind)
			rpcSSH := sshCfg
			rpcSSH.Prewarm = true
			cfg.Dial = func(ctx context.Context) (net.Conn, error) {
				return relay.DialSSHStdio(ctx, rpcSSH)
			}
			cfg.FetchFile = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchSSHFile(ctx, sshCfg, path, offset, prefixHash, dst)
			}
			cfg.Upload = func(ctx context.Context, name string, data []byte) (string, error) {
				return relay.UploadSSHFile(ctx, sshCfg, name, data)
			}
		} else if src.Transport == "relay-http" && src.Addr != "" {
			token := a.secret(secretOwner(src), "token")
			targetID := a.relayTargetFor(src, "herdr-core")
			cfg.Dial = relay.DialRPCStreamMux(src.Addr, token, targetID)
			cfg.FetchFile = func(ctx context.Context, path string, offset int64, prefixHash string, dst io.Writer) (int64, int64, string, error) {
				return relay.FetchRelayFile(ctx, src.Addr, token, targetID, path, offset, prefixHash, dst)
			}
			cfg.Upload = func(ctx context.Context, name string, data []byte) (string, error) {
				return relay.UploadRelayFile(ctx, src.Addr, token, targetID, name, data)
			}
		}
		return herdrcore.New(cfg), nil
	case core.KindACP:
		return acp.New(acp.Config{Socket: src.Addr, SourceID: src.ID}), nil
	case core.KindHistory:
		return a.buildRemoteHistory(src)
	case core.KindPi:
		return history.New(history.Config{Kind: history.Pi, Root: src.Addr, SourceID: src.ID}), nil
	case core.KindCodex:
		return history.New(history.Config{Kind: history.Codex, Root: src.Addr, SourceID: src.ID}), nil
	case core.KindClaude:
		return history.New(history.Config{Kind: history.Claude, Root: src.Addr, SourceID: src.ID}), nil
	case core.KindDSH:
		return history.New(history.Config{Kind: history.DSH, Root: src.Addr, SourceID: src.ID}), nil
	}
	return nil, &adapter.Unsupported{What: string(src.Kind)}
}

// relayTargetFor picks the relay target a remote source dials for one kind.
// An explicit legacy RelayTarget wins; otherwise the relay's own target list
// is discovered and cached briefly, and any failure falls back to the kind
// name, the alias a built-in relay registers for its first target.
func (a *App) relayTargetFor(src core.Source, kind string) string {
	if t := strings.TrimSpace(src.RelayTarget); t != "" {
		return t
	}
	addr := strings.TrimRight(strings.TrimSpace(src.Addr), "/")
	token := a.secret(secretOwner(src), "token")
	key := addr + "|" + token + "|" + kind
	type cachedTarget struct {
		id  string
		exp time.Time
	}
	if v, ok := a.relayTargetsCache.Load(key); ok {
		if c, ok := v.(cachedTarget); ok && time.Now().Before(c.exp) {
			if c.id != "" {
				return c.id
			}
			return kind
		}
	}
	if addr != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		targets, err := relay.DiscoverTargets(ctx, addr, token)
		cancel()
		if err == nil {
			id := relay.PickTargetID(targets, kind)
			a.relayTargetsCache.Store(key, cachedTarget{id: id, exp: time.Now().Add(60 * time.Second)})
			if id != "" {
				return id
			}
			return kind
		}
	}
	return kind
}

// secretOwner names the credential owner of a source: all siblings of one
// connection share the same credentials, while legacy sources use their ID.
func secretOwner(src core.Source) core.SourceID {
	if src.ConnectionID != "" {
		return core.SourceID(src.ConnectionID)
	}
	return src.ID
}

// hermesToken is the Hermes credential of a source, separate from the Roost
// relay token other transports dial with. Legacy sources stored it under
// "token", so an unset auth mode still falls back to that key.
func (a *App) hermesToken(src core.Source) string {
	if tok := a.secret(secretOwner(src), "hermes-token"); tok != "" {
		return tok
	}
	if src.HermesAuth == "" {
		return a.secret(secretOwner(src), "token")
	}
	return ""
}

// hermesAccount is the stored Hermes account login of a source.
func (a *App) hermesAccount(src core.Source) (user, pass string) {
	owner := secretOwner(src)
	return a.secret(owner, "user"), a.secret(owner, "pass")
}

// hermesAuthValues picks the credential pair a Hermes adapter uses for the
// declared auth mode. An unset mode keeps the old rule: a token wins over an
// account login.
func hermesAuthValues(src core.Source, token, user, pass string) (string, string, string) {
	switch src.HermesAuth {
	case "account":
		return "", user, pass
	case "token":
		return token, "", ""
	}
	if token != "" {
		return token, "", ""
	}
	return "", user, pass
}

// secret returns a stored credential, reading the system keychain at most
// once per key for the lifetime of this window. macOS asks the person to
// authorise each keychain item a rebuilt app touches; caching keeps one visit
// from prompting for the same item again and lets startup read only the
// credentials the connection actually needs.
func (a *App) secret(id core.SourceID, field string) string {
	key := string(id) + "/" + field
	a.secretMu.Lock()
	if value, ok := a.secretCache[key]; ok {
		a.secretMu.Unlock()
		return value
	}
	a.secretMu.Unlock()
	value := ""
	if b, err := a.secretStore().Get(key); err == nil {
		value = string(b)
	}
	a.secretMu.Lock()
	if a.secretCache == nil {
		a.secretCache = map[string]string{}
	}
	a.secretCache[key] = value
	a.secretMu.Unlock()
	return value
}

// rememberSecret records a credential this window just wrote, so the rest of
// the session sees it without going back to the keychain.
func (a *App) rememberSecret(id core.SourceID, field, value string) {
	if value == "" {
		return
	}
	a.secretMu.Lock()
	if a.secretCache == nil {
		a.secretCache = map[string]string{}
	}
	a.secretCache[string(id)+"/"+field] = value
	a.secretMu.Unlock()
}

// forgetSecrets drops cached credentials for one source after they were
// removed or rewritten elsewhere.
func (a *App) forgetSecrets(id core.SourceID) {
	prefix := string(id) + "/"
	a.secretMu.Lock()
	for key := range a.secretCache {
		if strings.HasPrefix(key, prefix) {
			delete(a.secretCache, key)
		}
	}
	a.secretMu.Unlock()
}

// sshConfig is the SSH tunnel described by src, with the credential that lives
// in the system keychain. The auth method is part of the saved source, the
// secrets are not.
func (a *App) sshConfig(src core.Source, remoteAddr, remoteKind string) relay.SSHConfig {
	cfg := relay.SSHConfig{
		Host: src.SSHHost, User: src.SSHUser, Port: src.SSHPort, RemoteAddr: remoteAddr, RemoteKind: remoteKind,
		Auth: src.SSHAuth, KeyPath: src.SSHKeyPath,
	}
	// Read only the credential the chosen method uses. Agent auth touches no
	// keychain item at all, and key auth never reads the password field.
	switch src.SSHAuth {
	case "password":
		cfg.Password = a.secret(secretOwner(src), "sshpass")
	case "key":
		cfg.KeyPassphrase = a.secret(secretOwner(src), "sshkeypass")
		if src.SSHKeyStored {
			if data, err := a.keyVault().load(secretOwner(src)); err == nil {
				cfg.KeyData = data
				cfg.KeyPath = ""
			} else {
				cfg.KeyPath = ""
			}
		}
	}
	return cfg
}
func (a *App) Close() {
	if a.draftSaveTimer != nil {
		a.draftSaveTimer.Stop()
		a.draftSaveTimer = nil
		_ = a.persistDraft()
	}
	a.flushCache()
	a.flushLocal()
	a.stopDiscovery()
	if a.relaySrv != nil {
		_ = a.relaySrv.Close()
		a.relaySrv = nil
	}
	a.suspendLocalTasksOnQuit()
	if a.term != nil && a.term.cancel != nil {
		a.term.cancel()
	}
	if a.stop != nil {
		a.stop()
	}
	if a.client != nil {
		a.client.Close()
	}
	a.closeWarmTerms()
	for _, t := range a.terms {
		if t != nil {
			a.closeTermPane(t)
		}
	}
	if a.term != nil {
		if cur, ok := a.terms[a.term.key]; !ok || cur != a.term {
			a.closeTermPane(a.term)
		}
	}
}
func (a *App) selectFirst() bool {
	sessions := a.client.Sessions()
	if len(sessions) == 0 {
		return false
	}
	if a.hasSel.Get() {
		return true
	}
	for _, item := range a.sidebarItems() {
		if !item.header {
			a.open(item.row.Session.Key())
			return true
		}
	}
	return false
}
func (a *App) showSessionList() {
	if a.blockQueueEditNavigation() {
		return
	}
	a.tapHaptic()
	if a.mobileDrawer != nil {
		a.mobileDrawer.Set(false)
	}
	if a.mobileDeckStage != nil {
		a.mobileDeckStage.Set(false)
	}
	if a.routeOpen != nil {
		a.routeOpen.Set(false)
	}
	a.resetRoutePicker()
	if !a.persistDraft() {
		a.toastErr(S("composer.switchBlocked"))
		return
	}
	if a.term != nil {
		a.closeTerminal()
	}
	a.saveReading()
	a.hasSel.Set(false)
	a.resetChatChanges()
	a.syncHistoryHosts()
	a.refresh()
}
func (a *App) open(k core.SessionKey) {
	if a.blockQueueEditNavigation() {
		return
	}
	a.tapHaptic()
	a.dismissMobileDrawerForNavigation()
	if a.routeOpen != nil {
		a.routeOpen.Set(false)
	}
	a.resetRoutePicker()
	a.requestReveal = nil
	a.requestPanel = nil
	a.renamePanel = nil
	a.shortcutPanel = nil
	a.locateID = ""
	a.locateEl = ui.Element{}
	a.closeQueues()
	if a.hasSel.Get() && a.selected.Get() == k {
		if a.unreadOf(k) > 0 {
			a.clearUnread(k)
			a.refresh()
		}
		if session, ok := a.session(); ok {
			a.selectSessionInventory(session)
			if session.TerminalOnly {
				a.openTerminal()
			}
		}
		return
	}
	// Another pane of the screen already open is a focus move, not a new
	// terminal: clicking a sibling row keeps the split screen and focuses it.
	if t, ok := a.termInScreen(k); ok && a.originalTerminalVisible() {
		a.focusTermPane(t)
		return
	}
	if _, isRoom := core.RoomIDOf(k); isRoom {
		a.openRoom(k)
		return
	}
	if !a.persistDraft() {
		a.toastErr(S("composer.switchBlocked"))
		return
	}
	if a.term != nil {
		if a.term.original {
			a.stashTerminal()
		} else {
			a.closeTerminal()
		}
	}
	a.saveReading()
	if a.hasSel.Get() && a.selected.Peek() != k {
		a.rememberTranscript(a.selected.Peek())
	}
	returning := a.navigation.visited(k)
	if len(a.navigation.keys) == 0 {
		a.navigation.record(a.selected.Get())
	}
	a.navigation.record(k)
	// Follow the end only when the session was read at its end: a saved
	// reading position must survive the rebuild the selection causes.
	a.following.Set(a.local.Get(k).Follow || a.local.Get(k).ScrollID == "")
	// Switching pages is local state and must land before any remote read:
	// the terminal or agent page appears now, then its screen/transcript (and
	// any login inside that read) continues off the UI thread.
	a.selected.Set(k)
	a.hasSel.Set(true)
	if session, ok := a.session(); ok {
		a.selectSessionInventory(session)
		a.syncChatChangesSession(session, true)
	} else {
		a.syncChatChangesSession(core.Session{}, false)
	}
	a.autoSelect = false
	a.clearUnread(k)
	a.restoreDraft(k)
	a.transcript.Set(nil)
	a.transcriptMore.Set(false)
	a.transcriptOlder.Set(false)
	a.transcriptHistoryFull.Set(false)
	a.historyCursor.Set("")
	cached, hasCache := a.cachedTranscript(k)
	if hasCache {
		a.transcript.Set(cached.events)
		a.transcriptMore.Set(cached.more)
		a.historyCursor.Set(cached.cursor)
	}
	a.clearPreview()
	a.turnAtTop = 0
	a.turnJump = turnJumpState{}
	a.turnGlide = turnGlide{}
	// The list is remade with the selection and binds the window's scroll
	// state, so the state stays: replacing it here would leave the new list
	// tracking a state nobody reads, with no offset at all.
	a.closeFindQuiet()
	a.contentMode = 0
	a.queueExpanded = false
	a.queueBacklogExpanded = false
	a.queueDetail = nil
	a.loading.Set(true)
	a.loadingQuiet = hasCache
	a.loadErr.Set(nil)
	a.restoreOnLoad = returning
	a.readingTarget, a.hasPendingScrollID = -1, false
	if !returning {
		// Opening a conversation shows what it says now: a saved reading
		// place is where returning to it goes, not where it opens.
		a.following.Set(true)
	}
	if a.terminalOnly() {
		if a.loadCancel != nil {
			a.loadCancel()
			a.loadCancel = nil
		}
		a.loadSeq++
		a.loading.Set(false)
		a.loadingQuiet = false
		a.restoreOnLoad = false
		a.openTerminal()
	} else if hasCache && a.revisitCacheFresh(k, cached) {
		// A remote conversation visited a moment ago is already on screen.
		// Keep it without paying for another SSH round trip; a later visit or
		// any live change still reloads it at the normal cadence.
		if a.loadCancel != nil {
			a.loadCancel()
			a.loadCancel = nil
		}
		a.loadSeq++
		a.loading.Set(false)
		a.loadingQuiet = false
		if a.restoreOnLoad {
			a.restoreReading(k)
			a.restoreOnLoad = false
		}
	} else {
		a.load(k)
	}
	if conn, ok := a.client.Conn(k.Source); ok {
		if reader, ok := conn.Adapter.(adapter.UsageReader); ok {
			go reader.ReadUsage(a.ctx, k.ID)
		}
	}
	a.fetchCommands(k)
	a.syncHistoryHosts()
	a.refresh()
}

// focusActiveInput hands the keyboard to the right pane after a choice in the
// session list: the terminal grid when a terminal is showing, the composer when
// the conversation can take a reply, or the transcript body otherwise. A list
// row is focusable; without this a click leaves focus on the row and typed keys
// never reach the pane.
func (a *App) focusActiveInput() {
	if a.termOpen.Get() && a.term != nil {
		a.term.focusGrid = true
		a.refresh()
		return
	}
	if s, ok := a.session(); ok {
		if a.capsOf(s.Key()).Has(core.CapSend) || !a.connected(s.Key()) {
			a.composerFocus.Set(true)
		} else {
			a.bodyFocus.Set(true)
		}
		a.refresh()
		return
	}
	if a.hasSel.Peek() {
		a.bodyFocus.Set(true)
		a.refresh()
	}
}
func (a *App) openRoom(k core.SessionKey) {
	room, ok := a.client.Room(k)
	if !ok {
		return
	}
	a.dismissMobileDrawerForNavigation()
	a.requestReveal = nil
	a.requestPanel = nil
	a.renamePanel = nil
	a.shortcutPanel = nil
	a.locateID = ""
	a.locateEl = ui.Element{}
	a.closeQueues()
	if a.term != nil {
		if a.term.original {
			a.stashTerminal()
		} else {
			a.closeTerminal()
		}
	}
	a.saveReading()
	if len(a.navigation.keys) == 0 {
		a.navigation.record(a.selected.Get())
	}
	a.navigation.record(k)
	// Follow the end only when the session was read at its end: a saved
	// reading position must survive the rebuild the selection causes.
	a.following.Set(a.local.Get(k).Follow || a.local.Get(k).ScrollID == "")
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.syncChatChangesSession(core.Session{}, false)
	a.autoSelect = false
	if conn, ok := a.client.Conn(room.Source); ok {
		a.inventory.Set(inventoryOf(conn.Source.Kind))
	}
	a.transcript.Set(nil)
	a.transcriptMore.Set(false)
	a.transcriptOlder.Set(false)
	a.transcriptHistoryFull.Set(false)
	a.historyCursor.Set("")
	if cached, ok := a.cachedTranscript(k); ok {
		a.transcript.Set(cached.events)
	}
	a.clearPreview()
	a.turnAtTop = 0
	a.turnJump = turnJumpState{}
	a.turnGlide = turnGlide{}
	// The list is remade with the selection and binds the window's scroll
	// state, so the state stays: replacing it here would leave the new list
	// tracking a state nobody reads, with no offset at all.
	a.closeFindQuiet()
	a.contentMode = 0
	a.queueExpanded = false
	a.queueBacklogExpanded = false
	a.queueDetail = nil
	a.loading.Set(true)
	a.loadErr.Set(nil)
	a.restoreOnLoad = true
	a.readingTarget, a.hasPendingScrollID = -1, false
	a.composerOverlayHeight.Set(0)
	a.roomSeq = room.LatestSeq
	a.loadRoom(k)
	a.refresh()
}
func (a *App) load(k core.SessionKey) {
	if !a.hasSel.Get() || a.selected.Get() != k {
		return
	}
	// The read is on its way the moment it is asked for, and the view has
	// to know that from here: a caller that starts one and waits on
	// loading would otherwise see the state before the read.
	a.loading.Set(true)
	if a.loadCancel != nil {
		a.loadCancel()
		a.loadCancel = nil
	}
	a.loadSeq++
	seq, cl := a.loadSeq, a.client
	previewVersion, previewDone := a.previewVersion, a.previewDone.Get()
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	a.loadCancel = cancel
	go func() {
		defer cancel()
		page, err := cl.TranscriptPage(ctx, k, "", 200)
		a.update(func() {
			if a.client != cl || a.selected.Peek() != k || !a.hasSel.Peek() || a.loadSeq != seq {
				return
			}
			a.loadCancel = nil
			a.loading.Set(false)
			a.loadingQuiet = false
			if err != nil {
				a.loadErr.Set(err)
				if a.findTarget != nil {
					a.findTarget = nil
					a.findNotice = "search.historyFailed"
				}
				return
			}
			a.loadErr.Set(nil)
			if a.findNotice == "search.historyFailed" {
				a.findNotice = ""
			}
			if page.TokenUsage != nil && !page.TokenUsage.Empty() {
				if cur, ok := a.client.Session(k); ok && (cur.TokenUsage == nil || cur.TokenUsage.Empty()) {
					usage := *page.TokenUsage
					a.applySessionFields(k, func(s *core.Session) { s.TokenUsage = &usage })
				}
			}
			a.applySentAttachments(k, page.Events)
			page.Events = projectAttachmentRefs(page.Events)
			a.settleSent(k, page.Events)
			loadedOlder := a.transcriptHistoryFull.Peek()
			if loadedOlder {
				a.transcript.Set(mergeTranscriptSnapshot(a.transcript.Get(), page.Events))
			} else {
				if len(a.transcript.Peek()) != len(page.Events) || !sameTranscriptTail(a.transcript.Peek(), page.Events) {
					a.transcript.Set(append([]core.Event(nil), page.Events...))
				}
				a.transcriptMore.Set(page.HasMore && page.Cursor != "")
				a.historyCursor.Set(page.Cursor)
			}
			a.transcriptOlder.Set(false)
			a.rememberTranscript(k)
			a.reindexFind()
			if previewDone && a.previewDone.Get() && previewVersion == a.previewVersion {
				a.clearPreview()
			}
			if a.restoreOnLoad {
				a.restoreReading(k)
				a.restoreOnLoad = false
			}
			a.finishResultFind()
			if a.transcriptRefreshPending {
				a.transcriptRefreshPending = false
				a.scheduleTranscriptRefresh()
			}
			a.releaseQueues()
		})
	}()
}
func (a *App) loadOlderTranscript() {
	if !a.hasSel.Get() || !a.transcriptMore.Get() || a.transcriptOlder.Get() || a.loading.Get() || a.historyCursor.Get() == "" {
		return
	}
	k, seq, cl, cursor := a.selected.Get(), a.loadSeq, a.client, a.historyCursor.Get()
	a.transcriptOlder.Set(true)
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		page, err := cl.TranscriptPage(ctx, k, cursor, 200)
		a.update(func() {
			if a.client != cl || a.selected.Get() != k || !a.hasSel.Get() || a.loadSeq != seq {
				if a.selected.Get() == k && a.hasSel.Get() {
					a.transcriptOlder.Set(false)
				}
				return
			}
			a.transcriptOlder.Set(false)
			if err != nil {
				a.loadErr.Set(err)
				a.refresh()
				return
			}
			a.loadErr.Set(nil)
			if len(page.Events) > 0 {
				a.holdPlace()
				seen := make(map[string]bool, len(a.transcript.Get()))
				for _, ev := range a.transcript.Get() {
					seen[ev.ID] = true
				}
				var prepend []core.Event
				for _, ev := range projectAttachmentRefs(page.Events) {
					if !seen[ev.ID] {
						prepend = append(prepend, ev)
					}
				}
				if len(page.Events) > 0 {
					a.transcriptHistoryFull.Set(true)
				}
				a.transcript.Set(append(prepend, a.transcript.Get()...))
				a.reindexFind()
			}
			nextCursor := page.Cursor
			if len(page.Events) == 0 || nextCursor == "" || nextCursor == cursor {
				a.transcriptMore.Set(false)
			} else {
				a.transcriptMore.Set(page.HasMore)
			}
			a.historyCursor.Set(nextCursor)
			pending := a.transcriptRefreshPending
			a.transcriptRefreshPending = false
			a.refresh()
			if pending {
				a.scheduleTranscriptRefresh()
			}
		})
	}()
}
func (a *App) refreshTranscript() {
	if !a.hasSel.Get() || a.terminalOnly() {
		return
	}
	// A terminal can produce many history notices per second. Read its
	// hidden chat just once when the user switches back.
	if a.originalTerminalVisible() && a.term.key == a.selected.Peek() {
		a.term.historyDirty = true
		return
	}
	if a.loadCancel != nil || a.transcriptOlder.Get() {
		a.transcriptRefreshPending = true
		return
	}
	a.loadingQuiet = false
	a.requestChatChangesRefresh()
	a.load(a.selected.Get())
}
func mergeTranscriptSnapshot(existing, latest []core.Event) []core.Event {
	if len(existing) == 0 {
		return append([]core.Event(nil), latest...)
	}
	if len(latest) == 0 {
		return existing
	}
	if sameTranscriptTail(existing, latest) {
		return existing
	}
	latestIDs := make(map[string]bool, len(latest))
	for _, event := range latest {
		if event.ID != "" {
			latestIDs[event.ID] = true
		}
	}
	out := make([]core.Event, 0, len(existing)+len(latest))
	for _, event := range existing {
		if event.ID == "" || !latestIDs[event.ID] {
			out = append(out, event)
		}
	}
	out = append(out, latest...)
	return out
}
func sameTranscriptTail(existing, latest []core.Event) bool {
	if len(latest) > len(existing) {
		return false
	}
	tail := existing[len(existing)-len(latest):]
	for i := range latest {
		if !sameEvent(tail[i], latest[i]) {
			return false
		}
	}
	return true
}
func sameEvent(a, b core.Event) bool {
	return a.ID == b.ID && a.Text == b.Text && a.Kind == b.Kind && a.Role == b.Role && a.Tool == b.Tool && a.Title == b.Title && a.ToolCallID == b.ToolCallID && a.Output == b.Output && a.ToolStatus == b.ToolStatus && a.ChildID == b.ChildID && a.Model == b.Model && a.Provider == b.Provider && a.Streaming == b.Streaming && a.Truncated == b.Truncated && a.At.Equal(b.At) && (a.Tokens == b.Tokens || a.Tokens != nil && b.Tokens != nil && *a.Tokens == *b.Tokens) && (len(a.Questions) == 0 && len(b.Questions) == 0 || reflect.DeepEqual(a.Questions, b.Questions)) && (len(a.Attachments) == 0 && len(b.Attachments) == 0 || reflect.DeepEqual(a.Attachments, b.Attachments))
}
func (a *App) scheduleTranscriptRefresh() {
	if !a.hasSel.Get() || a.terminalOnly() {
		return
	}
	if a.win == nil {
		a.refreshTranscript()
		return
	}
	if a.transcriptRefreshScheduled {
		return
	}
	a.transcriptRefreshScheduled = true
	time.AfterFunc(50*time.Millisecond, func() {
		a.update(func() {
			a.transcriptRefreshScheduled = false
			a.refreshTranscript()
		})
	})
}
func (a *App) subscribeClient() {
	a.connErrMu.Lock()
	a.connStates = nil
	a.connReconnectRefresh = nil
	a.connErrMu.Unlock()
	a.client.OnStateChange(func() {
		a.update(func() {
			reconnected := a.trackConnStates()
			for _, id := range reconnected {
				a.refreshAfterReconnect(id)
			}
			a.markConnRefreshed(reconnected)
			a.bump()
			a.pumpQueues()
		})
	})
	cl := a.client
	cl.Subscribe(func(n core.Notice) {
		if a.client == cl {
			a.enqueueNotice(n)
		}
	})
}
func (a *App) onNotice(n core.Notice) {
	a.enqueueNotice(n)
}
func (a *App) enqueueNotice(n core.Notice) {
	if a.win == nil {
		// Without a window there is no frame to drain a queue on, and a
		// notice arrives on the client's goroutine: applying it there would
		// rebuild the view outside a frame, where elements cannot be made.
		// It is queued, and the drain is posted to the view's context, so
		// the next frame runs it on the UI side before anything is built.
		a.update(func() {
			a.applyNotice(n)
		})
		// The drain is posted whether or not the queue was empty: other
		// work in it does not bring the head that runs the notices, and a
		// notice left for a later frame is a window that does not know.
		if c := a.viewCtx.Load(); c != nil {
			c.Post(func() { a.drainPending() })
		}
		return
	}
	a.noticeMu.Lock()
	a.noticeQueue = append(a.noticeQueue, n)
	if a.noticeFlushScheduled {
		a.noticeMu.Unlock()
		return
	}
	a.noticeFlushScheduled = true
	a.noticeMu.Unlock()
	time.AfterFunc(16*time.Millisecond, func() {
		a.update(func() {
			a.flushNotices()
		})
	})
}
func coalesceStreamNotices(in []core.Notice) []core.Notice {
	if len(in) < 2 {
		return in
	}
	out := make([]core.Notice, 0, len(in))
	for _, n := range in {
		if n.Event != nil && n.Event.Streaming && n.Event.Text != "" && len(out) > 0 {
			last := &out[len(out)-1]
			if last.Source == n.Source && last.Session == n.Session && last.Status == "" && last.Event != nil && last.Event.Streaming && last.Event.Kind == n.Event.Kind && last.Event.Role == n.Event.Role {
				last.Event.Text += n.Event.Text
				last.Event.ID = n.Event.ID
				continue
			}
		}
		if n.TranscriptChanged && n.Event == nil && n.Status == "" && len(out) > 0 {
			last := out[len(out)-1]
			if last.Source == n.Source && last.Session == n.Session && last.TranscriptChanged && last.Event == nil && last.Status == "" {
				continue
			}
		}
		out = append(out, n)
	}
	return out
}

// noticeFlushBudget bounds how many notices one UI turn applies. A remote
// stream reconnecting or catching up can queue hundreds of events; draining
// all of them in one turn starves input and leaves the page frozen until the
// burst ends. The rest stays queued for the next short turn.
const noticeFlushBudget = 64

func (a *App) flushNotices() {
	a.noticeMu.Lock()
	q := a.noticeQueue
	a.noticeQueue = nil
	a.noticeFlushScheduled = false
	a.noticeMu.Unlock()
	notices := coalesceStreamNotices(q)
	if len(notices) > noticeFlushBudget {
		rest := append([]core.Notice(nil), notices[noticeFlushBudget:]...)
		notices = notices[:noticeFlushBudget]
		a.noticeMu.Lock()
		a.noticeQueue = append(rest, a.noticeQueue...)
		if a.win != nil {
			a.noticeFlushScheduled = true
			a.noticeMu.Unlock()
			time.AfterFunc(2*time.Millisecond, func() {
				a.update(func() {
					a.flushNotices()
				})
			})
		} else {
			a.noticeMu.Unlock()
		}
	}
	for _, n := range notices {
		a.applyNotice(n)
	}
}
func (a *App) applyNotice(n core.Notice) {
	reconnected := a.trackConnStates()
	for _, id := range reconnected {
		a.refreshAfterReconnect(id)
	}
	skipOpenRefresh := false
	if n.Session == "" && n.Err == "" && n.Source != "" {
		skipOpenRefresh = containsSourceID(reconnected, n.Source) || a.takeConnRefreshed(n.Source)
	}
	if n.Unchanged && n.Session == "" && n.Err == "" {
		// A reconciliation poll confirmed the list is identical; there is no
		// transcript or terminal read to schedule.
		return
	}
	if n.RoomsChanged {
		if a.hasSel.Get() {
			if _, isRoom := core.RoomIDOf(a.selected.Get()); isRoom {
				if room, ok := a.client.Room(a.selected.Get()); ok && room.LatestSeq > a.roomSeq {
					a.roomSeq = room.LatestSeq
					a.loadRoom(a.selected.Get())
				}
			}
		}
		a.refresh()
		return
	}
	a.observeAnswerForms(n)
	if n.Removed && n.Session != "" {
		k := core.SessionKey{Source: n.Source, ID: n.Session}
		a.forgetCachedSession(k)
		a.clearUnread(k)
	} else if n.Source != "" && n.Err == "" && (n.Session == "" || n.SessionInfo != nil) {
		// A detached source's empty notice must not wipe the cache that lets
		// it paint instantly when it is selected again. A still-connected
		// source with an empty list really did lose its sessions.
		if _, live := a.client.Conn(n.Source); live || len(a.client.SessionsOf(n.Source)) > 0 {
			a.rememberSourceSessions(n.Source)
		}
	}
	if a.autoSelect && !a.hasSel.Get() {
		if !a.selectFirst() {
			if sessions := a.client.Sessions(); len(sessions) > 0 {
				a.setInventory(a.sessionInventoryKind(sessions[0]))
				a.selectFirst()
			}
		}
	}
	if a.hasSel.Get() && n.Source == a.selected.Get().Source && n.Session == a.selected.Get().ID && n.Event == nil && n.Status == core.StatusWorking {
		a.clearPreview()
	}
	if n.Event != nil && a.hasSel.Get() && n.Source == a.selected.Get().Source && n.Session == a.selected.Get().ID {
		a.mergeEventLocked(*n.Event)
	} else if n.Event != nil && n.Session != "" {
		if n.Event.Kind == core.EventMessage || n.Event.Kind == core.EventTool {
			key := core.SessionKey{Source: n.Source, ID: n.Session}
			if a.unreadLive == nil {
				a.unreadLive = map[core.SessionKey]bool{}
			}
			if n.Event.Streaming {
				if !a.unreadLive[key] {
					a.markUnread(key)
					a.unreadLive[key] = true
				}
			} else if a.unreadLive[key] {
				delete(a.unreadLive, key)
			} else {
				a.markUnread(key)
			}
		}
	}
	if n.Status == core.StatusDone || n.Status == core.StatusIdle {
		delete(a.unreadLive, core.SessionKey{Source: n.Source, ID: n.Session})
	}
	if a.hasSel.Get() && n.Source == a.selected.Get().Source {
		if n.Message != "" && n.Session == a.selected.Get().ID {
			a.toast(n.Message)
		}
		if n.Err != "" {
			a.clearPreview()
			if a.loadCancel != nil {
				a.loadCancel()
				a.loadCancel = nil
			}
			a.loadSeq++
			a.loading.Set(false)
			a.transcriptOlder.Set(false)
			a.loadErr.Set(errors.New(n.Err))
		}
		if n.Session == "" && n.Err == "" && !skipOpenRefresh {
			if a.originalTerminalVisible() {
				// Every tile of a split screen that has no live stream is read
				// again, not just the focused one.
				read := false
				for _, t := range a.terms {
					if t.native == nil || !t.native.live.Load() {
						a.readTerminalPane(t)
						read = true
					}
				}
				if !read && len(a.terms) == 0 {
					a.readTerminal()
				}
			} else if s, ok := a.session(); ok && s.TerminalOnly && !a.originalTerminalVisible() {
				a.openTerminal()
			}
			a.refreshTranscript()
		}
		if n.Session == a.selected.Get().ID && (n.Status == core.StatusDone || n.Status == core.StatusIdle) {
			a.finishStream()
		}
		if n.Session == a.selected.Get().ID && n.TranscriptChanged {
			a.scheduleTranscriptRefresh()
		}
	}
	if n.Ask != nil {
		a.notify(*n.Ask)
	}
	a.pumpQueues()
	a.setBadge()
}
func (a *App) finishStream() {
	if a.preview.Get() != nil {
		a.preview.Get().Streaming = false
		a.previewDone.Set(true)
		a.previewVersion++
	}
}
func (a *App) clearPreview() {
	a.preview.Set(nil)
	a.previewDone.Set(false)
	a.previewVersion++
}

// ResumeConnections is what a phone or laptop does when it returns to the
// foreground or regains a network: connections waiting on backoff retry at
// once, and established ones re-read their lists instead of trusting sockets
// the system may have torn down while the app was away.
func (a *App) ResumeConnections() {
	if a == nil || a.client == nil {
		return
	}
	now := time.Now()
	a.connErrMu.Lock()
	a.resumeAt = now
	a.resumeHealthy = map[core.SourceID]bool{}
	for _, conn := range a.client.Conns() {
		if conn.State == client.StateConnected {
			a.resumeHealthy[conn.Source.ID] = true
		}
	}
	a.connErrMu.Unlock()
	// Once the return quiet ends, repaint so a link that did not recover shows
	// its error instead of staying hidden.
	a.scheduleConnTroubleReveal(connResumeQuiet)
	a.client.Wake()
	// Foreground and network-change callbacks often arrive in a burst; one
	// refresh per window is enough, and the rest would multiply list calls on
	// every remote source.
	a.resumeMu.Lock()
	if !a.lastResume.IsZero() && time.Since(a.lastResume) < 1500*time.Millisecond {
		a.resumeMu.Unlock()
		return
	}
	a.lastResume = time.Now()
	a.resumeMu.Unlock()
	a.client.ResumeLatency()
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	// A resumed phone or laptop can be holding a half-open SSH connection or
	// relay socket that will not report an error until a full request timeout.
	// Probe those links first, sizing each probe from its recent RTT, so dead
	// ones are replaced by fresh dials before the refresh reads run.
	go func() {
		var probes sync.WaitGroup
		probes.Add(2)
		go func() {
			defer probes.Done()
			relay.ValidateSSHConnections(ctx, 0)
		}()
		go func() {
			defer probes.Done()
			relay.ValidateRPCStreams(ctx, 0)
		}()
		probes.Wait()
		for _, conn := range a.client.Conns() {
			if conn.State != client.StateConnected {
				continue
			}
			go func(id core.SourceID) {
				_ = a.client.Refresh(ctx, id)
			}(conn.Source.ID)
		}
	}()
}

func (a *App) update(fn func()) {
	if a.win != nil {
		a.win.Update(func() {
			if a.ctx.Err() == nil {
				fn()
				a.bump()
			}
		})
		return
	}
	a.pendingMu.Lock()
	a.pending = append(a.pending, fn)
	a.pendingMu.Unlock()
}

// updateQuiet runs background bookkeeping on the UI thread without marking
// the whole view stale. Use it for a poll that usually finds nothing changed:
// its own signal writes schedule the repaint only when something did change.
func (a *App) updateQuiet(fn func()) {
	if a.win != nil {
		a.win.Update(func() {
			if a.ctx.Err() == nil {
				fn()
			}
		})
		return
	}
	a.pendingMu.Lock()
	a.pending = append(a.pending, fn)
	a.pendingMu.Unlock()
}

// drainQueueEmpty reports whether the queued work has already been drained.
func (a *App) drainQueueEmpty() bool {
	a.pendingMu.Lock()
	empty := len(a.pending) == 0
	a.pendingMu.Unlock()
	return empty
}

func (a *App) drainPending() {
	if a.drainingPending {
		return
	}
	a.drainingPending = true
	defer func() {
		a.drainingPending = false
	}()
	for {
		a.pendingMu.Lock()
		q := a.pending
		a.pending = nil
		a.pendingMu.Unlock()
		if len(q) == 0 {
			return
		}
		for _, fn := range q {
			if a.ctx.Err() != nil {
				return
			}
			fn()
		}
		// The pending work changed state the views read: the revision is
		// what tells them, so draining it moves the revision.
		a.bump()
	}
}

const localSentID = "local-sent"

// transcriptHasUserText reports whether the read returned the message this
// window sent. See sent.go for the matching rules: a runtime may rewrite
// whitespace and may append attachment references to the prompt text.
func transcriptHasUserText(events []core.Event, text string) bool {
	want := normalizeMessageText(text)
	if want == "" {
		return false
	}
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Role != core.RoleUser || e.Kind != core.EventMessage {
			continue
		}
		if normalizeMessageText(e.Text) == want {
			return true
		}
	}
	return false
}

func (a *App) mergeEventLocked(e core.Event) {
	if prev := a.preview.Get(); prev != nil && !a.previewDone.Get() && prev.Streaming && e.Streaming && prev.Kind == e.Kind && prev.Role == e.Role && (e.Kind == core.EventMessage || e.Kind == core.EventThinking) {
		e.Text = prev.Text + e.Text
	}
	text := []rune(e.Text)
	if len(text) > liveTailLimit {
		e.Text = "…" + string(text[len(text)-liveTailLimit:])
	}
	a.preview.Set(&e)
	a.previewDone.Set(!e.Streaming)
	a.previewVersion++
}

const liveTailLimit = 24000

func queueHasFailure(q []queuedMessage) bool {
	for _, msg := range q {
		if msg.state == queueFailed {
			return true
		}
	}
	return false
}

func (a *App) localOf(k core.SessionKey) view.LocalState {
	st := a.local.Get(k)
	return view.LocalState{Pinned: st.Pinned, Draft: st.Draft, Queued: len(st.Queue) + len(a.queued[k]), Failed: st.Failed != "" || (st.QueueSending && !a.draining[k]) || queueHasFailure(a.queued[k]), Unread: st.Unread}
}
func (a *App) applyLook() {
	s := a.settings.Get()
	dark := true
	switch s.Theme {
	case "light":
		dark = false
	case "dark":
		dark = true
	default:
		dark = mygo.Theme.IsDark()
	}
	if dark {
		a.pal = Dark()
	} else {
		a.pal = Light()
	}
	a.theme = a.pal.Theme(dark)
	a.applyMarkdown()
	switch s.Lang {
	case "zh-Hans":
		i18n.Set(i18n.ZH)
	case "en":
		i18n.Set(i18n.EN)
	}
}
func (a *App) applyMarkdown() {
	a.md.Theme = a.markdownTheme()
	a.md.CodeBlock = a.codeBlock
	a.replyMarkdown.Theme = a.md.Theme
	// A person's own message keeps the lines they typed: Markdown reads a
	// single newline as a space, which ran a multi-line prompt together.
	a.userMarkdown.Theme = a.md.Theme
	a.userMarkdown.CodeBlock = a.md.CodeBlock
	a.userMarkdown.PreserveLineBreaks = true
	a.replyMarkdown.Block = a.markdownDiagnostic
	a.replyMarkdown.CodeBlock = func(b *markdown.CodeBlockView) {
		text := b.Code()
		long := longDiagnostic(text)
		if commandFailure(text) || long && (b.Language == "log" || b.Language == "stderr" || b.Language == "output") {
			a.diagnosticView(text, long)
			return
		}
		a.codeBlock(b)
	}
	// Timeline messages are a preview of the conversation, so they use a
	// smaller reading scale than the transcript while keeping its colors and
	// Markdown behaviour.
	a.timelineTheme = timelineMarkdownTheme(a.md.Theme)
	a.timelineReplyMarkdown.Theme = a.timelineTheme
	a.timelineReplyMarkdown.Block = a.markdownDiagnostic
	a.timelineReplyMarkdown.CodeBlock = a.replyMarkdown.CodeBlock
	a.timelineUserMarkdown.Theme = a.timelineTheme
	a.timelineUserMarkdown.CodeBlock = a.codeBlock
	a.timelineUserMarkdown.PreserveLineBreaks = true
	// On a phone the detail page is one Selectable container, so its
	// timeline Markdown shares that selection rather than owning one per
	// message.
	a.timelinePhoneReplyMarkdown = markdown.Options{
		Theme: a.timelineTheme, Block: a.markdownDiagnostic,
		CodeBlock: a.replyMarkdown.CodeBlock, ShareSelection: true,
	}
	a.timelinePhoneUserMarkdown = markdown.Options{
		Theme: a.timelineTheme, CodeBlock: a.codeBlock,
		PreserveLineBreaks: true, ShareSelection: true,
	}
}
func S(key string) string {
	return i18n.S(key)
}
func (a *App) setSettings(fn func(*store.Settings)) {
	before := a.settings.Get()
	if err := a.settings.Update(fn); err != nil {
		a.toastErr(err.Error())
		return
	}
	a.syncRelay()
	a.probeTasks()
	a.applyLook()
	if inventoryHiddenChanged(before, a.settings.Get()) {
		a.applyInventoryVisibility()
	}
	if a.win != nil && shortcutSettingsChanged(before, a.settings.Get()) {
		mygo.App.SetMenu(a.Menu())
	}
	a.ensureVisibleInventory()
	a.refresh()
}
func (a *App) toast(text string) {
	a.pushToast(toast{text: text, at: time.Now()})
}
func (a *App) toastErr(text string) {
	a.pushToast(toast{text: text, at: time.Now(), err: true})
}

// pushToast adds one message and shows it in the window's topmost toast layer.
// The message is also kept in a.toasts so callers and tests can read the
// window's history without depending on a particular page being drawn.
func (a *App) pushToast(t toast) {
	a.toastSeq++
	if t.id == 0 {
		t.id = a.toastSeq
	}
	if t.uiID == "" {
		t.uiID = fmt.Sprintf("toast-%d", t.id)
	}
	if t.at.IsZero() {
		t.at = time.Now()
	}
	a.toasts = append(a.toasts, t)
	a.showToast(t)
	a.refresh()
}

// showToast hands one message to the window's global toast layer. The layer is
// the toolkit's topmost layer, so a message raised from a page, a floating
// window or a dialog all land in the same place and never draw twice.
func (a *App) showToast(t toast) {
	c := a.viewCtx.Load()
	if c == nil {
		return
	}
	life := toastLife(t)
	if age := time.Since(t.at); age > 0 {
		life -= age
	}
	if life <= 0 {
		life = time.Millisecond
	}
	typ := ""
	if t.err {
		typ = "error"
	}
	c.AddToast(ui.Toast{
		ID:       t.uiID,
		Title:    t.text,
		Type:     typ,
		Timeout:  life,
		Action:   t.actionLabel,
		OnAction: t.action,
		OnClose: func() {
			a.dropToast(t)
			if t.onClose != nil {
				t.onClose()
			}
		},
	})
}

// dropToast removes the message the toast layer just closed from the window's
// list, matching the unique id so two copies of the same words stay separate.
func (a *App) dropToast(t toast) {
	for i, live := range a.toasts {
		if t.uiID != "" && live.uiID == t.uiID || t.id != 0 && live.id == t.id {
			a.toasts = append(a.toasts[:i], a.toasts[i+1:]...)
			return
		}
	}
}

// toastLife is how long a message stays up: a notice for four seconds, a
// failure longer, because it asks to be read, and an undo offer long enough
// to notice and take back.
func toastLife(t toast) time.Duration {
	if t.actionLabel != "" {
		return 8 * time.Second
	}
	if t.err {
		return 9 * time.Second
	}
	return 4 * time.Second
}

// expireToast drops one message. A message is matched by when it was raised,
// not by its text: two copies of the same word are two messages, and the one
// whose time ran out is the one that goes.
func (a *App) expireToast(t toast) {
	for i, live := range a.toasts {
		if t.id != 0 && live.id == t.id || live.text == t.text && live.err == t.err && live.at.Equal(t.at) {
			a.toasts = append(a.toasts[:i], a.toasts[i+1:]...)
			return
		}
	}
}
func (a *App) liveToasts() []toast {
	now := time.Now()
	kept := a.toasts[:0]
	for _, t := range a.toasts {
		if now.Sub(t.at) < toastLife(t) {
			kept = append(kept, t)
		}
	}
	a.toasts = kept
	return kept
}
func (a *App) session() (core.Session, bool) {
	if !a.hasSel.Peek() {
		return core.Session{}, false
	}
	return a.client.Session(a.selected.Peek())
}
func (a *App) capsOf(k core.SessionKey) core.Cap {
	if _, isRoom := core.RoomIDOf(k); isRoom {
		return 0
	}
	if conn, ok := a.client.Conn(k.Source); ok {
		if s, ok := a.client.Session(k); ok && s.ReadOnly {
			return conn.Caps &^ (core.CapSend | core.CapInterrupt)
		}
		return conn.Caps
	}
	return 0
}
func (a *App) connected(k core.SessionKey) bool {
	conn, ok := a.client.Conn(k.Source)
	return ok && conn.State == client.StateConnected
}
func (a *App) send() {
	text := a.composer.Get()
	if a.termOpen.Get() || a.terminalOnly() || a.requestPanel != nil || !a.hasSel.Get() || a.renamePanel != nil || a.shortcutPanel != nil || a.herdrGuide != nil || a.queueDetail != nil || a.localRecovery || a.queues != nil || a.confirm.open || a.attachmentPreview != nil || a.screen.Get() != ScreenChat || (a.tasks != nil && a.tasks.open) {
		return
	}
	a.impactHaptic()
	k := a.selected.Get()
	atts := copyAttachments(a.attachmentsOf(k))
	if strings.TrimSpace(text) == "" && len(atts) == 0 {
		return
	}
	if a.local.Err() != nil {
		a.openLocalRecovery()
		return
	}
	if !a.connected(k) {
		a.toastErr(S("conn.offline"))
		return
	}
	if !a.capsOf(k).Has(core.CapSend) {
		a.toastErr(S("composer.readonly"))
		return
	}
	if len(atts) > 0 && !a.capsOf(k).Has(core.CapAttachments) {
		a.toastErr(S("attachment.unsupported"))
		return
	}
	if a.draining[k] || a.runningCommands[k] || a.stopInFlight(k) {
		return
	}
	if len(atts) == 0 && a.submitCommand(text) {
		return
	}
	if hint := a.promptBlocked(k); hint != "" {
		a.persistDraft()
		a.toastErr(S(hint))
		return
	}
	if a.turnBusy(k) {
		a.enqueue(k, text, atts)
		return
	}
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = text
		s.DraftUnconfirmed = true
	}); err != nil {
		a.toastErr(S("composer.unsavedHint"))
		return
	}
	if a.draining == nil {
		a.draining = make(map[core.SessionKey]bool)
	}
	a.draining[k] = true
	if a.sent == nil {
		a.sent = make(map[core.SessionKey]*core.Event)
	}
	a.sent[k] = &core.Event{ID: localSentID, Kind: core.EventMessage, Role: core.RoleUser, Text: text, At: time.Now(), Streaming: true, Attachments: copyAttachments(atts)}
	a.noteComposerDispatch(k)
	a.noteSent(k, a.sent[k])
	a.rememberSentAttachments(k, text, atts)
	sentSig := attachmentSignature(atts)
	started := time.Now()
	baseline := time.Time{}
	if s0, ok := a.client.Session(k); ok {
		baseline = s0.Updated
	}
	busyBefore := a.runtimeBusy(k)
	cl := a.client
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		defer cancel()
		materialized, matErr := a.materializeAttachments(atts)
		var err error
		if matErr != nil {
			err = matErr
		} else {
			err = cl.SendWithAttachments(ctx, k, text, materialized)
		}
		a.update(func() {
			delete(a.draining, k)
			if err != nil {
				a.forgetSent(k)
				a.toastErr(S("composer.sendUnconfirmed"))
				a.refresh()
				a.pumpQueues()
				return
			}
			a.markSentAccepted(k)
			selected := a.hasSel.Get() && a.selected.Get() == k
			clearDraft := false
			saveErr := a.local.Update(k, func(s *store.SessionLocal) {
				s.LastSent = text
				clearDraft = s.Draft == text && s.DraftUnconfirmed && (!selected || a.composer.Get() == text)
				if clearDraft {
					s.Draft = ""
					s.DraftUnconfirmed = false
				}
			})
			if selected && clearDraft {
				a.composer.Set("")
			}
			if len(atts) > 0 && attachmentSignature(a.attachmentsOf(k)) == sentSig {
				if a.attachments != nil {
					delete(a.attachments, k)
				}
			}
			if saveErr != nil {
				a.toastErr(S("composer.sentDraftSaveFailed"))
			}
			if a.queuePaused != nil {
				if a.queuePaused[k] {
					delete(a.queuePaused, k)
					a.persistPendingQueue(k)
				}
			}
			a.beginQueueTurn(k, started, baseline, busyBefore)
			if selected && a.client == cl {
				a.refreshTranscript()
			}
			a.refresh()
			a.pumpQueues()
		})
	}()
}
func (a *App) promptBlocked(k core.SessionKey) string {
	s, ok := a.client.Session(k)
	if !ok {
		return "composer.sessionUnavailable"
	}
	if s.Status == core.StatusBlocked || len(a.asksOf(k)) > 0 {
		return "composer.answerFirst"
	}
	return ""
}
func (a *App) stopTurn() {
	if a.requestPanel != nil {
		return
	}
	k, cl := a.selected.Get(), a.client
	if !a.connected(k) {
		a.toastErr(S("conn.offline"))
		return
	}
	if a.interrupting[k] {
		return
	}
	if a.interrupting == nil {
		a.interrupting = map[core.SessionKey]bool{}
	}
	a.interrupting[k] = true
	a.pauseQueue(k)
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		err := cl.Interrupt(ctx, k)
		a.update(func() {
			delete(a.interrupting, k)
			if a.client != cl {
				a.refresh()
				return
			}
			if err != nil {
				a.toastErr(err.Error())
				a.refresh()
				return
			}
			cl.Apply(core.Notice{Source: k.Source, Session: k.ID, Status: core.StatusIdle})
			a.refresh()
		})
	}()
}
func (a *App) stopInFlight(k core.SessionKey) bool {
	return a.interrupting[k]
}
func (a *App) groups() []view.Group {
	sessions := a.client.Sessions()
	for i := range sessions {
		if conn, ok := a.client.Conn(sessions[i].Source); ok && conn.State != client.StateConnected {
			sessions[i].Status = core.StatusUnknown
		}
		stripSidebarLive(&sessions[i])
	}
	return view.Sidebar(sessions, a.localOf)
}

// stripSidebarLive removes the fields a live runtime pushes as the chat view's
// own readings. A sidebar row shows identity, status and activity, and the list
// compares its items by value: leaving the usage counters, model route and
// advertised commands in a row's session would remake every row — and drop the
// hover on the row under the pointer — on each Hermes usage push.
func stripSidebarLive(s *core.Session) {
	s.ContextUsage = nil
	s.TokenUsage = nil
	s.Commands = nil
	s.CommandDetails = nil
}
func (a *App) asksOf(k core.SessionKey) []core.Ask {
	return a.client.AsksFor(k)
}
func (a *App) anyAsk() int {
	n := len(a.client.Asks())
	return n
}
func sortSources(srcs []core.Source) []core.Source {
	out := append([]core.Source(nil), srcs...)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}
func (a *App) askField(key string) *ui.Signal[string] {
	if a.askHolders == nil {
		a.askHolders = map[string]*ui.Signal[string]{}
	}
	h, ok := a.askHolders[key]
	if !ok {
		h = ui.NewSignal(a.askDrafts[key])
		a.askHolders[key] = h
	}
	return h
}
func (a *App) syncAskDrafts() {
	for k, h := range a.askHolders {
		if h != nil {
			a.askDrafts[k] = h.Peek()
		}
	}
}
func (a *App) SetWindow(win *mygo.Window) {
	a.win = win
	a.applyLook()
}
func (a *App) saveReading() {
	if !a.hasSel.Get() || len(a.transcript.Get()) == 0 {
		return
	}
	first := 0
	if a.list != nil {
		first, _ = a.list.Visible()
	}
	first = max(0, min(a.transcriptEventIndex(first), len(a.transcript.Get())-1))
	id := a.transcript.Get()[first].ID
	atEnd := a.following.Get()
	k := a.selected.Get()
	if err := a.local.Stage(k, func(s *store.SessionLocal) {
		if atEnd {
			s.ScrollID = ""
		} else {
			s.ScrollID = id
		}
		s.Follow = atEnd
	}); err == nil {
		a.scheduleLocalSave()
	}
}

// settleReadingRow scrolls to the row a session was read at until it shows
// there: the first scroll aims with the heights the list has measured, and
// the rows the scroll brings in measure as they are shown, so the aim is
// corrected as they do.
func (a *App) settleReadingRow() {
	if a.readingTarget < 0 {
		return
	}
	if a.list == nil || a.readingTries > 12 {
		a.readingTarget = -1
		return
	}
	if first, _ := a.list.Visible(); first == a.readingTarget {
		a.readingTarget = -1
		return
	}
	a.readingTries++
	a.list.ScrollTo(a.readingTarget, style.Start)
}

// restorePendingReading scrolls to the row a session was read at, once the
// rows hold it: the list is empty when the session opens, so the scroll is
// applied as the rows arrive rather than when the position is known.
func (a *App) restorePendingReading(k core.SessionKey) {
	if !a.hasPendingScrollID || a.list == nil || k != a.selected.Peek() {
		return
	}
	rows := a.transcript.Peek()
	for i := range rows {
		if rows[i].ID != a.pendingScrollID {
			continue
		}
		a.hasPendingScrollID = false
		a.following.Set(false)
		a.holdPlace()
		item := a.transcriptItemIndex(i)
		a.list.ScrollTo(item, style.Start)
		a.readingTarget, a.readingTries = item, 0
		a.settleReadingRow()
		return
	}
}

func (a *App) restoreReading(k core.SessionKey) {
	st := a.local.Get(k)
	a.following.Set(st.Follow || st.ScrollID == "")
	if st.Follow || st.ScrollID == "" {
		return
	}
	a.pendingScrollID, a.hasPendingScrollID = st.ScrollID, true
	a.restorePendingReading(k)
}
func (a *App) saveDraft() {
	a.persistDraft()
}

// scheduleDraftSave coalesces typing and IME composition edits into one local
// write after a short pause. Writing local.json on every keystroke blocked the
// UI thread on phones and fought the keyboard's composition updates.
func (a *App) scheduleDraftSave(k core.SessionKey, text string) {
	if a.draftSaveTimer != nil {
		a.draftSaveTimer.Stop()
	}
	key, value := k, text
	a.draftSaveTimer = time.AfterFunc(220*time.Millisecond, func() {
		a.update(func() {
			if a.local == nil || a.local.Err() != nil {
				return
			}
			if a.local.Get(key).Draft == value {
				return
			}
			if err := a.local.Stage(key, func(s *store.SessionLocal) {
				s.Draft = value
				s.DraftUnconfirmed = false
			}); err == nil {
				a.scheduleLocalSave()
			}
		})
	})
}
func (a *App) persistDraft() bool {
	if a.selected.Get().ID == "" {
		return true
	}
	k, text := a.selected.Get(), a.composer.Get()
	if a.local.Get(k).Draft == text {
		return true
	}
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		s.Draft = text
		s.DraftUnconfirmed = false
	}); err != nil {
		return false
	}
	return true
}
func (a *App) restoreDraft(k core.SessionKey) {
	a.composer.Set(a.local.Get(k).Draft)
}
func (a *App) releaseQueues() {
	a.pumpQueues()
}
func (a *App) refresh() {
	a.bump()
	if a.win != nil {
		a.win.Update(func() {
		})
	}
}

// bump marks the view stale: the regions bound to rev build again before the
// next frame. Writes to signals that a property reads repaint without it.
func (a *App) bump() {
	if a.rev != nil {
		a.rev.Set(a.rev.Peek() + 1)
	}
}

// holdPlace keeps the list's place while a row above it grows or shrinks. A
// view built without the list (a test drawing one row) has nothing to hold.
func (a *App) holdPlace() {
	if a.list != nil {
		a.list.HoldPlace()
	}
}

type transcriptSnapshot struct {
	events []core.Event
	more   bool
	cursor string
	at     time.Time
}

const transcriptCacheLimit = 24

// transcriptRevisitFresh bounds how long a remote conversation revisited after
// a quick switch stands without another round trip. It only covers a rapid
// revisit; a later visit, a live change or a periodic refresh reads as usual.
var transcriptRevisitFresh = 2 * time.Second

func (a *App) putTranscriptCache(k core.SessionKey, snap transcriptSnapshot) {
	if a.transcriptCache == nil {
		a.transcriptCache = map[core.SessionKey]transcriptSnapshot{}
	}
	if _, exists := a.transcriptCache[k]; !exists && len(a.transcriptCache) >= transcriptCacheLimit {
		var oldestKey core.SessionKey
		var oldest time.Time
		found := false
		for key, entry := range a.transcriptCache {
			if !found || entry.at.Before(oldest) {
				oldestKey, oldest, found = key, entry.at, true
			}
		}
		if found {
			delete(a.transcriptCache, oldestKey)
		}
	}
	a.transcriptCache[k] = snap
}

func (a *App) rememberTranscript(k core.SessionKey) {
	events := a.transcript.Peek()
	if len(events) == 0 {
		return
	}
	more, cursor := a.transcriptMore.Peek(), a.historyCursor.Peek()
	prev, had := a.transcriptCache[k]
	sameAsPrev := had && len(prev.events) == len(events) &&
		(len(events) == 0 || &prev.events[0] == &events[0]) &&
		prev.more == more && prev.cursor == cursor
	now := time.Now()
	a.putTranscriptCache(k, transcriptSnapshot{events: events, more: more, cursor: cursor, at: now})
	if a.cache == nil || sameAsPrev {
		return
	}
	src := a.cacheSource(k.Source)
	if a.cache.PutTranscript(cacheTranscriptKey(k), cacheSourceFingerprint(src), events, more, cursor) {
		a.scheduleCacheSave()
	}
}

// cachedTranscript returns the in-memory snapshot or, after a restart, the one
// from disk. A disk snapshot is kept without a fresh timestamp, so it paints
// immediately but the normal load still runs to confirm it.
func (a *App) cachedTranscript(k core.SessionKey) (transcriptSnapshot, bool) {
	if snap, ok := a.transcriptCache[k]; ok {
		return snap, true
	}
	if a.cache == nil {
		return transcriptSnapshot{}, false
	}
	src := a.cacheSource(k.Source)
	entry, ok := a.cache.Transcript(cacheTranscriptKey(k), cacheSourceFingerprint(src))
	if !ok || len(entry.Events) == 0 {
		return transcriptSnapshot{}, false
	}
	snap := transcriptSnapshot{events: entry.Events, more: entry.More, cursor: entry.Cursor}
	a.putTranscriptCache(k, snap)
	return snap, true
}

// revisitCacheFresh reports whether a remote conversation's cached snapshot can
// stand for a quick return: it must be recent and the conversation idle, so an
// actively working session still reads immediately.
func (a *App) revisitCacheFresh(k core.SessionKey, snap transcriptSnapshot) bool {
	if snap.at.IsZero() || time.Since(snap.at) >= transcriptRevisitFresh {
		return false
	}
	src := a.sourceOf(k.Source)
	if conn, ok := a.client.Conn(k.Source); ok {
		src.Remote = src.Remote || conn.Source.Remote
		src.ViaHub = firstNonEmptyString(src.ViaHub, conn.Source.ViaHub)
		src.Transport = firstNonEmptyString(src.Transport, conn.Source.Transport)
	}
	if !src.Remote && src.ViaHub == "" && src.Transport == "" {
		return false
	}
	if s, ok := a.client.Session(k); ok {
		if s.Status.Running() || s.Status == core.StatusBlocked {
			return false
		}
	}
	return true
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
func (a *App) rowFor(k core.SessionKey) (view.Row, bool) {
	for _, g := range a.groups() {
		for _, r := range g.Rows {
			if r.Session.Key() == k {
				return r, true
			}
		}
	}
	return view.Row{}, false
}
func (a *App) initSignals() {
	if a.screen == nil {
		a.screen = ui.NewSignal(ScreenChat)
	}
	if a.selected == nil {
		a.selected = ui.NewSignal(core.SessionKey{})
	}
	if a.hasSel == nil {
		a.hasSel = ui.NewSignal(false)
	}
	if a.mobileDrawer == nil {
		a.mobileDrawer = ui.NewSignal(false)
	}
	if a.mobileDeckStage == nil {
		a.mobileDeckStage = ui.NewSignal(false)
	}
	if a.mobileDisplayOpen == nil {
		a.mobileDisplayOpen = ui.NewSignal(false)
	}
	if a.terminalKeysCollapsed == nil {
		collapsed := false
		if a.settings != nil {
			collapsed = a.settings.Get().TerminalKeysCollapsed
		}
		a.terminalKeysCollapsed = ui.NewSignal(collapsed)
	}
	if a.turnTop == nil {
		a.turnTop = ui.NewSignal(0)
	}
	if a.transcript == nil {
		a.transcript = ui.NewSignalFunc([]core.Event(nil), nil)
	}
	if a.turnSource == nil {
		a.turnSource = ui.NewSignalFunc([]core.Event(nil), nil)
	}
	if a.turns == nil {
		a.turns = ui.NewSignalFunc([]conversationTurn(nil), nil)
	}
	if a.transcriptMore == nil {
		a.transcriptMore = ui.NewSignal(false)
	}
	if a.transcriptOlder == nil {
		a.transcriptOlder = ui.NewSignal(false)
	}
	if a.transcriptHistoryFull == nil {
		a.transcriptHistoryFull = ui.NewSignal(false)
	}
	if a.historyCursor == nil {
		a.historyCursor = ui.NewSignal("")
	}
	if a.loading == nil {
		a.loading = ui.NewSignal(false)
	}
	if a.loadErr == nil {
		a.loadErr = ui.NewSignalFunc(error(nil), nil)
	}
	if a.preview == nil {
		a.preview = ui.NewSignalFunc((*core.Event)(nil), nil)
	}
	if a.previewDone == nil {
		a.previewDone = ui.NewSignal(false)
	}
	if a.following == nil {
		a.following = ui.NewSignal(true)
	}
	if a.composer == nil {
		a.composer = ui.NewSignal("")
	}
	if a.query == nil {
		a.query = ui.NewSignal("")
	}
	if a.transcriptScroll == nil {
		a.transcriptScroll = ui.NewScrollState()
	}
	if a.findOptions.scope == nil {
		a.findOptions = newFindOptions()
	}
	if a.sidebarNav.sources == nil {
		a.sidebarNav.sources = newSourcesSignal(nil)
	}
	if a.sidebarNav.pinned == nil {
		a.sidebarNav.pinned = ui.NewSignal(false)
	}
	if a.sidebarNav.panel == nil {
		a.sidebarNav.panel = ui.NewSignal(false)
	}
	if a.form.pass == nil {
		a.form = newSettingsForm()
	}
	if a.rev == nil {
		a.rev = ui.NewSignal(uint64(0))
	}
	if a.sidebarWidth <= 0 {
		a.sidebarWidth = SidebarWidth
	}
	if a.sidebarWidthSig == nil {
		a.sidebarWidthSig = ui.NewSignal(a.sidebarWidth)
	}
	if a.sidebarResizeActive == nil {
		a.sidebarResizeActive = ui.NewSignal(false)
	}
	if a.reorderSig == nil {
		a.reorderSig = ui.NewSignal(uint64(0))
	}
	if a.reorderDrag == nil {
		a.reorderDrag = ui.NewSignal(float32(0))
	}
	if a.taskSideDragSig == nil {
		a.taskSideDragSig = ui.NewSignal(uint64(0))
	}
	if a.taskSideDragY == nil {
		a.taskSideDragY = ui.NewSignal(float32(0))
	}
	if a.groupReorderSig == nil {
		a.groupReorderSig = ui.NewSignal(uint64(0))
	}
	if a.groupReorderY == nil {
		a.groupReorderY = ui.NewSignal(float32(0))
	}
	if a.searching == nil {
		a.searching = ui.NewSignal(false)
	}
	a.readingTarget = -1
	if a.bodyFocus == nil {
		a.bodyFocus = ui.NewSignal(false)
	}
	if a.bodyFocused == nil {
		a.bodyFocused = ui.NewSignal(false)
	}
	if a.inventory == nil {
		a.inventory = ui.NewSignal(inventoryHerdr)
	}
	if a.tasksRunning == nil {
		a.tasksRunning = ui.NewSignal(0)
	}
	if a.tasksReview == nil {
		a.tasksReview = ui.NewSignal(0)
	}
	if a.termOpen == nil {
		a.termOpen = ui.NewSignal(false)
	}
	if a.refreshing == nil {
		a.refreshing = ui.NewSignal(false)
	}
	if a.composerFocus == nil {
		a.composerFocus = ui.NewSignal(false)
	}
	if a.routeOpen == nil {
		a.routeOpen = ui.NewSignal(false)
	}
	if a.routeStage == nil {
		a.routeStage = ui.NewSignal(routePickerView)
	}
	if a.historyResume == nil {
		a.historyResume = ui.NewSignal(historyResumeState{})
	}
	if a.composerOverlayHeight == nil {
		a.composerOverlayHeight = ui.NewSignal(float32(0))
	}
	if a.quickOpen == nil {
		a.quickOpen = ui.NewSignal(false)
	}
	if a.transcriptFeed == nil {
		a.transcriptFeed = ui.NewMemoFunc(func() []transcriptItem {
			// Terminal snapshots change rev, not the hidden chat's rows.
			if !a.termOpen.Get() {
				a.rev.Get()
			}
			return a.transcriptItems()
		}, nil)
	}
	if a.sidebarFeed == nil {
		a.sidebarFeed = ui.NewMemoFunc(func() []sidebarItem {
			a.rev.Get()
			return a.sidebarItems()
		}, nil)
	}
}

// newSidebarState is a sidebar state with its signals made.
func newSidebarState() sidebarState {
	n := sidebarState{
		sources:  newSourcesSignal(nil),
		querySig: ui.NewSignal(""),
		pinned:   ui.NewSignal(false),
		panel:    ui.NewSignal(false),
	}
	return n
}

func localSessionLabel(k core.SessionKey) string {
	return string(k.Source) + " / " + k.ID
}
