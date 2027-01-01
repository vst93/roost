package adapter

import (
	"context"

	"github.com/vst93/roost/internal/core"
)

// Creator starts a new session, for a runtime that can.
//
// It is a separate interface rather than a method on Adapter for the reason the
// others are: a history source has nothing to create with, and must not grow a
// method that can only say "unsupported". The New session entry is drawn only
// where CapNew is set, and CapNew is set only where this interface is
// implemented.
type Creator interface {
	// Create starts a session and returns it. The runtime chooses the id; the
	// caller shows the session as soon as the source lists it.
	Create(ctx context.Context, opts CreateOptions) (core.Session, error)
}

// CreateOptions is what a person chose when starting a session.
type CreateOptions struct {
	// Title is the name the runtime should give it, empty for the runtime's own.
	Title string
	// Cwd is where it should run, empty for the runtime's default.
	Cwd string
	// Text, when set, is the first message: a session started by asking
	// something, rather than an empty one waiting to be used.
	Text string
	// Source names the client kind the runtime records for this session: "gui"
	// by default, which is what roost is. It is here because a runtime may treat
	// the kinds differently, and a test needs to say which it is asking for.
	Source string
	// Yolo asks the runtime to run this session without approval prompts. It is
	// a pointer so that nil means "whatever the person configured": roost does
	// not change an agent's safety settings (docs/PRINCIPLES.md rule 4). It
	// exists because a test needs to ask for the opposite, a session that does
	// ask, and the only honest way to get one is to say so.
	Yolo *bool
}

// SessionCloner starts a new session described by an existing one: the same
// working directory and the same agent tool. A runtime whose sessions are
// panes (herdr) answers with a fresh workspace running that agent, which is
// what the conversation header's New control asks for.
type SessionCloner interface {
	CloneSession(ctx context.Context, from core.Session) (core.Session, error)
}

// TerminalCreator opens a tab on the same runtime as its source pane. A zero
// pane ID uses the requested workspace or the runtime's active workspace.
type TerminalCreator interface {
	CreateTerminal(ctx context.Context, from core.Session) (paneID string, err error)
}

// WorkspaceCreator opens a new workspace on the runtime: the level above a tab,
// which is what herdr's own "new workspace" does.
//
// It is a separate interface from TerminalCreator because they are separate
// gestures. A person pressing the list's plus wants somewhere new to work; a person
// pressing the strip's plus wants another tab beside the one they are in. A client
// that made both create a tab left the first person with a second tab in a workspace
// they were already in, and no way to make a workspace at all.
type WorkspaceCreator interface {
	CreateWorkspace(ctx context.Context, from core.Session) (paneID string, err error)
}

// Closer closes a live pane on its runtime.
//
// It closes the pane and nothing more: whether that also closes its tab, and whether
// that closes its workspace, is the runtime's rule, not this window's. herdr already
// decides that a tab with no panes goes and a workspace with no tabs goes, and a
// client that made its own guess would be second-guessing the terminal.
type Closer interface {
	CloseSession(ctx context.Context, session core.Session) error
}

// SplitDirection is which way a pane is cut.
//
// The two names are the runtime's: a split goes *right* or *down* from the pane it cuts,
// which is why there is no "left" or "up" — those are the same cuts, taken from the other
// side, and herdr's own API has only two directions for the same reason.
type SplitDirection int

const (
	// SplitRight puts the new pane beside this one, sharing the width.
	SplitRight SplitDirection = iota
	// SplitDown puts the new pane under this one, sharing the height.
	SplitDown
)

// Splitter cuts a pane in two on its runtime.
//
// A split is a runtime operation rather than a window one: the layout is herdr's, the
// panes inside it are real terminals, and a client that drew its own grid would be
// showing a workspace the terminal did not have.
type Splitter interface {
	SplitPane(ctx context.Context, session core.Session, direction SplitDirection) (paneID string, err error)
}

// SplitResizeDirection is the way a pane grows when a split's ratio moves: Right
// or Down enlarge it toward that side, Left or Up shrink it from that side.
type SplitResizeDirection int

const (
	SplitResizeLeft SplitResizeDirection = iota
	SplitResizeRight
	SplitResizeUp
	SplitResizeDown
)

// SplitResizer moves the divider between a pane and its neighbour.
//
// amount is a fraction of the split's extent, a positive delta: one side grows
// by that much and the other gives up the same space. The runtime returns the
// tab's layout after the change, which is the only geometry the window draws.
type SplitResizer interface {
	ResizeSplit(ctx context.Context, session core.Session, direction SplitResizeDirection, amount float64) (Layout, error)
}

