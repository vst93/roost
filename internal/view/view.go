// Package view turns the domain model into the strings and groups the window
// shows, with no UI toolkit and no I/O.
//
// Everything here is a pure function of its arguments, which is what makes the
// interface's rules testable without a window: which section a session lands
// in, how a row reads, how a timestamp is said, what a tool line is called.
package view

import (
	"path"
	"sort"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
)

// Row is one session as the sidebar draws it.
type Row struct {
	Session core.Session
	// Title is the first line, trimmed to the sidebar's width.
	Title string
	// Meta is the second line: agent · relative time · message count.
	Meta string
	// Status is the dot's status.
	Status core.Status
	// Dot is the status's color role, for the theme.
	Dot DotRole
	// Pending is the count of requests waiting on a person.
	Pending int
	// Draft is true when the person typed something here and has not sent it.
	Pinned bool
	Draft  bool
	// Queued is how many replies are waiting to be sent.
	Queued int
	// Failed is true when the last send failed and the text is kept.
	Failed bool
	// Unread is how many events arrived while the session was not shown.
	Unread int
	// ScreenSize and ScreenPart describe a herdr pane that shares its screen
	// (its runtime tab) with others: how many panes are on that screen and
	// which one this is (1-based). ScreenSize is 1 for a screen holding one
	// pane, which needs no mark.
	ScreenSize int
	ScreenPart int
	// ScreenRunSize and ScreenRunPart describe the contiguous run of the same
	// screen's panes in the list as currently grouped: how many of them sit
	// together here and this pane's place in that run. When ScreenRunSize is
	// smaller than ScreenSize, sibling panes live outside this run in another
	// group, and ScreenTone gives the shared colour that marks the split across
	// those groups.
	ScreenRunSize int
	ScreenRunPart int
	ScreenTone    int
}

// DotRole is the semantic color a status takes.
type DotRole int

const (
	DotIdle DotRole = iota
	DotWorking
	DotBlocked
	DotDone
	DotUnknown
)

// RoleOf maps a status to its color role.
func RoleOf(s core.Status) DotRole {
	switch s {
	case core.StatusWorking:
		return DotWorking
	case core.StatusBlocked:
		return DotBlocked
	case core.StatusDone:
		return DotDone
	case core.StatusIdle:
		return DotIdle
	default:
		return DotUnknown
	}
}

// Group is one sidebar section.
type Group struct {
	Bucket core.Bucket
	Title  string
	Rows   []Row
}

// Sidebar sorts sessions into the three sections, in the order a person looks
// for them: what needs them, what is running, everything else.
//
// Within a section, blocked and working sessions come first by most recent
// activity; the quiet section keeps the most recent first too, so a session
// that just finished is at the top of Done rather than buried.
func Sidebar(sessions []core.Session, state StateOf) []Group {
	groups := []Group{
		{Bucket: core.BucketNeedsYou, Title: i18n.S(core.BucketNeedsYou.Title())},
		{Bucket: core.BucketWorking, Title: i18n.S(core.BucketWorking.Title())},
		{Bucket: core.BucketDone, Title: i18n.S(core.BucketDone.Title())},
	}
	for _, s := range sessions {
		r := row(s, state)
		b := core.BucketOf(s.Status)
		if r.Pending > 0 || r.Failed {
			b = core.BucketNeedsYou
		}
		groups[int(b)].Rows = append(groups[int(b)].Rows, r)
	}
	for i := range groups {
		rows := groups[i].Rows
		sort.SliceStable(rows, func(a, b int) bool {
			if rows[a].Pending != rows[b].Pending {
				return rows[a].Pending > rows[b].Pending
			}
			if rows[a].Failed != rows[b].Failed {
				return rows[a].Failed
			}
			if rows[a].Pinned != rows[b].Pinned {
				return rows[a].Pinned
			}
			if rows[a].Session.Updated.Equal(rows[b].Session.Updated) {
				x, y := rows[a].Session, rows[b].Session
				if x.Source != y.Source {
					return x.Source < y.Source
				}
				return x.ID < y.ID
			}
			return rows[a].Session.Updated.After(rows[b].Session.Updated)
		})
	}
	return groups
}

// StateOf reports what the person has typed or queued for a session. It is a
// function so the view package keeps no state of its own.
type StateOf func(key core.SessionKey) LocalState

// LocalState is the per-source state a row shows a hint about.
type LocalState struct {
	Title  string
	Pinned bool
	Draft  string
	Queued int
	Failed bool
	// Unread is how many events arrived while the session was not shown.
	Unread int
}

