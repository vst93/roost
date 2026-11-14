// Package agent defines the adapter contract: capabilities plus the read
// surface implemented so far (List / Transcript / Search). Write-side methods
// from PLAN.md §3 (Send, Interrupt, Approve, Kill, Rename, New) land in later
// milestones and are intentionally absent until an adapter can honor them.
package agent

import (
	"context"

	"github.com/vst93/roost/internal/proto"
)

// Cap is a bit set of adapter capabilities. The zero value means "can do
// nothing". CapWatch means subscribe (event stream), not poll.
type Cap uint32

const (
	CapList Cap = 1 << iota
	CapRead
	CapWatch
	CapSend
	CapInterrupt
	CapKill
	CapApprove
	CapResume
	CapNew
	CapTerminal
	CapModel
	CapPermission
	CapAttach
	CapUsage
	CapRename
	CapArchive
	CapSearch
)

// String renders a capability set as a compact list, for diagnostics.
func (c Cap) String() string {
	names := []struct {
		bit  Cap
		name string
	}{
		{CapList, "list"}, {CapRead, "read"}, {CapWatch, "watch"},
		{CapSend, "send"}, {CapInterrupt, "interrupt"}, {CapKill, "kill"},
		{CapApprove, "approve"}, {CapResume, "resume"}, {CapNew, "new"},
		{CapTerminal, "terminal"}, {CapModel, "model"}, {CapPermission, "permission"},
		{CapAttach, "attach"}, {CapUsage, "usage"}, {CapRename, "rename"},
		{CapArchive, "archive"}, {CapSearch, "search"},
	}
	out := ""
	for _, n := range names {
		if c&n.bit == 0 {
			continue
		}
		if out != "" {
			out += ","
		}
		out += n.name
	}
	if out == "" {
		return "none"
	}
	return out
}

// Cursor is an incremental read position. Zero value means "from the start".
type Cursor struct {
	SinceID int64
}

// ListOptions controls session listing.
type ListOptions struct {
	// Limit caps the number of returned sessions; <= 0 means adapter default.
	Limit int
	// IncludeBackground includes sources the adapter considers background
	// noise (for Hermes: cron/subagent). Default listing excludes them.
	IncludeBackground bool
}

// SearchOptions controls full-text search.
type SearchOptions struct {
	Limit int
}

// Adapter is the read surface implemented in M0-H.
type Adapter interface {
	// Name is the stable adapter id used on the CLI (--agent <name>).
	Name() string
	// Capabilities reports what the adapter can do right now.
	Capabilities() Cap
	// List returns sessions, newest activity first.
	List(ctx context.Context, opt ListOptions) ([]proto.Session, error)
	// Transcript returns events after cur, plus the cursor to resume from.
	Transcript(ctx context.Context, id string, cur Cursor, limit int) ([]proto.Event, Cursor, error)
	// Search performs full-text search and returns hits, newest first.
	Search(ctx context.Context, query string, opt SearchOptions) ([]proto.SearchHit, error)
}
