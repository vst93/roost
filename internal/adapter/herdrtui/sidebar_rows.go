package herdrtui

import (
	"strings"

	"github.com/vst93/roost/internal/core"
)

// SidebarRows draws a session as herdr's own config says to draw it.
//
// A row is a list of lines, each a list of fields, because that is what herdr's
// layout is: `rows = [[...], [...]]` is one line per inner list. The window that
// shows a pane should show the fields the person asked for, in the order they asked
// for them, and nothing else — a pane whose config says "workspace, tab" does not
// want its agent name appended, however useful this window finds agent names.
//
// An agent pane is drawn from the agent layout (or that agent's override) and a
// pane with no agent from the space layout. Those are different vocabularies: an
// agent row can name the tab and the agent, a space row can name the branch and how
// far it has drifted. Drawing both from one of them would be this window's opinion
// rather than the person's configuration.
func SidebarRows(s core.Session) [][]SidebarField {
	layout := cachedSidebarLayout()
	rows := layout.rowsFor(s.Agent)
	out := make([][]SidebarField, 0, len(rows))
	for _, row := range rows {
		fields := make([]SidebarField, 0, len(row))
		for _, token := range row {
			if text, ok := tokenValue(s, token.kind); ok && strings.TrimSpace(text) != "" {
				fields = append(fields, SidebarField{
					Text:  text,
					Bold:  token.bold,
					Dim:   token.dim,
					Color: token.color,
					Kind:  token.kind,
				})
			}
		}
		if len(fields) > 0 {
			out = append(out, fields)
		}
	}
	return out
}

// SidebarField is one field of a row: what to draw, and how the config said to
// draw it.
type SidebarField struct {
	Text string
	// Kind is the token it came from, so a renderer can treat the state mark as a
	// mark and the rest as words.
	Kind  string
	Bold  bool
	Dim   bool
	Color string
}

// tokenValue is what one token resolves to for this pane.
//
// A token with no value is left out rather than drawn empty: a pane with no label
// asked for `pane` still has a row, and a gap where the label would be is not part
// of what the person configured.
func tokenValue(s core.Session, kind string) (string, bool) {
	switch kind {
	case tokenStateIcon:
		// The mark is a dot, not a word: the renderer draws it from the state and
		// the text is only what the dot stands for. It is empty here so a row
		// cannot end up reading "working workspace tab" — the token list instead
		// of the row.
		return "", s.Status != core.StatusUnknown
	case tokenStateText:
		return stateText(s.Status), s.Status != core.StatusUnknown
	case tokenWorkspace:
		return firstNonEmpty(s.WorkspaceLabel, s.Workspace), s.WorkspaceLabel != "" || s.Workspace != ""
	case tokenTab:
		return s.TabLabel, s.TabLabel != ""
	case tokenPane:
		return s.PaneLabel, s.PaneLabel != ""
	case tokenAgent:
		return s.Agent, s.Agent != ""
	case tokenTitle:
		return s.TerminalTitle, s.TerminalTitle != ""
	case tokenTitlePlain:
		return s.TerminalTitleStripped, s.TerminalTitleStripped != ""
	case tokenBranch:
		return s.GitBranch, s.GitBranch != ""
	case tokenGitStatus:
		// herdr reports ahead/behind from git itself; this window has only the
		// branch, so the token resolves to nothing rather than to a guess.
		return "", false
	}
	if name, ok := strings.CutPrefix(kind, tokenCustomStart); ok {
		value, found := s.Tokens[name]
		return value, found
	}
	return "", false
}

// stateText is herdr's own word for a state, so a row configured with `state_text`
// reads the same here as it does in the runtime.
func stateText(status core.Status) string {
	switch status {
	case core.StatusWorking:
		return "working"
	case core.StatusBlocked:
		return "blocked"
	case core.StatusDone:
		return "idle"
	}
	return "unknown"
}