func row(s core.Session, state StateOf) Row {
	r := Row{
		Session: s,
		Title:   Title(s),
		Meta:    Meta(s),
		Status:  s.Status,
		Dot:     RoleOf(s.Status),
		Pending: s.Pending,
	}
	if state != nil {
		st := state(s.Key())
		r.Title = TitleWithLocal(s, st.Title)
		r.Pinned = st.Pinned
		r.Draft = strings.TrimSpace(st.Draft) != ""
		r.Queued = st.Queued
		r.Failed = st.Failed
		r.Unread = st.Unread
	}
	return r
}

// Title is a row's first line. A session without a title says what it is
// instead of showing a blank line.
func Title(s core.Session) string {
	t := strings.Join(strings.Fields(s.Title), " ")
	if t == "" {
		return i18n.S("session.untitled")
	}
	return core.TrimTitle(t, 64)
}

// TitleWithLocal changes only the projected title; s remains runtime evidence.
func TitleWithLocal(s core.Session, local string) string {
	if local != "" {
		s.Title = local
	}
	return Title(s)
}

// headerTitleSeparators are the characters a long title is cut at before
// falling back to a plain ellipsis: paths, "workspace · pane" labels and
// "agent — task" titles all carry their most specific part after one of these.
const headerTitleSeparators = `/\›>·|—:`

// HeaderTitle is the conversation title as a narrow page header shows it. It
// collapses whitespace and, once the title outgrows max runes, keeps the last
// segment after a slash-like separator when that segment names the thing
// better, then trims it to fit. The caller keeps the full title in a tooltip.
func HeaderTitle(title string, max int) string {
	title = strings.Join(strings.Fields(title), " ")
	if max <= 0 || len([]rune(title)) <= max {
		return title
	}
	if i := lastTitleSeparator(title); i >= 0 {
		if tail := strings.TrimSpace(title[i:]); tail != "" {
			title = tail
		}
	}
	if len([]rune(title)) <= max {
		return title
	}
	return core.TrimTitle(title, max-1)
}

// lastTitleSeparator is the byte index just past the rightmost separator that
// leaves a usable tail, or -1 when there is none.
func lastTitleSeparator(s string) int {
	best := -1
	for i, r := range s {
		if !strings.ContainsRune(headerTitleSeparators, r) {
			continue
		}
		width := len(string(r))
		if tail := strings.TrimSpace(s[i+width:]); len([]rune(tail)) >= 3 {
			best = i + width
		}
	}
	return best
}

// Meta is a row's second line: the agent, when it last spoke, and how much it
// has said. The parts that are unknown are left out rather than filled with a
// placeholder.
func Meta(s core.Session) string {
	var parts []string
	if s.Agent != "" {
		a := s.Agent
		if s.Runtime != "" {
			a += " · " + s.Runtime
		}
		parts = append(parts, a)
	}
	if !s.Updated.IsZero() {
		parts = append(parts, Ago(s.Updated, time.Now()))
	}
	if s.Messages > 0 {
		parts = append(parts, i18n.N("session.messages", s.Messages))
	}
	return strings.Join(parts, " · ")
}

// Ago says how long before now a time was, in the words a person uses: "now",
// "5m", "3h", "2d", then a date.
func Ago(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < 0:
		return i18n.S("time.now")
	case d < time.Minute:
		return i18n.S("time.now")
	case d < time.Hour:
		return i18n.N("time.minutes", int(d.Minutes()))
	case d < 24*time.Hour:
		return i18n.N("time.hours", int(d.Hours()))
	case d < 7*24*time.Hour:
		return i18n.N("time.days", int(d.Hours()/24))
	default:
		return t.Local().Format("Jan 2")
	}
}

// Clock is the timestamp a transcript event shows, in the person's own clock.
//
// It is a date and a time, not a phrase: "09:14" beside a message from three
// weeks ago says nothing about when it was written, and a transcript read back
// later is mostly those. The year is left off the current one, which is the only
// part a person can already infer.
func Clock(t time.Time) string {
	return ClockAt(t, time.Now())
}

// ClockAt is Clock against a given now, so the rule can be tested without
// waiting for New Year.
func ClockAt(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	local := t.Local()
	if local.Year() == now.Local().Year() {
		return local.Format("01-02 15:04")
	}
	return local.Format("2006-01-02 15:04")
}

// SourceLabel names a connection for the header and the settings list.
func SourceLabel(s core.Source) string {
	if s.Name != "" {
		return s.Name
	}
	if s.Addr != "" {
		return s.Addr
	}
	return string(s.Kind)
}