// LayoutRect is a rectangle in terminal cells inside a tab's layout area.
type LayoutRect struct{ X, Y, W, H int }

// LayoutPane is one pane of a tab's layout: where it sits and whether the
// runtime has it focused.
type LayoutPane struct {
	ID      string
	Rect    LayoutRect
	Focused bool
}

// LayoutSplit is one cut of a tab's layout: its direction ("right" or "down"),
// the ratio between its two sides, and the rectangle it occupies.
type LayoutSplit struct {
	ID        string
	Direction string
	Ratio     float64
	Rect      LayoutRect
}

// Layout is a runtime tab's geometry: the area every pane and split is placed
// in, and the panes and splits themselves. A screen with one pane has one pane
// and no splits.
type Layout struct {
	Workspace     string
	Tab           string
	Zoomed        bool
	Area          LayoutRect
	FocusedPaneID string
	Panes         []LayoutPane
	Splits        []LayoutSplit
}

// Layouter reads the layout of the tab holding a session. It is how this window
// can show a split screen as one screen: the geometry is the runtime's, and a
// client that drew its own grid would be showing a layout the terminal does not
// have.
type Layouter interface {
	Layout(ctx context.Context, session core.Session) (Layout, error)
}

// BranchReader resolves the checked-out git branch for a session on the host
// that runs it. A runtime whose listing reports a branch needs no reader; this
// is for refreshing a branch that changed in a terminal without waiting for
// the next listing. A remote implementation may block, so callers run it off
// the UI thread.
type BranchReader interface {
	Branch(ctx context.Context, session core.Session) (branch string, ok bool)
}

// CommandRunner runs a UI command supported by the runtime for this session.
type CommandRunner interface {
	RunCommand(ctx context.Context, session core.Session, name, arg string) (string, error)
}

// UsageReader requests a runtime's current model and context snapshot. The
// adapter publishes it through Watch if the runtime provides a reading.
type UsageReader interface {
	ReadUsage(ctx context.Context, session string)
}

// ListReporter is a connection that knows how many rows its listing holds, as
// opposed to how many this window chose to show. A source with more
// conversations than one page is the case it exists for: the sidebar's count
// says "there are this many", and the page is only what has been read so far.
//
// It is optional. A source that cannot answer leaves the count at the rows it
// listed, which is honest: it is what the connection actually knows.
type ListReporter interface {
	// ListTotal is the number of sessions the last List found, before any
	// filter this window applies on top. Zero means unknown.
	ListTotal() int
}

// ListPager is a listing source that reads its archive in pages. List returns
// the newest rows up to the adapter's page limit; ListMore widens that page by
// one step and returns every row read so far, so older rows are fetched only
// when someone asks for them and a periodic refresh keeps the widened window
// instead of shrinking it back to the first page.
type ListPager interface {
	// ListHasMore reports whether rows exist beyond the page last listed.
	ListHasMore() bool
	// ListMore widens the page by one step and returns the full listing read
	// so far, newest first.
	ListMore(ctx context.Context) ([]core.Session, error)
}

// RoomReader is a connection whose runtime hosts group chats: several agent
// profiles taking turns in one shared conversation.
//
// It is optional, and it is separate from Adapter for the reason the others
// are: a history file has no rooms, and a runtime that has no groups must not
// grow methods that can only say "unsupported". The sidebar draws its room
// section only where this interface is implemented *and* Rooms answers, so an
// older gateway (which refuses the groups.* methods) shows no section at all
// rather than an empty one or an error.
type RoomReader interface {
	// Rooms lists the rooms the runtime hosts, most recently active first.
	// Returning adapter.Unsupported means this runtime has no group support;
	// any other error is a real failure and is shown.
	Rooms(ctx context.Context) ([]core.Room, error)
	// RoomTranscript reads a room's conversation as transcript events, newest
	// last. The key is the room's own key (core.Room.Key()), so the reader can
	// be the same one the window uses for sessions.
	//
	// Events is the newest `limit` readable events, Cursor names the newest
	// sequence read, and HasMore says that older events exist before them — the
	// same three facts a session page carries, so the window can say that a room
	// is not fully read instead of guessing.
	RoomTranscript(ctx context.Context, key core.SessionKey, limit int) (TranscriptPage, error)
}