// KindLabel names a connection kind for the settings screen.
func KindLabel(k core.SourceKind) string {
	switch k {
	case core.KindHermes:
		return "Hermes"
	case core.KindHerdrTUI:
		return "herdr (TUI)"
	case core.KindHerdrCore:
		return "herdr (core)"
	case core.KindCodex:
		return "Codex (read-only)"
	case core.KindACP:
		return "ACP"
	case core.KindPi:
		return "pi"
	case core.KindClaude:
		return "Claude Code (read-only)"
	case core.KindDSH:
		return "DSH (read-only)"
	}
	return string(k)
}

// CapSummary says what a connection can do in one line, for the settings
// screen: the entries it offers, and what it cannot do, said plainly rather
// than left to be discovered.
func CapSummary(c core.Cap) string {
	var yes, no []string
	add := func(bit core.Cap, label string) {
		if c.Has(bit) {
			yes = append(yes, label)
		} else {
			no = append(no, label)
		}
	}
	add(core.CapRead, i18n.S("cap.read"))
	add(core.CapSend, i18n.S("cap.send"))
	add(core.CapApprove, i18n.S("cap.approve"))
	add(core.CapInterrupt, i18n.S("cap.stop"))
	add(core.CapSearch, i18n.S("cap.search"))
	out := strings.Join(yes, " · ")
	if len(no) > 0 {
		out += "  —  " + i18n.S("cap.missing") + ": " + strings.Join(no, " · ")
	}
	return out
}

// ToolLine is the one-line summary of a tool call: the tool's name and what it
// was pointed at, which is what a person scanning the transcript needs.
func ToolLine(e core.Event) string {
	name := e.Tool
	if name == "" {
		name = i18n.S("event.tool")
	}
	target := strings.TrimSpace(e.Title)
	if target == "" {
		target = firstLine(e.Text, 80)
	}
	if target == "" {
		return name
	}
	return name + "  " + target
}

// ToolTarget shortens a path to its last two parts, which is what identifies a
// file in a transcript without spending a whole line on the directory.
func ToolTarget(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || !strings.Contains(p, "/") {
		return p
	}
	dir, file := path.Split(p)
	dir = path.Clean(dir)
	parent := path.Base(dir)
	if parent == "." || parent == "/" || parent == "" {
		return file
	}
	return parent + "/" + file
}

// EventHeading is what a transcript row shows above its body, when it shows
// one: the role's name, or the tool's.
func EventHeading(e core.Event) string {
	switch e.Kind {
	case core.EventTool:
		return ToolLine(e)
	case core.EventThinking:
		return i18n.S("event.thinking")
	case core.EventError:
		return i18n.S("event.error")
	case core.EventNotice:
		return i18n.S("event.notice")
	case core.EventScreen:
		return i18n.S("event.screenHeading")
	}
	switch e.Role {
	case core.RoleUser:
		return i18n.S("role.you")
	case core.RoleAssistant:
		return i18n.S("role.agent")
	case core.RoleSystem:
		return i18n.S("role.system")
	}
	return ""
}

// IsBubble reports whether an event draws as a bubble on the right (what the
// person said) rather than as document text on the left.
func IsBubble(e core.Event) bool { return e.Kind == core.EventMessage && e.Role == core.RoleUser }

// AskTitle is what an ask's card says first.
func AskTitle(a core.Ask) string {
	if strings.TrimSpace(a.Title) != "" {
		return a.Title
	}
	switch a.Kind {
	case core.AskApproval:
		return i18n.S("ask.approval")
	case core.AskClarify:
		return i18n.S("ask.clarify")
	case core.AskSecret:
		return i18n.S("ask.secret")
	}
	return i18n.S("ask.title")
}

// ComposerHint says what the composer's placeholder is, which depends on what
// the connection can do: a read-only source does not pretend to take a reply.
// ComposerHint is what the composer's placeholder says.
//
// It is deliberately never the same sentence as the hint below it: the old
// placeholder and hint both said "Answer what is waiting first", so the same
// line appeared twice in a row and read as a rendering bug.
func ComposerHint(c core.Cap, blocked bool) string {
	// What the connection cannot do is said before what the session is doing:
	// a read-only source will not take a reply whatever is waiting.
	if !c.Has(core.CapSend) {
		return i18n.S("composer.readonly")
	}
	if blocked {
		return i18n.S("composer.answerFirstPlaceholder")
	}
	return i18n.S("composer.placeholder")
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if len([]rune(s)) > max {
		return string([]rune(s)[:max]) + "…"
	}
	return s
}
